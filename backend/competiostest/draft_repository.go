package competiostest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

const (
	beforeCommit        = "before-commit"
	responseAfterCommit = "response-after-commit"
)

// DraftRepositoryFactory supplies an optional deterministic fault hook. The
// hook is invoked before every physical transactional write, before commit,
// and after a durable commit but before the response. Point names are owned by
// the adapter; conformance discovers and injects every point it actually emits.
type DraftRepositoryFactory func(func(string) error) competios.DraftRepository

// draftCapability returns a fresh repository as the capability a check needs.
// A repository without it stops the check: see runChecks.
func draftCapability[Capability any](factory DraftRepositoryFactory, hook func(string) error) Capability {
	repository := factory(hook)
	capability, ok := repository.(Capability)
	if !ok {
		panic(fmt.Errorf("draft repository %T does not expose %T", repository, new(Capability)))
	}
	return capability
}

func newMultiDraftRepository(factory DraftRepositoryFactory, hook func(string) error) competios.MultiDraftRepository {
	return draftCapability[competios.MultiDraftRepository](factory, hook)
}

// submittableDraftRepository also reads the competitions a submission creates.
type submittableDraftRepository interface {
	competios.DraftRepository
	competios.Repository
}

type submittableMultiDraftRepository interface {
	competios.MultiDraftRepository
	competios.Repository
}

// draftCheck is one check of a draft repository, run by the default owner.
type draftCheck func(DraftRepositoryFactory, competios.DraftPrincipal, time.Time) []error

func runDraftChecks(factory DraftRepositoryFactory, checks ...draftCheck) (violations []error) {
	for _, check := range checks {
		violations = append(violations, runChecks(func() DraftRepositoryFactory { return factory }, check.run)...)
	}
	return violations
}

func (check draftCheck) run(factory DraftRepositoryFactory) []error {
	return check(factory, competios.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"},
		time.Date(2026, time.January, 10, 12, 0, 0, 0, time.UTC))
}

var errInjectedDraftFault = errors.New("injected repository failure")

// CheckDraftRepository maps the Milestone 1 repository requirements directly:
// AC1 primary-slot convergence, AC4 receipt replay/conflict safety, AC5 atomic
// submission and crash recovery, and AC12 expiry at its exact boundary.
func CheckDraftRepository(factory DraftRepositoryFactory) []error {
	return runDraftChecks(factory, draftRepositoryChecks...)
}

var draftRepositoryChecks = []draftCheck{
	checkDraftLifecycle,
	checkConcurrentStarts,
	checkExpiryMutationCommit,
	checkLedgerBackedUpdateReplayExpiry,
	checkLedgerBackedSubmitReplayExpiry,
	checkStartFaultRecovery,
	checkSubmitFaultRecovery,
}

func checkDraftLifecycle(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	ctx := context.Background()
	var violations []error
	repository := draftCapability[submittableDraftRepository](factory, nil)
	start := startCommand(principal, "start-primary", "draft-primary")
	started := must(repository.StartOrResumeDraft(ctx, start, now))
	if started.DraftID != start.DraftID || started.Replayed {
		violations = append(violations, fmt.Errorf("start outcome = %+v, want new primary draft", started))
	}
	if _, err := repository.Get(ctx, competios.DraftCompetitionID(start.DraftID)); !errors.Is(err, competios.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf("start created a competition: %v", err))
	}

	replayedStart, err := repository.StartOrResumeDraft(ctx, start, now.Add(time.Hour))
	if err != nil || !replayedStart.Replayed || replayedStart.DraftID != started.DraftID ||
		replayedStart.AggregateVersion != started.AggregateVersion {
		violations = append(violations, fmt.Errorf("identical start replay = %+v, %v", replayedStart, err))
	}
	conflictingStart := start
	conflictingStart.DraftID = "other-start-candidate"
	if _, conflictErr := repository.StartOrResumeDraft(ctx, conflictingStart, now.Add(time.Hour)); !errors.Is(conflictErr, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("aC4 conflicting start reuse = %v", conflictErr))
	}

	stored, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
	if err != nil {
		violations = append(violations, fmt.Errorf("get started draft: %w", err))
	} else {
		stored.Content.Title = "caller mutation"
		again, getErr := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
		if getErr != nil || again.Content.Title == "caller mutation" {
			violations = append(violations, fmt.Errorf("draft accessors leaked mutable storage: %v", getErr))
		}
	}

	if stored != nil {
		title := "Updated Raiders"
		update := competios.DraftUpdateCommand{
			CommandID:                "update-primary",
			Principal:                principal,
			Target:                   stored.ID,
			ExpectedAggregateVersion: stored.AggregateVersion,
			Patch:                    competios.DraftPatch{Title: &title},
		}
		updated, updateErr := repository.UpdateDraft(ctx, update, now.Add(2*time.Hour))
		if updateErr != nil || updated.Replayed || updated.AggregateVersion != stored.AggregateVersion+1 {
			violations = append(violations, fmt.Errorf("update = %+v, %v", updated, updateErr))
		}
		replayed, replayErr := repository.UpdateDraft(ctx, update, now.Add(3*time.Hour))
		if replayErr != nil || !replayed.Replayed || replayed.AggregateVersion != updated.AggregateVersion {
			violations = append(violations, fmt.Errorf("update replay = %+v, %v", replayed, replayErr))
		}
		conflict := update
		otherTitle := "conflict"
		conflict.Patch.Title = &otherTitle
		if _, conflictErr := repository.UpdateDraft(ctx, conflict, now.Add(3*time.Hour)); !errors.Is(conflictErr, competios.ErrCommandConflict) {
			violations = append(violations, fmt.Errorf("conflicting update reuse = %v", conflictErr))
		}
	}

	// AC12: an unauthorised boundary read must not mutate, while an authorised
	// read commits expiry and removes the primary slot.
	current, getErr := repository.GetDraft(ctx, principal, start.DraftID, now.Add(3*time.Hour))
	if getErr != nil {
		violations = append(violations, fmt.Errorf("get before expiry: %w", getErr))
	} else {
		outsider := competios.DraftPrincipal{Subject: "other-owner", SpaceID: principal.SpaceID}
		if _, unauthorisedErr := repository.GetDraft(ctx, outsider, current.ID, current.ExpiresAt); !errors.Is(unauthorisedErr, competios.ErrDraftNotFound) {
			violations = append(violations, fmt.Errorf("unauthorised boundary get = %v", unauthorisedErr))
		}
		afterUnauthorised, afterErr := repository.GetDraft(ctx, principal, current.ID, current.ExpiresAt.Add(-time.Nanosecond))
		if afterErr != nil || afterUnauthorised.State != competios.DraftStateActive {
			violations = append(violations, fmt.Errorf("unauthorised read mutated expiry: %+v, %v", afterUnauthorised, afterErr))
		}
		expired, expiryErr := repository.GetDraft(ctx, principal, current.ID, current.ExpiresAt)
		if expiryErr != nil || expired.State != competios.DraftStateExpired {
			violations = append(violations, fmt.Errorf("authorised expiry read = %+v, %v", expired, expiryErr))
		}
		replacement := startCommand(principal, "start-replacement", "draft-replacement")
		replaced, replacementErr := repository.StartOrResumeDraft(ctx, replacement, current.ExpiresAt)
		if replacementErr != nil || replaced.DraftID != replacement.DraftID {
			violations = append(violations, fmt.Errorf("closed-slot replacement = %+v, %v", replaced, replacementErr))
		}
	}

	return violations
}

