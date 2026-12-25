package dal4competios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type qualificationPersistenceAuthorizer struct{}

func (qualificationPersistenceAuthorizer) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	return competios.QualificationAuthorityReservation{
		ID:                  "reservation-" + authorization.Command.CommandID,
		CommandID:           authorization.Command.CommandID,
		TargetCompetitionID: authorization.Command.TargetCompetitionID,
		ActorUserID:         authorization.Command.ActorUserID,
	}, nil
}

type qualificationPersistenceEvidence struct{}

func (qualificationPersistenceEvidence) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}

type qualificationPersistenceMirror struct{ calls int }

func (m *qualificationPersistenceMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	m.calls++
	return nil
}

type qualificationPersistenceContests struct{}

func (qualificationPersistenceContests) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

type qualificationOutboxPersistenceMirror struct{ err error }

func (m qualificationOutboxPersistenceMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	return m.err
}

type qualificationWriteCounter struct {
	*Repository
	updates int
}

func (r *qualificationWriteCounter) UpdateQualificationState(ctx context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.updates++
	return r.Repository.UpdateQualificationState(ctx, target, update)
}

func assignPersistedQualification(t testing.TB, repository *Repository, command competios.QualificationCommand, now time.Time) competios.QualificationOutcome {
	t.Helper()
	service, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, &qualificationPersistenceMirror{}, qualificationPersistenceContests{})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := service.AssignQualifiedChampion(context.Background(), command, now)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

