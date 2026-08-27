package seriesinteraction

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type productionAuthorityFixture struct{ denied bool }

func (a *productionAuthorityFixture) AuthorizeTournamentSeriesInteraction(context.Context, Subject, series.SpaceID, series.EditionID, contract4competios.BotProfileID, contract4competios.InteractionSurface, contract4competios.InteractionPurpose) error {
	if a.denied {
		return ErrInvalidInteraction
	}
	return nil
}

func productionRegistry(t *testing.T, now *time.Time, key []byte, authority TournamentInteractionAuthority) (*SealedTournamentBindingRegistry, *HMACIdentityBinder) {
	t.Helper()
	binder, err := NewHMACIdentityBinder([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewSealedTournamentBindingRegistry(key, binder, authority, []TournamentCardPresentationConfig{{SeriesSlug: "winter-cup", EditionSlug: "season-1", ParticipationRequirementsVersion: "terms-v1", FormatSummary: "Knockout", PublishedTimeline: "Applications open"}}, func() time.Time { return *now }, bytes.NewReader(bytes.Repeat([]byte{7}, 256)))
	if err != nil {
		t.Fatal(err)
	}
	return registry, binder
}

func productionBinding(t *testing.T, registry *SealedTournamentBindingRegistry, now time.Time) (Subject, TournamentBinding, contract4competios.BindingRef) {
	t.Helper()
	subject := Subject{BotProfileID: "bot-a", PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}
	principal, telegram, err := registry.binder.BindIdentity(context.Background(), subject)
	if err != nil {
		t.Fatal(err)
	}
	binding := TournamentBinding{OperationRef: "op2.MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmM", BotProfileID: subject.BotProfileID, Principal: principal, Telegram: telegram, Surface: contract4competios.InteractionSurfaceTelegram, Purpose: contract4competios.InteractionPurposePersonalStatus, SpaceID: "space-private-id", CreatorID: "creator-private-id", EditionID: "edition-private-id", SeriesSlug: "winter-cup", EditionSlug: "season-1", ParticipationRequirementsVersion: "terms-v1", ExpectedVersion: 7, ExpiresAt: now.Add(time.Hour).UTC()}
	ref, err := registry.issue(context.Background(), subject, binding)
	if err != nil {
		t.Fatal(err)
	}
	return subject, binding, ref
}

func TestSealedTournamentBindingRejectsTamperWrongKeyIdentityPurposeAndExpiry(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	key := []byte("abcdefghijklmnopqrstuvwxyz012345")
	registry, _ := productionRegistry(t, &now, key, authority)
	subject, binding, ref := productionBinding(t, registry, now)
	if strings.Contains(string(ref), "space-private-id") || strings.Contains(string(ref), "creator-private-id") || strings.Contains(string(ref), "terms-v1") {
		t.Fatalf("sealed reference leaked a raw ID: %q", ref)
	}
	if err := registry.ValidateBinding(context.Background(), subject, binding.OperationRef, ref, binding.Purpose); err != nil {
		t.Fatalf("valid sealed reference: %v", err)
	}
	opened, err := registry.open(ref)
	if err != nil || opened.ParticipationRequirementsVersion != "terms-v1" || opened.ExpectedVersion != 7 {
		t.Fatalf("opened exact document/version = %+v, %v", opened, err)
	}
	tampered := ref[:len(ref)-1] + "A"
	if tampered == ref {
		tampered = ref[:len(ref)-1] + "B"
	}
	if err := registry.ValidateBinding(context.Background(), subject, binding.OperationRef, tampered, binding.Purpose); err == nil {
		t.Fatal("tampered reference was accepted")
	}
	wrongKey, _ := productionRegistry(t, &now, []byte("9876543210zyxwvutsrqponmlkjihgfe"), authority)
	if err := wrongKey.ValidateBinding(context.Background(), subject, binding.OperationRef, ref, binding.Purpose); err == nil {
		t.Fatal("wrong key was accepted")
	}
	wrongBot := subject
	wrongBot.BotProfileID = "bot-b"
	if err := registry.ValidateBinding(context.Background(), wrongBot, binding.OperationRef, ref, binding.Purpose); err == nil {
		t.Fatal("wrong bot was accepted")
	}
	wrongUser := subject
	wrongUser.PrincipalRef = "principal-b"
	if err := registry.ValidateBinding(context.Background(), wrongUser, binding.OperationRef, ref, binding.Purpose); err == nil {
		t.Fatal("wrong subject was accepted")
	}
	if err := registry.ValidateBinding(context.Background(), subject, binding.OperationRef, ref, contract4competios.InteractionPurposeCommitment); err == nil {
		t.Fatal("wrong purpose was accepted")
	}
	now = now.Add(2 * time.Hour)
	if err := registry.ValidateBinding(context.Background(), subject, binding.OperationRef, ref, binding.Purpose); err == nil {
		t.Fatal("expired binding was accepted")
	}
}

func TestSealedTournamentBindingCrossInstanceStoredSurfaceAndDocumentFencing(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	key := []byte("abcdefghijklmnopqrstuvwxyz012345")
	first, _ := productionRegistry(t, &now, key, authority)
	second, _ := productionRegistry(t, &now, key, authority)
	subject, binding, ref := productionBinding(t, first, now)
	if err := second.ValidateBinding(context.Background(), subject, binding.OperationRef, ref, binding.Purpose); err != nil {
		t.Fatalf("shared-key instance did not read binding: %v", err)
	}
	stored := StoredInteraction{BotProfileID: binding.BotProfileID, PrincipalRef: binding.Principal, TelegramUserRef: binding.Telegram, Purpose: binding.Purpose, Surface: binding.Surface, OperationRef: binding.OperationRef, BindingRef: ref, ExpectedVersion: "v7", ExpiresAt: binding.ExpiresAt}
	if err := second.ValidateStoredBinding(context.Background(), subject, stored); err != nil {
		t.Fatalf("stored binding: %v", err)
	}
	stored.Surface = contract4competios.InteractionSurfaceWeb
	if err := second.ValidateStoredBinding(context.Background(), subject, stored); err == nil {
		t.Fatal("surface substitution was accepted")
	}
	stored.Surface = binding.Surface
	if err := second.ValidatePersonalNavigation(context.Background(), subject, stored, contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "other-v1"}); err == nil {
		t.Fatal("substituted document version was accepted")
	}
}

type productionProjectionFixture struct{}

func (productionProjectionFixture) DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	return nil, nil
}
func (productionProjectionFixture) PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error) {
	return contract4competios.PublicTournamentEditionProjection{}, nil
}
func (productionProjectionFixture) CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	return contract4competios.PersonalTournamentStatusProjection{ProjectionVersion: "v1"}, nil
}
func (productionProjectionFixture) ExecuteInteractionAction(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction, string, string) (contract4competios.PersonalTournamentStatusProjection, error) {
	return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
}
func (productionProjectionFixture) FindInteractionCommand(context.Context, Subject, StoredInteraction, contract4competios.InteractionAction, string, string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
	return contract4competios.PersonalTournamentStatusProjection{}, false, nil
}

