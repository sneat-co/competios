package competiostest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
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

func newMultiDraftRepository(factory DraftRepositoryFactory, hook func(string) error) (competios.MultiDraftRepository, error) {
	repository := factory(hook)
	if repository == nil {
		return nil, errors.New("nil draft repository")
	}
	multi, ok := repository.(competios.MultiDraftRepository)
	if !ok {
		return nil, errors.New("draft repository does not expose the Milestone 2 multi-draft capability")
	}
	return multi, nil
}

func newDraftCommandResultReader(repository competios.DraftRepository) (competios.DraftCommandResultReader, error) {
	reader, ok := repository.(competios.DraftCommandResultReader)
	if !ok {
		return nil, errors.New("draft repository does not expose the additive command-result reader")
	}
	return reader, nil
}

// CheckDraftRepository maps the Milestone 1 repository requirements directly:
// AC1 primary-slot convergence, AC4 receipt replay/conflict safety, AC5 atomic
// submission and crash recovery, and AC12 expiry at its exact boundary.
func CheckDraftRepository(factory DraftRepositoryFactory) []error {
	if factory == nil {
		return []error{errors.New("nil draft repository factory")}
	}
	ctx := context.Background()
	var violations []error
	var fault string
	failure := errors.New("injected repository failure")
	repository := factory(func(point string) error {
		if point == fault {
			return failure
		}
		return nil
	})
	if repository == nil {
		return []error{errors.New("nil draft repository")}
	}
	competitionRepository, ok := repository.(competios.Repository)
	if !ok {
		return []error{errors.New("draft repository does not expose competition reads for atomic submit verification")}
	}

	principal := competios.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"}
	now := time.Date(2026, time.January, 10, 12, 0, 0, 0, time.UTC)
	start := startCommand(principal, "start-primary", "draft-primary")
	started, err := repository.StartOrResumeDraft(ctx, start, now)
	if err != nil {
		return []error{fmt.Errorf("start primary draft: %w", err)}
	}
	if started.DraftID != start.DraftID || started.Replayed {
		violations = append(violations, fmt.Errorf("start outcome = %+v, want new primary draft", started))
	}
	if _, err := competitionRepository.Get(ctx, competios.DraftCompetitionID(start.DraftID)); !errors.Is(err, competios.ErrCompetitionNotFound) {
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
		violations = append(violations, fmt.Errorf("AC4 conflicting start reuse = %v", conflictErr))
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

	violations = append(violations, checkConcurrentStarts(factory, principal, now)...)
	violations = append(violations, checkExpiryMutationCommit(factory, principal, now)...)
	violations = append(violations, checkLedgerBackedReplayExpiryOrdering(factory, principal, now)...)
	violations = append(violations, checkFaultRecovery(factory, principal, now, failure)...)
	return violations
}

// CheckMultiDraftRepository adds the Milestone 2 additional-draft and
// primary-switch requirements to the unchanged Milestone 1 repository suite.
func CheckMultiDraftRepository(factory DraftRepositoryFactory) []error {
	violations := CheckDraftRepository(factory)
	if factory == nil {
		return violations
	}
	principal := competios.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"}
	now := time.Date(2026, time.January, 10, 12, 0, 0, 0, time.UTC)
	failure := errors.New("injected repository failure")
	violations = append(violations, checkAdditionalDrafts(factory, principal, now)...)
	violations = append(violations, checkPrimaryPromotionAfterExpiredPrimary(factory, principal, now)...)
	violations = append(violations, checkClosedPrimaryTargets(factory, principal, now)...)
	violations = append(violations, checkPrimarySwitchCommandScope(factory, principal, now)...)
	violations = append(violations, checkPrimaryExpiryAndReplayOrdering(factory, principal, now)...)
	violations = append(violations, checkSharedCommandNamespace(factory, principal, now)...)
	violations = append(violations, checkLegacyScopedCommandBoundary(factory, principal, now)...)
	violations = append(violations, checkHistoricalStartReplayPin(factory, principal, now)...)
	violations = append(violations, checkRepositoryOutcomeIsolation(factory, principal, now)...)
	if err := checkRulesetPinReadOnly(factory, principal, now); err != nil {
		violations = append(violations, err)
	}
	violations = append(violations, checkCommandReplaysReadOnly(factory, principal, now)...)
	violations = append(violations, checkMilestoneTwoFaultRecovery(factory, principal, now, failure)...)
	return violations
}

// checkCommandReplaysReadOnly arms every physical-write, commit, and
// post-commit hook only after the first command has succeeded. An exact retry
// backed by the scoped ledger must therefore return its cloned history without
// reaching any hook. Legacy receipts are exercised separately by persistence
// tests because only an adapter can remove their new ledger record.
func checkCommandReplaysReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	if factory == nil {
		return []error{errors.New("nil read-only replay factory")}
	}
	checks := []func(DraftRepositoryFactory, competios.DraftPrincipal, time.Time) error{
		checkStartReplayReadOnly,
		checkAdditionalReplayReadOnly,
		checkPrimarySwitchReplayReadOnly,
		checkUpdateReplayReadOnly,
		checkAbandonReplayReadOnly,
		checkSubmitReplayReadOnly,
	}
	violations := make([]error, 0, len(checks))
	for _, check := range checks {
		if err := check(factory, principal, now); err != nil {
			violations = append(violations, err)
		}
	}
	return violations
}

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

func newReadOnlyReplayRepository(factory DraftRepositoryFactory) (competios.MultiDraftRepository, *replayFaultGate, error) {
	gate := new(replayFaultGate)
	repository, err := newMultiDraftRepository(factory, gate.hook)
	return repository, gate, err
}

func checkRulesetPinReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	command := startCommand(principal, "read-only-pin-start", "read-only-pin-draft")
	if _, err := repository.StartOrResumeDraft(context.Background(), command, now); err != nil {
		return fmt.Errorf("seed read-only ruleset pin: %w", err)
	}
	gate.armed = true
	pin, err := repository.GetDraftRulesetPin(context.Background(), principal, command.DraftID)
	if err != nil || pin != command.RulesetVersion {
		return fmt.Errorf("ruleset pin = %q, %v; want %q", pin, err, command.RulesetVersion)
	}
	return gate.assert("ruleset pin")
}

