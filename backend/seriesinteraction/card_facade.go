package seriesinteraction

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	cardLifetime            = 7 * 24 * time.Hour
	cardVersion             = "card-v1"
	maxCardTimeline         = 500
	maxCardFormatSummary    = 240
	publishedDeadlineWindow = 5 * 365 * 24 * time.Hour
)

// TournamentSeriesCardBinding is trusted Competios composition output. It is
// deliberately not a contract4competios type: bot callers use only the card
// application contract and never receive these sealed references.
type TournamentSeriesCardBinding struct {
	// OperationRef and BindingRef are Competios server-composition data. This
	// type is never returned by TournamentSeriesCardApplication.
	OperationRef contract4competios.OperationRef
	BindingRef   contract4competios.BindingRef
	// ExpectedVersion is the exact Series aggregate version observed while the
	// sealed binding was issued.  It is internal command fencing data, never a
	// client-visible card field.
	ExpectedVersion                  string
	ParticipationRequirementsVersion contract4competios.DocumentVersion
	ExpiresAt                        time.Time
	Presentation                     contract4competios.TournamentSeriesCardPresentation
}

// TournamentSeriesCardBindingRequest is accepted only by a trusted Competios
// composition adapter. The adapter resolves public series selection, current
// authority and its sealed binding internally; neither reference is supplied
// by a bot caller.
type TournamentSeriesCardBindingRequest struct {
	BotProfileID contract4competios.BotProfileID
	Subject      contract4competios.InteractionSubject
	SeriesSlug   string
	Surface      contract4competios.InteractionSurface
}

// TournamentSeriesCardPresentationRequest is called after the opaque launch
// handle has passed interaction identity, authority, binding and expiry checks.
// It lets a durable adapter recover display-safe public facts without exposing
// the binding or durable aggregate IDs to a client.
type TournamentSeriesCardPresentationRequest struct {
	BotProfileID contract4competios.BotProfileID
	Subject      contract4competios.InteractionSubject
	LaunchHandle contract4competios.TournamentLaunchHandle
	Surface      contract4competios.InteractionSurface
}

// TournamentSeriesCardRefresh is trusted adapter output for an already
// authenticated launch. ExpiresAt is read from the durable interaction, never
// renewed by a display adapter or client refresh.
type TournamentSeriesCardRefresh struct {
	ParticipationRequirementsVersion contract4competios.DocumentVersion
	Presentation                     contract4competios.TournamentSeriesCardPresentation
	ExpiresAt                        time.Time
}

// TournamentSeriesCardBindingPort bridges the high-level bot card to existing
// Competios authority/binding infrastructure. Production composition must make
// both calls subject-, bot-, and surface-aware; this package keeps the port
// narrow so SneatBots never learns BindingRef or OperationRef.
type TournamentSeriesCardBindingPort interface {
	BindTournamentSeriesCard(context.Context, TournamentSeriesCardBindingRequest) (TournamentSeriesCardBinding, error)
	PresentationForTournamentSeriesCard(context.Context, TournamentSeriesCardPresentationRequest) (TournamentSeriesCardRefresh, error)
}

// TournamentSeriesCardFacade turns an internally bound Series interaction into
// a compact, presentation-safe card for bots and Mini Apps. It owns no game or
// event logic and deliberately does not send notifications.
type TournamentSeriesCardFacade struct {
	interactions contract4competios.TournamentSeriesInteractionApplication
	bindings     TournamentSeriesCardBindingPort
	now          func() time.Time
}

var _ contract4competios.TournamentSeriesCardApplication = (*TournamentSeriesCardFacade)(nil)

func NewTournamentSeriesCardFacade(interactions contract4competios.TournamentSeriesInteractionApplication, bindings TournamentSeriesCardBindingPort, now func() time.Time) (*TournamentSeriesCardFacade, error) {
	if interactions == nil || bindings == nil || now == nil {
		return nil, ErrInvalidInteraction
	}
	return &TournamentSeriesCardFacade{interactions: interactions, bindings: bindings, now: now}, nil
}

