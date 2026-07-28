package dal4matchups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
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

func TestDraftRepositoryConformance(t *testing.T) {
	for _, violation := range matchupstest.CheckDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}, hook)
	}) {
		t.Error(violation)
	}
}

func TestSubmittedCompetitionReplayAndReadFailClosedWhenTermsAreTampered(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "tamper-owner", SpaceID: "tamper-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	start := matchups.StartOrResumeDraftCommand{CommandID: "tamper-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "tamper-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		t.Fatal(err)
	}
	submit := matchups.DraftSubmitCommand{CommandID: "tamper-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	submitted, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	competition, err := repository.Get(ctx, submitted.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	tamperedInput := matchups.NewCompetitionInput{
		ID: competition.ID, Name: "Tampered title", OwnerSpaceID: competition.OwnerSpaceID,
		GameID: competition.GameID, RulesetVersion: competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind, Visibility: competition.Visibility,
		EnrollmentPolicy: competition.EnrollmentPolicy, Format: competition.Format,
		RosterPolicy: competition.RosterPolicy, CreatedAt: competition.CreatedAt,
	}
	tampered, err := matchups.NewCompetitionFromDraftSubmission(tamperedInput, submit.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	persisted, chunks, err := encodeCompetition(tampered)
	if err != nil {
		t.Fatal(err)
	}
	persisted.SourceDraftID = start.DraftID
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedCompetitionEntry(tampered.ID)
		*entry.Data = persisted
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		for index, data := range chunks {
			chunk := newPersistedCompetitionChunkEntry(tampered.ID, index)
			chunk.Data.Data = data
			if err := tx.Set(ctx, chunk.Record); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour)); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("replayed SubmitDraft() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Get() error = %v, want ErrInvalidCompetition", err)
	}
	if _, err := repository.Update(ctx, submitted.CompetitionID, func(*matchups.Competition) error { return nil }); !errors.Is(err, matchups.ErrInvalidCompetition) {
		t.Fatalf("Update() error = %v, want ErrInvalidCompetition", err)
	}
}

func TestLegacySourceLessDraftCompetitionFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	competition := testCompetition(t)
	competition.ID = matchups.DraftCompetitionID("legacy-source-less")
	persisted, chunks, err := encodeCompetition(competition)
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

func TestDraftPayloadRoundTripsAcrossChunks(t *testing.T) {
	createdAt := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
		ID: "chunked-draft", OwnerSubject: "owner", OwnerSpaceID: "space", RulesetVersion: "v1", CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := matchups.DraftPrincipal{Subject: "owner", SpaceID: "space"}
	for index := range 1_200 {
		title := deterministicText(index, 180)
		if _, err := draft.Update(matchups.DraftUpdateCommand{
			CommandID: fmt.Sprintf("payload-%04d", index), Principal: principal, Target: draft.ID,
			ExpectedAggregateVersion: draft.AggregateVersion, Patch: matchups.DraftPatch{Title: &title},
		}, createdAt.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatalf("update %d: %v", index, err)
		}
	}
	manifest, chunks, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ChunkCount < 2 || len(chunks) != manifest.ChunkCount {
		t.Fatalf("draft chunks = %d/%d, want multiple", len(chunks), manifest.ChunkCount)
	}
	var decoded matchups.Draft
	if err := decodeDraftPayload(manifest, chunks, maxDraftJSONBytes, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("decoded draft validation: %v", err)
	}
	if !reflect.DeepEqual(&decoded, draft) {
		t.Fatal("multi-chunk draft did not round trip")
	}
}

func TestDraftStorageShapeAndTamperFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "storage-owner", SpaceID: "storage-space"}
	command := matchups.StartOrResumeDraftCommand{CommandID: "storage-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "storage-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(draftKey(command.DraftID).ID), hashedDraftStorageID("draft", string(command.DraftID)); got != want {
		t.Fatalf("draft storage ID = %q, want safe hash %q", got, want)
	}
	entry := newPersistedDraftEntry(command.DraftID)
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Get(ctx, entry.Record); err != nil {
			return err
		}
		if entry.Data.DraftID != command.DraftID || entry.Data.OwnerSubject != principal.Subject || entry.Data.OwnerSpaceID != principal.SpaceID || entry.Data.GameID != command.GameID {
			return fmt.Errorf("stored natural key = %+v", entry.Data)
		}
		entry.Data.OwnerSubject = "tampered-owner"
		return tx.Set(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetDraft(ctx, principal, command.DraftID, time.Date(2026, 7, 28, 13, 0, 0, 0, time.UTC)); !errors.Is(err, matchups.ErrInvalidDraft) {
		t.Fatalf("tampered GetDraft error = %v, want ErrInvalidDraft", err)
	}
}

func TestStartReceiptPinsActiveDraftRuleset(t *testing.T) {
	ctx := context.Background()
	db := dalgo2memory.NewDB()
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "ruleset-owner", SpaceID: "ruleset-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	first := matchups.StartOrResumeDraftCommand{
		CommandID:      "ruleset-first",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "pinned-v1",
		DraftID:        "ruleset-primary",
	}
	if _, err := repository.StartOrResumeDraft(ctx, first, now); err != nil {
		t.Fatal(err)
	}
	resume := matchups.StartOrResumeDraftCommand{
		CommandID:      "ruleset-resume",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "provider-v2",
		DraftID:        "ruleset-unused-candidate",
	}
	outcome, err := repository.StartOrResumeDraft(ctx, resume, now.Add(time.Minute))
	if err != nil || outcome.DraftID != first.DraftID {
		t.Fatalf("resume outcome = %+v, %v", outcome, err)
	}
	resume.RulesetVersion = "provider-v3"
	replayed, err := repository.StartOrResumeDraft(ctx, resume, now.Add(2*time.Minute))
	if err != nil || !replayed.Replayed || replayed.DraftID != first.DraftID {
		t.Fatalf("ruleset-race replay = %+v, %v", replayed, err)
	}
	var receipt *matchups.DraftStartReceipt
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		receipt, _, loadErr = loadDraftStartReceipt(ctx, tx, principal, resume.GameID, resume.CommandID)
		return loadErr
	}); err != nil {
		t.Fatal(err)
	}
	canonical := resume
	canonical.RulesetVersion = first.RulesetVersion
	if receipt == nil || matchups.ValidateDraftStartReceipt(canonical, *receipt) != nil {
		t.Fatalf("stored receipt is not pinned to active ruleset: %+v", receipt)
	}
}

func TestDraftOwnerIndexPreservesHistoryBeyondOnePage(t *testing.T) {
	ctx := context.Background()
	db := rollbackOnCallbackErrorDB{DB: dalgo2memory.NewDB()}
	repository := New(db)
	principal := matchups.DraftPrincipal{Subject: "paged-owner", SpaceID: "paged-space"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	const closedDrafts = maxDraftsPerOwnerPage + 17
	for index := range closedDrafts {
		start := matchups.StartOrResumeDraftCommand{
			CommandID:      fmt.Sprintf("paged-start-%02d", index),
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        matchups.DraftID(fmt.Sprintf("paged-draft-%02d", index)),
		}
		startedAt := now.Add(time.Duration(index) * time.Hour)
		if _, err := repository.StartOrResumeDraft(ctx, start, startedAt); err != nil {
			t.Fatalf("start %d: %v", index, err)
		}
		if _, err := repository.AbandonDraft(ctx, matchups.DraftAbandonCommand{
			CommandID:                fmt.Sprintf("paged-abandon-%02d", index),
			Principal:                principal,
			Target:                   start.DraftID,
			ExpectedAggregateVersion: 1,
		}, startedAt.Add(time.Minute)); err != nil {
			t.Fatalf("abandon %d: %v", index, err)
		}
	}
	active := matchups.StartOrResumeDraftCommand{
		CommandID:      "paged-active-start",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "paged-active-draft",
	}
	if _, err := repository.StartOrResumeDraft(ctx, active, now.Add(closedDrafts*time.Hour)); err != nil {
		t.Fatal(err)
	}
	drafts, err := repository.ListDrafts(ctx, principal, now.Add(closedDrafts*time.Hour+time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(drafts), closedDrafts+1; got != want {
		t.Fatalf("ListDrafts() count = %d, want all %d historical drafts", got, want)
	}
	var index persistedDraftOwnerIndex
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var exists bool
		var loadErr error
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, principal)
		if loadErr == nil && !exists {
			return errors.New("owner index not found")
		}
		return loadErr
	}); err != nil {
		t.Fatal(err)
	}
	if index.PageCount < 2 || index.DraftCount != int64(closedDrafts+1) {
		t.Fatalf("paged owner index = %+v", index)
	}
}

