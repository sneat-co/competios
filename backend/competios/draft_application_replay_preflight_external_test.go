package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type lifecycleArmedDraftRepository struct {
	competios.MultiDraftRepository
	armed        error
	getCalls     int
	listCalls    int
	primaryCalls int
}

func (r *lifecycleArmedDraftRepository) GetDraft(ctx context.Context, principal competios.DraftPrincipal, id competios.DraftID, now time.Time) (*competios.Draft, error) {
	r.getCalls++
	if r.armed != nil {
		return nil, r.armed
	}
	return r.MultiDraftRepository.GetDraft(ctx, principal, id, now)
}

func (r *lifecycleArmedDraftRepository) ListDrafts(ctx context.Context, principal competios.DraftPrincipal, now time.Time) ([]*competios.Draft, error) {
	r.listCalls++
	if r.armed != nil {
		return nil, r.armed
	}
	return r.MultiDraftRepository.ListDrafts(ctx, principal, now)
}

func (r *lifecycleArmedDraftRepository) GetPrimaryDraft(ctx context.Context, principal competios.DraftPrincipal, gameID string, now time.Time) (*competios.Draft, error) {
	r.primaryCalls++
	if r.armed != nil {
		return nil, r.armed
	}
	return r.MultiDraftRepository.GetPrimaryDraft(ctx, principal, gameID, now)
}

func TestDraftApplicationResumedStartReplaySkipsLifecyclePreflight(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.New()
	tracking := &lifecycleArmedDraftRepository{MultiDraftRepository: repository}
	authority := &draftApplicationAuthority{principal: competios.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}}
	rulesets := &draftApplicationRulesets{version: "ruleset-1"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	service, err := competios.NewDraftApplicationService(tracking, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartOrResumeDraft(context.Background(), contract4competios.StartOrResumeDraftCommand{
		Caller: authenticatedCaller(), Metadata: contract4competios.CommandMetadata{CommandID: "preflight-primary-a"}, GameID: "chess-raiders",
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	replayCommand := contract4competios.StartOrResumeDraftCommand{
		Caller: authenticatedCaller(), Metadata: contract4competios.CommandMetadata{CommandID: "preflight-resume-x"}, GameID: "chess-raiders",
	}
	first, err := service.StartOrResumeDraft(context.Background(), replayCommand)
	if err != nil || first.Replayed {
		t.Fatalf("first resumed start = %+v, %v", first, err)
	}
	now = now.Add(time.Minute)
	current, err := service.CreateAdditionalDraft(context.Background(), contract4competios.CreateAdditionalDraftCommand{
		Caller: authenticatedCaller(), Metadata: contract4competios.CommandMetadata{CommandID: "preflight-current-c"}, GameID: "chess-raiders",
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	switched, err := service.MakePrimaryDraft(context.Background(), contract4competios.MakePrimaryDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: contract4competios.CommandMetadata{
			CommandID:                "preflight-switch-c",
			ExpectedAggregateVersion: current.Draft.AggregateVersion,
		},
		DraftID: current.Draft.DraftID,
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	formerPrimary, err := service.GetDraft(context.Background(), contract4competios.GetDraftRequest{
		Caller: authenticatedCaller(), DraftID: first.Draft.DraftID,
	})
	if err != nil {
		t.Fatal(err)
	}
	title := "keep historical start target active"
	if _, err := service.UpdateDraft(context.Background(), contract4competios.UpdateDraftCommand{
		Caller: authenticatedCaller(),
		Metadata: contract4competios.CommandMetadata{
			CommandID:                "preflight-extend-a",
			ExpectedAggregateVersion: formerPrimary.AggregateVersion,
		},
		DraftID: first.Draft.DraftID,
		Patch:   contract4competios.DraftPatch{Title: &title},
	}); err != nil {
		t.Fatal(err)
	}

	now = switched.Draft.ExpiresAt
	beforeGets, beforeLists, beforePrimary := tracking.getCalls, tracking.listCalls, tracking.primaryCalls
	tracking.armed = errors.New("lifecycle preflight invoked")
	replayed, err := service.StartOrResumeDraft(context.Background(), replayCommand)
	if err != nil || !replayed.Replayed || replayed.Draft.DraftID != first.Draft.DraftID {
		t.Fatalf("resumed start replay = %+v, %v; want pinned %+v", replayed, err, first)
	}
	if tracking.getCalls != beforeGets || tracking.listCalls != beforeLists || tracking.primaryCalls != beforePrimary {
		t.Fatalf(
			"resumed start replay invoked lifecycle preflight: get %d->%d list %d->%d primary %d->%d",
			beforeGets, tracking.getCalls,
			beforeLists, tracking.listCalls,
			beforePrimary, tracking.primaryCalls,
		)
	}
}
