package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func noHook(string) error { return nil }

func storyDraftID(id string) competios.DraftID { return competios.DraftID("story-draft-" + id) }

// stored reads a draft past the repository.
func (s *draftStory) stored(id string) (*competios.Draft, persistedDraftRecord) {
	draft, persisted, err := loadDraft(context.Background(), s.DB, storyDraftID(id))
	s.want("load", err, nil)
	return draft, persisted
}

// plantResult stores the result of a command that the draft never executed.
func (s *draftStory) plantResult(id, commandID string) {
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftMutationResult(ctx, tx, storyPrincipal, storyDraftID(id), competios.DraftMutationResult{
			CommandID: commandID, Outcome: competios.DraftMutationOutcome{DraftID: storyDraftID(id), AggregateVersion: 99},
		}, noHook)
	})
}

// plantCompetition stores the Competition of a draft that is not submitted.
func (s *draftStory) plantCompetition(id string) {
	other := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	other.do(other.start(id), false, nil)
	other.do(other.submit(id, 1), false, nil)
	s.failures = append(s.failures, other.failures...)
	competition, _, err := loadCompetition(context.Background(), other.DB, competios.DraftCompetitionID(storyDraftID(id)))
	s.want("competition", err, nil)
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeSubmittedCompetition(ctx, tx, storyDraftID(id), competition, noHook)
	})
}

// plantDraft replaces a draft by a new one of the same owner.
func (s *draftStory) plantDraft(id, rulesetVersion string) {
	draft, err := competios.NewDraftForOwner(storyDraftID(id), storyPrincipal, storyGame, rulesetVersion, s.now)
	s.want("new draft", err, nil)
	_, previous := s.stored(id)
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraft(ctx, tx, draft, previous, noHook)
	})
}

func (s *draftStory) plantSlot(id competios.DraftID) {
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return writeDraftSlot(ctx, tx, storyPrincipal, storyGame, id, noHook)
	})
}