// canonicalPersistedQualificationLedgerEntry uses the normal persisted command
// path before a test transplants a valid ledger entry into corrupt storage.
func canonicalPersistedQualificationLedgerEntry(t *testing.T, command competios.QualificationCommand, now time.Time) (competios.QualificationCommandReceipt, competios.QualificationRelation) {
	t.Helper()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	outcome := assignPersistedQualification(t, repository, command, now)
	state, err := repository.GetQualificationState(context.Background(), command.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	return state.Receipts[command.CommandID], outcome.Relation
}

func persistenceSeriesFixture(id series.SpaceID, slug string) *series.Series {
	return &series.Series{
		SpaceID: id, Slug: slug, Name: "Community Cup", Visibility: series.VisibilityPublic,
		ConfirmedCapacity: 16, Version: 1,
		Applications: map[series.CreatorID]series.CreatorApplication{
			"creator": {CreatorID: "creator", State: series.ApplicationSubmitted, Private: series.PrivateData{Contact: "private@example.test"}, Commitments: map[series.EditionID]series.Commitment{}},
		},
		Commands: map[series.CommandID]series.CommandReceipt{},
	}
}

func TestSeriesPersistenceStorageShape(t *testing.T) {
	t.Parallel()
	if got, want := dalgo2firestore.PathFromKey(seriesKey("space")), "ext/competios/series/space"; got != want {
		t.Fatalf("series path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(seriesChunkKey("space", 0)), "ext/competios/series/space/chunks/000000"; got != want {
		t.Fatalf("series chunk path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(seriesSlugKey("community-cup")), "ext/competios/seriesSlugs/"+seriesSlugStorageID("community-cup"); got != want {
		t.Fatalf("series slug path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(qualificationStateKey("event")), "ext/competios/qualificationStates/event"; got != want {
		t.Fatalf("qualification path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(seriesCatalogueKey()), "ext/competios/seriesCatalogue/manifest"; got != want {
		t.Fatalf("catalogue manifest path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(seriesCataloguePageKey(0)), "ext/competios/seriesCatalogue/manifest/pages/000000"; got != want {
		t.Fatalf("catalogue page path = %q, want %q", got, want)
	}
}

func TestQualificationOutboxPendingIndexIsBoundedAndFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	for i := 0; i < 3; i++ {
		mirror := qualificationOutboxPersistenceMirror{err: errors.New("linkage unavailable")}
		service, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, mirror, qualificationPersistenceContests{})
		if err != nil {
			t.Fatal(err)
		}
		command := competiostest.QualificationFixture(fmt.Sprintf("pending-index-%d", i))
		command.TargetCompetitionID = competios.CompetitionID(fmt.Sprintf("pending-index-target-%d", i))
		if _, err := service.AssignQualifiedChampion(ctx, command, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)); !errors.Is(err, mirror.err) {
			t.Fatalf("seed %d = %v", i, err)
		}
	}
	first, err := repository.ListPendingQualificationOutboxTargets(ctx, 2)
	if err != nil || len(first) != 2 || first[0].CompetitionID != "pending-index-target-0" || first[1].CompetitionID != "pending-index-target-1" {
		t.Fatalf("first pending page = %+v, %v", first, err)
	}
	for _, target := range first {
		state, err := repository.GetQualificationState(ctx, target.CompetitionID)
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.MarkQualificationOutboxDelivered(ctx, target.CompetitionID, state.Outbox[0].Relation.ID, state.Outbox[0].Relation.CreatedAt.Add(-time.Nanosecond)); !errors.Is(err, competios.ErrInvalidQualification) {
			t.Fatalf("pre-relation acknowledgement = %v", err)
		}
		if err := repository.MarkQualificationOutboxDelivered(ctx, target.CompetitionID, state.Outbox[0].Relation.ID, time.Date(2026, 8, 5, 12, 1, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	second, err := repository.ListPendingQualificationOutboxTargets(ctx, 2)
	if err != nil || len(second) != 1 || second[0].CompetitionID != "pending-index-target-2" {
		t.Fatalf("delivered records starved pending index = %+v, %v", second, err)
	}

	target := second[0].CompetitionID
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedQualificationStateEntry(target)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		wrong := 2
		entry.Data.PendingOutboxCount = &wrong
		return tx.Set(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ListPendingQualificationOutboxTargets(ctx, 2); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("mismatched pending index = %v", err)
	}
}

func TestQualificationOutboxLegacyStateMigratesOnlyOnNormalWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	command := competiostest.QualificationFixture("legacy-outbox")
	command.TargetCompetitionID = "legacy-outbox-target"
	mirror := qualificationOutboxPersistenceMirror{err: errors.New("linkage unavailable")}
	service, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, mirror, qualificationPersistenceContests{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AssignQualifiedChampion(ctx, command, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)); !errors.Is(err, mirror.err) {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedQualificationStateEntry(command.TargetCompetitionID)
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		// Overwrite in place with Set rather than Delete-then-Insert: both the
		// read above and this write target the same document, and a
		// same-document Delete followed by an Insert collapses to a single
		// buffered write in dalgo2memory's atomic transaction model (and is
		// unsupported on real Firestore), so it must never be relied on. Set
		// achieves the same end state — a document with only the opaque Data
		// field populated, simulating the pre-migration legacy shape.
		legacy := newPersistedQualificationStateEntry(command.TargetCompetitionID)
		legacy.Data.Data = append([]byte(nil), entry.Data.Data...)
		return tx.Set(ctx, legacy.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetQualificationState(ctx, command.TargetCompetitionID); err != nil {
		t.Fatalf("legacy direct read = %v", err)
	}
	if got, err := repository.ListPendingQualificationOutboxTargets(ctx, 2); err != nil || len(got) != 0 {
		t.Fatalf("legacy record escaped indexed scan = %+v, %v", got, err)
	}
	if _, err := repository.UpdateQualificationState(ctx, command.TargetCompetitionID, func(*competios.QualificationState) error { return nil }); err != nil {
		t.Fatalf("legacy migration write = %v", err)
	}
	if got, err := repository.ListPendingQualificationOutboxTargets(ctx, 2); err != nil || len(got) != 1 {
		t.Fatalf("migrated record missing from indexed scan = %+v, %v", got, err)
	}
}

func TestSeriesPersistenceRejectsCorruptHugeManifestBeforeChunkAllocation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	persisted := persistedSeriesRecord{SchemaVersion: persistedSeriesSchemaVersion, Encoding: persistedCompetitionEncoding, ChunkCount: maxPersistedSeriesChunks + 1, PayloadSize: 1, PayloadSHA256: "0000000000000000000000000000000000000000000000000000000000000000", Slug: "cup"}
	entry := newPersistedSeriesEntry("space")
	*entry.Data = persisted
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Insert(ctx, entry.Record) }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadSeries(ctx, db, "space"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("huge chunk manifest = %v", err)
	}
}

func TestSeriesPersistenceCleansObsoleteChunksAndPagesCatalogueDeterministically(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := New(db)
	seriesRepository := NewSeriesRepository(repository)
	large := persistenceSeriesFixture("large-space", "large-cup")
	large.Applications["creator"] = series.CreatorApplication{CreatorID: "creator", State: series.ApplicationSubmitted, Private: series.PrivateData{ReviewerNotes: deterministicText(11, 700000)}, Commitments: map[series.EditionID]series.Commitment{}}
	before, chunks, err := encodeSeries(large)
	if err != nil || len(chunks) < 2 {
		t.Fatalf("large series chunks = %d, %v", len(chunks), err)
	}
	if err := seriesRepository.Create(ctx, large); err != nil {
		t.Fatal(err)
	}
	if _, err := seriesRepository.Update(ctx, large.SpaceID, func(value *series.Series) error {
		value.Applications["creator"] = series.CreatorApplication{CreatorID: "creator", State: series.ApplicationSubmitted, Commitments: map[series.EditionID]series.Commitment{}}
		value.Version++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		obsolete := newPersistedSeriesChunkEntry(large.SpaceID, before.ChunkCount-1)
		if err := tx.Get(ctx, obsolete.Record); !record.IsNotFound(err) {
			return fmt.Errorf("obsolete series chunk read = %w", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Force a second page without relying on an unbounded catalogue manifest.
	for i := 0; i < seriesCataloguePageSize; i++ {
		id := series.SpaceID(fmt.Sprintf("catalogue-%03d", i))
		if err := seriesRepository.Create(ctx, persistenceSeriesFixture(id, fmt.Sprintf("catalogue-cup-%03d", i))); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := seriesRepository.List(ctx)
	if err != nil || len(listed) != seriesCataloguePageSize+1 {
		t.Fatalf("paged catalogue = %d, %v", len(listed), err)
	}
	for i := 1; i < len(listed); i++ {
		if listed[i-1].SpaceID >= listed[i].SpaceID {
			t.Fatalf("catalogue is not deterministic: %q before %q", listed[i-1].SpaceID, listed[i].SpaceID)
		}
	}
	firstPage, hasNext, err := repository.ListSeriesPage(ctx, 0)
	if err != nil || len(firstPage) != seriesCataloguePageSize || !hasNext {
		t.Fatalf("bounded catalogue page = %d, next=%v, %v", len(firstPage), hasNext, err)
	}
	lastPage, hasNext, err := repository.ListSeriesPage(ctx, 1)
	if err != nil || len(lastPage) != 1 || hasNext {
		t.Fatalf("final catalogue page = %d, next=%v, %v", len(lastPage), hasNext, err)
	}
	// A corrupted/oversized manifest must fail the old unpaged contract before
	// it attempts an unbounded transaction. The page seam remains available for
	// valid manifest pages.
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		manifest := newPersistedSeriesCatalogueManifestEntry()
		if err := tx.Get(ctx, manifest.Record); err != nil {
			return err
		}
		manifest.Data.PageCount = maxLegacySeriesCatalogueListPages + 1
		manifest.Data.EntryCount = manifest.Data.PageCount * seriesCataloguePageSize
		return tx.Set(ctx, manifest.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := seriesRepository.List(ctx); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("unbounded legacy list = %v", err)
	}
}

func TestSeriesCataloguePageRejectsCorruptAggregateBinding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := sneatcoretesting.NewInMemoryTestDB()
	repository := NewSeriesRepository(New(db))
	value := persistenceSeriesFixture("lightweight-catalogue", "lightweight-catalogue")
	if err := repository.Create(ctx, value); err != nil {
		t.Fatal(err)
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, seriesChunkKey(value.SpaceID, 0))
	}); err != nil {
		t.Fatal(err)
	}
	page, err := repository.ListSeriesCataloguePage(ctx, "", 1)
	if !errors.Is(err, series.ErrInvalidSeries) || len(page.Entries) != 0 {
		t.Fatalf("corrupt catalogue page = %#v, %v", page, err)
	}
	if _, err := repository.Get(ctx, value.SpaceID); err == nil {
		t.Fatal("corrupt aggregate payload remained readable; catalogue test did not prove the lightweight path")
	}
}

func TestSeriesCataloguePageRejectsForgedOrDuplicateBindings(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		corrupt func(*persistedSeriesCataloguePage)
	}{
		{name: "forged entry", corrupt: func(page *persistedSeriesCataloguePage) { page.Entries[0].Name = "Forged" }},
		{name: "duplicate aggregate", corrupt: func(page *persistedSeriesCataloguePage) {
			page.SpaceIDs[1] = page.SpaceIDs[0]
			page.Entries[1] = page.Entries[0]
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db := sneatcoretesting.NewInMemoryTestDB()
			repository := NewSeriesRepository(New(db))
			if err := repository.Create(ctx, persistenceSeriesFixture("first-space", "first-cup")); err != nil {
				t.Fatal(err)
			}
			if err := repository.Create(ctx, persistenceSeriesFixture("second-space", "second-cup")); err != nil {
				t.Fatal(err)
			}
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				page := newPersistedSeriesCataloguePageEntry(0)
				if err := tx.Get(ctx, page.Record); err != nil {
					return err
				}
				test.corrupt(page.Data)
				return tx.Set(ctx, page.Record)
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.ListSeriesCataloguePage(ctx, "", 2); !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("corrupt catalogue binding = %v", err)
			}
		})
	}
}

func TestFirestoreEmulatorSeriesRepositoryConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	repository := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
	seriesRepository := NewSeriesRepository(repository)
	ctx := context.Background()
	first := persistenceSeriesFixture("series-space", "community-cup")
	if err := seriesRepository.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := seriesRepository.Create(ctx, persistenceSeriesFixture("other-space", "community-cup")); !errors.Is(err, series.ErrSeriesSlugTaken) {
		t.Fatalf("slug collision = %v", err)
	}
	loaded, err := seriesRepository.GetBySlug(ctx, "community-cup")
	if err != nil || loaded.Applications["creator"].Private.Contact != "private@example.test" {
		t.Fatalf("loaded series = %+v, %v", loaded, err)
	}
	list, err := seriesRepository.List(ctx)
	if err != nil || len(list) != 1 || list[0].SpaceID != first.SpaceID {
		t.Fatalf("catalogue = %+v, %v", list, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := seriesRepository.Update(ctx, first.SpaceID, func(value *series.Series) error { value.Version++; return nil })
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded, err = seriesRepository.Get(ctx, first.SpaceID)
	if err != nil || loaded.Version != 3 {
		t.Fatalf("serial updates = %+v, %v", loaded, err)
	}
}

func TestFirestoreEmulatorSeriesCatalogueConformance(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	repository := NewSeriesRepository(New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())))
	if err := seriestest.CheckSeriesCatalogueRepository(context.Background(), repository, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
}

func TestFirestoreEmulatorCrossRepositorySlugAndRosterContention(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	ctx := context.Background()
	// Separate Repository instances share one physical Firestore database; a
	// process-local contention gate must not be able to decide either outcome.
	client := newClient()
	left := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", client))
	right := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", client))
	leftSeries, rightSeries := NewSeriesRepository(left), NewSeriesRepository(right)
	var wg sync.WaitGroup
	slugErrors := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		slugErrors <- leftSeries.Create(ctx, persistenceSeriesFixture("slug-left", "cross-process-cup"))
	}()
	// Deliberately perform this through an independent repository; only
	// Firestore's slug record may decide the race.
	go func() {
		defer wg.Done()
		slugErrors <- rightSeries.Create(ctx, persistenceSeriesFixture("slug-right", "cross-process-cup"))
	}()
	wg.Wait()
	close(slugErrors)
	slugSuccesses := 0
	for err := range slugErrors {
		if err == nil {
			slugSuccesses++
			continue
		}
		if !errors.Is(err, series.ErrSeriesSlugTaken) {
			t.Fatalf("slug race error = %v", err)
		}
	}
	if slugSuccesses != 1 {
		t.Fatalf("slug race successes = %d, want 1", slugSuccesses)
	}

	competition := testCompetition(t)
	competition.ID = "cross-repository-roster"
	if err := left.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	qualification := competiostest.QualificationFixture("cross-repository-roster-qualification")
	qualification.TargetCompetitionID = competition.ID
	qualification.RelationID = "relation"
	relation := assignPersistedQualification(t, left, qualification, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)).Relation
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "community-champion", ExactCount: 1}}}
	command := func(id string) competios.EventRosterLockCommand {
		roster, err := competios.NewEventRosterSnapshot(competios.EventRosterID("roster-"+id), competition.ID, competios.ParticipantID("party-"+id), "slot-"+id, policy, []competios.EventRosterMember{{UserID: "creator", Role: "creator", CreatorProgrammeRecordID: "creator-record"}, {UserID: "champion", Role: "community-champion", QualificationRelationID: "relation"}}, relation.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
		return competios.EventRosterLockCommand{CommandID: "lock-" + id, Roster: roster, Entry: competios.Entry{ID: competios.EntryID("entry-" + id), ParticipantID: roster.ParticipantID, Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "member-" + id}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "proof", AcceptedAt: relation.CreatedAt}}}
	}
	rosterErrors := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := left.LockQualifiedEventRoster(ctx, command("left"), func(*competios.QualificationState) error { return nil })
		rosterErrors <- err
	}()
	go func() {
		defer wg.Done()
		_, err := right.LockQualifiedEventRoster(ctx, command("right"), func(*competios.QualificationState) error { return nil })
		rosterErrors <- err
	}()
	wg.Wait()
	close(rosterErrors)
	rosterSuccesses := 0
	for err := range rosterErrors {
		if err == nil {
			rosterSuccesses++
			continue
		}
		if !errors.Is(err, competios.ErrEventRosterAlreadyLocked) {
			t.Fatalf("roster race error = %v", err)
		}
	}
	if rosterSuccesses != 1 {
		t.Fatalf("roster race successes = %d, want 1", rosterSuccesses)
	}
}