// CheckMultiDraftRepository adds the Milestone 2 additional-draft and
// primary-switch requirements to the unchanged Milestone 1 repository suite.
func CheckMultiDraftRepository(factory DraftRepositoryFactory) []error {
	return append(CheckDraftRepository(factory), runDraftChecks(factory, append(multiDraftRepositoryChecks, checkLegacyScopedCommandBoundary)...)...)
}

// multiDraftRepositoryChecks are all but checkLegacyScopedCommandBoundary,
// whose hundreds of drafts are too many to repeat for every possible defect of
// an adapter.
var multiDraftRepositoryChecks = []draftCheck{
	checkAdditionalDrafts,
	checkConcurrentPrimarySwitches,
	checkPrimaryPromotionAfterExpiredPrimary,
	checkClosedPrimaryTargets,
	checkPrimarySwitchCommandScope,
	checkPrimaryExpiryAndReplayOrdering,
	checkSharedCommandNamespace,
	checkHistoricalStartReplayPin,
	checkRepositoryOutcomeIsolation,
	oneViolation(checkRulesetPinReadOnly),
	oneViolation(checkStartReplayReadOnly),
	oneViolation(checkAdditionalReplayReadOnly),
	oneViolation(checkPrimarySwitchReplayReadOnly),
	oneViolation(checkUpdateReplayReadOnly),
	oneViolation(checkAbandonReplayReadOnly),
	oneViolation(checkSubmitReplayReadOnly),
	checkAdditionalFaultRecovery,
	checkPrimarySwitchFaultRecovery,
}

func oneViolation(check func(DraftRepositoryFactory, competios.DraftPrincipal, time.Time) error) draftCheck {
	return func(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
		if err := check(factory, principal, now); err != nil {
			return []error{err}
		}
		return nil
	}
}

// replayFaultGate arms every physical-write, commit, and post-commit hook only
// after the first command has succeeded. An exact retry backed by the scoped
// ledger must therefore return its cloned history without reaching any hook.
// Legacy receipts are exercised separately by persistence tests because only an
// adapter can remove their new ledger record.
type replayFaultGate struct {
	armed bool
	seen  []string
}

func (g *replayFaultGate) hook(point string) error {
	if g.armed {
		g.seen = append(g.seen, point)
		return errors.New("replay reached an armed hook")
	}
	return nil
}

func (g *replayFaultGate) assert(name string) error {
	if len(g.seen) != 0 {
		return fmt.Errorf("%s replay reached physical-write/commit/post-commit hooks: %v", name, g.seen)
	}
	return nil
}

func newReadOnlyReplayRepository(factory DraftRepositoryFactory) (competios.MultiDraftRepository, *replayFaultGate) {
	gate := new(replayFaultGate)
	return newMultiDraftRepository(factory, gate.hook), gate
}

func checkRulesetPinReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	command := startCommand(principal, "read-only-pin-start", "read-only-pin-draft")
	must(repository.StartOrResumeDraft(context.Background(), command, now))
	gate.armed = true
	pin, err := repository.GetDraftRulesetPin(context.Background(), principal, command.DraftID)
	if err != nil || pin != command.RulesetVersion {
		return fmt.Errorf("ruleset pin = %q, %v; want %q", pin, err, command.RulesetVersion)
	}
	return gate.assert("ruleset pin")
}

func checkStartReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	command := startCommand(principal, "read-only-start", "read-only-start-draft")
	first := must(repository.StartOrResumeDraft(context.Background(), command, now))
	gate.armed = true
	// The application provider may rotate between a response-lost commit and
	// its exact retry. Every adapter must canonicalise replay validation to the
	// immutable ruleset pin in the durable target, not the mutable provider
	// value carried by the retry.
	command.RulesetVersion = "rotated-provider-v2"
	replayed, err := repository.StartOrResumeDraft(context.Background(), command, now.Add(time.Minute))
	want := first
	want.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("start replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("start")
}

func checkAdditionalReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	command := competios.CreateAdditionalDraftCommand{CommandID: "read-only-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "read-only-additional-draft"}
	first := must(repository.CreateAdditionalDraft(context.Background(), command, now))
	gate.armed = true
	replayed, err := repository.CreateAdditionalDraft(context.Background(), command, now.Add(time.Minute))
	want := first
	want.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("additional replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("additional")
}

func checkPrimarySwitchReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	must(repository.StartOrResumeDraft(context.Background(), startCommand(principal, "read-only-switch-start", "read-only-switch-primary"), now))
	additional := competios.CreateAdditionalDraftCommand{CommandID: "read-only-switch-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "read-only-switch-target"}
	must(repository.CreateAdditionalDraft(context.Background(), additional, now.Add(time.Minute)))
	command := competios.MakePrimaryDraftCommand{CommandID: "read-only-switch", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
	first := must(repository.MakePrimaryDraft(context.Background(), command, now.Add(2*time.Minute)))
	gate.armed = true
	replayed, err := repository.MakePrimaryDraft(context.Background(), command, now.Add(3*time.Minute))
	want := first
	want.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("primary switch replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("primary switch")
}

func checkUpdateReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	start := startCommand(principal, "read-only-update-start", "read-only-update-draft")
	must(repository.StartOrResumeDraft(context.Background(), start, now))
	title := "Read-only update"
	command := competios.DraftUpdateCommand{CommandID: "read-only-update", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
	first := must(repository.UpdateDraft(context.Background(), command, now.Add(time.Minute)))
	gate.armed = true
	replayed, err := repository.UpdateDraft(context.Background(), command, now.Add(2*time.Minute))
	want := first
	want.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("update replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("update")
}

func checkAbandonReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	start := startCommand(principal, "read-only-abandon-start", "read-only-abandon-draft")
	must(repository.StartOrResumeDraft(context.Background(), start, now))
	command := competios.DraftAbandonCommand{CommandID: "read-only-abandon", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	first := must(repository.AbandonDraft(context.Background(), command, now.Add(time.Minute)))
	gate.armed = true
	replayed, err := repository.AbandonDraft(context.Background(), command, now.Add(2*time.Minute))
	want := first
	want.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("abandon replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("abandon")
}

func checkSubmitReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate := newReadOnlyReplayRepository(factory)
	start := startCommand(principal, "read-only-submit-start", "read-only-submit-draft")
	must(repository.StartOrResumeDraft(context.Background(), start, now))
	command := competios.DraftSubmitCommand{CommandID: "read-only-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	first := must(repository.SubmitDraft(context.Background(), command, now.Add(time.Minute)))
	gate.armed = true
	replayed, err := repository.SubmitDraft(context.Background(), command, now.Add(2*time.Minute))
	want := first
	want.Replayed = true
	want.Draft.Replayed = true
	if err != nil || !reflect.DeepEqual(replayed, want) {
		return fmt.Errorf("submit replay = %+v, %v; want pinned %+v", replayed, err, want)
	}
	return gate.assert("submit")
}

func checkRepositoryOutcomeIsolation(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := draftCapability[submittableMultiDraftRepository](factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "outcome-isolation-start", "outcome-isolation-primary")
	must(repository.StartOrResumeDraft(ctx, start, now))
	additional := competios.CreateAdditionalDraftCommand{
		CommandID:      "outcome-isolation-additional",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "outcome-isolation-additional",
	}
	created := must(repository.CreateAdditionalDraft(ctx, additional, now.Add(time.Minute)))
	switchCommand := competios.MakePrimaryDraftCommand{
		CommandID:                "outcome-isolation-switch",
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: created.AggregateVersion,
	}
	switched := must(repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)))
	submit := competios.DraftSubmitCommand{
		CommandID:                "outcome-isolation-submit",
		Principal:                principal,
		Target:                   additional.DraftID,
		ExpectedAggregateVersion: switched.AggregateVersion,
	}
	submitted := must(repository.SubmitDraft(ctx, submit, now.Add(3*time.Minute)))

	creation := func(action competios.DraftCreationAction, commandID string) func() (competios.DraftCreationReceipt, error) {
		return func() (competios.DraftCreationReceipt, error) {
			return repository.GetDraftCreationReceipt(ctx, principal, "chess-raiders", action, commandID)
		}
	}
	mutation := func(commandID string) func() (competios.DraftMutationResult, error) {
		return func() (competios.DraftMutationResult, error) {
			return repository.GetDraftMutationResult(ctx, principal, additional.DraftID, commandID)
		}
	}
	violations := slices.Concat(
		checkIsolatedResult("start", creation(competios.DraftCreationActionStartOrResume, start.CommandID), mutateCreationResult),
		checkIsolatedResult("additional", creation(competios.DraftCreationActionAdditional, additional.CommandID), mutateCreationResult),
		checkIsolatedResult("switch", mutation(switchCommand.CommandID), mutateDraftMutationResult),
		checkIsolatedResult("submit", mutation(submit.CommandID), mutateDraftMutationResult),
	)
	// Neither the drafts nor the competition may alias what callers mutated.
	replayed, err := repository.SubmitDraft(ctx, submit, now.Add(4*time.Minute))
	if err != nil || !replayed.Replayed || !replayed.Draft.Replayed || replayed.CompetitionID != submitted.CompetitionID {
		violations = append(violations, fmt.Errorf("submit replay = %+v, %v", replayed, err))
	}
	if _, err := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(5*time.Minute)); err != nil {
		violations = append(violations, fmt.Errorf("stored draft corrupted by returned outcome mutation: %w", err))
	}
	if _, err := repository.Get(ctx, submitted.CompetitionID); err != nil {
		violations = append(violations, fmt.Errorf("stored competition corrupted by returned outcome mutation: %w", err))
	}
	return violations
}

// checkIsolatedResult requires that a caller cannot change a recorded command
// result by changing the copy it was handed.
func checkIsolatedResult[Result any](name string, read func() (Result, error), mutate func(*Result)) []error {
	first := must(read())
	want := must(json.Marshal(first))
	mutate(&first)
	again, err := read()
	if got := must(json.Marshal(again)); err != nil || !bytes.Equal(got, want) {
		return []error{fmt.Errorf("%s result after caller mutation = %s, %v; want %s", name, got, err, want)}
	}
	return nil
}

// A result without a snapshot has nothing to isolate and stops the check.
func mutateCreationResult(result *competios.DraftCreationReceipt) {
	mutateDraftOutcomeSnapshot(result.Snapshot)
}

func mutateDraftMutationResult(result *competios.DraftMutationResult) {
	mutateDraftOutcomeSnapshot(result.Snapshot)
	if result.CompetitionSnapshot != nil {
		mutateCompetitionOutcomeSnapshot(result.CompetitionSnapshot)
	}
}

func mutateDraftOutcomeSnapshot(snapshot *competios.DraftOutcomeSnapshot) {
	snapshot.DraftID = "caller-mutated-draft"
	snapshot.OwnerSpaceID = "caller-mutated-space"
	snapshot.GameID = "caller-mutated-game"
	snapshot.RulesetVersion = "caller-mutated-ruleset"
	snapshot.Content.Title = "caller-mutated-title"
	snapshot.Content.ParticipantKind = competios.ParticipantKindPerson
	snapshot.Content.Visibility = competios.VisibilityUnlisted
	snapshot.Content.EnrollmentPolicy = competios.EnrollmentPolicyOpen
	snapshot.Content.Format.Kind = competios.FormatKindPreferans9
	snapshot.Content.Format.KnockoutRounds = 7
	snapshot.Content.Format.AllowQualifierFanout = true
	snapshot.Content.RosterPolicy.MinTeamMembers = 7
	snapshot.Content.RosterPolicy.MaxTeamMembers = 8
	snapshot.Content.SeedingPolicy = "caller-mutated-seeding"
	snapshot.Content.SchedulingPolicy = "caller-mutated-scheduling"
	snapshot.Content.EconomicMode = "caller-mutated-economic"
	snapshot.State = competios.DraftStateAbandoned
	snapshot.CompetitionID = "caller-mutated-competition"
	snapshot.AggregateVersion = 97
	snapshot.ContentRevision = 98
	snapshot.CreatedAt = snapshot.CreatedAt.Add(97 * time.Hour)
	snapshot.LastMutation = snapshot.LastMutation.Add(98 * time.Hour)
	snapshot.ExpiresAt = snapshot.ExpiresAt.Add(99 * time.Hour)
}

func mutateCompetitionOutcomeSnapshot(snapshot *competios.CompetitionOutcomeSnapshot) {
	snapshot.CompetitionID = "caller-mutated-competition"
	snapshot.OwnerSpaceID = "caller-mutated-space"
	snapshot.AggregateVersion = 97
	snapshot.State = competios.CompetitionStatusActive
	snapshot.Title = "caller-mutated-title"
	snapshot.GameID = "caller-mutated-game"
	snapshot.RulesetVersion = "caller-mutated-ruleset"
	snapshot.ParticipantKind = competios.ParticipantKindPerson
	snapshot.Visibility = competios.VisibilityUnlisted
	snapshot.EnrollmentPolicy = competios.EnrollmentPolicyOpen
	snapshot.Format.Kind = competios.FormatKindPreferans9
	snapshot.Format.KnockoutRounds = 7
	snapshot.Format.AllowQualifierFanout = true
	snapshot.EnrolledCount = 97
	snapshot.WaitlistedCount = 98
}

func checkLegacyScopedCommandBoundary(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	return checkScopedCommandsBeyond(competios.MaxLegacyScopedCommandDrafts)(factory, principal, now)
}

// checkScopedCommandsBeyond proves that an owner with drafts additional drafts
// keeps every replay and every ordinary command.
func checkScopedCommandsBeyond(drafts int) draftCheck {
	return func(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
		return checkScopedCommandBoundary(drafts, factory, principal, now)
	}
}

func checkScopedCommandBoundary(drafts int, factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := draftCapability[submittableMultiDraftRepository](factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "legacy-limit-start", "legacy-limit-primary")
	must(repository.StartOrResumeDraft(ctx, start, now))
	var ledgerBackedCommand competios.CreateAdditionalDraftCommand
	var ledgerBackedOutcome competios.StartOrResumeDraftOutcome
	for index := range drafts {
		command := competios.CreateAdditionalDraftCommand{
			CommandID:      fmt.Sprintf("legacy-limit-add-%03d", index),
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        competios.DraftID(fmt.Sprintf("legacy-limit-draft-%03d", index)),
		}
		created := must(repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second)))
		if index == 0 {
			ledgerBackedCommand = command
			ledgerBackedOutcome = created
		}
	}

	beforeDraft := must(repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour)))
	beforePrimary := must(repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Hour)))
	beforeList := must(repository.ListDrafts(ctx, principal, now.Add(time.Hour)))
	ledgerBackedDraftBefore := must(repository.GetDraft(ctx, principal, ledgerBackedCommand.DraftID, now.Add(time.Hour)))
	wantReplay := ledgerBackedOutcome
	wantReplay.Replayed = true
	replayed, replayErr := repository.CreateAdditionalDraft(ctx, ledgerBackedCommand, now.Add(time.Hour))
	if replayErr != nil || !reflect.DeepEqual(replayed, wantReplay) {
		return []error{fmt.Errorf("ledger-backed over-limit replay = %+v, %v; want pinned %+v", replayed, replayErr, wantReplay)}
	}
	ledgerBackedDraftAfter, replayDraftErr := repository.GetDraft(ctx, principal, ledgerBackedCommand.DraftID, now.Add(time.Hour))
	primaryAfterReplay, replayPrimaryErr := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Hour))
	listAfterReplay, replayListErr := repository.ListDrafts(ctx, principal, now.Add(time.Hour))
	if replayDraftErr != nil || replayPrimaryErr != nil || replayListErr != nil ||
		!reflect.DeepEqual(ledgerBackedDraftAfter, ledgerBackedDraftBefore) ||
		!reflect.DeepEqual(primaryAfterReplay, beforePrimary) ||
		!reflect.DeepEqual(listAfterReplay, beforeList) {
		return []error{fmt.Errorf(
			"ledger-backed over-limit replay mutated state: draft=%v primary=%v list=%v",
			replayDraftErr,
			replayPrimaryErr,
			replayListErr,
		)}
	}
	command := competios.DraftSubmitCommand{
		CommandID:                "legacy-limit-submit",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: beforeDraft.AggregateVersion,
	}
	competitionID := competios.DraftCompetitionID(start.DraftID)
	var violations []error
	submitted, submitErr := repository.SubmitDraft(ctx, command, now.Add(2*time.Hour))
	if submitErr != nil || submitted.CompetitionID != competitionID {
		violations = append(violations, fmt.Errorf("over-limit submit = %+v, %v; want competition %q", submitted, submitErr, competitionID))
	}
	if competition, getErr := repository.Get(ctx, competitionID); getErr != nil || competition == nil {
		violations = append(violations, fmt.Errorf("over-limit submit competition = %+v, %v", competition, getErr))
	}

	// Once the legacy namespace is sealed, the owner can continue using every
	// ordinary command shape beyond the former scan bound. The original draft
	// remains history; a normal start creates a fresh primary slot.
	replacementStart := startCommand(principal, "legacy-limit-replacement-start", "legacy-limit-replacement")
	replacement, replacementErr := repository.StartOrResumeDraft(ctx, replacementStart, now.Add(3*time.Hour))
	if replacementErr != nil || replacement.DraftID != replacementStart.DraftID {
		violations = append(violations, fmt.Errorf("over-limit replacement start = %+v, %v", replacement, replacementErr))
	}
	if replacementErr == nil {
		title := "sealed namespace update"
		updated, updateErr := repository.UpdateDraft(ctx, competios.DraftUpdateCommand{
			CommandID:                "legacy-limit-update",
			Principal:                principal,
			Target:                   replacement.DraftID,
			ExpectedAggregateVersion: replacement.AggregateVersion,
			Patch:                    competios.DraftPatch{Title: &title},
		}, now.Add(4*time.Hour))
		if updateErr != nil || updated.Replayed {
			violations = append(violations, fmt.Errorf("over-limit update = %+v, %v", updated, updateErr))
		}
	}

	abandoned, abandonErr := repository.AbandonDraft(ctx, competios.DraftAbandonCommand{
		CommandID:                "legacy-limit-abandon",
		Principal:                principal,
		Target:                   ledgerBackedCommand.DraftID,
		ExpectedAggregateVersion: ledgerBackedDraftBefore.AggregateVersion,
	}, now.Add(5*time.Hour))
	if abandonErr != nil || abandoned.Replayed || abandoned.State != competios.DraftStateAbandoned {
		violations = append(violations, fmt.Errorf("over-limit abandon = %+v, %v", abandoned, abandonErr))
	}

	postBoundaryAdditional := competios.CreateAdditionalDraftCommand{
		CommandID:      "legacy-limit-post-boundary-additional",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "legacy-limit-post-boundary-draft",
	}
	if created, createErr := repository.CreateAdditionalDraft(ctx, postBoundaryAdditional, now.Add(6*time.Hour)); createErr != nil || created.DraftID != postBoundaryAdditional.DraftID {
		violations = append(violations, fmt.Errorf("over-limit additional = %+v, %v", created, createErr))
	}

	// A scoped command ID remains globally reserved inside the principal/Space/
	// game namespace even after the bounded legacy scan is sealed.
	conflictingStartID := postBoundaryAdditional
	conflictingStartID.CommandID = start.CommandID
	conflictingStartID.DraftID = "legacy-limit-conflicting-draft"
	if _, conflictErr := repository.CreateAdditionalDraft(ctx, conflictingStartID, now.Add(7*time.Hour)); !errors.Is(conflictErr, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("over-limit scoped command collision = %v, want ErrCommandConflict", conflictErr))
	}
	return violations
}

