package matchups_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupscontract"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

type draftApplicationAuthority struct {
	principal matchups.DraftPrincipal
	err       error
	calls     int
}

func (a *draftApplicationAuthority) ResolveDraftPrincipal(
	_ context.Context,
	_ matchupscontract.CallerContext,
) (matchups.DraftPrincipal, error) {
	a.calls++
	if a.err != nil {
		return matchups.DraftPrincipal{}, a.err
	}
	return a.principal, nil
}

type draftApplicationRulesets struct {
	approvedCalls   int
	revalidateCalls int
	version         string
	err             error
}

func (r *draftApplicationRulesets) ApprovedChessRaiders(context.Context) (matchups.ApprovedDraftRuleset, error) {
	r.approvedCalls++
	if r.err != nil {
		return matchups.ApprovedDraftRuleset{}, r.err
	}
	return matchups.ApprovedDraftRuleset{Version: r.version, DisplayName: "Current Chess Raiders"}, nil
}

func (r *draftApplicationRulesets) RevalidatePinnedChessRaiders(_ context.Context, version string) error {
	r.revalidateCalls++
	if r.err != nil || version != r.version {
		if r.err != nil {
			return r.err
		}
		return errors.New("unapproved ruleset")
	}
	return nil
}

type trackingDraftRepository struct {
	matchups.DraftRepository
	calls int
}

func (r *trackingDraftRepository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	r.calls++
	return r.DraftRepository.StartOrResumeDraft(ctx, command, now)
}

func (r *trackingDraftRepository) GetDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) (*matchups.Draft, error) {
	r.calls++
	return r.DraftRepository.GetDraft(ctx, principal, id, now)
}

func (r *trackingDraftRepository) ListDrafts(ctx context.Context, principal matchups.DraftPrincipal, now time.Time) ([]*matchups.Draft, error) {
	r.calls++
	return r.DraftRepository.ListDrafts(ctx, principal, now)
}

func (r *trackingDraftRepository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.calls++
	return r.DraftRepository.UpdateDraft(ctx, command, now)
}

func (r *trackingDraftRepository) AbandonDraft(ctx context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.calls++
	return r.DraftRepository.AbandonDraft(ctx, command, now)
}

func (r *trackingDraftRepository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	r.calls++
	return r.DraftRepository.SubmitDraft(ctx, command, now)
}

func newDraftApplication(t *testing.T) (*matchups.DraftApplicationService, *memoryrepo.Repository, *trackingDraftRepository, *draftApplicationAuthority, *draftApplicationRulesets, *time.Time) {
	t.Helper()
	repository := memoryrepo.New()
	tracking := &trackingDraftRepository{DraftRepository: repository}
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(tracking, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, tracking, authority, rulesets, &now
}

func authenticatedCaller() matchupscontract.CallerContext {
	return matchupscontract.CallerContext{
		Principal: matchupscontract.NewAuthenticatedPrincipal("actor-1"),
		SpaceID:   "space-1",
	}
}

func startDraft(t *testing.T, service *matchups.DraftApplicationService, commandID string) matchupscontract.DraftOutcome {
	t.Helper()
	result, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: matchupscontract.CommandID(commandID)},
		GameID:   "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDraftApplicationAuthorizesBeforeReplayConflictAndAuthorityLoss(t *testing.T) {
	service, _, tracking, authority, _, _ := newDraftApplication(t)
	started := startDraft(t, service, "start-1")
	if authority.calls == 0 || tracking.calls == 0 {
		t.Fatal("start did not call authority and repository")
	}

	authority.err = errors.New("access revoked")
	before := tracking.calls
	_, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "start-1"},
		GameID:   "chess-raiders",
	})
	if !errors.Is(err, matchupscontract.ErrNotFound) || tracking.calls != before {
		t.Fatalf("replay after authority loss = %v, repository calls %d -> %d", err, before, tracking.calls)
	}

	authority.err = nil
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "update-conflict", ExpectedAggregateVersion: started.Draft.AggregateVersion},
		DraftID:  started.Draft.DraftID,
		Patch:    matchupscontract.DraftPatch{Title: stringPtr("first")},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "update-conflict", ExpectedAggregateVersion: "v2"},
		DraftID:  started.Draft.DraftID,
		Patch:    matchupscontract.DraftPatch{Title: stringPtr("conflicting")},
	})
	if !errors.Is(err, matchupscontract.ErrCommandConflict) {
		t.Fatalf("conflict mapping = %v", err)
	}
	authority.err = errors.New("access revoked")
	before = tracking.calls
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "update-conflict", ExpectedAggregateVersion: "v2"},
		DraftID:  started.Draft.DraftID,
		Patch:    matchupscontract.DraftPatch{Title: stringPtr("conflicting")},
	})
	if !errors.Is(err, matchupscontract.ErrNotFound) || tracking.calls != before {
		t.Fatalf("conflict after authority loss = %v, repository calls %d -> %d", err, before, tracking.calls)
	}
}

