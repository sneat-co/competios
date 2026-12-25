package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

func TestDraftStartContentionGateSerializesOnlyMatchingOwnerAndGame(t *testing.T) {
	t.Parallel()
	var gate draftStartContentionGate
	owner := competios.DraftOwner{
		Subject: "owner",
		SpaceID: "space",
	}
	key := draftStartContentionKey(owner, "chess-raiders")
	releaseFirst, err := gate.acquire(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()

	acquiredSame := make(chan func(), 1)
	go func() {
		release, acquireErr := gate.acquire(context.Background(), key)
		if acquireErr == nil {
			acquiredSame <- release
		}
	}()
	select {
	case release := <-acquiredSame:
		release()
		t.Fatal("matching owner/game entered before the first caller released")
	case <-time.After(20 * time.Millisecond):
	}

	otherKey := draftStartContentionKey(owner, "preferans")
	releaseOther, err := gate.acquire(context.Background(), otherKey)
	if err != nil {
		t.Fatal(err)
	}
	releaseOther()

	releaseFirst()
	select {
	case release := <-acquiredSame:
		release()
	case <-time.After(time.Second):
		t.Fatal("matching owner/game did not enter after release")
	}
}

func TestDraftStartContentionGateHonorsCancellationAndOwnerDimensions(t *testing.T) {
	t.Parallel()
	var gate draftStartContentionGate
	contextOwner := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "owner",
		ContextRef: "context",
	}
	spaceOwner := competios.DraftOwner{
		Kind:    competios.DraftOwnerProvisional,
		Subject: "owner",
		SpaceID: "space",
	}
	contextKey := draftStartContentionKey(contextOwner, "chess-raiders")
	spaceKey := draftStartContentionKey(spaceOwner, "chess-raiders")
	if contextKey == spaceKey {
		t.Fatal("owner context dimensions collapsed to one contention key")
	}
	release, err := gate.acquire(context.Background(), contextKey)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := gate.acquire(ctx, draftStartContentionKey(contextOwner, "preferans")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled free acquire = %v, want context.Canceled", err)
	}
	if _, err := gate.acquire(ctx, contextKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled blocked acquire = %v, want context.Canceled", err)
	}
	otherRelease, err := gate.acquire(context.Background(), spaceKey)
	if err != nil {
		t.Fatal(err)
	}
	otherRelease()
}

func TestDraftStartContentionKeyCanonicalizesAuthenticatedOwnerKind(t *testing.T) {
	t.Parallel()
	implicit := competios.DraftOwner{Subject: "owner", SpaceID: "space"}
	explicit := implicit
	explicit.Kind = competios.DraftOwnerAuthenticated
	if got, want := draftStartContentionKey(explicit, "chess-raiders"), draftStartContentionKey(implicit, "chess-raiders"); got != want {
		t.Fatalf("explicit authenticated contention key = %q, want %q", got, want)
	}
}

func TestCompetitionUpdateContentionGateSerializesOnlyMatchingCompetition(
	t *testing.T,
) {
	var gate competitionUpdateContentionGate
	releaseFirst, err := gate.acquire(context.Background(), "competition-a")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()

	acquiredSame := make(chan func(), 1)
	go func() {
		release, acquireErr := gate.acquire(
			context.Background(),
			"competition-a",
		)
		if acquireErr == nil {
			acquiredSame <- release
		}
	}()
	select {
	case release := <-acquiredSame:
		release()
		t.Fatal("matching competition entered before the first caller released")
	case <-time.After(20 * time.Millisecond):
	}

	releaseOther, err := gate.acquire(context.Background(), "competition-b")
	if err != nil {
		t.Fatal(err)
	}
	releaseOther()

	releaseFirst()
	select {
	case release := <-acquiredSame:
		release()
	case <-time.After(time.Second):
		t.Fatal("matching competition did not enter after release")
	}
}

func TestRepositoryConstructorsInstallIndependentContentionGates(t *testing.T) {
	t.Parallel()
	first := New(nil)
	second := NewWithDraftFailureHook(nil, nil)
	if first.draftStarts == nil || second.draftStarts == nil ||
		first.competitionUpdates == nil || second.competitionUpdates == nil {
		t.Fatal("repository constructor left contention gate uninitialized")
	}
	if first.draftStarts == second.draftStarts {
		t.Fatal("independent repositories unexpectedly share a contention gate")
	}
	if first.competitionUpdates == second.competitionUpdates {
		t.Fatal("independent repositories share a competition update gate")
	}
}