func checkPrimaryExpiryAndReplayOrdering(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "primary-expiry-a", "primary-expiry-a")
	must(repository.StartOrResumeDraft(ctx, start, now))
	b := competios.CreateAdditionalDraftCommand{CommandID: "primary-expiry-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "primary-expiry-b"}
	created := must(repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute)))
	switchCommand := competios.MakePrimaryDraftCommand{CommandID: "primary-expiry-switch", Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: created.AggregateVersion}
	must(repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)))
	promoted := must(repository.GetDraft(ctx, principal, b.DraftID, now.Add(2*time.Minute)))
	must(repository.GetDraft(ctx, principal, b.DraftID, promoted.ExpiresAt))
	if _, err := repository.MakePrimaryDraft(ctx, switchCommand, promoted.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) && !errors.Is(err, competios.ErrDraftNotFound) {
		return []error{fmt.Errorf("expired target switch replay = %v, want expired/not found", err)}
	}
	if primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", promoted.ExpiresAt); !errors.Is(err, competios.ErrDraftNotFound) || primary != nil {
		return []error{fmt.Errorf("expired switch target left primary = %+v, %v", primary, err)}
	}
	return nil
}

func checkSharedCommandNamespace(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "shared-start", "shared-a")
	must(repository.StartOrResumeDraft(ctx, start, now))
	b := competios.CreateAdditionalDraftCommand{CommandID: "shared-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "shared-b"}
	bOutcome := must(repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute)))
	var violations []error
	if _, err := repository.CreateAdditionalDraft(ctx, competios.CreateAdditionalDraftCommand{CommandID: start.CommandID, Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "shared-c"}, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("start/additional command collision = %v", err))
	}
	title := "shared update"
	update := competios.DraftUpdateCommand{CommandID: "shared-update", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
	if _, err := repository.UpdateDraft(ctx, update, now.Add(2*time.Minute)); err != nil {
		violations = append(violations, fmt.Errorf("seed shared update: %v", err))
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: update.CommandID, Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: bOutcome.AggregateVersion}, now.Add(3*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("update/switch command collision = %v", err))
	}
	switchCommand := competios.MakePrimaryDraftCommand{CommandID: "shared-switch", Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: bOutcome.AggregateVersion}
	if _, err := repository.MakePrimaryDraft(ctx, switchCommand, now.Add(3*time.Minute)); err != nil {
		violations = append(violations, fmt.Errorf("seed shared switch: %v", err))
	}
	if _, err := repository.UpdateDraft(ctx, competios.DraftUpdateCommand{CommandID: switchCommand.CommandID, Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: bOutcome.AggregateVersion + 1, Patch: competios.DraftPatch{Title: &title}}, now.Add(4*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("switch/update command collision = %v", err))
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: b.CommandID, Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 2}, now.Add(4*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("additional/switch command collision = %v", err))
	}
	return violations
}

