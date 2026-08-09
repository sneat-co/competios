package competios

import (
	"context"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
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

type ResultAuthorizer interface {
	AuthorizeResult(
		ctx context.Context,
		competition Competition,
		contest Contest,
		result OrderedResult,
	) error
}

// ContestStartAuthorizer authenticates the configured game source that is
// delivering an actual-play attestation. The adapter must call it before
// returning a replay, so a former or forged source cannot retrieve outcomes
// merely by reusing a durable command ID.
type ContestStartAuthorizer interface {
	AuthorizeContestStart(
		ctx context.Context,
		competition Competition,
		contest Contest,
		start contract4competios.ContestStart,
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

// GameLauncher is a trusted configured game adapter. Callers do not choose its
// identity; Competios derives and persists it from this port.
type GameLauncher interface {
	contract4competios.GameLauncher
	AdapterID() string
	GameID() string
}
