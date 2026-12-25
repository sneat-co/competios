package competios

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var telegramOwner = DraftOwner{Kind: DraftOwnerProvisional, Subject: "telegram-owner-1", ContextRef: "telegram-chat-1"}

func provisionalDraft(t *testing.T) *Draft {
	t.Helper()
	draft, err := NewProvisionalChessRaidersDraft(NewProvisionalDraftInput{ID: "draft-1", Owner: telegramOwner, RulesetVersion: "2026-01", CreatedAt: testNow})
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

// fixtureOf returns independent copies of value for checkRefusedChanges.
func fixtureOf[T any](t *testing.T, value T) func() *T {
	return func() *T {
		clone, err := cloneJSON(&value)
		if err != nil {
			t.Fatal(err)
		}
		return clone
	}
}

func startCommandOf(draft *Draft, commandID string) DraftOwnerStartOrResumeDraftCommand {
	return DraftOwnerStartOrResumeDraftCommand{CommandID: commandID, Principal: draft.SourcePrincipal(), GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID}
}

func TestDraftIdentitiesAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, _ := draftTestFixture(t)
	checkRefusedChanges(t, fixtureOf(t, startCommandOf(provisionalDraft(t), "start-1")), func(command *DraftOwnerStartOrResumeDraftCommand) error {
		return ValidateDraftOwnerStartOrResumeDraftCommand(*command)
	}, ErrInvalidDraftCommand, map[string]func(*DraftOwnerStartOrResumeDraftCommand){
		"unknown kind of owner":     func(c *DraftOwnerStartOrResumeDraftCommand) { c.Principal.Kind = "guest" },
		"owner without a subject":   func(c *DraftOwnerStartOrResumeDraftCommand) { c.Principal.Subject = "" },
		"owner without a context":   func(c *DraftOwnerStartOrResumeDraftCommand) { c.Principal.ContextRef = "" },
		"owner with Space and chat": func(c *DraftOwnerStartOrResumeDraftCommand) { c.Principal.SpaceID = "space-1" },
		"unsafe context":            func(c *DraftOwnerStartOrResumeDraftCommand) { c.Principal.ContextRef = "chat/1" },
		"no ruleset":                func(c *DraftOwnerStartOrResumeDraftCommand) { c.RulesetVersion = "" },
		"ruleset with a space":      func(c *DraftOwnerStartOrResumeDraftCommand) { c.RulesetVersion = "2026 01" },
		"other game":                func(c *DraftOwnerStartOrResumeDraftCommand) { c.GameID = "tennis" },
	})
	if err := ValidateDraftPrincipal(principal); err != nil {
		t.Error(err)
	}
	if err := ValidateDraftPrincipal(DraftPrincipal{Subject: "actor-1"}); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Errorf("principal without a Space: %v", err)
	}
	if _, err := telegramOwner.AuthenticatedPrincipal(); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Errorf("a provisional owner has an authenticated principal: %v", err)
	}
	if owner := (*Draft)(nil).EffectivePrincipal(); owner != (DraftOwner{}) {
		t.Errorf("owner of nothing = %+v", owner)
	}
	if _, err := (*Draft)(nil).ReadAt(testNow); !errors.Is(err, ErrDraftNotFound) {
		t.Errorf("read of nothing: %v", err)
	}
	if outcome := DraftStartOutcomeFor(nil); outcome != (StartOrResumeDraftOutcome{}) {
		t.Errorf("outcome of nothing = %+v", outcome)
	}
	if err := error(&DraftStaleVersionError{CurrentAggregateVersion: 2}); err.Error() != ErrDraftStaleVersion.Error() {
		t.Errorf("stale version = %q", err)
	}

	// Commands of Telegram wizards are not for application accounts.
	account := startCommandOf(draft, "start-1")
	_, creation := NewProvisionalDraft(NewProvisionalDraftInput{ID: "draft-2", Owner: account.Principal, GameID: draft.GameID, RulesetVersion: "v1", CreatedAt: testNow})
	_, scope := ProvisionalDraftStartOrResumeScope(account)
	_, update := draft.UpdateProvisional(ProvisionalDraftUpdateCommand{CommandID: "update-1", Principal: account.Principal, Target: draft.ID, ExpectedAggregateVersion: 1}, testNow)
	_, abandonment := draft.AbandonProvisional(ProvisionalDraftAbandonCommand{CommandID: "abandon-1", Principal: account.Principal, Target: draft.ID, ExpectedAggregateVersion: 1}, testNow)
	for name, test := range map[string]struct{ err, want error }{
		"creation":           {creation, ErrInvalidDraft},
		"start":              {ValidateProvisionalStartOrResumeDraftCommand(account), ErrInvalidDraftCommand},
		"additional":         {ValidateProvisionalCreateAdditionalDraftCommand(ProvisionalCreateAdditionalDraftCommand(account)), ErrInvalidDraftCommand},
		"receipt":            {ValidateProvisionalDraftStartReceipt(account, DraftStartReceipt{}), ErrInvalidDraft},
		"scope":              {scope, ErrInvalidDraftCommand},
		"update":             {update, ErrDraftNotFound},
		"abandonment":        {abandonment, ErrDraftNotFound},
		"draft left as made": {draft.Validate(), nil},
	} {
		if !errors.Is(test.err, test.want) || draft.AggregateVersion != 1 {
			t.Errorf("%s: %v, want %v", name, test.err, test.want)
		}
	}
	wizard := provisionalDraft(t)
	outcome, err := wizard.AbandonProvisional(ProvisionalDraftAbandonCommand{CommandID: "abandon-1", Principal: telegramOwner, Target: wizard.ID, ExpectedAggregateVersion: 1}, testNow)
	if err != nil || outcome.State != DraftStateAbandoned || wizard.State != DraftStateAbandoned || wizard.Validate() != nil {
		t.Errorf("abandoned wizard = %+v, %v", outcome, err)
	}
}

