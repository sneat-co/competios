package competios

import (
	"encoding/json"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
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
	ParticipantKindPerson         ParticipantKind = "person"
	ParticipantKindPair           ParticipantKind = "pair"
	ParticipantKindTeam           ParticipantKind = "team"
	ParticipantKindProviderEntity ParticipantKind = "provider-entity"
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
	// FormatKindByeCapableKnockoutV1 is deliberately distinct from the
	// released exact-capacity descriptor. Its rounds still select the bounded
	// bracket capacity; lock freezes a confirmed count in the upper half of
	// that bracket and records deterministic first-round bye advances.
	FormatKindByeCapableKnockoutV1 FormatKind = "bye-capable-knockout-v1"
	FormatKindPreferans9           FormatKind = "preferans-9"
	// FormatKindRoundRobin is the fixed complete two-sided round-robin. Every
	// ordered pair of confirmed entries plays exactly once (n(n-1) battles for
	// n entries). Zero or one entry produces zero battles; all entries remain
	// in the competition after every battle (no elimination). The format
	// accepts any non-negative entry count and never waitlists entrants.
	FormatKindRoundRobin FormatKind = "round-robin"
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
	case FormatKindByeCapableKnockoutV1:
		if f.KnockoutRounds < 1 || f.KnockoutRounds > 8 {
			return 0, ErrInvalidFormat
		}
		// Capacity, rather than a caller-supplied entrant count, bounds
		// enrolment. The immutable lock snapshot is the authoritative actual
		// count, keeping the descriptor source-compatible and fail-closed.
		return 1 << f.KnockoutRounds, nil
	case FormatKindPreferans9:
		return 9, nil
	case FormatKindRoundRobin:
		// Round-robin accepts any non-negative entry count; there is no
		// capacity ceiling. Return a sentinel that enroll() treats as
		// "never full". The lockEnrollment path has its own round-robin guard
		// and never checks RequiredEntries for capacity.
		return roundRobinUnlimitedCapacity, nil
	default:
		return 0, ErrInvalidFormat
	}
}

// roundRobinUnlimitedCapacity is a sentinel that keeps enroll() from
// waitlisting entrants for a round-robin competition. It is intentionally not
// math.MaxInt so that the int arithmetic in enroll() stays safe.
const roundRobinUnlimitedCapacity = 1<<24 - 1