func checkHistoricalStartReplayPin(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "historical-start", "historical-a")
	started := must(repository.StartOrResumeDraft(ctx, start, now))
	startResult := must(repository.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID))
	b := competios.CreateAdditionalDraftCommand{CommandID: "historical-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "historical-b"}
	additional := must(repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute)))
	must(repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "historical-switch", Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(2*time.Minute)))
	replayed, err := repository.StartOrResumeDraft(ctx, start, now.Add(3*time.Minute))
	if err != nil || !replayed.Replayed || replayed.DraftID != started.DraftID ||
		replayed.AggregateVersion != started.AggregateVersion || replayed.ContentRevision != started.ContentRevision ||
		!replayed.ExpiresAt.Equal(started.ExpiresAt) {
		return []error{fmt.Errorf("historical start replay = %+v, %v; want pinned %+v", replayed, err, started)}
	}
	replayedResult, err := repository.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID)
	if err != nil || !reflect.DeepEqual(replayedResult, startResult) {
		return []error{fmt.Errorf("historical start result replay = %+v, %v; want pinned %+v", replayedResult, err, startResult)}
	}
	return nil
}

// faultDrill records what an armed repository does and fails the chosen
// occurrence of one of its fault points.
type faultDrill struct {
	target faultOccurrence
	armed  bool
	seen   []string
}

func (d *faultDrill) hook(point string) error {
	if !d.armed {
		return nil
	}
	d.seen = append(d.seen, point)
	if point == d.target.point && countOf(d.seen, point) == d.target.occurrence {
		return errInjectedDraftFault
	}
	return nil
}

// check requires that the armed command failed exactly where it was told to,
// and disarms the drill.
func (d *faultDrill) check(operation string, err error) (violations []error) {
	d.armed = false
	if !errors.Is(err, errInjectedDraftFault) {
		violations = append(violations, fmt.Errorf("%s fault %s = %v", operation, d.target, err))
	}
	if len(d.seen) == 0 || d.seen[len(d.seen)-1] != d.target.point {
		violations = append(violations, fmt.Errorf("%s fault %s trace = %v", operation, d.target, d.seen))
	}
	return violations
}

// committed tells whether the fault hit after the commit: the command took
// effect, only its response was lost, and a retry must be a replay.
func (d *faultDrill) committed() bool { return d.target.point == responseAfterCommit }

func checkAdditionalFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) (violations []error) {
	ctx := context.Background()
	command := competios.CreateAdditionalDraftCommand{CommandID: "fault-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "fault-additional-draft"}
	discovery := &faultDrill{armed: true}
	must(newMultiDraftRepository(factory, discovery.hook).CreateAdditionalDraft(ctx, command, now))
	for _, target := range must(discoverMilestoneTwoFaultOccurrences("additional", discovery.seen)) {
		drill := &faultDrill{target: target, armed: true}
		repository := newMultiDraftRepository(factory, drill.hook)
		_, err := repository.CreateAdditionalDraft(ctx, command, now)
		violations = append(violations, drill.check("additional", err)...)
		drafts, err := repository.ListDrafts(ctx, principal, now.Add(time.Minute))
		if err != nil || len(drafts) != boolCount(drill.committed()) {
			violations = append(violations, fmt.Errorf("additional fault %s partial state = %+v, %v", target, drafts, err))
		}
		retried, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute))
		if err != nil || retried.DraftID != command.DraftID || retried.Replayed != drill.committed() {
			violations = append(violations, fmt.Errorf("additional recovery %s = %+v, %v", target, retried, err))
		}
	}
	return violations
}

func checkPrimarySwitchFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) (violations []error) {
	ctx := context.Background()
	start := startCommand(principal, "switch-fault-start", "switch-fault-primary")
	additional := competios.CreateAdditionalDraftCommand{CommandID: "switch-fault-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-fault-additional"}
	command := competios.MakePrimaryDraftCommand{CommandID: "switch-fault", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
	seeded := func(drill *faultDrill) competios.MultiDraftRepository {
		repository := newMultiDraftRepository(factory, drill.hook)
		must(repository.StartOrResumeDraft(ctx, start, now))
		must(repository.CreateAdditionalDraft(ctx, additional, now))
		drill.armed = true
		return repository
	}
	discovery := new(faultDrill)
	must(seeded(discovery).MakePrimaryDraft(ctx, command, now.Add(time.Minute)))
	for _, target := range must(discoverMilestoneTwoFaultOccurrences("primary switch", discovery.seen)) {
		drill := &faultDrill{target: target}
		repository := seeded(drill)
		_, err := repository.MakePrimaryDraft(ctx, command, now.Add(time.Minute))
		violations = append(violations, drill.check("primary switch", err)...)
		wantPrimary, wantVersion := start.DraftID, int64(1)
		if drill.committed() {
			wantPrimary, wantVersion = additional.DraftID, 2
		}
		primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Minute))
		if err != nil || primary.ID != wantPrimary {
			violations = append(violations, fmt.Errorf("switch fault %s primary = %+v, %v", target, primary, err))
		}
		drafts, err := repository.ListDrafts(ctx, principal, now.Add(time.Minute))
		if err != nil || len(drafts) != 2 || drafts[0].AggregateVersion != wantVersion || drafts[1].AggregateVersion != wantVersion {
			violations = append(violations, fmt.Errorf("switch fault %s partial drafts = %+v, %v, want both at version %d", target, drafts, err, wantVersion))
		}
		retried, err := repository.MakePrimaryDraft(ctx, command, now.Add(2*time.Minute))
		if err != nil || retried.Replayed != drill.committed() {
			violations = append(violations, fmt.Errorf("switch recovery %s = %+v, %v", target, retried, err))
		}
	}
	return violations
}

func checkAdditionalDrafts(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "additional-primary-start", "additional-primary")
	must(repository.StartOrResumeDraft(ctx, start, now))
	additionalCommand := competios.CreateAdditionalDraftCommand{CommandID: "create-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "draft-additional"}
	additional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute))
	if err != nil || additional.Replayed || additional.DraftID != additionalCommand.DraftID {
		return []error{fmt.Errorf("create additional = %+v, %v", additional, err)}
	}
	var violations []error
	if replay, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(2*time.Minute)); err != nil || !replay.Replayed || replay.DraftID != additional.DraftID {
		violations = append(violations, fmt.Errorf("additional replay = %+v, %v", replay, err))
	}
	conflict := additionalCommand
	conflict.DraftID = "other-additional"
	if _, err := repository.CreateAdditionalDraft(ctx, conflict, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("additional conflict = %v", err))
	}
	primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(2*time.Minute))
	if err != nil || primary.ID != start.DraftID {
		violations = append(violations, fmt.Errorf("additional moved primary = %+v, %v", primary, err))
		return violations
	}
	switched, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-additional-primary", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(3*time.Minute))
	if err != nil || switched.Replayed || switched.AggregateVersion != additional.AggregateVersion+1 {
		violations = append(violations, fmt.Errorf("make primary = %+v, %v", switched, err))
		return violations
	}
	previousAfterSwitch, previousErr := repository.GetDraft(ctx, principal, start.DraftID, now.Add(3*time.Minute))
	targetAfterSwitch, targetErr := repository.GetDraft(ctx, principal, additional.DraftID, now.Add(3*time.Minute))
	switchAt := now.Add(3 * time.Minute).UTC()
	if previousErr != nil || targetErr != nil ||
		!previousAfterSwitch.LastMutation.Equal(switchAt) || !targetAfterSwitch.LastMutation.Equal(switchAt) ||
		!previousAfterSwitch.ExpiresAt.Equal(switchAt.Add(30*24*time.Hour)) ||
		!targetAfterSwitch.ExpiresAt.Equal(switchAt.Add(30*24*time.Hour)) {
		violations = append(violations, fmt.Errorf("primary switch did not refresh both drafts: previous=%+v/%v target=%+v/%v", previousAfterSwitch, previousErr, targetAfterSwitch, targetErr))
	}
	if replay, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-additional-primary", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(4*time.Minute)); err != nil || !replay.Replayed || replay.AggregateVersion != switched.AggregateVersion {
		violations = append(violations, fmt.Errorf("make primary replay = %+v, %v", replay, err))
	}
	primary, err = repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(4*time.Minute))
	if err != nil || primary.ID != additional.DraftID {
		violations = append(violations, fmt.Errorf("switched primary = %+v, %v", primary, err))
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-current-primary", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: switched.AggregateVersion}, now.Add(4*time.Minute)); !errors.Is(err, competios.ErrInvalidDraftCommand) {
		violations = append(violations, fmt.Errorf("making current primary with a new command = %v, want ErrInvalidDraftCommand", err))
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-old-primary-stale", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}, now.Add(4*time.Minute)); !errors.Is(err, competios.ErrDraftStaleVersion) {
		violations = append(violations, fmt.Errorf("stale make primary = %v", err))
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-original-primary", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 2}, now.Add(5*time.Minute)); err != nil {
		violations = append(violations, fmt.Errorf("switch back to original primary = %v", err))
	}
	if replay, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-additional-primary", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(6*time.Minute)); err != nil || !replay.Replayed {
		violations = append(violations, fmt.Errorf("historical make-primary replay = %+v, %v", replay, err))
	}
	primary, err = repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(6*time.Minute))
	if err != nil || primary.ID != start.DraftID {
		violations = append(violations, fmt.Errorf("historical replay moved primary = %+v, %v", primary, err))
	}
	return violations
}

