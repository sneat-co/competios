package competiostest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

type submittableProvisionalRepository interface {
	competios.ProvisionalDraftRepository
	competios.Repository
}

func newProvisionalDraftRepository(factory DraftRepositoryFactory, hook func(string) error) submittableProvisionalRepository {
	return draftCapability[submittableProvisionalRepository](factory, hook)
}

// startOwnedDraft starts the primary draft of either kind of owner.
func startOwnedDraft(
	repository competios.ProvisionalDraftRepository,
	owner competios.DraftOwner,
	commandID string,
	draftID competios.DraftID,
	now time.Time,
) (competios.StartOrResumeDraftOutcome, error) {
	if owner.IsProvisional() {
		return repository.StartOrResumeProvisionalDraft(context.Background(), competios.ProvisionalStartOrResumeDraftCommand{
			CommandID: commandID, Principal: owner, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
		}, now)
	}
	return repository.StartOrResumeDraft(context.Background(), competios.StartOrResumeDraftCommand{
		CommandID: commandID, Principal: authenticatedDraftPrincipal(owner), GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
	}, now)
}

type provisionalClaimFixture struct {
	repository    submittableProvisionalRepository
	source        competios.DraftOwner
	otherContext  competios.DraftOwner
	target        competios.DraftOwner
	sourceDraftID competios.DraftID
	otherDraftID  competios.DraftID
	targetPrimary competios.DraftID
	command       competios.DraftClaimAndSubmitCommand
	now           time.Time
}

func setupProvisionalClaimFixture(
	factory DraftRepositoryFactory,
	hook func(string) error,
	suffix string,
) provisionalClaimFixture {
	repository := newProvisionalDraftRepository(factory, hook)
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	source := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "provisional-owner-" + suffix,
		ContextRef: "chat-context-a-" + suffix,
	}
	otherContext := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    source.Subject,
		ContextRef: "chat-context-b-" + suffix,
	}
	target := competios.DraftOwner{
		Subject: "authenticated-owner-" + suffix,
		SpaceID: competios.SpaceID("authenticated-space-" + suffix),
	}
	sourceDraftID := competios.DraftID("provisional-source-" + suffix)
	started := must(startOwnedDraft(repository, source, "provisional-source-start-"+suffix, sourceDraftID, now))
	otherDraftID := competios.DraftID("provisional-other-" + suffix)
	must(startOwnedDraft(repository, otherContext, "provisional-other-start-"+suffix, otherDraftID, now))
	targetPrimary := competios.DraftID("authenticated-primary-" + suffix)
	must(startOwnedDraft(repository, target, "authenticated-primary-start-"+suffix, targetPrimary, now))
	title := "Claimed competition " + suffix
	updated := must(repository.UpdateProvisionalDraft(context.Background(), competios.ProvisionalDraftUpdateCommand{
		CommandID:                "provisional-update-" + suffix,
		Principal:                source,
		Target:                   sourceDraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
		Patch:                    competios.DraftPatch{Title: &title},
	}, now.Add(time.Minute)))
	return provisionalClaimFixture{
		repository:    repository,
		source:        source,
		otherContext:  otherContext,
		target:        target,
		sourceDraftID: sourceDraftID,
		otherDraftID:  otherDraftID,
		targetPrimary: targetPrimary,
		command: competios.DraftClaimAndSubmitCommand{
			CommandID:                "claim-and-submit-" + suffix,
			Source:                   source,
			Target:                   target,
			DraftID:                  sourceDraftID,
			ExpectedAggregateVersion: updated.AggregateVersion,
		},
		now: now.Add(2 * time.Minute),
	}
}

func authenticatedDraftPrincipal(owner competios.DraftOwner) competios.DraftPrincipal {
	return competios.DraftPrincipal{Subject: owner.Subject, SpaceID: owner.SpaceID}
}

// CheckProvisionalDraftRepository verifies the Milestone 3 cross-surface
// ownership boundary, atomic owner-index move and crash recovery independently
// from the M1/M2 conformance suites.
func CheckProvisionalDraftRepository(factory DraftRepositoryFactory) []error {
	return runChecks(func() DraftRepositoryFactory { return factory },
		append(provisionalDraftChecks, checkProvisionalClaimFaultRecovery, checkProvisionalClaimOwnerPageBoundaries)...)
}