// TestDraftCommandRefusals damages the records of a story and checks how the
// next command ends.
func TestDraftCommandRefusals(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		tell func(*draftStory) (command any)
		want error
	}{
		"update without a command ID": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			command := s.update("a", 1)
			command.CommandID = ""
			return command
		}, competios.ErrInvalidDraft},
		"submission without a command ID": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			command := s.submit("a", 1)
			command.CommandID = ""
			return command
		}, competios.ErrInvalidDraft},
		"stale update": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			return s.update("a", 7)
		}, competios.ErrDraftStaleVersion},
		"stale submission": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			return s.submit("a", 7)
		}, competios.ErrDraftStaleVersion},
		"stale promotion": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			return s.promote("b", 7)
		}, competios.ErrDraftStaleVersion},
		"stale claim": {func(s *draftStory) any {
			claim := s.claim("g")
			claim.ExpectedAggregateVersion = 7
			return claim
		}, competios.ErrDraftStaleVersion},
		"result of an unknown update": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.plantResult("a", "update-a")
			return s.update("a", 1)
		}, competios.ErrInvalidDraft},
		"result of an unknown promotion": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			s.plantResult("b", "promote-b")
			return s.promote("b", 1)
		}, competios.ErrInvalidDraft},
		"result of an unknown demotion": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			s.plantResult("a", "promote-b")
			return s.promote("b", 1)
		}, competios.ErrInvalidDraft},
		"other result of an update": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.update("a", 1), false, nil)
			s.plantResult("a", "update-a")
			return s.update("a", 1)
		}, competios.ErrInvalidDraft},
		"other result of a promotion": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			s.do(s.promote("b", 1), false, nil)
			s.plantResult("b", "promote-b")
			return s.promote("b", 1)
		}, competios.ErrInvalidDraft},
		"other result of a submission": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.submit("a", 1), false, nil)
			s.plantResult("a", "submit-a")
			return s.submit("a", 1)
		}, competios.ErrInvalidDraft},
		"update that only the ledger knows": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			scope, err := competios.DraftUpdateScope(s.update("a", 1), storyGame)
			s.want("scope", err, nil)
			s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return writeDraftScopedCommand(ctx, tx, storyPrincipal, scope, noHook)
			})
			return s.update("a", 1)
		}, competios.ErrInvalidDraft},
		"command ID of an unrecorded start": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.forget("start-a")
			command := s.update("a", 1)
			command.CommandID = "start-a"
			return command
		}, competios.ErrCommandConflict},
		"command ID of an unrecorded promotion": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			s.do(s.promote("b", 1), false, nil)
			s.forget("promote-b")
			command := s.update("a", 2)
			command.CommandID = "promote-b"
			return command
		}, competios.ErrCommandConflict},
		"submission over a Competition": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.plantCompetition("a")
			return s.submit("a", 1)
		}, competios.ErrCompetitionAlreadyExists},
		"claim over a Competition": {func(s *draftStory) any {
			claim := s.claim("g")
			s.plantCompetition("g")
			return claim
		}, competios.ErrCompetitionAlreadyExists},
		"start receipt of another draft": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.plantDraft("a", "v2")
			return s.start("a")
		}, competios.ErrInvalidDraft},
		"primary slot of a closed draft": {func(s *draftStory) any {
			s.do(s.start("a"), false, nil)
			s.do(s.add("b"), false, nil)
			s.do(s.abandon("a", 1), false, nil)
			s.plantSlot(storyDraftID("a"))
			return s.promote("b", 1)
		}, competios.ErrInvalidDraft},
		"primary slot without a draft ID": {func(s *draftStory) any {
			s.do(s.add("b"), false, nil)
			s.plantSlot("")
			return s.promote("b", 1)
		}, competios.ErrInvalidDraft},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
			s.do(test.tell(s), false, test.want)
			if err := errors.Join(s.failures...); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestDraftCreationReceiptOfAnotherDraft(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	s.plantDraft("a", "v2")
	receipt, err := s.GetDraftCreationReceipt(context.Background(), storyOwner, storyGame, competios.DraftCreationActionStartOrResume, "start-a")
	s.want("receipt", err, competios.ErrInvalidDraft)
	if receipt.Receipt.CommandID != "" {
		t.Errorf("receipt = %+v", receipt)
	}
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

func TestStartOfNoRepositoryOrContext(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.StartOrResumeDraft(cancelled, s.start("a"), s.now)
	s.want("cancelled", err, context.Canceled)
	_, err = (*Repository)(nil).StartOrResumeDraft(context.Background(), s.start("a"), s.now)
	s.want("no repository", err, competios.ErrPortNotConfigured)
	for _, repository := range []*Repository{nil, {}} {
		_, err = repository.ListDrafts(context.Background(), storyOwner, s.now)
		s.want("list of no repository", err, competios.ErrPortNotConfigured)
	}
	s.list(0)
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

// TestDraftListingRestarts changes the owner index while drafts are listed.
func TestDraftListingRestarts(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	revise := func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		index, _, err := loadDraftOwnerIndex(ctx, tx, storyPrincipal)
		index.Revision++
		return errors.Join(err, writeDraftOwnerIndex(ctx, tx, storyPrincipal, index, noHook))
	}
	for name, test := range map[string]struct {
		interfere func(s *draftStory, transaction int)
		hook      string
		late      bool
		want      error
	}{
		"before a page": {func(s *draftStory, transaction int) {
			if transaction == 2 {
				s.change(revise)
			}
		}, "", false, nil},
		"after the pages": {func(s *draftStory, transaction int) {
			if transaction == 3 {
				s.change(revise)
			}
		}, "", false, nil},
		"corrupt after the pages": {func(s *draftStory, transaction int) {
			if transaction == 3 {
				s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
					return writeDraftOwnerIndex(ctx, tx, storyPrincipal, persistedDraftOwnerIndex{}, noHook)
				})
			}
		}, "", false, competios.ErrInvalidDraft},
		"always":               {func(s *draftStory, _ int) { s.change(revise) }, "", false, errDraftOwnerIndexChanged},
		"lost response":        {func(*draftStory, int) {}, responseAfterCommit, false, refused},
		"lost expiry commit":   {func(*draftStory, int) {}, beforeCommit, true, refused},
		"response not reached": {func(*draftStory, int) {}, beforeCommit, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
			s.do(s.start("a"), false, nil)
			if test.late {
				s.expire()
			}
			transactions := 0
			listing := NewWithDraftFailureHook(transactionHookDB{s.DB, func() {
				transactions++
				test.interfere(s, transactions)
			}}, func(point string) error {
				if point == test.hook {
					return refused
				}
				return nil
			})
			drafts, err := listing.ListDrafts(context.Background(), storyOwner, s.now)
			s.want("list", err, test.want)
			if want := map[bool]int{true: 1}[test.want == nil]; len(drafts) != want {
				t.Errorf("listed %d drafts, want %d", len(drafts), want)
			}
			if err := errors.Join(s.failures...); err != nil {
				t.Error(err)
			}
		})
	}
}