func (f *TournamentSeriesCardFacade) OpenTournamentSeriesCard(ctx context.Context, request contract4competios.OpenTournamentSeriesCardRequest) (contract4competios.TournamentSeriesCard, error) {
	if !validCardRequest(request.BotProfileID, request.Subject, request.Surface) || (request.SeriesSlug == "" && request.LaunchHandle == "") || (request.SeriesSlug != "" && request.LaunchHandle != "") {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	if request.LaunchHandle != "" {
		return f.RefreshTournamentSeriesCard(ctx, contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, LaunchHandle: request.LaunchHandle, Surface: request.Surface})
	}
	if !validSlug(request.SeriesSlug) {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	binding, err := f.bindings.BindTournamentSeriesCard(ctx, TournamentSeriesCardBindingRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, SeriesSlug: request.SeriesSlug, Surface: request.Surface})
	if err != nil || !validCardBinding(binding, f.now()) || binding.Presentation.Series.Slug != request.SeriesSlug {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	handle, err := f.interactions.IssueInteraction(ctx, contract4competios.IssueInteractionRequest{
		BotProfileID:    request.BotProfileID,
		Subject:         request.Subject,
		Purpose:         contract4competios.InteractionPurposePersonalStatus,
		Surface:         request.Surface,
		AllowedActions:  []contract4competios.InteractionAction{contract4competios.InteractionActionRefresh, contract4competios.InteractionActionOpenWeb},
		OperationRef:    binding.OperationRef,
		BindingRef:      binding.BindingRef,
		ExpectedVersion: binding.ExpectedVersion,
		ExpiresAt:       binding.ExpiresAt,
	})
	if err != nil {
		return contract4competios.TournamentSeriesCard{}, err
	}
	outcome, err := f.interactions.RefreshInteraction(ctx, contract4competios.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface})
	if err != nil {
		return contract4competios.TournamentSeriesCard{}, err
	}
	return f.cardForOutcome(handle, binding.ExpiresAt, binding.Presentation, outcome)
}