func TestDraftApplicationRejectsProvisionalAndAnonymousBeforeRepository(t *testing.T) {
	service, _, tracking, authority, _, _ := newDraftApplication(t)
	for _, caller := range []matchupscontract.CallerContext{
		{Principal: matchupscontract.NewProvisionalTelegramPrincipal("bot-1", "telegram-user-1"), SpaceID: "space-1"},
		{Principal: matchupscontract.NewAnonymousPrincipal()},
	} {
		before := tracking.calls
		_, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
			Caller: caller, Metadata: matchupscontract.CommandMetadata{CommandID: "start-1"}, GameID: "chess-raiders",
		})
		if !errors.Is(err, matchupscontract.ErrNotFound) || tracking.calls != before {
			t.Fatalf("caller %#v result = %v, repository calls %d -> %d", caller.Principal, err, before, tracking.calls)
		}
	}
	if authority.calls != 2 {
		t.Fatalf("all caller principals must be resolved, got %d authority calls", authority.calls)
	}
}

func TestDraftApplicationCrossSurfaceDeterminismAndStaleMapping(t *testing.T) {
	service, _, _, _, rulesets, _ := newDraftApplication(t)
	telegram := startDraft(t, service, "start-1")
	miniApp, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "start-2"},
		GameID:   "chess-raiders",
	})
	if err != nil || miniApp.Replayed || miniApp.Draft.DraftID != telegram.Draft.DraftID {
		t.Fatalf("second command resume = %+v, %v", miniApp, err)
	}
	rulesets.version = "ruleset-2"
	replayedMiniApp, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "start-2"},
		GameID:   "chess-raiders",
	})
	if err != nil || !replayedMiniApp.Replayed || replayedMiniApp.Draft.DraftID != telegram.Draft.DraftID {
		t.Fatalf("second command retry after provider rotation = %+v, %v", replayedMiniApp, err)
	}
	if rulesets.approvedCalls != 1 {
		t.Fatalf("active primary pin should avoid provider re-resolution, approved calls = %d", rulesets.approvedCalls)
	}
	listed, err := service.ListDrafts(context.Background(), matchupscontract.ListDraftsRequest{Caller: authenticatedCaller(), GameID: "chess-raiders"})
	if err != nil || len(listed.Drafts) != 1 || listed.PrimaryDraftID != telegram.Draft.DraftID {
		t.Fatalf("authorised list = %+v, %v", listed, err)
	}

	updated, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID: "update-1", ExpectedAggregateVersion: telegram.Draft.AggregateVersion,
		},
		DraftID: telegram.Draft.DraftID,
		Patch:   matchupscontract.DraftPatch{Title: stringPtr("Mini App title")},
	})
	if err != nil || updated.Draft.AggregateVersion != "v2" || updated.Draft.ContentRevision != "r2" {
		t.Fatalf("update = %+v, %v", updated, err)
	}

	reloaded, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{Caller: authenticatedCaller(), DraftID: telegram.Draft.DraftID})
	if err != nil || reloaded.Content.Title != "Mini App title" || reloaded.AggregateVersion != updated.Draft.AggregateVersion {
		t.Fatalf("cross-surface reload = %+v, %v", reloaded, err)
	}
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "update-stale", ExpectedAggregateVersion: "v1"},
		DraftID:  telegram.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: stringPtr("stale")},
	})
	if !errors.Is(err, matchupscontract.ErrStaleVersion) {
		t.Fatalf("stale update = %v", err)
	}
	for _, version := range []matchupscontract.AggregateVersion{"v01", "r2", "v0", "v-1"} {
		_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: matchupscontract.CommandID("bad-" + string(version)), ExpectedAggregateVersion: version},
			DraftID: telegram.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: stringPtr("bad")},
		})
		if err == nil {
			t.Fatalf("accepted malformed aggregate version %q", version)
		}
	}
}