// transactionHookDB calls before ahead of every transaction.
type transactionHookDB struct {
	dal.DB
	before func()
}

func (db transactionHookDB) RunReadonlyTransaction(ctx context.Context, worker dal.ROTxWorker, options ...dal.TransactionOption) error {
	db.before()
	return db.DB.RunReadonlyTransaction(ctx, worker, options...)
}

func (db transactionHookDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	db.before()
	return db.DB.RunReadwriteTransaction(ctx, worker, options...)
}

func TestDraftTransactionGivesUp(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	attempts := 0
	err := s.runDraftReadwriteTransaction(context.Background(), func(context.Context, dal.ReadwriteTransaction) error {
		attempts++
		return &draftScopedCommandNamespacePreflightRequired{Principal: storyPrincipal, GameID: storyGame}
	})
	if err != competios.ErrInvalidDraft || attempts != maxDraftTransactionBatches+1 {
		t.Errorf("endless preflight = %v after %d attempts", err, attempts)
	}
	ctx, cancel := context.WithCancel(context.Background())
	err = s.runDraftReadwriteTransaction(ctx, func(context.Context, dal.ReadwriteTransaction) error {
		cancel()
		return status.Error(codes.Aborted, "contention")
	})
	if err != context.Canceled {
		t.Errorf("contention under a cancelled context = %v", err)
	}
}

// TestDraftWritersRefuseInvalidRecords calls the last line of defence.
func TestDraftWritersRefuseInvalidRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	scope := testLegacyScopedCommand("command", "draft-id", "a")
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(storyGuest, storyGame, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"unencodable record": draftRecordWrite{value: func() {}, payload: new(persistedDraftPayload)}.set(ctx, nil, noHook),
		"start receipt":      writeDraftStartReceipt(ctx, nil, storyPrincipal, storyGame, competios.DraftCreationReceipt{}, noHook),
		"mutation result":    writeDraftMutationResult(ctx, nil, storyPrincipal, "draft-id", competios.DraftMutationResult{CommandID: "command"}, noHook),
		"switch receipt":     writeDraftPrimarySwitchReceipt(ctx, nil, storyPrincipal, storyGame, competios.DraftPrimarySwitchReceipt{}, noHook),
		"scoped command":     writeDraftScopedCommand(ctx, nil, storyPrincipal, competios.DraftScopedCommand{}, noHook),
		"foreign namespace":  writeDraftScopedCommandWithNamespace(ctx, nil, storyPrincipal, scope, &namespace, noHook),
		"unstaged namespace": writeDraftScopedCommandWithNamespace(ctx, nil, storyGuest, scope, &namespace, noHook),
	} {
		if err != competios.ErrInvalidDraft {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if err := writeSubmittedCompetition(ctx, nil, "draft-id", nil, noHook); err == nil {
		t.Error("stored no Competition")
	}
	_, _, err = findDraftScopedCommand(ctx, nil, storyPrincipal, competios.DraftScopedCommand{})
	if err != competios.ErrInvalidDraft {
		t.Errorf("search for no command = %v", err)
	}
	if draft, _, err := loadDraft(ctx, nil, ""); err == nil || draft != nil {
		t.Errorf("draft without an ID = %+v, %v", draft, err)
	}
	if _, err := getDraftChunks(ctx, nil, nil, maxPersistedDraftChunks+1); err != competios.ErrInvalidDraft {
		t.Errorf("too many chunks = %v", err)
	}
}

func TestDraftOwnerPageAndIndexCorruption(t *testing.T) {
	t.Parallel()
	for name, ids := range map[string][]competios.DraftID{
		"invalid ID": {storyDraftID("a"), "?"}, "repeated ID": {storyDraftID("a"), storyDraftID("a")},
	} {
		s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
		s.do(s.start("a"), false, nil)
		s.do(s.add("b"), false, nil)
		s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return writeDraftOwnerPage(ctx, tx, storyPrincipal, 0, ids, noHook)
		})
		drafts, err := s.ListDrafts(context.Background(), storyOwner, s.now)
		s.want(name, err, competios.ErrInvalidDraft)
		if err := errors.Join(s.failures...); err != nil || drafts != nil {
			t.Error(drafts, err)
		}
	}

	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	s.do(s.add("b"), false, nil)
	_, persisted := s.stored("b")
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedDraftEntry(storyDraftID("b"))
		*entry.Data = persisted
		entry.Data.OwnerPage = 1
		return tx.Set(ctx, entry.Record)
	})
	_, err := s.ListDrafts(context.Background(), storyOwner, s.now)
	s.want("draft of another page", err, competios.ErrInvalidDraft)

	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		index, _, err := loadDraftOwnerIndex(ctx, tx, storyPrincipal)
		index.DraftCount, index.PageCount = maxPersistedDraftsPerOwner, ownerPageCount(maxPersistedDraftsPerOwner)
		return errors.Join(err, writeDraftOwnerIndex(ctx, tx, storyPrincipal, index, noHook))
	})
	_, err = loadDraftOwnerAppendPlan(context.Background(), s.DB, storyPrincipal, "one-more")
	s.want("full index", err, competios.ErrInvalidDraft)
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

