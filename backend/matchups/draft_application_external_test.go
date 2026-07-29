package matchups_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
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

type provisionalDraftApplicationAuthority struct {
	authenticated    matchups.DraftPrincipal
	provisional      matchups.DraftOwner
	claimSource      matchups.DraftOwner
	authCalls        int
	provisionalCalls int
	claimCalls       int
}

func (a *provisionalDraftApplicationAuthority) ResolveDraftPrincipal(
	_ context.Context,
	_ matchupscontract.CallerContext,
) (matchups.DraftPrincipal, error) {
	a.authCalls++
	return a.authenticated, nil
}

func (a *provisionalDraftApplicationAuthority) ResolveProvisionalDraftPrincipal(
	_ context.Context,
	_ matchupscontract.CallerContext,
) (matchups.DraftOwner, error) {
	a.provisionalCalls++
	return a.provisional, nil
}

func (a *provisionalDraftApplicationAuthority) ResolveProvisionalDraftClaimSource(
	_ context.Context,
	_ matchupscontract.DraftID,
) (matchups.DraftOwner, error) {
	a.claimCalls++
	return a.claimSource, nil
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
	matchups.MultiDraftRepository
	calls     int
	getCalls  int
	listCalls int
	pinCalls  int
}

type laterCompetitionProjectionRepository struct {
	matchups.Repository
	gets int
}

type laterDraftProjectionRepository struct {
	matchups.DraftRepository
	alterGets bool
	gets      int
}

// snapshotlessStartReceiptRepository exposes only the M1 repository surface,
// modelling an adapter written before the additive command-result reader.
// The application must reconstruct the pinned projection from aggregate
// history without depending on an M2 response snapshot.
type snapshotlessStartReceiptRepository struct {
	matchups.MultiDraftRepository
}

// snapshotlessSubmitReceiptRepository likewise models an M1-only adapter.
type snapshotlessSubmitReceiptRepository struct {
	matchups.DraftRepository
}

func (r *laterCompetitionProjectionRepository) Get(ctx context.Context, id matchups.CompetitionID) (*matchups.Competition, error) {
	r.gets++
	competition, err := r.Repository.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	competition.Name = "later competition title"
	return competition, nil
}

func (r *laterDraftProjectionRepository) GetDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) (*matchups.Draft, error) {
	r.gets++
	draft, err := r.DraftRepository.GetDraft(ctx, principal, id, now)
	if err != nil || !r.alterGets {
		return draft, err
	}
	draft, err = matchups.CloneDraft(draft)
	if err != nil {
		return nil, err
	}
	draft.Content.Title = "later draft title"
	draft.AggregateVersion++
	draft.ContentRevision++
	return draft, nil
}

func (r *laterDraftProjectionRepository) GetDraftCreationReceipt(ctx context.Context, principal matchups.DraftPrincipal, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	reader, ok := r.DraftRepository.(matchups.DraftCommandResultReader)
	if !ok {
		return matchups.DraftCreationReceipt{}, matchups.ErrPortNotConfigured
	}
	return reader.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
}

func (r *laterDraftProjectionRepository) GetDraftMutationResult(ctx context.Context, principal matchups.DraftPrincipal, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	reader, ok := r.DraftRepository.(matchups.DraftCommandResultReader)
	if !ok {
		return matchups.DraftMutationResult{}, matchups.ErrPortNotConfigured
	}
	return reader.GetDraftMutationResult(ctx, principal, draftID, commandID)
}

func (r *trackingDraftRepository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	r.calls++
	return r.MultiDraftRepository.StartOrResumeDraft(ctx, command, now)
}

func (r *trackingDraftRepository) GetDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) (*matchups.Draft, error) {
	r.calls++
	r.getCalls++
	return r.MultiDraftRepository.GetDraft(ctx, principal, id, now)
}

func (r *trackingDraftRepository) ListDrafts(ctx context.Context, principal matchups.DraftPrincipal, now time.Time) ([]*matchups.Draft, error) {
	r.calls++
	r.listCalls++
	return r.MultiDraftRepository.ListDrafts(ctx, principal, now)
}

func (r *trackingDraftRepository) GetDraftRulesetPin(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID) (string, error) {
	r.calls++
	r.pinCalls++
	return r.MultiDraftRepository.GetDraftRulesetPin(ctx, principal, id)
}

func (r *trackingDraftRepository) GetDraftCreationReceipt(ctx context.Context, principal matchups.DraftPrincipal, gameID string, action matchups.DraftCreationAction, commandID string) (matchups.DraftCreationReceipt, error) {
	r.calls++
	reader, ok := r.MultiDraftRepository.(matchups.DraftCommandResultReader)
	if !ok {
		return matchups.DraftCreationReceipt{}, matchups.ErrPortNotConfigured
	}
	return reader.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
}

