package competios

import (
	"context"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
)

// CompetitionOrganiserIdentity is the trusted current authority snapshot for
// acting on a competition owned by a Space. None of these values are accepted
// from a public command.
type CompetitionOrganiserIdentity struct {
	UserID     string
	SpaceID    SpaceID
	Role       string
	EvidenceID string
}

type EnrollmentAuthorityDecision string

const (
	EnrollmentAuthorityIndividualSelf      EnrollmentAuthorityDecision = "individual-self"
	EnrollmentAuthorityOrganiser           EnrollmentAuthorityDecision = "organiser"
	EnrollmentAuthorityCompetitionCreation EnrollmentAuthorityDecision = "competition-creation"
	EnrollmentAuthorityTeamProposal        EnrollmentAuthorityDecision = "team-proposal"
	EnrollmentAuthorityTeamAcceptance      EnrollmentAuthorityDecision = "team-acceptance"
	EnrollmentAuthorityTeamManager         EnrollmentAuthorityDecision = "team-manager"
)

// CompetitionCreationAuthorityRequest binds a short-lived current-Space
// authority reservation to one immutable competition creation attempt.
type CompetitionCreationAuthorityRequest struct {
	CommandID     string
	CompetitionID CompetitionID
	OwnerSpaceID  SpaceID
	ActorID       string
}

// CompetitionCreationAuthority issues proof that remains authoritative while
// Competios commits or replays the command. This closes the revocation race
// between a host preflight and Repository.Create.
type CompetitionCreationAuthority interface {
	ReserveCompetitionCreation(
		context.Context,
		competioscontract.CallerContext,
		CompetitionCreationAuthorityRequest,
	) (ReservedCompetitionOrganiserIdentity, error)
}

// EnrollmentAuthorityReservationRequest identifies one command whose
// authority decision must remain bindable while Competios commits it.
type EnrollmentAuthorityReservationRequest struct {
	CommandID     string
	CompetitionID CompetitionID
	EntryID       EntryID
}

// EnrollmentAuthorityReservation is an immutable, provider-issued proof for
// one command-scoped authority decision. The provider must issue it
// idempotently for the same request and guarantee that the decision remains
// authoritative and bindable through ExpiresAt, even if current membership or
// role state changes immediately after issuance.
//
// Reservations are deliberately short lived. Competios calls the provider
// before entering Repository.Update and persists the complete proof with the
// resulting transition; repository transaction callbacks must remain free of
// network calls.
type EnrollmentAuthorityReservation struct {
	ProviderID    string                      `json:"providerID"`
	ReservationID string                      `json:"reservationID"`
	// CommandDigest is an optional provider-private binding used by adapters
	// whose transaction validator needs to reconstitute an opaque upstream
	// reservation. Other providers may leave it empty.
	CommandDigest string                      `json:"commandDigest,omitempty"`
	CommandID     string                      `json:"commandID"`
	SubjectUserID string                      `json:"subjectUserID"`
	ActorRole     string                      `json:"actorRole"`
	ScopeID       string                      `json:"scopeID"`
	Decision      EnrollmentAuthorityDecision `json:"decision"`
	Revision      string                      `json:"revision"`
	EvidenceID    string                      `json:"evidenceID"`
	ReservedAt    time.Time                   `json:"reservedAt"`
	ExpiresAt     time.Time                   `json:"expiresAt"`
}

type ReservedIndividualEnrollmentIdentity struct {
	IndividualEnrollmentIdentity
	Reservation EnrollmentAuthorityReservation
}

// ManagedIndividualEnrollmentAuthority adds the durable mutation reservation
// required by managed enrolment while retaining current identity resolution
// for participant-scoped reads and the released M4a service.
type ManagedIndividualEnrollmentAuthority interface {
	IndividualEnrollmentAuthority
	ReserveIndividualEnrollmentIdentity(
		context.Context,
		competioscontract.CallerContext,
		EnrollmentAuthorityReservationRequest,
	) (ReservedIndividualEnrollmentIdentity, error)
}

type ReservedCompetitionOrganiserIdentity struct {
	CompetitionOrganiserIdentity
	Reservation EnrollmentAuthorityReservation
}

// CompetitionOrganiserAuthority resolves current organiser authority for reads
// and reserves mutation authority for the owning Space. Implementations must
// authenticate the caller and must not infer authority from a caller-authored
// Space or role.
type CompetitionOrganiserAuthority interface {
	ResolveCompetitionOrganiser(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
	) (CompetitionOrganiserIdentity, error)
	ReserveCompetitionOrganiser(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
		EnrollmentAuthorityReservationRequest,
	) (ReservedCompetitionOrganiserIdentity, error)
}

// TeamEnrollmentIdentity is a trusted current authority snapshot for proposing
// an entry or viewing an existing attempt for one canonical Team Space.
type TeamEnrollmentIdentity struct {
	UserID      string
	TeamSpaceID SpaceID
	Role        string
	EvidenceID  string
}

// TeamEntryAcceptance is the trusted immutable acceptance snapshot. The roster
// is historical Competios evidence; current Team membership remains external.
type TeamEntryAcceptance struct {
	TeamEnrollmentIdentity
	AcceptedAt time.Time
	Roster     []RosterMember
}

type ReservedTeamEnrollmentIdentity struct {
	TeamEnrollmentIdentity
	Reservation EnrollmentAuthorityReservation
}

type ReservedTeamEntryAcceptance struct {
	TeamEntryAcceptance
	Reservation EnrollmentAuthorityReservation
}

// TeamEnrollmentAuthority separates proposal, acceptance and manager-view
// checks. A proposal never commits the Team; acceptance independently resolves
// current captain/manager authority and the immutable accepted roster.
type TeamEnrollmentAuthority interface {
	ReserveTeamEntryProposal(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
		EnrollmentAuthorityReservationRequest,
	) (ReservedTeamEnrollmentIdentity, error)
	ReserveTeamEntryAcceptance(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
		[]string,
		EnrollmentAuthorityReservationRequest,
	) (ReservedTeamEntryAcceptance, error)
	ResolveTeamEntryManager(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
	) (TeamEnrollmentIdentity, error)
	ReserveTeamEntryManager(
		context.Context,
		competioscontract.CallerContext,
		SpaceID,
		EnrollmentAuthorityReservationRequest,
	) (ReservedTeamEnrollmentIdentity, error)
}
