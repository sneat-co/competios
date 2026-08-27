package seriesinteraction

import (
	"context"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ProjectionReader supplies read-only public and personal projections. The
// command path below deliberately does not ask it to persist receipts.
type ProjectionReader interface {
	DiscoverTournamentSeries(context.Context, contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error)
	PublicTournamentEdition(context.Context, contract4competios.BotProfileID, string, string) (contract4competios.PublicTournamentEditionProjection, error)
	CurrentInteractionProjection(context.Context, Subject, StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error)
}

// SeriesCommandBinding is trusted binding-registry output. Raw clients never
// provide aggregate IDs. ExpectedVersion is the Series aggregate version on
// which the invitation callback was issued.
type SeriesCommandBinding struct {
	SpaceID         series.SpaceID
	CreatorID       series.CreatorID
	EditionID       series.EditionID
	CallerSubjectID string
	ExpectedVersion int64
}

type SeriesCommandBindingResolver interface {
	ResolveSeriesCommandBinding(context.Context, Subject, StoredInteraction) (SeriesCommandBinding, error)
}

type SeriesPersonalProjectionBuilder interface {
	BuildPersonalSeriesProjection(context.Context, Subject, StoredInteraction, *series.Series) (contract4competios.PersonalTournamentStatusProjection, error)
}

// SeriesProjectionSource is the production Competios ProjectionSource for
// creator commitment actions. Accept/decline use series.Service, whose
// Repository.Update callback writes the aggregate transition and immutable
// CommandReceipt in one transaction. Find reads that same aggregate receipt;
// there is no second best-effort receipt store.
type SeriesProjectionSource struct {
	Reader     ProjectionReader
	Service    *series.Service
	Repository series.Repository
	Bindings   SeriesCommandBindingResolver
	Projector  SeriesPersonalProjectionBuilder
}

var _ ProjectionSource = (*SeriesProjectionSource)(nil)

func (s *SeriesProjectionSource) ready() bool {
	return s != nil && s.Reader != nil && s.Service != nil && s.Repository != nil && s.Bindings != nil && s.Projector != nil
}

func (s *SeriesProjectionSource) DiscoverTournamentSeries(ctx context.Context, bot contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	if !s.ready() {
		return nil, ErrInvalidInteraction
	}
	return s.Reader.DiscoverTournamentSeries(ctx, bot)
}

func (s *SeriesProjectionSource) PublicTournamentEdition(ctx context.Context, bot contract4competios.BotProfileID, seriesSlug, editionSlug string) (contract4competios.PublicTournamentEditionProjection, error) {
	if !s.ready() {
		return contract4competios.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	return s.Reader.PublicTournamentEdition(ctx, bot, seriesSlug, editionSlug)
}

func (s *SeriesProjectionSource) CurrentInteractionProjection(ctx context.Context, subject Subject, interaction StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	if !s.ready() {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	return s.Reader.CurrentInteractionProjection(ctx, subject, interaction)
}

func (s *SeriesProjectionSource) ExecuteInteractionAction(ctx context.Context, subject Subject, interaction StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, error) {
	if !s.ready() || !statefulAction(action) || commandID == "" || !validVersion(version) {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	binding, err := s.resolveBinding(ctx, subject, interaction)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	command := series.Command{CommandID: series.CommandID(commandID), ExpectedVersion: binding.ExpectedVersion, CreatorID: binding.CreatorID, EditionID: binding.EditionID}
	caller := series.CallerContext{SubjectID: binding.CallerSubjectID}
	switch action {
	case contract4competios.InteractionActionAcceptInvite:
		_, err = s.Service.Accept(ctx, caller, binding.SpaceID, command)
	case contract4competios.InteractionActionDeclineInvite:
		_, err = s.Service.DeclineInvite(ctx, caller, binding.SpaceID, command)
	}
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	return s.projectionForReceipt(ctx, subject, interaction, binding, action, commandID)
}

func (s *SeriesProjectionSource) FindInteractionCommand(ctx context.Context, subject Subject, interaction StoredInteraction, action contract4competios.InteractionAction, commandID, version string) (contract4competios.PersonalTournamentStatusProjection, bool, error) {
	if !s.ready() || !statefulAction(action) || commandID == "" || !validVersion(version) {
		return contract4competios.PersonalTournamentStatusProjection{}, false, ErrInvalidInteraction
	}
	binding, err := s.resolveBinding(ctx, subject, interaction)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, false, err
	}
	aggregate, err := s.Repository.Get(ctx, binding.SpaceID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, false, err
	}
	if _, found := aggregate.Commands[series.CommandID(commandID)]; !found {
		return contract4competios.PersonalTournamentStatusProjection{}, false, nil
	}
	if _, err := series.ValidateCommandReceipt(aggregate, seriesAction(action), seriesCommand(binding, commandID)); err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, false, ErrInvalidInteraction
	}
	projection, err := s.Projector.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
	return projection, true, err
}

func (s *SeriesProjectionSource) resolveBinding(ctx context.Context, subject Subject, interaction StoredInteraction) (SeriesCommandBinding, error) {
	binding, err := s.Bindings.ResolveSeriesCommandBinding(ctx, subject, cloneInteraction(interaction))
	if err != nil {
		return SeriesCommandBinding{}, err
	}
	if binding.SpaceID == "" || binding.CreatorID == "" || binding.EditionID == "" || binding.CallerSubjectID == "" || binding.CallerSubjectID != string(binding.CreatorID) || binding.ExpectedVersion < 1 {
		return SeriesCommandBinding{}, ErrInvalidInteraction
	}
	return binding, nil
}

func (s *SeriesProjectionSource) projectionForReceipt(ctx context.Context, subject Subject, interaction StoredInteraction, binding SeriesCommandBinding, action contract4competios.InteractionAction, commandID string) (contract4competios.PersonalTournamentStatusProjection, error) {
	aggregate, err := s.Repository.Get(ctx, binding.SpaceID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	if _, err := series.ValidateCommandReceipt(aggregate, seriesAction(action), seriesCommand(binding, commandID)); err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	return s.Projector.BuildPersonalSeriesProjection(ctx, subject, interaction, aggregate)
}

func seriesCommand(binding SeriesCommandBinding, commandID string) series.Command {
	return series.Command{CommandID: series.CommandID(commandID), ExpectedVersion: binding.ExpectedVersion, CreatorID: binding.CreatorID, EditionID: binding.EditionID}
}

func seriesAction(action contract4competios.InteractionAction) string {
	switch action {
	case contract4competios.InteractionActionAcceptInvite:
		return "accept-invitation"
	case contract4competios.InteractionActionDeclineInvite:
		return "decline-invitation"
	default:
		return ""
	}
}