func (r *trackingDraftRepository) GetDraftMutationResult(ctx context.Context, principal matchups.DraftPrincipal, draftID matchups.DraftID, commandID string) (matchups.DraftMutationResult, error) {
	r.calls++
	reader, ok := r.MultiDraftRepository.(matchups.DraftCommandResultReader)
	if !ok {
		return matchups.DraftMutationResult{}, matchups.ErrPortNotConfigured
	}
	return reader.GetDraftMutationResult(ctx, principal, draftID, commandID)
}

func (r *trackingDraftRepository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.calls++
	return r.MultiDraftRepository.UpdateDraft(ctx, command, now)
}

func (r *trackingDraftRepository) AbandonDraft(ctx context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	r.calls++
	return r.MultiDraftRepository.AbandonDraft(ctx, command, now)
}

func (r *trackingDraftRepository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (matchups.DraftSubmissionOutcome, error) {
	r.calls++
	return r.MultiDraftRepository.SubmitDraft(ctx, command, now)
}

func newDraftApplication(t *testing.T) (*matchups.DraftApplicationService, *memoryrepo.Repository, *trackingDraftRepository, *draftApplicationAuthority, *draftApplicationRulesets, *time.Time) {
	t.Helper()
	repository := memoryrepo.New()
	tracking := &trackingDraftRepository{MultiDraftRepository: repository}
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
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "stale-before-loss", ExpectedAggregateVersion: "v1"},
		DraftID:  started.Draft.DraftID,
		Patch:    matchupscontract.DraftPatch{Title: stringPtr("stale")},
	})
	var staleVersion *matchupscontract.StaleVersionError
	if !errors.Is(err, matchupscontract.ErrStaleVersion) || !errors.As(err, &staleVersion) || staleVersion.CurrentAggregateVersion != "v2" {
		t.Fatalf("typed stale mapping = %v, details = %+v", err, staleVersion)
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
	_, err = service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{CommandID: "stale-after-loss", ExpectedAggregateVersion: "v1"},
		DraftID:  started.Draft.DraftID,
		Patch:    matchupscontract.DraftPatch{Title: stringPtr("stale")},
	})
	if !errors.Is(err, matchupscontract.ErrNotFound) || errors.As(err, &staleVersion) || tracking.calls != before {
		t.Fatalf("stale after authority loss leaked version: %v, details = %+v, repository calls %d -> %d", err, staleVersion, before, tracking.calls)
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

func TestDraftApplicationProvisionalWizardClaimsWithoutReplacingAuthenticatedPrimary(t *testing.T) {
	repository := memoryrepo.New()
	source := matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "opaque-telegram-owner",
		ContextRef: "opaque-chat-context",
	}
	target := matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}
	authority := &provisionalDraftApplicationAuthority{
		authenticated: target,
		provisional:   source,
		claimSource:   source,
	}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(repository, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	provisionalCaller := matchupscontract.CallerContext{
		Principal: matchupscontract.NewProvisionalTelegramPrincipal("opaque-bot-profile", "opaque-telegram-user"),
	}
	started, err := service.StartOrResumeDraft(context.Background(), matchupscontract.StartOrResumeDraftCommand{
		Caller:   provisionalCaller,
		Metadata: matchupscontract.CommandMetadata{CommandID: "provisional-app-start"},
		GameID:   "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	if started.Draft.OwnerKind != matchupscontract.PrincipalProvisional ||
		started.Draft.OwningSpaceID != "" ||
		!reflect.DeepEqual(started.Draft.AvailableActions, []matchupscontract.DraftAction{
			matchupscontract.DraftActionEdit,
			matchupscontract.DraftActionAbandon,
		}) {
		t.Fatalf("provisional projection = %#v", started.Draft)
	}
	updated, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: provisionalCaller,
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "provisional-app-update",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
		Patch:   matchupscontract.DraftPatch{Title: stringPtr("Telegram to Mini App Cup")},
	})
	if err != nil {
		t.Fatal(err)
	}
	primary := startDraft(t, service, "authenticated-app-primary")
	authority.claimSource = matchups.DraftOwner{
		Kind:       matchups.DraftOwnerProvisional,
		Subject:    "different-opaque-owner",
		ContextRef: source.ContextRef,
	}
	if _, err := service.ClaimAndSubmitDraft(context.Background(), matchupscontract.ClaimAndSubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "provisional-app-wrong-proof",
			ExpectedAggregateVersion: updated.Draft.AggregateVersion,
		},
		DraftID: updated.Draft.DraftID,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("draft ID without source proof = %v", err)
	}
	authority.claimSource = source
	claimed, err := service.ClaimAndSubmitDraft(context.Background(), matchupscontract.ClaimAndSubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "provisional-app-claim",
			ExpectedAggregateVersion: updated.Draft.AggregateVersion,
		},
		DraftID: updated.Draft.DraftID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Replayed || claimed.Draft.OwnerKind != matchupscontract.PrincipalAuthenticated ||
		claimed.Draft.OwningSpaceID != matchupscontract.SpaceID(target.SpaceID) {
		t.Fatalf("claimed projection = %#v", claimed)
	}
	competition, err := repository.Get(context.Background(), matchups.CompetitionID(claimed.Competition.CompetitionID))
	if err != nil || competition.OwnerSpaceID != target.SpaceID {
		t.Fatalf("claimed competition owner = %#v, %v", competition, err)
	}
	listed, err := service.ListDrafts(context.Background(), matchupscontract.ListDraftsRequest{
		Caller: authenticatedCaller(),
		GameID: "chess-raiders",
	})
	if err != nil || listed.PrimaryDraftID != primary.Draft.DraftID || len(listed.Drafts) != 2 {
		t.Fatalf("authenticated drafts after claim = %#v, %v", listed, err)
	}
	if _, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{
		Caller:  provisionalCaller,
		DraftID: claimed.Draft.DraftID,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("provisional source retained claimed draft: %v", err)
	}
	if _, err := service.SubmitDraft(context.Background(), matchupscontract.SubmitDraftCommand{
		Caller: provisionalCaller,
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "provisional-direct-submit",
			ExpectedAggregateVersion: updated.Draft.AggregateVersion,
		},
		DraftID: updated.Draft.DraftID,
	}); !errors.Is(err, matchupscontract.ErrNotFound) {
		t.Fatalf("provisional direct submit = %v", err)
	}
	rulesets.err = errors.New("provider unavailable")
	replayed, err := service.ClaimAndSubmitDraft(context.Background(), matchupscontract.ClaimAndSubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "provisional-app-claim",
			ExpectedAggregateVersion: updated.Draft.AggregateVersion,
		},
		DraftID: updated.Draft.DraftID,
	})
	if err != nil || !replayed.Replayed || replayed.Competition.CompetitionID != claimed.Competition.CompetitionID {
		t.Fatalf("claim replay during provider outage = %#v, %v", replayed, err)
	}
	if authority.provisionalCalls < 3 || authority.claimCalls != 3 || authority.authCalls < 4 {
		t.Fatalf("authority calls = auth:%d provisional:%d claim:%d", authority.authCalls, authority.provisionalCalls, authority.claimCalls)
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
	var staleVersion *matchupscontract.StaleVersionError
	if !errors.Is(err, matchupscontract.ErrStaleVersion) || !errors.As(err, &staleVersion) || staleVersion.CurrentAggregateVersion != "v2" {
		t.Fatalf("stale update = %v, details = %+v", err, staleVersion)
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

func TestDraftApplicationAdditionalDraftAndPrimaryProjection(t *testing.T) {
	service, _, _, _, _, _ := newDraftApplication(t)
	primary := startDraft(t, service, "m2-primary")
	additional, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m2-additional"}, GameID: "chess-raiders",
	})
	if err != nil || additional.Replayed || additional.Draft.DraftID == primary.Draft.DraftID {
		t.Fatalf("create additional = %+v, %v", additional, err)
	}
	listed, err := service.ListDrafts(context.Background(), matchupscontract.ListDraftsRequest{Caller: authenticatedCaller(), GameID: "chess-raiders"})
	if err != nil || listed.PrimaryDraftID != primary.Draft.DraftID || len(listed.Drafts) != 2 {
		t.Fatalf("list before switch = %+v, %v", listed, err)
	}
	for _, draft := range listed.Drafts {
		hasMakePrimary := false
		for _, action := range draft.AvailableActions {
			hasMakePrimary = hasMakePrimary || action == matchupscontract.DraftActionMakePrimary
		}
		if (draft.DraftID == primary.Draft.DraftID && hasMakePrimary) || (draft.DraftID == additional.Draft.DraftID && !hasMakePrimary) {
			t.Fatalf("list action for %s = %v", draft.DraftID, draft.AvailableActions)
		}
	}
	switched, err := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m2-make-primary", ExpectedAggregateVersion: additional.Draft.AggregateVersion}, DraftID: additional.Draft.DraftID,
	})
	if err != nil || switched.Replayed || switched.Draft.AggregateVersion != "v2" {
		t.Fatalf("switch = %+v, %v", switched, err)
	}
	replayed, err := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m2-make-primary", ExpectedAggregateVersion: additional.Draft.AggregateVersion}, DraftID: additional.Draft.DraftID,
	})
	if err != nil || !replayed.Replayed {
		t.Fatalf("switch replay = %+v, %v", replayed, err)
	}
	listed, err = service.ListDrafts(context.Background(), matchupscontract.ListDraftsRequest{Caller: authenticatedCaller(), GameID: "chess-raiders"})
	if err != nil || listed.PrimaryDraftID != additional.Draft.DraftID {
		t.Fatalf("list after switch = %+v, %v", listed, err)
	}
}