func TestDraftTransactionRollbackThenRetry(t *testing.T) {
	ctx := context.Background()
	injected := errors.New("rollback before draft write")
	fail := true
	repository := NewWithDraftFailureHook(dalgo2memory.NewDB(), func(point string) error {
		if fail && point == draftManifestSetPoint() {
			return injected
		}
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "rollback-owner", SpaceID: "rollback-space"}
	command := matchups.StartOrResumeDraftCommand{CommandID: "rollback-start", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "rollback-draft"}
	if _, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)); !errors.Is(err, injected) {
		t.Fatalf("injected start error = %v", err)
	}
	fail = false
	outcome, err := repository.StartOrResumeDraft(ctx, command, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || outcome.Replayed || outcome.DraftID != command.DraftID {
		t.Fatalf("retry outcome = %+v, %v", outcome, err)
	}
	drafts, err := repository.ListDrafts(ctx, principal, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || len(drafts) != 1 || drafts[0].ID != command.DraftID {
		t.Fatalf("rollback/retry drafts = %+v, %v", drafts, err)
	}
}

func TestDraftFailureHooksNameEveryPhysicalWrite(t *testing.T) {
	ctx := context.Background()
	var points []string
	repository := NewWithDraftFailureHook(dalgo2memory.NewDB(), func(point string) error {
		points = append(points, point)
		return nil
	})
	principal := matchups.DraftPrincipal{Subject: "hook-owner", SpaceID: "hook-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	draft, err := matchups.NewChessRaidersDraft(matchups.NewDraftInput{
		ID: "hook-draft", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID,
		RulesetVersion: "v1", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	competition := testCompetition(t)
	if err := repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := writeDraft(ctx, tx, draft, persistedDraftRecord{persistedDraftPayload: persistedDraftPayload{ChunkCount: 2}}, true, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, principal, draft.GameID, draft.ID, repository.failDraft); err != nil {
			return err
		}
		if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, repository.failDraft); err != nil {
			return err
		}
		receipt := matchups.DraftStartReceipt{CommandID: "hook-receipt", Fingerprint: "receipt", CanonicalPayload: []byte(`{}`), Outcome: matchups.StartOrResumeDraftOutcome{DraftID: draft.ID}, ProcessedAt: now}
		if err := writeDraftStartReceipt(ctx, tx, principal, draft.GameID, receipt, repository.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftOwnerPage(ctx, tx, principal, 0, []matchups.DraftID{draft.ID}, persistedDraftOwnerPage{persistedDraftPayload: persistedDraftPayload{ChunkCount: 2}}, true, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, principal, persistedDraftOwnerIndex{SchemaVersion: draftOwnerSchemaVersion, Subject: principal.Subject, SpaceID: principal.SpaceID, PageCount: 1, DraftCount: 1, Revision: 1}, repository.failDraft)
	}); err != nil {
		t.Fatal(err)
	}

	seen := make(map[string]bool, len(points))
	for _, point := range points {
		seen[point] = true
	}
	for _, point := range []string{
		draftManifestSetPoint(), draftChunkSetPoint(0), draftChunkDeletePoint(1),
		draftSlotSetPoint(), draftSlotDeletePoint(),
		draftReceiptManifestSetPoint(), draftReceiptChunkSetPoint(0),
		submittedCompetitionManifestSetPoint(), submittedCompetitionChunkSetPoint(0),
		draftOwnerPageManifestSetPoint(), draftOwnerPageChunkSetPoint(0),
		draftOwnerIndexSetPoint(),
	} {
		if !seen[point] {
			t.Errorf("physical write did not emit failure point %q; got %v", point, points)
		}
	}
}

func TestDraftContentionCommitsOnePrimaryDraft(t *testing.T) {
	ctx := context.Background()
	repository := New(dalgo2memory.NewDB())
	principal := matchups.DraftPrincipal{Subject: "contention-owner", SpaceID: "contention-space"}
	const contenders = 32
	results := make(chan matchups.StartOrResumeDraftOutcome, contenders)
	errors := make(chan error, contenders)
	var wait sync.WaitGroup
	for index := range contenders {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			outcome, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{CommandID: fmt.Sprintf("contention-%d", index), Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: matchups.DraftID(fmt.Sprintf("contention-candidate-%d", index))}, time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC))
			if err != nil {
				errors <- err
				return
			}
			results <- outcome
		}(index)
	}
	wait.Wait()
	close(results)
	close(errors)
	successfulCommits := 0
	var committedDraftID matchups.DraftID
	for outcome := range results {
		successfulCommits++
		if committedDraftID == "" {
			committedDraftID = outcome.DraftID
		} else if committedDraftID != outcome.DraftID {
			t.Fatalf("contenders committed %q and %q", committedDraftID, outcome.DraftID)
		}
	}
	for err := range errors {
		t.Errorf("contention start: %v", err)
	}
	if successfulCommits == 0 {
		t.Fatal("no contention command committed")
	}
	drafts, err := repository.ListDrafts(ctx, principal, time.Date(2026, 7, 28, 12, 1, 0, 0, time.UTC))
	if err != nil || len(drafts) != 1 || drafts[0].ID != committedDraftID {
		t.Fatalf("committed primary drafts = %+v, %v", drafts, err)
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
