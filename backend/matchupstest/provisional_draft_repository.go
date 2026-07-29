package matchupstest

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
)

func newProvisionalDraftRepository(
	factory DraftRepositoryFactory,
	hook func(string) error,
) (matchups.ProvisionalDraftRepository, error) {
	repository := factory(hook)
	if repository == nil {
		return nil, errors.New("nil draft repository")
	}
	provisional, ok := repository.(matchups.ProvisionalDraftRepository)
	if !ok {
		return nil, errors.New("draft repository does not expose the Milestone 3 provisional capability")
	}
	return provisional, nil
}

type provisionalClaimFixture struct {
	repository    matchups.ProvisionalDraftRepository
	source        matchups.DraftOwner
	otherContext  matchups.DraftOwner
	target        matchups.DraftOwner
	sourceDraftID matchups.DraftID
	otherDraftID  matchups.DraftID
	targetPrimary matchups.DraftID
	command       matchups.DraftClaimAndSubmitCommand
	now           time.Time
}

func setupProvisionalClaimFixture(
	factory DraftRepositoryFactory,
	hook func(string) error,
	suffix string,
) (provisionalClaimFixture, error) {
	repository, err := newProvisionalDraftRepository(factory, hook)
	if err != nil {
		return provisionalClaimFixture{}, err
	}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	source := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "provisional-owner-" + suffix,
		ContextRef: "chat-context-a-" + suffix,
	}
	otherContext := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    source.Subject,
		ContextRef: "chat-context-b-" + suffix,
	}
	target := matchups.DraftOwner{
		Subject: "authenticated-owner-" + suffix,
		SpaceID: matchups.SpaceID("authenticated-space-" + suffix),
	}
	start := func(principal matchups.DraftOwner, commandID string, draftID matchups.DraftID) (matchups.StartOrResumeDraftOutcome, error) {
		if principal.IsProvisional() {
			return repository.StartOrResumeProvisionalDraft(context.Background(), matchups.ProvisionalStartOrResumeDraftCommand{
				CommandID: commandID, Principal: principal, GameID: "chess-raiders",
				RulesetVersion: "v1", DraftID: draftID,
			}, now)
		}
		authenticated, err := principal.AuthenticatedPrincipal()
		if err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
		return repository.StartOrResumeDraft(context.Background(), matchups.StartOrResumeDraftCommand{
			CommandID: commandID, Principal: authenticated, GameID: "chess-raiders",
			RulesetVersion: "v1", DraftID: draftID,
		}, now)
	}
	sourceDraftID := matchups.DraftID("provisional-source-" + suffix)
	started, err := start(source, "provisional-source-start-"+suffix, sourceDraftID)
	if err != nil {
		return provisionalClaimFixture{}, fmt.Errorf("start provisional source: %w", err)
	}
	otherDraftID := matchups.DraftID("provisional-other-" + suffix)
	if _, err := start(otherContext, "provisional-other-start-"+suffix, otherDraftID); err != nil {
		return provisionalClaimFixture{}, fmt.Errorf("start second opaque context: %w", err)
	}
	targetPrimary := matchups.DraftID("authenticated-primary-" + suffix)
	if _, err := start(target, "authenticated-primary-start-"+suffix, targetPrimary); err != nil {
		return provisionalClaimFixture{}, fmt.Errorf("start authenticated primary: %w", err)
	}
	title := "Claimed competition " + suffix
	updated, err := repository.UpdateProvisionalDraft(context.Background(), matchups.ProvisionalDraftUpdateCommand{
		CommandID:                "provisional-update-" + suffix,
		Principal:                source,
		Target:                   sourceDraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
		Patch:                    matchups.DraftPatch{Title: &title},
	}, now.Add(time.Minute))
	if err != nil {
		return provisionalClaimFixture{}, fmt.Errorf("update provisional source: %w", err)
	}
	return provisionalClaimFixture{
		repository:    repository,
		source:        source,
		otherContext:  otherContext,
		target:        target,
		sourceDraftID: sourceDraftID,
		otherDraftID:  otherDraftID,
		targetPrimary: targetPrimary,
		command: matchups.DraftClaimAndSubmitCommand{
			CommandID:                "claim-and-submit-" + suffix,
			Source:                   source,
			Target:                   target,
			DraftID:                  sourceDraftID,
			ExpectedAggregateVersion: updated.AggregateVersion,
		},
		now: now.Add(2 * time.Minute),
	}, nil
}