func TestDraftApplicationStartAndAdditionalReplaysDoNotListOrExpireUnrelatedDraft(t *testing.T) {
	t.Run("start", func(t *testing.T) {
		service, repository, tracking, authority, _, now := newDraftApplication(t)
		unrelated, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "start-replay-unrelated"}, GameID: "chess-raiders",
		})
		if err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Minute)
		command := matchupscontract.StartOrResumeDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "start-replay-target"}, GameID: "chess-raiders",
		}
		first, err := service.StartOrResumeDraft(context.Background(), command)
		if err != nil || first.Replayed {
			t.Fatalf("first start = %+v, %v", first, err)
		}

		*now = unrelated.Draft.ExpiresAt
		beforeGets := tracking.getCalls
		beforeLists := tracking.listCalls
		beforePins := tracking.pinCalls
		replayed, err := service.StartOrResumeDraft(context.Background(), command)
		if err != nil || !replayed.Replayed || replayed.Draft.DraftID != first.Draft.DraftID {
			t.Fatalf("start replay = %+v, %v; want replay of %+v", replayed, err, first)
		}
		if tracking.listCalls != beforeLists {
			t.Fatalf("start replay called ListDrafts: %d -> %d", beforeLists, tracking.listCalls)
		}
		if tracking.getCalls != beforeGets {
			t.Fatalf("start replay called lifecycle-projecting GetDraft: %d -> %d", beforeGets, tracking.getCalls)
		}
		if tracking.pinCalls != beforePins+1 {
			t.Fatalf("start replay ruleset pin calls = %d -> %d; want exactly one", beforePins, tracking.pinCalls)
		}

		// Reading at the instant before expiry proves the replay did not eagerly
		// expire this unrelated draft while the clock was at its boundary.
		*now = unrelated.Draft.ExpiresAt.Add(-time.Nanosecond)
		persisted, err := repository.GetDraft(context.Background(), authority.principal, matchups.DraftID(unrelated.Draft.DraftID), *now)
		if err != nil || persisted.State != matchups.DraftStateActive {
			t.Fatalf("unrelated draft after start replay = %+v, %v", persisted, err)
		}
	})

	t.Run("additional", func(t *testing.T) {
		service, repository, tracking, authority, _, now := newDraftApplication(t)
		unrelated, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "additional-replay-unrelated"}, GameID: "chess-raiders",
		})
		if err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Minute)
		command := matchupscontract.CreateAdditionalDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "additional-replay-target"}, GameID: "chess-raiders",
		}
		first, err := service.CreateAdditionalDraft(context.Background(), command)
		if err != nil || first.Replayed {
			t.Fatalf("first additional = %+v, %v", first, err)
		}

		*now = unrelated.Draft.ExpiresAt
		beforeGets := tracking.getCalls
		beforeLists := tracking.listCalls
		beforePins := tracking.pinCalls
		replayed, err := service.CreateAdditionalDraft(context.Background(), command)
		if err != nil || !replayed.Replayed || replayed.Draft.DraftID != first.Draft.DraftID {
			t.Fatalf("additional replay = %+v, %v; want replay of %+v", replayed, err, first)
		}
		if tracking.listCalls != beforeLists {
			t.Fatalf("additional replay called ListDrafts: %d -> %d", beforeLists, tracking.listCalls)
		}
		if tracking.getCalls != beforeGets {
			t.Fatalf("additional replay called lifecycle-projecting GetDraft: %d -> %d", beforeGets, tracking.getCalls)
		}
		if tracking.pinCalls != beforePins+1 {
			t.Fatalf("additional replay ruleset pin calls = %d -> %d; want exactly one", beforePins, tracking.pinCalls)
		}

		*now = unrelated.Draft.ExpiresAt.Add(-time.Nanosecond)
		persisted, err := repository.GetDraft(context.Background(), authority.principal, matchups.DraftID(unrelated.Draft.DraftID), *now)
		if err != nil || persisted.State != matchups.DraftStateActive {
			t.Fatalf("unrelated draft after additional replay = %+v, %v", persisted, err)
		}
	})
}