func TestDraftFingerprintsNeedCanonicalInput(t *testing.T) {
	t.Parallel()
	command := startCommandOf(provisionalDraft(t), "start-1")
	if fingerprint, err := ProvisionalStartOrResumeDraftFingerprint(command, []byte("{")); !errors.Is(err, ErrInvalidDraftCommand) || fingerprint != "" {
		t.Errorf("fingerprint of a broken payload = %q, %v", fingerprint, err)
	}
	if fingerprint, err := DraftOwnerCommandFingerprint(telegramOwner, draftActionUpdate, "draft-1", 1, unencodable); !errors.Is(err, ErrInvalidDraftCommand) || fingerprint != "" {
		t.Errorf("fingerprint of an unencodable payload = %q, %v", fingerprint, err)
	}
	for _, encoded := range []string{`[]`, `{"receipt":1}`, `{"processedAt":1}`} {
		if err := json.Unmarshal([]byte(encoded), new(DraftCreationReceipt)); err == nil {
			t.Errorf("%s was decoded as a creation receipt", encoded)
		}
	}
}

func TestDraftCreationReceiptsAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	command := StartOrResumeDraftCommand{CommandID: "start-1", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID}
	receipt, err := NewDraftCreationReceipt(command, DraftCreationActionStartOrResume, draft, now)
	if err != nil {
		t.Fatal(err)
	}
	checkRefusedChanges(t, fixtureOf(t, receipt), func(changed *DraftCreationReceipt) error {
		_, err := DraftCreationSnapshot(principal, draft.GameID, *changed, draft)
		return err
	}, ErrInvalidDraft, map[string]func(*DraftCreationReceipt){
		"unknown action":     func(r *DraftCreationReceipt) { r.Action = "guess" },
		"other action":       func(r *DraftCreationReceipt) { r.Action = DraftCreationActionAdditional },
		"spaced payload":     func(r *DraftCreationReceipt) { r.Receipt.CanonicalPayload = append(r.Receipt.CanonicalPayload, ' ') },
		"other version":      func(r *DraftCreationReceipt) { r.Receipt.Outcome.AggregateVersion++ },
		"other revision":     func(r *DraftCreationReceipt) { r.Receipt.Outcome.ContentRevision++ },
		"other snapshot":     func(r *DraftCreationReceipt) { r.Snapshot.Content.Title = "Another Cup" },
		"no processing time": func(r *DraftCreationReceipt) { r.Receipt.ProcessedAt = time.Time{} },
	})
	// Receipts of the first release named no action.
	unnamed := receipt
	unnamed.Action = ""
	if _, action, err := DraftCreationCommandFromReceipt(draft.GameID, unnamed); err != nil || action != DraftCreationActionStartOrResume {
		t.Errorf("action of an old receipt = %q, %v", action, err)
	}
	additional := CreateAdditionalDraftCommand(command)
	for name, err := range map[string]error{
		"start":      ValidateDraftStartReceiptAgainstDraft(command, DraftStartReceipt{}, draft),
		"additional": ValidateDraftAdditionalReceiptAgainstDraft(additional, receipt.Receipt, draft),
	} {
		if !errors.Is(err, ErrInvalidDraft) {
			t.Errorf("%s receipt of another command: %v", name, err)
		}
	}
	if _, err = DraftScopeFromStartReceipt(draft.GameID, DraftStartReceipt{CanonicalPayload: []byte("{")}); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("scope of a broken receipt: %v", err)
	}
	if created, err := NewDraftCreationReceipt(command, "guess", draft, now); !errors.Is(err, ErrInvalidDraftCommand) || created.Snapshot != nil {
		t.Errorf("receipt of an unknown action = %+v, %v", created, err)
	}
	stranger := command
	stranger.Principal.Subject = "actor-2"
	if created, err := NewDraftCreationReceipt(stranger, DraftCreationActionStartOrResume, draft, now); !errors.Is(err, ErrInvalidDraft) || created.Snapshot != nil {
		t.Errorf("receipt of a stranger = %+v, %v", created, err)
	}
}

func TestDraftScopesAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, _ := draftTestFixture(t)
	scope, err := DraftSubmitScope(DraftSubmitCommand{CommandID: "submit-1", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1}, draft.GameID)
	if err != nil {
		t.Fatal(err)
	}
	checkRefusedChanges(t, fixtureOf(t, scope), func(changed *DraftScopedCommand) error { return changed.Validate() }, ErrInvalidDraft, map[string]func(*DraftScopedCommand){
		"no fingerprint": func(c *DraftScopedCommand) { c.Fingerprint = "" },
		"unknown action": func(c *DraftScopedCommand) { c.Action = "guess" },
	})
	if scope, err = DraftSubmitScope(DraftSubmitCommand{CommandID: "submit 1", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1}, draft.GameID); !errors.Is(err, ErrInvalidDraft) || scope != (DraftScopedCommand{}) {
		t.Errorf("scope of an unsafe command ID = %+v, %v", scope, err)
	}
	if namespace, err := NewDraftScopedCommandNamespace(principal, draft.GameID, []DraftID{"draft-1", "draft-1"}); !errors.Is(err, ErrInvalidDraft) || namespace.LegacyDraftIDs != nil {
		t.Errorf("namespace with a repeated Draft = %+v, %v", namespace, err)
	}
}

func TestDraftContentIsValidated(t *testing.T) {
	t.Parallel()
	validate := func(content *DraftContent) error { return validateDraftContent(*content) }
	fixture := fixtureOf(t, defaultChessRaidersDraftContent())
	checkRefusedChanges(t, fixture, validate, ErrInvalidDraft, map[string]func(*DraftContent){
		"blank title":          func(c *DraftContent) { c.Title = " " },
		"pairs":                func(c *DraftContent) { c.ParticipantKind = ParticipantKindPair },
		"unknown visibility":   func(c *DraftContent) { c.Visibility = "secret" },
		"unknown policy":       func(c *DraftContent) { c.EnrollmentPolicy = "maybe" },
		"unknown format":       func(c *DraftContent) { c.Format.Kind = "guess" },
		"manual seeding":       func(c *DraftContent) { c.SeedingPolicy = "manual" },
		"manual schedule":      func(c *DraftContent) { c.SchedulingPolicy = "manual" },
		"teams without roster": func(c *DraftContent) { c.RosterPolicy = RosterPolicy{} },
	})
	checkRefusedChanges(t, fixture, validate, ErrEconomicModeUnavailable, map[string]func(*DraftContent){
		"paid": func(c *DraftContent) { c.EconomicMode = "paid" },
	})
}

