package competios_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// draftDesk is the draft application with everything it depends on.
type draftDesk struct {
	store     *memoryrepo.Repository
	drafts    competios.DraftRepository
	authority competios.DraftAuthority
	rulesets  competios.DraftRulesetProvider
	clock     competios.DraftClock
}

var telegramWizard = competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "telegram-owner", ContextRef: "telegram-chat"}

func newDraftDesk() *draftDesk {
	store := memoryrepo.New()
	return &draftDesk{store: store, drafts: store, rulesets: &draftApplicationRulesets{version: "ruleset-1"},
		clock: func() time.Time { return serviceTestNow },
		authority: &provisionalDraftApplicationAuthority{
			authenticated: competios.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}, provisional: telegramWizard, claimSource: telegramWizard}}
}

func (d *draftDesk) service(t *testing.T) *competios.DraftApplicationService {
	t.Helper()
	service, err := competios.NewDraftApplicationService(d.drafts, d.store, d.authority, d.rulesets, d.clock)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func telegramCaller() contract4competios.CallerContext {
	return contract4competios.CallerContext{Principal: contract4competios.NewProvisionalTelegramPrincipal("bot-profile", "telegram-user")}
}

func draftMetadata(commandID string, version contract4competios.AggregateVersion) contract4competios.CommandMetadata {
	return contract4competios.CommandMetadata{CommandID: contract4competios.CommandID(commandID), ExpectedAggregateVersion: version}
}

func startCommand(caller contract4competios.CallerContext, commandID string) contract4competios.StartOrResumeDraftCommand {
	return contract4competios.StartOrResumeDraftCommand{Caller: caller, Metadata: draftMetadata(commandID, ""), GameID: "chess-raiders"}
}

type scriptedRulesets struct {
	competios.DraftRulesetProvider
	script *faulttest.Script
}

func (r scriptedRulesets) ApprovedChessRaiders(ctx context.Context) (competios.ApprovedDraftRuleset, error) {
	approved, err := r.DraftRulesetProvider.ApprovedChessRaiders(ctx)
	return approved, r.script.Result("ApprovedChessRaiders", err)
}

func (r scriptedRulesets) RevalidatePinnedChessRaiders(ctx context.Context, version string) error {
	return r.script.Result("RevalidatePinnedChessRaiders", r.DraftRulesetProvider.RevalidatePinnedChessRaiders(ctx, version))
}

// onlyFirstRelease hides what later releases added to the store.
type onlyFirstRelease struct{ competios.DraftRepository }

func TestDraftApplicationReportsEveryPortFailure(t *testing.T) {
	t.Parallel()
	follow := func(desk *draftDesk, script *faulttest.Script) {
		desk.drafts = faultports.Drafts{ProvisionalDraftRepository: desk.store, Script: script}
		desk.rulesets = scriptedRulesets{desk.rulesets, script}
	}
	t.Run("account", func(t *testing.T) {
		t.Parallel()
		faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
			desk := newDraftDesk()
			follow(desk, script)
			service, ctx, caller := desk.service(t), t.Context(), authenticatedCaller()
			started, err := service.StartOrResumeDraft(ctx, startCommand(caller, "start-1"))
			if err != nil {
				return err
			}
			additional, err := service.CreateAdditionalDraft(ctx, contract4competios.CreateAdditionalDraftCommand{Caller: caller, Metadata: draftMetadata("additional-1", ""), GameID: "chess-raiders"})
			if err != nil {
				return err
			}
			promoted, err := service.MakePrimaryDraft(ctx, contract4competios.MakePrimaryDraftCommand{Caller: caller, Metadata: draftMetadata("promote-1", additional.Draft.AggregateVersion), DraftID: additional.Draft.DraftID})
			if err != nil {
				return err
			}
			if _, err = service.ListDrafts(ctx, contract4competios.ListDraftsRequest{Caller: caller}); err != nil {
				return err
			}
			draft, err := service.GetDraft(ctx, contract4competios.GetDraftRequest{Caller: caller, DraftID: started.Draft.DraftID})
			if err != nil {
				return err
			}
			if _, err = service.AbandonDraft(ctx, contract4competios.AbandonDraftCommand{Caller: caller, Metadata: draftMetadata("abandon-1", draft.AggregateVersion), DraftID: draft.DraftID}); err != nil {
				return err
			}
			_, err = service.SubmitDraft(ctx, contract4competios.SubmitDraftCommand{Caller: caller, Metadata: draftMetadata("submit-1", promoted.Draft.AggregateVersion), DraftID: promoted.Draft.DraftID})
			return err
		})
	})
	t.Run("telegram", func(t *testing.T) {
		t.Parallel()
		faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
			desk := newDraftDesk()
			follow(desk, script)
			service, ctx, caller := desk.service(t), t.Context(), telegramCaller()
			started, err := service.StartOrResumeDraft(ctx, startCommand(caller, "start-1"))
			if err != nil {
				return err
			}
			listed, err := service.ListDrafts(ctx, contract4competios.ListDraftsRequest{Caller: caller})
			if err != nil {
				return err
			}
			if listed.PrimaryDraftID != started.Draft.DraftID {
				t.Errorf("the only wizard is not the primary one: %+v", listed)
			}
			abandoned, err := service.AbandonDraft(ctx, contract4competios.AbandonDraftCommand{Caller: caller, Metadata: draftMetadata("abandon-1", started.Draft.AggregateVersion), DraftID: started.Draft.DraftID})
			if err != nil {
				return err
			}
			if abandoned.Draft.State != contract4competios.DraftAbandoned || len(abandoned.Draft.AvailableActions) != 0 {
				t.Errorf("abandoned wizard = %+v", abandoned.Draft)
			}
			if started, err = service.StartOrResumeDraft(ctx, startCommand(caller, "start-2")); err != nil {
				return err
			}
			_, err = service.ClaimAndSubmitDraft(ctx, contract4competios.ClaimAndSubmitDraftCommand{Caller: authenticatedCaller(), Metadata: draftMetadata("claim-1", started.Draft.AggregateVersion), DraftID: started.Draft.DraftID})
			return err
		})
	})
	t.Run("first release", func(t *testing.T) {
		t.Parallel()
		faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
			desk := newDraftDesk()
			follow(desk, script)
			desk.drafts = onlyFirstRelease{desk.drafts}
			service, ctx, caller := desk.service(t), t.Context(), authenticatedCaller()
			started, err := service.StartOrResumeDraft(ctx, startCommand(caller, "start-1"))
			if err != nil {
				return err
			}
			_, err = service.AbandonDraft(ctx, contract4competios.AbandonDraftCommand{Caller: caller, Metadata: draftMetadata("abandon-1", started.Draft.AggregateVersion), DraftID: started.Draft.DraftID})
			return err
		})
	})
}