func authenticatedDraftPrincipal(owner matchups.DraftOwner) matchups.DraftPrincipal {
	return matchups.DraftPrincipal{Subject: owner.Subject, SpaceID: owner.SpaceID}
}

// CheckProvisionalDraftRepository verifies the Milestone 3 cross-surface
// ownership boundary, atomic owner-index move and crash recovery independently
// from the M1/M2 conformance suites.
func CheckProvisionalDraftRepository(factory DraftRepositoryFactory) []error {
	if factory == nil {
		return []error{errors.New("nil draft repository factory")}
	}
	ctx := context.Background()
	var violations []error
	fixture, err := setupProvisionalClaimFixture(factory, nil, "base")
	if err != nil {
		return []error{err}
	}
	if _, err := fixture.repository.GetProvisionalDraft(ctx, fixture.source, fixture.otherDraftID, fixture.now); !errors.Is(err, matchups.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf("opaque contexts shared draft authority: %v", err))
	}
	violations = append(violations, checkProvisionalOperationParity(ctx, fixture)...)
	violations = append(violations, checkProvisionalDirectSubmitFence(factory)...)
	violations = append(violations, checkProvisionalIntendedSpaceDirectSubmitFence(factory)...)
	violations = append(violations, checkProvisionalClaimRequiresPrimarySlot(factory)...)
	violations = append(violations, checkProvisionalClaimWithoutTargetPrimary(factory)...)
	submitted, err := fixture.repository.ClaimAndSubmitDraft(ctx, fixture.command, fixture.now)
	if err != nil {
		return append(violations, fmt.Errorf("claim and submit: %w", err))
	}
	if submitted.Replayed || submitted.Draft.State != matchups.DraftStateSubmitted {
		violations = append(violations, fmt.Errorf("claim outcome = %+v", submitted))
	}
	if _, err := fixture.repository.GetProvisionalDraft(ctx, fixture.source, fixture.sourceDraftID, fixture.now.Add(time.Minute)); !errors.Is(err, matchups.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf("provisional source retained claimed draft: %v", err))
	}
	claimed, err := fixture.repository.GetDraft(ctx, authenticatedDraftPrincipal(fixture.target), fixture.sourceDraftID, fixture.now.Add(time.Minute))
	if err != nil || claimed.OwnershipClaim == nil ||
		!claimed.EffectivePrincipal().Equal(fixture.target) ||
		!claimed.SourcePrincipal().Equal(fixture.source) {
		violations = append(violations, fmt.Errorf("authenticated target claimed projection = %+v, %v", claimed, err))
	}
	primary, err := fixture.repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(fixture.target), "chess-raiders", fixture.now.Add(time.Minute))
	if err != nil || primary.ID != fixture.targetPrimary {
		violations = append(violations, fmt.Errorf("claim replaced authenticated primary = %+v, %v", primary, err))
	}
	resumed, err := fixture.repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{
		CommandID:      "authenticated-resume-after-claim",
		Principal:      authenticatedDraftPrincipal(fixture.target),
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "unused-authenticated-candidate",
	}, fixture.now.Add(2*time.Minute))
	if err != nil || resumed.DraftID != fixture.targetPrimary {
		violations = append(violations, fmt.Errorf("normal start did not preserve primary: %+v, %v", resumed, err))
	}
	if competitionRepository, ok := fixture.repository.(matchups.Repository); !ok {
		violations = append(violations, errors.New("provisional repository does not expose competition reads"))
	} else if competition, err := competitionRepository.Get(ctx, submitted.CompetitionID); err != nil ||
		competition.OwnerSpaceID != fixture.target.SpaceID {
		violations = append(violations, fmt.Errorf("claimed competition = %+v, %v", competition, err))
	}
	if reader, ok := fixture.repository.(matchups.DraftCommandResultReader); !ok {
		violations = append(violations, errors.New("provisional repository does not expose command-result reads"))
	} else if result, err := reader.GetDraftMutationResult(ctx, authenticatedDraftPrincipal(fixture.target), fixture.sourceDraftID, fixture.command.CommandID); err != nil ||
		result.Action != "draft.claim-and-submit" ||
		result.CompetitionSnapshot == nil ||
		result.CompetitionSnapshot.OwnerSpaceID != fixture.target.SpaceID {
		violations = append(violations, fmt.Errorf("claim result = %+v, %v", result, err))
	}
	replayed, err := fixture.repository.ClaimAndSubmitDraft(ctx, fixture.command, fixture.now.Add(3*time.Minute))
	if err != nil || !replayed.Replayed || replayed.CompetitionID != submitted.CompetitionID {
		violations = append(violations, fmt.Errorf("claim replay = %+v, %v", replayed, err))
	}
	wrongSource := fixture.command
	wrongSource.Source = fixture.otherContext
	if _, err := fixture.repository.ClaimAndSubmitDraft(ctx, wrongSource, fixture.now.Add(4*time.Minute)); !errors.Is(err, matchups.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf("wrong provisional proof replay = %v", err))
	}
	violations = append(violations, checkProvisionalClaimOwnerPageBoundaries(factory)...)

	var recording bool
	var observed []string
	discovery, err := setupProvisionalClaimFixture(factory, func(point string) error {
		if recording {
			observed = append(observed, point)
		}
		return nil
	}, "fault-discovery")
	if err != nil {
		return append(violations, err)
	}
	recording = true
	if _, err := discovery.repository.ClaimAndSubmitDraft(ctx, discovery.command, discovery.now); err != nil {
		return append(violations, fmt.Errorf("discover claim fault points: %w", err))
	}
	observed = uniqueSortedStrings(observed)
	required := []string{
		"before-write:claim-target-primary:preserve",
		"before-write:claim-source-owner:remove",
		"before-write:claim-target-owner:add",
		"before-write:claim-ownership:bind",
		"before-write:claim-source-slot:remove",
		beforeCommit,
		responseAfterCommit,
	}
	for _, point := range required {
		if !containsString(observed, point) {
			violations = append(violations, fmt.Errorf("claim did not expose required fault point %q; observed %v", point, observed))
		}
	}
	for _, requirement := range []struct {
		semantic     string
		alternatives []string
	}{
		{
			semantic:     "draft write",
			alternatives: []string{"before-write:draft", "before-write:draft-manifest:set"},
		},
		{
			semantic:     "mutation result write",
			alternatives: []string{"before-write:mutation-result", "before-write:mutation-result-manifest:set"},
		},
		{
			semantic:     "scoped command write",
			alternatives: []string{"before-write:scoped-command", "before-write:scoped-command:set"},
		},
		{
			semantic:     "competition write",
			alternatives: []string{"before-write:competition", "before-write:competition-manifest:set"},
		},
	} {
		found := false
		for _, point := range requirement.alternatives {
			if containsString(observed, point) {
				found = true
				break
			}
		}
		if !found {
			violations = append(violations, fmt.Errorf(
				"claim did not expose required %s fault point; alternatives %v, observed %v",
				requirement.semantic,
				requirement.alternatives,
				observed,
			))
		}
	}
	for index, point := range observed {
		fault := ""
		injected := errors.New("injected claim failure")
		faultFixture, setupErr := setupProvisionalClaimFixture(factory, func(candidate string) error {
			if candidate == fault {
				return injected
			}
			return nil
		}, fmt.Sprintf("fault-%03d", index))
		if setupErr != nil {
			violations = append(violations, setupErr)
			continue
		}
		fault = point
		_, claimErr := faultFixture.repository.ClaimAndSubmitDraft(ctx, faultFixture.command, faultFixture.now)
		if !errors.Is(claimErr, injected) {
			violations = append(violations, fmt.Errorf("fault %q error = %v", point, claimErr))
			continue
		}
		if point != responseAfterCommit {
			violations = append(violations, checkFailedClaimUnchanged(ctx, faultFixture, point)...)
		}
		fault = ""
		retry, retryErr := faultFixture.repository.ClaimAndSubmitDraft(ctx, faultFixture.command, faultFixture.now.Add(time.Minute))
		if retryErr != nil || retry.CompetitionID == "" {
			violations = append(violations, fmt.Errorf("fault %q retry = %+v, %v", point, retry, retryErr))
			continue
		}
		wantReplay := point == responseAfterCommit
		if retry.Replayed != wantReplay {
			violations = append(violations, fmt.Errorf("fault %q retry replay = %v, want %v", point, retry.Replayed, wantReplay))
		}
		primary, primaryErr := faultFixture.repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(faultFixture.target), "chess-raiders", faultFixture.now.Add(2*time.Minute))
		if primaryErr != nil || primary.ID != faultFixture.targetPrimary {
			violations = append(violations, fmt.Errorf("fault %q changed target primary = %+v, %v", point, primary, primaryErr))
		}
	}
	return violations
}