// TestNestedStartReceiptIsReadable replays from the receipt format that builds
// before the first release wrote.
func TestNestedStartReceiptIsReadable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	receipt, _, err := loadDraftStartReceipt(ctx, s.DB, storyPrincipal, storyGame, "start-a")
	s.want("receipt", err, nil)
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newPersistedDraftStartReceiptEntry(storyPrincipal, storyGame, "start-a")
		entry.Data.OwnerKind, entry.Data.Subject, entry.Data.SpaceID = normalizedPersistedDraftOwnerKind(storyPrincipal), storyOwner.Subject, storyOwner.SpaceID
		entry.Data.GameID, entry.Data.CommandID = storyGame, "start-a"
		return draftRecordWrite{
			value: receipt, maxJSONBytes: 64 * 1024, record: entry.Record, payload: &entry.Data.persistedDraftPayload,
			chunkWrite: chunkWrite{key: func(index int) *record.Key {
				return draftStartReceiptChunkKey(storyPrincipal, storyGame, "start-a", index)
			}},
		}.set(ctx, tx, noHook)
	})
	nested, _, err := loadDraftStartReceipt(ctx, s.DB, storyPrincipal, storyGame, "start-a")
	s.want("nested receipt", err, nil)
	if !reflect.DeepEqual(nested, receipt) {
		t.Errorf("nested receipt = %+v, want %+v", nested, receipt)
	}
	s.do(s.start("a"), true, nil)
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

func TestLegacySnapshotOfACorruptOwnerIndex(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	plant(t, s.DB, newPersistedDraftOwnerIndexEntry(storyPrincipal).Record)
	if snapshot, err := s.loadDraftScopedCommandLegacySnapshot(context.Background(), storyPrincipal, storyGame); err != competios.ErrInvalidDraft || snapshot != nil {
		t.Errorf("snapshot = %+v, %v", snapshot, err)
	}
}

func TestSubmissionWithoutItsCompetition(t *testing.T) {
	t.Parallel()
	draft, err := competios.NewDraftForOwner("draft-id", storyPrincipal, storyGame, "v1", storeSuiteTime)
	if err != nil {
		t.Fatal(err)
	}
	competition, result := newSubmission(draft, competios.DraftSubmission{}, "submit", competios.NewDraftMutationResult)
	if competition != nil || !reflect.DeepEqual(result, competios.DraftMutationResult{}) {
		t.Errorf("submission = %+v, %+v", competition, result)
	}
}