func TestFirestoreEmulatorQualificationLedgerPersistence(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	repository := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient()))
	ctx := context.Background()
	state, err := repository.GetQualificationState(ctx, "event")
	if err != nil || state.TargetCompetitionID != "event" || state.Receipts == nil {
		t.Fatalf("initial ledger = %+v, %v", state, err)
	}
	relation := competios.QualificationRelation{ID: "relation", TargetCompetitionID: "event", CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "champion", RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "proof", CreatedAt: time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC), Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceCreated, SourceCompetitionID: "qualifier", SourceResultID: "result", SourceResultRevision: 1}}
	if _, err := repository.UpdateQualificationState(ctx, "event", func(candidate *competios.QualificationState) error {
		candidate.Relations = append(candidate.Relations, relation)
		candidate.Outbox = append(candidate.Outbox, competios.QualificationOutboxItem{Relation: relation})
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("forged relation without receipt = %v", err)
	}
	command := competiostest.QualificationFixture("persisted-ledger")
	command.RelationID = relation.ID
	command.AuthorityEvidenceID = relation.AuthorityEvidenceID
	outcome := assignPersistedQualification(t, repository, command, relation.CreatedAt)
	stored, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(stored.Relations) != 1 || len(stored.Receipts) != 1 || len(stored.Outbox) != 1 || stored.Relations[0] != outcome.Relation {
		t.Fatalf("stored ledger = %+v, %v", stored, err)
	}
}