func TestDraftApplicationReconstructsSnapshotlessM1StartReplay(t *testing.T) {
	repository := memoryrepo.New()
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(snapshotlessStartReceiptRepository{MultiDraftRepository: repository}, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	startCommand := matchupscontract.StartOrResumeDraftCommand{Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m1-snapshotless-start"}, GameID: "chess-raiders"}
	started, err := service.StartOrResumeDraft(context.Background(), startCommand)
	if err != nil || started.Draft.AggregateVersion != "v1" {
		t.Fatalf("snapshotless start = %+v, %v", started, err)
	}
	additional, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m1-snapshotless-additional"}, GameID: "chess-raiders"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "m1-snapshotless-switch", ExpectedAggregateVersion: additional.Draft.AggregateVersion}, DraftID: additional.Draft.DraftID}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	replayed, err := service.StartOrResumeDraft(context.Background(), startCommand)
	if err != nil || !replayed.Replayed || replayed.Draft.DraftID != started.Draft.DraftID ||
		replayed.Draft.AggregateVersion != started.Draft.AggregateVersion || replayed.Draft.ContentRevision != started.Draft.ContentRevision ||
		replayed.Draft.Content.Title != started.Draft.Content.Title {
		t.Fatalf("snapshotless M1 replay = %+v, %v; want pinned %+v", replayed, err, started)
	}
}

func TestDraftApplicationAdditionalPrimaryAndMutationReplaysUseOriginalSnapshots(t *testing.T) {
	service, _, _, _, _, now := newDraftApplication(t)
	primary := startDraft(t, service, "snapshot-primary")
	additionalCommand := matchupscontract.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-additional"}, GameID: "chess-raiders",
	}
	additional, err := service.CreateAdditionalDraft(context.Background(), additionalCommand)
	if err != nil {
		t.Fatal(err)
	}
	additionalOriginal := additional.Draft
	additionalTitle := "before primary switch"
	updatedAdditional, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-additional-update", ExpectedAggregateVersion: additional.Draft.AggregateVersion},
		DraftID: additional.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: &additionalTitle},
	})
	if err != nil {
		t.Fatal(err)
	}
	replayedAdditional, err := service.CreateAdditionalDraft(context.Background(), additionalCommand)
	if err != nil || !replayedAdditional.Replayed || !reflect.DeepEqual(replayedAdditional.Draft, additionalOriginal) {
		t.Fatalf("additional replay = %+v, %v; want original %+v", replayedAdditional, err, additionalOriginal)
	}

	switchCommand := matchupscontract.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-make-primary", ExpectedAggregateVersion: updatedAdditional.Draft.AggregateVersion}, DraftID: additional.Draft.DraftID,
	}
	switched, err := service.MakePrimaryDraft(context.Background(), switchCommand)
	if err != nil {
		t.Fatal(err)
	}
	switchOriginal := switched.Draft
	afterSwitchTitle := "after primary switch"
	if _, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-after-switch-update", ExpectedAggregateVersion: switched.Draft.AggregateVersion},
		DraftID: additional.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: &afterSwitchTitle},
	}); err != nil {
		t.Fatal(err)
	}
	replayedSwitch, err := service.MakePrimaryDraft(context.Background(), switchCommand)
	if err != nil || !replayedSwitch.Replayed || !reflect.DeepEqual(replayedSwitch.Draft, switchOriginal) {
		t.Fatalf("switch replay = %+v, %v; want original %+v", replayedSwitch, err, switchOriginal)
	}

	firstTitle := "first update"
	primaryCurrent, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{Caller: authenticatedCaller(), DraftID: primary.Draft.DraftID})
	if err != nil {
		t.Fatal(err)
	}
	firstUpdate := matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-primary-update", ExpectedAggregateVersion: primaryCurrent.AggregateVersion},
		DraftID: primary.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: &firstTitle},
	}
	firstOutcome, err := service.UpdateDraft(context.Background(), firstUpdate)
	if err != nil {
		t.Fatal(err)
	}
	secondTitle := "second update"
	if _, err := service.UpdateDraft(context.Background(), matchupscontract.UpdateDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-primary-update-later", ExpectedAggregateVersion: firstOutcome.Draft.AggregateVersion},
		DraftID: primary.Draft.DraftID, Patch: matchupscontract.DraftPatch{Title: &secondTitle},
	}); err != nil {
		t.Fatal(err)
	}
	replayedUpdate, err := service.UpdateDraft(context.Background(), firstUpdate)
	if err != nil || !replayedUpdate.Replayed || !reflect.DeepEqual(replayedUpdate.Draft, firstOutcome.Draft) {
		t.Fatalf("update replay = %+v, %v; want original %+v", replayedUpdate, err, firstOutcome.Draft)
	}

	primaryBeforeAbandon, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{Caller: authenticatedCaller(), DraftID: primary.Draft.DraftID})
	if err != nil {
		t.Fatal(err)
	}
	abandonCommand := matchupscontract.AbandonDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-abandon", ExpectedAggregateVersion: primaryBeforeAbandon.AggregateVersion}, DraftID: primary.Draft.DraftID,
	}
	abandoned, err := service.AbandonDraft(context.Background(), abandonCommand)
	if err != nil {
		t.Fatal(err)
	}
	replayedAbandon, err := service.AbandonDraft(context.Background(), abandonCommand)
	if err != nil || !replayedAbandon.Replayed || !reflect.DeepEqual(replayedAbandon.Draft, abandoned.Draft) {
		t.Fatalf("abandon replay = %+v, %v; want original %+v", replayedAbandon, err, abandoned.Draft)
	}

	*now = now.Add(time.Hour)
	submittedDraft := startDraft(t, service, "snapshot-submit")
	submitCommand := matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "snapshot-submit-final", ExpectedAggregateVersion: submittedDraft.Draft.AggregateVersion}, DraftID: submittedDraft.Draft.DraftID,
	}
	submitted, err := service.SubmitDraft(context.Background(), submitCommand)
	if err != nil {
		t.Fatal(err)
	}
	replayedSubmit, err := service.SubmitDraft(context.Background(), submitCommand)
	if err != nil || !replayedSubmit.Replayed || !reflect.DeepEqual(replayedSubmit.Draft, submitted.Draft) || !reflect.DeepEqual(replayedSubmit.Competition, submitted.Competition) {
		t.Fatalf("submit replay = %+v, %v; want original %+v", replayedSubmit, err, submitted)
	}
}