// Every receipt in the history has the right shape and fingerprint here, but
// says something that its command cannot have done.
func TestImpossibleDraftHistoriesAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	if _, err := draft.Abandon(DraftAbandonCommand{CommandID: "end-1", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1}, now); err != nil {
		t.Fatal(err)
	}
	rewrite := func(action, payload string) func(*Draft) {
		return func(d *Draft) {
			mutateDraftReceipt(d, "end-1", func(receipt *DraftCommandReceipt) {
				receipt.Action, receipt.CanonicalPayload = action, json.RawMessage(payload)
				receipt.Fingerprint, _ = draftCommandFingerprintFromCanonical(d.SourcePrincipal(), action, d.ID, 1, receipt.CanonicalPayload)
			})
		}
	}
	checkRefusedChanges(t, fixtureOf(t, *draft), (*Draft).Validate, ErrInvalidDraft, map[string]func(*Draft){
		"unknown action":            rewrite("draft.guess", `{}`),
		"abandonment with details":  rewrite(draftActionAbandon, `{"why":"rain"}`),
		"submission with details":   rewrite(draftActionSubmit, `{"why":"rain"}`),
		"update of nothing":         rewrite(draftActionUpdate, `{}`),
		"update of an unknown term": rewrite(draftActionUpdate, `{"title":"Cup","colour":"red"}`),
		"replacing itself":          rewrite(draftActionMakePrimary, `{"otherDraftID":"draft-1"}`),
		"yielding to nobody":        rewrite(draftActionRelinquishPrimary, `{}`),
		"receipt under another ID": func(d *Draft) {
			d.CommandReceipts["end-2"] = d.CommandReceipts["end-1"]
			delete(d.CommandReceipts, "end-1")
		},
	})
}

func TestDraftCommandsAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	if _, err := (*Draft)(nil).PrepareSubmission(now); !errors.Is(err, ErrDraftNotFound) {
		t.Errorf("submission of nothing: %v", err)
	}
	if input, err := draft.PrepareSubmission(time.Time{}); !errors.Is(err, ErrInvalidCompetition) || input != (NewCompetitionInput{}) {
		t.Errorf("submission at no time = %+v, %v", input, err)
	}
	for name, test := range map[string]struct {
		action string
		other  DraftID
		want   error
	}{
		"unknown action":     {"guess", "draft-2", ErrInvalidDraftCommand},
		"replacing itself":   {draftActionMakePrimary, draft.ID, ErrInvalidDraft},
		"yielding to nobody": {draftActionRelinquishPrimary, "", ErrInvalidDraft},
	} {
		if _, err := draft.RecordPrimarySwitch("switch-1", principal, 1, test.action, test.other, now); !errors.Is(err, test.want) || draft.AggregateVersion != 1 {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	damaged := fixtureOf(t, *draft)()
	damaged.Content.Title = "Another Cup"
	submit := DraftSubmitCommand{CommandID: "submit-1", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1}
	if submission, err := damaged.Submit(submit, now); !errors.Is(err, ErrInvalidDraft) || submission.Outcome != (DraftMutationOutcome{}) || damaged.State != DraftStateActive {
		t.Errorf("submission of a damaged Draft = %+v, %v", submission, err)
	}
	if _, err := draft.Submit(submit, now); err != nil {
		t.Fatal(err)
	}
	if _, err := draft.PrepareSubmission(now); !errors.Is(err, ErrDraftClosed) {
		t.Errorf("second submission: %v", err)
	}
	draft.State = DraftStateExpired
	if _, err := draft.PrepareSubmission(now); !errors.Is(err, ErrDraftExpired) {
		t.Errorf("submission of an expired Draft: %v", err)
	}
	draft.State = "guess"
	if _, err := draft.PrepareSubmission(now); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("submission in an unknown state: %v", err)
	}
	if _, err := NewCompetitionFromDraftSubmission(NewCompetitionInput{}, "submit-1"); !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("Competition without a creation time: %v", err)
	}
}