func TestFirestoreEmulatorQualificationServiceRejectsCorruptPersistedStateWithoutWriteOrMirror(t *testing.T) {
	corruptions := map[string]func(*testing.T, *competios.QualificationState, competios.QualificationCommand, time.Time){
		"missing-receipt": func(_ *testing.T, state *competios.QualificationState, command competios.QualificationCommand, _ time.Time) {
			commandID := command.CommandID
			delete(state.Receipts, commandID)
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"missing-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox = nil
		},
		"duplicate-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			duplicate := command
			duplicate.CommandID = "duplicate-receipt-" + command.CommandID
			receipt, _ := canonicalPersistedQualificationLedgerEntry(t, duplicate, now)
			state.Receipts[duplicate.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"orphan-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-receipt-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			receipt, _ := canonicalPersistedQualificationLedgerEntry(t, orphan, now)
			state.Receipts[orphan.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"duplicate-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, state.Outbox[0])
		},
		"orphan-outbox": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-outbox-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			_, relation := canonicalPersistedQualificationLedgerEntry(t, orphan, now)
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, competios.QualificationOutboxItem{Relation: relation})
		},
	}
	newClient := newFirestoreEmulatorClientFactory(t)
	for name, corrupt := range corruptions {
		t.Run(name, func(t *testing.T) {
			db := dalgo2firestore.NewDatabase("competios-firestore-emulator", newClient())
			repository := New(db)
			ctx := context.Background()
			target := competios.CompetitionID("corrupt-qualification-" + name)
			initial := competiostest.QualificationFixture("persist-firestore-" + name)
			initial.TargetCompetitionID = target
			assignPersistedQualification(t, repository, initial, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
			state, err := repository.GetQualificationState(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			corrupt(t, state, initial, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			entry := newPersistedQualificationStateEntry(target)
			entry.Data.Data = append([]byte(nil), raw...)
			if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Set(ctx, entry.Record)
			}); err != nil {
				t.Fatal(err)
			}

			counted := &qualificationWriteCounter{Repository: repository}
			mirror := &qualificationPersistenceMirror{}
			if _, err := counted.GetQualificationState(ctx, target); !errors.Is(err, competios.ErrInvalidQualification) {
				t.Fatalf("corrupt persisted state error = %v", err)
			}

			stored := newPersistedQualificationStateEntry(target)
			if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
				return tx.Get(ctx, stored.Record)
			}); err != nil {
				t.Fatal(err)
			}
			if counted.updates != 0 || mirror.calls != 0 || !bytes.Equal(raw, stored.Data.Data) {
				t.Fatalf("corrupt state escaped: updates=%d mirrors=%d changed=%t", counted.updates, mirror.calls, !bytes.Equal(raw, stored.Data.Data))
			}
		})
	}
}