func TestDraftApplicationSubmitDoesNotReloadLaterCompetitionProjection(t *testing.T) {
	repository := memoryrepo.New()
	competitionRepository := &laterCompetitionProjectionRepository{Repository: repository}
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(repository, competitionRepository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	started := startDraft(t, service, "submit-snapshot-start")
	command := matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "submit-snapshot-final", ExpectedAggregateVersion: started.Draft.AggregateVersion}, DraftID: started.Draft.DraftID,
	}
	first, err := service.SubmitDraft(context.Background(), command)
	if err != nil || first.Competition.Title != "Chess Raiders Cup" || competitionRepository.gets != 0 {
		t.Fatalf("first submit projection = %+v, %v; competition reads=%d", first, err, competitionRepository.gets)
	}
	replay, err := service.SubmitDraft(context.Background(), command)
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Competition, first.Competition) || competitionRepository.gets != 0 {
		t.Fatalf("submit replay projection = %+v, %v; competition reads=%d", replay, err, competitionRepository.gets)
	}
}

func TestDraftApplicationReconstructsSnapshotlessM1SubmitCompetitionAtVersionOne(t *testing.T) {
	repository := memoryrepo.New()
	drafts := snapshotlessSubmitReceiptRepository{DraftRepository: repository}
	competitions := &laterCompetitionProjectionRepository{Repository: repository}
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(drafts, competitions, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	started := startDraft(t, service, "m1-submit-start")
	command := matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "m1-submit-final",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
	}
	first, err := service.SubmitDraft(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if first.Competition.AggregateVersion != "v1" || first.Competition.State != matchupscontract.CompetitionEnrolling ||
		first.Competition.EnrolledCount != 0 || competitions.gets != 0 {
		t.Fatalf("snapshot-less first submit projection = %+v; competition reads=%d", first.Competition, competitions.gets)
	}

	competitionService, err := matchups.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		&fakeTeamAuthority{},
		&fakeAdjudicationAuthorizer{},
		&fakeResultAuthorizer{},
		&fakeRulesets{},
		&fakeScheduling{},
		&fakeGameLauncher{},
	)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := competitionService.Enroll(context.Background(), matchups.CompetitionID(first.Competition.CompetitionID), "m1-submit-enroll", matchups.Entry{
		ID:            "m1-submit-entry",
		ParticipantID: "m1-submit-team",
		Kind:          matchups.ParticipantKindTeam,
		Roster:        []matchups.RosterMember{{UserID: "m1-submit-captain"}},
		Acceptance: matchups.EntryAcceptance{
			ActorUserID: "m1-submit-captain",
			ActorRole:   "captain",
			EvidenceID:  "m1-submit-acceptance",
			AcceptedAt:  now,
		},
	}, now); err != nil {
		t.Fatal(err)
	}
	current, err := repository.Get(context.Background(), matchups.CompetitionID(first.Competition.CompetitionID))
	if err != nil || current.Version != 2 || len(current.Entries) != 1 {
		t.Fatalf("competition did not advance after submit: %+v, %v", current, err)
	}

	replay, err := service.SubmitDraft(context.Background(), command)
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Competition, first.Competition) ||
		replay.Competition.AggregateVersion != "v1" || replay.Competition.State != matchupscontract.CompetitionEnrolling ||
		replay.Competition.EnrolledCount != 0 || competitions.gets != 0 {
		t.Fatalf("snapshot-less submit replay = %+v, %v; want original %+v; competition reads=%d", replay, err, first, competitions.gets)
	}
}