// provisionalDraftChecks are all but the two whose dozens of drafts are too many
// to repeat for every possible defect of an adapter.
var provisionalDraftChecks = []func(DraftRepositoryFactory) []error{
	checkProvisionalOperationParity,
	checkProvisionalDirectSubmitFence,
	checkProvisionalIntendedSpaceDirectSubmitFence,
	checkProvisionalClaimRequiresPrimarySlot,
	checkProvisionalClaimWithoutTargetPrimary,
	checkProvisionalClaim,
}

func checkProvisionalClaim(factory DraftRepositoryFactory) (violations []error) {
	ctx := context.Background()
	fixture := setupProvisionalClaimFixture(factory, nil, "base")
	if _, err := fixture.repository.GetProvisionalDraft(ctx, fixture.source, fixture.otherDraftID, fixture.now); !errors.Is(err, competios.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf("opaque contexts shared draft authority: %v", err))
	}
	submitted, err := fixture.repository.ClaimAndSubmitDraft(ctx, fixture.command, fixture.now)
	if err != nil {
		return append(violations, fmt.Errorf("claim and submit: %w", err))
	}
	if submitted.Replayed || submitted.Draft.State != competios.DraftStateSubmitted {
		violations = append(violations, fmt.Errorf("claim outcome = %+v", submitted))
	}
	if _, err := fixture.repository.GetProvisionalDraft(ctx, fixture.source, fixture.sourceDraftID, fixture.now.Add(time.Minute)); !errors.Is(err, competios.ErrDraftNotFound) {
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
	resumed, err := fixture.repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
		CommandID:      "authenticated-resume-after-claim",
		Principal:      authenticatedDraftPrincipal(fixture.target),
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "unused-authenticated-candidate",
	}, fixture.now.Add(2*time.Minute))
	if err != nil || resumed.DraftID != fixture.targetPrimary {
		violations = append(violations, fmt.Errorf("normal start did not preserve primary: %+v, %v", resumed, err))
	}
	if competition, err := fixture.repository.Get(ctx, submitted.CompetitionID); err != nil ||
		competition.OwnerSpaceID != fixture.target.SpaceID {
		violations = append(violations, fmt.Errorf("claimed competition = %+v, %v", competition, err))
	}
	if result, err := fixture.repository.GetDraftMutationResult(ctx, authenticatedDraftPrincipal(fixture.target), fixture.sourceDraftID, fixture.command.CommandID); err != nil ||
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
	if _, err := fixture.repository.ClaimAndSubmitDraft(ctx, wrongSource, fixture.now.Add(4*time.Minute)); !errors.Is(err, competios.ErrDraftNotFound) {
		violations = append(violations, fmt.Errorf("wrong provisional proof replay = %v", err))
	}
	return violations
}

func checkProvisionalClaimFaultRecovery(factory DraftRepositoryFactory) []error {
	points, violations := provisionalClaimFaultPoints(factory)
	for _, point := range points {
		violations = append(violations, checkProvisionalClaimFault(point)(factory)...)
	}
	return violations
}

func provisionalClaimFaultPoints(factory DraftRepositoryFactory) (observed []string, violations []error) {
	discovery := new(faultDrill)
	discovered := setupProvisionalClaimFixture(factory, discovery.hook, "fault")
	discovery.armed = true
	must(discovered.repository.ClaimAndSubmitDraft(context.Background(), discovered.command, discovered.now))
	observed = slices.Compact(slices.Sorted(slices.Values(discovery.seen)))
	for _, alternatives := range [][]string{
		{"before-write:claim-target-primary:preserve"},
		{"before-write:claim-source-owner:remove"},
		{"before-write:claim-target-owner:add"},
		{"before-write:claim-ownership:bind"},
		{"before-write:claim-source-slot:remove"},
		{beforeCommit},
		{responseAfterCommit},
		{"before-write:draft", "before-write:draft-manifest:set"},
		{"before-write:mutation-result", "before-write:mutation-result-manifest:set"},
		{"before-write:scoped-command", "before-write:scoped-command:set"},
		{"before-write:competition", "before-write:competition-manifest:set"},
	} {
		if !slices.ContainsFunc(alternatives, func(point string) bool { return slices.Contains(observed, point) }) {
			violations = append(violations, fmt.Errorf("claim did not expose required fault point %v; observed %v", alternatives, observed))
		}
	}
	return observed, violations
}

