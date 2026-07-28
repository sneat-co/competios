package dal4matchups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

func TestRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New(dalgo2memory.NewDB())
	}) {
		t.Error(violation)
	}
}

func TestCompetitionEnvelopeRoundTrip(t *testing.T) {
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.SchemaVersion != persistedCompetitionSchemaVersion ||
		persisted.Encoding != persistedCompetitionEncoding ||
		persisted.ChunkCount != len(chunks) ||
		len(chunks) == 0 {
		t.Fatalf("unexpected persisted competition: %+v", persisted)
	}

	data, err := json.Marshal(persisted)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 5 ||
		fields["schemaVersion"] == nil ||
		fields["encoding"] == nil ||
		fields["chunkCount"] == nil ||
		fields["payloadSize"] == nil ||
		fields["payloadSHA256"] == nil {
		t.Fatalf("persisted envelope fields = %#v", fields)
	}

	decoded, err := decodeCompetition(competition.ID, persisted, chunks)
	if err != nil {
		t.Fatal(err)
	}
	want, err := matchups.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("round trip mismatch:\n got: %#v\nwant: %#v", decoded, want)
	}
}

func TestRepositoryRoundTripsCompetitionLargerThanFirestoreDocumentLimit(t *testing.T) {
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "large-cup",
		Name:             "Large Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  matchups.ParticipantKindTeam,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 8,
		},
		RosterPolicy: matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for entryIndex := range 256 {
		entry := matchups.Entry{
			ID:            matchups.EntryID(fmt.Sprintf("entry-%03d", entryIndex)),
			ParticipantID: matchups.ParticipantID(fmt.Sprintf("team-%03d", entryIndex)),
			Kind:          matchups.ParticipantKindTeam,
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "captain",
				ActorRole:   "captain",
				EvidenceID:  "authority",
				AcceptedAt:  competition.CreatedAt,
			},
		}
		for memberIndex := range 8 {
			entry.Roster = append(entry.Roster, matchups.RosterMember{
				UserID: fmt.Sprintf(
					"user-%03d-%d-%s",
					entryIndex,
					memberIndex,
					deterministicText(entryIndex*8+memberIndex, 600),
				),
			})
		}
		competition.Entries = append(competition.Entries, entry)
	}
	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	const firestoreDocumentLimit = 1_048_576
	if len(raw) <= firestoreDocumentLimit {
		t.Fatalf("test aggregate JSON = %d bytes, want over Firestore document limit", len(raw))
	}
	manifest, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ChunkCount != len(chunks) || len(chunks) < 2 {
		t.Fatalf("large aggregate chunks = %d/%d, want multiple", manifest.ChunkCount, len(chunks))
	}

	repository := New(dalgo2memory.NewDB())
	ctx := context.Background()
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := matchups.CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, want) {
		t.Fatal("large chunked competition did not round trip")
	}
}

func deterministicText(seed, length int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	value := uint64(seed + 1)
	result := make([]byte, length)
	for index := range result {
		value ^= value << 13
		value ^= value >> 7
		value ^= value << 17
		result[index] = alphabet[value%uint64(len(alphabet))]
	}
	return string(result)
}

func TestRepositoryRejectsUnsupportedPersistedSchema(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	persisted.SchemaVersion++
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, competition.ID); err == nil {
		t.Fatal("Get() error = nil, want unsupported schema version error")
	}
}

func TestRepositoryRejectsMalformedPersistedAggregate(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	entry := newPersistedCompetitionEntry("malformed")
	*entry.Data = persistedCompetitionRecord{SchemaVersion: persistedCompetitionSchemaVersion}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, "malformed"); err == nil {
		t.Fatal("Get() error = nil, want malformed-manifest error")
	}
}

func TestRepositoryRejectsSemanticallyMalformedPersistedAggregate(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	competition := testCompetition(t)
	competition.Entries = []matchups.Entry{
		{
			ID:            "entry-1",
			ParticipantID: "participant-1",
			Kind:          matchups.ParticipantKindTeam,
			Roster:        []matchups.RosterMember{{UserID: "user-1"}},
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "user-1",
				ActorRole:   "captain",
				EvidenceID:  "authority-1",
				AcceptedAt:  competition.CreatedAt,
			},
		},
		{
			ID:            "entry-2",
			ParticipantID: "participant-1", // Deliberately duplicates entry-1.
			Kind:          matchups.ParticipantKindTeam,
			Roster:        []matchups.RosterMember{{UserID: "user-2"}},
			Acceptance: matchups.EntryAcceptance{
				ActorUserID: "user-2",
				ActorRole:   "captain",
				EvidenceID:  "authority-2",
				AcceptedAt:  competition.CreatedAt,
			},
		},
	}
	competition.ParticipantKind = matchups.ParticipantKindTeam
	competition.RosterPolicy = matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}
	payload, err := json.Marshal(competition) // Deliberately bypass encodeCompetition.
	if err != nil {
		t.Fatal(err)
	}
	persisted, chunks, err := encodeCompetitionJSON(competition.ID, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePersistedCompetition(ctx, db, competition.ID, persisted, chunks); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
}