func TestDraftApplicationAbandonReplayDoesNotReloadLaterDraftProjection(t *testing.T) {
	repository := memoryrepo.New()
	drafts := &laterDraftProjectionRepository{DraftRepository: repository}
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(drafts, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	started := startDraft(t, service, "abandon-snapshot-start")
	// Start now resolves its deterministic candidate through GetDraft; isolate
	// this test's projection assertion to the subsequent abandon operation.
	drafts.gets = 0
	command := matchupscontract.AbandonDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "abandon-snapshot-final", ExpectedAggregateVersion: started.Draft.AggregateVersion}, DraftID: started.Draft.DraftID,
	}
	first, err := service.AbandonDraft(context.Background(), command)
	if err != nil || first.Draft.AggregateVersion != "v2" || drafts.gets != 0 {
		t.Fatalf("first abandon projection = %+v, %v; draft reads=%d", first, err, drafts.gets)
	}
	drafts.alterGets = true
	replay, err := service.AbandonDraft(context.Background(), command)
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Draft, first.Draft) || drafts.gets != 0 {
		t.Fatalf("abandon replay projection = %+v, %v; draft reads=%d", replay, err, drafts.gets)
	}
}

func TestDraftApplicationAdvertisesPromotionOnlyWhenItCanCommit(t *testing.T) {
	service, _, _, _, _, now := newDraftApplication(t)
	primary := startDraft(t, service, "expiry-primary")
	*now = now.Add(time.Minute)
	additional, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "expiry-additional"}, GameID: "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	*now = primary.Draft.ExpiresAt
	listed, err := service.ListDrafts(context.Background(), matchupscontract.ListDraftsRequest{Caller: authenticatedCaller(), GameID: "chess-raiders"})
	if err != nil || listed.PrimaryDraftID != "" {
		t.Fatalf("list after primary expiry = %+v, %v", listed, err)
	}
	for _, draft := range listed.Drafts {
		if draft.DraftID != additional.Draft.DraftID {
			continue
		}
		if !containsDraftAction(draft.AvailableActions, matchupscontract.DraftActionMakePrimary) {
			t.Fatalf("active additional missing make-primary action: %+v", draft)
		}
		promoted, promoteErr := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{
			Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "expiry-promote", ExpectedAggregateVersion: draft.AggregateVersion}, DraftID: draft.DraftID,
		})
		if promoteErr != nil || promoted.Draft.DraftID != draft.DraftID {
			t.Fatalf("advertised primary promotion = %+v, %v", promoted, promoteErr)
		}
		return
	}
	t.Fatal("active additional missing from list")
}

