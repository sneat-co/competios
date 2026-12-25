package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// m1OnlyDraftRepository deliberately implements only the published Milestone 1
// repository surface. Keeping this declaration in an external test package
// catches accidental source breaks that same-package helpers can conceal.
type m1OnlyDraftRepository struct {
	delegate  competios.DraftRepository
	getErr    error
	listErr   error
	getCalls  *int
	listCalls *int
}

func (r m1OnlyDraftRepository) StartOrResumeDraft(ctx context.Context, command competios.StartOrResumeDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	return r.delegate.StartOrResumeDraft(ctx, command, now)
}

func (r m1OnlyDraftRepository) GetDraft(ctx context.Context, principal competios.DraftPrincipal, id competios.DraftID, now time.Time) (*competios.Draft, error) {
	if r.getCalls != nil {
		(*r.getCalls)++
	}
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.delegate.GetDraft(ctx, principal, id, now)
}

func (r m1OnlyDraftRepository) ListDrafts(ctx context.Context, principal competios.DraftPrincipal, now time.Time) ([]*competios.Draft, error) {
	if r.listCalls != nil {
		(*r.listCalls)++
	}
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.delegate.ListDrafts(ctx, principal, now)
}

func (r m1OnlyDraftRepository) UpdateDraft(ctx context.Context, command competios.DraftUpdateCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	return r.delegate.UpdateDraft(ctx, command, now)
}

func (r m1OnlyDraftRepository) AbandonDraft(ctx context.Context, command competios.DraftAbandonCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	return r.delegate.AbandonDraft(ctx, command, now)
}

func (r m1OnlyDraftRepository) SubmitDraft(ctx context.Context, command competios.DraftSubmitCommand, now time.Time) (competios.DraftSubmissionOutcome, error) {
	return r.delegate.SubmitDraft(ctx, command, now)
}

var _ competios.DraftRepository = m1OnlyDraftRepository{}

// TestMilestoneOnePositionalStructLiteralsCompile protects the exact exported
// M1 struct layouts. External callers may use positional literals, so adding
// even an optional response field is a source-breaking change.
func TestMilestoneOnePositionalStructLiteralsCompile(t *testing.T) {
	t.Parallel()
	_ = competios.DraftPrincipal{"m1-positional-owner", "m1-positional-space"}
	_ = competios.NewDraftInput{
		"m1-positional-draft",
		"m1-positional-owner",
		"m1-positional-space",
		"chess-raiders",
		"v1",
		time.Time{},
	}
	_ = competios.StartOrResumeDraftOutcome{
		false,
		competios.DraftID("m1-positional-start"),
		1,
		1,
		time.Time{},
	}
	_ = competios.DraftStartReceipt{
		"m1-positional-start",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		json.RawMessage(`{}`),
		competios.StartOrResumeDraftOutcome{},
		time.Time{},
	}
	_ = competios.DraftMutationOutcome{
		false,
		competios.DraftID("m1-positional-mutation"),
		competios.DraftStateActive,
		competios.CompetitionID(""),
		1,
		1,
		time.Time{},
	}
}

type m1OnlyDraftApplication struct{}

func (m1OnlyDraftApplication) GetCapabilities(context.Context, contract4competios.CapabilitiesRequest) (contract4competios.CapabilitiesProjection, error) {
	return contract4competios.CapabilitiesProjection{}, nil
}

func (m1OnlyDraftApplication) StartOrResumeDraft(context.Context, contract4competios.StartOrResumeDraftCommand) (contract4competios.DraftOutcome, error) {
	return contract4competios.DraftOutcome{}, nil
}

func (m1OnlyDraftApplication) GetDraft(context.Context, contract4competios.GetDraftRequest) (contract4competios.DraftProjection, error) {
	return contract4competios.DraftProjection{}, nil
}

func (m1OnlyDraftApplication) ListDrafts(context.Context, contract4competios.ListDraftsRequest) (contract4competios.DraftListProjection, error) {
	return contract4competios.DraftListProjection{}, nil
}

func (m1OnlyDraftApplication) UpdateDraft(context.Context, contract4competios.UpdateDraftCommand) (contract4competios.DraftOutcome, error) {
	return contract4competios.DraftOutcome{}, nil
}

func (m1OnlyDraftApplication) AbandonDraft(context.Context, contract4competios.AbandonDraftCommand) (contract4competios.DraftOutcome, error) {
	return contract4competios.DraftOutcome{}, nil
}

func (m1OnlyDraftApplication) SubmitDraft(context.Context, contract4competios.SubmitDraftCommand) (contract4competios.SubmitDraftOutcome, error) {
	return contract4competios.SubmitDraftOutcome{}, nil
}

var _ contract4competios.DraftApplication = m1OnlyDraftApplication{}

type m1OnlyRepositoryWithCompetition struct {
	m1OnlyDraftRepository
	competios.Repository
}