func TestDraftMutationResultsAreRefused(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	submit := DraftSubmitCommand{CommandID: "submit-1", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: 1}
	submission, err := draft.Submit(submit, now)
	if err != nil {
		t.Fatal(err)
	}
	result, err := NewDraftMutationResult(draft, submit.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	checkRefusedChanges(t, fixtureOf(t, result), func(changed *DraftMutationResult) error {
		return ValidateDraftMutationResult(draft, *changed)
	}, ErrInvalidDraft, map[string]func(*DraftMutationResult){
		"other command":      func(r *DraftMutationResult) { r.CommandID = "submit-2" },
		"claim":              func(r *DraftMutationResult) { r.Action = draftActionClaimAndSubmit },
		"other outcome":      func(r *DraftMutationResult) { r.Outcome.ContentRevision++ },
		"no Competition":     func(r *DraftMutationResult) { r.CompetitionSnapshot = nil },
		"Competition played": func(r *DraftMutationResult) { r.CompetitionSnapshot.EnrolledCount = 2 },
	})
	if _, err = NewDraftMutationResult(draft, "submit 1"); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("result of an unsafe command ID: %v", err)
	}
	if _, err = NewDraftMutationResult(draft, "submit-2"); !errors.Is(err, ErrDraftNotFound) {
		t.Errorf("result of an unknown command: %v", err)
	}
	if _, err = NewDraftClaimMutationResult(draft, submit.CommandID); !errors.Is(err, ErrDraftNotFound) {
		t.Errorf("claim result of a submission: %v", err)
	}
	for _, version := range []int64{0, 3} {
		if snapshot, err := DraftOutcomeSnapshotAt(draft, version); !errors.Is(err, ErrInvalidDraft) || snapshot != nil {
			t.Errorf("version %d = %+v, %v", version, snapshot, err)
		}
	}
	// The same terms submitted by another command make another Competition.
	other, err := NewCompetitionFromDraftSubmission(submission.CompetitionInput, "submit-2")
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateCompetitionMatchesSubmittedDraft(draft, other); !errors.Is(err, ErrInvalidCompetition) {
		t.Errorf("Competition of another command: %v", err)
	}
}

