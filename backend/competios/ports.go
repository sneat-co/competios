package competios

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type RulesetRef struct {
	GameID          string
	RulesetVersion  string
	ParticipantKind ParticipantKind
	RosterPolicy    RosterPolicy
}

type EnrollmentAuthorizer interface {
	AuthorizeEnrollment(
		ctx context.Context,
		competition Competition,
		entry Entry,
	) error
}

type TeamAuthority interface {
	ValidateTeamAcceptance(
		ctx context.Context,
		teamSpaceID SpaceID,
		acceptance EntryAcceptance,
		roster []RosterMember,
	) error
}

type AdjudicationAuthorizer interface {
	AuthorizeAdjudication(
		ctx context.Context,
		competition Competition,
		contest Contest,
		input AdjudicationInput,
	) error
}

type RulesetValidator interface {
	ValidateCompetition(ctx context.Context, ruleset RulesetRef) error
	ValidateEntry(ctx context.Context, ruleset RulesetRef, entry Entry) error
	ValidateLineups(
		ctx context.Context,
		ruleset RulesetRef,
		contest Contest,
		lineups []LineupSnapshot,
	) error
	ValidateResult(
		ctx context.Context,
		ruleset RulesetRef,
		contest Contest,
		result OrderedResult,
	) error
}

type SchedulingPort interface {
	CreateSchedulingRequest(
		ctx context.Context,
		commandID string,
		competitionID CompetitionID,
		contest Contest,
		windowStartsAt time.Time,
		windowEndsAt time.Time,
		deadlineAt time.Time,
	) (requestID string, err error)
	AuthorizeScheduleConfirmation(
		ctx context.Context,
		commandID string,
		competitionID CompetitionID,
		contest Contest,
		startsAt time.Time,
	) error
}

// ExecutionProvider is the configured game execution boundary. The game owns
// canonical request transport and opaque-token issuance, then receives the
// exact sealed envelope it issued. It deliberately exposes no game side,
// colour, bot or runtime vocabulary.
type ExecutionProvider interface {
	// IssueExecutionLaunchEnvelope creates raw transport and game-issued opaque
	// authority as one fact. Competios never receives verified claims.
	IssueExecutionLaunchEnvelope(context.Context, contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error)
	// LaunchRawExecution sends that exact envelope. The game verifies its opaque
	// token against bytes/route before decoding it into a private launch method.
	LaunchRawExecution(context.Context, contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error)
	ProviderID() contract4competios.ProviderID
	AdapterID() contract4competios.AdapterID
	GameID() string
	CallbackResource(contract4competios.ExecutionRequestID) contract4competios.CallbackResource
}