func TestDraftApplicationMapsClosedAndExpiredPrimaryTargets(t *testing.T) {
	service, _, _, _, _, now := newDraftApplication(t)
	startDraft(t, service, "closed-target-primary")
	abandoned, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "closed-target-additional"}, GameID: "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AbandonDraft(context.Background(), matchupscontract.AbandonDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "closed-target-abandon", ExpectedAggregateVersion: abandoned.Draft.AggregateVersion}, DraftID: abandoned.Draft.DraftID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "closed-target-promote", ExpectedAggregateVersion: "v2"}, DraftID: abandoned.Draft.DraftID,
	}); !errors.Is(err, matchupscontract.ErrInvalidTransition) {
		t.Fatalf("abandoned target mapping = %v, want ErrInvalidTransition", err)
	}

	expiring, err := service.CreateAdditionalDraft(context.Background(), matchupscontract.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "expired-target-additional"}, GameID: "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	*now = expiring.Draft.ExpiresAt
	if _, err := service.MakePrimaryDraft(context.Background(), matchupscontract.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(), Metadata: matchupscontract.CommandMetadata{CommandID: "expired-target-promote", ExpectedAggregateVersion: expiring.Draft.AggregateVersion}, DraftID: expiring.Draft.DraftID,
	}); !errors.Is(err, matchupscontract.ErrDraftExpired) {
		t.Fatalf("expired target mapping = %v, want ErrDraftExpired", err)
	}
}

func containsDraftAction(actions []matchupscontract.DraftAction, want matchupscontract.DraftAction) bool {
	for _, action := range actions {
		if action == want {
			return true
		}
	}
	return false
}

func TestDraftApplicationCapabilitiesPatchesAndRedactedProjection(t *testing.T) {
	service, _, _, _, _, _ := newDraftApplication(t)
	capabilities, err := service.GetCapabilities(context.Background(), matchupscontract.CapabilitiesRequest{Caller: authenticatedCaller()})
	if err != nil || len(capabilities.EconomicModes) != 1 || capabilities.EconomicModes[0].Mode != matchupscontract.EconomicModeFree || len(capabilities.GatedCapabilities) != 0 || len(capabilities.Formats) != 1 {
		t.Fatalf("capabilities = %+v, %v", capabilities, err)
	}
	game := capabilities.Games[0]
	format := capabilities.Formats[0]
	if len(game.FormatTemplateIDs) != 1 || game.FormatTemplateIDs[0] != matchupscontract.FormatTemplateFixedKnockout ||
		format.TemplateID != matchupscontract.FormatTemplateFixedKnockout || len(format.CapacityOptions) != 1 ||
		format.CapacityOptions[0].Rounds != 2 || format.CapacityOptions[0].Capacity != 4 {
		t.Fatalf("Milestone 1 capabilities expose unavailable format controls: %+v", capabilities)
	}
	encodedCapabilities, err := json.Marshal(capabilities)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedCapabilities), string(matchupscontract.FormatTemplatePreferans9)) {
		t.Fatalf("serialized capabilities reveal unavailable Preferans control: %s", encodedCapabilities)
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
	if err != nil || !replay.Replayed || replay.Competition.CompetitionID != first.Competition.CompetitionID || rulesets.revalidateCalls != 1 {
		t.Fatalf("submit replay = %+v, %v; revalidations=%d", replay, err, rulesets.revalidateCalls)
	}
}

