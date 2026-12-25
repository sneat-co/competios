package seriesinteraction

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var refusalNow = time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

// checkMutations requires valid to accept the unchanged value and to refuse
// each single mutation of it.
func checkMutations[T any](t *testing.T, build func() T, valid func(T) bool, mutations map[string]func(*T)) {
	t.Helper()
	if !valid(build()) {
		t.Fatal("unchanged value refused")
	}
	for name, mutate := range mutations {
		value := build()
		mutate(&value)
		if valid(value) {
			t.Errorf("%s: accepted %+v", name, value)
		}
	}
}

func storedInteractionFixture() StoredInteraction {
	return StoredInteraction{Hash: hashString("interaction"), BotProfileID: "bot", PrincipalRef: IdentityDigest(hashString("principal")), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceWeb, AllowedActions: []contract4competios.InteractionAction{contract4competios.InteractionActionAcceptInvite}, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: refusalNow.Add(time.Hour)}
}

func storedCommandFixture(interaction StoredInteraction) StoredCommand {
	id := commandID(interaction, contract4competios.InteractionActionAcceptInvite, "v1")
	return StoredCommand{Hash: hashString(id), CommandID: id, OperationKey: OperationKey(interaction), State: CommandInFlight, Action: contract4competios.InteractionActionAcceptInvite, Version: "v1", CreatedAt: refusalNow, LeaseExpiresAt: refusalNow.Add(30 * time.Second)}
}

func TestStoredInteractionValidation(t *testing.T) {
	t.Parallel()
	valid := func(value StoredInteraction) bool { return ValidateStoredInteraction(value, refusalNow, 24*time.Hour) }
	checkMutations(t, storedInteractionFixture, valid, map[string]func(*StoredInteraction){
		"short hash":        func(v *StoredInteraction) { v.Hash = "abc" },
		"upper-case hash":   func(v *StoredInteraction) { v.Hash = strings.ToUpper(v.Hash) },
		"no principal":      func(v *StoredInteraction) { v.PrincipalRef = "" },
		"unknown surface":   func(v *StoredInteraction) { v.Surface = "fax" },
		"unpermitted":       func(v *StoredInteraction) { v.AllowedActions[0] = contract4competios.InteractionActionOpenHistory },
		"unknown action":    func(v *StoredInteraction) { v.AllowedActions[0] = "delete" },
		"no actions":        func(v *StoredInteraction) { v.AllowedActions = nil },
		"expired":           func(v *StoredInteraction) { v.ExpiresAt = refusalNow },
		"lives too long":    func(v *StoredInteraction) { v.ExpiresAt = refusalNow.Add(25 * time.Hour) },
		"local expiry zone": func(v *StoredInteraction) { v.ExpiresAt = v.ExpiresAt.In(time.FixedZone("X", 60)) },
	})
	before := storedInteractionFixture()
	checkMutations(t, storedInteractionFixture, func(after StoredInteraction) bool { return ValidateInteractionUpdate(before, after) }, map[string]func(*StoredInteraction){
		"action swap": func(v *StoredInteraction) { v.AllowedActions[0] = contract4competios.InteractionActionDeclineInvite },
		"rebound":     func(v *StoredInteraction) { v.BotProfileID = "other" },
	})
}

func TestStoredCommandValidation(t *testing.T) {
	t.Parallel()
	build := func() StoredCommand { return storedCommandFixture(storedInteractionFixture()) }
	checkMutations(t, build, ValidateStoredCommand, map[string]func(*StoredCommand){
		"foreign hash":  func(v *StoredCommand) { v.Hash = hashString("other") },
		"navigation":    func(v *StoredCommand) { v.Action = contract4competios.InteractionActionRefresh },
		"unknown state": func(v *StoredCommand) { v.State = "lost" },
		"no lease":      func(v *StoredCommand) { v.LeaseExpiresAt = time.Time{} },
	})
	before := build()
	checkMutations(t, build, func(after StoredCommand) bool { return ValidateCommandUpdate(before, after) }, map[string]func(*StoredCommand){
		"other version": func(v *StoredCommand) { v.Version = "v2" },
	})
	checkMutations(t, build, func(right StoredCommand) bool { return SameCommandReservation(before, right) }, map[string]func(*StoredCommand){
		"hash":      func(v *StoredCommand) { v.Hash = "" },
		"command":   func(v *StoredCommand) { v.CommandID = "" },
		"operation": func(v *StoredCommand) { v.OperationKey = "" },
		"action":    func(v *StoredCommand) { v.Action = "" },
		"version":   func(v *StoredCommand) { v.Version = "" },
	})
}