func checkProvisionalOperationParity(
	ctx context.Context,
	fixture provisionalClaimFixture,
) []error {
	var violations []error
	ruleset, err := fixture.repository.GetProvisionalDraftRulesetPin(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
	)
	if err != nil || ruleset != "v1" {
		violations = append(violations, fmt.Errorf("provisional ruleset pin = %q, %v", ruleset, err))
	}
	creation, err := fixture.repository.GetProvisionalDraftCreationReceipt(
		ctx,
		fixture.source,
		"chess-raiders",
		matchups.DraftCreationActionStartOrResume,
		"provisional-source-start-base",
	)
	if err != nil ||
		creation.Action != matchups.DraftCreationActionStartOrResume ||
		creation.Receipt.CommandID != "provisional-source-start-base" ||
		creation.Snapshot == nil ||
		creation.Snapshot.DraftID != fixture.sourceDraftID {
		violations = append(violations, fmt.Errorf("provisional creation receipt = %+v, %v", creation, err))
	}
	update, err := fixture.repository.GetProvisionalDraftMutationResult(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
		"provisional-update-base",
	)
	if err != nil ||
		update.CommandID != "provisional-update-base" ||
		update.Action != "draft.update" ||
		update.Snapshot == nil ||
		update.Snapshot.DraftID != fixture.sourceDraftID {
		violations = append(violations, fmt.Errorf("provisional update result = %+v, %v", update, err))
	}
	abandoned, err := fixture.repository.AbandonProvisionalDraft(
		ctx,
		matchups.ProvisionalDraftAbandonCommand{
			CommandID:                "provisional-other-abandon-base",
			Principal:                fixture.otherContext,
			Target:                   fixture.otherDraftID,
			ExpectedAggregateVersion: 1,
		},
		fixture.now,
	)
	if err != nil || abandoned.State != matchups.DraftStateAbandoned {
		violations = append(violations, fmt.Errorf("provisional abandon = %+v, %v", abandoned, err))
	}
	abandonResult, err := fixture.repository.GetProvisionalDraftMutationResult(
		ctx,
		fixture.otherContext,
		fixture.otherDraftID,
		"provisional-other-abandon-base",
	)
	if err != nil ||
		abandonResult.CommandID != "provisional-other-abandon-base" ||
		abandonResult.Action != "draft.abandon" ||
		abandonResult.Snapshot == nil ||
		abandonResult.Snapshot.State != matchups.DraftStateAbandoned {
		violations = append(violations, fmt.Errorf("provisional abandon result = %+v, %v", abandonResult, err))
	}
	return violations
}