func TestQualificationEntryLockerSerializesDuplicatePeople(t *testing.T) {
	t.Parallel()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	ctx := context.Background()
	competition := testCompetition(t)
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	qualification := competiostest.QualificationFixture("entry-locker-qualification")
	qualification.TargetCompetitionID = competition.ID
	qualification.RelationID = "relation"
	relation := assignPersistedQualification(t, repository, qualification, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)).Relation
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "community-champion", ExactCount: 1}}}
	makeCommand := func(id string, participant competios.ParticipantID, slot string) competios.EventRosterLockCommand {
		roster, err := competios.NewEventRosterSnapshot(competios.EventRosterID(id), competition.ID, participant, slot, policy, []competios.EventRosterMember{{UserID: "creator", Role: "creator", CreatorProgrammeRecordID: "creator-record"}, {UserID: "champion", Role: "community-champion", QualificationRelationID: "relation"}}, relation.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
		return competios.EventRosterLockCommand{CommandID: "lock-" + id, Roster: roster, Entry: competios.Entry{ID: competios.EntryID("entry-" + id), ParticipantID: participant, Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "team-member-" + id}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "proof", AcceptedAt: relation.CreatedAt}}}
	}
	commands := []competios.EventRosterLockCommand{makeCommand("one", "party-one", "slot-one"), makeCommand("two", "party-two", "slot-two")}
	errs := make(chan error, len(commands))
	var wg sync.WaitGroup
	for _, command := range commands {
		wg.Add(1)
		go func(command competios.EventRosterLockCommand) {
			defer wg.Done()
			_, err := repository.LockQualifiedEventRoster(ctx, command, func(*competios.QualificationState) error { return nil })
			errs <- err
		}(command)
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, competios.ErrEventRosterAlreadyLocked) {
			t.Fatalf("lock error = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful duplicate-person locks = %d, want 1", successes)
	}
	state, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil || len(state.EventRosters.Snapshots) != 1 {
		t.Fatalf("locked rosters = %+v, %v", state, err)
	}
}