func TestPermittedActionsAreClosedPerPurpose(t *testing.T) {
	t.Parallel()
	purposes := map[contract4competios.InteractionPurpose][]contract4competios.InteractionAction{
		contract4competios.InteractionPurposePublicDiscovery: nil,
		contract4competios.InteractionPurposePersonalStatus:  nil,
		contract4competios.InteractionPurposeApplication:     nil,
		contract4competios.InteractionPurposeNotification:    nil,
		contract4competios.InteractionPurposeCommitment:      {contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite},
		contract4competios.InteractionPurposeQualifier:       {contract4competios.InteractionActionOpenQualifier},
		contract4competios.InteractionPurposeEntryRoster:     {contract4competios.InteractionActionOpenEntry},
		contract4competios.InteractionPurposePairing:         {contract4competios.InteractionActionOpenPairing, contract4competios.InteractionActionOpenBattle},
		contract4competios.InteractionPurposeHistory:         {contract4competios.InteractionActionOpenHistory},
	}
	for purpose, own := range purposes {
		for other, actions := range purposes {
			for _, action := range actions {
				if got := permittedAction(purpose, contract4competios.InteractionSurfaceWeb, action); got != (purpose == other) {
					t.Errorf("%s %s permitted=%v", purpose, action, got)
				}
			}
		}
		if !permittedAction(purpose, contract4competios.InteractionSurfaceMiniApp, contract4competios.InteractionActionRefresh) || permittedAction(purpose, "fax", contract4competios.InteractionActionRefresh) {
			t.Errorf("%s refresh matrix, own=%v", purpose, own)
		}
	}
}

func TestProjectionValidation(t *testing.T) {
	t.Parallel()
	series, edition := "winter-cup", "season-1"
	target := func(kind contract4competios.TournamentNavigationKind) contract4competios.TournamentNavigationTarget {
		return contract4competios.TournamentNavigationTarget{Kind: kind, SeriesSlug: series, EditionSlug: edition}
	}
	type personal = contract4competios.PersonalTournamentStatusProjection
	checkMutations(t, func() personal {
		return personal{ProjectionVersion: "v1", ApplicationState: "approved", Qualifier: &contract4competios.PersonalQualifierProjection{State: "open"}, EntryRoster: &contract4competios.PersonalEntryRosterProjection{Members: []contract4competios.PersonalEventRosterMemberProjection{{Role: "creator", DisplayName: "Ann"}}}, Pairing: &contract4competios.PersonalPairingProjection{State: "ready"}}
	}, validPersonalProjection, map[string]func(*personal){
		"unversioned":      func(v *personal) { v.ProjectionVersion = "" },
		"unsafe state":     func(v *personal) { v.ApplicationState = "Approved!" },
		"unsafe qualifier": func(v *personal) { v.Qualifier.State = "" },
		"huge roster": func(v *personal) {
			v.EntryRoster.Members = make([]contract4competios.PersonalEventRosterMemberProjection, 9)
		},
		"internal name":  func(v *personal) { v.EntryRoster.Members[0].DisplayName = "Internal: Ann" },
		"unknown target": func(v *personal) { v.Pairing.Battle = target("elsewhere") },
	})
	type publicEdition = contract4competios.PublicTournamentEditionProjection
	checkMutations(t, func() publicEdition { return cardPresentation(refusalNow).Edition }, func(v publicEdition) bool { return validPublicEdition(v, series, edition) }, map[string]func(*publicEdition){
		"other edition":    func(v *publicEdition) { v.Slug = "season-2" },
		"overfull":         func(v *publicEdition) { v.ConfirmedParties = v.MaximumParties + 1 },
		"foreign bracket":  func(v *publicEdition) { v.Bracket.EditionSlug = "season-2" },
		"unnamed":          func(v *publicEdition) { v.Name = "" },
		"multi-line title": func(v *publicEdition) { v.Name = "a\nb" },
	})
	type presentation = contract4competios.TournamentSeriesCardPresentation
	checkMutations(t, func() presentation { return cardPresentation(refusalNow) }, func(v presentation) bool { return validCardPresentation(v, refusalNow) }, map[string]func(*presentation){
		"unlinked edition": func(v *presentation) { v.Series.CurrentEdition = "season-2" },
		"distant deadline": func(v *presentation) { d := refusalNow.Add(20 * 365 * 24 * time.Hour); v.PublishedDeadline = &d },
	})
}

func TestCallbackEncodingIsClosed(t *testing.T) {
	t.Parallel()
	service, _, _, _, now := newFixture(t)
	refresh := contract4competios.InteractionActionRefresh
	for name, call := range map[string]func() (contract4competios.InteractionCallback, error){
		"no handle": func() (contract4competios.InteractionCallback, error) {
			return service.EncodeCallback("", refresh, "v1")
		},
		"unknown action": func() (contract4competios.InteractionCallback, error) {
			return service.EncodeCallback("h", "delete", "v1")
		},
		"over limit": func() (contract4competios.InteractionCallback, error) {
			return service.EncodeCallback(contract4competios.InteractionHandle(strings.Repeat("h", 60)), refresh, "v1")
		},
	} {
		if got, err := call(); got.Data != "" || !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s: callback=%q err=%v", name, got.Data, err)
		}
	}
	for _, data := range []string{"", strings.Repeat("x", 65), "x.h.refresh.v1", callbackPrefix + ".h.delete.v1", callbackPrefix + ".h.refresh"} {
		if outcome := execute(t, service, contract4competios.InteractionCallback{Data: data}); outcome.Status != contract4competios.InteractionOutcomeValidation {
			t.Errorf("%q: outcome=%+v", data, outcome)
		}
	}
	unknown := callback(t, service, "never-issued", refresh, "v1")
	if outcome := execute(t, service, unknown); outcome.Status != contract4competios.InteractionOutcomeExpired {
		t.Errorf("unknown handle outcome=%+v", outcome)
	}
	acceptOnly := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	if outcome := execute(t, service, callback(t, service, acceptOnly, refresh, "v1")); outcome.Status != contract4competios.InteractionOutcomeForbidden {
		t.Errorf("unlisted action outcome=%+v", outcome)
	}
	if outcome, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{}); err != nil || outcome.Status != contract4competios.InteractionOutcomeValidation {
		t.Errorf("empty request outcome=%+v err=%v", outcome, err)
	}
}