func checkFailedClaimUnchanged(
	ctx context.Context,
	fixture provisionalClaimFixture,
	point string,
) []error {
	var violations []error
	sourceDraft, err := fixture.repository.GetProvisionalDraft(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
		fixture.now,
	)
	if err != nil ||
		sourceDraft.State != matchups.DraftStateActive ||
		sourceDraft.AggregateVersion != fixture.command.ExpectedAggregateVersion ||
		sourceDraft.OwnershipClaim != nil {
		violations = append(violations, fmt.Errorf(
			"fault %q changed source draft before retry = %+v, %v",
			point,
			sourceDraft,
			err,
		))
	}
	if targetDraft, targetErr := fixture.repository.GetDraft(
		ctx,
		authenticatedDraftPrincipal(fixture.target),
		fixture.sourceDraftID,
		fixture.now,
	); !errors.Is(targetErr, matchups.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf(
			"fault %q exposed target draft before retry = %+v, %v",
			point,
			targetDraft,
			targetErr,
		))
	}
	sourcePrimary, err := fixture.repository.GetProvisionalPrimaryDraft(
		ctx,
		fixture.source,
		"chess-raiders",
		fixture.now,
	)
	if err != nil || sourcePrimary.ID != fixture.sourceDraftID {
		violations = append(violations, fmt.Errorf(
			"fault %q changed source slot before retry = %+v, %v",
			point,
			sourcePrimary,
			err,
		))
	}
	targetPrimary, err := fixture.repository.GetPrimaryDraft(
		ctx,
		authenticatedDraftPrincipal(fixture.target),
		"chess-raiders",
		fixture.now,
	)
	if err != nil || targetPrimary.ID != fixture.targetPrimary {
		violations = append(violations, fmt.Errorf(
			"fault %q changed target slot before retry = %+v, %v",
			point,
			targetPrimary,
			err,
		))
	}
	sourceDrafts, err := fixture.repository.ListProvisionalDrafts(ctx, fixture.source, fixture.now)
	if err != nil || len(sourceDrafts) != 1 || sourceDrafts[0].ID != fixture.sourceDraftID {
		violations = append(violations, fmt.Errorf(
			"fault %q changed source owner index before retry = %+v, %v",
			point,
			sourceDrafts,
			err,
		))
	}
	targetDrafts, err := fixture.repository.ListDrafts(ctx, authenticatedDraftPrincipal(fixture.target), fixture.now)
	if err != nil || len(targetDrafts) != 1 || targetDrafts[0].ID != fixture.targetPrimary {
		violations = append(violations, fmt.Errorf(
			"fault %q changed target owner index before retry = %+v, %v",
			point,
			targetDrafts,
			err,
		))
	}
	if repository, ok := fixture.repository.(matchups.Repository); !ok {
		violations = append(violations, fmt.Errorf("fault %q repository has no competition reader", point))
	} else if competition, competitionErr := repository.Get(
		ctx,
		matchups.DraftCompetitionID(fixture.sourceDraftID),
	); !errors.Is(competitionErr, matchups.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"fault %q created competition before retry = %+v, %v",
			point,
			competition,
			competitionErr,
		))
	}
	if reader, ok := fixture.repository.(matchups.DraftCommandResultReader); !ok {
		violations = append(violations, fmt.Errorf("fault %q repository has no result reader", point))
	} else if result, resultErr := reader.GetDraftMutationResult(
		ctx,
		authenticatedDraftPrincipal(fixture.target),
		fixture.sourceDraftID,
		fixture.command.CommandID,
	); !errors.Is(resultErr, matchups.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf(
			"fault %q created result before retry = %+v, %v",
			point,
			result,
			resultErr,
		))
	}
	return violations
}

