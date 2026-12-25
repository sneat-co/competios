package seriesinteraction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type faultyInteractions struct {
	Repository
	script *faulttest.Script
}

func (r faultyInteractions) Create(ctx context.Context, value StoredInteraction) error {
	return r.script.Result("Create", r.Repository.Create(ctx, value))
}
func (r faultyInteractions) Get(ctx context.Context, hash string) (StoredInteraction, error) {
	value, err := r.Repository.Get(ctx, hash)
	return value, r.script.Result("Get", err)
}
func (r faultyInteractions) Update(ctx context.Context, hash string, update func(*StoredInteraction) error) (StoredInteraction, error) {
	value, err := r.Repository.Update(ctx, hash, update)
	return value, r.script.Result("Update", err)
}
func (r faultyInteractions) GetCommand(ctx context.Context, hash string) (StoredCommand, error) {
	value, err := r.Repository.GetCommand(ctx, hash)
	return value, r.script.Result("GetCommand", err)
}
func (r faultyInteractions) ReserveAndLinkCommand(ctx context.Context, hash string, value StoredCommand) (StoredCommand, bool, error) {
	command, created, err := r.Repository.ReserveAndLinkCommand(ctx, hash, value)
	return command, created, r.script.Result("ReserveAndLinkCommand", err)
}
func (r faultyInteractions) UpdateCommand(ctx context.Context, hash string, update func(*StoredCommand) error) (StoredCommand, error) {
	value, err := r.Repository.UpdateCommand(ctx, hash, update)
	return value, r.script.Result("UpdateCommand", err)
}

type faultySource struct {
	ProjectionSource
	script *faulttest.Script
}

func (s faultySource) DiscoverTournamentSeries(ctx context.Context, bot contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	value, err := s.ProjectionSource.DiscoverTournamentSeries(ctx, bot)
	return value, s.script.Result("DiscoverTournamentSeries", err)
}
func (s faultySource) PublicTournamentEdition(ctx context.Context, bot contract4competios.BotProfileID, seriesSlug, editionSlug string) (contract4competios.PublicTournamentEditionProjection, error) {
	value, err := s.ProjectionSource.PublicTournamentEdition(ctx, bot, seriesSlug, editionSlug)
	return value, s.script.Result("PublicTournamentEdition", err)
}
func (s faultySource) CurrentInteractionProjection(ctx context.Context, subject Subject, stored StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	value, err := s.ProjectionSource.CurrentInteractionProjection(ctx, subject, stored)
	return value, s.script.Result("CurrentInteractionProjection", err)
}
func (s faultySource) ExecuteInteractionAction(ctx context.Context, subject Subject, stored StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	value, err := s.ProjectionSource.ExecuteInteractionAction(ctx, subject, stored, action, commandID, version)
	return value, s.script.Result("ExecuteInteractionAction", err)
}
func (s faultySource) FindInteractionCommand(ctx context.Context, subject Subject, stored StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
	value, found, err := s.ProjectionSource.FindInteractionCommand(ctx, subject, stored, action, commandID, version)
	return value, found, s.script.Result("FindInteractionCommand", err)
}

type faultyBinder struct {
	IdentityBinder
	script *faulttest.Script
}

func (b faultyBinder) BindIdentity(ctx context.Context, value Subject) (IdentityDigest, IdentityDigest, error) {
	principal, telegram, err := b.IdentityBinder.BindIdentity(ctx, value)
	return principal, telegram, b.script.Result("BindIdentity", err)
}

// faultyTrust is an authority and stored-binding registry that allows
// everything the wrapped fixture allows.
type faultyTrust struct {
	*fixtureAuthority
	script *faulttest.Script
}

func (a faultyTrust) AuthorizeInteractionIssue(ctx context.Context, subject Subject, stored StoredInteraction) error {
	return a.script.Result("AuthorizeInteractionIssue", a.fixtureAuthority.AuthorizeInteractionIssue(ctx, subject, stored))
}
func (a faultyTrust) AuthorizeInteraction(ctx context.Context, subject Subject, stored StoredInteraction, action contract4competios.InteractionAction) error {
	return a.script.Result("AuthorizeInteraction", a.fixtureAuthority.AuthorizeInteraction(ctx, subject, stored, action))
}
func (a faultyTrust) ValidateBinding(ctx context.Context, subject Subject, operation contract4competios.OperationRef, ref contract4competios.BindingRef, purpose contract4competios.InteractionPurpose) error {
	return a.script.Result("ValidateBinding", a.fixtureAuthority.ValidateBinding(ctx, subject, operation, ref, purpose))
}
func (a faultyTrust) ValidateStoredBinding(context.Context, Subject, StoredInteraction) error {
	return a.script.Result("ValidateStoredBinding", nil)
}
func (a faultyTrust) ValidatePersonalNavigation(ctx context.Context, subject Subject, stored StoredInteraction, target contract4competios.TournamentNavigationTarget) error {
	return a.script.Result("ValidatePersonalNavigation", a.fixtureAuthority.ValidatePersonalNavigation(ctx, subject, stored, target))
}