func TestServiceRefusesIncompleteRequestsAndUnsafeSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if service, err := New(nil, nil, nil, nil, nil, nil); service != nil || !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("service=%v err=%v", service, err)
	}
	if _, _, err := (*HMACIdentityBinder)(nil).BindIdentity(ctx, Subject{}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("unkeyed binder err=%v", err)
	}
	service, _, _, _, now := newFixture(t)
	if _, err := service.DiscoverTournamentSeries(ctx, contract4competios.TournamentSeriesDiscoveryRequest{}); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("anonymous discovery err=%v", err)
	}
	if _, err := service.GetPublicTournamentEdition(ctx, contract4competios.TournamentEditionRequest{BotProfileID: "bot"}); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("incomplete edition request err=%v", err)
	}
	if _, err := service.GetPublicTournamentEdition(ctx, contract4competios.TournamentEditionRequest{BotProfileID: "bot", SeriesSlug: "crcc", EditionSlug: "season-2"}); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("source answered another edition err=%v", err)
	}
	service.source = unsafeCatalogue{service.source}
	if _, err := service.DiscoverTournamentSeries(ctx, contract4competios.TournamentSeriesDiscoveryRequest{BotProfileID: "bot"}); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("unsafe catalogue err=%v", err)
	}
	checkMutations(t, func() contract4competios.IssueInteractionRequest {
		return contract4competios.IssueInteractionRequest{BotProfileID: "bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceWeb, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: now.Add(time.Hour)}
	}, func(request contract4competios.IssueInteractionRequest) bool {
		handle, err := service.IssueInteraction(ctx, request)
		return handle != "" && err == nil
	}, map[string]func(*contract4competios.IssueInteractionRequest){
		"no bot":        func(v *contract4competios.IssueInteractionRequest) { v.BotProfileID = "" },
		"no operation":  func(v *contract4competios.IssueInteractionRequest) { v.OperationRef = "" },
		"wrong surface": func(v *contract4competios.IssueInteractionRequest) { v.Surface = "fax" },
	})
}

type unsafeCatalogue struct{ ProjectionSource }

func (unsafeCatalogue) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return []contract4competios.PublicTournamentSeriesProjection{{Slug: "Not A Slug"}}, nil
}

func TestMemoryRepositoryRefusesUnknownAndRepeatedRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if now := (&MemoryRepository{}).now(); now.Location() != time.UTC || time.Since(now) > time.Hour {
		t.Fatalf("default clock=%v", now)
	}
	repository := &MemoryRepository{Now: func() time.Time { return refusalNow }}
	interaction := storedInteractionFixture()
	if err := repository.Create(ctx, interaction); err != nil {
		t.Fatal(err)
	}
	if err := repository.Create(ctx, interaction); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("repeated create err=%v", err)
	}
	if _, err := repository.Update(ctx, hashString("absent"), nil); !errors.Is(err, ErrInteractionNotFound) {
		t.Errorf("absent update err=%v", err)
	}
	if _, err := repository.UpdateCommand(ctx, hashString("absent"), nil); !errors.Is(err, ErrInteractionNotFound) {
		t.Errorf("absent command err=%v", err)
	}
	completed := storedCommandFixture(interaction)
	projection := contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}
	completed.State, completed.CompletedAt, completed.LeaseExpiresAt = CommandCompleted, refusalNow, time.Time{}
	completed.Outcome = contract4competios.InteractionOutcome{Status: contract4competios.InteractionOutcomeCompleted, Action: completed.Action, Projection: &projection, ProjectionVersion: "v1"}
	if _, _, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, completed); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("reserved a completed command err=%v", err)
	}
	command := storedCommandFixture(interaction)
	if _, created, err := repository.ReserveAndLinkCommand(ctx, interaction.Hash, command); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	refused := errors.New("refused by caller")
	if _, err := repository.UpdateCommand(ctx, command.Hash, func(*StoredCommand) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("update err=%v", err)
	}
	if _, err := repository.Update(ctx, interaction.Hash, func(*StoredInteraction) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("interaction update err=%v", err)
	}
	other := storedInteractionFixture()
	other.Hash, other.BindingRef = hashString("other"), "br1.b3RoZXJvdGhlcm90aGVyb3RoZXI"
	if err := repository.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	reused := command
	reused.OperationKey = OperationKey(other)
	if _, _, err := repository.ReserveAndLinkCommand(ctx, other.Hash, reused); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("command reused for another operation err=%v", err)
	}
	if stored, err := repository.Get(ctx, other.Hash); err != nil || stored.LastCommandID != "" {
		t.Errorf("refused reservation was linked: %+v err=%v", stored, err)
	}
}

// overtaken runs step before the named repository call, as another worker
// would between two calls of this one.
type overtaken struct {
	Repository
	reserve, update func()
}

func (r *overtaken) ReserveAndLinkCommand(ctx context.Context, hash string, value StoredCommand) (StoredCommand, bool, error) {
	if step := r.reserve; step != nil {
		r.reserve = nil
		step()
	}
	return r.Repository.ReserveAndLinkCommand(ctx, hash, value)
}