func checkStartReplayReadOnly(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) error {
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	command := startCommand(principal, "read-only-start", "read-only-start-draft")
	first, err := repository.StartOrResumeDraft(context.Background(), command, now)
	if err != nil {
		return fmt.Errorf("seed read-only start: %w", err)
	}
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
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	command := competios.CreateAdditionalDraftCommand{CommandID: "read-only-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "read-only-additional-draft"}
	first, err := repository.CreateAdditionalDraft(context.Background(), command, now)
	if err != nil {
		return fmt.Errorf("seed read-only additional: %w", err)
	}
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
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	if _, err := repository.StartOrResumeDraft(context.Background(), startCommand(principal, "read-only-switch-start", "read-only-switch-primary"), now); err != nil {
		return fmt.Errorf("seed read-only switch primary: %w", err)
	}
	additional := competios.CreateAdditionalDraftCommand{CommandID: "read-only-switch-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "read-only-switch-target"}
	if _, err := repository.CreateAdditionalDraft(context.Background(), additional, now.Add(time.Minute)); err != nil {
		return fmt.Errorf("seed read-only switch target: %w", err)
	}
	command := competios.MakePrimaryDraftCommand{CommandID: "read-only-switch", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}
	first, err := repository.MakePrimaryDraft(context.Background(), command, now.Add(2*time.Minute))
	if err != nil {
		return fmt.Errorf("seed read-only primary switch: %w", err)
	}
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
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	start := startCommand(principal, "read-only-update-start", "read-only-update-draft")
	if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
		return fmt.Errorf("seed read-only update draft: %w", err)
	}
	title := "Read-only update"
	command := competios.DraftUpdateCommand{CommandID: "read-only-update", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
	first, err := repository.UpdateDraft(context.Background(), command, now.Add(time.Minute))
	if err != nil {
		return fmt.Errorf("seed read-only update: %w", err)
	}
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
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	start := startCommand(principal, "read-only-abandon-start", "read-only-abandon-draft")
	if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
		return fmt.Errorf("seed read-only abandon draft: %w", err)
	}
	command := competios.DraftAbandonCommand{CommandID: "read-only-abandon", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	first, err := repository.AbandonDraft(context.Background(), command, now.Add(time.Minute))
	if err != nil {
		return fmt.Errorf("seed read-only abandon: %w", err)
	}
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
	repository, gate, err := newReadOnlyReplayRepository(factory)
	if err != nil {
		return err
	}
	start := startCommand(principal, "read-only-submit-start", "read-only-submit-draft")
	if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
		return fmt.Errorf("seed read-only submit draft: %w", err)
	}
	command := competios.DraftSubmitCommand{CommandID: "read-only-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
	first, err := repository.SubmitDraft(context.Background(), command, now.Add(time.Minute))
	if err != nil {
		return fmt.Errorf("seed read-only submit: %w", err)
	}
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
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	competitions, ok := repository.(competios.Repository)
	if !ok {
		return []error{errors.New("outcome isolation repository does not expose competition reads")}
	}
	reader, readerErr := newDraftCommandResultReader(repository)
	if readerErr != nil {
		return []error{readerErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "outcome-isolation-start", "outcome-isolation-primary")
	started, err := repository.StartOrResumeDraft(ctx, start, now)
	if err != nil {
		return []error{fmt.Errorf("seed outcome isolation primary: %w", err)}
	}
	startResult, err := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID)
	if err != nil {
		return []error{fmt.Errorf("read start result: %w", err)}
	}
	wantStartResult, err := cloneConformanceValue(startResult)
	if err != nil {
		return []error{fmt.Errorf("clone start result: %w", err)}
	}
	if err := mutateCreationResult(&startResult); err != nil {
		return []error{err}
	}
	startResultAgain, resultErr := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID)
	if resultErr != nil || !reflect.DeepEqual(startResultAgain, wantStartResult) {
		return []error{fmt.Errorf("start result after caller mutation = %+v, %v; want %+v", startResultAgain, resultErr, wantStartResult)}
	}
	replayedStart, err := repository.StartOrResumeDraft(ctx, start, now.Add(time.Minute))
	if err != nil || !replayedStart.Replayed || replayedStart.DraftID != started.DraftID {
		return []error{fmt.Errorf("start replay = %+v, %v", replayedStart, err)}
	}

	additionalCommand := competios.CreateAdditionalDraftCommand{
		CommandID:      "outcome-isolation-additional",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "outcome-isolation-additional",
	}
	additional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(3*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed outcome isolation additional: %w", err)}
	}
	additionalResult, err := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionAdditional, additionalCommand.CommandID)
	if err != nil {
		return []error{fmt.Errorf("read additional result: %w", err)}
	}
	wantAdditionalResult, err := cloneConformanceValue(additionalResult)
	if err != nil {
		return []error{fmt.Errorf("clone additional result: %w", err)}
	}
	if err := mutateCreationResult(&additionalResult); err != nil {
		return []error{err}
	}
	additionalResultAgain, resultErr := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionAdditional, additionalCommand.CommandID)
	if resultErr != nil || !reflect.DeepEqual(additionalResultAgain, wantAdditionalResult) {
		return []error{fmt.Errorf("additional result after caller mutation = %+v, %v; want %+v", additionalResultAgain, resultErr, wantAdditionalResult)}
	}
	replayedAdditional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(4*time.Minute))
	if err != nil || !replayedAdditional.Replayed || replayedAdditional.DraftID != additional.DraftID {
		return []error{fmt.Errorf("additional replay = %+v, %v", replayedAdditional, err)}
	}

	switchCommand := competios.MakePrimaryDraftCommand{
		CommandID:                "outcome-isolation-switch",
		Principal:                principal,
		Target:                   additionalCommand.DraftID,
		ExpectedAggregateVersion: additional.AggregateVersion,
	}
	switched, err := repository.MakePrimaryDraft(ctx, switchCommand, now.Add(6*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed outcome isolation switch: %w", err)}
	}
	switchResult, err := reader.GetDraftMutationResult(ctx, principal, additionalCommand.DraftID, switchCommand.CommandID)
	if err != nil {
		return []error{fmt.Errorf("read switch result: %w", err)}
	}
	wantSwitchResult, err := cloneConformanceValue(switchResult)
	if err != nil {
		return []error{fmt.Errorf("clone switch result: %w", err)}
	}
	if err := mutateDraftMutationResult(&switchResult); err != nil {
		return []error{err}
	}
	switchResultAgain, resultErr := reader.GetDraftMutationResult(ctx, principal, additionalCommand.DraftID, switchCommand.CommandID)
	if resultErr != nil || !reflect.DeepEqual(switchResultAgain, wantSwitchResult) {
		return []error{fmt.Errorf("switch result after caller mutation = %+v, %v; want %+v", switchResultAgain, resultErr, wantSwitchResult)}
	}
	replayedSwitch, err := repository.MakePrimaryDraft(ctx, switchCommand, now.Add(7*time.Minute))
	if err != nil || !replayedSwitch.Replayed || replayedSwitch.DraftID != switched.DraftID {
		return []error{fmt.Errorf("switch replay = %+v, %v", replayedSwitch, err)}
	}

	target, err := repository.GetDraft(ctx, principal, additionalCommand.DraftID, now.Add(8*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read submit target after switch outcome mutations: %w", err)}
	}
	submitCommand := competios.DraftSubmitCommand{
		CommandID:                "outcome-isolation-submit",
		Principal:                principal,
		Target:                   additionalCommand.DraftID,
		ExpectedAggregateVersion: target.AggregateVersion,
	}
	submitted, err := repository.SubmitDraft(ctx, submitCommand, now.Add(9*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed outcome isolation submit: %w", err)}
	}
	submitResult, err := reader.GetDraftMutationResult(ctx, principal, additionalCommand.DraftID, submitCommand.CommandID)
	if err != nil {
		return []error{fmt.Errorf("read submit result: %w", err)}
	}
	wantSubmitResult, err := cloneConformanceValue(submitResult)
	if err != nil {
		return []error{fmt.Errorf("clone submit result: %w", err)}
	}
	if err := mutateDraftMutationResult(&submitResult); err != nil {
		return []error{err}
	}
	submitResultAgain, resultErr := reader.GetDraftMutationResult(ctx, principal, additionalCommand.DraftID, submitCommand.CommandID)
	if resultErr != nil || !reflect.DeepEqual(submitResultAgain, wantSubmitResult) {
		return []error{fmt.Errorf("submit result after caller mutation = %+v, %v; want %+v", submitResultAgain, resultErr, wantSubmitResult)}
	}
	replayedSubmit, err := repository.SubmitDraft(ctx, submitCommand, now.Add(10*time.Minute))
	if err != nil || !replayedSubmit.Replayed || !replayedSubmit.Draft.Replayed || replayedSubmit.CompetitionID != submitted.CompetitionID {
		return []error{fmt.Errorf("submit replay = %+v, %v", replayedSubmit, err)}
	}
	if _, err := repository.GetDraft(ctx, principal, additionalCommand.DraftID, now.Add(11*time.Minute)); err != nil {
		return []error{fmt.Errorf("stored draft corrupted by returned outcome mutation: %w", err)}
	}
	if _, err := competitions.Get(ctx, submitted.CompetitionID); err != nil {
		return []error{fmt.Errorf("stored competition corrupted by returned outcome mutation: %w", err)}
	}
	return nil
}

func cloneConformanceValue[T any](value T) (T, error) {
	var cloned T
	encoded, err := json.Marshal(value)
	if err != nil {
		return cloned, err
	}
	err = json.Unmarshal(encoded, &cloned)
	return cloned, err
}

func mutateCreationResult(result *competios.DraftCreationReceipt) error {
	if result.Snapshot == nil {
		return errors.New("creation result has no snapshot to isolate")
	}
	mutateDraftOutcomeSnapshot(result.Snapshot)
	return nil
}

func mutateDraftMutationResult(result *competios.DraftMutationResult) error {
	if result.Snapshot == nil {
		return errors.New("draft mutation result has no snapshot to isolate")
	}
	mutateDraftOutcomeSnapshot(result.Snapshot)
	if result.CompetitionSnapshot != nil {
		mutateCompetitionOutcomeSnapshot(result.CompetitionSnapshot)
	}
	return nil
}

func mutateDraftOutcomeSnapshot(snapshot *competios.DraftOutcomeSnapshot) {
	snapshot.DraftID = "caller-mutated-draft"
	snapshot.OwnerSpaceID = "caller-mutated-space"
	snapshot.GameID = "caller-mutated-game"
	snapshot.RulesetVersion = "caller-mutated-ruleset"
	snapshot.Content.Title = "caller-mutated-title"
	snapshot.Content.ParticipantKind = competios.ParticipantKindIndividual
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
	snapshot.ParticipantKind = competios.ParticipantKindIndividual
	snapshot.Visibility = competios.VisibilityUnlisted
	snapshot.EnrollmentPolicy = competios.EnrollmentPolicyOpen
	snapshot.Format.Kind = competios.FormatKindPreferans9
	snapshot.Format.KnockoutRounds = 7
	snapshot.Format.AllowQualifierFanout = true
	snapshot.EnrolledCount = 97
	snapshot.WaitlistedCount = 98
}

func checkLegacyScopedCommandBoundary(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	competitions, ok := repository.(competios.Repository)
	if !ok {
		return []error{errors.New("legacy command boundary repository does not expose competition reads")}
	}
	ctx := context.Background()
	start := startCommand(principal, "legacy-limit-start", "legacy-limit-primary")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed legacy command boundary primary: %w", err)}
	}
	var ledgerBackedCommand competios.CreateAdditionalDraftCommand
	var ledgerBackedOutcome competios.StartOrResumeDraftOutcome
	for index := 0; index < competios.MaxLegacyScopedCommandDrafts; index++ {
		command := competios.CreateAdditionalDraftCommand{
			CommandID:      fmt.Sprintf("legacy-limit-add-%03d", index),
			Principal:      principal,
			GameID:         "chess-raiders",
			RulesetVersion: "v1",
			DraftID:        competios.DraftID(fmt.Sprintf("legacy-limit-draft-%03d", index)),
		}
		created, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Duration(index+1)*time.Second))
		if err != nil {
			return []error{fmt.Errorf("seed legacy command boundary draft %d: %w", index, err)}
		}
		if index == 0 {
			ledgerBackedCommand = command
			ledgerBackedOutcome = created
		}
	}

	beforeDraft, err := repository.GetDraft(ctx, principal, start.DraftID, now.Add(time.Hour))
	if err != nil {
		return []error{fmt.Errorf("read legacy boundary target before crossing command: %w", err)}
	}
	beforePrimary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Hour))
	if err != nil {
		return []error{fmt.Errorf("read legacy boundary primary before rejection: %w", err)}
	}
	beforeList, err := repository.ListDrafts(ctx, principal, now.Add(time.Hour))
	if err != nil {
		return []error{fmt.Errorf("list legacy boundary drafts before rejection: %w", err)}
	}
	ledgerBackedDraftBefore, err := repository.GetDraft(ctx, principal, ledgerBackedCommand.DraftID, now.Add(time.Hour))
	if err != nil {
		return []error{fmt.Errorf("read ledger-backed boundary draft before replay: %w", err)}
	}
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
	if competition, getErr := competitions.Get(ctx, competitionID); getErr != nil || competition == nil {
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
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "primary-expiry-a", "primary-expiry-a")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed primary expiry A: %w", err)}
	}
	b := competios.CreateAdditionalDraftCommand{CommandID: "primary-expiry-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "primary-expiry-b"}
	created, err := repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed primary expiry B: %w", err)}
	}
	switchCommand := competios.MakePrimaryDraftCommand{CommandID: "primary-expiry-switch", Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: created.AggregateVersion}
	if _, err := repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch expiry B primary: %w", err)}
	}
	promoted, err := repository.GetDraft(ctx, principal, b.DraftID, now.Add(2*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read promoted B: %w", err)}
	}
	if _, err := repository.GetDraft(ctx, principal, b.DraftID, promoted.ExpiresAt); err != nil {
		return []error{fmt.Errorf("expire promoted B: %w", err)}
	}
	if _, err := repository.MakePrimaryDraft(ctx, switchCommand, promoted.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) && !errors.Is(err, competios.ErrDraftNotFound) {
		return []error{fmt.Errorf("expired target switch replay = %v, want expired/not found", err)}
	}
	if primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", promoted.ExpiresAt); !errors.Is(err, competios.ErrDraftNotFound) || primary != nil {
		return []error{fmt.Errorf("expired switch target left primary = %+v, %v", primary, err)}
	}
	return nil
}