func TestDraftApplicationExpiredSubmitSkipsProvider(t *testing.T) {
	providerErr := errors.New("ruleset provider unavailable")
	service, _, _, _, rulesets, now := newDraftApplication(t)
	started := startDraft(t, service, "expired-submit-start")
	*now = started.Draft.ExpiresAt
	beforeRevalidations := rulesets.revalidateCalls
	rulesets.err = providerErr

	_, err := service.SubmitDraft(context.Background(), matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "expired-submit",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
	})
	if !errors.Is(err, matchupscontract.ErrDraftExpired) {
		t.Fatalf("expired submit during provider outage = %v, want ErrDraftExpired", err)
	}
	if rulesets.revalidateCalls != beforeRevalidations {
		t.Fatalf("expired submit revalidated provider: %d -> %d", beforeRevalidations, rulesets.revalidateCalls)
	}

	expired, err := service.GetDraft(context.Background(), matchupscontract.GetDraftRequest{
		Caller:  authenticatedCaller(),
		DraftID: started.Draft.DraftID,
	})
	if err != nil || expired.State != matchupscontract.DraftExpired {
		t.Fatalf("expired submit lifecycle projection = %+v, %v", expired, err)
	}
}

func TestDraftApplicationReplaysCommittedSubmitBeforeProviderRevalidation(t *testing.T) {
	responseErr := errors.New("response lost after commit")
	providerErr := errors.New("ruleset provider unavailable")
	failAfterCommit := false
	repository := memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
		if failAfterCommit && point == memoryrepo.DraftFailureResponseAfterCommit {
			return responseErr
		}
		return nil
	})
	tracking := &trackingDraftRepository{MultiDraftRepository: repository}
	authority := &draftApplicationAuthority{principal: matchups.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	service, err := matchups.NewDraftApplicationService(tracking, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	started := startDraft(t, service, "start-1")
	command := matchupscontract.SubmitDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: matchupscontract.CommandMetadata{
			CommandID:                "submit-1",
			ExpectedAggregateVersion: started.Draft.AggregateVersion,
		},
		DraftID: started.Draft.DraftID,
	}

	// An active draft is an uncommitted first submit and must not reach the
	// repository while ruleset revalidation is unavailable.
	rulesets.err = providerErr
	if _, err := service.SubmitDraft(context.Background(), command); !errors.Is(err, providerErr) {
		t.Fatalf("first submit during provider outage = %v", err)
	}
	active, err := repository.GetDraft(context.Background(), authority.principal, matchups.DraftID(command.DraftID), now)
	if err != nil || active.State != matchups.DraftStateActive {
		t.Fatalf("provider-failed first submit committed draft = %+v, %v", active, err)
	}

	rulesets.err = nil
	failAfterCommit = true
	if _, err := service.SubmitDraft(context.Background(), command); !errors.Is(err, responseErr) {
		t.Fatalf("submit response-after-commit = %v", err)
	}
	committed, err := repository.GetDraft(context.Background(), authority.principal, matchups.DraftID(command.DraftID), now)
	if err != nil || committed.State != matchups.DraftStateSubmitted || committed.CompetitionID == "" {
		t.Fatalf("response-after-commit did not durably submit: %+v, %v", committed, err)
	}

	// Authority remains the first gate on a replay, even though its receipt is
	// durable and provider revalidation will be skipped once authorised.
	authority.err = errors.New("access revoked")
	beforeRepository := tracking.calls
	beforeRevalidation := rulesets.revalidateCalls
	if _, err := service.SubmitDraft(context.Background(), command); !errors.Is(err, matchupscontract.ErrNotFound) ||
		tracking.calls != beforeRepository || rulesets.revalidateCalls != beforeRevalidation {
		t.Fatalf("unauthorised submit replay = %v, repository calls %d -> %d, revalidations %d -> %d", err, beforeRepository, tracking.calls, beforeRevalidation, rulesets.revalidateCalls)
	}

	failAfterCommit = false
	authority.err = nil
	rulesets.version = "ruleset-rotated"
	rulesets.err = providerErr
	replay, err := service.SubmitDraft(context.Background(), command)
	if err != nil || !replay.Replayed || replay.Draft.State != matchupscontract.DraftSubmitted ||
		replay.Competition.CompetitionID != matchupscontract.CompetitionID(committed.CompetitionID) ||
		rulesets.revalidateCalls != beforeRevalidation {
		t.Fatalf("committed replay during provider outage = %+v, %v; revalidations=%d", replay, err, rulesets.revalidateCalls)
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
