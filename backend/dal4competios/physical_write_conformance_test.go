package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
)

// TestPhysicalWriteRollbackConformance is deliberately run both against the
// rollback-on-callback-error memory wrapper and the real Firestore emulator.
// Every emitted physical point is failed after the transaction has staged all
// earlier writes, then retried and read through the public repository API.
func TestPhysicalWriteRollbackConformance(t *testing.T) {
	runPhysicalWriteRollbackConformance(t, func() dal.DB {
		return rollbackOnCallbackErrorDB{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())}
	})
}

func runPhysicalWriteRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	runDraftChunkRollbackConformance(t, newDB)
	runOwnerPageRollbackConformance(t, newDB)
	runCompetitionCreateRollbackConformance(t, newDB)
	runCompetitionShrinkRollbackConformance(t, newDB)
}

func runDraftChunkRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "physical-draft-owner", SpaceID: "physical-draft-space"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	large := physicalMultiChunkDraft(t, "physical-large-draft", principal, now, 2400)
	small := physicalMultiChunkDraft(t, large.ID, principal, now, 1200)

	points := discoverPhysicalPoints(t, newDB, func(repository *Repository, previous persistedDraftRecord) error {
		return replacePersistedDraft(ctx, repository, small, previous)
	}, func(repository *Repository) persistedDraftRecord {
		return seedPhysicalDraft(t, repository, large, principal)
	})
	if !containsPhysicalPoint(points, draftManifestSetPoint()) ||
		!containsPhysicalPoint(points, draftChunkSetPoint(1)) ||
		!containsPhysicalPoint(points, draftChunkDeletePoint(2)) {
		t.Fatalf("draft shrinking points = %v, want manifest, later chunk, and stale-chunk delete", points)
	}

	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			failure := errors.New("injected physical draft write failure")
			var target string
			var seen []string
			repository := NewWithDraftFailureHook(newDB(), func(actual string) error {
				seen = append(seen, actual)
				if actual == target {
					return failure
				}
				return nil
			})
			previous := seedPhysicalDraft(t, repository, large, principal)
			seen = nil
			target = point
			if err := replacePersistedDraft(ctx, repository, small, previous); !errors.Is(err, failure) {
				t.Fatalf("replace at %s error = %v, want injected failure", point, err)
			}
			assertPhysicalFaultTrace(t, point, seen)
			stored, err := repository.GetDraft(ctx, principal, large.ID, now.Add(time.Hour))
			if err != nil || !reflect.DeepEqual(stored, large) {
				t.Fatalf("replace at %s left partial draft = %#v, %v", point, stored, err)
			}
			target = ""
			if err := replacePersistedDraft(ctx, repository, small, previous); err != nil {
				t.Fatalf("retry at %s: %v", point, err)
			}
			stored, err = repository.GetDraft(ctx, principal, small.ID, now.Add(time.Hour))
			if err != nil || !reflect.DeepEqual(stored, small) {
				t.Fatalf("retry at %s draft = %#v, %v", point, stored, err)
			}
		})
	}
}

func runOwnerPageRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "physical-owner-page-owner", SpaceID: "physical-owner-page-space"}
	oldIDs := []competios.DraftID{"owner-page-old"}
	newIDs := []competios.DraftID{"owner-page-new"}
	oldManifest, _, err := encodeDraftPayload(oldIDs, 64*1024)
	if err != nil || oldManifest.ChunkCount != 1 {
		t.Fatalf("valid owner page must use exactly one chunk: %+v, %v", oldManifest, err)
	}

	discoverDB := newDB()
	discover := NewWithDraftFailureHook(discoverDB, nil)
	if err := seedOwnerPage(ctx, discover, principal, oldIDs); err != nil {
		t.Fatalf("seed owner page discovery: %v", err)
	}
	var points []string
	discover.draftFailureHook = func(point string) error { points = append(points, point); return nil }
	if err := replaceOwnerPage(ctx, discover, principal, newIDs, oldManifest); err != nil {
		t.Fatalf("discover owner page writes: %v", err)
	}
	points = uniquePhysicalPoints(points)
	if !reflect.DeepEqual(points, []string{draftOwnerPageManifestSetPoint(), draftOwnerPageChunkSetPoint(0)}) {
		t.Fatalf("owner-page reachable physical points = %v", points)
	}

	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			failure := errors.New("injected owner-page physical write failure")
			var target string
			var seen []string
			repository := NewWithDraftFailureHook(newDB(), func(actual string) error {
				seen = append(seen, actual)
				if actual == target {
					return failure
				}
				return nil
			})
			if err := seedOwnerPage(ctx, repository, principal, oldIDs); err != nil {
				t.Fatal(err)
			}
			seen = nil
			target = point
			if err := replaceOwnerPage(ctx, repository, principal, newIDs, oldManifest); !errors.Is(err, failure) {
				t.Fatalf("owner page at %s error = %v", point, err)
			}
			assertPhysicalFaultTrace(t, point, seen)
			assertOwnerPageIDs(t, repository.DB, principal, oldIDs)
			target = ""
			if err := replaceOwnerPage(ctx, repository, principal, newIDs, oldManifest); err != nil {
				t.Fatalf("owner page retry at %s: %v", point, err)
			}
			assertOwnerPageIDs(t, repository.DB, principal, newIDs)
		})
	}
}

func runCompetitionCreateRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	competition := physicalMultiChunkCompetition(t, "physical-create-cup")
	points := discoverCompetitionCreatePoints(t, newDB, competition)
	if !containsPhysicalPoint(points, competitionManifestInsertPoint()) || !containsPhysicalPoint(points, competitionChunkInsertPoint(1)) {
		t.Fatalf("competition Create points = %v, want manifest and later chunk insert", points)
	}
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			failure := errors.New("injected competition Create failure")
			var target string
			var seen []string
			repository := NewWithDraftFailureHook(newDB(), func(actual string) error {
				seen = append(seen, actual)
				if actual == target {
					return failure
				}
				return nil
			})
			target = point
			err := repository.Create(ctx, competition)
			if !errors.Is(err, failure) {
				t.Fatalf("Create at %s error = %v, want injected failure", point, err)
			}
			assertPhysicalFaultTrace(t, point, seen)
			target = ""
			stored, getErr := repository.Get(ctx, competition.ID)
			if point == responseAfterCommit {
				if getErr != nil || !samePersistedCompetition(stored, competition) {
					t.Fatalf("Create at %s did not commit canonical competition: id=%q, %v", point, competitionID(stored), getErr)
				}
				if retryErr := repository.Create(ctx, competition); !errors.Is(retryErr, competios.ErrCompetitionAlreadyExists) {
					t.Fatalf("Create retry after %s = %v", point, retryErr)
				}
				return
			}
			if !errors.Is(getErr, competios.ErrCompetitionNotFound) {
				t.Fatalf("Create at %s left partial competition = id=%q, %v", point, competitionID(stored), getErr)
			}
			if retryErr := repository.Create(ctx, competition); retryErr != nil {
				t.Fatalf("Create retry at %s: %v", point, retryErr)
			}
			stored, getErr = repository.Get(ctx, competition.ID)
			if getErr != nil || !samePersistedCompetition(stored, competition) {
				t.Fatalf("Create retry at %s = id=%q, %v", point, competitionID(stored), getErr)
			}
		})
	}
}

func runCompetitionShrinkRollbackConformance(t *testing.T, newDB func() dal.DB) {
	t.Helper()
	ctx := context.Background()
	large := physicalMultiChunkCompetition(t, "physical-update-cup")
	small, err := competios.CloneCompetition(large)
	if err != nil {
		t.Fatal(err)
	}
	small.Name = "Physical shrink cup"
	small.Entries = append([]competios.Entry(nil), small.Entries[:80]...)
	if err := small.Validate(); err != nil {
		t.Fatalf("small competition invalid: %v", err)
	}
	points := discoverCompetitionUpdatePoints(t, newDB, large, small)
	if !containsPhysicalPoint(points, submittedCompetitionManifestSetPoint()) ||
		!containsPhysicalPoint(points, submittedCompetitionChunkSetPoint(1)) ||
		!containsPhysicalPoint(points, competitionChunkDeletePoint(2)) {
		t.Fatalf("competition Update points = %v, want manifest, later set, and stale-chunk delete", points)
	}
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			failure := errors.New("injected competition Update failure")
			var target string
			var seen []string
			repository := NewWithDraftFailureHook(newDB(), func(actual string) error {
				seen = append(seen, actual)
				if actual == target {
					return failure
				}
				return nil
			})
			if err := repository.Create(ctx, large); err != nil {
				t.Fatalf("seed competition: %v", err)
			}
			target = point
			_, err := replaceCompetition(ctx, repository, small)
			if !errors.Is(err, failure) {
				t.Fatalf("Update at %s error = %v, want injected failure", point, err)
			}
			assertPhysicalFaultTrace(t, point, seen)
			target = ""
			stored, getErr := repository.Get(ctx, large.ID)
			if point == responseAfterCommit {
				if getErr != nil || !samePersistedCompetition(stored, small) {
					t.Fatalf("Update at %s did not commit canonical competition: id=%q, %v", point, competitionID(stored), getErr)
				}
			} else if getErr != nil || !samePersistedCompetition(stored, large) {
				t.Fatalf("Update at %s left partial competition = id=%q, %v", point, competitionID(stored), getErr)
			}
			if _, retryErr := replaceCompetition(ctx, repository, small); retryErr != nil {
				t.Fatalf("Update retry at %s: %v", point, retryErr)
			}
			stored, getErr = repository.Get(ctx, small.ID)
			if getErr != nil || !samePersistedCompetition(stored, small) {
				t.Fatalf("Update retry at %s = id=%q, %v", point, competitionID(stored), getErr)
			}
		})
	}
}