func checkProvisionalDirectSubmitFence(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	fixture, err := setupProvisionalClaimFixture(factory, nil, "direct-submit-fence")
	if err != nil {
		return []error{err}
	}
	before, err := fixture.repository.GetProvisionalDraft(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
		fixture.now.Add(-time.Nanosecond),
	)
	if err != nil {
		return []error{fmt.Errorf("read provisional direct-submit baseline: %w", err)}
	}
	submit := func(principal matchups.DraftPrincipal, now time.Time, suffix string) error {
		_, err := fixture.repository.SubmitDraft(ctx, matchups.DraftSubmitCommand{
			CommandID:                "provisional-direct-submit-" + suffix,
			Principal:                principal,
			Target:                   fixture.sourceDraftID,
			ExpectedAggregateVersion: fixture.command.ExpectedAggregateVersion,
		}, now)
		return err
	}
	apparentSource := authenticatedDraftPrincipal(fixture.source)
	apparentSource.SpaceID = "untrusted-auth-space"
	wrongContext := apparentSource
	wrongContext.Subject = "different-direct-submit-owner"
	for _, attempt := range []struct {
		name      string
		principal matchups.DraftPrincipal
		now       time.Time
	}{
		{name: "owner-active", principal: apparentSource, now: fixture.now},
		{name: "other-context", principal: wrongContext, now: fixture.now},
		{name: "owner-at-expiry", principal: apparentSource, now: before.ExpiresAt},
	} {
		if err := submit(attempt.principal, attempt.now, attempt.name); !errors.Is(err, matchups.ErrDraftNotFound) {
			return []error{fmt.Errorf("provisional direct submit %s = %v", attempt.name, err)}
		}
	}
	after, err := fixture.repository.GetProvisionalDraft(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
		before.ExpiresAt.Add(-time.Nanosecond),
	)
	if err != nil ||
		after.State != matchups.DraftStateActive ||
		after.AggregateVersion != before.AggregateVersion ||
		after.ContentRevision != before.ContentRevision ||
		after.OwnershipClaim != nil {
		return []error{fmt.Errorf("provisional direct submit mutated draft = %+v, %v", after, err)}
	}
	primary, err := fixture.repository.GetProvisionalPrimaryDraft(
		ctx,
		fixture.source,
		"chess-raiders",
		before.ExpiresAt.Add(-time.Nanosecond),
	)
	if err != nil || primary.ID != fixture.sourceDraftID {
		return []error{fmt.Errorf("provisional direct submit changed source slot = %+v, %v", primary, err)}
	}
	return nil
}