// draftCalls returns every command and query on behalf of the caller.
func draftCalls(ctx context.Context, service *competios.DraftApplicationService, caller contract4competios.CallerContext, id contract4competios.DraftID, metadata contract4competios.CommandMetadata, game contract4competios.GameID) map[string]func() error {
	return map[string]func() error{
		"capabilities": func() error {
			_, err := service.GetCapabilities(ctx, contract4competios.CapabilitiesRequest{Caller: caller, GameID: game})
			return err
		},
		"start": func() error {
			_, err := service.StartOrResumeDraft(ctx, contract4competios.StartOrResumeDraftCommand{Caller: caller, Metadata: metadata, GameID: game})
			return err
		},
		"additional": func() error {
			_, err := service.CreateAdditionalDraft(ctx, contract4competios.CreateAdditionalDraftCommand{Caller: caller, Metadata: metadata, GameID: game})
			return err
		},
		"list": func() error {
			_, err := service.ListDrafts(ctx, contract4competios.ListDraftsRequest{Caller: caller, GameID: game})
			return err
		},
		"get": func() error {
			_, err := service.GetDraft(ctx, contract4competios.GetDraftRequest{Caller: caller, DraftID: id})
			return err
		},
		"update": func() error {
			_, err := service.UpdateDraft(ctx, contract4competios.UpdateDraftCommand{Caller: caller, Metadata: metadata, DraftID: id, Patch: contract4competios.DraftPatch{Title: stringPtr("Cup")}})
			return err
		},
		"abandon": func() error {
			_, err := service.AbandonDraft(ctx, contract4competios.AbandonDraftCommand{Caller: caller, Metadata: metadata, DraftID: id})
			return err
		},
		"promote": func() error {
			_, err := service.MakePrimaryDraft(ctx, contract4competios.MakePrimaryDraftCommand{Caller: caller, Metadata: metadata, DraftID: id})
			return err
		},
		"submit": func() error {
			_, err := service.SubmitDraft(ctx, contract4competios.SubmitDraftCommand{Caller: caller, Metadata: metadata, DraftID: id})
			return err
		},
		"claim": func() error {
			_, err := service.ClaimAndSubmitDraft(ctx, contract4competios.ClaimAndSubmitDraftCommand{Caller: caller, Metadata: metadata, DraftID: id})
			return err
		},
	}
}