func (r *overtaken) UpdateCommand(ctx context.Context, hash string, update func(*StoredCommand) error) (StoredCommand, error) {
	if step := r.update; step != nil {
		r.update = nil
		step()
	}
	return r.Repository.UpdateCommand(ctx, hash, update)
}

func TestInteractionWorkersOvertakingEachOther(t *testing.T) {
	t.Parallel()
	accept, decline := contract4competios.InteractionActionAcceptInvite, contract4competios.InteractionActionDeclineInvite
	for _, test := range []struct {
		name string
		// arrange returns the callback under test after wiring the race.
		arrange func(*testing.T, *Service, *overtaken, *fixtureSource, *time.Time, contract4competios.InteractionHandle) contract4competios.InteractionCallback
		want    contract4competios.InteractionOutcomeStatus
	}{
		{"same command reserved first", func(t *testing.T, s *Service, r *overtaken, _ *fixtureSource, _ *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			cb := callback(t, s, h, accept, "v1")
			r.reserve = func() { execute(t, s, cb) }
			return cb
		}, contract4competios.InteractionOutcomeCompleted},
		{"competing command reserved first", func(t *testing.T, s *Service, r *overtaken, _ *fixtureSource, _ *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			r.reserve = func() { execute(t, s, callback(t, s, h, decline, "v1")) }
			return callback(t, s, h, accept, "v1")
		}, contract4competios.InteractionOutcomeStale},
		// The slow worker's domain effect was already recovered and recorded at
		// an earlier time by a refresh; it must report that settled outcome.
		{"first worker finishes after recovery", func(t *testing.T, s *Service, r *overtaken, _ *fixtureSource, now *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			r.update = func() {
				if _, err := s.RefreshInteraction(context.Background(), resolveRequest(h)); err != nil {
					t.Error(err)
				}
				*now = now.Add(time.Minute)
			}
			return callback(t, s, h, accept, "v1")
		}, contract4competios.InteractionOutcomeCompleted},
		{"unexpired lease of a live worker", func(t *testing.T, s *Service, _ *overtaken, source *fixtureSource, _ *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			loseCommand(t, s, source, h)
			return callback(t, s, h, accept, "v1")
		}, contract4competios.InteractionOutcomeInFlight},
		{"lease renewed by another worker", func(t *testing.T, s *Service, r *overtaken, source *fixtureSource, now *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			loseCommand(t, s, source, h)
			*now = now.Add(time.Minute)
			r.update = func() { loseCommand(t, s, source, h) }
			return callback(t, s, h, accept, "v1")
		}, contract4competios.InteractionOutcomeInFlight},
		{"effect committed while the lease is taken", func(t *testing.T, s *Service, r *overtaken, source *fixtureSource, now *time.Time, h contract4competios.InteractionHandle) contract4competios.InteractionCallback {
			loseCommand(t, s, source, h)
			*now = now.Add(time.Minute)
			r.update = func() {
				stored, err := s.repository.Get(context.Background(), hashHandle(h))
				if err != nil {
					t.Error(err)
				}
				if _, err := source.ExecuteInteractionAction(context.Background(), Subject{}, stored, accept, stored.LastCommandID, "v1"); err != nil {
					t.Error(err)
				}
			}
			return callback(t, s, h, accept, "v1")
		}, contract4competios.InteractionOutcomeCompleted},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			service, repository, _, source, now := newFixture(t)
			race := &overtaken{Repository: repository}
			service.repository = race
			handle := issue(t, service, *now, accept, decline)
			value := test.arrange(t, service, race, source, now, handle)
			before, _ := source.calls()
			outcome := execute(t, service, value)
			if outcome.Status != test.want {
				t.Fatalf("outcome=%+v", outcome)
			}
			if after, _ := source.calls(); after > before+1 {
				t.Fatalf("domain effects %d -> %d", before, after)
			}
		})
	}
}

// loseCommand leaves an in-flight command whose worker never had an effect.
func loseCommand(t *testing.T, service *Service, source *fixtureSource, handle contract4competios.InteractionHandle) {
	t.Helper()
	source.failExecute = true
	outcome := execute(t, service, callback(t, service, handle, contract4competios.InteractionActionAcceptInvite, "v1"))
	source.failExecute = false
	clear(source.receipts)
	source.projection.ProjectionVersion = "v1"
	if outcome.Status != contract4competios.InteractionOutcomeInFlight {
		t.Errorf("lost command outcome=%+v", outcome)
	}
}

func TestResolveRefusesACorruptStoredInteraction(t *testing.T) {
	t.Parallel()
	service, repository, _, _, now := newFixture(t)
	handle := issue(t, service, *now, contract4competios.InteractionActionAcceptInvite)
	hash := hashHandle(handle)
	corrupt := repository.interactions[hash]
	corrupt.AllowedActions = nil
	repository.interactions[hash] = corrupt
	outcome, err := service.ResolveInteraction(context.Background(), resolveRequest(handle))
	if err != nil || outcome.Status != contract4competios.InteractionOutcomeValidation {
		t.Fatalf("outcome=%+v err=%v", outcome, err)
	}
}

type longCallbacks struct {
	contract4competios.TournamentSeriesInteractionApplication
}

func (longCallbacks) EncodeCallback(contract4competios.InteractionHandle, contract4competios.InteractionAction, string) (contract4competios.InteractionCallback, error) {
	return contract4competios.InteractionCallback{Data: strings.Repeat("x", callbackLimit+1)}, nil
}

func TestCardFacadeRefusesIncompleteRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if facade, err := NewTournamentSeriesCardFacade(nil, nil, nil); facade != nil || !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("facade=%v err=%v", facade, err)
	}
	facade, bindings, _ := newCardFacadeFixture(t)
	opened := openCard(t, facade)
	type openRequest = contract4competios.OpenTournamentSeriesCardRequest
	build := func() openRequest {
		return openRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}
	}
	checkMutations(t, build, func(request openRequest) bool {
		_, err := facade.OpenTournamentSeriesCard(ctx, request)
		return err == nil
	}, map[string]func(*openRequest){
		"no bot":          func(v *openRequest) { v.BotProfileID = "" },
		"slug and handle": func(v *openRequest) { v.LaunchHandle = opened.LaunchHandle },
		"unsafe slug":     func(v *openRequest) { v.SeriesSlug = "Winter Cup" },
	})
	if _, err := facade.RefreshTournamentSeriesCard(ctx, contract4competios.RefreshTournamentSeriesCardRequest{}); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("empty refresh err=%v", err)
	}
	read := bindings.read
	byHandle := build()
	byHandle.SeriesSlug, byHandle.LaunchHandle = "", opened.LaunchHandle
	card, err := facade.OpenTournamentSeriesCard(ctx, byHandle)
	if err != nil || card.LaunchHandle != opened.LaunchHandle || bindings.read != read+1 {
		t.Errorf("reopened=%+v err=%v reads=%d", card.LaunchHandle, err, bindings.read-read)
	}
	facade.interactions = longCallbacks{facade.interactions}
	if _, err := facade.OpenTournamentSeriesCard(ctx, build()); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("oversize callback err=%v", err)
	}
}

func TestSeriesProjectionSourceRefusals(t *testing.T) {
	t.Parallel()
	ctx, bot := context.Background(), contract4competios.BotProfileID("bot")
	source, proof := seriesSourceProof(t)
	call := func(source *SeriesProjectionSource) map[string]error {
		_, discover := source.DiscoverTournamentSeries(ctx, bot)
		_, edition := source.PublicTournamentEdition(ctx, bot, "crcc", "season-1")
		_, current := source.CurrentInteractionProjection(ctx, proof.Subject, proof.Interaction)
		_, execute := source.ExecuteInteractionAction(ctx, proof.Subject, proof.Interaction, proof.Action, "", proof.Version)
		_, _, find := source.FindInteractionCommand(ctx, proof.Subject, proof.Interaction, proof.Action, "", proof.Version)
		return map[string]error{"discover": discover, "edition": edition, "current": current, "execute": execute, "find": find}
	}
	for operation, err := range call(&SeriesProjectionSource{}) {
		if !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("uncomposed %s err=%v", operation, err)
		}
	}
	for operation, err := range call(source) {
		if composed := operation == "discover" || operation == "edition" || operation == "current"; composed != (err == nil) {
			t.Errorf("composed %s err=%v", operation, err)
		}
	}
	if _, found, err := source.FindInteractionCommand(ctx, proof.Subject, proof.Interaction, proof.Action, proof.CommandID, proof.Version); found || err != nil {
		t.Errorf("unexecuted command found=%v err=%v", found, err)
	}

	declined, err := source.ExecuteInteractionAction(ctx, proof.Subject, proof.Interaction, proof.Conflict, proof.CommandID, proof.Version)
	if err != nil || declined.CommitmentState != string(series.CommitmentDeclined) {
		t.Fatalf("declined=%+v err=%v", declined, err)
	}
	if _, _, err := source.FindInteractionCommand(ctx, proof.Subject, proof.Interaction, proof.Action, proof.CommandID, proof.Version); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("receipt of another action err=%v", err)
	}

	unavailable := errors.New("unavailable")
	broken := *source
	broken.Repository = failingSeriesReads{Repository: source.Repository, err: unavailable}
	if _, _, err := broken.FindInteractionCommand(ctx, proof.Subject, proof.Interaction, proof.Conflict, proof.CommandID, proof.Version); !errors.Is(err, unavailable) {
		t.Errorf("unreadable aggregate err=%v", err)
	}
	fixture := source.Bindings.(*seriesSourceFixture)
	for name, resolver := range map[string]SeriesCommandBindingResolver{
		"unavailable": bindingResolverFunc(func() (SeriesCommandBinding, error) { return SeriesCommandBinding{}, unavailable }),
		"impersonation": bindingResolverFunc(func() (SeriesCommandBinding, error) {
			binding := fixture.binding
			binding.CallerSubjectID = "someone-else"
			return binding, nil
		}),
	} {
		broken := *source
		broken.Bindings = resolver
		_, executeErr := broken.ExecuteInteractionAction(ctx, proof.Subject, proof.Interaction, proof.Conflict, proof.CommandID, proof.Version)
		_, _, findErr := broken.FindInteractionCommand(ctx, proof.Subject, proof.Interaction, proof.Conflict, proof.CommandID, proof.Version)
		if executeErr == nil || findErr == nil {
			t.Errorf("%s: execute err=%v find err=%v", name, executeErr, findErr)
		}
	}
}

type failingSeriesReads struct {
	series.Repository
	err error
}

func (r failingSeriesReads) Get(context.Context, series.SpaceID) (*series.Series, error) {
	return nil, r.err
}

type bindingResolverFunc func() (SeriesCommandBinding, error)