func TestProductionAuthorityIsRecheckedBeforeRefresh(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	key := []byte("abcdefghijklmnopqrstuvwxyz012345")
	registry, binder := productionRegistry(t, &now, key, authority)
	subject, binding, ref := productionBinding(t, registry, now)
	repository := &MemoryRepository{Now: func() time.Time { return now }}
	service, err := New(repository, productionAuthority{registry: registry, authority: authority}, productionProjectionFixture{}, binder, registry, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	handle, err := service.IssueInteraction(context.Background(), contract4competios.IssueInteractionRequest{BotProfileID: binding.BotProfileID, Subject: contract4competios.InteractionSubject{PrincipalRef: subject.PrincipalRef, TelegramUserRef: subject.TelegramUserRef}, Purpose: binding.Purpose, Surface: binding.Surface, OperationRef: binding.OperationRef, BindingRef: ref, ExpectedVersion: "v7", ExpiresAt: binding.ExpiresAt})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	authority.denied = true
	outcome, err := service.ResolveInteraction(context.Background(), contract4competios.ResolveInteractionRequest{BotProfileID: binding.BotProfileID, Subject: contract4competios.InteractionSubject{PrincipalRef: subject.PrincipalRef, TelegramUserRef: subject.TelegramUserRef}, Handle: handle, Surface: binding.Surface})
	if err != nil || outcome.Status != contract4competios.InteractionOutcomeForbidden {
		t.Fatalf("authority loss outcome=%+v err=%v", outcome, err)
	}
}

type cardEditionFixture struct{ edition series.Edition }

func (f cardEditionFixture) GetEdition(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (series.Edition, error) {
	if spaceID != f.edition.SpaceID || editionID != f.edition.ID {
		return series.Edition{}, series.ErrEditionNotFound
	}
	return f.edition, nil
}
func (f cardEditionFixture) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	if spaceID != f.edition.SpaceID || slug != f.edition.Slug {
		return "", series.ErrEditionNotFound
	}
	return f.edition.ID, nil
}

type cardCreatorsFixture struct{}

func (cardCreatorsFixture) ResolveTournamentCreator(_ context.Context, subject Subject, _ series.SpaceID, _ series.EditionID) (series.CreatorID, error) {
	if subject.PrincipalRef != "principal-a" {
		return "", ErrInvalidInteraction
	}
	return "creator-private-id", nil
}

type mutatingCardCreatorResolver struct {
	repository series.Repository
	now        time.Time
}

func (r mutatingCardCreatorResolver) ResolveTournamentCreator(ctx context.Context, _ Subject, spaceID series.SpaceID, editionID series.EditionID) (series.CreatorID, error) {
	creatorID := series.CreatorID("creator-private-id")
	if _, err := r.repository.Update(ctx, spaceID, func(aggregate *series.Series) error {
		application := aggregate.Applications[creatorID]
		commitment := application.Commitments[editionID]
		commitment.State = series.CommitmentAccepted
		commitment.History = append(commitment.History, series.CommitmentFact{CommandID: "accept-between-reads", ActorID: string(creatorID), From: series.CommitmentInvited, To: series.CommitmentAccepted, At: r.now.Add(time.Minute)})
		application.Commitments[editionID] = commitment
		aggregate.Applications[creatorID] = application
		aggregate.Version++
		return nil
	}); err != nil {
		return "", err
	}
	return creatorID, nil
}

type cardPersonalFixture struct{}

func (cardPersonalFixture) PersonalTournamentState(context.Context, TournamentBinding, *series.Series) (TournamentPersonalState, error) {
	return TournamentPersonalState{SourceRevision: "source-v1"}, nil
}

func productionCardConfig(t *testing.T, now *time.Time, authority *productionAuthorityFixture) ProductionTournamentCardConfig {
	t.Helper()
	seriesRepository := seriesmemory.NewRepositoryWithClock(func() time.Time { return *now })
	aggregate := &series.Series{SpaceID: "space-private-id", Slug: "winter-cup", Name: "Winter Cup", Visibility: series.VisibilityPublic, ConfirmedCapacity: 8, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{"creator-private-id": {CreatorID: "creator-private-id", State: series.ApplicationApproved, Commitments: map[series.EditionID]series.Commitment{"edition-private-id": {State: series.CommitmentInvited, EditionID: "edition-private-id", RecipientID: "creator-private-id", TermsVersion: "terms-v1", History: []series.CommitmentFact{{CommandID: "invite", ActorID: "organiser", From: series.CommitmentNone, To: series.CommitmentInvited, At: *now}}}}}}, Commands: map[series.CommandID]series.CommandReceipt{}}
	if err := seriesRepository.Create(context.Background(), aggregate); err != nil {
		t.Fatal(err)
	}
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{aggregate.SpaceID: true}}
	seriesService, err := series.NewService(seriesRepository, spaces, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{aggregate.SpaceID: true}}, &seriestest.Editions{Capacity: 8, TermsVersion: "terms-v1"}, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	provenance := series.BootstrapProvenance{RootCommandID: "edition-root", StageCommandID: series.BootstrapStageCommandID("edition-root", series.BootstrapStageEdition), ActorID: "organiser", Stage: series.BootstrapStageEdition}
	reservation := series.ReferenceBootstrapAuthorityReservation{ProviderID: "spaces", ReservationID: "reservation", RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID, ActorID: provenance.ActorID, SpaceID: aggregate.SpaceID, Stage: provenance.Stage, Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Minute), ExpiresAt: now.Add(4 * time.Minute)}
	targetProvenance := series.BootstrapProvenance{RootCommandID: "target-root", StageCommandID: series.BootstrapStageCommandID("target-root", series.BootstrapStageCompetition), ActorID: "organiser", Stage: series.BootstrapStageCompetition}
	targetReservation := series.ReferenceBootstrapAuthorityReservation{ProviderID: "spaces", ReservationID: "target-reservation", RootCommandID: targetProvenance.RootCommandID, StageCommandID: targetProvenance.StageCommandID, ActorID: targetProvenance.ActorID, SpaceID: aggregate.SpaceID, Stage: targetProvenance.Stage, Revision: "revision", EvidenceID: "evidence", ReservedAt: now.Add(-time.Minute), ExpiresAt: now.Add(4 * time.Minute)}
	editions := cardEditionFixture{edition: series.Edition{SpaceID: aggregate.SpaceID, ID: "edition-private-id", Slug: "season-1", Name: "Season One", Created: series.EditionCreationAudit{Provenance: provenance, Authority: reservation}, Target: &series.EditionCompetitionBinding{CompetitionID: "competition-private-id", Provenance: targetProvenance, Authority: targetReservation}}}
	if err := series.ValidatePersistedEdition(editions.edition); err != nil {
		t.Fatalf("fixture edition: %v", err)
	}
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{ID: "competition-private-id", Name: "Season One", OwnerSpaceID: competios.SpaceID(aggregate.SpaceID), GameID: "game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindByeCapableKnockoutV1, KnockoutRounds: 3}, CreatedAt: *now})
	if err != nil {
		t.Fatal(err)
	}
	competitions := memoryrepo.New()
	if err := competitions.Create(context.Background(), competition); err != nil {
		t.Fatal(err)
	}
	return ProductionTournamentCardConfig{SeriesService: seriesService, SeriesRepository: seriesRepository, EditionRepository: editions, CompetitionRepository: competitions, QualificationRepository: memoryrepo.NewQualificationRepository(), InteractionRepository: &MemoryRepository{Now: func() time.Time { return *now }}, Authority: authority, Creators: cardCreatorsFixture{}, PersonalState: cardPersonalFixture{}, IdentityKey: []byte("0123456789abcdef0123456789abcdef"), BindingKey: []byte("abcdefghijklmnopqrstuvwxyz012345"), Presentations: []TournamentCardPresentationConfig{{SeriesSlug: "winter-cup", EditionSlug: "season-1", ParticipationRequirementsVersion: "terms-v1", FormatSummary: "Bye-capable knockout", PublishedTimeline: "Applications and qualifiers"}}, Now: func() time.Time { return *now }, Random: bytes.NewReader(bytes.Repeat([]byte{9}, 2048))}
}