// faulty puts every port of a fixture service behind the script.
func faulty(service *Service, authority *fixtureAuthority, script *faulttest.Script) *Service {
	trust := faultyTrust{fixtureAuthority: authority, script: script}
	return &Service{
		repository: faultyInteractions{Repository: service.repository, script: script},
		authority:  trust,
		source:     faultySource{ProjectionSource: service.source, script: script},
		binder:     faultyBinder{IdentityBinder: service.binder, script: script},
		bindings:   trust,
		now:        service.now,
		random: func(raw []byte) error {
			return script.Result("random", service.random(raw))
		},
	}
}

func resolveRequest(handle contract4competios.InteractionHandle) contract4competios.ResolveInteractionRequest {
	return contract4competios.ResolveInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Handle: handle, Surface: contract4competios.InteractionSurfaceTelegram}
}

func executeRequest(value contract4competios.InteractionCallback) contract4competios.ExecuteInteractionRequest {
	return contract4competios.ExecuteInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Surface: contract4competios.InteractionSurfaceTelegram, Callback: value}
}

var errNotCompleted = errors.New("interaction did not complete")

func completedOnly(outcome contract4competios.InteractionOutcome, err error) error {
	if err == nil && outcome.Status != contract4competios.InteractionOutcomeCompleted {
		return errNotCompleted
	}
	return err
}

// TestServiceNeverReportsSuccessAfterAPortFault runs every public operation
// from every durable command state with each of its port calls failed in turn.
func TestServiceNeverReportsSuccessAfterAPortFault(t *testing.T) {
	t.Parallel()
	ctx, accept := context.Background(), contract4competios.InteractionActionAcceptInvite
	type prepared struct {
		service   *Service
		authority *fixtureAuthority
		source    *fixtureSource
		now       *time.Time
		handle    contract4competios.InteractionHandle
	}
	executeAccept := func(f prepared, service *Service) error {
		cb, err := service.EncodeCallback(f.handle, accept, "v1")
		if err != nil {
			return err
		}
		return completedOnly(service.ExecuteInteraction(ctx, executeRequest(cb)))
	}
	refresh := func(f prepared, service *Service) error {
		return completedOnly(service.RefreshInteraction(ctx, resolveRequest(f.handle)))
	}
	acceptOnce := func(t *testing.T, f prepared) {
		execute(t, f.service, callback(t, f.service, f.handle, accept, "v1"))
	}
	lostEffect := func(t *testing.T, f prepared) {
		f.source.failExecute = true
		acceptOnce(t, f)
		f.source.failExecute = false
	}
	lostCommand := func(t *testing.T, f prepared) {
		lostEffect(t, f)
		clear(f.source.receipts)
		f.source.projection.ProjectionVersion = "v1"
		*f.now = f.now.Add(time.Minute)
	}
	otherSurface := func(prepare func(*testing.T, prepared)) func(*testing.T, prepared) {
		return func(t *testing.T, f prepared) {
			first := f
			first.handle = issue(t, f.service, *f.now, accept)
			prepare(t, first)
		}
	}
	for _, test := range []struct {
		name      string
		prepare   func(*testing.T, prepared)
		run       func(prepared, *Service) error
		tolerated []string
	}{
		{name: "discover", run: func(_ prepared, service *Service) error {
			_, err := service.DiscoverTournamentSeries(ctx, contract4competios.TournamentSeriesDiscoveryRequest{BotProfileID: "bot"})
			return err
		}},
		{name: "edition", run: func(_ prepared, service *Service) error {
			_, err := service.GetPublicTournamentEdition(ctx, contract4competios.TournamentEditionRequest{BotProfileID: "bot", SeriesSlug: "crcc", EditionSlug: "season-1"})
			return err
		}},
		{name: "issue", run: func(f prepared, service *Service) error {
			_, err := service.IssueInteraction(ctx, contract4competios.IssueInteractionRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), Purpose: contract4competios.InteractionPurposeCommitment, Surface: contract4competios.InteractionSurfaceTelegram, OperationRef: testOperationRef(), BindingRef: testBindingRef(), ExpiresAt: f.now.Add(time.Hour)})
			return err
		}},
		{name: "resolve", run: func(f prepared, service *Service) error {
			return completedOnly(service.ResolveInteraction(ctx, resolveRequest(f.handle)))
		}},
		{name: "revoke", run: func(f prepared, service *Service) error {
			return service.RevokeInteraction(ctx, resolveRequest(f.handle))
		}},
		{name: "refresh", run: refresh},
		{name: "refresh lost effect", prepare: lostEffect, run: refresh},
		// A failed retry leaves the command in flight; the current projection is
		// still the truthful answer to a refresh.
		{name: "refresh lost command", prepare: lostCommand, run: refresh, tolerated: []string{"ExecuteInteractionAction"}},
		{name: "execute", run: executeAccept},
		{name: "execute completed", prepare: acceptOnce, run: executeAccept},
		{name: "execute lost effect", prepare: lostEffect, run: executeAccept},
		{name: "execute lost command", prepare: lostCommand, run: executeAccept},
		{name: "execute completed elsewhere", prepare: otherSurface(acceptOnce), run: executeAccept},
		{name: "execute lost elsewhere", prepare: otherSurface(lostCommand), run: executeAccept},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
				service, _, authority, source, now := newFixture(t)
				f := prepared{service: service, authority: authority, source: source, now: now, handle: issue(t, service, *now, accept)}
				if test.prepare != nil {
					test.prepare(t, f)
				}
				err := test.run(f, faulty(service, authority, script))
				if err != nil && !errors.Is(err, faulttest.ErrInjected) && !errors.Is(err, ErrInvalidInteraction) && !errors.Is(err, errNotCompleted) {
					t.Errorf("unexpected refusal: %v", err)
				}
				return err
			}, test.tolerated...)
		})
	}
}