func (f bindingResolverFunc) ResolveSeriesCommandBinding(context.Context, Subject, StoredInteraction) (SeriesCommandBinding, error) {
	return f()
}

// wanderingSource answers a repeated command or its lookup differently.
type wanderingSource struct {
	ProjectionSource
	find bool
}

func (s wanderingSource) ExecuteInteractionAction(ctx context.Context, subject Subject, stored StoredInteraction, action contract4competios.InteractionAction, id, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	value, err := s.ProjectionSource.ExecuteInteractionAction(ctx, subject, stored, action, id, version)
	if !s.find {
		value.NextAction = <-wanderingAnswers
	}
	return value, err
}

func (s wanderingSource) FindInteractionCommand(ctx context.Context, subject Subject, stored StoredInteraction, action contract4competios.InteractionAction, id, version string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
	value, found, err := s.ProjectionSource.FindInteractionCommand(ctx, subject, stored, action, id, version)
	value.NextAction = "wandered"
	return value, found, err
}

var wanderingAnswers = make(chan string, 2)

func TestConformanceSuitesRefuseBadInputsAndSilentDefects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	source, proof := seriesSourceProof(t)
	if err := CheckProjectionSourceCommandConformance(ctx, nil, proof); err == nil {
		t.Error("source suite ran without a source")
	}
	wanderingAnswers <- "first"
	wanderingAnswers <- "second"
	for _, find := range []bool{false, true} {
		if err := CheckProjectionSourceCommandConformance(ctx, wanderingSource{source, find}, proof); err == nil {
			t.Errorf("accepted divergent answers, find=%v", find)
		}
	}
	if err := CheckRepositoryConformance(ctx, &MemoryRepository{}, nil); err == nil {
		t.Error("repository suite ran without a clock")
	}
	now := refusalNow
	if err := CheckRepositoryConformance(ctx, amnesiac{&MemoryRepository{Now: func() time.Time { return now }}}, &now); err == nil {
		t.Error("accepted reservations without a command")
	}
}

type amnesiac struct{ Repository }

func (amnesiac) ReserveAndLinkCommand(context.Context, string, StoredCommand) (StoredCommand, bool, error) {
	return StoredCommand{}, true, nil
}

func TestPersonalBracketPositions(t *testing.T) {
	t.Parallel()
	binding := TournamentBinding{SeriesSlug: "winter-cup", EditionSlug: "season-1"}
	state := &CompetiosTournamentPersonalState{battleNavigation: personalBattleIssuer{}}
	pairing := func(status competios.ContestStatus, battle bool) competios.EntryBracketPosition {
		position := competios.EntryBracketPosition{Kind: competios.EntryBracketPositionPairing, Contest: competios.Contest{Status: status}}
		if battle {
			position.Contest.ExecutionBinding = &competios.ExecutionBinding{}
		}
		return position
	}
	for _, test := range []struct {
		position competios.EntryBracketPosition
		next     string // empty when refused
	}{
		{competios.EntryBracketPosition{Kind: competios.EntryBracketPositionBye}, "awaiting-opponent"},
		{competios.EntryBracketPosition{Kind: competios.EntryBracketPositionChampion}, "open-history"},
		{competios.EntryBracketPosition{Kind: "lost"}, ""},
		{pairing(competios.ContestStatusPending, false), "awaiting-opponent"},
		{pairing(competios.ContestStatusReady, false), "awaiting-battle"},
		{pairing(competios.ContestStatusReady, true), "open-pairing"},
		{pairing(competios.ContestStatusStarted, true), "open-pairing"},
		{pairing(competios.ContestStatusStarted, false), ""},
		{pairing(competios.ContestStatusAwaitingTiebreak, true), "awaiting-tiebreak"},
		{pairing(competios.ContestStatusAwaitingTiebreak, false), ""},
		{pairing(competios.ContestStatusAwaitingAdjudication, false), "awaiting-adjudication"},
		{pairing(competios.ContestStatusCompleted, true), ""},
	} {
		var got TournamentPersonalState
		err := state.applyBracketPosition(context.Background(), binding, "competition", &test.position, &got)
		if (err == nil) != (test.next != "") || got.NextAction != test.next {
			t.Errorf("%+v: next=%q err=%v", test.position, got.NextAction, err)
		}
		hasBattle := got.Pairing != nil && got.Pairing.Battle.OpaqueRef != ""
		if hasBattle != (test.position.Contest.ExecutionBinding != nil) {
			t.Errorf("%+v: pairing=%+v", test.position, got.Pairing)
		}
	}
}