func TestDraftApplicationRefusesBadRequests(t *testing.T) {
	t.Parallel()
	if _, err := competios.NewDraftApplicationService(nil, nil, nil, nil, nil); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("a service without ports: %v", err)
	}
	desk := newDraftDesk()
	service := desk.service(t)
	started, err := service.StartOrResumeDraft(t.Context(), startCommand(authenticatedCaller(), "start-1"))
	if err != nil {
		t.Fatal(err)
	}
	const chess = "chess-raiders"
	valid := draftMetadata("command-1", "v1")
	check := func(name string, service *competios.DraftApplicationService, caller contract4competios.CallerContext, id contract4competios.DraftID, metadata contract4competios.CommandMetadata, game contract4competios.GameID, want map[string]error) {
		t.Helper()
		calls := draftCalls(t.Context(), service, caller, id, metadata, game)
		for call, wanted := range want {
			if err := calls[call](); !errors.Is(err, wanted) {
				t.Errorf("%s, %s: %v, want %v", name, call, err, wanted)
			}
		}
	}
	missing, transition := contract4competios.ErrNotFound, contract4competios.ErrInvalidTransition
	all := map[string]error{}
	for call := range draftCalls(t.Context(), service, authenticatedCaller(), "", valid, chess) {
		all[call] = missing
	}
	check("nobody", service, contract4competios.CallerContext{}, started.Draft.DraftID, valid, chess, all)
	nameless := telegramCaller()
	nameless.Principal.Provisional.TelegramUserRef = ""
	check("Telegram user without a reference", service, nameless, started.Draft.DraftID, valid, chess, all)
	elsewhere := telegramCaller()
	elsewhere.SpaceID = "space-2"
	check("wizard in another Space", service, elsewhere, started.Draft.DraftID, valid, chess, all)
	check("other game", service, authenticatedCaller(), started.Draft.DraftID, valid, "tennis",
		map[string]error{"capabilities": missing, "start": transition, "additional": transition, "list": missing})
	check("no command ID", service, authenticatedCaller(), started.Draft.DraftID, draftMetadata("", "v1"), chess,
		map[string]error{"start": competios.ErrInvalidDraftCommand, "additional": transition, "claim": missing})
	check("no version", service, authenticatedCaller(), started.Draft.DraftID, draftMetadata("command-1", ""), chess,
		map[string]error{"update": competios.ErrInvalidDraftCommand, "submit": competios.ErrInvalidDraftCommand, "claim": competios.ErrInvalidDraftCommand})
	check("unknown Draft", service, authenticatedCaller(), "draft-unknown", valid, chess,
		map[string]error{"get": missing, "update": missing, "abandon": missing, "submit": missing, "claim": missing})

	first := *desk
	first.drafts = onlyFirstRelease{desk.store}
	check("first release", first.service(t), authenticatedCaller(), started.Draft.DraftID, valid, chess,
		map[string]error{"additional": competios.ErrPortNotConfigured, "promote": competios.ErrPortNotConfigured, "claim": competios.ErrPortNotConfigured})
	impostor := *desk
	impostor.authority = &provisionalDraftApplicationAuthority{authenticated: competios.DraftPrincipal{Subject: "actor-1", SpaceID: "space-1"}, claimSource: competios.DraftOwner{Subject: "actor-2", SpaceID: "space-2"}}
	check("claim of an account's Draft", impostor.service(t), authenticatedCaller(), started.Draft.DraftID, valid, chess, map[string]error{"claim": missing})
	check("wizard without an owner", impostor.service(t), telegramCaller(), started.Draft.DraftID, valid, chess, map[string]error{"get": missing})
	unapproved := *desk
	unapproved.rulesets = &draftApplicationRulesets{version: " "}
	check("blank ruleset", unapproved.service(t), authenticatedCaller(), started.Draft.DraftID, valid, chess,
		map[string]error{"capabilities": competios.ErrInvalidDraft, "additional": competios.ErrInvalidDraft})

	if err = draftCalls(t.Context(), service, authenticatedCaller(), started.Draft.DraftID, valid, chess)["abandon"](); err != nil {
		t.Fatal(err)
	}
	check("abandoned Draft", service, authenticatedCaller(), started.Draft.DraftID, draftMetadata("command-2", "v2"), chess, map[string]error{"submit": transition})
}

