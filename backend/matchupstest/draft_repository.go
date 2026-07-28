package matchupstest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
)

const (
	beforeDraftWrite        = "before-write:draft"
	beforePrimarySlotWrite  = "before-write:primary-slot"
	beforeStartReceiptWrite = "before-write:start-receipt"
	beforeCompetitionWrite  = "before-write:competition"
	beforeCommit            = "before-commit"
	responseAfterCommit     = "response-after-commit"
)

// DraftRepositoryFactory supplies an optional deterministic fault hook. The
// hook is invoked before every logical write, before commit, and after a
// durable commit but before the response. Adapters map these names to their
// own test-only crash boundaries; production instances leave it nil.
type DraftRepositoryFactory func(func(string) error) matchups.DraftRepository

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
	competitionRepository, ok := repository.(matchups.Repository)
	if !ok {
		return []error{errors.New("draft repository does not expose competition reads for atomic submit verification")}
	}

	principal := matchups.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"}
	now := time.Date(2026, time.January, 10, 12, 0, 0, 0, time.UTC)
	start := startCommand(principal, "start-primary", "draft-primary")
	started, err := repository.StartOrResumeDraft(ctx, start, now)
	if err != nil {
		return []error{fmt.Errorf("start primary draft: %w", err)}
	}
	if started.DraftID != start.DraftID || started.Replayed {
		violations = append(violations, fmt.Errorf("start outcome = %+v, want new primary draft", started))
	}
	if _, err := competitionRepository.Get(ctx, matchups.DraftCompetitionID(start.DraftID)); !errors.Is(err, matchups.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf("start created a competition: %v", err))
	}
	replayedStart, err := repository.StartOrResumeDraft(ctx, start, now.Add(time.Hour))
	if err != nil || !replayedStart.Replayed || replayedStart.DraftID != started.DraftID ||
		replayedStart.AggregateVersion != started.AggregateVersion {
		violations = append(violations, fmt.Errorf("identical start replay = %+v, %v", replayedStart, err))
	}
	conflictingStart := start
	conflictingStart.DraftID = "other-start-candidate"
	if _, conflictErr := repository.StartOrResumeDraft(ctx, conflictingStart, now.Add(time.Hour)); !errors.Is(conflictErr, matchups.ErrCommandConflict) {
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
		update := matchups.DraftUpdateCommand{
			CommandID:                "update-primary",
			Principal:                principal,
			Target:                   stored.ID,
			ExpectedAggregateVersion: stored.AggregateVersion,
			Patch:                    matchups.DraftPatch{Title: &title},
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
		if _, conflictErr := repository.UpdateDraft(ctx, conflict, now.Add(3*time.Hour)); !errors.Is(conflictErr, matchups.ErrCommandConflict) {
			violations = append(violations, fmt.Errorf("conflicting update reuse = %v", conflictErr))
		}
	}

	// AC12: an unauthorised boundary read must not mutate, while an authorised
	// read commits expiry and removes the primary slot.
	current, getErr := repository.GetDraft(ctx, principal, start.DraftID, now.Add(3*time.Hour))
	if getErr != nil {
		violations = append(violations, fmt.Errorf("get before expiry: %w", getErr))
	} else {
		outsider := matchups.DraftPrincipal{Subject: "other-owner", SpaceID: principal.SpaceID}
		if _, unauthorisedErr := repository.GetDraft(ctx, outsider, current.ID, current.ExpiresAt); !errors.Is(unauthorisedErr, matchups.ErrDraftNotFound) {
			violations = append(violations, fmt.Errorf("unauthorised boundary get = %v", unauthorisedErr))
		}
		afterUnauthorised, afterErr := repository.GetDraft(ctx, principal, current.ID, current.ExpiresAt.Add(-time.Nanosecond))
		if afterErr != nil || afterUnauthorised.State != matchups.DraftStateActive {
			violations = append(violations, fmt.Errorf("unauthorised read mutated expiry: %+v, %v", afterUnauthorised, afterErr))
		}
		expired, expiryErr := repository.GetDraft(ctx, principal, current.ID, current.ExpiresAt)
		if expiryErr != nil || expired.State != matchups.DraftStateExpired {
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
	violations = append(violations, checkFaultRecovery(factory, principal, now, failure)...)
	return violations
}

func checkExpiryMutationCommit(factory DraftRepositoryFactory, principal matchups.DraftPrincipal, now time.Time) []error {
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
	); !errors.Is(err, matchups.ErrDraftExpired) {
		return []error{fmt.Errorf("expired start replay error = %v, want ErrDraftExpired", err)}
	}
	expiredStartReplay, err := repository.GetDraft(
		ctx,
		principal,
		startReplay.DraftID,
		startReplayDraft.ExpiresAt,
	)
	if err != nil || expiredStartReplay.State != matchups.DraftStateExpired {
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
	command := matchups.DraftUpdateCommand{
		CommandID:                "expiry-mutation-update",
		Principal:                principal,
		Target:                   draft.ID,
		ExpectedAggregateVersion: draft.AggregateVersion,
		Patch:                    matchups.DraftPatch{Title: &title},
	}
	if _, err := repository.UpdateDraft(ctx, command, draft.ExpiresAt); !errors.Is(err, matchups.ErrDraftExpired) {
		return []error{fmt.Errorf("expired mutation error = %v, want ErrDraftExpired", err)}
	}
	persisted, err := repository.GetDraft(ctx, principal, draft.ID, draft.ExpiresAt)
	if err != nil || persisted.State != matchups.DraftStateExpired || persisted.Content.Title == title {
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
		if listedDraft.ID == listStart.DraftID && listedDraft.State != matchups.DraftStateExpired {
			return []error{fmt.Errorf("AC12 list did not persist draft expiry: %+v", listedDraft)}
		}
	}
	return nil
}

func checkConcurrentStarts(factory DraftRepositoryFactory, principal matchups.DraftPrincipal, now time.Time) []error {
	repository := factory(nil)
	ctx := context.Background()
	const contenders = 24
	var waitGroup sync.WaitGroup
	type result struct {
		index   int
		outcome matchups.StartOrResumeDraftOutcome
		err     error
	}
	results := make(chan result, contenders)
	for index := range contenders {
		waitGroup.Add(1)
		go func(index int) {
			defer waitGroup.Done()
			outcome, err := repository.StartOrResumeDraft(ctx, startCommand(principal, fmt.Sprintf("race-%d", index), matchups.DraftID(fmt.Sprintf("candidate-%d", index))), now)
			results <- result{index: index, outcome: outcome, err: err}
		}(index)
	}
	waitGroup.Wait()
	close(results)
	var violations []error
	successes := 0
	var draftID matchups.DraftID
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

func checkFaultRecovery(factory DraftRepositoryFactory, principal matchups.DraftPrincipal, now time.Time, failure error) []error {
	var violations []error
	startPoints := []string{beforeDraftWrite, beforePrimarySlotWrite, beforeStartReceiptWrite, beforeCommit, responseAfterCommit}
	for _, point := range startPoints {
		point := point
		pointID := strings.ReplaceAll(point, ":", "-")
		var target string
		var seen []string
		repository := factory(func(actual string) error {
			seen = append(seen, actual)
			if actual == target {
				return failure
			}
			return nil
		})
		command := startCommand(principal, "fault-start-"+pointID, matchups.DraftID("fault-start-draft-"+pointID))
		target = point
		_, err := repository.StartOrResumeDraft(context.Background(), command, now)
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("start fault %s error = %v", point, err))
		}
		if err := checkFaultTrace("start", point, seen); err != nil {
			violations = append(violations, err)
		}
		target = ""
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

	submitPoints := []string{beforeDraftWrite, beforeCompetitionWrite, beforePrimarySlotWrite, beforeCommit, responseAfterCommit}
	for _, point := range submitPoints {
		point := point
		pointID := strings.ReplaceAll(point, ":", "-")
		var target string
		var seen []string
		repository := factory(func(actual string) error {
			seen = append(seen, actual)
			if actual == target {
				return failure
			}
			return nil
		})
		competitionRepository, ok := repository.(matchups.Repository)
		if !ok {
			violations = append(violations, fmt.Errorf("submit fault %s cannot inspect competition", point))
			continue
		}
		start := startCommand(principal, "submit-start-"+pointID, matchups.DraftID("submit-draft-"+pointID))
		if _, err := repository.StartOrResumeDraft(context.Background(), start, now); err != nil {
			violations = append(violations, fmt.Errorf("seed submit draft %s: %v", point, err))
			continue
		}
		submit := matchups.DraftSubmitCommand{CommandID: "submit-" + pointID, Principal: principal, Target: start.DraftID, ExpectedAggregateVersion: 1}
		target = point
		_, err := repository.SubmitDraft(context.Background(), submit, now.Add(time.Hour))
		if !errors.Is(err, failure) {
			violations = append(violations, fmt.Errorf("submit fault %s error = %v", point, err))
		}
		if err := checkFaultTrace("submit", point, seen); err != nil {
			violations = append(violations, err)
		}
		target = ""
		retried, retryErr := repository.SubmitDraft(context.Background(), submit, now.Add(2*time.Hour))
		if retryErr != nil || retried.CompetitionID != matchups.DraftCompetitionID(start.DraftID) ||
			(point == responseAfterCommit && !retried.Replayed) || (point != responseAfterCommit && retried.Replayed) {
			violations = append(violations, fmt.Errorf("submit recovery %s = %+v, %v", point, retried, retryErr))
		}
		draft, draftErr := repository.GetDraft(context.Background(), principal, start.DraftID, now.Add(2*time.Hour))
		competition, competitionErr := competitionRepository.Get(context.Background(), matchups.DraftCompetitionID(start.DraftID))
		if draftErr != nil || draft == nil || draft.State != matchups.DraftStateSubmitted ||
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
	wants := []string{target}
	switch operation + ":" + target {
	case "start:" + beforePrimarySlotWrite:
		wants = []string{beforeDraftWrite, beforePrimarySlotWrite}
	case "start:" + beforeStartReceiptWrite:
		wants = []string{beforeDraftWrite, beforePrimarySlotWrite, beforeStartReceiptWrite}
	case "start:" + beforeCommit:
		wants = []string{beforeDraftWrite, beforePrimarySlotWrite, beforeStartReceiptWrite, beforeCommit}
	case "submit:" + beforeCompetitionWrite:
		wants = []string{beforeDraftWrite, beforeCompetitionWrite}
	case "submit:" + beforePrimarySlotWrite:
		wants = []string{beforeDraftWrite, beforeCompetitionWrite, beforePrimarySlotWrite}
	case "submit:" + beforeCommit:
		wants = []string{beforeDraftWrite, beforeCompetitionWrite, beforePrimarySlotWrite, beforeCommit}
	}
	position := 0
	for _, actual := range seen {
		if position < len(wants) && actual == wants[position] {
			position++
		}
	}
	if position != len(wants) {
		return fmt.Errorf("%s fault %s did not stage required write sequence %v: %v", operation, target, wants, seen)
	}
	return nil
}

func startCommand(principal matchups.DraftPrincipal, commandID string, draftID matchups.DraftID) matchups.StartOrResumeDraftCommand {
	return matchups.StartOrResumeDraftCommand{
		CommandID:      commandID,
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "rules-v1",
		DraftID:        draftID,
	}
}