func TestConformanceSuitesNoticeEveryWrongAnswer(t *testing.T) {
	t.Parallel()
	t.Run("repository", func(t *testing.T) {
		faulttest.EveryCall(t, faulttest.Invert, func(script *faulttest.Script) error {
			now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
			return CheckRepositoryConformance(context.Background(), faultyInteractions{Repository: &MemoryRepository{Now: func() time.Time { return now }}, script: script}, &now)
		})
	})
	t.Run("projection source", func(t *testing.T) {
		faulttest.EveryCall(t, faulttest.Invert, func(script *faulttest.Script) error {
			source, proof := seriesSourceProof(t)
			return CheckProjectionSourceCommandConformance(context.Background(), faultySource{ProjectionSource: source, script: script}, proof)
		})
	})
}

// The production composition's ports.

type faultyProduction struct {
	series.Repository
	editions       series.EditionSlugIdentityRepository
	competitions   competios.Repository
	qualifications competios.QualificationRepository
	authority      TournamentInteractionAuthority
	creators       TournamentCreatorResolver
	personal       TournamentPersonalStatePort
	script         *faulttest.Script
}

func (p faultyProduction) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	value, err := p.Repository.Get(ctx, id)
	return value, p.script.Result("series.Get", err)
}
func (p faultyProduction) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	value, err := p.Repository.GetBySlug(ctx, slug)
	return value, p.script.Result("series.GetBySlug", err)
}
func (p faultyProduction) GetEdition(ctx context.Context, spaceID series.SpaceID, id series.EditionID) (series.Edition, error) {
	value, err := p.editions.GetEdition(ctx, spaceID, id)
	return value, p.script.Result("GetEdition", err)
}
func (p faultyProduction) ResolveEditionIDBySlug(ctx context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	value, err := p.editions.ResolveEditionIDBySlug(ctx, spaceID, slug)
	return value, p.script.Result("ResolveEditionIDBySlug", err)
}
func (p faultyProduction) AuthorizeTournamentSeriesInteraction(ctx context.Context, subject Subject, spaceID series.SpaceID, editionID series.EditionID, bot contract4competios.BotProfileID, surface contract4competios.InteractionSurface, purpose contract4competios.InteractionPurpose) error {
	return p.script.Result("Authorize", p.authority.AuthorizeTournamentSeriesInteraction(ctx, subject, spaceID, editionID, bot, surface, purpose))
}
func (p faultyProduction) ResolveTournamentCreator(ctx context.Context, subject Subject, spaceID series.SpaceID, editionID series.EditionID) (series.CreatorID, error) {
	value, err := p.creators.ResolveTournamentCreator(ctx, subject, spaceID, editionID)
	return value, p.script.Result("ResolveTournamentCreator", err)
}
func (p faultyProduction) PersonalTournamentState(ctx context.Context, binding TournamentBinding, aggregate *series.Series) (TournamentPersonalState, error) {
	value, err := p.personal.PersonalTournamentState(ctx, binding, aggregate)
	return value, p.script.Result("PersonalTournamentState", err)
}

type faultyCompetitions struct {
	competios.Repository
	script *faulttest.Script
}

func (r faultyCompetitions) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	value, err := r.Repository.Get(ctx, id)
	return value, r.script.Result("competitions.Get", err)
}

type faultyQualifications struct {
	competios.QualificationRepository
	script *faulttest.Script
}

func (r faultyQualifications) GetQualificationState(ctx context.Context, id competios.CompetitionID) (*competios.QualificationState, error) {
	value, err := r.QualificationRepository.GetQualificationState(ctx, id)
	return value, r.script.Result("GetQualificationState", err)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
