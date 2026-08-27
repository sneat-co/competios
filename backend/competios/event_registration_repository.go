package competios

import (
	"context"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// AttendanceProjectionState is the Competios-owned outbox state for one
// enrolled Entry's attendance invitation. Competios never owns the invitation
// itself: it owns the durable intention to ensure or revoke one, and the safe
// projection Eventius answered with.
type AttendanceProjectionState string

const (
	AttendanceProjectionPending       AttendanceProjectionState = "pending"
	AttendanceProjectionDelivered     AttendanceProjectionState = "delivered"
	AttendanceProjectionRevokePending AttendanceProjectionState = "revoke-pending"
	AttendanceProjectionRevoked       AttendanceProjectionState = "revoked"
)

// AttendanceProjectionRecord is one outbox row keyed by the enrolled Entry.
// Only inviteable enrolled Entries get one, and the stored projection is the
// published safe shape: an opaque Event reference, an opaque invitation
// reference and a status. No RSVP token, link, payment or contact detail is
// retained, so a Competios read can never leak attendance authority.
type AttendanceProjectionRecord struct {
	EntryID               EntryID                   `json:"entryId"`
	EventID               EventID                   `json:"eventId"`
	TournamentID          TournamentID              `json:"tournamentId"`
	CompetitionID         CompetitionID             `json:"competitionId"`
	RegistrationCommandID string                    `json:"registrationCommandID"`
	State                 AttendanceProjectionState `json:"state"`
	Projection            AttendanceProjection      `json:"projection,omitzero"`
	EnqueuedAt            time.Time                 `json:"enqueuedAt"`
	UpdatedAt             time.Time                 `json:"updatedAt"`
}

// EventRegistrationRepository owns registration receipts, paid attempt
// projections and the attendance outbox. Real and fake implementations run one
// conformance suite: a receipt may not be created twice under a changed
// selection, a succeeded child may not be walked back, a paid attempt may not
// be un-paid, and an attendance row may not be re-enqueued after delivery.
type EventRegistrationRepository interface {
	// EnsureEventRegistrationReceipt writes the umbrella receipt exactly once.
	// It returns created=false for an identical resubmission and fails closed
	// when the same command ID carries a different selection or payload.
	EnsureEventRegistrationReceipt(context.Context, EventRegistrationReceipt) (EventRegistrationReceipt, bool, error)
	GetEventRegistrationReceipt(context.Context, string) (EventRegistrationReceipt, error)
	ListEventRegistrationReceipts(context.Context, EventID, AccountID) ([]EventRegistrationReceipt, error)
	// RecordRegistrationChildOutcome advances exactly one child under the
	// monotonicity rule, leaving every other child untouched.
	RecordRegistrationChildOutcome(context.Context, string, TournamentID, RegistrationChildOutcome) (EventRegistrationReceipt, error)

	PutPaidParticipationAttempt(context.Context, PaidParticipationAttempt) (PaidParticipationAttempt, bool, error)
	GetPaidParticipationAttempt(context.Context, ParticipationPaymentAttemptID) (PaidParticipationAttempt, error)
	GetPaidParticipationAttemptByBooking(context.Context, BookingReference) (PaidParticipationAttempt, error)

	EnqueueAttendanceProjection(context.Context, AttendanceProjectionRecord) (AttendanceProjectionRecord, bool, error)
	ListPendingAttendanceProjections(context.Context, int) ([]AttendanceProjectionRecord, error)
	SettleAttendanceProjection(context.Context, EntryID, AttendanceProjectionState, AttendanceProjection, time.Time) (AttendanceProjectionRecord, error)
	GetAttendanceProjection(context.Context, EntryID) (AttendanceProjectionRecord, error)
	ListEventAttendanceProjections(context.Context, EventID) ([]AttendanceProjectionRecord, error)
}

// ValidateSafeAttendanceProjection is the privacy fence. Beyond the published
// shape check it bounds every field to a short opaque token, which is what
// makes an RSVP URL, a signed token or an email address structurally
// impossible to store in this record.
func ValidateSafeAttendanceProjection(value AttendanceProjection) error {
	if contract4competios.ValidateAttendanceProjection(value) != nil {
		return ErrInvalidAttendanceProjection
	}
	if !validOpaqueReference(string(value.EventReference)) ||
		(value.InvitationReference != "" && !validOpaqueReference(string(value.InvitationReference))) ||
		!validStableToken(value.Status, 32) || value.Status != strings.ToLower(value.Status) {
		return ErrInvalidAttendanceProjection
	}
	return nil
}

// validOpaqueReference is deliberately narrower than the general stable token.
// A reference to somebody else's invitation is only ever an opaque key, so the
// characters that make a credential dereferenceable are refused outright:
// without a dot there is no JWT and no hostname, and without a colon or a
// slash there is no URL. That is what makes an RSVP token structurally
// impossible to persist rather than merely discouraged.
func validOpaqueReference(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range []byte(value) {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9', character == '-', character == '_':
			continue
		default:
			return false
		}
	}
	return true
}