func TestCorrectionFenceRejectsUnrelatedAdjudication(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	original := competios.QualificationRelation{ID: "original", TargetCompetitionID: "target", CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "champion", RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "proof", CreatedAt: now, Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceCreated, SourceCompetitionID: "qualifier", SourceResultID: "result", SourceResultRevision: 1}}
	roster, err := competios.NewEventRosterSnapshot("party", "target", "affected-party", "slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "community-champion", ExactCount: 1}}}, []competios.EventRosterMember{{UserID: "creator", Role: "creator", CreatorProgrammeRecordID: "creator-record"}, {UserID: "champion", Role: "community-champion", QualificationRelationID: "original"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	state := &competios.QualificationState{TargetCompetitionID: "target", Receipts: map[string]competios.QualificationCommandReceipt{}, Relations: []competios.QualificationRelation{original}, EventRosters: competios.EventRosterBook{Snapshots: []competios.EventRosterSnapshot{roster}}}
	competition := &competios.Competition{Entries: []competios.Entry{{ID: "affected", ParticipantID: "affected-party"}, {ID: "other", ParticipantID: "other-party"}}, Stages: []competios.Stage{{Contests: []competios.Contest{{Slots: []competios.Slot{{EntryID: "affected"}}, Status: competios.ContestStatusStarted, StartedAt: now}, {Slots: []competios.Slot{{EntryID: "other"}}, Status: competios.ContestStatusStarted, StartedAt: now, Adjudications: []competios.Adjudication{{ID: "unrelated"}}}}}}}
	command := competios.QualificationCommand{TargetCompetitionID: "target", CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", SupersedesID: "original", AdjudicationID: "unrelated"}
	if correctionFenceProvesAffectedParty(competition, state, command) {
		t.Fatal("unrelated target adjudication satisfied correction fence")
	}
	// The inverse matters too: a different party's started contest cannot make
	// this qualification require adjudication before its own party has played.
	competition.Stages[0].Contests[0].Status = competios.ContestStatusReady
	competition.Stages[0].Contests[0].StartedAt = time.Time{}
	command.AdjudicationID = ""
	if !correctionFenceProvesAffectedParty(competition, state, command) {
		t.Fatal("unrelated started contest blocked an unplayed party correction")
	}
}

type permissiveTeamAuthority struct{}

func (permissiveTeamAuthority) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}

type gatedCompetitionRepository struct {
	*Repository
	beforeUpdate func()
}

func (r *gatedCompetitionRepository) Update(ctx context.Context, competitionID competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	if r.beforeUpdate != nil {
		r.beforeUpdate()
	}
	return r.Repository.Update(ctx, competitionID, update)
}

type recordingExecutionProvider struct {
	mu    sync.Mutex
	calls int
}

func (*recordingExecutionProvider) ProviderID() contract4competios.ProviderID {
	return "chess-raiders-provider"
}
func (*recordingExecutionProvider) AdapterID() contract4competios.AdapterID { return "chess-raiders" }
func (*recordingExecutionProvider) GameID() string                          { return "chess-raiders" }
func (*recordingExecutionProvider) CallbackResource(id contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callbacks/" + string(id)}
}
func (*recordingExecutionProvider) IssueExecutionLaunchEnvelope(_ context.Context, request contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return contract4competios.ExecutionLaunchEnvelope{}, err
	}
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "recording-token", Method: "POST", Resource: "/executions", ContentType: "application/json", RawBody: raw}, nil
}
func (l *recordingExecutionProvider) LaunchRawExecution(_ context.Context, envelope contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	var request contract4competios.ExecutionRequest
	if err := json.Unmarshal(envelope.RawBody, &request); err != nil {
		return contract4competios.ExecutionReceipt{}, err
	}
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	return contract4competios.ExecutionReceipt{RequestID: request.ID, CommandID: request.CommandID, ProviderID: request.ProviderID, AdapterID: request.AdapterID, ProviderInstanceID: "recorded-game", Status: contract4competios.ReceiptAccepted}, nil
}
func (l *recordingExecutionProvider) Calls() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

type qualifiedRosterRaceScenario struct {
	correction       competios.QualifiedEventRosterCorrectionCommand
	launchRepository *gatedCompetitionRepository
	launchService    *competios.Service
	launcher         *recordingExecutionProvider
	competitionID    competios.CompetitionID
	contestID        competios.ContestID
	launchAt         time.Time
	correctionAt     time.Time
	originalRoster   competios.EventRosterSnapshot
}