func checkProvisionalIntendedSpaceDirectSubmitFence(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	var violations []error
	for _, attempt := range []struct {
		name     string
		atExpiry bool
	}{
		{name: "active"},
		{name: "at-expiry", atExpiry: true},
	} {
		repository, err := newProvisionalDraftRepository(factory, nil)
		if err != nil {
			return append(violations, err)
		}
		now := time.Date(2026, time.July, 29, 12, 15, 0, 0, time.UTC)
		source := matchups.DraftOwner{
			Kind:    matchups.DraftOwnerProvisional,
			Subject: "provisional-space-submit-owner-" + attempt.name,
			SpaceID: matchups.SpaceID("provisional-intended-space-" + attempt.name),
		}
		draftID := matchups.DraftID("provisional-space-submit-" + attempt.name)
		started, err := repository.StartOrResumeProvisionalDraft(
			ctx,
			matchups.ProvisionalStartOrResumeDraftCommand{
				CommandID:      "provisional-space-start-" + attempt.name,
				Principal:      source,
				GameID:         "chess-raiders",
				RulesetVersion: "v1",
				DraftID:        draftID,
			},
			now,
		)
		if err != nil {
			violations = append(violations, fmt.Errorf("start intended-Space provisional %s: %w", attempt.name, err))
			continue
		}
		before, err := repository.GetProvisionalDraft(ctx, source, draftID, now)
		if err != nil {
			violations = append(violations, fmt.Errorf("read intended-Space provisional %s: %w", attempt.name, err))
			continue
		}
		submitAt := now.Add(time.Minute)
		if attempt.atExpiry {
			submitAt = before.ExpiresAt
		}
		legacyPrincipal := matchups.DraftPrincipal{
			Subject: source.Subject,
			SpaceID: source.SpaceID,
		}
		if _, err := repository.SubmitDraft(ctx, matchups.DraftSubmitCommand{
			CommandID:                "provisional-space-direct-submit-" + attempt.name,
			Principal:                legacyPrincipal,
			Target:                   draftID,
			ExpectedAggregateVersion: started.AggregateVersion,
		}, submitAt); !errors.Is(err, matchups.ErrDraftNotFound) {
			violations = append(violations, fmt.Errorf(
				"intended-Space provisional direct submit %s = %v",
				attempt.name,
				err,
			))
			continue
		}
		after, err := repository.GetProvisionalDraft(
			ctx,
			source,
			draftID,
			before.ExpiresAt.Add(-time.Nanosecond),
		)
		if err != nil ||
			after.State != matchups.DraftStateActive ||
			after.AggregateVersion != before.AggregateVersion ||
			after.ContentRevision != before.ContentRevision ||
			after.OwnershipClaim != nil {
			violations = append(violations, fmt.Errorf(
				"intended-Space provisional direct submit %s mutated draft = %+v, %v",
				attempt.name,
				after,
				err,
			))
		}
		primary, err := repository.GetProvisionalPrimaryDraft(
			ctx,
			source,
			"chess-raiders",
			before.ExpiresAt.Add(-time.Nanosecond),
		)
		if err != nil || primary.ID != draftID {
			violations = append(violations, fmt.Errorf(
				"intended-Space provisional direct submit %s changed source slot = %+v, %v",
				attempt.name,
				primary,
				err,
			))
		}
	}
	return violations
}

