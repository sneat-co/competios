package competios

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// BookOnlineEntryRequest is what Competios asks Bookius to open for one paid
// or Book Online child. Every trusted field is resolved here — Bookius is told
// the exact offer, capacity mode, payer authority and target version rather
// than being asked to believe a browser.
type BookOnlineEntryRequest struct {
	RequestID          string
	Tournament         contract4competios.TournamentIdentity
	TournamentVersion  uint64
	TargetVersion      contract4competios.BookOnlineTargetVersion
	ProposedEntryID    EntryID
	ParticipantKind    contract4competios.ParticipantKind
	ParticipantID      ParticipantID
	ApplicantAccountID AccountID
	Payer              EntryPayerAuthority
	Price              ParticipationPrice
	EnrolmentPolicy    contract4competios.EnrolmentPolicy
	Capacity           uint16
}

// BookOnlineEntryAcknowledgement is the safe half of Bookius's answer. It
// deliberately has no checkout URL, session, client secret or provider token:
// Competios stores what it is given, so it must not be given a credential.
type BookOnlineEntryAcknowledgement struct {
	AttemptID        ParticipationPaymentAttemptID
	BookingReference BookingReference
	State            ParticipationPaymentState
	ExpiresAt        *time.Time
}

// BookOnlineRegistrar is the outbound Bookius port. A host without a Book
// Online capability leaves it unset; paid children then fail retryably instead
// of pretending an Entry exists, and free direct children are unaffected.
type BookOnlineRegistrar interface {
	RequestBookOnlineEntry(context.Context, BookOnlineEntryRequest) (BookOnlineEntryAcknowledgement, error)
}

// AttendanceInvitationRequest carries only what Eventius needs to key an
// invitation externally. It carries no email, phone, payment or roster detail,
// and it asks for no token back. There is deliberately no display name either:
// how an invitee is addressed is Eventius's own member record to answer, not a
// name Competios exports on the participant's behalf.
type AttendanceInvitationRequest struct {
	RequestID     string
	EventID       EventID
	TournamentID  TournamentID
	CompetitionID CompetitionID
	EntryID       EntryID
	ParticipantID ParticipantID
}

// AttendanceProjector is the outbound Eventius port. Ensure and revoke are
// both externally keyed and idempotent, so the Competios outbox may retry
// either as often as it likes. Neither call may command anything in Bookius or
// change a Competios Entry.
type AttendanceProjector interface {
	EnsureAttendanceInvitation(context.Context, AttendanceInvitationRequest) (AttendanceProjection, error)
	RevokeAttendanceInvitation(context.Context, AttendanceInvitationRequest) (AttendanceProjection, error)
}
