package seriesinteraction

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var productionSubject = contract4competios.InteractionSubject{PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}

func productionOpenRequest() contract4competios.OpenTournamentSeriesCardRequest {
	return contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: productionSubject, SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}
}

// faultyProductionConfig puts every port of a production composition behind
// the script, including the repository its Series service reads.
func faultyProductionConfig(t *testing.T, config ProductionTournamentCardConfig, script *faulttest.Script) ProductionTournamentCardConfig {
	t.Helper()
	ports := faultyProduction{Repository: config.SeriesRepository, editions: config.EditionRepository, authority: config.Authority, creators: config.Creators, personal: config.PersonalState, script: script}
	service, err := series.NewService(ports, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space-private-id": true}}, &seriestest.Authority{}, &seriestest.Associations{Official: map[series.SpaceID]bool{"space-private-id": true}}, &seriestest.Editions{Capacity: 8, TermsVersion: "terms-v1"}, config.Now)
	if err != nil {
		t.Fatal(err)
	}
	random := config.Random
	config.SeriesService, config.SeriesRepository, config.EditionRepository, config.Authority = service, ports, ports, ports
	config.CompetitionRepository = faultyCompetitions{Repository: config.CompetitionRepository, script: script}
	config.QualificationRepository = faultyQualifications{QualificationRepository: config.QualificationRepository, script: script}
	config.InteractionRepository = faultyInteractions{Repository: config.InteractionRepository, script: script}
	config.Random = readerFunc(func(p []byte) (int, error) {
		n, err := random.Read(p)
		if err = script.Result("random", err); err != nil {
			n = 0
		}
		return n, err
	})
	if config.Creators != nil {
		config.Creators = ports
	}
	if config.PersonalState != nil {
		config.PersonalState = ports
	}
	return config
}

func TestProductionCardNeverSucceedsAfterAPortFault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, test := range []struct {
		name string
		run  func(card *ProductionTournamentCard, handle contract4competios.TournamentLaunchHandle) error
	}{
		{"open", func(card *ProductionTournamentCard, _ contract4competios.TournamentLaunchHandle) error {
			_, err := card.Application.OpenTournamentSeriesCard(ctx, productionOpenRequest())
			return err
		}},
		{"refresh", func(card *ProductionTournamentCard, handle contract4competios.TournamentLaunchHandle) error {
			_, err := card.Application.RefreshTournamentSeriesCard(ctx, contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: productionSubject, LaunchHandle: handle, Surface: contract4competios.InteractionSurfaceTelegram})
			return err
		}},
		{"discover", func(card *ProductionTournamentCard, _ contract4competios.TournamentLaunchHandle) error {
			values, err := card.service.DiscoverTournamentSeries(ctx, contract4competios.TournamentSeriesDiscoveryRequest{BotProfileID: "bot-a"})
			if err == nil && (len(values) != 1 || values[0].Slug != "winter-cup" || !values[0].Official) {
				t.Errorf("discovered=%+v", values)
			}
			return err
		}},
		{"edition", func(card *ProductionTournamentCard, _ contract4competios.TournamentLaunchHandle) error {
			value, err := card.service.GetPublicTournamentEdition(ctx, contract4competios.TournamentEditionRequest{BotProfileID: "bot-a", SeriesSlug: "winter-cup", EditionSlug: "season-1"})
			if err == nil && (value.Name != "Season One" || value.MaximumParties != 8) {
				t.Errorf("edition=%+v", value)
			}
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
				now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
				config := productionCardConfig(t, &now, &productionAuthorityFixture{})
				clean, err := NewProductionTournamentSeriesCard(config)
				if err != nil {
					t.Fatal(err)
				}
				opened, err := clean.Application.OpenTournamentSeriesCard(ctx, productionOpenRequest())
				if err != nil {
					t.Fatal(err)
				}
				card, err := NewProductionTournamentSeriesCard(faultyProductionConfig(t, config, script))
				if err != nil {
					t.Fatal(err)
				}
				return test.run(card, opened.LaunchHandle)
			})
		})
	}
	t.Run("unknown edition", func(t *testing.T) {
		now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
		card, err := NewProductionTournamentSeriesCard(productionCardConfig(t, &now, &productionAuthorityFixture{}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := card.service.GetPublicTournamentEdition(ctx, contract4competios.TournamentEditionRequest{BotProfileID: "bot-a", SeriesSlug: "winter-cup", EditionSlug: "season-2"}); !errors.Is(err, ErrInvalidInteraction) {
			t.Fatalf("err=%v", err)
		}
	})
}

// storedProductionInteraction is the durable row for productionBinding.
func storedProductionInteraction(binding TournamentBinding, ref contract4competios.BindingRef) StoredInteraction {
	return StoredInteraction{BotProfileID: binding.BotProfileID, PrincipalRef: binding.Principal, TelegramUserRef: binding.Telegram, Purpose: binding.Purpose, Surface: binding.Surface, OperationRef: binding.OperationRef, BindingRef: ref, ExpectedVersion: "v7", ExpiresAt: binding.ExpiresAt}
}

func TestBattleAndPersonalReadsNeverSucceedAfterAPortFault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type journey struct {
		registry *SealedTournamentBindingRegistry
		issuer   *CompetiosTournamentBattleNavigation
		personal *CompetiosTournamentPersonalState
		subject  Subject
		binding  TournamentBinding
		stored   StoredInteraction
		contest  competios.Contest
		target   contract4competios.TournamentNavigationTarget
		series   *series.Series
	}
	for _, test := range []struct {
		name string
		run  func(journey) error
	}{
		{"issue", func(j journey) error {
			_, err := j.issuer.IssueTournamentBattleNavigation(ctx, j.binding, "competition-private-id", j.contest.ID, j.contest.ExecutionBinding)
			return err
		}},
		{"resolve", func(j journey) error {
			resolved, err := j.registry.ResolveTournamentBattleNavigation(ctx, j.subject, j.stored, j.target)
			if err == nil && resolved.BattleID != string(j.contest.ExecutionBinding.Receipt.ProviderInstanceID) {
				t.Errorf("resolved=%+v", resolved)
			}
			return err
		}},
		{"validate", func(j journey) error {
			return j.registry.ValidatePersonalNavigation(ctx, j.subject, j.stored, j.target)
		}},
		{"personal", func(j journey) error {
			state, err := j.personal.PersonalTournamentState(ctx, j.binding, j.series)
			if err == nil && (state.Pairing == nil || state.Pairing.Battle != j.target) {
				t.Errorf("personal=%+v", state)
			}
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
				now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
				config := productionCardConfig(t, &now, &productionAuthorityFixture{})
				competitions, qualifications := memoryrepo.New(), memoryrepo.NewQualificationRepository()
				competition, contest := launchedBattleCompetition(t, competitions, now)
				registry, _ := productionRegistry(t, &now, config.BindingKey, config.Authority)
				subject, binding, ref := productionBinding(t, registry, now)
				bindBattleCreator(t, qualifications, competition, binding, now)
				clean := personalBattleNavigation(t, config, competitions, qualifications)
				opaque, err := clean.IssueTournamentBattleNavigation(ctx, binding, competition.ID, contest.ID, contest.ExecutionBinding)
				if err != nil {
					t.Fatal(err)
				}
				aggregate, err := config.SeriesRepository.Get(ctx, binding.SpaceID)
				if err != nil {
					t.Fatal(err)
				}
				config.EditionRepository = faultyProduction{editions: config.EditionRepository, script: script}
				faultyCompetitions := faultyCompetitions{Repository: competitions, script: script}
				faultyQualifications := faultyQualifications{QualificationRepository: qualifications, script: script}
				issuer := personalBattleNavigation(t, config, faultyCompetitions, faultyQualifications)
				registry.battleNavigation = issuer
				personal, err := NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{Editions: config.EditionRepository, Competitions: faultyCompetitions, Qualifications: faultyQualifications, BattleNavigation: issuer})
				if err != nil {
					t.Fatal(err)
				}
				return test.run(journey{registry: registry, issuer: issuer, personal: personal, subject: subject, binding: binding, stored: storedProductionInteraction(binding, ref), contest: contest, series: aggregate,
					target: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: "winter-cup", EditionSlug: "season-1", OpaqueRef: opaque}})
			})
		})
	}
}

func TestSealedBindingRegistryRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	binder, err := NewHMACIdentityBinder(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	valid := TournamentCardPresentationConfig{SeriesSlug: "winter-cup", EditionSlug: "season-1", ParticipationRequirementsVersion: "terms-v1", FormatSummary: "Knockout", PublishedTimeline: "Applications open"}
	build := func(key []byte, random *bytes.Reader, configs ...TournamentCardPresentationConfig) (*SealedTournamentBindingRegistry, error) {
		if random == nil {
			return NewSealedTournamentBindingRegistry(key, binder, &productionAuthorityFixture{}, configs, func() time.Time { return now }, nil)
		}
		return NewSealedTournamentBindingRegistry(key, binder, &productionAuthorityFixture{}, configs, func() time.Time { return now }, random)
	}
	key := bytes.Repeat([]byte{2}, 32)
	unnamed, undated := valid, valid
	unnamed.SeriesSlug = "Not A Slug"
	undated.PublishedDeadline = &time.Time{}
	for name, refused := range map[string]func() (*SealedTournamentBindingRegistry, error){
		"weaker AES key": func() (*SealedTournamentBindingRegistry, error) { return build(key[:16], nil, valid) },
		"no series":      func() (*SealedTournamentBindingRegistry, error) { return build(key, nil) },
		"repeated":       func() (*SealedTournamentBindingRegistry, error) { return build(key, nil, valid, valid) },
		"bad slug":       func() (*SealedTournamentBindingRegistry, error) { return build(key, nil, unnamed) },
		"zero deadline":  func() (*SealedTournamentBindingRegistry, error) { return build(key, nil, undated) },
	} {
		if registry, err := refused(); registry != nil || !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s: registry=%v err=%v", name, registry, err)
		}
	}

	deadline := time.Date(2026, 8, 9, 14, 0, 0, 0, time.FixedZone("CEST", 2*3600))
	dated := valid
	dated.PublishedDeadline = &deadline
	registry, err := build(key, nil, dated)
	if err != nil {
		t.Fatal(err)
	}
	config, err := registry.config("winter-cup")
	if err != nil || config.PublishedDeadline.Location() != time.UTC || !config.PublishedDeadline.Equal(deadline) {
		t.Fatalf("config=%+v err=%v", config, err)
	}
	if copied := cloneDeadline(config.PublishedDeadline); copied == config.PublishedDeadline || !copied.Equal(deadline) {
		t.Fatalf("deadline=%v shared=%v", copied, copied == config.PublishedDeadline)
	}
	if _, err := registry.config("summer-cup"); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("unconfigured series err=%v", err)
	}

	// Without an injected source the system one makes every reference unique.
	subject, binding, first := productionBinding(t, registry, now)
	second, err := registry.issue(context.Background(), subject, binding)
	if err != nil || second == first {
		t.Fatalf("nonce reuse: first=%q second=%q err=%v", first, second, err)
	}

	for name, mutate := range map[string]func(*Subject, *TournamentBinding){
		"other bot":        func(s *Subject, _ *TournamentBinding) { s.BotProfileID = "bot-b" },
		"other principal":  func(s *Subject, _ *TournamentBinding) { s.PrincipalRef = "principal-b" },
		"missing creator":  func(_ *Subject, b *TournamentBinding) { b.CreatorID = "" },
		"oversize payload": func(_ *Subject, b *TournamentBinding) { b.CreatorID = series.CreatorID(strings.Repeat("c", 1100)) },
	} {
		changedSubject, changed := subject, binding
		mutate(&changedSubject, &changed)
		if ref, err := registry.issue(context.Background(), changedSubject, changed); ref != "" || !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s: ref=%q err=%v", name, ref, err)
		}
	}
	drained, err := build(key, bytes.NewReader(nil), valid)
	if err != nil {
		t.Fatal(err)
	}
	if ref, err := drained.issue(context.Background(), subject, binding); ref != "" || err == nil {
		t.Fatalf("issued %q without randomness", ref)
	}
}