func TestDraftApplicationCapabilitiesPatchesAndRedactedProjection(t *testing.T) {
	service, _, _, _, _, _ := newDraftApplication(t)
	capabilities, err := service.GetCapabilities(context.Background(), matchupscontract.CapabilitiesRequest{Caller: authenticatedCaller()})
	if err != nil || len(capabilities.EconomicModes) != 1 || capabilities.EconomicModes[0].Mode != matchupscontract.EconomicModeFree || len(capabilities.GatedCapabilities) != 0 || len(capabilities.Formats) != 2 {
		t.Fatalf("capabilities = %+v, %v", capabilities, err)
	}
	started := startDraft(t, service, "start-1")
	mode := matchupscontract.EconomicModeGoldCommitment
	futureGame := matchupscontract.GameID("other-game")
	futureFormat := matchupscontract.FormatSelection{TemplateID: matchupscontract.FormatTemplatePreferans9}
	for commandID, patch := range map[string]matchupscontract.DraftPatch{
		"gold":   {EconomicMode: &mode},
		"game":   {GameID: &futureGame},
		"format": {Format: &futureFormat},
	} {
		_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: matchupscontract.CommandID(commandID), ExpectedAggregateVersion: "v1"}, DraftID: started.Draft.DraftID,
			Patch: patch,
		})
		if !errors.Is(err, matchupscontract.ErrInvalidTransition) {
			t.Fatalf("future %s patch = %v", commandID, err)
		}
	}
	if string(started.Draft.ContentRevision) == string(started.Draft.AggregateVersion) {
		t.Fatal("test fixture should prove revision has a distinct opaque type")
	}
	projectionType := reflect.TypeOf(matchupscontract.DraftProjection{})
	for _, forbidden := range []string{"Genesis", "Receipt", "Authority", "Storage", "OwnerSubject"} {
		if _, exists := projectionType.FieldByName(forbidden); exists {
			t.Fatalf("owner projection leaks %s", forbidden)
		}
	}
	if len(started.Draft.AvailableActions) != 3 || started.Draft.Content.ParticipantKind != matchupscontract.ParticipantTeam || started.Draft.Capacity != 4 {
		t.Fatalf("owner projection = %+v", started.Draft)
	}
}

func TestDraftApplicationExpiryAndAtomicSubmitReplay(t *testing.T) {
	service, repository, _, _, rulesets, now := newDraftApplication(t)
	started := startDraft(t, service, "start-1")
	*now = now.Add(30*24*time.Hour + time.Nanosecond)
	_, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "late-update", ExpectedAggregateVersion: "v1"},
		DraftID: started.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: stringPtr("late")},
	})
	if !errors.Is(err, matchupscontract.ErrDraftExpired) {
		t.Fatalf("expired mutation = %v", err)
	}
	expired, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{Caller: authenticatedCaller(), DraftID: started.Draft.DraftID})
	if err != nil || expired.State != matchupscontract.DraftExpired || expired.AggregateVersion != "v2" || len(expired.AvailableActions) != 0 {
		t.Fatalf("expired projection = %+v, %v", expired, err)
	}

	*now = time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	active := startDraft(t, service, "start-2")
	command := matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "submit-1", ExpectedAggregateVersion: active.Draft.AggregateVersion}, DraftID: active.Draft.DraftID,
	}
	first, err := service.SubmitDraft(context.Background(), command)
	if err != nil || first.Replayed || first.Draft.State != matchupscontract.DraftSubmitted || first.Competition.CompetitionID == "" || first.Competition.State != matchupscontract.CompetitionEnrolling {
		t.Fatalf("atomic submit = %+v, %v", first, err)
	}
	if _, err := repository.Get(context.Background(), matchups.CompetitionID(first.Competition.CompetitionID)); err != nil {
		t.Fatalf("committed competition is missing: %v", err)
	}
	replay, err := service.SubmitDraft(context.Background(), command)
	if err != nil || !replay.Replayed || replay.Competition.CompetitionID != first.Competition.CompetitionID || rulesets.revalidateCalls != 2 {
		t.Fatalf("submit replay = %+v, %v; revalidations=%d", replay, err, rulesets.revalidateCalls)
	}
}

func stringPtr(value string) *string { return &value }

func TestDraftApplicationCapturesOneTimePerRequest(t *testing.T) {
	repository := memoryrepo.New()
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	base := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	clockCalls := 0
	service, err := matchups.NewDraftApplicationService(repository, repository, authority, rulesets, func() time.Time {
		clockCalls++
		return base.Add(time.Duration(clockCalls) * time.Nanosecond)
	})
	if err != nil {
		t.Fatal(err)
	}
	started := startDraft(t, service, "start-1")
	if clockCalls != 1 {
		t.Fatalf("start clock calls = %d, want 1", clockCalls)
	}
	_, err = service.SubmitDraft(context.Background(), matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "submit-1",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if clockCalls != 2 {
		t.Fatalf("submit clock calls = %d, want 2", clockCalls)
	}
}