func checkPrimaryPromotionAfterExpiredPrimary(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "expired-primary-start", "expired-primary")
	must(repository.StartOrResumeDraft(ctx, start, now))
	additionalCommand := competios.CreateAdditionalDraftCommand{CommandID: "expired-primary-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expired-primary-additional"}
	additional := must(repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute)))
	primary := must(repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Minute)))
	if _, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", primary.ExpiresAt); !errors.Is(err, competios.ErrDraftNotFound) {
		return []error{fmt.Errorf("expire old primary = %v", err)}
	}
	switched, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "promote-after-expiry", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, primary.ExpiresAt)
	if err != nil || switched.Replayed || switched.DraftID != additional.DraftID || switched.AggregateVersion != additional.AggregateVersion+1 {
		return []error{fmt.Errorf("promote after expired primary = %+v, %v", switched, err)}
	}
	promoted, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", primary.ExpiresAt)
	if err != nil || promoted.ID != additional.DraftID {
		return []error{fmt.Errorf("promoted primary after expiry = %+v, %v", promoted, err)}
	}
	return nil
}

func checkClosedPrimaryTargets(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	must(repository.StartOrResumeDraft(ctx, startCommand(principal, "closed-target-start", "closed-target-primary"), now))
	abandoned := competios.CreateAdditionalDraftCommand{CommandID: "closed-target-abandoned", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "closed-target-abandoned"}
	must(repository.CreateAdditionalDraft(ctx, abandoned, now.Add(time.Minute)))
	must(repository.AbandonDraft(ctx, competios.DraftAbandonCommand{CommandID: "close-target", Principal: principal, Target: abandoned.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)))
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-abandoned-primary", Principal: principal, Target: abandoned.DraftID, ExpectedAggregateVersion: 2}, now.Add(3*time.Minute)); !errors.Is(err, competios.ErrDraftClosed) {
		return []error{fmt.Errorf("abandoned target error = %v, want ErrDraftClosed", err)}
	}
	expiring := competios.CreateAdditionalDraftCommand{CommandID: "closed-target-expiring", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "closed-target-expiring"}
	must(repository.CreateAdditionalDraft(ctx, expiring, now.Add(4*time.Minute)))
	draft := must(repository.GetDraft(ctx, principal, expiring.DraftID, now.Add(4*time.Minute)))
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-expired-primary", Principal: principal, Target: expiring.DraftID, ExpectedAggregateVersion: 1}, draft.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("expired target error = %v, want ErrDraftExpired", err)}
	}
	return nil
}

func checkPrimarySwitchCommandScope(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "scoped-switch-start", "scoped-switch-a")
	must(repository.StartOrResumeDraft(ctx, start, now))
	for _, id := range []competios.DraftID{"scoped-switch-b", "scoped-switch-c", "scoped-switch-d"} {
		must(repository.CreateAdditionalDraft(ctx, competios.CreateAdditionalDraftCommand{CommandID: "create-" + string(id), Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: id}, now.Add(time.Minute)))
	}
	first := competios.MakePrimaryDraftCommand{CommandID: "scoped-switch-x", Principal: principal, Target: "scoped-switch-b", ExpectedAggregateVersion: 1}
	must(repository.MakePrimaryDraft(ctx, first, now.Add(2*time.Minute)))
	must(repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "scoped-switch-y", Principal: principal, Target: "scoped-switch-c", ExpectedAggregateVersion: 1}, now.Add(3*time.Minute)))
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "scoped-switch-x", Principal: principal, Target: "scoped-switch-d", ExpectedAggregateVersion: 1}, now.Add(4*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		return []error{fmt.Errorf("cross-target command reuse = %v, want ErrCommandConflict", err)}
	}
	replayed, err := repository.MakePrimaryDraft(ctx, first, now.Add(4*time.Minute))
	if err != nil || !replayed.Replayed || replayed.AggregateVersion != 2 {
		return []error{fmt.Errorf("historical scoped switch replay = %+v, %v", replayed, err)}
	}
	primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(4*time.Minute))
	if err != nil || primary.ID != "scoped-switch-c" {
		return []error{fmt.Errorf("historical scoped replay moved primary = %+v, %v", primary, err)}
	}
	return nil
}

func checkConcurrentPrimarySwitches(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := newMultiDraftRepository(factory, nil)
	ctx := context.Background()
	start := startCommand(principal, "switch-race-start", "switch-race-primary")
	must(repository.StartOrResumeDraft(ctx, start, now))
	commands := []competios.CreateAdditionalDraftCommand{
		{CommandID: "switch-race-a", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-race-a"},
		{CommandID: "switch-race-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-race-b"},
	}
	for _, command := range commands {
		must(repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute)))
	}
	violations := checkRace("concurrent switch", len(commands), nil, race(len(commands), func(contender int) error {
		command := commands[contender]
		_, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "switch-" + command.CommandID, Principal: principal, Target: command.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute))
		return err
	}))
	primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(3*time.Minute))
	if err != nil || (primary.ID != commands[0].DraftID && primary.ID != commands[1].DraftID) {
		violations = append(violations, fmt.Errorf("concurrent switch final primary = %+v, %v", primary, err))
	}
	drafts, err := repository.ListDrafts(ctx, principal, now.Add(3*time.Minute))
	if err != nil || len(drafts) != 3 {
		violations = append(violations, fmt.Errorf("concurrent switch partial drafts = %+v, %v", drafts, err))
	}
	return violations
}