func checkProvisionalClaimFault(point string) func(DraftRepositoryFactory) []error {
	return func(factory DraftRepositoryFactory) []error {
		ctx := context.Background()
		drill := &faultDrill{target: faultOccurrence{point: point, occurrence: 1}}
		fixture := setupProvisionalClaimFixture(factory, drill.hook, "fault")
		drill.armed = true
		_, err := fixture.repository.ClaimAndSubmitDraft(ctx, fixture.command, fixture.now)
		violations := drill.check("claim", err)
		if !drill.committed() {
			violations = append(violations, checkFailedClaimUnchanged(ctx, fixture, point)...)
		}
		retry, err := fixture.repository.ClaimAndSubmitDraft(ctx, fixture.command, fixture.now.Add(time.Minute))
		if err != nil || retry.CompetitionID == "" || retry.Replayed != drill.committed() {
			violations = append(violations, fmt.Errorf("fault %q retry = %+v, %v", point, retry, err))
		}
		primary, err := fixture.repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(fixture.target), "chess-raiders", fixture.now.Add(2*time.Minute))
		if err != nil || primary.ID != fixture.targetPrimary {
			violations = append(violations, fmt.Errorf("fault %q changed target primary = %+v, %v", point, primary, err))
		}
		return violations
	}
}