// MinimumEntriesToLock is intentionally separate from capacity. Only the
// versioned bye-capable descriptor can lock short of capacity; legacy fixed
// knockout retains its published exact-capacity cancellation rule.
func (f Format) MinimumEntriesToLock() (int, error) {
	if f.Kind == FormatKindRoundRobin {
		// Round-robin never cancels due to too few entrants: zero or one
		// entrant produces zero battles and a valid (trivially complete)
		// competition.
		return 0, nil
	}
	capacity, err := f.RequiredEntries()
	if err != nil {
		return 0, err
	}
	if f.Kind == FormatKindByeCapableKnockoutV1 {
		// Confining the count to at least half capacity makes every automatic
		// advance a first-round bye. Exactly half capacity is valid: the first
		// round then consists entirely of explicit bye advances into the next
		// stage. A two-slot bracket still needs two actual entrants.
		return max(2, capacity/2), nil
	}
	return capacity, nil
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

// VersionSelectionEntry is one append-only record of a pre-deadline version
// choice for a provider-entity entry. The full history is retained so every
// selection is auditable after the freeze.
type VersionSelectionEntry struct {
	CommandID  string               `json:"commandID"`
	VersionID  ParticipantVersionID `json:"versionID"`
	SelectedAt time.Time            `json:"selectedAt"`
}

// DisclosureStatus is the bounded state for source-disclosure verification.
// Only provider-entity entries carry this field; it is always omitted for
// person and team entries.
type DisclosureStatus string

const (
	DisclosureStatusPending              DisclosureStatus = "pending"
	DisclosureStatusVerified             DisclosureStatus = "verified"
	DisclosureStatusFailed               DisclosureStatus = "failed"
	DisclosureStatusWaivedByAdjudication DisclosureStatus = "waived-by-adjudication"
)

// FrozenEntrySnapshot is the immutable snapshot fixed atomically by the
// deadline-freeze command. It stores the public presentation facts and
// eligibility evidence actually judged so that later profile, team,
// repository or ownership changes cannot rewrite history.
type FrozenEntrySnapshot struct {
	EntryID         EntryID              `json:"entryID"`
	ParticipantID   ParticipantID        `json:"participantID"`
	Kind            ParticipantKind      `json:"kind"`
	FrozenVersionID ParticipantVersionID `json:"frozenVersionID,omitempty"`
	// ArtifactDigest is the Chess-retained artifact digest bound to FrozenVersionID.
	// Only present for provider-entity entries.
	ArtifactDigest string `json:"artifactDigest,omitempty"`
	// ProviderReceipt is the opaque game-issued validate-and-retain receipt.
	// Only present for provider-entity entries.
	ProviderReceipt  string           `json:"providerReceipt,omitempty"`
	DisclosureStatus DisclosureStatus `json:"disclosureStatus,omitempty"`
	FrozenAt         time.Time        `json:"frozenAt"`
}

type Entry struct {
	ID            EntryID         `json:"id"`
	ParticipantID ParticipantID   `json:"participantID"`
	Kind          ParticipantKind `json:"kind"`
	Roster        []RosterMember  `json:"roster,omitempty"`
	Acceptance    EntryAcceptance `json:"acceptance"`
	SeedRank      int             `json:"seedRank,omitempty"`
	// DisplayName is the human-readable name for organiser-entered participants.
	// Empty for provider-entity entries (those use their provider-managed profile).
	DisplayName string `json:"displayName,omitempty"`
	// PublicDisplayName records the entrant's consent or the organiser's
	// attestation that DisplayName may appear on anonymous public pages.
	// False is fail-closed and projects as a stable "Contestant N" label.
	PublicDisplayName bool      `json:"publicDisplayName,omitempty"`
	WithdrawnAt       time.Time `json:"withdrawnAt,omitempty"`
	// VersionSelections is the append-only pre-deadline selection history.
	// Non-nil only for provider-entity entries.
	VersionSelections []VersionSelectionEntry `json:"versionSelections,omitempty"`
	// FrozenSnapshot is set atomically by the freeze command and is immutable
	// afterward. Non-nil only for provider-entity entries after freeze.
	FrozenSnapshot *FrozenEntrySnapshot `json:"frozenSnapshot,omitempty"`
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

// ByeAdvance is immutable enrolment-lock evidence. It deliberately is not a
// Contest, game launch, or game result: it only assigns a seeded entrant to a
// concrete downstream qualification slot which otherwise would have been fed
// by a first-round contest.
type ByeAdvance struct {
	ID                   string    `json:"id"`
	EntryID              EntryID   `json:"entryID"`
	DestinationContestID ContestID `json:"destinationContestID"`
	SlotIndex            int       `json:"slotIndex"`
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
	ID                ContestID                   `json:"id"`
	StageIndex        int                         `json:"stageIndex"`
	Index             int                         `json:"index"`
	Slots             []Slot                      `json:"slots"`
	AdvanceCount      int                         `json:"advanceCount"`
	Destinations      []QualificationDestination  `json:"destinations,omitempty"`
	Status            ContestStatus               `json:"status"`
	Results           []OrderedResult             `json:"results,omitempty"`
	EffectiveResultID ResultID                    `json:"effectiveResultID,omitempty"`
	Revision          int64                       `json:"revision"`
	Scheduling        SchedulingDetails           `json:"scheduling"`
	Lineups           []LineupSnapshot            `json:"lineups,omitempty"`
	Adjudications     []Adjudication              `json:"adjudications,omitempty"`
	ExecutionEvents   []ExecutionEventAttestation `json:"executionEvents,omitempty"`
	StartedAt         time.Time                   `json:"startedAt,omitempty"`
	ExecutionBinding  *ExecutionBinding           `json:"executionBinding,omitempty"`
	// ExecutionHistory retains superseded bindings after an adjudicated replay.
	// Each event and result can therefore be revalidated against the immutable
	// request/receipt that originally authorized it.
	ExecutionHistory  []ExecutionBinding        `json:"executionHistory,omitempty"`
	PendingExecution  *PendingExecution         `json:"pendingExecution,omitempty"`
	PendingScheduling *PendingSchedulingRequest `json:"pendingScheduling,omitempty"`
}

// ExecutionEventAttestation retains the accepted provider lifecycle fact.
// Its profile-specific evidence remains in the generic external contract; the
// competition aggregate never reinterprets game mechanics.
type ExecutionEventAttestation struct {
	CommandID string                            `json:"commandID"`
	Event     contract4competios.ExecutionEvent `json:"event"`
}

type PendingSchedulingRequest struct {
	CommandID                string           `json:"commandID"`
	PayloadHash              string           `json:"payloadHash"`
	Intent                   SchedulingIntent `json:"intent"`
	ReservedAggregateVersion int64            `json:"reservedAggregateVersion"`
	RequestedAt              time.Time        `json:"requestedAt"`
}

// PendingExecution is the reserve side of the durable execution handoff.
// It stores the complete immutable request, never a game-specific side map.
type PendingExecution struct {
	CommandID                string                              `json:"commandID"`
	AdapterID                contract4competios.AdapterID        `json:"adapterID"`
	PayloadHash              string                              `json:"payloadHash"`
	Request                  contract4competios.ExecutionRequest `json:"request"`
	ReservedAggregateVersion int64                               `json:"reservedAggregateVersion"`
	RequestedAt              time.Time                           `json:"requestedAt"`
}

// ExecutionBinding is the accepted provider receipt together with the exact
// frozen request it acknowledges. Provider IDs, artifact facts and profiles
// are generic contract values rather than Chess concepts.
type ExecutionBinding struct {
	Request contract4competios.ExecutionRequest `json:"request"`
	Receipt contract4competios.ExecutionReceipt `json:"receipt"`
	BoundAt time.Time                           `json:"boundAt"`
}

// ProviderExecutedLaunchInput contains the immutable participant-version and
// runtime facts selected by an authorised provider workflow. It deliberately
// has no human lineup, source repository, runner, or game-mechanic fields.
type ProviderExecutedLaunchInput struct {
	Slots         []contract4competios.ExecutionSlot       `json:"slots"`
	Configuration contract4competios.ProviderConfiguration `json:"configuration"`
	NotBefore     time.Time                                `json:"notBefore,omitempty"`
	Deadline      time.Time                                `json:"deadline,omitempty"`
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
	ID                 ResultID                              `json:"id"`
	ContestID          ContestID                             `json:"contestID"`
	RulesetVersion     string                                `json:"rulesetVersion"`
	ExecutionRequestID contract4competios.ExecutionRequestID `json:"executionRequestID"`
	ProviderID         contract4competios.ProviderID         `json:"providerID"`
	AdapterID          contract4competios.AdapterID          `json:"adapterID"`
	ProviderInstanceID contract4competios.ProviderInstanceID `json:"providerInstanceID"`
	ExecutionCommandID contract4competios.CommandID          `json:"executionCommandID"`
	ExecutionEventID   contract4competios.ExecutionEventID   `json:"executionEventID"`
	Evidence           contract4competios.CompletionEvidence `json:"evidence"`
	SupersedesResultID ResultID                              `json:"supersedesResultID,omitempty"`
	Placements         []Placement                           `json:"placements"`
	SubmittedAt        time.Time                             `json:"submittedAt"`
	Outcome            SubmitResultOutcome                   `json:"outcome"`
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
	ID                       CompetitionID            `json:"id"`
	Name                     string                   `json:"name"`
	OwnerSpaceID             SpaceID                  `json:"ownerSpaceID"`
	LeagueSpaceID            SpaceID                  `json:"leagueSpaceID,omitempty"`
	GameID                   string                   `json:"gameID"`
	RulesetVersion           string                   `json:"rulesetVersion"`
	ParticipantKind          ParticipantKind          `json:"participantKind"`
	Visibility               Visibility               `json:"visibility"`
	EnrollmentPolicy         EnrollmentPolicy         `json:"enrollmentPolicy"`
	Format                   Format                   `json:"format"`
	RosterPolicy             RosterPolicy             `json:"rosterPolicy"`
	PostLockWithdrawalPolicy PostLockWithdrawalPolicy `json:"postLockWithdrawalPolicy"`
	// ExecutionPolicy is the closed discriminated union selecting either
	// participant-scheduled or provider-executed execution for every contest in
	// this competition. It must be set before enrolment lock and is immutable
	// afterwards; Validate enforces post-freeze immutability.
	// A zero-value (empty Kind) is only valid before lock.
	ExecutionPolicy   ExecutionPolicy             `json:"executionPolicy"`
	Status            CompetitionStatus           `json:"status"`
	Entries           []Entry                     `json:"entries,omitempty"`
	Waitlist          []Entry                     `json:"waitlist,omitempty"`
	Withdrawals       []WithdrawalRecord          `json:"withdrawals,omitempty"`
	Stages            []Stage                     `json:"stages,omitempty"`
	ProcessedCommands map[string]ProcessedCommand `json:"processedCommands,omitempty"`
	Seeding           *SeedingSnapshot            `json:"seeding,omitempty"`
	Version           int64                       `json:"version"`
	CreatedAt         time.Time                   `json:"createdAt"`
	LockedAt          time.Time                   `json:"lockedAt,omitempty"`
	CompletedAt       time.Time                   `json:"completedAt,omitempty"`
	CancelledAt       time.Time                   `json:"cancelledAt,omitempty"`
}

// ByeAdvances derives immutable bye evidence from the frozen placement
// snapshot. It is deliberately an additive method rather than a field on the
// released SeedingSnapshot aggregate shape, preserving external positional
// literals while keeping the evidence independently inspectable.
func (c *Competition) ByeAdvances() []ByeAdvance {
	if c == nil || c.Seeding == nil {
		return nil
	}
	_, byes, err := buildStagesWithByeAdvances(c.ID, c.Format, c.Seeding.Placements)
	if err != nil {
		return nil
	}
	return append([]ByeAdvance(nil), byes...)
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
	// ExecutionPolicy selects the execution mode for this competition. When
	// provided at creation time it is recorded on the aggregate and frozen at
	// lock. An empty Kind is allowed at creation (deferred selection); the
	// competition will not pass lockEnrollment without a valid policy.
	ExecutionPolicy ExecutionPolicy
	CreatedAt       time.Time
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

// EventAcknowledgementOutcome is the durable domain receipt behind the
// external contract acknowledgement. The external event ID is the business
// idempotency key; same ID with another canonical body fails closed.
type EventAcknowledgementOutcome struct {
	Replayed  bool
	ContestID ContestID
}

type LaunchContestOutcome struct {
	Replayed           bool
	ContestID          ContestID
	ExecutionRequestID contract4competios.ExecutionRequestID
	ProviderInstanceID contract4competios.ProviderInstanceID
}

type AdjudicationOutcome struct {
	Replayed         bool
	ContestID        ContestID
	Action           AdjudicationAction
	ContestStatus    ContestStatus
	AdvancedEntryIDs []EntryID
	CompetitionEnded bool
}