func physicalMultiChunkDraft(t testing.TB, id competios.DraftID, principal competios.DraftPrincipal, now time.Time, receipts int) *competios.Draft {
	t.Helper()
	draft, err := competios.NewChessRaidersDraft(competios.NewDraftInput{ID: id, OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: "v1", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	for index := range receipts {
		title := deterministicText(index, 180)
		if _, err := draft.Update(competios.DraftUpdateCommand{CommandID: fmt.Sprintf("physical-draft-%04d", index), Principal: principal, Target: id, ExpectedAggregateVersion: draft.AggregateVersion, Patch: competios.DraftPatch{Title: &title}}, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			t.Fatalf("grow draft at %d: %v", index, err)
		}
	}
	manifest, _, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil || manifest.ChunkCount < 2 {
		t.Fatalf("large draft chunks = %d, %v", manifest.ChunkCount, err)
	}
	return draft
}

func physicalMultiChunkCompetition(t testing.TB, id competios.CompetitionID) *competios.Competition {
	t.Helper()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{ID: id, Name: "Physical chunk cup", OwnerSpaceID: "physical-space", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 8}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}, CreatedAt: time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	for entryIndex := range 160 {
		entry := competios.Entry{ID: competios.EntryID(fmt.Sprintf("physical-entry-%03d", entryIndex)), ParticipantID: competios.ParticipantID(fmt.Sprintf("physical-team-%03d", entryIndex)), Kind: competios.ParticipantKindTeam, Acceptance: competios.EntryAcceptance{ActorUserID: "captain", ActorRole: "captain", EvidenceID: "authority", AcceptedAt: competition.CreatedAt}}
		for memberIndex := range 8 {
			entry.Roster = append(entry.Roster, competios.RosterMember{UserID: fmt.Sprintf("physical-user-%03d-%d-%s", entryIndex, memberIndex, deterministicText(entryIndex*8+memberIndex, 600))})
		}
		competition.Entries = append(competition.Entries, entry)
	}
	manifest, _, err := encodeCompetition(competition)
	if err != nil || manifest.ChunkCount < 2 {
		t.Fatalf("large competition chunks = %d, %v", manifest.ChunkCount, err)
	}
	return competition
}

func seedPhysicalDraft(t testing.TB, repository *Repository, draft *competios.Draft, principal competios.DraftPrincipal) persistedDraftRecord {
	t.Helper()
	manifest, _, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		t.Fatal(err)
	}
	previous := persistedDraftRecord{persistedDraftPayload: manifest, DraftID: draft.ID, OwnerSubject: draft.OwnerSubject, OwnerSpaceID: draft.OwnerSpaceID, GameID: draft.GameID, OwnerPage: 0}
	ctx := context.Background()
	if err := repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := writeDraft(ctx, tx, draft, persistedDraftRecord{OwnerPage: 0}, false, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, competios.AuthenticatedDraftOwner(principal), draft.GameID, draft.ID, repository.failDraft); err != nil {
			return err
		}
		if err := writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, []competios.DraftID{draft.ID}, persistedDraftOwnerPage{}, false, repository.failDraft); err != nil {
			return err
		}
		return writeDraftOwnerIndex(ctx, tx, competios.AuthenticatedDraftOwner(principal), persistedDraftOwnerIndex{SchemaVersion: draftOwnerSchemaVersion, Subject: principal.Subject, SpaceID: principal.SpaceID, PageCount: 1, DraftCount: 1, Revision: 1}, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	return previous
}