func checkProvisionalClaimRequiresPrimarySlot(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	repository, err := newProvisionalDraftRepository(factory, nil)
	if err != nil {
		return []error{err}
	}
	now := time.Date(2026, time.July, 29, 12, 30, 0, 0, time.UTC)
	source := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "provisional-slotless-owner",
		ContextRef: "provisional-slotless-context",
	}
	target := matchups.DraftOwner{
		Subject: "authenticated-slotless-owner",
		SpaceID: "authenticated-slotless-space",
	}
	draftID := matchups.DraftID("provisional-slotless-additional")
	if _, err := repository.CreateAdditionalProvisionalDraft(ctx, matchups.ProvisionalCreateAdditionalDraftCommand{
		CommandID: "provisional-slotless-add",
		Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
	}, now); err != nil {
		return []error{fmt.Errorf("create slotless provisional draft: %w", err)}
	}
	if _, err := repository.ClaimAndSubmitDraft(ctx, matchups.DraftClaimAndSubmitCommand{
		CommandID: "provisional-slotless-claim",
		Source:    source, Target: target, DraftID: draftID,
		ExpectedAggregateVersion: 1,
	}, now.Add(time.Minute)); !errors.Is(err, matchups.ErrInvalidDraft) {
		return []error{fmt.Errorf("slotless provisional claim = %v", err)}
	}
	if draft, err := repository.GetProvisionalDraft(ctx, source, draftID, now.Add(2*time.Minute)); err != nil ||
		draft.State != matchups.DraftStateActive || draft.OwnershipClaim != nil {
		return []error{fmt.Errorf("slotless claim mutated source draft = %+v, %v", draft, err)}
	}
	return nil
}

func checkProvisionalClaimWithoutTargetPrimary(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	repository, err := newProvisionalDraftRepository(factory, nil)
	if err != nil {
		return []error{err}
	}
	now := time.Date(2026, time.July, 29, 12, 45, 0, 0, time.UTC)
	source := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "provisional-no-target-primary",
		ContextRef: "provisional-no-target-primary-context",
	}
	target := matchups.DraftOwner{
		Subject: "authenticated-no-primary-owner",
		SpaceID: "authenticated-no-primary-space",
	}
	sourceDraftID := matchups.DraftID("provisional-no-target-primary-draft")
	started, err := repository.StartOrResumeProvisionalDraft(ctx, matchups.ProvisionalStartOrResumeDraftCommand{
		CommandID: "provisional-no-target-primary-start",
		Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: sourceDraftID,
	}, now)
	if err != nil {
		return []error{fmt.Errorf("start no-target-primary source: %w", err)}
	}
	if _, err := repository.ClaimAndSubmitDraft(ctx, matchups.DraftClaimAndSubmitCommand{
		CommandID: "provisional-no-target-primary-claim",
		Source:    source, Target: target, DraftID: sourceDraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
	}, now.Add(time.Minute)); err != nil {
		return []error{fmt.Errorf("claim without target primary: %w", err)}
	}
	if primary, err := repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(target), "chess-raiders", now.Add(2*time.Minute)); !errors.Is(err, matchups.ErrDraftNotFound) {
		return []error{fmt.Errorf("submitted claim became target primary = %+v, %v", primary, err)}
	}
	nextDraftID := matchups.DraftID("authenticated-after-slotless-claim")
	next, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{
		CommandID: "authenticated-after-slotless-claim-start",
		Principal: authenticatedDraftPrincipal(target), GameID: "chess-raiders", RulesetVersion: "v1", DraftID: nextDraftID,
	}, now.Add(3*time.Minute))
	if err != nil || next.Replayed || next.DraftID != nextDraftID {
		return []error{fmt.Errorf("normal start after slotless claim = %+v, %v", next, err)}
	}
	primary, err := repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(target), "chess-raiders", now.Add(4*time.Minute))
	if err != nil || primary.ID != nextDraftID {
		return []error{fmt.Errorf("new target primary after claim = %+v, %v", primary, err)}
	}
	return nil
}

