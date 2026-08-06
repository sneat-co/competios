package dal4competios

import (
	"context"
	"fmt"
	"sync"

	"github.com/sneat-co/competios/backend/competios"
)

// noCopy lets go vet reject accidental Repository value copies. Repositories
// contain process-local coordination state and must be passed by pointer.
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

// draftStartContentionGate collapses same-process start/resume herds before
// they reach Firestore's hot owner/slot records. Firestore transactions remain
// the cross-process authority; this gate is only a contention-control layer.
type draftStartContentionGate struct {
	mu      sync.Mutex
	entries map[string]*draftStartContentionEntry
}

type draftStartContentionEntry struct {
	semaphore chan struct{}
	users     int
}

func draftStartContentionKey(owner competios.DraftOwner, gameID string) string {
	return hashedDraftStorageID(
		"start-contention",
		string(normalizedPersistedDraftOwnerKind(owner)),
		owner.Subject,
		string(owner.SpaceID),
		owner.ContextRef,
		gameID,
	)
}

func (g *draftStartContentionGate) acquire(
	ctx context.Context,
	key string,
) (release func(), err error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if key == "" {
		return nil, competios.ErrInvalidDraftCommand
	}
	g.mu.Lock()
	if g.entries == nil {
		g.entries = make(map[string]*draftStartContentionEntry)
	}
	entry := g.entries[key]
	if entry == nil {
		entry = &draftStartContentionEntry{semaphore: make(chan struct{}, 1)}
		g.entries[key] = entry
	}
	entry.users++
	g.mu.Unlock()

	select {
	case entry.semaphore <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-entry.semaphore
				g.removeUser(key, entry)
			})
		}, nil
	case <-ctx.Done():
		g.removeUser(key, entry)
		return nil, ctx.Err()
	}
}

var uninitializedRepositoryDraftStarts draftStartContentionGate

// competitionUpdateContentionGate collapses same-process write contention on
// one competition aggregate. Firestore transactions remain the cross-process
// authority; serialising local callers prevents avoidable retry herds from
// exhausting time-bounded authority reservations before either writer commits.
type competitionUpdateContentionGate struct {
	draftStartContentionGate
}

var uninitializedRepositoryCompetitionUpdates competitionUpdateContentionGate

func (r *Repository) acquireDraftStart(
	ctx context.Context,
	owner competios.DraftOwner,
	gameID string,
) (func(), error) {
	gate := r.draftStarts
	key := draftStartContentionKey(owner, gameID)
	if gate == nil {
		// New and NewWithDraftFailureHook always install a repository-owned
		// gate. Keep package-internal direct literals safe without mutating a
		// lazily initialized pointer under concurrent first use.
		gate = &uninitializedRepositoryDraftStarts
		key = hashedDraftStorageID("uninitialized-repository", fmt.Sprintf("%p", r), key)
	}
	return gate.acquire(ctx, key)
}

func (r *Repository) acquireCompetitionUpdate(
	ctx context.Context,
	competitionID competios.CompetitionID,
) (func(), error) {
	gate := r.competitionUpdates
	key := string(competitionID)
	if gate == nil {
		// Constructors install a repository-owned gate. Keep package-internal
		// direct literals safe without racing to initialise a pointer lazily.
		gate = &uninitializedRepositoryCompetitionUpdates
		key = hashedDraftStorageID(
			"uninitialized-competition-repository",
			fmt.Sprintf("%p", r),
			key,
		)
	}
	return gate.acquire(ctx, key)
}

func (g *draftStartContentionGate) removeUser(
	key string,
	entry *draftStartContentionEntry,
) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry.users--
	if entry.users == 0 && g.entries[key] == entry {
		delete(g.entries, key)
	}
}