func replacePersistedDraft(ctx context.Context, repository *Repository, draft *competios.Draft, previous persistedDraftRecord) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := writeDraft(ctx, tx, draft, previous, true, repository.failDraft); err != nil {
			return err
		}
		return repository.finishDraftCommit()
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func seedOwnerPage(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, ids []competios.DraftID) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, ids, persistedDraftOwnerPage{}, false, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func replaceOwnerPage(ctx context.Context, repository *Repository, principal competios.DraftPrincipal, ids []competios.DraftID, previous persistedDraftPayload) error {
	return repository.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0, ids, persistedDraftOwnerPage{persistedDraftPayload: previous}, true, repository.failDraft)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func assertOwnerPageIDs(t testing.TB, db dal.DB, principal competios.DraftPrincipal, want []competios.DraftID) {
	t.Helper()
	var got []competios.DraftID
	err := db.RunReadonlyTransaction(context.Background(), func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		got, _, _, err = loadDraftOwnerPage(ctx, tx, competios.AuthenticatedDraftOwner(principal), 0)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("owner page = %#v, %v; want %#v", got, err, want)
	}
}

func discoverPhysicalPoints(t testing.TB, newDB func() dal.DB, apply func(*Repository, persistedDraftRecord) error, seed func(*Repository) persistedDraftRecord) []string {
	t.Helper()
	var points []string
	repository := NewWithDraftFailureHook(newDB(), nil)
	previous := seed(repository)
	repository.draftFailureHook = func(point string) error { points = append(points, point); return nil }
	if err := apply(repository, previous); err != nil {
		t.Fatal(err)
	}
	return uniquePhysicalPoints(points)
}

func discoverCompetitionCreatePoints(t testing.TB, newDB func() dal.DB, competition *competios.Competition) []string {
	t.Helper()
	var points []string
	repository := NewWithDraftFailureHook(newDB(), func(point string) error { points = append(points, point); return nil })
	if err := repository.Create(context.Background(), competition); err != nil {
		t.Fatal(err)
	}
	return uniquePhysicalPoints(points)
}

func discoverCompetitionUpdatePoints(t testing.TB, newDB func() dal.DB, large, small *competios.Competition) []string {
	t.Helper()
	var points []string
	repository := NewWithDraftFailureHook(newDB(), nil)
	if err := repository.Create(context.Background(), large); err != nil {
		t.Fatal(err)
	}
	repository.draftFailureHook = func(point string) error { points = append(points, point); return nil }
	if _, err := replaceCompetition(context.Background(), repository, small); err != nil {
		t.Fatal(err)
	}
	return uniquePhysicalPoints(points)
}

func replaceCompetition(ctx context.Context, repository *Repository, want *competios.Competition) (*competios.Competition, error) {
	return repository.Update(ctx, want.ID, func(candidate *competios.Competition) error {
		candidate.Name = want.Name
		candidate.Entries = append([]competios.Entry(nil), want.Entries...)
		return nil
	})
}

func samePersistedCompetition(left, right *competios.Competition) bool {
	if left == nil || right == nil {
		return left == right
	}
	leftManifest, leftChunks, leftErr := encodeCompetition(left)
	rightManifest, rightChunks, rightErr := encodeCompetition(right)
	return leftErr == nil && rightErr == nil && reflect.DeepEqual(leftManifest, rightManifest) && reflect.DeepEqual(leftChunks, rightChunks)
}

func competitionID(competition *competios.Competition) competios.CompetitionID {
	if competition == nil {
		return ""
	}
	return competition.ID
}

func uniquePhysicalPoints(points []string) []string {
	result := make([]string, 0, len(points))
	seen := make(map[string]struct{}, len(points))
	for _, point := range points {
		if _, exists := seen[point]; !exists {
			seen[point] = struct{}{}
			result = append(result, point)
		}
	}
	return result
}

func containsPhysicalPoint(points []string, want string) bool {
	for _, point := range points {
		if point == want {
			return true
		}
	}
	return false
}

func assertPhysicalFaultTrace(t testing.TB, target string, seen []string) {
	t.Helper()
	if len(seen) == 0 || seen[len(seen)-1] != target {
		t.Fatalf("fault %s trace = %v", target, seen)
	}
}