func TestProductionTournamentCardFactoryJourneyIsSealedAndFenced(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	authority := &productionAuthorityFixture{}
	configured := productionCardConfig(t, &now, authority)
	assembled, err := NewProductionTournamentSeriesCard(configured)
	if err != nil {
		t.Fatal(err)
	}
	request := contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: contract4competios.InteractionSubject{PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}, SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}
	first, err := assembled.Application.OpenTournamentSeriesCard(context.Background(), request)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"space-private-id", "creator-private-id", "edition-private-id", "competition-private-id", "op2.", "br2."} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("exported card leaked %q: %s", private, encoded)
		}
	}
	var refreshCallback contract4competios.InteractionCallback
	for _, action := range first.Actions {
		if action.Kind == contract4competios.TournamentSeriesCardActionRefresh && action.Callback != nil {
			refreshCallback = *action.Callback
		}
	}
	callbackOutcome, err := assembled.service.ExecuteInteraction(context.Background(), contract4competios.ExecuteInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Surface: request.Surface, Callback: refreshCallback})
	if err != nil || callbackOutcome.Status != contract4competios.InteractionOutcomeCompleted || callbackOutcome.ProjectionVersion != first.Personal.ProjectionVersion {
		t.Fatalf("composite refresh callback outcome=%+v err=%v", callbackOutcome, err)
	}
	refresh := contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: request.Subject, LaunchHandle: first.LaunchHandle, Surface: contract4competios.InteractionSurfaceTelegram}
	second, err := assembled.Application.RefreshTournamentSeriesCard(context.Background(), refresh)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	third, err := assembled.Application.RefreshTournamentSeriesCard(context.Background(), refresh)
	if err != nil || !reflect.DeepEqual(second, third) {
		t.Fatalf("refresh deterministic=%v err=%v", reflect.DeepEqual(second, third), err)
	}
	stored, err := configured.InteractionRepository.Get(context.Background(), hashHandle(contract4competios.InteractionHandle(first.LaunchHandle)))
	if err != nil || !strings.HasPrefix(string(stored.BindingRef), "br2.") || stored.ExpectedVersion != "v1" {
		t.Fatalf("stored sealed binding=%+v err=%v", stored, err)
	}
	bound, err := assembled.registry.open(stored.BindingRef)
	if err != nil || bound.ParticipationRequirementsVersion != "terms-v1" || bound.ExpectedVersion != 1 {
		t.Fatalf("exact sealed binding=%+v err=%v", bound, err)
	}
	for _, mutate := range []func(*contract4competios.RefreshTournamentSeriesCardRequest){func(v *contract4competios.RefreshTournamentSeriesCardRequest) { v.BotProfileID = "bot-b" }, func(v *contract4competios.RefreshTournamentSeriesCardRequest) { v.Subject.PrincipalRef = "principal-b" }, func(v *contract4competios.RefreshTournamentSeriesCardRequest) {
		v.Surface = contract4competios.InteractionSurfaceWeb
	}} {
		bad := refresh
		mutate(&bad)
		if _, err := assembled.Application.RefreshTournamentSeriesCard(context.Background(), bad); err == nil {
			t.Fatal("identity/surface substitution was accepted")
		}
	}
	otherRegistry, _ := productionRegistry(t, &now, configured.BindingKey, authority)
	if err := otherRegistry.ValidateBinding(context.Background(), Subject{BotProfileID: "bot-a", PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}, stored.OperationRef, stored.BindingRef, stored.Purpose); err != nil {
		t.Fatalf("cross-instance key compatibility: %v", err)
	}
	authority.denied = true
	if _, err := assembled.Application.RefreshTournamentSeriesCard(context.Background(), refresh); err == nil {
		t.Fatal("authority loss was accepted on refresh")
	}
	authority.denied = false
	// A configured public series with broken durable state must fail discovery;
	// it must not silently disappear from the catalogue.
	broken := configured.Presentations[0]
	broken.EditionSlug = "missing-edition"
	assembled.registry.configs[broken.SeriesSlug] = broken
	reader := productionProjectionReader{runtime: &productionRuntime{seriesService: configured.SeriesService, seriesRepository: configured.SeriesRepository, editions: configured.EditionRepository, competitions: configured.CompetitionRepository, interactions: configured.InteractionRepository, registry: assembled.registry, authority: authority, creators: configured.Creators, now: configured.Now}, personal: configured.PersonalState}
	if _, err := reader.DiscoverTournamentSeries(context.Background(), "bot-a"); err == nil {
		t.Fatal("configured broken series was silently omitted from discovery")
	}
}