func (f *TournamentSeriesCardFacade) RefreshTournamentSeriesCard(ctx context.Context, request contract4competios.RefreshTournamentSeriesCardRequest) (contract4competios.TournamentSeriesCard, error) {
	if !validCardRequest(request.BotProfileID, request.Subject, request.Surface) || request.LaunchHandle == "" {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	handle := contract4competios.InteractionHandle(request.LaunchHandle)
	outcome, err := f.interactions.RefreshInteraction(ctx, contract4competios.ResolveInteractionRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, Handle: handle, Surface: request.Surface})
	if err != nil {
		return contract4competios.TournamentSeriesCard{}, err
	}
	if outcome.Status != contract4competios.InteractionOutcomeCompleted || outcome.Handle != handle {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	refreshed, err := f.bindings.PresentationForTournamentSeriesCard(ctx, TournamentSeriesCardPresentationRequest{BotProfileID: request.BotProfileID, Subject: request.Subject, LaunchHandle: request.LaunchHandle, Surface: request.Surface})
	if err != nil || !validCardExpiry(refreshed.ExpiresAt, f.now()) || !validCardPresentationForRequirements(refreshed.Presentation, refreshed.ParticipationRequirementsVersion, f.now()) {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	return f.cardForOutcome(handle, refreshed.ExpiresAt, refreshed.Presentation, outcome)
}

func (f *TournamentSeriesCardFacade) cardForOutcome(handle contract4competios.InteractionHandle, expiresAt time.Time, presentation contract4competios.TournamentSeriesCardPresentation, outcome contract4competios.InteractionOutcome) (contract4competios.TournamentSeriesCard, error) {
	if outcome.Status != contract4competios.InteractionOutcomeCompleted || outcome.Action != contract4competios.InteractionActionRefresh || outcome.Handle != handle || outcome.Projection == nil || outcome.ProjectionVersion != outcome.Projection.ProjectionVersion || !validCardPresentation(presentation, f.now()) || !validPersonalProjection(*outcome.Projection) {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	if !validCardExpiry(expiresAt, f.now()) {
		return contract4competios.TournamentSeriesCard{}, ErrInvalidInteraction
	}
	launch := contract4competios.TournamentLaunchHandle(handle)
	personal := cloneProjection(*outcome.Projection)
	actions, err := f.actions(handle, launch, expiresAt, presentation, personal)
	if err != nil {
		return contract4competios.TournamentSeriesCard{}, err
	}
	return contract4competios.TournamentSeriesCard{
		LaunchHandle:      launch,
		ExpiresAt:         expiresAt,
		Presentation:      cloneCardPresentation(presentation),
		Personal:          &personal,
		Actions:           actions,
		ProjectionVersion: cardVersion,
	}, nil
}

func (f *TournamentSeriesCardFacade) actions(handle contract4competios.InteractionHandle, launch contract4competios.TournamentLaunchHandle, expiresAt time.Time, presentation contract4competios.TournamentSeriesCardPresentation, personal contract4competios.PersonalTournamentStatusProjection) ([]contract4competios.TournamentSeriesCardAction, error) {
	refresh, err := f.interactions.EncodeCallback(handle, contract4competios.InteractionActionRefresh, personal.ProjectionVersion)
	if err != nil || len(refresh.Data) > callbackLimit {
		return nil, ErrInvalidInteraction
	}
	seriesSlug, editionSlug := presentation.Series.Slug, presentation.Edition.Slug
	result := []contract4competios.TournamentSeriesCardAction{{Kind: contract4competios.TournamentSeriesCardActionRefresh, Callback: &refresh}}
	appendHandoff := func(kind contract4competios.TournamentSeriesCardActionKind, target contract4competios.TournamentNavigationTarget) error {
		if !validNavigation(target) {
			return ErrInvalidInteraction
		}
		handoff := contract4competios.TournamentWebHandoff{Target: target, LaunchHandle: launch, ExpiresAt: expiresAt}
		result = append(result, contract4competios.TournamentSeriesCardAction{Kind: kind, Handoff: &handoff})
		return nil
	}
	if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenApplication, contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationCreatorApplication, SeriesSlug: seriesSlug, EditionSlug: editionSlug}); err != nil {
		return nil, err
	}
	if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenParticipationTerms, presentation.ParticipationRequirements); err != nil {
		return nil, err
	}
	if personal.Qualifier != nil && personal.Qualifier.Registration.Kind != "" {
		if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenQualifier, personal.Qualifier.Registration); err != nil {
			return nil, err
		}
	}
	if personal.EntryRoster != nil {
		if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenEntry, contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEntry, SeriesSlug: seriesSlug, EditionSlug: editionSlug}); err != nil {
			return nil, err
		}
	}
	if personal.Pairing != nil {
		if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenPairing, contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationPairing, SeriesSlug: seriesSlug, EditionSlug: editionSlug}); err != nil {
			return nil, err
		}
		if personal.Pairing.Battle.Kind != "" {
			if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenBattle, personal.Pairing.Battle); err != nil {
				return nil, err
			}
		}
	}
	if presentation.Edition.Bracket.Kind != "" {
		if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenBracket, presentation.Edition.Bracket); err != nil {
			return nil, err
		}
	}
	history := presentation.Edition.History
	if personal.Completion != nil && personal.Completion.History.Kind != "" {
		history = personal.Completion.History
	}
	if history.Kind != "" {
		if err := appendHandoff(contract4competios.TournamentSeriesCardActionOpenHistory, history); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func validCardRequest(bot contract4competios.BotProfileID, subject contract4competios.InteractionSubject, surface contract4competios.InteractionSurface) bool {
	return bot != "" && subject.PrincipalRef != "" && validPurposeSurface(contract4competios.InteractionPurposePersonalStatus, surface)
}

func validCardBinding(value TournamentSeriesCardBinding, now time.Time) bool {
	return validOperationRef(value.OperationRef) && validBindingRef(value.BindingRef) && (value.ExpectedVersion == "" || validVersion(value.ExpectedVersion)) && validDocumentVersion(value.ParticipationRequirementsVersion) && validCardExpiry(value.ExpiresAt, now) && validCardPresentationForRequirements(value.Presentation, value.ParticipationRequirementsVersion, now)
}

func validCardExpiry(value, now time.Time) bool {
	return value.Location() == time.UTC && value.After(now) && !value.After(now.Add(cardLifetime))
}

func validCardPresentation(value contract4competios.TournamentSeriesCardPresentation, now time.Time) bool {
	if !validPublicSeries(value.Series) || value.Series.CurrentEdition != value.Edition.Slug || !validPublicEdition(value.Edition, value.Series.Slug, value.Edition.Slug) || !validNavigation(value.ParticipationRequirements) || value.ParticipationRequirements.Kind != contract4competios.TournamentNavigationEditionParticipationRequirements || value.ParticipationRequirements.SeriesSlug != value.Series.Slug || value.ParticipationRequirements.EditionSlug != value.Edition.Slug || !validDisplay(value.FormatSummary, maxCardFormatSummary) || !validDisplay(value.PublishedTimeline, maxCardTimeline) || !validVersion(value.ProjectionVersion) {
		return false
	}
	return value.PublishedDeadline == nil || value.PublishedDeadline.Location() == time.UTC && !value.PublishedDeadline.IsZero() && !value.PublishedDeadline.Before(now.Add(-publishedDeadlineWindow)) && !value.PublishedDeadline.After(now.Add(publishedDeadlineWindow))
}

func validCardPresentationForRequirements(value contract4competios.TournamentSeriesCardPresentation, expected contract4competios.DocumentVersion, now time.Time) bool {
	return validCardPresentation(value, now) && value.ParticipationRequirements.DocumentVersion == expected
}

func cloneCardPresentation(value contract4competios.TournamentSeriesCardPresentation) contract4competios.TournamentSeriesCardPresentation {
	if value.PublishedDeadline != nil {
		deadline := *value.PublishedDeadline
		value.PublishedDeadline = &deadline
	}
	return value
}