func checkSharedCommandNamespace(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "shared-start", "shared-a")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed shared namespace primary: %w", err)}
	}
	b := competios.CreateAdditionalDraftCommand{CommandID: "shared-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "shared-b"}
	bOutcome, err := repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed shared namespace additional: %w", err)}
	}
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
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	reader, readerErr := newDraftCommandResultReader(repository)
	if readerErr != nil {
		return []error{readerErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "historical-start", "historical-a")
	started, err := repository.StartOrResumeDraft(ctx, start, now)
	if err != nil {
		return []error{fmt.Errorf("seed historical start: %w", err)}
	}
	startResult, err := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID)
	if err != nil {
		return []error{fmt.Errorf("read historical start result: %w", err)}
	}
	b := competios.CreateAdditionalDraftCommand{CommandID: "historical-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "historical-b"}
	additional, err := repository.CreateAdditionalDraft(ctx, b, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed historical additional: %w", err)}
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "historical-switch", Principal: principal, Target: b.DraftID, ExpectedAggregateVersion: additional.AggregateVersion}, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch historical primary: %w", err)}
	}
	replayed, err := repository.StartOrResumeDraft(ctx, start, now.Add(3*time.Minute))
	if err != nil || !replayed.Replayed || replayed.DraftID != started.DraftID ||
		replayed.AggregateVersion != started.AggregateVersion || replayed.ContentRevision != started.ContentRevision ||
		!replayed.ExpiresAt.Equal(started.ExpiresAt) {
		return []error{fmt.Errorf("historical start replay = %+v, %v; want pinned %+v", replayed, err, started)}
	}
	replayedResult, err := reader.GetDraftCreationReceipt(ctx, principal, "chess-raiders", competios.DraftCreationActionStartOrResume, start.CommandID)
	if err != nil || !reflect.DeepEqual(replayedResult, startResult) {
		return []error{fmt.Errorf("historical start result replay = %+v, %v; want pinned %+v", replayedResult, err, startResult)}
	}
	return nil
}

func checkMilestoneTwoFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time, failure error) []error {
	var violations []error
	var discovered []string
	repository, capabilityErr := newMultiDraftRepository(factory, func(point string) error { discovered = append(discovered, point); return nil })
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	additional := competios.CreateAdditionalDraftCommand{CommandID: "discover-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "discover-additional"}
	if _, err := repository.CreateAdditionalDraft(context.Background(), additional, now); err != nil {
		return []error{fmt.Errorf("discover additional faults: %w", err)}
	}
	occurrences, discoveryErr := discoverMilestoneTwoFaultOccurrences("additional", discovered)
	if discoveryErr != nil {
		return []error{discoveryErr}
	}
	for _, target := range occurrences {
		pointID := faultOccurrenceID(target)
		seen := make([]string, 0, len(discovered))
		actualOccurrences := make(map[string]int)
		repository, capabilityErr := newMultiDraftRepository(factory, func(actual string) error {
			seen = append(seen, actual)
			actualOccurrences[actual]++
			if actual == target.point && actualOccurrences[actual] == target.occurrence {
				return failure
			}
			return nil
		})
		if capabilityErr != nil {
			return []error{capabilityErr}
		}
		command := competios.CreateAdditionalDraftCommand{CommandID: "fault-additional-" + pointID, Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: competios.DraftID("fault-additional-draft-" + pointID)}
		_, err := repository.CreateAdditionalDraft(context.Background(), command, now)
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("additional fault %s = %v", target, err))
		}
		if err := checkMilestoneTwoFaultTrace("additional", target, seen); err != nil {
			violations = append(violations, err)
		}
		drafts, listErr := repository.ListDrafts(context.Background(), principal, now.Add(time.Minute))
		if listErr != nil || len(drafts) != boolCount(target.point == responseAfterCommit) {
			violations = append(violations, fmt.Errorf("additional fault %s partial state = %+v, %v", target, drafts, listErr))
		}
		replayed, retryErr := repository.CreateAdditionalDraft(context.Background(), command, now.Add(time.Minute))
		if retryErr != nil || replayed.DraftID != command.DraftID || (target.point == responseAfterCommit && !replayed.Replayed) || (target.point != responseAfterCommit && replayed.Replayed) {
			violations = append(violations, fmt.Errorf("additional recovery %s = %+v, %v", target, replayed, retryErr))
		}
	}
	return append(violations, checkPrimarySwitchFaultRecovery(factory, principal, now, failure)...)
}

func checkPrimarySwitchFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time, failure error) []error {
	var seen []string
	repository, capabilityErr := newMultiDraftRepository(factory, func(point string) error { seen = append(seen, point); return nil })
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	start := startCommand(principal, "discover-switch-start", "discover-switch-primary")
	additional := competios.CreateAdditionalDraftCommand{CommandID: "discover-switch-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "discover-switch-additional"}
	if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
		return []error{fmt.Errorf("seed switch fault primary: %w", err)}
	}
	if _, err := repository.CreateAdditionalDraft(context.Background(), additional, now); err != nil {
		return []error{fmt.Errorf("seed switch fault additional: %w", err)}
	}
	seen = nil
	if _, err := repository.MakePrimaryDraft(context.Background(), competios.MakePrimaryDraftCommand{CommandID: "discover-switch", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Minute)); err != nil {
		return []error{fmt.Errorf("discover switch faults: %w", err)}
	}
	occurrences, discoveryErr := discoverMilestoneTwoFaultOccurrences("primary switch", seen)
	if discoveryErr != nil {
		return []error{discoveryErr}
	}
	var violations []error
	for _, target := range occurrences {
		pointID := faultOccurrenceID(target)
		actualOccurrences := make(map[string]int)
		faultTrace := make([]string, 0, len(seen))
		armed := false
		repository, capabilityErr := newMultiDraftRepository(factory, func(actual string) error {
			if !armed {
				return nil
			}
			faultTrace = append(faultTrace, actual)
			actualOccurrences[actual]++
			if actual == target.point && actualOccurrences[actual] == target.occurrence {
				return failure
			}
			return nil
		})
		if capabilityErr != nil {
			return []error{capabilityErr}
		}
		start := startCommand(principal, "switch-fault-start-"+pointID, competios.DraftID("switch-fault-primary-"+pointID))
		additional := competios.CreateAdditionalDraftCommand{CommandID: "switch-fault-additional-" + pointID, Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: competios.DraftID("switch-fault-additional-" + pointID)}
		if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
			violations = append(violations, fmt.Errorf("seed switch fault %s primary: %v", target, err))
			continue
		}
		if _, err := repository.CreateAdditionalDraft(context.Background(), additional, now); err != nil {
			violations = append(violations, fmt.Errorf("seed switch fault %s additional: %v", target, err))
			continue
		}
		armed = true
		_, err := repository.MakePrimaryDraft(context.Background(), competios.MakePrimaryDraftCommand{CommandID: "switch-fault-" + pointID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Minute))
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("switch fault %s = %v", target, err))
		}
		if err := checkMilestoneTwoFaultTrace("primary switch", target, faultTrace); err != nil {
			violations = append(violations, err)
		}
		primary, primaryErr := repository.GetPrimaryDraft(context.Background(), principal, "chess-raiders", now.Add(time.Minute))
		if primaryErr != nil || (target.point == responseAfterCommit && primary.ID != additional.DraftID) || (target.point != responseAfterCommit && primary.ID != start.DraftID) {
			violations = append(violations, fmt.Errorf("switch fault %s primary = %+v, %v", target, primary, primaryErr))
		}
		drafts, listErr := repository.ListDrafts(context.Background(), principal, now.Add(time.Minute))
		if listErr != nil || len(drafts) != 2 {
			violations = append(violations, fmt.Errorf("switch fault %s partial drafts = %+v, %v", target, drafts, listErr))
		} else {
			versions := map[competios.DraftID]int64{}
			for _, draft := range drafts {
				versions[draft.ID] = draft.AggregateVersion
			}
			wantVersion := int64(1)
			if target.point == responseAfterCommit {
				wantVersion = 2
			}
			if versions[start.DraftID] != wantVersion || versions[additional.DraftID] != wantVersion {
				violations = append(violations, fmt.Errorf("switch fault %s partial revisions = %v, want %d", target, versions, wantVersion))
			}
		}
		replayed, retryErr := repository.MakePrimaryDraft(context.Background(), competios.MakePrimaryDraftCommand{CommandID: "switch-fault-" + pointID, Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute))
		if retryErr != nil || (target.point == responseAfterCommit && !replayed.Replayed) || (target.point != responseAfterCommit && replayed.Replayed) {
			violations = append(violations, fmt.Errorf("switch recovery %s = %+v, %v", target, replayed, retryErr))
		}
	}
	return violations
}

func checkAdditionalDrafts(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "additional-primary-start", "additional-primary")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed primary: %w", err)}
	}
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
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-current-primary", Principal: principal, Target: additional.DraftID, ExpectedAggregateVersion: switched.AggregateVersion}, now.Add(4*time.Minute)); err == nil {
		violations = append(violations, errors.New("making current primary with a new command was a silent no-op"))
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
	violations = append(violations, checkConcurrentPrimarySwitches(factory, principal, now)...)
	return violations
}

func checkPrimaryPromotionAfterExpiredPrimary(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "expired-primary-start", "expired-primary")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed expired-primary primary: %w", err)}
	}
	additionalCommand := competios.CreateAdditionalDraftCommand{CommandID: "expired-primary-additional", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "expired-primary-additional"}
	additional, err := repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed expired-primary additional: %w", err)}
	}
	primary, err := repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read expired-primary primary: %w", err)}
	}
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
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	if _, err := repository.StartOrResumeDraft(ctx, startCommand(principal, "closed-target-start", "closed-target-primary"), now); err != nil {
		return []error{fmt.Errorf("seed closed-target primary: %w", err)}
	}
	abandoned := competios.CreateAdditionalDraftCommand{CommandID: "closed-target-abandoned", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "closed-target-abandoned"}
	if _, err := repository.CreateAdditionalDraft(ctx, abandoned, now.Add(time.Minute)); err != nil {
		return []error{fmt.Errorf("seed abandoned target: %w", err)}
	}
	if _, err := repository.AbandonDraft(ctx, competios.DraftAbandonCommand{CommandID: "close-target", Principal: principal, Target: abandoned.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("abandon target: %w", err)}
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-abandoned-primary", Principal: principal, Target: abandoned.DraftID, ExpectedAggregateVersion: 2}, now.Add(3*time.Minute)); !errors.Is(err, competios.ErrDraftClosed) {
		return []error{fmt.Errorf("abandoned target error = %v, want ErrDraftClosed", err)}
	}
	expiring := competios.CreateAdditionalDraftCommand{CommandID: "closed-target-expiring", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "closed-target-expiring"}
	if _, err := repository.CreateAdditionalDraft(ctx, expiring, now.Add(4*time.Minute)); err != nil {
		return []error{fmt.Errorf("seed expiring target: %w", err)}
	}
	draft, err := repository.GetDraft(ctx, principal, expiring.DraftID, now.Add(4*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read expiring target: %w", err)}
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "make-expired-primary", Principal: principal, Target: expiring.DraftID, ExpectedAggregateVersion: 1}, draft.ExpiresAt); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("expired target error = %v, want ErrDraftExpired", err)}
	}
	return nil
}

