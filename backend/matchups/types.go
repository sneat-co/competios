package matchups

import (
	"encoding/json"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

type CompetitionID string
type EntryID string
type ParticipantID string
type ContestID string
type ResultID string
type SpaceID string

type CompetitionStatus string

const (
	CompetitionStatusEnrolling CompetitionStatus = "enrolling"
	CompetitionStatusLocked    CompetitionStatus = "locked"
	CompetitionStatusActive    CompetitionStatus = "active"
	CompetitionStatusCompleted CompetitionStatus = "completed"
	CompetitionStatusCancelled CompetitionStatus = "cancelled"
)

type ParticipantKind string

const (
	ParticipantKindIndividual ParticipantKind = "individual"
	ParticipantKindTeam       ParticipantKind = "team"
)

type Visibility string

const (
	VisibilityPublic   Visibility = "public"
	VisibilityUnlisted Visibility = "unlisted"
)

type EnrollmentPolicy string

const (
	EnrollmentPolicyOpen             EnrollmentPolicy = "open"
	EnrollmentPolicyApprovalRequired EnrollmentPolicy = "approval-required"
	EnrollmentPolicyInviteOnly       EnrollmentPolicy = "invite-only"
)

type FormatKind string

const (
	FormatKindFixedKnockout FormatKind = "fixed-knockout"
	FormatKindPreferans9    FormatKind = "preferans-9"
)

type Format struct {
	Kind                 FormatKind `json:"kind"`
	KnockoutRounds       int        `json:"knockoutRounds,omitempty"`
	AllowQualifierFanout bool       `json:"allowQualifierFanout,omitempty"`
}

func (f Format) RequiredEntries() (int, error) {
	switch f.Kind {
	case FormatKindFixedKnockout:
		if f.KnockoutRounds < 1 || f.KnockoutRounds > 8 {
			return 0, ErrInvalidFormat
		}
		return 1 << f.KnockoutRounds, nil
	case FormatKindPreferans9:
		return 9, nil
	default:
		return 0, ErrInvalidFormat
	}
}

type RosterMember struct {
	UserID string `json:"userID"`
}

type EntryAcceptance struct {
	ActorUserID string    `json:"actorUserID"`
	ActorRole   string    `json:"actorRole"`
	EvidenceID  string    `json:"evidenceID"`
	AcceptedAt  time.Time `json:"acceptedAt"`
}

type Entry struct {
	ID            EntryID         `json:"id"`
	ParticipantID ParticipantID   `json:"participantID"`
	Kind          ParticipantKind `json:"kind"`
	Roster        []RosterMember  `json:"roster,omitempty"`
	Acceptance    EntryAcceptance `json:"acceptance"`
	SeedRank      int             `json:"seedRank,omitempty"`
	WithdrawnAt   time.Time       `json:"withdrawnAt,omitempty"`
}

type PostLockWithdrawalPolicy string

const PostLockWithdrawalPolicyForfeit PostLockWithdrawalPolicy = "forfeit"

type QualificationSource struct {
	ContestID      ContestID `json:"contestID"`
	QualifierIndex int       `json:"qualifierIndex"`
}

type Slot struct {
	EntryID EntryID              `json:"entryID,omitempty"`
	Source  *QualificationSource `json:"source,omitempty"`
}

type QualificationDestination struct {
	QualifierIndex       int       `json:"qualifierIndex"`
	DestinationContestID ContestID `json:"destinationContestID"`
	SlotIndex            int       `json:"slotIndex"`
}

type ContestStatus string

const (
	ContestStatusPending              ContestStatus = "pending"
	ContestStatusReady                ContestStatus = "ready"
	ContestStatusAwaitingTiebreak     ContestStatus = "awaiting-tiebreak"
	ContestStatusAwaitingAdjudication ContestStatus = "awaiting-adjudication"
	ContestStatusStarted              ContestStatus = "started"
	ContestStatusCompleted            ContestStatus = "completed"
	ContestStatusVoided               ContestStatus = "voided"
)

type SchedulingStatus string

const (
	SchedulingStatusNotRequested         SchedulingStatus = "not-requested"
	SchedulingStatusNegotiating          SchedulingStatus = "negotiating"
	SchedulingStatusConfirmed            SchedulingStatus = "confirmed"
	SchedulingStatusAwaitingAdjudication SchedulingStatus = "awaiting-adjudication"
)

type SchedulingDetails struct {
	RequestID        string           `json:"requestID,omitempty"`
	Status           SchedulingStatus `json:"status"`
	WindowStartsAt   time.Time        `json:"windowStartsAt,omitempty"`
	WindowEndsAt     time.Time        `json:"windowEndsAt,omitempty"`
	DeadlineAt       time.Time        `json:"deadlineAt,omitempty"`
	ConfirmedStartAt time.Time        `json:"confirmedStartAt,omitempty"`
}

type SchedulingIntent struct {
	ContestID      ContestID `json:"contestID"`
	WindowStartsAt time.Time `json:"windowStartsAt"`
	WindowEndsAt   time.Time `json:"windowEndsAt"`
	DeadlineAt     time.Time `json:"deadlineAt"`
}

type LineupSnapshot struct {
	EntryID  EntryID        `json:"entryID"`
	Members  []RosterMember `json:"members"`
	LockedAt time.Time      `json:"lockedAt"`
}

type AdjudicationAction string

const (
	AdjudicationActionConfirm AdjudicationAction = "confirm"
	AdjudicationActionVoid    AdjudicationAction = "void"
	AdjudicationActionReplay  AdjudicationAction = "replay"
	AdjudicationActionForfeit AdjudicationAction = "forfeit"
)

type Adjudication struct {
	ID                string             `json:"id"`
	Action            AdjudicationAction `json:"action"`
	ActorUserID       string             `json:"actorUserID"`
	Reason            string             `json:"reason"`
	AffectedRevision  int64              `json:"affectedRevision"`
	ForfeitedEntryID  EntryID            `json:"forfeitedEntryID,omitempty"`
	EffectiveResultID ResultID           `json:"effectiveResultID,omitempty"`
	Placements        []Placement        `json:"placements,omitempty"`
	ConfirmedStartAt  time.Time          `json:"confirmedStartAt,omitempty"`
	CreatedAt         time.Time          `json:"createdAt"`
}

type AdjudicationInput struct {
	ID               string             `json:"id"`
	ContestID        ContestID          `json:"contestID"`
	Action           AdjudicationAction `json:"action"`
	ActorUserID      string             `json:"actorUserID"`
	Reason           string             `json:"reason"`
	ExpectedRevision int64              `json:"expectedRevision"`
	ForfeitedEntryID EntryID            `json:"forfeitedEntryID,omitempty"`
	Placements       []Placement        `json:"placements,omitempty"`
	ConfirmedStartAt time.Time          `json:"confirmedStartAt,omitempty"`
}

type Contest struct {
	ID                ContestID                       `json:"id"`
	StageIndex        int                             `json:"stageIndex"`
	Index             int                             `json:"index"`
	Slots             []Slot                          `json:"slots"`
	AdvanceCount      int                             `json:"advanceCount"`
	Destinations      []QualificationDestination      `json:"destinations,omitempty"`
	Status            ContestStatus                   `json:"status"`
	Results           []OrderedResult                 `json:"results,omitempty"`
	EffectiveResultID ResultID                        `json:"effectiveResultID,omitempty"`
	Revision          int64                           `json:"revision"`
	Scheduling        SchedulingDetails               `json:"scheduling"`
	Lineups           []LineupSnapshot                `json:"lineups,omitempty"`
	Adjudications     []Adjudication                  `json:"adjudications,omitempty"`
	StartAttestations []ContestStartAttestation       `json:"startAttestations,omitempty"`
	ContestStartID    matchupscontract.ContestStartID `json:"contestStartID,omitempty"`
	StartedAt         time.Time                       `json:"startedAt,omitempty"`
	GameBinding       *GameBinding                    `json:"gameBinding,omitempty"`
	PendingGameLaunch *PendingGameLaunch              `json:"pendingGameLaunch,omitempty"`
	PendingScheduling *PendingSchedulingRequest       `json:"pendingScheduling,omitempty"`
}

type ContestStartAttestation struct {
	CommandID string                        `json:"commandID"`
	Start     matchupscontract.ContestStart `json:"start"`
}

type PendingSchedulingRequest struct {
	CommandID                string           `json:"commandID"`
	PayloadHash              string           `json:"payloadHash"`
	Intent                   SchedulingIntent `json:"intent"`
	ReservedAggregateVersion int64            `json:"reservedAggregateVersion"`
	RequestedAt              time.Time        `json:"requestedAt"`
}

type PendingGameLaunch struct {
	CommandID                string                         `json:"commandID"`
	AdapterID                string                         `json:"adapterID"`
	PayloadHash              string                         `json:"payloadHash"`
	Request                  matchupscontract.LaunchRequest `json:"request"`
	ReservedAggregateVersion int64                          `json:"reservedAggregateVersion"`
	RequestedAt              time.Time                      `json:"requestedAt"`
}

type GameBinding struct {
	AdapterID       string                            `json:"adapterID"`
	GameInstanceID  string                            `json:"gameInstanceID"`
	LaunchCommandID string                            `json:"launchCommandID"`
	Assignments     []matchupscontract.SideAssignment `json:"assignments"`
	LaunchedAt      time.Time                         `json:"launchedAt"`
}

type Stage struct {
	Index    int       `json:"index"`
	Name     string    `json:"name"`
	Contests []Contest `json:"contests"`
}

type PlacementStatus string

const (
	PlacementStatusFinished     PlacementStatus = "finished"
	PlacementStatusForfeited    PlacementStatus = "forfeited"
	PlacementStatusDisqualified PlacementStatus = "disqualified"
	PlacementStatusDidNotFinish PlacementStatus = "did-not-finish"
)

type Placement struct {
	EntryID EntryID         `json:"entryID"`
	Rank    int             `json:"rank"`
	Status  PlacementStatus `json:"status"`
}

type OrderedResult struct {
	ID                   ResultID            `json:"id"`
	ContestID            ContestID           `json:"contestID"`
	RulesetVersion       string              `json:"rulesetVersion"`
	GameAdapterID        string              `json:"gameAdapterID"`
	GameInstanceID       string              `json:"gameInstanceID"`
	LaunchCommandID      string              `json:"launchCommandID"`
	SubmitCommandID      string              `json:"submitCommandID"`
	SupersedesResultID   ResultID            `json:"supersedesResultID,omitempty"`
	Placements           []Placement         `json:"placements"`
	SubmittedAt          time.Time           `json:"submittedAt"`
	SubmittedAtDefaulted bool                `json:"submittedAtDefaulted,omitempty"`
	Outcome              SubmitResultOutcome `json:"outcome"`
}

type ProcessedCommand struct {
	Action                   string          `json:"action"`
	PayloadHash              string          `json:"payloadHash"`
	Outcome                  json.RawMessage `json:"outcome"`
	PreviousAggregateVersion int64           `json:"previousAggregateVersion"`
	ReservedAggregateVersion int64           `json:"reservedAggregateVersion,omitempty"`
	AggregateVersion         int64           `json:"aggregateVersion"`
	ProcessedAt              time.Time       `json:"processedAt"`
}

type RosterPolicy struct {
	MinTeamMembers int `json:"minTeamMembers"`
	MaxTeamMembers int `json:"maxTeamMembers"`
}

type SeedingSnapshot struct {
	Policy            SeedPolicy `json:"policy"`
	RandomSeed        int64      `json:"randomSeed,omitempty"`
	AdminOrder        []EntryID  `json:"adminOrder,omitempty"`
	RankingSnapshotID string     `json:"rankingSnapshotID,omitempty"`
	Placements        []EntryID  `json:"placements"`
	ActorUserID       string     `json:"actorUserID"`
	FrozenAt          time.Time  `json:"frozenAt"`
}

type WithdrawalRecord struct {
	CommandID                      string      `json:"commandID"`
	EntrySnapshot                  Entry       `json:"entrySnapshot"`
	WasWaitlisted                  bool        `json:"wasWaitlisted,omitempty"`
	PostLock                       bool        `json:"postLock,omitempty"`
	PromotedEntryID                EntryID     `json:"promotedEntryID,omitempty"`
	AwaitingAdjudicationContestIDs []ContestID `json:"awaitingAdjudicationContestIDs,omitempty"`
	WithdrawnAt                    time.Time   `json:"withdrawnAt"`
}

// ManagedEntryAttempt is the durable participation ledger introduced for
// invitation, team acceptance, and organiser-managed enrolment. Entries and
// Waitlist intentionally continue to contain accepted competitors only; an
// attempt records the earlier and terminal states that are not competitors.
//
// ParticipantID is opaque. For a Team Space it is the canonical Team Space ID
// supplied by the application authority, never a display name or a roster
// inference. SelectedMembers are the requester-selected references, whereas
// AcceptedEntry.Roster is the trusted immutable roster snapshot accepted by a
// qualified team authority.
type ManagedEntryAttempt struct {
	EntryID             EntryID                  `json:"entryID"`
	ParticipantID       ParticipantID            `json:"participantID"`
	Kind                ParticipantKind          `json:"kind"`
	Origin              ManagedEntryOrigin       `json:"origin"`
	InvitationCommandID string                   `json:"invitationCommandID,omitempty"`
	SelectedMembers     []RosterMember           `json:"selectedMembers,omitempty"`
	AcceptedEntry       *Entry                   `json:"acceptedEntry,omitempty"`
	State               ManagedEntryState        `json:"state"`
	History             []ManagedEntryTransition `json:"history"`
}

type Competition struct {
	ID                       CompetitionID               `json:"id"`
	Name                     string                      `json:"name"`
	OwnerSpaceID             SpaceID                     `json:"ownerSpaceID"`
	LeagueSpaceID            SpaceID                     `json:"leagueSpaceID,omitempty"`
	GameID                   string                      `json:"gameID"`
	RulesetVersion           string                      `json:"rulesetVersion"`
	ParticipantKind          ParticipantKind             `json:"participantKind"`
	Visibility               Visibility                  `json:"visibility"`
	EnrollmentPolicy         EnrollmentPolicy            `json:"enrollmentPolicy"`
	Format                   Format                      `json:"format"`
	RosterPolicy             RosterPolicy                `json:"rosterPolicy"`
	PostLockWithdrawalPolicy PostLockWithdrawalPolicy    `json:"postLockWithdrawalPolicy"`
	Status                   CompetitionStatus           `json:"status"`
	Entries                  []Entry                     `json:"entries,omitempty"`
	Waitlist                 []Entry                     `json:"waitlist,omitempty"`
	Withdrawals              []WithdrawalRecord          `json:"withdrawals,omitempty"`
	ManagedEntryAttempts     []ManagedEntryAttempt       `json:"managedEntryAttempts,omitempty"`
	Stages                   []Stage                     `json:"stages,omitempty"`
	ProcessedCommands        map[string]ProcessedCommand `json:"processedCommands,omitempty"`
	Seeding                  *SeedingSnapshot            `json:"seeding,omitempty"`
	Version                  int64                       `json:"version"`
	CreatedAt                time.Time                   `json:"createdAt"`
	LockedAt                 time.Time                   `json:"lockedAt,omitempty"`
	CompletedAt              time.Time                   `json:"completedAt,omitempty"`
	CancelledAt              time.Time                   `json:"cancelledAt,omitempty"`
}

type NewCompetitionInput struct {
	ID                       CompetitionID
	Name                     string
	OwnerSpaceID             SpaceID
	LeagueSpaceID            SpaceID
	GameID                   string
	RulesetVersion           string
	ParticipantKind          ParticipantKind
	Visibility               Visibility
	EnrollmentPolicy         EnrollmentPolicy
	Format                   Format
	RosterPolicy             RosterPolicy
	PostLockWithdrawalPolicy PostLockWithdrawalPolicy
	CreatedAt                time.Time
}

type SubmitResultOutcome struct {
	Replayed         bool
	AwaitingTiebreak bool
	AdvancedEntryIDs []EntryID
	CompetitionEnded bool
}

type CreateCompetitionOutcome struct {
	Replayed      bool
	CompetitionID CompetitionID
}

type EnrollOutcome struct {
	Replayed   bool
	Waitlisted bool
}

type WithdrawalOutcome struct {
	Replayed                       bool
	WasWaitlisted                  bool
	PostLock                       bool
	PromotedEntryID                EntryID
	AwaitingAdjudicationContestIDs []ContestID
}

type LockEnrollmentOutcome struct {
	Replayed        bool
	Cancelled       bool
	RequiredEntries int
}

type SchedulingOutcome struct {
	Replayed  bool
	ContestID ContestID
	Status    SchedulingStatus
}

type LockLineupsOutcome struct {
	Replayed  bool
	ContestID ContestID
}

type StartContestOutcome struct {
	Replayed  bool
	ContestID ContestID
	StartedAt time.Time
}

type LaunchContestOutcome struct {
	Replayed       bool
	ContestID      ContestID
	AdapterID      string
	GameInstanceID string
}

type AdjudicationOutcome struct {
	Replayed         bool
	ContestID        ContestID
	Action           AdjudicationAction
	ContestStatus    ContestStatus
	AdvancedEntryIDs []EntryID
	CompetitionEnded bool
}