func TestProductionProjectionUsesMutationAfterCreatorResolution(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	configured := productionCardConfig(t, &now, &productionAuthorityFixture{})
	assembled, err := NewProductionTournamentSeriesCard(configured)
	if err != nil {
		t.Fatal(err)
	}
	request := contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "bot-a", Subject: contract4competios.InteractionSubject{PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}, SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}
	card, err := assembled.Application.OpenTournamentSeriesCard(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := configured.InteractionRepository.Get(context.Background(), hashHandle(contract4competios.InteractionHandle(card.LaunchHandle)))
	if err != nil {
		t.Fatal(err)
	}
	source := assembled.service.source.(*SeriesProjectionSource)
	reader := source.Reader.(productionProjectionReader)
	reader.runtime.creators = mutatingCardCreatorResolver{repository: configured.SeriesRepository, now: now}
	projection, err := reader.CurrentInteractionProjection(context.Background(), Subject{BotProfileID: "bot-a", PrincipalRef: "principal-a", TelegramUserRef: "telegram-a"}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if projection.CommitmentState != string(series.CommitmentAccepted) {
		t.Fatalf("stale pre-resolution commitment projected: %+v", projection)
	}
}

func TestProductionTournamentCardFactoryRejectsMissingPortsAndSecrets(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	base := productionCardConfig(t, &now, &productionAuthorityFixture{})
	for _, mutate := range []func(*ProductionTournamentCardConfig){
		func(v *ProductionTournamentCardConfig) { v.SeriesService = nil }, func(v *ProductionTournamentCardConfig) { v.SeriesRepository = nil }, func(v *ProductionTournamentCardConfig) { v.EditionRepository = nil }, func(v *ProductionTournamentCardConfig) { v.CompetitionRepository = nil }, func(v *ProductionTournamentCardConfig) { v.QualificationRepository = nil }, func(v *ProductionTournamentCardConfig) { v.InteractionRepository = nil }, func(v *ProductionTournamentCardConfig) { v.Authority = nil }, func(v *ProductionTournamentCardConfig) { v.IdentityKey = nil }, func(v *ProductionTournamentCardConfig) { v.BindingKey = nil }, func(v *ProductionTournamentCardConfig) { v.Presentations = nil },
	} {
		candidate := base
		mutate(&candidate)
		if _, err := NewProductionTournamentSeriesCard(candidate); err == nil {
			t.Fatal("factory accepted incomplete composition")
		}
	}
	defaults := base
	defaults.Creators = nil
	defaults.PersonalState = nil
	assembled, err := NewProductionTournamentSeriesCard(defaults)
	if err != nil {
		t.Fatalf("factory rejected Competios-owned default adapters: %v", err)
	}
	source := assembled.service.source.(*SeriesProjectionSource)
	reader := source.Reader.(productionProjectionReader)
	if assembled.registry.battleNavigation == nil {
		t.Fatal("factory did not install concrete battle navigation in registry")
	}
	if _, ok := reader.runtime.creators.(*CompetiosTournamentCreatorResolver); !ok {
		t.Fatalf("factory creator adapter=%T", reader.runtime.creators)
	}
	if _, ok := reader.personal.(*CompetiosTournamentPersonalState); !ok {
		t.Fatalf("factory personal adapter=%T", reader.personal)
	}
}

func TestCompositeProjectionVersionsCoverEveryAuthoritativeSource(t *testing.T) {
	presentation := contract4competios.TournamentSeriesCardPresentation{
		Series:                    contract4competios.PublicTournamentSeriesProjection{Slug: "winter-cup", Name: "Winter Cup", CurrentEdition: "season-1", Navigation: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationSeries, SeriesSlug: "winter-cup"}},
		Edition:                   contract4competios.PublicTournamentEditionProjection{Slug: "season-1", Name: "Season One", State: "enrolling", Bracket: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEdition, SeriesSlug: "winter-cup", EditionSlug: "season-1"}},
		ParticipationRequirements: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "terms-v1"},
		FormatSummary:             "Knockout", PublishedTimeline: "Applications open",
	}
	base, err := publicPresentationVersion(1, 1, presentation)
	if err != nil {
		t.Fatal(err)
	}
	variants := map[string]struct {
		seriesVersion      int64
		competitionVersion int64
		mutate             func(*contract4competios.TournamentSeriesCardPresentation)
	}{
		"series revision":      {seriesVersion: 2, competitionVersion: 1, mutate: func(*contract4competios.TournamentSeriesCardPresentation) {}},
		"competition revision": {seriesVersion: 1, competitionVersion: 2, mutate: func(*contract4competios.TournamentSeriesCardPresentation) {}},
		"edition": {seriesVersion: 1, competitionVersion: 1, mutate: func(value *contract4competios.TournamentSeriesCardPresentation) {
			value.Edition.Name = "Season One revised"
		}},
		"configured copy": {seriesVersion: 1, competitionVersion: 1, mutate: func(value *contract4competios.TournamentSeriesCardPresentation) {
			value.FormatSummary = "Knockout with byes"
		}},
	}
	for name, variant := range variants {
		t.Run(name, func(t *testing.T) {
			candidate := presentation
			variant.mutate(&candidate)
			got, err := publicPresentationVersion(variant.seriesVersion, variant.competitionVersion, candidate)
			if err != nil || got == base || !validVersion(got) {
				t.Fatalf("version=%q base=%q err=%v", got, base, err)
			}
		})
	}

	personal := contract4competios.PersonalTournamentStatusProjection{ApplicationState: "approved", CommitmentState: "confirmed", NextAction: "open-qualifier"}
	personalBase, err := personalProjectionVersion(1, "source-v1", base, personal)
	if err != nil {
		t.Fatal(err)
	}
	for name, version := range map[string]func() (string, error){
		"series":       func() (string, error) { return personalProjectionVersion(2, "source-v1", base, personal) },
		"competios":    func() (string, error) { return personalProjectionVersion(1, "source-v2", base, personal) },
		"presentation": func() (string, error) { return personalProjectionVersion(1, "source-v1", "u1_changed", personal) },
		"safe state": func() (string, error) {
			changed := personal
			changed.NextAction = "open-pairing"
			return personalProjectionVersion(1, "source-v1", base, changed)
		},
	} {
		t.Run("personal "+name, func(t *testing.T) {
			got, err := version()
			if err != nil || got == personalBase || !validVersion(got) {
				t.Fatalf("version=%q base=%q err=%v", got, personalBase, err)
			}
		})
	}
}