func TestDraftScopedCommandAgainstStaleSnapshots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	active, err := s.stageDraftScopedCommandNamespaceSnapshot(ctx, storyPrincipal, storyGame)
	if err != nil || !active.Active {
		t.Fatalf("snapshot = %+v, %v", active, err)
	}
	find := func(snapshot *draftScopedCommandNamespaceSnapshot) error {
		_, _, err := findDraftScopedCommand(context.WithValue(ctx, draftScopedCommandNamespaceSnapshotContextKey{}, snapshot), s.DB, storyPrincipal, testLegacyScopedCommand("new", "draft-id", "a"))
		return err
	}
	if err := find(active); err != nil {
		t.Errorf("current snapshot: %v", err)
	}
	changed := *active
	changed.OwnerRevision++
	if err := find(&changed); err != competios.ErrInvalidDraft {
		t.Errorf("changed active snapshot = %v", err)
	}
	changed.Active = false
	var preflight *draftScopedCommandNamespacePreflightRequired
	if err := find(&changed); !errors.As(err, &preflight) || !preflight.Principal.Equal(storyPrincipal) {
		t.Errorf("snapshot from before the seal = %v", err)
	}
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

func TestLegacyCommandsOfSeveralDrafts(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	s.do(s.update("a", 1), false, nil)
	s.do(s.add("b"), false, nil)
	s.do(s.update("b", 1), false, nil)
	if err := errors.Join(s.failures...); err != nil {
		t.Fatal(err)
	}
	first, _ := s.stored("a")
	second, _ := s.stored("b")
	commands := map[string]draftScopedCommandLegacySummary{}
	addDraftScopedCommandLegacyCommands(storyGame, first, commands)
	want := commands["update-a"].Scope
	if len(commands) != 1 || want.Target != first.ID {
		t.Fatalf("commands = %+v", commands)
	}
	addDraftScopedCommandLegacyCommands(storyGame, first, commands)
	if commands["update-a"].Conflicting {
		t.Error("the same command conflicts with itself")
	}
	second.CommandReceipts["update-a"] = second.CommandReceipts["update-b"]
	addDraftScopedCommandLegacyCommands(storyGame, second, commands)
	addDraftScopedCommandLegacyCommands(storyGame, first, commands)
	if got := commands["update-a"]; !got.Conflicting || !reflect.DeepEqual(got.Scope, want) {
		t.Errorf("command of two drafts = %+v", got)
	}
}