// Without a clock the service uses the time of the system.
func TestDraftApplicationUsesTheSystemClock(t *testing.T) {
	t.Parallel()
	desk := newDraftDesk()
	desk.clock = nil
	before := time.Now()
	started, err := desk.service(t).StartOrResumeDraft(t.Context(), startCommand(authenticatedCaller(), "start-1"))
	if err != nil || started.Draft.CreatedAt.Before(before) || time.Now().Before(started.Draft.CreatedAt) {
		t.Errorf("started at %v, %v", started.Draft.CreatedAt, err)
	}
}

// alteredDrafts changes what the store answers.
type alteredDrafts struct {
	competios.ProvisionalDraftRepository
	list     func([]*competios.Draft) []*competios.Draft
	creation func(*competios.DraftCreationReceipt, *error)
	result   func(*competios.DraftMutationResult)
}

func (a alteredDrafts) ListDrafts(ctx context.Context, principal competios.DraftPrincipal, now time.Time) ([]*competios.Draft, error) {
	drafts, err := a.ProvisionalDraftRepository.ListDrafts(ctx, principal, now)
	if a.list != nil {
		drafts = a.list(drafts)
	}
	return drafts, err
}

func (a alteredDrafts) GetDraftCreationReceipt(ctx context.Context, principal competios.DraftPrincipal, gameID string, action competios.DraftCreationAction, commandID string) (competios.DraftCreationReceipt, error) {
	receipt, err := a.ProvisionalDraftRepository.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
	if a.creation != nil {
		a.creation(&receipt, &err)
	}
	return receipt, err
}

func (a alteredDrafts) GetDraftMutationResult(ctx context.Context, principal competios.DraftPrincipal, id competios.DraftID, commandID string) (competios.DraftMutationResult, error) {
	result, err := a.ProvisionalDraftRepository.GetDraftMutationResult(ctx, principal, id, commandID)
	if a.result != nil {
		a.result(&result)
	}
	return result, err
}

// futureStart claims that a start made a later version than it did.
type futureStart struct{ competios.DraftRepository }

func (f futureStart) StartOrResumeDraft(ctx context.Context, command competios.StartOrResumeDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	outcome, err := f.DraftRepository.StartOrResumeDraft(ctx, command, now)
	outcome.AggregateVersion++
	return outcome, err
}