func checkPrimarySwitchCommandScope(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "scoped-switch-start", "scoped-switch-a")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed scoped switch primary: %w", err)}
	}
	for _, id := range []competios.DraftID{"scoped-switch-b", "scoped-switch-c", "scoped-switch-d"} {
		if _, err := repository.CreateAdditionalDraft(ctx, competios.CreateAdditionalDraftCommand{CommandID: "create-" + string(id), Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: id}, now.Add(time.Minute)); err != nil {
			return []error{fmt.Errorf("seed scoped switch %s: %w", id, err)}
		}
	}
	first := competios.MakePrimaryDraftCommand{CommandID: "scoped-switch-x", Principal: principal, Target: "scoped-switch-b", ExpectedAggregateVersion: 1}
	if _, err := repository.MakePrimaryDraft(ctx, first, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("first scoped switch: %w", err)}
	}
	if _, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "scoped-switch-y", Principal: principal, Target: "scoped-switch-c", ExpectedAggregateVersion: 1}, now.Add(3*time.Minute)); err != nil {
		return []error{fmt.Errorf("second scoped switch: %w", err)}
	}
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
	repository, capabilityErr := newMultiDraftRepository(factory, nil)
	if capabilityErr != nil {
		return []error{capabilityErr}
	}
	ctx := context.Background()
	start := startCommand(principal, "switch-race-start", "switch-race-primary")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed switch race primary: %w", err)}
	}
	commands := []competios.CreateAdditionalDraftCommand{
		{CommandID: "switch-race-a", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-race-a"},
		{CommandID: "switch-race-b", Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: "switch-race-b"},
	}
	for _, command := range commands {
		if _, err := repository.CreateAdditionalDraft(ctx, command, now.Add(time.Minute)); err != nil {
			return []error{fmt.Errorf("seed switch race additional: %w", err)}
		}
	}
	var group sync.WaitGroup
	errorsByTarget := make(chan error, len(commands))
	for _, command := range commands {
		group.Add(1)
		go func(command competios.CreateAdditionalDraftCommand) {
			defer group.Done()
			_, err := repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{CommandID: "switch-" + command.CommandID, Principal: principal, Target: command.DraftID, ExpectedAggregateVersion: 1}, now.Add(2*time.Minute))
			errorsByTarget <- err
		}(command)
	}
	group.Wait()
	close(errorsByTarget)
	var violations []error
	for err := range errorsByTarget {
		if err != nil {
			violations = append(violations, fmt.Errorf("concurrent switch: %w", err))
		}
	}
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
	if _, err := repository.StartOrResumeDraft(ctx, startReplay, now); err != nil {
		return []error{fmt.Errorf("seed start-replay expiry draft: %w", err)}
	}
	startReplayDraft, err := repository.GetDraft(ctx, principal, startReplay.DraftID, now)
	if err != nil {
		return []error{fmt.Errorf("get start-replay expiry draft: %w", err)}
	}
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
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed expiry mutation draft: %w", err)}
	}
	draft, err := repository.GetDraft(ctx, principal, start.DraftID, now)
	if err != nil {
		return []error{fmt.Errorf("get expiry mutation draft: %w", err)}
	}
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
		return []error{fmt.Errorf("AC12 expired mutation did not commit expiry only: %+v, %v", persisted, err)}
	}
	listStart := startCommand(principal, "list-expiry-start", "list-expiry-draft")
	if _, err := repository.StartOrResumeDraft(ctx, listStart, draft.ExpiresAt); err != nil {
		return []error{fmt.Errorf("seed list expiry draft: %w", err)}
	}
	listed, err := repository.ListDrafts(ctx, principal, draft.ExpiresAt.Add(30*24*time.Hour))
	if err != nil {
		return []error{fmt.Errorf("list expiry draft: %w", err)}
	}
	for _, listedDraft := range listed {
		if listedDraft.ID == listStart.DraftID && listedDraft.State != competios.DraftStateExpired {
			return []error{fmt.Errorf("AC12 list did not persist draft expiry: %+v", listedDraft)}
		}
	}
	return nil
}

// checkLedgerBackedReplayExpiryOrdering proves that deterministic expiry is
// evaluated after current ownership checks but before either scoped-ledger
// replay or legacy receipt migration. Update remains active until the boundary
// and must therefore persist expiry and remove its slot. A successfully
// submitted draft is already closed, so its exact boundary retry returns the
// precise closed-state error without reviving the stale submission outcome.
func checkLedgerBackedReplayExpiryOrdering(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	var violations []error
	violations = append(violations, checkLedgerBackedUpdateReplayExpiry(factory, principal, now)...)
	violations = append(violations, checkLedgerBackedSubmitReplayExpiry(factory, principal, now)...)
	return violations
}