func checkExpiryMutationCommit(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := factory(nil)
	ctx := context.Background()
	startReplay := startCommand(principal, "expiry-start-replay", "expiry-start-replay-draft")
	must(repository.StartOrResumeDraft(ctx, startReplay, now))
	startReplayDraft := must(repository.GetDraft(ctx, principal, startReplay.DraftID, now))
	if _, err := repository.StartOrResumeDraft(
		ctx,
		startReplay,
		startReplayDraft.ExpiresAt,
	); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("expired start replay error = %v, want ErrDraftExpired", err)}
	}
	expiredStartReplay, err := repository.GetDraft(
		ctx,
		principal,
		startReplay.DraftID,
		startReplayDraft.ExpiresAt,
	)
	if err != nil || expiredStartReplay.State != competios.DraftStateExpired {
		return []error{fmt.Errorf(
			"expired start replay did not commit expiry: %+v, %v",
			expiredStartReplay,
			err,
		)}
	}

	start := startCommand(principal, "expiry-mutation-start", "expiry-mutation-draft")
	must(repository.StartOrResumeDraft(ctx, start, now))
	draft := must(repository.GetDraft(ctx, principal, start.DraftID, now))
	title := "stale after expiry"
	command := competios.DraftUpdateCommand{
		CommandID:                "expiry-mutation-update",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, command, draft.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("expired mutation error = %v, want ErrDraftExpired", err)}
	}
	persisted, err := repository.GetDraft(ctx, principal, draft.ID, draft.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateExpired || persisted.Content.Title == title {
		return []error{fmt.Errorf("aC12 expired mutation did not commit expiry only: %+v, %v", persisted, err)}
	}
	listStart := startCommand(principal, "list-expiry-start", "list-expiry-draft")
	must(repository.StartOrResumeDraft(ctx, listStart, draft.ExpiresAt))
	listed, err := repository.ListDrafts(ctx, principal, draft.ExpiresAt.Add(30*24*time.Hour))
	if err != nil || !slices.ContainsFunc(listed, func(listed *competios.Draft) bool {
		return listed.ID == listStart.DraftID && listed.State == competios.DraftStateExpired
	}) {
		return []error{fmt.Errorf("aC12 list did not persist draft expiry: %+v, %v", listed, err)}
	}
	return nil
}