func TestDraftApplicationRefusesInconsistentStores(t *testing.T) {
	t.Parallel()
	desk := newDraftDesk()
	caller := authenticatedCaller()
	start := startCommand(caller, "start-1")
	started, err := desk.service(t).StartOrResumeDraft(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	submit := contract4competios.SubmitDraftCommand{Caller: caller, Metadata: draftMetadata("submit-1", started.Draft.AggregateVersion), DraftID: started.Draft.DraftID}
	altered := func(drafts alteredDrafts) *competios.DraftApplicationService {
		changed := *desk
		drafts.ProvisionalDraftRepository = desk.store
		changed.drafts = drafts
		return changed.service(t)
	}
	withoutSnapshot := altered(alteredDrafts{creation: func(receipt *competios.DraftCreationReceipt, _ *error) { receipt.Snapshot = nil }})
	if _, err = withoutSnapshot.StartOrResumeDraft(t.Context(), start); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Errorf("start without a snapshot: %v", err)
	}
	// The pin of the Draft is enough to repeat a start whose receipt appears
	// only with the command.
	reads := 0
	late := altered(alteredDrafts{creation: func(_ *competios.DraftCreationReceipt, err *error) {
		if reads++; reads == 1 {
			*err = competios.ErrDraftNotFound
		}
	}})
	if replay, err := late.StartOrResumeDraft(t.Context(), start); err != nil || !replay.Replayed || replay.Draft.DraftID != started.Draft.DraftID {
		t.Errorf("start with a late receipt = %+v, %v", replay, err)
	}
	unlisted := altered(alteredDrafts{list: func([]*competios.Draft) []*competios.Draft { return nil }})
	if listed, err := unlisted.ListDrafts(t.Context(), contract4competios.ListDraftsRequest{Caller: caller}); err != nil || listed.PrimaryDraftID != "" || len(listed.Drafts) != 0 {
		t.Errorf("primary Draft that is not listed = %+v, %v", listed, err)
	}
	for name, change := range map[string]func(*competios.DraftMutationResult){
		"other outcome":  func(result *competios.DraftMutationResult) { result.Outcome.AggregateVersion++ },
		"no Competition": func(result *competios.DraftMutationResult) { result.CompetitionSnapshot = nil },
	} {
		if outcome, err := altered(alteredDrafts{result: change}).SubmitDraft(t.Context(), submit); !errors.Is(err, competios.ErrInvalidDraft) || outcome.Draft.DraftID != "" {
			t.Errorf("submission with %s = %+v, %v", name, outcome, err)
		}
	}

	// The first release knows no primary slot, so only one Draft can be active.
	additional, err := desk.service(t).CreateAdditionalDraft(t.Context(), contract4competios.CreateAdditionalDraftCommand{Caller: caller, Metadata: draftMetadata("additional-1", ""), GameID: "chess-raiders"})
	if err != nil {
		t.Fatal(err)
	}
	first := *desk
	first.drafts = futureStart{desk.store}
	if _, err = first.service(t).StartOrResumeDraft(t.Context(), start); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Errorf("start at a version that never was: %v", err)
	}
	first.drafts = onlyFirstRelease{desk.store}
	listed, err := first.service(t).ListDrafts(t.Context(), contract4competios.ListDraftsRequest{Caller: caller})
	if err != nil || listed.PrimaryDraftID != additional.Draft.DraftID ||
		!slices.ContainsFunc(listed.Drafts, func(draft contract4competios.DraftProjection) bool {
			return draft.DraftID == started.Draft.DraftID && draft.State == contract4competios.DraftSubmitted
		}) {
		t.Errorf("one active Draft = %+v, %v", listed, err)
	}
	if _, err = desk.service(t).CreateAdditionalDraft(t.Context(), contract4competios.CreateAdditionalDraftCommand{Caller: caller, Metadata: draftMetadata("additional-2", ""), GameID: "chess-raiders"}); err != nil {
		t.Fatal(err)
	}
	if _, err = first.service(t).ListDrafts(t.Context(), contract4competios.ListDraftsRequest{Caller: caller}); !errors.Is(err, competios.ErrInvalidDraft) {
		t.Errorf("two active Drafts without a slot: %v", err)
	}
}