func TestMilestoneOneOnlyDraftRepositoryConstructsAndRunsApplicationService(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.New()
	m1 := m1OnlyDraftRepository{delegate: repository}
	authority := &draftApplicationAuthority{principal: competios.DraftPrincipal{Subject: "m1-source-owner", SpaceID: "m1-source-space"}}
	rulesets := &draftApplicationRulesets{version: "v1"}
	now := time.Date(2026, time.July, 29, 14, 0, 0, 0, time.UTC)
	service, err := competios.NewDraftApplicationService(m1, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatalf("construct Milestone 1 service with Milestone 1-only repository: %v", err)
	}
	outcome, err := service.StartOrResumeDraft(context.Background(), contract4competios.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: contract4competios.CommandMetadata{CommandID: "m1-source-start"},
		GameID:   "chess-raiders",
	})
	if err != nil || outcome.Draft.DraftID == "" {
		t.Fatalf("run Milestone 1 start through Milestone 1-only repository = %+v, %v", outcome, err)
	}
	if _, err := service.CreateAdditionalDraft(context.Background(), contract4competios.CreateAdditionalDraftCommand{}); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("Milestone 2 call through Milestone 1-only repository error = %v, want ErrPortNotConfigured", err)
	}
	for _, violation := range competiostest.CheckDraftRepository(func(hook func(string) error) competios.DraftRepository {
		delegate := memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
			if hook == nil {
				return nil
			}
			return hook(string(point))
		})
		return m1OnlyRepositoryWithCompetition{
			m1OnlyDraftRepository: m1OnlyDraftRepository{delegate: delegate},
			Repository:            delegate,
		}
	}) {
		t.Errorf("Milestone 1-only repository conformance: %v", violation)
	}
}

func TestMilestoneOneOnlyReplaySkipsLifecycleListPreflight(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.New()
	getCalls, listCalls := 0, 0
	m1 := m1OnlyDraftRepository{
		delegate:  repository,
		getCalls:  &getCalls,
		listCalls: &listCalls,
	}
	authority := &draftApplicationAuthority{principal: competios.DraftPrincipal{Subject: "m1-replay-owner", SpaceID: "m1-replay-space"}}
	rulesets := &draftApplicationRulesets{version: "v1"}
	now := time.Date(2026, time.July, 29, 15, 0, 0, 0, time.UTC)
	service, err := competios.NewDraftApplicationService(m1, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartOrResumeDraft(context.Background(), contract4competios.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: contract4competios.CommandMetadata{CommandID: "m1-replay-primary"},
		GameID:   "chess-raiders",
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	replayCommand := contract4competios.StartOrResumeDraftCommand{
		Caller:   authenticatedCaller(),
		Metadata: contract4competios.CommandMetadata{CommandID: "m1-replay-resume"},
		GameID:   "chess-raiders",
	}
	historical, err := service.StartOrResumeDraft(context.Background(), replayCommand)
	if err != nil || historical.Replayed {
		t.Fatalf("seed historical resumed start = %+v, %v", historical, err)
	}

	now = now.Add(time.Minute)
	current, err := repository.CreateAdditionalDraft(context.Background(), competios.CreateAdditionalDraftCommand{
		CommandID:      "m1-replay-additional",
		Principal:      authority.principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "m1-replay-current",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := repository.MakePrimaryDraft(context.Background(), competios.MakePrimaryDraftCommand{
		CommandID:                "m1-replay-switch",
		Principal:                authority.principal,
		Target:                   current.DraftID,
		ExpectedAggregateVersion: current.AggregateVersion,
	}, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	title := "keep historical replay target active"
	historicalCurrent, err := repository.GetDraft(context.Background(), authority.principal, competios.DraftID(historical.Draft.DraftID), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpdateDraft(context.Background(), competios.DraftUpdateCommand{
		CommandID:                "m1-replay-extend-history",
		Principal:                authority.principal,
		Target:                   competios.DraftID(historical.Draft.DraftID),
		ExpectedAggregateVersion: historicalCurrent.AggregateVersion,
		Patch:                    competios.DraftPatch{Title: &title},
	}, now); err != nil {
		t.Fatal(err)
	}

	now = current.ExpiresAt
	beforeGets, beforeLists := getCalls, listCalls
	m1.listErr = errors.New("lifecycle list preflight invoked")
	// The service holds the M1 wrapper by value, so construct its armed replay
	// view without exposing any M2 pure-reader capabilities.
	service, err = competios.NewDraftApplicationService(m1, repository, authority, rulesets, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	rulesets.version = "provider-v2"
	replayed, err := service.StartOrResumeDraft(context.Background(), replayCommand)
	if err != nil || !replayed.Replayed || replayed.Draft.DraftID != historical.Draft.DraftID {
		t.Fatalf("M1 historical replay = %+v, %v; want pinned %+v", replayed, err, historical)
	}
	if listCalls != beforeLists {
		t.Fatalf("M1 replay invoked lifecycle list preflight: %d -> %d", beforeLists, listCalls)
	}
	// One GetDraft remains expected after the atomic replay solely to reconstruct
	// the M1-compatible response snapshot.
	if getCalls != beforeGets+1 {
		t.Fatalf("M1 replay projection GetDraft calls = %d -> %d, want one", beforeGets, getCalls)
	}
	unrelated, err := repository.GetDraft(context.Background(), authority.principal, current.DraftID, current.ExpiresAt.Add(-time.Nanosecond))
	if err != nil || unrelated.State != competios.DraftStateActive {
		t.Fatalf("historical replay lifecycle-mutated unrelated primary = %+v, %v", unrelated, err)
	}
}
