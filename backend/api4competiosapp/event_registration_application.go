package api4competiosapp

import (
	"context"
	"strings"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var _ api4competios.EventRegistrationApplication = (*Application)(nil)

// PublicRegistrationDraft answers a signed-out selection. A host with no
// registration capability answers "not available" rather than pretending the
// Event cannot be registered for.
func (a *Application) PublicRegistrationDraft(ctx context.Context, eventPath string, tournamentSlugs []string) (api4competios.RegistrationDraftDTO, error) {
	if a.registrations == nil {
		return api4competios.RegistrationDraftDTO{}, api4competios.ErrInvalid
	}
	draft, err := a.registrations.PrepareEventRegistrationAtPath(ctx, eventPath, tournamentSlugs)
	if err != nil {
		return api4competios.RegistrationDraftDTO{}, mapError(err)
	}
	offers := make([]api4competios.RegistrationOfferDTO, len(draft.Offers))
	for index, offer := range draft.Offers {
		offers[index] = api4competios.RegistrationOfferDTO{TournamentID: string(offer.TournamentID), Slug: offer.Slug,
			Name: offer.Name, ParticipantKind: string(offer.ParticipantKind), FulfilmentMode: string(offer.FulfilmentMode),
			AmountMinor: offer.Price.AmountMinor, Currency: offer.Price.Currency, OfferID: string(offer.Price.OfferID),
			OfferVersion: offer.Price.OfferVersion, OfferChecksum: string(offer.Price.OfferChecksum),
			ChargeBasis: string(offer.Price.ChargeBasis), TournamentVersion: offer.TournamentVersion,
			RegistrationOpen: offer.RegistrationOpen}
	}
	return api4competios.RegistrationDraftDTO{EventID: string(draft.EventID), EventVersion: draft.EventVersion,
		CanonicalPath: draft.CanonicalPath, Offers: offers}, nil
}

// SubmitEventRegistration is both the submit and the resume. The umbrella
// idempotency key is the registration's durable name, so the browser retries
// the identical request rather than asking a separate "resume" route what
// happened.
func (a *Application) SubmitEventRegistration(
	ctx context.Context,
	principal api4competios.Principal,
	command api4competios.SubmitRegistrationCommand,
) (api4competios.EventRegistrationDTO, error) {
	if a.registrations == nil {
		return api4competios.EventRegistrationDTO{}, api4competios.ErrInvalid
	}
	selections := make([]competios.RegistrationSelection, len(command.Selections))
	for index, selection := range command.Selections {
		roster := make([]competios.RosterMember, len(selection.RosterUserIDs))
		for rosterIndex, userID := range selection.RosterUserIDs {
			roster[rosterIndex] = competios.RosterMember{UserID: userID}
		}
		selections[index] = competios.RegistrationSelection{TournamentID: competios.TournamentID(selection.TournamentID),
			ParticipantID: competios.ParticipantID(selection.ParticipantID), DisplayName: selection.DisplayName,
			PublicDisplayName: selection.PublicDisplayName, Roster: roster,
			AcceptedOffer: acceptedParticipationOffer(selection)}
	}
	outcome, err := a.registrations.SubmitEventRegistration(ctx, eventCaller(principal), competios.EventRegistrationCommand{
		CommandID: command.IdempotencyKey, EventID: competios.EventID(command.EventID),
		ExpectedEventVersion: command.ExpectedEventVersion,
		ApplicantAccountID:   competios.AccountID(principal.Subject), Selections: selections})
	if err != nil {
		return api4competios.EventRegistrationDTO{}, mapError(err)
	}
	return mapEventRegistration(outcome.Receipt), nil
}

func (a *Application) ParticipantRegistration(ctx context.Context, principal api4competios.Principal, registrationID string) (api4competios.EventRegistrationDTO, error) {
	if a.registrations == nil {
		return api4competios.EventRegistrationDTO{}, api4competios.ErrInvalid
	}
	receipt, err := a.registrations.ParticipantRegistration(ctx, eventCaller(principal), registrationID)
	if err != nil {
		return api4competios.EventRegistrationDTO{}, mapError(err)
	}
	return mapEventRegistration(receipt), nil
}

func (a *Application) ParticipantRegistrations(ctx context.Context, principal api4competios.Principal, eventID string) ([]api4competios.EventRegistrationDTO, error) {
	if a.registrations == nil {
		return nil, api4competios.ErrInvalid
	}
	receipts, err := a.registrations.ParticipantRegistrations(ctx, eventCaller(principal), competios.EventID(eventID))
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.EventRegistrationDTO, len(receipts))
	for index, receipt := range receipts {
		result[index] = mapEventRegistration(receipt)
	}
	return result, nil
}

// OrganiserEventAttendance reads the projected RSVP answers. It is a read and
// only a read: nothing in this path can reply to an invitation, and nothing an
// invitation says can reach an Entry.
func (a *Application) OrganiserEventAttendance(ctx context.Context, principal api4competios.Principal, eventID string) ([]api4competios.AttendanceStatusDTO, error) {
	if a.attendance == nil {
		return nil, api4competios.ErrInvalid
	}
	views, err := a.attendance.OrganiserEventAttendance(ctx, eventCaller(principal), competios.EventID(eventID))
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]api4competios.AttendanceStatusDTO, len(views))
	for index, view := range views {
		result[index] = api4competios.AttendanceStatusDTO{EntryID: string(view.EntryID),
			TournamentID: string(view.TournamentID), State: string(view.State), Status: view.Status}
	}
	return result, nil
}

// acceptedParticipationOffer echoes back exactly what the browser says it was
// shown. Nothing here is trusted: the domain compares it against the current
// server-owned offer and refuses a mismatch, so a forged amount can only fail.
func acceptedParticipationOffer(selection api4competios.RegistrationSelectionInput) competios.ParticipationPrice {
	return competios.ParticipationPrice{
		OfferID:       contract4competios.ParticipationPriceOfferID(selection.OfferID),
		OfferVersion:  selection.OfferVersion,
		AmountMinor:   selection.AmountMinor,
		Currency:      strings.ToUpper(strings.TrimSpace(selection.Currency)),
		ChargeBasis:   contract4competios.ChargeBasis(selection.ChargeBasis),
		OfferChecksum: contract4competios.ParticipationOfferChecksum(selection.OfferChecksum)}
}

func mapEventRegistration(receipt competios.EventRegistrationReceipt) api4competios.EventRegistrationDTO {
	children := make([]api4competios.RegistrationChildDTO, len(receipt.Children))
	for index, child := range receipt.Children {
		children[index] = api4competios.RegistrationChildDTO{TournamentID: string(child.Plan.TournamentID),
			Status: string(child.Outcome.Status), Phase: string(child.Outcome.Phase),
			EntryID: string(child.Outcome.EntryID), BookingReference: string(child.Outcome.BookingReference),
			Detail: child.Outcome.Detail, AmountMinor: child.Plan.Price.AmountMinor,
			Currency: child.Plan.Price.Currency, FulfilmentMode: string(child.Plan.FulfilmentMode)}
	}
	return api4competios.EventRegistrationDTO{RegistrationID: receipt.CommandID, EventID: string(receipt.EventID),
		EventVersion: receipt.EventVersion, Complete: receipt.Complete(), Succeeded: receipt.Succeeded(),
		Children: children}
}