// The two ledger-backed expiry checks prove that deterministic expiry is
// evaluated after current ownership checks but before either scoped-ledger
// replay or legacy receipt migration. Update remains active until the boundary
// and must therefore persist expiry and remove its slot. A successfully
// submitted draft is already closed, so its exact boundary retry returns the
// precise closed-state error without reviving the stale submission outcome.
func checkLedgerBackedUpdateReplayExpiry(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	var violations []error
	trace := new(faultDrill)
	repository := draftCapability[submittableDraftRepository](factory, trace.hook)
	ctx := context.Background()
	start := startCommand(principal, "expiry-ledger-update-start", "expiry-ledger-update-draft")
	must(repository.StartOrResumeDraft(ctx, start, now))
	title := "Ledger-backed update before expiry"
	command := competios.DraftUpdateCommand{
		CommandID:                "expiry-ledger-update",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: 1,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	updated := must(repository.UpdateDraft(ctx, command, now.Add(time.Minute)))
	trace.armed = true
	replayed, replayErr := repository.UpdateDraft(ctx, command, updated.ExpiresAt)
	trace.armed = false
	if !errors.Is(replayErr, competios.ErrDraftExpired) || replayed != (competios.DraftMutationOutcome{}) {
		return []error{fmt.Errorf(
			"ledger-backed update replay at expiry = %+v, %v; want zero outcome and ErrDraftExpired",
			replayed,
			replayErr,
		)}
	}
	if containsPrefix(trace.seen, "before-write:scoped-command") || !slices.Contains(trace.seen, beforeCommit) ||
		!slices.Contains(trace.seen, responseAfterCommit) || !containsPrefix(trace.seen, "before-write:") {
		violations = append(violations, fmt.Errorf(
			"ledger-backed update expiry trace = %v; want expiry writes, commit and post-commit response but no scoped ledger rewrite",
			trace.seen,
		))
	}
	persisted, err := repository.GetDraft(ctx, principal, start.DraftID, updated.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateExpired ||
		persisted.Content.Title != title ||
		persisted.AggregateVersion != updated.AggregateVersion+1 ||
		persisted.ContentRevision != updated.ContentRevision+1 {
		violations = append(violations, fmt.Errorf(
			"ledger-backed update expiry projection = %+v, %v; want persisted expiry over updated content",
			persisted,
			err,
		))
	}
	replacement := startCommand(principal, "expiry-ledger-update-replacement", "expiry-ledger-update-replacement-draft")
	restarted, err := repository.StartOrResumeDraft(ctx, replacement, updated.ExpiresAt)
	if err != nil || restarted.DraftID != replacement.DraftID {
		violations = append(violations, fmt.Errorf("ledger-backed update expiry replacement = %+v, %v; want new primary", restarted, err))
	}
	return violations
}

func checkLedgerBackedSubmitReplayExpiry(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	var violations []error
	trace := new(faultDrill)
	repository := draftCapability[submittableDraftRepository](factory, trace.hook)
	ctx := context.Background()
	start := startCommand(principal, "expiry-ledger-submit-start", "expiry-ledger-submit-draft")
	started := must(repository.StartOrResumeDraft(ctx, start, now))
	command := competios.DraftSubmitCommand{
		CommandID:                "expiry-ledger-submit",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
	}
	submitted := must(repository.SubmitDraft(ctx, command, now.Add(time.Minute)))
	trace.armed = true
	replayed, replayErr := repository.SubmitDraft(ctx, command, started.ExpiresAt)
	trace.armed = false
	if !errors.Is(replayErr, competios.ErrDraftClosed) || replayed != (competios.DraftSubmissionOutcome{}) || len(trace.seen) != 0 {
		return []error{fmt.Errorf(
			"ledger-backed submit replay at expiry = %+v, %v with hooks %v; want zero outcome, ErrDraftClosed and no hook",
			replayed,
			replayErr,
			trace.seen,
		)}
	}
	persisted, err := repository.GetDraft(ctx, principal, start.DraftID, started.ExpiresAt)
	if err != nil || persisted.State != competios.DraftStateSubmitted ||
		persisted.CompetitionID != submitted.CompetitionID {
		violations = append(violations, fmt.Errorf(
			"ledger-backed submit boundary state = %+v, %v; want original closed submission",
			persisted,
			err,
		))
	}
	replacement := startCommand(principal, "expiry-ledger-submit-replacement", "expiry-ledger-submit-replacement-draft")
	restarted, err := repository.StartOrResumeDraft(ctx, replacement, started.ExpiresAt)
	if err != nil || restarted.DraftID != replacement.DraftID {
		violations = append(violations, fmt.Errorf("ledger-backed submit boundary replacement = %+v, %v; want new primary", restarted, err))
	}
	competition, err := repository.Get(ctx, submitted.CompetitionID)
	if err != nil || competition == nil || competition.ID != submitted.CompetitionID {
		violations = append(violations, fmt.Errorf(
			"ledger-backed submit boundary competition = %+v, %v; want original competition",
			competition,
			err,
		))
	}
	return violations
}

func checkConcurrentStarts(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := factory(nil)
	ctx := context.Background()
	const contenders = 24
	draftIDs := make([]competios.DraftID, contenders)
	violations := checkRace("aC1 concurrent start", contenders, nil, race(contenders, func(index int) error {
		outcome, err := repository.StartOrResumeDraft(ctx, startCommand(principal, fmt.Sprintf("race-%d", index), competios.DraftID(fmt.Sprintf("candidate-%d", index))), now)
		draftIDs[index] = outcome.DraftID
		return err
	}))
	draftID := draftIDs[0]
	for _, other := range draftIDs {
		if other != draftID {
			violations = append(violations, fmt.Errorf("aC1 concurrent starts returned %q and %q", draftID, other))
		}
	}
	drafts, err := repository.ListDrafts(ctx, principal, now)
	if err != nil || len(drafts) != 1 || (len(drafts) == 1 && drafts[0].ID != draftID) {
		violations = append(violations, fmt.Errorf("aC1 concurrent start commits = %+v, %v", drafts, err))
	}
	return violations
}

func checkStartFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) (violations []error) {
	ctx := context.Background()
	command := startCommand(principal, "fault-start", "fault-start-draft")
	discovery := &faultDrill{armed: true}
	must(factory(discovery.hook).StartOrResumeDraft(ctx, command, now))
	if !containsPrefix(discovery.seen, "before-write:scoped-command-namespace") {
		violations = append(violations, fmt.Errorf("start fault discovery omitted scoped-command namespace migration write: %v", discovery.seen))
	}
	for _, target := range must(discoverFaultPoints("start", discovery.seen)) {
		drill := &faultDrill{target: target, armed: true}
		repository := factory(drill.hook)
		_, err := repository.StartOrResumeDraft(ctx, command, now)
		violations = append(violations, drill.check("start", err)...)
		drafts, err := repository.ListDrafts(ctx, principal, now.Add(time.Minute))
		if err != nil || len(drafts) != boolCount(drill.committed()) {
			violations = append(violations, fmt.Errorf("start fault %s partial state before retry = %+v, %v", target, drafts, err))
		}
		retried, err := repository.StartOrResumeDraft(ctx, command, now.Add(time.Minute))
		if err != nil || retried.DraftID != command.DraftID || retried.Replayed != drill.committed() {
			violations = append(violations, fmt.Errorf("start recovery %s = %+v, %v", target, retried, err))
		}
		if drafts, err = repository.ListDrafts(ctx, principal, now.Add(time.Minute)); err != nil || len(drafts) != 1 {
			violations = append(violations, fmt.Errorf("start recovery %s left drafts %+v, %v", target, drafts, err))
		}
	}
	return violations
}

func checkSubmitFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) (violations []error) {
	ctx := context.Background()
	start := startCommand(principal, "submit-start", "submit-draft")
	submit := competios.DraftSubmitCommand{CommandID: "submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	competitionID := competios.DraftCompetitionID(start.DraftID)
	seeded := func(drill *faultDrill) submittableDraftRepository {
		repository := draftCapability[submittableDraftRepository](factory, drill.hook)
		must(repository.StartOrResumeDraft(ctx, start, now))
		drill.armed = true
		return repository
	}
	discovery := new(faultDrill)
	must(seeded(discovery).SubmitDraft(ctx, submit, now.Add(time.Hour)))
	for _, target := range must(discoverFaultPoints("submit", discovery.seen)) {
		drill := &faultDrill{target: target}
		repository := seeded(drill)
		_, err := repository.SubmitDraft(ctx, submit, now.Add(time.Hour))
		violations = append(violations, drill.check("submit", err)...)
		wantState, wantCompetition := competios.DraftStateActive, competios.ErrCompetitionNotFound
		if drill.committed() {
			wantState, wantCompetition = competios.DraftStateSubmitted, nil
		}
		draft, draftErr := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
		_, competitionErr := repository.Get(ctx, competitionID)
		if draftErr != nil || draft.State != wantState || !errors.Is(competitionErr, wantCompetition) {
			violations = append(violations, fmt.Errorf("submit fault %s left partial state before retry: draft=%+v/%v competition=%v", target, draft, draftErr, competitionErr))
		}
		retried, err := repository.SubmitDraft(ctx, submit, now.Add(2*time.Hour))
		if err != nil || retried.CompetitionID != competitionID || retried.Replayed != drill.committed() {
			violations = append(violations, fmt.Errorf("submit recovery %s = %+v, %v", target, retried, err))
		}
		draft, draftErr = repository.GetDraft(ctx, principal, start.DraftID, now.Add(2*time.Hour))
		competition := must(repository.Get(ctx, competitionID))
		receipt := competition.ProcessedCommands[submit.CommandID]
		if draftErr != nil || draft.State != competios.DraftStateSubmitted || competition.Validate() != nil ||
			receipt.Action != "create-competition" || receipt.PreviousAggregateVersion != 0 ||
			receipt.AggregateVersion != 1 || !receipt.ProcessedAt.Equal(competition.CreatedAt) {
			violations = append(violations, fmt.Errorf("aC5 submit recovery %s draft=%+v/%v competition=%+v", target, draft, draftErr, competition))
		}
	}
	return violations
}

// discoverFaultPoints returns the first occurrence of every point a command
// reached.
func discoverFaultPoints(operation string, seen []string) (points []faultOccurrence, err error) {
	if !containsPrefix(seen, "before-write:") || !slices.Contains(seen, beforeCommit) {
		return nil, fmt.Errorf("%s fault discovery omitted physical write or commit point: %v", operation, seen)
	}
	for index, point := range seen {
		if !slices.Contains(seen[:index], point) && point != responseAfterCommit {
			points = append(points, faultOccurrence{point: point, occurrence: 1})
		}
	}
	return append(points, faultOccurrence{point: responseAfterCommit, occurrence: 1}), nil
}

type faultOccurrence struct {
	point      string
	occurrence int
}

func (o faultOccurrence) String() string {
	return fmt.Sprintf("%s#%d", o.point, o.occurrence)
}

func countOf(values []string, want string) (count int) {
	for _, value := range values {
		if value == want {
			count++
		}
	}
	return count
}

func containsPrefix(values []string, prefix string) bool {
	return slices.ContainsFunc(values, func(value string) bool { return strings.HasPrefix(value, prefix) })
}

// discoverMilestoneTwoFaultOccurrences retains every physical write occurrence
// rather than collapsing same-named points. A primary switch writes two draft
// aggregates; a hook that fails only the first one does not prove rollback of
// the second.
func discoverMilestoneTwoFaultOccurrences(operation string, seen []string) ([]faultOccurrence, error) {
	if len(seen) == 0 {
		return nil, fmt.Errorf("%s M2 fault discovery omitted all before-write/before-commit/after-commit points", operation)
	}
	occurrences := make([]faultOccurrence, 0, len(seen))
	writes, draftWrites := 0, 0
	for index, point := range seen {
		if strings.HasPrefix(point, "before-write:") {
			writes++
		} else if point != beforeCommit && point != responseAfterCommit {
			return nil, fmt.Errorf("%s M2 fault discovery emitted unknown point %q: %v", operation, point, seen)
		}
		if point == "before-write:draft" || strings.HasPrefix(point, "before-write:draft-") {
			draftWrites++
		}
		occurrences = append(occurrences, faultOccurrence{point: point, occurrence: countOf(seen[:index+1], point)})
	}
	if writes == 0 || countOf(seen, beforeCommit) != 1 || countOf(seen, responseAfterCommit) != 1 || seen[len(seen)-1] != responseAfterCommit {
		return nil, fmt.Errorf("%s M2 fault discovery requires exact before-write/before-commit/after-commit coverage: %v", operation, seen)
	}
	if operation == "primary switch" && draftWrites < 2 {
		return nil, fmt.Errorf("primary switch M2 fault discovery omitted one of both draft aggregate writes: %v", seen)
	}
	return occurrences, nil
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func startCommand(principal competios.DraftPrincipal, commandID string, draftID competios.DraftID) competios.StartOrResumeDraftCommand {
	return competios.StartOrResumeDraftCommand{
		CommandID:      commandID,
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "rules-v1",
		DraftID:        draftID,
	}
}