func checkProvisionalOperationParity(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	fixture := setupProvisionalClaimFixture(factory, nil, "base")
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
		competios.DraftCreationActionStartOrResume,
		"provisional-source-start-base",
	)
	if err != nil ||
		creation.Action != competios.DraftCreationActionStartOrResume ||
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
		competios.ProvisionalDraftAbandonCommand{
			CommandID:                "provisional-other-abandon-base",
			Principal:                fixture.otherContext,
			Target:                   fixture.otherDraftID,
			ExpectedAggregateVersion: 1,
		},
		fixture.now,
	)
	if err != nil || abandoned.State != competios.DraftStateAbandoned {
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
		abandonResult.Snapshot.State != competios.DraftStateAbandoned {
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
		sourceDraft.State != competios.DraftStateActive ||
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
	); !errors.Is(targetErr, competios.ErrDraftNotFound) {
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
	if competition, competitionErr := fixture.repository.Get(
		ctx,
		competios.DraftCompetitionID(fixture.sourceDraftID),
	); !errors.Is(competitionErr, competios.ErrCompetitionNotFound) {
		violations = append(violations, fmt.Errorf(
			"fault %q created competition before retry = %+v, %v",
			point,
			competition,
			competitionErr,
		))
	}
	if result, resultErr := fixture.repository.GetDraftMutationResult(
		ctx,
		authenticatedDraftPrincipal(fixture.target),
		fixture.sourceDraftID,
		fixture.command.CommandID,
	); !errors.Is(resultErr, competios.ErrDraftNotFound) {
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
	fixture := setupProvisionalClaimFixture(factory, nil, "direct-submit-fence")
	before := must(fixture.repository.GetProvisionalDraft(
		ctx,
		fixture.source,
		fixture.sourceDraftID,
		fixture.now.Add(-time.Nanosecond),
	))
	submit := func(principal competios.DraftPrincipal, now time.Time, suffix string) error {
		_, err := fixture.repository.SubmitDraft(ctx, competios.DraftSubmitCommand{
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
		principal competios.DraftPrincipal
		now       time.Time
	}{
		{name: "owner-active", principal: apparentSource, now: fixture.now},
		{name: "other-context", principal: wrongContext, now: fixture.now},
		{name: "owner-at-expiry", principal: apparentSource, now: before.ExpiresAt},
	} {
		if err := submit(attempt.principal, attempt.now, attempt.name); !errors.Is(err, competios.ErrDraftNotFound) {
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
		after.State != competios.DraftStateActive ||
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
		repository := newProvisionalDraftRepository(factory, nil)
		now := time.Date(2026, time.July, 29, 12, 15, 0, 0, time.UTC)
		source := competios.DraftOwner{
			Kind:    competios.DraftOwnerProvisional,
			Subject: "provisional-space-submit-owner-" + attempt.name,
			SpaceID: competios.SpaceID("provisional-intended-space-" + attempt.name),
		}
		draftID := competios.DraftID("provisional-space-submit-" + attempt.name)
		started := must(startOwnedDraft(repository, source, "provisional-space-start-"+attempt.name, draftID, now))
		before := must(repository.GetProvisionalDraft(ctx, source, draftID, now))
		submitAt := now.Add(time.Minute)
		if attempt.atExpiry {
			submitAt = before.ExpiresAt
		}
		legacyPrincipal := competios.DraftPrincipal{
			Subject: source.Subject,
			SpaceID: source.SpaceID,
		}
		if _, err := repository.SubmitDraft(ctx, competios.DraftSubmitCommand{
			CommandID:                "provisional-space-direct-submit-" + attempt.name,
			Principal:                legacyPrincipal,
			Target:                   draftID,
			ExpectedAggregateVersion: started.AggregateVersion,
		}, submitAt); !errors.Is(err, competios.ErrDraftNotFound) {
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
			after.State != competios.DraftStateActive ||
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
	repository := newProvisionalDraftRepository(factory, nil)
	now := time.Date(2026, time.July, 29, 12, 30, 0, 0, time.UTC)
	source := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "provisional-slotless-owner",
		ContextRef: "provisional-slotless-context",
	}
	target := competios.DraftOwner{
		Subject: "authenticated-slotless-owner",
		SpaceID: "authenticated-slotless-space",
	}
	draftID := competios.DraftID("provisional-slotless-additional")
	created := must(repository.CreateAdditionalProvisionalDraft(ctx, competios.ProvisionalCreateAdditionalDraftCommand{
		CommandID: "provisional-slotless-add",
		Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
	}, now))
	if _, err := repository.ClaimAndSubmitDraft(ctx, competios.DraftClaimAndSubmitCommand{
		CommandID: "provisional-slotless-claim",
		Source:    source, Target: target, DraftID: draftID,
		ExpectedAggregateVersion: created.AggregateVersion,
	}, now.Add(time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
		return []error{fmt.Errorf("slotless provisional claim = %v", err)}
	}
	if draft, err := repository.GetProvisionalDraft(ctx, source, draftID, now.Add(2*time.Minute)); err != nil ||
		draft.State != competios.DraftStateActive || draft.OwnershipClaim != nil {
		return []error{fmt.Errorf("slotless claim mutated source draft = %+v, %v", draft, err)}
	}
	return nil
}

func checkProvisionalClaimWithoutTargetPrimary(factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	repository := newProvisionalDraftRepository(factory, nil)
	now := time.Date(2026, time.July, 29, 12, 45, 0, 0, time.UTC)
	source := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "provisional-no-target-primary",
		ContextRef: "provisional-no-target-primary-context",
	}
	target := competios.DraftOwner{
		Subject: "authenticated-no-primary-owner",
		SpaceID: "authenticated-no-primary-space",
	}
	sourceDraftID := competios.DraftID("provisional-no-target-primary-draft")
	started := must(repository.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "provisional-no-target-primary-start",
		Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: sourceDraftID,
	}, now))
	must(repository.ClaimAndSubmitDraft(ctx, competios.DraftClaimAndSubmitCommand{
		CommandID: "provisional-no-target-primary-claim",
		Source:    source, Target: target, DraftID: sourceDraftID,
		ExpectedAggregateVersion: started.AggregateVersion,
	}, now.Add(time.Minute)))
	if primary, err := repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(target), "chess-raiders", now.Add(2*time.Minute)); !errors.Is(err, competios.ErrDraftNotFound) {
		return []error{fmt.Errorf("submitted claim became target primary = %+v, %v", primary, err)}
	}
	nextDraftID := competios.DraftID("authenticated-after-slotless-claim")
	next, err := repository.StartOrResumeDraft(ctx, competios.StartOrResumeDraftCommand{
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
	return checkProvisionalClaimBetweenPages(24)(factory)
}

// checkProvisionalClaimBetweenPages claims a draft from an owner whose index
// spills over a page of pageSize into one whose page it fills.
func checkProvisionalClaimBetweenPages(pageSize int) func(DraftRepositoryFactory) []error {
	return func(factory DraftRepositoryFactory) []error {
		return checkProvisionalClaimPages(pageSize, factory)
	}
}

func checkProvisionalClaimPages(pageSize int, factory DraftRepositoryFactory) []error {
	ctx := context.Background()
	repository := newProvisionalDraftRepository(factory, nil)
	now := time.Date(2026, time.July, 29, 13, 0, 0, 0, time.UTC)
	source := competios.DraftOwner{
		Kind:       competios.DraftOwnerProvisional,
		Subject:    "provisional-page-owner",
		ContextRef: "provisional-page-context",
	}
	target := competios.DraftOwner{Subject: "target-page-owner", SpaceID: "target-page-space"}
	sourcePrimary := competios.DraftID("provisional-page-primary")
	must(startOwnedDraft(repository, source, "provisional-page-start", sourcePrimary, now))
	var movedDraftID competios.DraftID
	for index := range pageSize {
		draftID := competios.DraftID(fmt.Sprintf("provisional-page-additional-%02d", index))
		movedDraftID = draftID
		must(repository.CreateAdditionalProvisionalDraft(ctx, competios.ProvisionalCreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("provisional-page-add-%02d", index),
			Principal: source, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: draftID,
		}, now.Add(time.Duration(index+1)*time.Second)))
	}
	targetPrimary := competios.DraftID("target-page-primary")
	must(startOwnedDraft(repository, target, "target-page-start", targetPrimary, now))
	for index := range pageSize - 1 {
		must(repository.CreateAdditionalDraft(ctx, competios.CreateAdditionalDraftCommand{
			CommandID: fmt.Sprintf("target-page-add-%02d", index),
			Principal: authenticatedDraftPrincipal(target), GameID: "chess-raiders", RulesetVersion: "v1",
			DraftID: competios.DraftID(fmt.Sprintf("target-page-additional-%02d", index)),
		}, now.Add(time.Duration(index+1)*time.Second)))
	}
	must(repository.ClaimAndSubmitDraft(ctx, competios.DraftClaimAndSubmitCommand{
		CommandID: "claim-page-boundary",
		Source:    source, Target: target, DraftID: sourcePrimary,
		ExpectedAggregateVersion: 1,
	}, now.Add(time.Minute)))
	var violations []error
	sourceDrafts, err := repository.ListProvisionalDrafts(ctx, source, now.Add(2*time.Minute))
	if err != nil || len(sourceDrafts) != pageSize {
		violations = append(violations, fmt.Errorf("source page compaction list = %d, %v", len(sourceDrafts), err))
	}
	if moved, err := repository.GetProvisionalDraft(ctx, source, movedDraftID, now.Add(2*time.Minute)); err != nil || moved.ID != movedDraftID {
		violations = append(violations, fmt.Errorf("moved source-page draft = %+v, %v", moved, err))
	}
	targetDrafts, err := repository.ListDrafts(ctx, authenticatedDraftPrincipal(target), now.Add(2*time.Minute))
	if err != nil || len(targetDrafts) != pageSize+1 {
		violations = append(violations, fmt.Errorf("target page expansion list = %d, %v", len(targetDrafts), err))
	}
	primary, err := repository.GetPrimaryDraft(ctx, authenticatedDraftPrincipal(target), "chess-raiders", now.Add(2*time.Minute))
	if err != nil || primary.ID != targetPrimary {
		violations = append(violations, fmt.Errorf("page-boundary target primary = %+v, %v", primary, err))
	}
	return violations
}