func checkProvisionalClaimOwnerPageBoundaries(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	repository, err := newProvisionalDraftRepository(factory, nil)
	if err != nil {
		return []error{err}
	}
	now := time.Date(2026, time.July, 29, 13, 0, 0, 0, time.UTC)
	source := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "provisional-page-owner",
		ContextRef: "provisional-page-context",
	}
	target := matchups.DraftOwner{Subject: "target-page-owner", SpaceID: "target-page-space"}
	startDraft := func(principal matchups.DraftOwner, commandID string, draftID matchups.DraftID) error {
		if principal.IsProvisional() {
			_, err := repository.StartOrResumeProvisionalDraft(ctx, matchups.ProvisionalStartOrResumeDraftCommand{
				CommandID: commandID, Principal: principal, GameID: "chess-raiders",
				RulesetVersion: "v1", DraftID: draftID,
			}, now)
			return err
		}
		_, err := repository.StartOrResumeDraft(ctx, matchups.StartOrResumeDraftCommand{
			CommandID: commandID, Principal: authenticatedDraftPrincipal(principal), GameID: "chess-raiders",
			RulesetVersion: "v1", DraftID: draftID,
		}, now)
		return err
	}
	sourcePrimary := matchups.DraftID("provisional-page-primary")
	if err := startDraft(source, "provisional-page-start", sourcePrimary); err != nil {
		return []error{fmt.Errorf("page source start: %w", err)}
	}
	var movedDraftID matchups.DraftID
	for index := 0; index < 24; index++ {
		draftID := matchups.DraftID(fmt.Sprintf("provisional-page-additional-%02d", index))
		if index == 23 {
			movedDraftID = draftID
		}
		if _, err := repository.CreateAdditionalProvisionalDraft(ctx, matchups.ProvisionalCreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("provisional-page-add-%02d", index),
			Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
		}, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			return []error{fmt.Errorf("page source additional %d: %w", index, err)}
		}
	}
	targetPrimary := matchups.DraftID("target-page-primary")
	if err := startDraft(target, "target-page-start", targetPrimary); err != nil {
		return []error{fmt.Errorf("page target start: %w", err)}
	}
	for index := 0; index < 23; index++ {
		if _, err := repository.CreateAdditionalDraft(ctx, matchups.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("target-page-add-%02d", index),
			Principal: authenticatedDraftPrincipal(target), GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: matchups.DraftID(fmt.Sprintf("target-page-additional-%02d", index)),
		}, now.Add(time.Duration(index+1)*time.Second)); err != nil {
			return []error{fmt.Errorf("page target additional %d: %w", index, err)}
		}
	}
	if _, err := repository.ClaimAndSubmitDraft(ctx, matchups.DraftClaimAndSubmitCommand{
		CommandID: "claim-page-boundary",
		Source:    source, Target: target, DraftID: sourcePrimary,
		ExpectedAggregateVersion: 1,
	}, now.Add(time.Minute)); err != nil {
		return []error{fmt.Errorf("page-boundary claim: %w", err)}
	}
	var violations []error
	sourceDrafts, err := repository.ListProvisionalDrafts(ctx, source, now.Add(2*time.Minute))
	if err != nil || len(sourceDrafts) != 24 {
		violations = append(violations, fmt.Errorf("source page compaction list = %d, %v", len(sourceDrafts), err))
	}
	if moved, err := repository.GetProvisionalDraft(ctx, source, movedDraftID, now.Add(2*time.Minute)); err != nil || moved.ID != movedDraftID {
		violations = append(violations, fmt.Errorf("moved source-page draft = %+v, %v", moved, err))
	}
	targetDrafts, err := repository.ListDrafts(ctx, authenticatedDraftPrincipal(target), now.Add(2*time.Minute))
	if err != nil || len(targetDrafts) != 25 {
		violations = append(violations, fmt.Errorf("target page expansion list = %d, %v", len(targetDrafts), err))
	}
	primary, err := repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(target), "chess-raiders", now.Add(2*time.Minute))
	if err != nil || primary.ID != targetPrimary {
		violations = append(violations, fmt.Errorf("page-boundary target primary = %+v, %v", primary, err))
	}
	return violations
}

func uniqueSortedStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func containsString(values []string, target string) bool {
	index := sort.SearchStrings(values, target)
	return index < len(values) && values[index] == target
}