func checkLedgerBackedUpdateReplayExpiry(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	var violations []error
	var trace []string
	armed := false
	repository := factory(func(point string) error {
		if armed {
			trace = append(trace, point)
		}
		return nil
	})
	if repository == nil {
		return []error{errors.New("nil ledger-backed update expiry repository")}
	}
	ctx := context.Background()
	start := startCommand(principal, "expiry-ledger-update-start", "expiry-ledger-update-draft")
	if _, err := repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed ledger-backed update expiry draft: %w", err)}
	}
	title := "Ledger-backed update before expiry"
	command := competios.DraftUpdateCommand{
		CommandID:                "expiry-ledger-update",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: 1,
		Patch:                    competios.DraftPatch{Title: &title},
	}
	updated, err := repository.UpdateDraft(ctx, command, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed ledger-backed update: %w", err)}
	}
	armed = true
	replayed, replayErr := repository.UpdateDraft(ctx, command, updated.ExpiresAt)
	armed = false
	if !errors.Is(replayErr, competios.ErrDraftExpired) || replayed != (competios.DraftMutationOutcome{}) {
		return []error{fmt.Errorf(
			"ledger-backed update replay at expiry = %+v, %v; want zero outcome and ErrDraftExpired",
			replayed,
			replayErr,
		)}
	}
	for _, point := range trace {
		if strings.Contains(point, "scoped-command") {
			violations = append(violations, fmt.Errorf("ledger-backed update expiry rewrote scoped ledger: %v", trace))
			break
		}
	}
	if !containsHookPoint(trace, beforeCommit) || !containsHookPoint(trace, responseAfterCommit) || !containsPhysicalWrite(trace) {
		violations = append(violations, fmt.Errorf(
			"ledger-backed update expiry trace = %v; want expiry writes, commit, and post-commit response",
			trace,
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
	var trace []string
	armed := false
	repository := factory(func(point string) error {
		if armed {
			trace = append(trace, point)
		}
		return nil
	})
	if repository == nil {
		return []error{errors.New("nil ledger-backed submit expiry repository")}
	}
	competitionRepository, ok := repository.(competios.Repository)
	if !ok {
		return []error{errors.New("ledger-backed submit expiry repository does not expose competition reads")}
	}
	ctx := context.Background()
	start := startCommand(principal, "expiry-ledger-submit-start", "expiry-ledger-submit-draft")
	started, err := repository.StartOrResumeDraft(ctx, start, now)
	if err != nil {
		return []error{fmt.Errorf("seed ledger-backed submit expiry draft: %w", err)}
	}
	command := competios.DraftSubmitCommand{
		CommandID:                "expiry-ledger-submit",
		Principal:                principal,
		Target:                   start.DraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
	}
	submitted, err := repository.SubmitDraft(ctx, command, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed ledger-backed submit: %w", err)}
	}
	armed = true
	replayed, replayErr := repository.SubmitDraft(ctx, command, started.ExpiresAt)
	armed = false
	if !errors.Is(replayErr, competios.ErrDraftClosed) || replayed != (competios.DraftSubmissionOutcome{}) {
		return []error{fmt.Errorf(
			"ledger-backed submit replay at expiry = %+v, %v; want zero outcome and ErrDraftClosed",
			replayed,
			replayErr,
		)}
	}
	if len(trace) != 0 {
		return []error{fmt.Errorf(
			"ledger-backed submit replay at expiry reached write/commit/post-commit hooks: %v",
			trace,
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
	competition, err := competitionRepository.Get(ctx, submitted.CompetitionID)
	if err != nil || competition == nil || competition.ID != submitted.CompetitionID {
		violations = append(violations, fmt.Errorf(
			"ledger-backed submit boundary competition = %+v, %v; want original competition",
			competition,
			err,
		))
	}
	return violations
}

func containsHookPoint(trace []string, want string) bool {
	for _, point := range trace {
		if point == want {
			return true
		}
	}
	return false
}

func containsScopedCommandNamespaceWrite(trace []string) bool {
	for _, point := range trace {
		if strings.HasPrefix(point, "before-write:scoped-command-namespace") {
			return true
		}
	}
	return false
}

func containsPhysicalWrite(trace []string) bool {
	for _, point := range trace {
		if strings.HasPrefix(point, "before-write:") {
			return true
		}
	}
	return false
}

func checkConcurrentStarts(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) []error {
	repository := factory(nil)
	ctx := context.Background()
	const contenders = 24
	var waitGroup sync.WaitGroup
	type result struct {
		index   int
		outcome competios.StartOrResumeDraftOutcome
		err     error
	}
	results := make(chan result, contenders)
	for index := range contenders {
		waitGroup.Add(1)
		go func(index int) {
			defer waitGroup.Done()
			outcome, err := repository.StartOrResumeDraft(ctx, startCommand(principal, fmt.Sprintf("race-%d", index), competios.DraftID(fmt.Sprintf("candidate-%d", index))), now)
			results <- result{index: index, outcome: outcome, err: err}
		}(index)
	}
	waitGroup.Wait()
	close(results)
	var violations []error
	successes := 0
	var draftID competios.DraftID
	for result := range results {
		if result.err != nil {
			violations = append(violations, fmt.Errorf("AC1 concurrent start caller %d: %w", result.index, result.err))
			continue
		}
		successes++
		if draftID == "" {
			draftID = result.outcome.DraftID
		} else if draftID != result.outcome.DraftID {
			violations = append(violations, fmt.Errorf("AC1 concurrent starts returned %q and %q", draftID, result.outcome.DraftID))
		}
	}
	if successes != contenders {
		violations = append(violations, fmt.Errorf("AC1 concurrent starts succeeded %d of %d", successes, contenders))
	}
	drafts, err := repository.ListDrafts(ctx, principal, now)
	if err != nil || len(drafts) != 1 || (len(drafts) == 1 && drafts[0].ID != draftID) {
		violations = append(violations, fmt.Errorf("AC1 concurrent start commits = %+v, %v", drafts, err))
	}
	return violations
}

func checkFaultRecovery(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time, failure error) []error {
	var violations []error
	startPoints, startDiscoveryErr := discoverStartFaultPoints(factory, principal, now)
	if startDiscoveryErr != nil {
		return []error{startDiscoveryErr}
	}
	if !containsScopedCommandNamespaceWrite(startPoints) {
		violations = append(violations, fmt.Errorf("start fault discovery omitted scoped-command namespace migration write: %v", startPoints))
	}
	for _, point := range startPoints {
		point := point
		pointID := faultPointID(point)
		var target string
		var seen []string
		repository := factory(func(actual string) error {
			seen = append(seen, actual)
			if actual == target {
				return failure
			}
			return nil
		})
		command := startCommand(principal, "fault-start-"+pointID, competios.DraftID("fault-start-draft-"+pointID))
		target = point
		_, err := repository.StartOrResumeDraft(context.Background(), command, now)
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("start fault %s error = %v", point, err))
		}
		if err := checkFaultTrace("start", point, seen); err != nil {
			violations = append(violations, err)
		}
		target = ""
		if drafts, listErr := repository.ListDrafts(context.Background(), principal, now.Add(time.Minute)); listErr != nil || len(drafts) != boolCount(point == responseAfterCommit) {
			violations = append(violations, fmt.Errorf("start fault %s partial state before retry = %+v, %v", point, drafts, listErr))
		}
		retried, retryErr := repository.StartOrResumeDraft(context.Background(), command, now.Add(time.Minute))
		if retryErr != nil || retried.DraftID == "" || (point == responseAfterCommit && !retried.Replayed) ||
			(point != responseAfterCommit && retried.Replayed) {
			violations = append(violations, fmt.Errorf("start recovery %s = %+v, %v", point, retried, retryErr))
		}
		drafts, listErr := repository.ListDrafts(context.Background(), principal, now.Add(time.Minute))
		if listErr != nil || len(drafts) != 1 {
			violations = append(violations, fmt.Errorf("start recovery %s left drafts %+v, %v", point, drafts, listErr))
		}
	}

	submitPoints, submitDiscoveryErr := discoverSubmitFaultPoints(factory, principal, now)
	if submitDiscoveryErr != nil {
		return append(violations, submitDiscoveryErr)
	}
	for _, point := range submitPoints {
		point := point
		pointID := faultPointID(point)
		var target string
		var seen []string
		repository := factory(func(actual string) error {
			seen = append(seen, actual)
			if actual == target {
				return failure
			}
			return nil
		})
		competitionRepository, ok := repository.(competios.Repository)
		if !ok {
			violations = append(violations, fmt.Errorf("submit fault %s cannot inspect competition", point))
			continue
		}
		start := startCommand(principal, "submit-start-"+pointID, competios.DraftID("submit-draft-"+pointID))
		if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
			violations = append(violations, fmt.Errorf("seed submit draft %s: %v", point, err))
			continue
		}
		submit := competios.DraftSubmitCommand{CommandID: "submit-" + pointID, Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
		target = point
		_, err := repository.SubmitDraft(context.Background(), submit, now.Add(time.Hour))
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("submit fault %s error = %v", point, err))
		}
		if err := checkFaultTrace("submit", point, seen); err != nil {
			violations = append(violations, err)
		}
		target = ""
		draft, draftErr := repository.GetDraft(context.Background(), principal, start.DraftID, now.Add(time.Hour))
		competition, competitionErr := competitionRepository.Get(context.Background(), competios.DraftCompetitionID(start.DraftID))
		if point == responseAfterCommit {
			if draftErr != nil || draft == nil || draft.State != competios.DraftStateSubmitted || competitionErr != nil || competition == nil {
				violations = append(violations, fmt.Errorf("submit fault %s did not commit before lost response: draft=%+v/%v competition=%+v/%v", point, draft, draftErr, competition, competitionErr))
			}
		} else if draftErr != nil || draft == nil || draft.State != competios.DraftStateActive || !errors.Is(competitionErr, competios.ErrCompetitionNotFound) {
			violations = append(violations, fmt.Errorf("submit fault %s left partial state before retry: draft=%+v/%v competition=%+v/%v", point, draft, draftErr, competition, competitionErr))
		}
		retried, retryErr := repository.SubmitDraft(context.Background(), submit, now.Add(2*time.Hour))
		if retryErr != nil || retried.CompetitionID != competios.DraftCompetitionID(start.DraftID) ||
			(point == responseAfterCommit && !retried.Replayed) || (point != responseAfterCommit && retried.Replayed) {
			violations = append(violations, fmt.Errorf("submit recovery %s = %+v, %v", point, retried, retryErr))
		}
		draft, draftErr = repository.GetDraft(context.Background(), principal, start.DraftID, now.Add(2*time.Hour))
		competition, competitionErr = competitionRepository.Get(context.Background(), competios.DraftCompetitionID(start.DraftID))
		if draftErr != nil || draft == nil || draft.State != competios.DraftStateSubmitted ||
			competitionErr != nil || competition == nil || competition.Validate() != nil {
			violations = append(violations, fmt.Errorf("AC5 submit recovery %s draft=%+v/%v competition=%+v/%v", point, draft, draftErr, competition, competitionErr))
			continue
		}
		receipt, exists := competition.ProcessedCommands[submit.CommandID]
		if !exists || receipt.Action != "create-competition" || receipt.PreviousAggregateVersion != 0 ||
			receipt.AggregateVersion != 1 || !receipt.ProcessedAt.Equal(competition.CreatedAt) {
			violations = append(violations, fmt.Errorf("AC5 competition receipt %s = %+v", point, receipt))
		}
	}
	return violations
}

func checkFaultTrace(operation, target string, seen []string) error {
	if len(seen) == 0 || seen[len(seen)-1] != target {
		return fmt.Errorf("%s fault %s trace = %v", operation, target, seen)
	}
	return nil
}

func discoverStartFaultPoints(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) ([]string, error) {
	var seen []string
	repository := factory(func(point string) error { seen = append(seen, point); return nil })
	if _, err := repository.StartOrResumeDraft(context.Background(), startCommand(principal, "discover-start", "discover-start-draft"), now); err != nil {
		return nil, fmt.Errorf("discover start fault points: %w", err)
	}
	return validateDiscoveredFaultPoints("start", uniqueFaultPoints(seen))
}

func discoverSubmitFaultPoints(factory DraftRepositoryFactory, principal competios.DraftPrincipal, now time.Time) ([]string, error) {
	var seen []string
	repository := factory(func(point string) error { seen = append(seen, point); return nil })
	start := startCommand(principal, "discover-submit-start", "discover-submit-draft")
	if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
		return nil, fmt.Errorf("discover submit seed: %w", err)
	}
	seen = nil
	if _, err := repository.SubmitDraft(context.Background(), competios.DraftSubmitCommand{CommandID: "discover-submit", Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}, now.Add(time.Hour)); err != nil {
		return nil, fmt.Errorf("discover submit fault points: %w", err)
	}
	return validateDiscoveredFaultPoints("submit", uniqueFaultPoints(seen))
}