func TestCreatorStandingRefusesInconsistentRosters(t *testing.T) {
	t.Parallel()
	const record, relation = "record", "relation"
	bound := func(id competios.EventRosterID) competios.EventRosterSnapshot {
		return competios.EventRosterSnapshot{ID: id, ParticipantID: "party", Members: []competios.EventRosterMember{{UserID: "ann", CreatorProgrammeRecordID: record}, {UserID: "bob", QualificationRelationID: relation}}}
	}
	other := bound("other")
	other.Members = other.Members[:1]
	state := &competios.QualificationState{EventRosters: competios.EventRosterBook{Snapshots: []competios.EventRosterSnapshot{other, bound("mine")}}}
	found, err := effectiveCreatorRoster(state, record, relation)
	if err != nil || found == nil || found.ID != "mine" {
		t.Fatalf("roster=%+v err=%v", found, err)
	}
	state.EventRosters.Snapshots = append(state.EventRosters.Snapshots, bound("again"))
	if found, err := effectiveCreatorRoster(state, record, relation); found != nil || err == nil {
		t.Fatalf("ambiguous roster=%+v err=%v", found, err)
	}

	entry := func(id competios.EntryID, users ...string) competios.Entry {
		value := competios.Entry{ID: id, ParticipantID: "party"}
		for _, user := range users {
			value.Roster = append(value.Roster, competios.RosterMember{UserID: user})
		}
		return value
	}
	for name, test := range map[string]struct {
		entries []competios.Entry
		want    competios.EntryID
	}{
		"matching":      {[]competios.Entry{entry("one", "bob", "ann")}, "one"},
		"absent":        {nil, ""},
		"entered twice": {[]competios.Entry{entry("one", "ann", "bob"), entry("two", "ann", "bob")}, ""},
		"shorter":       {[]competios.Entry{entry("one", "ann")}, ""},
		"substituted":   {[]competios.Entry{entry("one", "ann", "eve")}, ""},
	} {
		got, err := rosterEntry(&competios.Competition{Entries: test.entries}, bound("mine"))
		if got.ID != test.want || (err == nil) != (test.want != "") {
			t.Errorf("%s: entry=%q err=%v", name, got.ID, err)
		}
	}
}

func TestProductionAdaptersRefuseIncompleteUse(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), refusalNow
	config := productionCardConfig(t, &now, &productionAuthorityFixture{})
	defaulted := config
	defaulted.Now, defaulted.Random = nil, nil
	if card, err := NewProductionTournamentSeriesCard(defaulted); err != nil || card.service.now().IsZero() {
		t.Fatalf("default clock err=%v", err)
	}
	card, err := NewProductionTournamentSeriesCard(config)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := card.Application.OpenTournamentSeriesCard(ctx, productionOpenRequest())
	if err != nil {
		t.Fatal(err)
	}
	port := productionCardBindingPort{runtime: card.service.source.(*SeriesProjectionSource).Reader.(productionProjectionReader).runtime}
	battle := ResolveTournamentBattleNavigationRequest{BotProfileID: "bot-a", Subject: productionSubject, LaunchHandle: "unknown", Target: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle}}
	navigation := personalBattleNavigation(t, config, config.CompetitionRepository, config.QualificationRepository)
	personal := &CompetiosTournamentPersonalState{}
	creators, err := NewCompetiosTournamentCreatorResolver(failingSeriesReads{err: errors.New("unavailable")})
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"bind without series": func() error {
			_, err := port.BindTournamentSeriesCard(ctx, TournamentSeriesCardBindingRequest{})
			return err
		},
		"present without handle": func() error {
			_, err := port.PresentationForTournamentSeriesCard(ctx, TournamentSeriesCardPresentationRequest{})
			return err
		},
		"present on another surface": func() error {
			_, err := port.PresentationForTournamentSeriesCard(ctx, TournamentSeriesCardPresentationRequest{BotProfileID: "bot-a", Subject: productionSubject, LaunchHandle: opened.LaunchHandle, Surface: contract4competios.InteractionSurfaceWeb})
			return err
		},
		"empty battle request": func() error {
			_, err := card.ResolveTournamentBattleNavigation(ctx, ResolveTournamentBattleNavigationRequest{})
			return err
		},
		"battle for an unknown card": func() error {
			_, err := card.ResolveTournamentBattleNavigation(ctx, battle)
			return err
		},
		"unkeyed battle navigation": func() error {
			_, err := NewCompetiosTournamentBattleNavigation(nil, config.EditionRepository, config.CompetitionRepository, config.QualificationRepository)
			return err
		},
		"battle without execution": func() error {
			_, err := navigation.IssueTournamentBattleNavigation(ctx, TournamentBinding{}, "competition", "contest", nil)
			return err
		},
		"battle target of another kind": func() error {
			_, err := navigation.ResolveTournamentBattleNavigation(ctx, TournamentBinding{}, contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationSeries})
			return err
		},
		"uncomposed personal state": func() error {
			_, err := personal.PersonalTournamentState(ctx, TournamentBinding{}, nil)
			return err
		},
		"anonymous creator": func() error {
			_, err := creators.ResolveTournamentCreator(ctx, Subject{}, "space", "edition")
			return err
		},
		"unreadable creator": func() error {
			_, err := creators.ResolveTournamentCreator(ctx, Subject{PrincipalRef: "ann"}, "space", "edition")
			return err
		},
		"reused sealing key too short": func() error {
			short := config
			short.IdentityKey = bytes.Repeat([]byte{1}, 31)
			_, err := NewProductionTournamentSeriesCard(short)
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s err=%v", name, err)
		}
	}
}

type revisionlessPersonalState struct{}

func (revisionlessPersonalState) PersonalTournamentState(context.Context, TournamentBinding, *series.Series) (TournamentPersonalState, error) {
	return TournamentPersonalState{}, nil
}

type unavailableBinder struct{}

func (unavailableBinder) BindIdentity(context.Context, Subject) (IdentityDigest, IdentityDigest, error) {
	return "", "", errors.New("unavailable")
}

func TestProductionCardRefusesDriftedSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	refresh := func(card *ProductionTournamentCard, handle contract4competios.TournamentLaunchHandle) error {
		_, err := card.Application.RefreshTournamentSeriesCard(ctx, contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: productionSubject, LaunchHandle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
		return err
	}
	open := func(card *ProductionTournamentCard, _ contract4competios.TournamentLaunchHandle) error {
		_, err := card.Application.OpenTournamentSeriesCard(ctx, productionOpenRequest())
		return err
	}
	runtime := func(card *ProductionTournamentCard) *productionRuntime {
		return card.service.source.(*SeriesProjectionSource).Reader.(productionProjectionReader).runtime
	}
	for _, test := range []struct {
		name      string
		configure func(*ProductionTournamentCardConfig)
		drift     func(*ProductionTournamentCard)
		run       func(*ProductionTournamentCard, contract4competios.TournamentLaunchHandle) error
	}{
		{name: "series without a card", run: func(card *ProductionTournamentCard, _ contract4competios.TournamentLaunchHandle) error {
			request := productionOpenRequest()
			request.SeriesSlug = "summer-cup"
			_, err := card.Application.OpenTournamentSeriesCard(ctx, request)
			return err
		}},
		{name: "superseded terms", run: open, configure: func(c *ProductionTournamentCardConfig) {
			c.Presentations = append([]TournamentCardPresentationConfig(nil), c.Presentations...)
			c.Presentations[0].ParticipationRequirementsVersion = "terms-v2"
		}},
		{name: "identity unavailable", run: open, drift: func(card *ProductionTournamentCard) { card.registry.binder = unavailableBinder{} }},
		{name: "personal state without revision", run: refresh, configure: func(c *ProductionTournamentCardConfig) { c.PersonalState = revisionlessPersonalState{} }},
		{name: "creator left the series", run: refresh, drift: func(card *ProductionTournamentCard) {
			if _, err := runtime(card).seriesRepository.Update(ctx, "space-private-id", func(value *series.Series) error {
				clear(value.Applications)
				return nil
			}); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			now := refusalNow
			config := productionCardConfig(t, &now, &productionAuthorityFixture{})
			clean, err := NewProductionTournamentSeriesCard(config)
			if err != nil {
				t.Fatal(err)
			}
			opened, err := clean.Application.OpenTournamentSeriesCard(ctx, productionOpenRequest())
			if err != nil {
				t.Fatal(err)
			}
			if test.configure != nil {
				test.configure(&config)
			}
			card, err := NewProductionTournamentSeriesCard(config)
			if err != nil {
				t.Fatal(err)
			}
			if test.drift != nil {
				test.drift(card)
			}
			if err := test.run(card, opened.LaunchHandle); !errors.Is(err, ErrInvalidInteraction) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestSealedBindingDoesNotOutliveItsCardConfiguration(t *testing.T) {
	t.Parallel()
	now, key := refusalNow, bytes.Repeat([]byte{4}, 32)
	first, binder := productionRegistry(t, &now, key, &productionAuthorityFixture{})
	subject, _, ref := productionBinding(t, first, now)
	next, err := NewSealedTournamentBindingRegistry(key, binder, &productionAuthorityFixture{}, []TournamentCardPresentationConfig{{SeriesSlug: "winter-cup", EditionSlug: "season-2", ParticipationRequirementsVersion: "terms-v1", FormatSummary: "Knockout", PublishedTimeline: "Applications open"}}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.open(ref); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("opened a binding of the replaced edition: %v", err)
	}
	reader := productionProjectionReader{runtime: &productionRuntime{registry: next}}
	if _, err := reader.CurrentInteractionProjection(context.Background(), subject, StoredInteraction{BindingRef: ref}); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("projected a replaced binding: %v", err)
	}
}

func TestCreatorStandingRefusesForeignQualification(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), refusalNow
	config := productionCardConfig(t, &now, &productionAuthorityFixture{})
	registry, _ := productionRegistry(t, &now, config.BindingKey, &productionAuthorityFixture{})
	_, binding, _ := productionBinding(t, registry, now)
	competitions, qualifications := memoryrepo.New(), memoryrepo.NewQualificationRepository()
	competition, _ := launchedBattleCompetition(t, competitions, now)
	bindBattleCreator(t, qualifications, competition, binding, now)
	standing, err := resolveCreatorStanding(ctx, qualifications, competition, binding)
	if err != nil || standing.position == nil {
		t.Fatalf("standing=%+v err=%v", standing, err)
	}
	withoutEntry := *competition
	withoutEntry.Entries = nil
	if standing, err := resolveCreatorStanding(ctx, qualifications, &withoutEntry, binding); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("roster without an entry: standing=%+v err=%v", standing, err)
	}

	// The programme record is this creator's, but it qualified another user.
	foreign := memoryrepo.NewQualificationRepository()
	service, err := competios.NewQualificationService(foreign, battleQualificationAuthority{}, battleQualificationEvidence{}, battleQualificationMirror{}, battleQualificationContests{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AssignQualifiedChampion(ctx, competios.QualificationCommand{CommandID: "qualify", RelationID: "relation", TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID), CreatorUserID: "someone-else", ChampionUserID: "champion", Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "external-evidence", ManualReason: "verified"}, RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority"}, now); err != nil {
		t.Fatal(err)
	}
	if standing, err := resolveCreatorStanding(ctx, foreign, competition, binding); !errors.Is(err, ErrInvalidInteraction) {
		t.Errorf("another user's relation: standing=%+v err=%v", standing, err)
	}
}