func writePersistedCompetition(
	ctx context.Context,
	db dal.DB,
	competitionID matchups.CompetitionID,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedCompetitionEntry(competitionID)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunkEntry := newPersistedCompetitionChunkEntry(competitionID, index)
			chunkEntry.Data.Data = data
			if err := tx.Set(ctx, chunkEntry.Record); err != nil {
				return err
			}
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func TestRepositoryRejectsUnsafeIDsBeforeDatabaseAccess(t *testing.T) {
	ctx := context.Background()
	repository := New(nil)
	for _, id := range []matchups.CompetitionID{"", "a/b", "a%2Fb"} {
		competition := testCompetition(t)
		competition.ID = id
		if err := repository.Create(ctx, competition); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Create(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Get(ctx, id); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Get(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
		if _, err := repository.Update(ctx, id, func(*matchups.Competition) error {
			return nil
		}); !errors.Is(err, matchups.ErrInvalidCompetition) {
			t.Fatalf("Update(%q) error = %v, want ErrInvalidCompetition", id, err)
		}
	}
}

func TestRepositoryRejectsMissingDatabase(t *testing.T) {
	ctx := context.Background()
	repository := New(nil)
	competition := testCompetition(t)

	if err := repository.Create(ctx, competition); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Create() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Get(ctx, competition.ID); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Get() error = %v, want ErrPortNotConfigured", err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(*matchups.Competition) error {
		return nil
	}); !errors.Is(err, matchups.ErrPortNotConfigured) {
		t.Fatalf("Update() error = %v, want ErrPortNotConfigured", err)
	}
}

func TestRepositoryRejectsCallbackIdentityChange(t *testing.T) {
	ctx := context.Background()
	repository := New(dalgo2memory.NewDB())
	competition := testCompetition(t)
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
		candidate.ID = "different"
		return nil
	}); err == nil {
		t.Fatal("Update() error = nil, want changed aggregate ID rejection")
	}
	stored, err := repository.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != competition.ID {
		t.Fatalf("stored competition ID = %q, want %q", stored.ID, competition.ID)
	}
}

func TestRepositoryUpdateDoesNotReturnProvisionalAggregateAfterCommitFailure(t *testing.T) {
	ctx := context.Background()
	backingDB := dalgo2memory.NewDB()
	competition := testCompetition(t)
	if err := New(backingDB).Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	commitErr := errors.New("commit failed")
	repository := New(commitFailingDB{DB: backingDB, commitErr: commitErr})

	result, err := repository.Update(ctx, competition.ID, func(candidate *matchups.Competition) error {
		candidate.Name = "Provisional name"
		return nil
	})
	if !errors.Is(err, commitErr) {
		t.Fatalf("Update() error = %v, want commit failure", err)
	}
	if result != nil {
		t.Fatalf("Update() result = %+v, want nil when commit fails", result)
	}
}

// commitFailingDB invokes the callback against a real transactional adapter
// then returns a deterministic outer error. That is the repository-visible
// shape of a commit/network failure: callback success is not a commit success.
type commitFailingDB struct {
	dal.DB
	commitErr error
}

func (db commitFailingDB) RunReadwriteTransaction(
	ctx context.Context,
	worker dal.RWTxWorker,
	options ...dal.TransactionOption,
) error {
	if err := db.DB.RunReadwriteTransaction(ctx, worker, options...); err != nil {
		return err
	}
	return db.commitErr
}

func testCompetition(t *testing.T) *matchups.Competition {
	t.Helper()
	competition, err := matchups.NewCompetition(matchups.NewCompetitionInput{
		ID:               "dalgo-cup",
		Name:             "DALgo Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "v1",
		ParticipantKind:  matchups.ParticipantKindTeam,
		Visibility:       matchups.VisibilityUnlisted,
		EnrollmentPolicy: matchups.EnrollmentPolicyInviteOnly,
		Format: matchups.Format{
			Kind:           matchups.FormatKindFixedKnockout,
			KnockoutRounds: 2,
		},
		RosterPolicy: matchups.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8},
		CreatedAt:    time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return competition
}
