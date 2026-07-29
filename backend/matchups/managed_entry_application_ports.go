package matchups

import (
	"context"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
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

// CompetitionOrganiserAuthority resolves current organiser authority for the
// owning Space. Implementations must authenticate the caller and must not infer
// authority from a caller-authored Space or role.
type CompetitionOrganiserAuthority interface {
	ResolveCompetitionOrganiser(
		context.Context,
		matchupscontract.CallerContext,
		SpaceID,
	) (CompetitionOrganiserIdentity, error)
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
// is historical MatchUps evidence; current Team membership remains external.
type TeamEntryAcceptance struct {
	TeamEnrollmentIdentity
	AcceptedAt time.Time
	Roster     []RosterMember
}

// TeamEnrollmentAuthority separates proposal, acceptance and manager-view
// checks. A proposal never commits the Team; acceptance independently resolves
// current captain/manager authority and the immutable accepted roster.
type TeamEnrollmentAuthority interface {
	ResolveTeamEntryProposal(
		context.Context,
		matchupscontract.CallerContext,
		SpaceID,
	) (TeamEnrollmentIdentity, error)
	ResolveTeamEntryAcceptance(
		context.Context,
		matchupscontract.CallerContext,
		SpaceID,
		[]string,
	) (TeamEntryAcceptance, error)
	ResolveTeamEntryManager(
		context.Context,
		matchupscontract.CallerContext,
		SpaceID,
	) (TeamEnrollmentIdentity, error)
}