func TestSealedBindingRejectsForeignPlaintextAndStoredSubstitution(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	registry, _ := productionRegistry(t, &now, bytes.Repeat([]byte{3}, 32), &productionAuthorityFixture{})
	subject, binding, ref := productionBinding(t, registry, now)
	for name, reference := range map[string]contract4competios.BindingRef{"not sealed": testBindingRef(), "not base64": "br2." + contract4competios.BindingRef(strings.Repeat("!", 60))} {
		if _, err := registry.open(reference); !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s err=%v", name, err)
		}
	}
	for name, plaintext := range map[string]string{"garbage": "not json", "no version": `{}`} {
		reference, err := registry.seal([]byte(plaintext))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.open(reference); !errors.Is(err, ErrInvalidInteraction) {
			t.Errorf("%s err=%v", name, err)
		}
	}

	stored := storedProductionInteraction(binding, ref)
	resolved, err := registry.ResolveSeriesCommandBinding(ctx, subject, stored)
	want := SeriesCommandBinding{SpaceID: "space-private-id", CreatorID: "creator-private-id", EditionID: "edition-private-id", CallerSubjectID: "creator-private-id", ExpectedVersion: 7}
	if err != nil || resolved != want {
		t.Fatalf("command binding=%+v err=%v", resolved, err)
	}
	revoked := stored
	revoked.RevokedAt = now
	if _, err := registry.ResolveSeriesCommandBinding(ctx, subject, revoked); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("revoked binding err=%v", err)
	}
	battle := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: "winter-cup", EditionSlug: "season-1", OpaqueRef: "nav1.MDEyMzQ1Njc4OWFiY2RlZg"}
	if err := registry.ValidatePersonalNavigation(ctx, subject, stored, battle); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("battle without navigation port err=%v", err)
	}
	elsewhere := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEdition, SeriesSlug: "winter-cup", EditionSlug: "season-2"}
	if err := registry.ValidatePersonalNavigation(ctx, subject, stored, elsewhere); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("other edition err=%v", err)
	}
}