func TestPrimarySwitchReceiptsAreRefused(t *testing.T) {
	t.Parallel()
	previous, principal, now := draftTestFixture(t)
	target, err := NewChessRaidersDraft(NewDraftInput{ID: "draft-2", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: previous.RulesetVersion, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	untouched := fixtureOf(t, *previous)()
	command := MakePrimaryDraftCommand{CommandID: "switch-1", Principal: principal, Target: target.ID, ExpectedAggregateVersion: 1}
	outcome, err := target.RecordPrimarySwitch(command.CommandID, principal, 1, draftActionMakePrimary, previous.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = previous.RecordPrimarySwitch(command.CommandID, principal, 1, draftActionRelinquishPrimary, target.ID, now); err != nil {
		t.Fatal(err)
	}
	receipt, err := NewDraftPrimarySwitchReceipt(command, previous.ID, outcome, now)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := NewDraftPrimarySwitchReceipt(command, previous.ID, outcome, time.Time{}); !errors.Is(err, ErrInvalidDraftCommand) || created.CommandID != "" {
		t.Errorf("receipt at no time = %+v, %v", created, err)
	}
	if created, err := NewDraftPrimarySwitchReceipt(command, target.ID, outcome, now); !errors.Is(err, ErrInvalidDraft) || created.CommandID != "" {
		t.Errorf("receipt of a Draft replacing itself = %+v, %v", created, err)
	}
	if err = ValidateMakePrimaryDraftCommand(MakePrimaryDraftCommand{}); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Errorf("empty command: %v", err)
	}

	type histories struct {
		Receipt          DraftPrimarySwitchReceipt
		Target, Previous *Draft
	}
	checkRefusedChanges(t, fixtureOf(t, histories{receipt, target, previous}), func(h *histories) error {
		return ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, h.Receipt, h.Target, h.Previous)
	}, ErrInvalidDraft, map[string]func(*histories){
		"other time":           func(h *histories) { h.Receipt.ProcessedAt = now.Add(time.Second) },
		"no target":            func(h *histories) { h.Target = nil },
		"no previous primary":  func(h *histories) { h.Previous = nil },
		"primary never yields": func(h *histories) { h.Previous = untouched },
	})
	// Without an earlier primary there is nobody to yield.
	alone, err := NewChessRaidersDraft(NewDraftInput{ID: "draft-3", OwnerSubject: principal.Subject, OwnerSpaceID: principal.SpaceID, RulesetVersion: "v1", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	command.Target = alone.ID
	if outcome, err = alone.RecordPrimarySwitch(command.CommandID, principal, 1, draftActionMakePrimary, "", now); err != nil {
		t.Fatal(err)
	}
	if receipt, err = NewDraftPrimarySwitchReceipt(command, "", outcome, now); err != nil {
		t.Fatal(err)
	}
	if err = ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, alone, nil); err != nil {
		t.Errorf("first primary: %v", err)
	}
	if err = ValidateDraftPrimarySwitchReceiptAgainstDrafts(command, receipt, alone, previous); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("first primary with a previous one: %v", err)
	}
}

func TestDraftClaimsAreRefused(t *testing.T) {
	t.Parallel()
	command := DraftClaimAndSubmitCommand{CommandID: "claim-1", Source: telegramOwner, Target: DraftOwner{Subject: "actor-1", SpaceID: "space-1"}, DraftID: "draft-1", ExpectedAggregateVersion: 1}
	later := testNow.Add(time.Hour)
	abandon := ProvisionalDraftAbandonCommand{CommandID: "abandon-1", Principal: telegramOwner, Target: "draft-1", ExpectedAggregateVersion: 1}
	for name, test := range map[string]struct {
		change       func(*Draft, *DraftClaimAndSubmitCommand)
		claim, scope error
	}{
		"nobody claims":         {func(_ *Draft, c *DraftClaimAndSubmitCommand) { c.Target = DraftOwner{} }, ErrDraftNotFound, ErrInvalidDraftCommand},
		"Draft of another chat": {func(_ *Draft, c *DraftClaimAndSubmitCommand) { c.Source.ContextRef = "chat-2" }, ErrDraftNotFound, ErrInvalidDraftCommand},
		"clock behind":          {func(d *Draft, _ *DraftClaimAndSubmitCommand) { d.LastMutation = later.Add(time.Hour) }, ErrInvalidDraftCommand, nil},
		"damaged Draft":         {func(d *Draft, _ *DraftClaimAndSubmitCommand) { d.Content.Title = "Another Cup" }, ErrInvalidDraft, nil},
		"command used before": {func(d *Draft, c *DraftClaimAndSubmitCommand) {
			if _, err := d.AbandonProvisional(abandon, testNow); err != nil {
				t.Error(err)
			}
			c.CommandID = abandon.CommandID
		}, ErrCommandConflict, nil},
		"abandoned Draft": {func(d *Draft, c *DraftClaimAndSubmitCommand) {
			if _, err := d.AbandonProvisional(abandon, testNow); err != nil {
				t.Error(err)
			}
			c.ExpectedAggregateVersion = 2
		}, ErrDraftClosed, nil},
		"claimed by another command": {func(d *Draft, c *DraftClaimAndSubmitCommand) {
			if _, err := ClaimAndSubmitDraft(d, *c, testNow); err != nil {
				t.Error(err)
			}
			c.CommandID = "claim-2"
		}, ErrCommandConflict, ErrCommandConflict},
	} {
		draft, changed := provisionalDraft(t), command
		test.change(draft, &changed)
		if _, err := DraftClaimAndSubmitScope(changed, draft); !errors.Is(err, test.scope) {
			t.Errorf("%s: scope %v, want %v", name, err, test.scope)
		}
		if submission, err := ClaimAndSubmitDraft(draft, changed, later); !errors.Is(err, test.claim) || submission != (DraftSubmission{}) {
			t.Errorf("%s: %+v, %v, want %v", name, submission, err, test.claim)
		}
	}
}

func TestContractNamesOfTheDomainVocabulary(t *testing.T) {
	t.Parallel()
	if got := formatToContract(Format{Kind: FormatKindPreferans9}); !strings.HasPrefix(string(got.TemplateID), "preferans") || got.Parameters.Rounds != 0 {
		t.Errorf("Preferans format = %+v", got)
	}
}