func validateDiscoveredFaultPoints(operation string, points []string) ([]string, error) {
	hasWrite, hasCommit := false, false
	for _, point := range points {
		if len(point) >= len("before-write:") && point[:len("before-write:")] == "before-write:" {
			hasWrite = true
		}
		if point == beforeCommit {
			hasCommit = true
		}
	}
	if !hasWrite || !hasCommit {
		return nil, fmt.Errorf("%s fault discovery omitted physical write or commit point: %v", operation, points)
	}
	return points, nil
}

type milestoneTwoFaultOccurrence struct {
	point      string
	occurrence int
}

func (o milestoneTwoFaultOccurrence) String() string {
	return fmt.Sprintf("%s#%d", o.point, o.occurrence)
}

// discoverMilestoneTwoFaultOccurrences retains every physical write occurrence
// rather than collapsing same-named points. A primary switch writes two draft
// aggregates; a hook that fails only the first one does not prove rollback of
// the second.
func discoverMilestoneTwoFaultOccurrences(operation string, seen []string) ([]milestoneTwoFaultOccurrence, error) {
	if len(seen) == 0 {
		return nil, fmt.Errorf("%s M2 fault discovery omitted all before-write/before-commit/after-commit points", operation)
	}
	occurrences := make([]milestoneTwoFaultOccurrence, 0, len(seen))
	counts := make(map[string]int, len(seen))
	writeCount, beforeCommitCount, afterCommitCount, draftWriteCount := 0, 0, 0, 0
	afterCommitSeen := false
	for _, point := range seen {
		if afterCommitSeen {
			return nil, fmt.Errorf("%s M2 fault discovery emitted %q after response-after-commit: %v", operation, point, seen)
		}
		switch {
		case strings.HasPrefix(point, "before-write:"):
			writeCount++
			if isDraftAggregateWrite(point) {
				draftWriteCount++
			}
		case point == beforeCommit:
			beforeCommitCount++
		case point == responseAfterCommit:
			afterCommitCount++
			afterCommitSeen = true
		default:
			return nil, fmt.Errorf("%s M2 fault discovery emitted unknown point %q: %v", operation, point, seen)
		}
		counts[point]++
		occurrences = append(occurrences, milestoneTwoFaultOccurrence{point: point, occurrence: counts[point]})
	}
	if writeCount == 0 || beforeCommitCount != 1 || afterCommitCount != 1 {
		return nil, fmt.Errorf("%s M2 fault discovery requires exact before-write/before-commit/after-commit coverage: %v", operation, seen)
	}
	if operation == "primary switch" && draftWriteCount < 2 {
		return nil, fmt.Errorf("primary switch M2 fault discovery omitted one of both draft aggregate writes: %v", seen)
	}
	return occurrences, nil
}

func isDraftAggregateWrite(point string) bool {
	return point == "before-write:draft" || strings.HasPrefix(point, "before-write:draft-")
}

func checkMilestoneTwoFaultTrace(operation string, target milestoneTwoFaultOccurrence, seen []string) error {
	if len(seen) == 0 || seen[len(seen)-1] != target.point {
		return fmt.Errorf("%s M2 fault %s trace = %v", operation, target, seen)
	}
	count := 0
	for _, point := range seen {
		if point == target.point {
			count++
		}
	}
	if count != target.occurrence {
		return fmt.Errorf("%s M2 fault %s stopped at occurrence %d: %v", operation, target, count, seen)
	}
	return nil
}

func uniqueFaultPoints(seen []string) []string {
	points := make([]string, 0, len(seen)+1)
	known := make(map[string]struct{}, len(seen))
	for _, point := range seen {
		if point == responseAfterCommit {
			continue
		}
		if _, exists := known[point]; !exists {
			known[point] = struct{}{}
			points = append(points, point)
		}
	}
	points = append(points, responseAfterCommit)
	return points
}

func faultPointID(point string) string {
	result := make([]rune, 0, len(point))
	for _, value := range point {
		if (value >= 'a' && value <= 'z') || (value >= '0' && value <= '9') {
			result = append(result, value)
		} else {
			result = append(result, '-')
		}
	}
	return string(result)
}

func faultOccurrenceID(occurrence milestoneTwoFaultOccurrence) string {
	return fmt.Sprintf("%s-%d", faultPointID(occurrence.point), occurrence.occurrence)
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