// qualifiedRosterRaceFixture creates a real two-person event party, locks its
// competition entry and lineup through the public service, then exposes
// correction and launch commands against two independent repository instances.
// It deliberately stops before launch: a launched game already owns the exact
// player lineup and cannot safely be rewritten by Competios alone.
func qualifiedRosterRaceFixture(t testing.TB, left, right *Repository, id competios.CompetitionID) qualifiedRosterRaceScenario {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	service, err := competios.NewService(left, byeRoundTripPorts{}, permissiveTeamAuthority{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{})
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-"+string(id), competios.NewCompetitionInput{ID: id, Name: "Community Cup", OwnerSpaceID: "space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4}, ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}}, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	party := competios.Entry{ID: "party-entry", ParticipantID: "party", Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "creator"}, {UserID: "champion"}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "party-acceptance", AcceptedAt: now}}
	other := competios.Entry{ID: "other-entry", ParticipantID: "other", Kind: competios.ParticipantKindTeam, Roster: []competios.RosterMember{{UserID: "other"}}, Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "other-acceptance", AcceptedAt: now}}
	for _, input := range []struct {
		command string
		entry   competios.Entry
	}{{"enrol-party", party}, {"enrol-other", other}} {
		if _, err := service.Enroll(ctx, competition.ID, input.command, input.entry, now); err != nil {
			t.Fatal(err)
		}
	}
	initialQualification := competiostest.QualificationFixture("initial-qualified-roster-" + string(id))
	initialQualification.TargetCompetitionID = competition.ID
	initialQualification.RelationID = "old-relation"
	initialQualification.AuthorityEvidenceID = "authority"
	relation := assignPersistedQualification(t, left, initialQualification, now).Relation
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "lead", ExactCount: 1}, {Role: "qualifier", ExactCount: 1}}}
	old, err := competios.NewEventRosterSnapshot("old-roster", competition.ID, party.ParticipantID, "slot", policy, []competios.EventRosterMember{{UserID: "creator", Role: "lead", CreatorProgrammeRecordID: "creator-record"}, {UserID: "champion", Role: "qualifier", QualificationRelationID: relation.ID}}, now)
	if err != nil {
		t.Fatal(err)
	}
	old.EntryID = party.ID
	if _, err := left.UpdateQualificationState(ctx, competition.ID, func(state *competios.QualificationState) error {
		return state.EventRosters.Lock(old)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{party.ID, other.ID}, ActorUserID: "organiser"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	locked, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := locked.Stages[0].Contests[0]
	if _, err := service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, now, now.Add(2*time.Hour), now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	startsAt := now.Add(time.Minute)
	if _, err := service.ConfirmSchedule(ctx, competition.ID, "confirm", contest.ID, startsAt, now); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LockLineups(ctx, competition.ID, "lineups", contest.ID, []competios.LineupSnapshot{{EntryID: party.ID, Members: party.Roster}, {EntryID: other.ID, Members: other.Roster}}, now); err != nil {
		t.Fatal(err)
	}
	current, err := right.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := competios.NewEventRosterSnapshot("new-roster", competition.ID, party.ParticipantID, old.SlotID, policy, []competios.EventRosterMember{{UserID: "creator", Role: "lead", CreatorProgrammeRecordID: "creator-record"}, {UserID: "replacement", Role: "qualifier", QualificationRelationID: "new-relation"}}, old.LockedAt)
	if err != nil {
		t.Fatal(err)
	}
	replacement.EntryID = party.ID
	qualification := competios.QualificationCommand{CommandID: "correct", RelationID: "new-relation", TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: "creator-record", CreatorUserID: "creator", ChampionUserID: "replacement", Evidence: relation.Evidence, RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority", SupersedesID: relation.ID, CorrectionReason: "verified correction"}
	command := competios.QualifiedEventRosterCorrectionCommand{CommandID: qualification.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: qualification, SupersededRosterID: old.ID, ReplacementRoster: replacement, EntryID: party.ID}
	launchRepository := &gatedCompetitionRepository{Repository: right}
	launcher := &recordingExecutionProvider{}
	launchService, err := competios.NewService(launchRepository, byeRoundTripPorts{}, permissiveTeamAuthority{}, byeRoundTripPorts{}, byeRoundTripPorts{}, byeRoundTripPorts{}, launcher)
	if err != nil {
		t.Fatal(err)
	}
	return qualifiedRosterRaceScenario{
		correction: command, launchRepository: launchRepository, launchService: launchService, launcher: launcher, competitionID: competition.ID,
		contestID: contest.ID,
		launchAt:  now, correctionAt: startsAt.Add(-time.Second), originalRoster: old,
	}
}

func TestFirestoreEmulatorQualifiedRosterCorrectionAndStartBarriers(t *testing.T) {
	newClient := newFirestoreEmulatorClientFactory(t)
	client := newClient()
	left := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", client))
	right := New(dalgo2firestore.NewDatabase("competios-firestore-emulator", client))
	scenario := qualifiedRosterRaceFixture(t, left, right, "correction-wins")
	launchClaimed, allowLaunch := make(chan struct{}), make(chan struct{})
	var launchClaimOnce sync.Once
	scenario.launchRepository.beforeUpdate = func() {
		launchClaimOnce.Do(func() { close(launchClaimed); <-allowLaunch })
	}
	launchResult := make(chan error, 1)
	go func() {
		_, err := scenario.launchService.LaunchContest(context.Background(), scenario.competitionID, "launch-stale-lineup", scenario.contestID, scenario.launchAt)
		launchResult <- err
	}()
	<-launchClaimed
	// Launch has built a request from the old lineup but has not entered its
	// transaction. Correction commits first; the stale launch claim must then be
	// rejected before its request can reach the game adapter.
	if _, err := left.CorrectQualifiedEventRoster(context.Background(), scenario.correction, scenario.correctionAt); err != nil {
		t.Fatal(err)
	}
	close(allowLaunch)
	if err := <-launchResult; !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("stale launch after correction = %v", err)
	}
	if calls := scenario.launcher.Calls(); calls != 0 {
		t.Fatalf("stale launch reached game adapter %d times", calls)
	}
	state, err := left.GetQualificationState(context.Background(), scenario.correction.Qualification.TargetCompetitionID)
	if err != nil || len(state.Relations) != 2 || len(state.Receipts) != 2 || len(state.EventRosters.Snapshots) != 2 || len(state.Outbox) != 2 || state.Relations[1].SupersedesID != state.Relations[0].ID || state.EventRosters.Snapshot(scenario.originalRoster.ID) == nil || state.EventRosters.EffectiveSnapshot(scenario.correction.ReplacementRoster.ID) == nil {
		t.Fatalf("correction winner state = %+v, %v", state, err)
	}
	competition, err := left.Get(context.Background(), scenario.correction.Qualification.TargetCompetitionID)
	if err != nil || competition.Entries[0].Roster[1].UserID != "replacement" || competition.Stages[0].Contests[0].Lineups[0].Members[1].UserID != "replacement" || competition.Stages[0].Contests[0].ExecutionBinding != nil || competition.Stages[0].Contests[0].PendingExecution != nil {
		t.Fatalf("correction winner effective entry/lineup = %+v, %v", competition, err)
	}
	replay, err := left.CorrectQualifiedEventRoster(context.Background(), scenario.correction, scenario.correctionAt.Add(time.Second))
	if err != nil || !replay.Replayed {
		t.Fatalf("correction replay = %+v, %v", replay, err)
	}
	conflict := scenario.correction
	conflict.Qualification.ChampionUserID = "conflicting-person"
	if _, err := left.CorrectQualifiedEventRoster(context.Background(), conflict, scenario.correctionAt); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("conflicting correction reuse = %v", err)
	}

	launchFirst := qualifiedRosterRaceFixture(t, left, right, "launch-wins")
	allowLaunchCorrection := make(chan struct{})
	launchCorrectionResult := make(chan error, 1)
	go func() {
		<-allowLaunchCorrection
		_, err := left.CorrectQualifiedEventRoster(context.Background(), launchFirst.correction, launchFirst.correctionAt)
		launchCorrectionResult <- err
	}()
	// Both commands were formed from the same pre-launch version. Launch commits
	// the authoritative game lineup before releasing the stale correction claim.
	if _, err := launchFirst.launchService.LaunchContest(context.Background(), launchFirst.competitionID, "launch-first-command", launchFirst.contestID, launchFirst.launchAt); err != nil {
		t.Fatal(err)
	}
	if calls := launchFirst.launcher.Calls(); calls != 1 {
		t.Fatalf("winning launch reached game adapter %d times", calls)
	}
	close(allowLaunchCorrection)
	if err := <-launchCorrectionResult; !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("launch winner stale correction = %v", err)
	}

	// A caller that refreshes the aggregate version still cannot rewrite a game
	// lineup already handed to the adapter. That requires a separate adjudicated
	// game-level workflow; the qualification correction remains append-only.
	launched, err := left.Get(context.Background(), launchFirst.competitionID)
	if err != nil {
		t.Fatal(err)
	}
	postLaunch := launchFirst.correction
	postLaunch.ExpectedCompetitionVersion = launched.Version
	if _, err := left.CorrectQualifiedEventRoster(context.Background(), postLaunch, launchFirst.correctionAt.Add(time.Second)); !errors.Is(err, competios.ErrQualificationRosterCorrectionRequiresAdjudication) {
		t.Fatalf("fresh-version post-launch correction = %v", err)
	}
	contest := launched.Stages[0].Contests[0]
	if contest.ExecutionBinding == nil || contest.ExecutionBinding.Request.Profile.ParticipantScheduled == nil || len(contest.ExecutionBinding.Request.Profile.ParticipantScheduled.Slots) != 2 || len(contest.ExecutionBinding.Request.Profile.ParticipantScheduled.Slots[0].Participants) != 2 || contest.ExecutionBinding.Request.Profile.ParticipantScheduled.Slots[0].Participants[1] != "champion" {
		t.Fatalf("launch winner execution = %+v", contest.ExecutionBinding)
	}
}
