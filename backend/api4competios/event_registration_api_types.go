package api4competios

import "context"

// EventRegistrationApplication is the participant-facing half of the Event
// surface. It is a separate interface from EventApplication because a host may
// publish Events without accepting registrations, and because nothing here is
// reachable from the organiser desk's authority.
type EventRegistrationApplication interface {
	PublicRegistrationDraft(context.Context, string, []string) (RegistrationDraftDTO, error)
	SubmitEventRegistration(context.Context, Principal, SubmitRegistrationCommand) (EventRegistrationDTO, error)
	ParticipantRegistration(context.Context, Principal, string) (EventRegistrationDTO, error)
	ParticipantRegistrations(context.Context, Principal, string) ([]EventRegistrationDTO, error)
	OrganiserEventAttendance(context.Context, Principal, string) ([]AttendanceStatusDTO, error)
}

// RegistrationOfferDTO is one Tournament's server-authored offer. The checksum
// travels so the browser can echo back exactly what it was shown and a stale
// price is detected rather than silently repriced.
type RegistrationOfferDTO struct {
	TournamentID      string `json:"tournamentId"`
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	ParticipantKind   string `json:"participantKind"`
	FulfilmentMode    string `json:"fulfilmentMode"`
	AmountMinor       int64  `json:"amountMinor"`
	Currency          string `json:"currency"`
	OfferID           string `json:"offerId"`
	OfferVersion      uint32 `json:"offerVersion"`
	OfferChecksum     string `json:"offerChecksum"`
	ChargeBasis       string `json:"chargeBasis,omitempty"`
	TournamentVersion int64  `json:"tournamentVersion"`
	RegistrationOpen  bool   `json:"registrationOpen"`
}

// RegistrationDraftDTO is the signed-out answer. It is anonymously cacheable
// precisely because producing it wrote nothing: there is no receipt, no
// attempt and no identity behind it to leak.
type RegistrationDraftDTO struct {
	EventID       string                 `json:"eventId"`
	EventVersion  int64                  `json:"eventVersion"`
	CanonicalPath string                 `json:"canonicalPath"`
	Offers        []RegistrationOfferDTO `json:"offers"`
}

// RegistrationSelectionInput is the untrusted half of a submit. It carries the
// accepted offer so a price the participant never saw cannot be charged, and
// it carries no Competition, capacity or payer claim at all.
type RegistrationSelectionInput struct {
	TournamentID      string   `json:"tournamentId"`
	ParticipantID     string   `json:"participantId"`
	DisplayName       string   `json:"displayName"`
	PublicDisplayName bool     `json:"publicDisplayName,omitempty"`
	RosterUserIDs     []string `json:"rosterUserIds,omitempty"`
	AmountMinor       int64    `json:"amountMinor"`
	Currency          string   `json:"currency"`
	OfferID           string   `json:"offerId"`
	OfferVersion      uint32   `json:"offerVersion"`
	OfferChecksum     string   `json:"offerChecksum"`
	ChargeBasis       string   `json:"chargeBasis,omitempty"`
}

// SubmitRegistrationCommand carries the umbrella idempotency key that makes a
// retry a resume. The same key with the same selection continues; the same key
// with a different selection is refused.
type SubmitRegistrationCommand struct {
	IdempotencyKey       string                       `json:"-"`
	EventID              string                       `json:"eventId"`
	ExpectedEventVersion int64                        `json:"expectedEventVersion"`
	Selections           []RegistrationSelectionInput `json:"selections"`
}

// RegistrationChildDTO is one Tournament's own answer. Independent per-child
// outcomes are the point: a participant may be registered for one draw and
// still paying for the other, and the screen has to say exactly that.
type RegistrationChildDTO struct {
	TournamentID     string `json:"tournamentId"`
	Status           string `json:"status"`
	Phase            string `json:"phase"`
	EntryID          string `json:"entryId,omitempty"`
	BookingReference string `json:"bookingReference,omitempty"`
	Detail           string `json:"detail,omitempty"`
	AmountMinor      int64  `json:"amountMinor"`
	Currency         string `json:"currency"`
	FulfilmentMode   string `json:"fulfilmentMode"`
}

// EventRegistrationDTO deliberately carries no payment attempt identity,
// checkout URL or provider token. Competios does not hold them, so the
// transport has nowhere to put one.
type EventRegistrationDTO struct {
	RegistrationID string                 `json:"registrationId"`
	EventID        string                 `json:"eventId"`
	EventVersion   int64                  `json:"eventVersion"`
	Complete       bool                   `json:"complete"`
	Succeeded      bool                   `json:"succeeded"`
	Children       []RegistrationChildDTO `json:"children"`
}

// AttendanceStatusDTO is the read-only RSVP answer. There is no invitation
// token or link field, and no route accepts one back, which is what keeps
// attendance from ever becoming a way to change a registration.
type AttendanceStatusDTO struct {
	EntryID      string `json:"entryId"`
	TournamentID string `json:"tournamentId"`
	State        string `json:"state"`
	Status       string `json:"status,omitempty"`
}