func TestLegacyIndexRefusesInvalidCommands(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("a", 64)
	valid := testLegacyScopedCommand("command", "draft-id", "a")
	broken := valid
	broken.Fingerprint = ""
	for name, test := range map[string]struct {
		owner    competios.DraftOwner
		commands map[string]draftScopedCommandLegacySummary
	}{
		"no owner":            {competios.DraftOwner{}, nil},
		"no command ID":       {storyPrincipal, map[string]draftScopedCommandLegacySummary{"": {Scope: valid}}},
		"other command ID":    {storyPrincipal, map[string]draftScopedCommandLegacySummary{"other": {Scope: valid}}},
		"command of no draft": {storyPrincipal, map[string]draftScopedCommandLegacySummary{"command": {Scope: broken}}},
	} {
		if buckets, digests, err := buildDraftScopedCommandLegacyBuckets(test.owner, storyGame, digest, test.commands); err != competios.ErrInvalidDraft || buckets != nil || digests != nil {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(storyPrincipal, storyGame, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &draftScopedCommandNamespaceSnapshot{Namespace: namespace, Digest: digest, LegacyCommands: map[string]draftScopedCommandLegacySummary{"command": {Scope: broken}}}
	if err := New(sneatcoretesting.NewInMemoryTestDB()).stageDraftScopedCommandLegacyIndex(context.Background(), snapshot); err != competios.ErrInvalidDraft {
		t.Errorf("staged a broken command: %v", err)
	}
	digests := make([]string, draftScopedCommandLegacyBucketCount)
	digests[1] = "not a digest"
	manifest := &persistedDraftScopedCommandNamespace{LegacyCommandBucketDigests: digests, LegacyCommandCount: 1}
	for name, manifest := range map[string]*persistedDraftScopedCommandNamespace{"none": nil, "invalid": manifest} {
		if summary, err := loadDraftScopedCommandLegacySummary(context.Background(), nil, storyPrincipal, manifest, "command"); err != competios.ErrInvalidDraft || summary != nil {
			t.Errorf("%s manifest: %+v, %v", name, summary, err)
		}
	}
	digests[1] = digest
	if summary, err := loadDraftScopedCommandLegacySummary(context.Background(), nil, storyPrincipal, manifest, ""); err != competios.ErrInvalidDraft || summary != nil {
		t.Errorf("no command = %+v, %v", summary, err)
	}
}

// commandsOfOneBucket returns count commands whose hashes share a bucket.
func commandsOfOneBucket(t *testing.T, count int) (ids []string, bucket int) {
	t.Helper()
	bucket = -1
	for index := 0; len(ids) < count; index++ {
		id := fmt.Sprintf("command-%d", index)
		_, number, err := draftScopedCommandLegacyHash(id)
		if err != nil {
			t.Fatal(err)
		}
		if bucket < 0 {
			bucket = number
		}
		if number == bucket {
			ids = append(ids, id)
		}
	}
	return ids, bucket
}

// TestLegacyIndexOfSeveralPages looks up commands in a bucket of two pages and
// after damage to each part of it.
func TestLegacyIndexOfSeveralPages(t *testing.T) {
	t.Parallel()
	ids, number := commandsOfOneBucket(t, draftScopedCommandLegacyPageSize+3)
	absent := ids[len(ids)-2:] // stays out of the index
	ids = ids[:len(ids)-2]
	commands := map[string]draftScopedCommandLegacySummary{}
	for _, id := range ids {
		commands[id] = draftScopedCommandLegacySummary{Scope: testLegacyScopedCommand(id, "draft-id", "a")}
	}
	ctx, db, _, principal, manifest, _ := stageTestLegacyCommandIndex(t, commands)
	for _, id := range ids {
		if summary, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, id); err != nil || summary == nil || summary.Scope != commands[id].Scope {
			t.Fatalf("command %s = %+v, %v", id, summary, err)
		}
	}
	for _, id := range absent {
		if summary, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, id); err != nil || summary != nil {
			t.Errorf("absent command %s = %+v, %v", id, summary, err)
		}
	}

	digest := manifest.LegacyCommandBucketDigests[number]
	bucket := newPersistedDraftScopedCommandLegacyBucketEntry(principal, manifest.GameID, manifest.LegacyDigest, number, digest)
	page := newPersistedDraftScopedCommandLegacyPageEntry(principal, manifest.GameID, manifest.LegacyDigest, number, digest, 0)
	if err := errors.Join(db.Get(ctx, bucket.Record), db.Get(ctx, page.Record)); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(*persistedDraftScopedCommandLegacyBucket, *persistedDraftScopedCommandLegacyPage){
		"missing page digest": func(bucket *persistedDraftScopedCommandLegacyBucket, _ *persistedDraftScopedCommandLegacyPage) {
			bucket.PageDigests = bucket.PageDigests[:1]
		},
		"unordered pages": func(bucket *persistedDraftScopedCommandLegacyBucket, _ *persistedDraftScopedCommandLegacyPage) {
			bucket.FirstHashes = []string{bucket.FirstHashes[1], bucket.FirstHashes[0]}
		},
		"missing entry": func(_ *persistedDraftScopedCommandLegacyBucket, page *persistedDraftScopedCommandLegacyPage) {
			page.Entries = page.Entries[1:]
		},
		"unordered entries": func(_ *persistedDraftScopedCommandLegacyBucket, page *persistedDraftScopedCommandLegacyPage) {
			page.Entries = append([]persistedDraftScopedCommandLegacyEntry{page.Entries[1], page.Entries[0]}, page.Entries[2:]...)
		},
	} {
		damagedBucket, damagedPage := *bucket.Data, *page.Data
		damage(&damagedBucket, &damagedPage)
		plant(t, db, record.NewRecordWithData(bucket.Record.Key(), &damagedBucket), record.NewRecordWithData(page.Record.Key(), &damagedPage))
		if summary, err := loadDraftScopedCommandLegacySummary(ctx, db, principal, manifest, page.Data.Entries[2].Command.CommandID); err != competios.ErrInvalidDraft || summary != nil {
			t.Errorf("%s: %+v, %v", name, summary, err)
		}
	}
}

func TestLegacyIndexStagingStopsAtAFailedPage(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"legacy-page", "legacy-bucket", "namespace-page"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			refused := errors.New("refused")
			s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
			s.do(s.start("a"), false, nil)
			s.do(s.update("a", 1), false, nil)
			s.forget("start-a", "update-a")
			s.draftFailureHook = func(point string) error {
				if strings.Contains(point, kind) {
					return refused
				}
				return nil
			}
			s.do(s.add("b"), false, refused)
			s.draftFailureHook = nil
			s.list(1)
			if err := errors.Join(s.failures...); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestDamagedLegacyIndexStopsCommands(t *testing.T) {
	t.Parallel()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	s.do(s.update("a", 1), false, nil)
	s.forget("start-a", "update-a")
	s.do(s.add("b"), false, nil) // seals the namespace with update-a
	manifest, err := loadDraftScopedCommandNamespaceManifest(context.Background(), s.DB, storyPrincipal, storyGame)
	s.want("manifest", err, nil)
	_, number, err := draftScopedCommandLegacyHash("update-a")
	s.want("hash", err, nil)
	conflict := s.abandon("a", 2)
	conflict.CommandID = "update-a"
	s.do(conflict, false, competios.ErrCommandConflict)
	s.delete(draftScopedCommandLegacyBucketKey(storyPrincipal, storyGame, manifest.LegacyDigest, number, manifest.LegacyCommandBucketDigests[number]))
	s.do(s.update("a", 1), false, competios.ErrInvalidDraft)
	if err := errors.Join(s.failures...); err != nil {
		t.Error(err)
	}
}

func TestSubmittedCompetitionKeepsItsTerms(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newDraftStory(sneatcoretesting.NewInMemoryTestDB())
	s.do(s.start("a"), false, nil)
	s.do(s.submit("a", 1), false, nil)
	if err := errors.Join(s.failures...); err != nil {
		t.Fatal(err)
	}
	id := competios.DraftCompetitionID(storyDraftID("a"))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, test := range map[string]struct {
		ctx    context.Context
		update func(*competios.Competition) error
		want   error
	}{
		"other terms": {ctx, func(value *competios.Competition) error { value.OwnerSpaceID = "other"; return nil }, competios.ErrInvalidCompetition},
		"cancelled":   {cancelled, func(*competios.Competition) error { return nil }, context.Canceled},
	} {
		if updated, err := s.Update(test.ctx, id, test.update); !errors.Is(err, test.want) || updated != nil {
			t.Errorf("%s: %+v, %v", name, updated, err)
		}
	}
	entry := newPersistedCompetitionEntry(id)
	if err := s.DB.Get(ctx, entry.Record); err != nil {
		t.Fatal(err)
	}
	entry.Data.SourceDraftID = "?"
	plant(t, s.DB, entry.Record)
	if value, err := s.Get(ctx, id); err != competios.ErrInvalidCompetition || value != nil {
		t.Errorf("Competition of an invalid draft = %+v, %v", value, err)
	}
}

func TestCompetitionRecordRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := New(sneatcoretesting.NewInMemoryTestDB())
	competition := testCompetition(t)
	if err := repository.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	updated, err := repository.Update(ctx, competition.ID, func(value *competios.Competition) error { value.Name = ""; return nil })
	if err == nil || updated != nil {
		t.Errorf("invalid update = %+v, %v", updated, err)
	}
	if value, _, err := loadCompetition(ctx, repository.DB, ""); err == nil || value != nil {
		t.Errorf("no ID = %+v, %v", value, err)
	}
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := decodeCompetition("other", persisted, chunks); err == nil || !strings.Contains(err.Error(), "does not match key") || value != nil {
		t.Errorf("Competition under another key = %+v, %v", value, err)
	}
}