func ValidateAttendanceProjectionRecord(value AttendanceProjectionRecord) error {
	if !validCommandID(string(value.EntryID)) || ValidateEventID(value.EventID) != nil ||
		ValidateTournamentID(value.TournamentID) != nil || ValidateCompetitionID(value.CompetitionID) != nil ||
		!validCommandID(value.RegistrationCommandID) || value.EnqueuedAt.IsZero() || value.UpdatedAt.IsZero() ||
		value.UpdatedAt.Before(value.EnqueuedAt) {
		return ErrInvalidAttendanceProjection
	}
	switch value.State {
	case AttendanceProjectionPending, AttendanceProjectionRevokePending:
		// A pending row carries no answer yet; a revoke-pending row keeps the
		// last delivered answer so a reader still sees a truthful status.
	case AttendanceProjectionDelivered, AttendanceProjectionRevoked:
		if err := ValidateSafeAttendanceProjection(value.Projection); err != nil {
			return err
		}
	default:
		return ErrInvalidAttendanceProjection
	}
	if value.State == AttendanceProjectionPending && value.Projection.EventReference != "" {
		return ErrInvalidAttendanceProjection
	}
	return nil
}

// ValidateAttendanceProjectionTransition allows a delivered row to keep
// changing its RSVP answer forever, because that is Eventius's own business,
// and refuses every direction that would re-open a settled invitation.
func ValidateAttendanceProjectionTransition(current, next AttendanceProjectionRecord) error {
	if err := ValidateAttendanceProjectionRecord(next); err != nil {
		return err
	}
	if current.EntryID != next.EntryID || current.EventID != next.EventID ||
		current.TournamentID != next.TournamentID || current.CompetitionID != next.CompetitionID ||
		current.RegistrationCommandID != next.RegistrationCommandID || !current.EnqueuedAt.Equal(next.EnqueuedAt) ||
		next.UpdatedAt.Before(current.UpdatedAt) {
		return ErrInvalidAttendanceProjection
	}
	// Once Eventius has named the invitation, that name is immutable: a later
	// pass may only change the RSVP status. Before it has named one — a row
	// revoked before it was ever delivered — there is nothing to hold stable.
	if current.Projection.EventReference != "" {
		if current.Projection.EventReference != next.Projection.EventReference ||
			(current.Projection.InvitationReference != "" &&
				current.Projection.InvitationReference != next.Projection.InvitationReference) {
			return ErrInvalidAttendanceProjection
		}
	}
	switch current.State {
	case AttendanceProjectionPending:
		return nil
	case AttendanceProjectionDelivered:
		if next.State == AttendanceProjectionPending {
			return ErrInvalidAttendanceProjection
		}
	case AttendanceProjectionRevokePending:
		if next.State == AttendanceProjectionPending || next.State == AttendanceProjectionDelivered {
			return ErrInvalidAttendanceProjection
		}
	case AttendanceProjectionRevoked:
		if next.State != AttendanceProjectionRevoked {
			return ErrInvalidAttendanceProjection
		}
	}
	return nil
}

func CloneAttendanceProjectionRecord(value AttendanceProjectionRecord) AttendanceProjectionRecord {
	return value
}