func TestProjectionRevisionsRequireRevisionedSources(t *testing.T) {
	t.Parallel()
	personal := contract4competios.PersonalTournamentStatusProjection{}
	for name, call := range map[string]func() (string, error){
		"unversioned series": func() (string, error) {
			return publicPresentationVersion(0, 1, contract4competios.TournamentSeriesCardPresentation{})
		},
		"negative competition": func() (string, error) {
			return publicPresentationVersion(1, -1, contract4competios.TournamentSeriesCardPresentation{})
		},
		"no source revision": func() (string, error) { return personalProjectionVersion(1, "", "u1_x", personal) },
		"unencodable":        func() (string, error) { return projectionRevision("x", func() {}) },
	} {
		if version, err := call(); version != "" || err == nil {
			t.Errorf("%s: version=%q err=%v", name, version, err)
		}
	}
	var unsupported *json.UnsupportedTypeError
	if _, err := projectionRevision("x", func() {}); !errors.As(err, &unsupported) {
		t.Errorf("encoding err=%v", err)
	}
	if _, err := presentCard(series.PublicSeriesProjection{}, &series.Series{Version: 1}, series.Edition{}, &competios.Competition{Format: competios.Format{Kind: "unknown"}}, TournamentCardPresentationConfig{}); err == nil {
		t.Error("presented a competition without a known format")
	}
}
