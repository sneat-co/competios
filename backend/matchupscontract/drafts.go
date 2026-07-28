package matchupscontract

import (
	"context"
	"errors"
	"time"
)

// The IDs below are intentionally opaque to the application boundary. In
// particular, ValidatedTelegramUserRef is not a Telegram chat ID and carries
// no authorisation semantics by itself.
type ActorID string
type SpaceID string
type UserID string
type BotProfileID string
type ValidatedTelegramUserRef string
type DraftID string
type CommandID string

// AggregateVersion is the opaque mutation precondition. It advances for
// every business mutation, including deterministic expiry. A receipt-only
// replay advances neither version.
type AggregateVersion string

// ContentRevision is the opaque rendering revision. It advances when
// projected content, state or available actions change, but not for a replay
// that only reads a durable command receipt.
type ContentRevision string
type GameID string
type RulesetVersion string
type FormatTemplateID string
type StageID string
type DestinationID string
type InvitationID string
type ParticipantID string

var (
	ErrNotFound          = errors.New("matchups contract: resource not found")
	ErrStaleVersion      = errors.New("matchups contract: stale aggregate version")
	ErrInvalidTransition = errors.New("matchups contract: invalid lifecycle transition")
)

type PrincipalKind string

const (
	PrincipalAuthenticated PrincipalKind = "authenticated"
	PrincipalProvisional   PrincipalKind = "provisional-telegram"
	PrincipalAnonymous     PrincipalKind = "anonymous"
)

// ProvisionalTelegramPrincipal is produced by a host after validating the
// bot profile and Telegram user. It is not an application account and does
// not contain a Telegram chat identifier.
type ProvisionalTelegramPrincipal struct {
	BotProfileID    BotProfileID             `json:"botProfileID"`
	TelegramUserRef ValidatedTelegramUserRef `json:"telegramUserRef"`
}

// PrincipalRef deliberately has no role, ownership, authority evidence or
// chat fields. The application resolves those facts from configured ports.
type PrincipalRef struct {
	Kind        PrincipalKind                 `json:"kind"`
	ActorID     ActorID                       `json:"actorID,omitempty"`
	Provisional *ProvisionalTelegramPrincipal `json:"provisional,omitempty"`
}

func NewAuthenticatedPrincipal(actorID ActorID) PrincipalRef {
	return PrincipalRef{Kind: PrincipalAuthenticated, ActorID: actorID}
}

func NewProvisionalTelegramPrincipal(
	botProfileID BotProfileID,
	telegramUserRef ValidatedTelegramUserRef,
) PrincipalRef {
	return PrincipalRef{
		Kind: PrincipalProvisional,
		Provisional: &ProvisionalTelegramPrincipal{
			BotProfileID:    botProfileID,
			TelegramUserRef: telegramUserRef,
		},
	}
}

func NewAnonymousPrincipal() PrincipalRef {
	return PrincipalRef{Kind: PrincipalAnonymous}
}

// CallerContext is trusted host context. SpaceID may be an intended Space
// context for a provisional principal, but never asserts Space authority.
type CallerContext struct {
	Principal PrincipalRef `json:"principal"`
	SpaceID   SpaceID      `json:"spaceID,omitempty"`
}

type CommandMetadata struct {
	CommandID                CommandID        `json:"commandID"`
	ExpectedAggregateVersion AggregateVersion `json:"expectedAggregateVersion,omitempty"`
}

type ProjectionAudience string

const (
	ProjectionPublic      ProjectionAudience = "public"
	ProjectionParticipant ProjectionAudience = "participant"
	ProjectionTeamManager ProjectionAudience = "team-manager"
	ProjectionOrganiser   ProjectionAudience = "organiser"
)

type ParticipantKind string

const (
	ParticipantIndividual ParticipantKind = "individual"
	ParticipantTeam       ParticipantKind = "team-space"
)

type Visibility string

const (
	VisibilityPublic   Visibility = "public"
	VisibilityUnlisted Visibility = "unlisted"
)

type EnrolmentPolicy string

const (
	EnrolmentOpen             EnrolmentPolicy = "open"
	EnrolmentApprovalRequired EnrolmentPolicy = "approval-required"
	EnrolmentInviteOnly       EnrolmentPolicy = "invite-only"
)

type SeedingPolicy string

const (
	SeedingRandom SeedingPolicy = "random"
	SeedingManual SeedingPolicy = "manual"
)

type SchedulingPolicy string

const (
	SchedulingAfterDraw SchedulingPolicy = "after-draw"
)

type EconomicMode string

const (
	EconomicModeFree                    EconomicMode = "free"
	EconomicModeGoldCommitment          EconomicMode = "gold-commitment"
	EconomicModePaidParticipant         EconomicMode = "paid-participant-verification"
	EconomicModeServiceFee              EconomicMode = "service-fee"
	EconomicModeTelegramStarsServiceFee EconomicMode = "telegram-stars-service-payment"
)

type FormatParameters struct {
	Rounds           uint8 `json:"rounds,omitempty"`
	ParticipantCount uint8 `json:"participantCount,omitempty"`
	AdvancementCount uint8 `json:"advancementCount,omitempty"`
}

// FormatSelection contains only bounded, approved template parameters. The
// participant capacity is derived from the selected capability and is not
// accepted as caller input.
type FormatSelection struct {
	TemplateID FormatTemplateID `json:"templateID"`
	Parameters FormatParameters `json:"parameters,omitempty"`
}

type DraftContent struct {
	Title            string           `json:"title"`
	GameID           GameID           `json:"gameID"`
	RulesetVersion   RulesetVersion   `json:"rulesetVersion"`
	ParticipantKind  ParticipantKind  `json:"participantKind"`
	Visibility       Visibility       `json:"visibility"`
	EnrolmentPolicy  EnrolmentPolicy  `json:"enrolmentPolicy"`
	Format           FormatSelection  `json:"format"`
	SeedingPolicy    SeedingPolicy    `json:"seedingPolicy"`
	SchedulingPolicy SchedulingPolicy `json:"schedulingPolicy"`
	EconomicMode     EconomicMode     `json:"economicMode"`
}

// DraftPatch uses pointers so an omitted field is distinct from an explicit
// zero value. It contains no provider attestations or authority evidence;
// implementations obtain those from trusted configured providers.
type DraftPatch struct {
	Title            *string           `json:"title,omitempty"`
	GameID           *GameID           `json:"gameID,omitempty"`
	RulesetVersion   *RulesetVersion   `json:"rulesetVersion,omitempty"`
	ParticipantKind  *ParticipantKind  `json:"participantKind,omitempty"`
	Visibility       *Visibility       `json:"visibility,omitempty"`
	EnrolmentPolicy  *EnrolmentPolicy  `json:"enrolmentPolicy,omitempty"`
	Format           *FormatSelection  `json:"format,omitempty"`
	SeedingPolicy    *SeedingPolicy    `json:"seedingPolicy,omitempty"`
	SchedulingPolicy *SchedulingPolicy `json:"schedulingPolicy,omitempty"`
	EconomicMode     *EconomicMode     `json:"economicMode,omitempty"`
}

type DraftState string

const (
	DraftActive    DraftState = "active"
	DraftSubmitted DraftState = "submitted"
	DraftAbandoned DraftState = "abandoned"
	DraftExpired   DraftState = "expired"
)

type DraftValidationError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type DraftAction string

const (
	DraftActionEdit        DraftAction = "edit"
	DraftActionSubmit      DraftAction = "submit"
	DraftActionAbandon     DraftAction = "abandon"
	DraftActionMakePrimary DraftAction = "make-primary"
)

type DraftProjection struct {
	DraftID                DraftID                `json:"draftID"`
	AggregateVersion       AggregateVersion       `json:"aggregateVersion"`
	ContentRevision        ContentRevision        `json:"contentRevision"`
	State                  DraftState             `json:"state"`
	OwnerKind              PrincipalKind          `json:"ownerKind,omitempty"`
	OwningSpaceID          SpaceID                `json:"owningSpaceID,omitempty"`
	Content                DraftContent           `json:"content"`
	Capacity               uint16                 `json:"capacity,omitempty"`
	CreatedAt              time.Time              `json:"createdAt"`
	UpdatedAt              time.Time              `json:"updatedAt"`
	ExpiresAt              time.Time              `json:"expiresAt"`
	SubmittedCompetitionID CompetitionID          `json:"submittedCompetitionID,omitempty"`
	ValidationErrors       []DraftValidationError `json:"validationErrors,omitempty"`
	AvailableActions       []DraftAction          `json:"availableActions,omitempty"`
}

type DraftListProjection struct {
	PrimaryDraftID DraftID           `json:"primaryDraftID,omitempty"`
	Drafts         []DraftProjection `json:"drafts"`
}

type FormatCapacityOption struct {
	Rounds   uint8  `json:"rounds"`
	Capacity uint16 `json:"capacity"`
}

type QualificationDestination struct {
	DestinationID DestinationID `json:"destinationID"`
	TargetStageID StageID       `json:"targetStageID"`
	TargetContest uint16        `json:"targetContest"`
	TargetSlot    uint8         `json:"targetSlot"`
}

type FormatStageCapability struct {
	StageID                    StageID                    `json:"stageID"`
	ContestCount               uint16                     `json:"contestCount"`
	ParticipantCountPerContest uint8                      `json:"participantCountPerContest"`
	AdvancementCountPerContest uint8                      `json:"advancementCountPerContest"`
	QualificationDestinations  []QualificationDestination `json:"qualificationDestinations,omitempty"`
}

type FormatCapability struct {
	TemplateID                 FormatTemplateID        `json:"templateID"`
	DisplayName                string                  `json:"displayName"`
	Advanced                   bool                    `json:"advanced,omitempty"`
	ParticipantCountPerContest uint8                   `json:"participantCountPerContest"`
	AdvancementCountPerContest uint8                   `json:"advancementCountPerContest"`
	CapacityOptions            []FormatCapacityOption  `json:"capacityOptions,omitempty"`
	Stages                     []FormatStageCapability `json:"stages"`
}

const (
	FormatTemplateFixedKnockout FormatTemplateID = "fixed-knockout"
	FormatTemplatePreferans9    FormatTemplateID = "preferans-9"
)

// FixedKnockoutCapacity derives capacity without accepting a separately
// supplied, potentially inconsistent capacity.
func FixedKnockoutCapacity(rounds uint8) (uint16, bool) {
	if rounds == 0 || rounds > 8 {
		return 0, false
	}
	return uint16(1) << rounds, true
}

func FixedKnockoutFormatCapability() FormatCapability {
	options := make([]FormatCapacityOption, 0, 8)
	for rounds := uint8(1); rounds <= 8; rounds++ {
		capacity, _ := FixedKnockoutCapacity(rounds)
		options = append(options, FormatCapacityOption{Rounds: rounds, Capacity: capacity})
	}
	return FormatCapability{
		TemplateID:                 FormatTemplateFixedKnockout,
		DisplayName:                "Fixed knockout",
		ParticipantCountPerContest: 2,
		AdvancementCountPerContest: 1,
		CapacityOptions:            options,
		Stages: []FormatStageCapability{{
			StageID:                    StageID("knockout"),
			ParticipantCountPerContest: 2,
			AdvancementCountPerContest: 1,
		}},
	}
}

func Preferans9FormatCapability() FormatCapability {
	return FormatCapability{
		TemplateID:                 FormatTemplatePreferans9,
		DisplayName:                "Preferans 9",
		ParticipantCountPerContest: 3,
		AdvancementCountPerContest: 1,
		CapacityOptions:            []FormatCapacityOption{{Capacity: 9}},
		Stages: []FormatStageCapability{
			{
				StageID:                    StageID("semifinal"),
				ContestCount:               3,
				ParticipantCountPerContest: 3,
				AdvancementCountPerContest: 1,
				QualificationDestinations: []QualificationDestination{
					{DestinationID: DestinationID("final-slot-1"), TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 1},
					{DestinationID: DestinationID("final-slot-2"), TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 2},
					{DestinationID: DestinationID("final-slot-3"), TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 3},
				},
			},
			{
				StageID:                    StageID("final"),
				ContestCount:               1,
				ParticipantCountPerContest: 3,
				AdvancementCountPerContest: 1,
			},
		},
	}
}

type RulesetCapability struct {
	RulesetVersion RulesetVersion `json:"rulesetVersion"`
	DisplayName    string         `json:"displayName"`
}

type GameCapability struct {
	GameID              GameID              `json:"gameID"`
	DisplayName         string              `json:"displayName"`
	Rulesets            []RulesetCapability `json:"rulesets"`
	FormatTemplateIDs   []FormatTemplateID  `json:"formatTemplateIDs"`
	DefaultDraftContent *DraftContent       `json:"defaultDraftContent,omitempty"`
}

type EconomicCapability struct {
	Mode        EconomicMode `json:"mode"`
	DisplayName string       `json:"displayName"`
	Advanced    bool         `json:"advanced,omitempty"`
}

type CapabilitiesRequest struct {
	Caller CallerContext `json:"caller"`
	GameID GameID        `json:"gameID,omitempty"`
}

type CapabilitiesProjection struct {
	Games                []GameCapability     `json:"games"`
	Formats              []FormatCapability   `json:"formats"`
	EconomicCapabilities []EconomicCapability `json:"economicCapabilities"`
}

func FreeEconomicCapability() EconomicCapability {
	return EconomicCapability{Mode: EconomicModeFree, DisplayName: "Free"}
}

func FreeOnlyEconomicCapabilities() []EconomicCapability {
	return []EconomicCapability{FreeEconomicCapability()}
}

func DefaultChessRaidersDraftContent(rulesetVersion RulesetVersion) DraftContent {
	return DraftContent{
		Title:            "Chess Raiders Cup",
		GameID:           GameID("chess-raiders"),
		RulesetVersion:   rulesetVersion,
		ParticipantKind:  ParticipantTeam,
		Visibility:       VisibilityPublic,
		EnrolmentPolicy:  EnrolmentApprovalRequired,
		Format:           FormatSelection{TemplateID: FormatTemplateFixedKnockout, Parameters: FormatParameters{Rounds: 2}},
		SeedingPolicy:    SeedingRandom,
		SchedulingPolicy: SchedulingAfterDraw,
		EconomicMode:     EconomicModeFree,
	}
}

type StartOrResumeDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	GameID   GameID          `json:"gameID"`
}

type CreateAdditionalDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	GameID   GameID          `json:"gameID"`
}

type MakePrimaryDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	DraftID  DraftID         `json:"draftID"`
}

type GetDraftRequest struct {
	Caller  CallerContext `json:"caller"`
	DraftID DraftID       `json:"draftID"`
}

type ListDraftsRequest struct {
	Caller CallerContext `json:"caller"`
	GameID GameID        `json:"gameID,omitempty"`
}

type UpdateDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	DraftID  DraftID         `json:"draftID"`
	Patch    DraftPatch      `json:"patch"`
}

type AbandonDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	DraftID  DraftID         `json:"draftID"`
}

type SubmitDraftCommand struct {
	Caller   CallerContext   `json:"caller"`
	Metadata CommandMetadata `json:"metadata"`
	DraftID  DraftID         `json:"draftID"`
}

type ClaimAndSubmitDraftCommand struct {
	Caller               CallerContext   `json:"caller"`
	Metadata             CommandMetadata `json:"metadata"`
	DraftID              DraftID         `json:"draftID"`
	ProvisionalPrincipal PrincipalRef    `json:"provisionalPrincipal"`
}

type ParticipantReference struct {
	Kind              ParticipantKind `json:"kind"`
	UserID            UserID          `json:"userID,omitempty"`
	TeamSpaceID       SpaceID         `json:"teamSpaceID,omitempty"`
	SelectedMemberIDs []UserID        `json:"selectedMemberIDs,omitempty"`
}

type EntryState string

const (
	EntryInvited                   EntryState = "invited"
	EntryAwaitingTeamAcceptance    EntryState = "awaiting-team-acceptance"
	EntryAwaitingOrganiserApproval EntryState = "awaiting-organiser-approval"
	EntryEnrolled                  EntryState = "enrolled"
	EntryWaitlisted                EntryState = "waitlisted"
	EntryRejected                  EntryState = "rejected"
	EntryWithdrawn                 EntryState = "withdrawn"
)

type EntryTransitionAuditProjection struct {
	CommandID  CommandID  `json:"commandID"`
	FromState  EntryState `json:"fromState,omitempty"`
	ToState    EntryState `json:"toState"`
	OccurredAt time.Time  `json:"occurredAt"`
}

type EntryCommandBase struct {
	Caller        CallerContext   `json:"caller"`
	Metadata      CommandMetadata `json:"metadata"`
	CompetitionID CompetitionID   `json:"competitionID"`
	EntryID       EntryID         `json:"entryID,omitempty"`
}

type InviteEntryCommand struct {
	EntryCommandBase
	Participant ParticipantReference `json:"participant"`
}

type RequestEntryCommand struct {
	EntryCommandBase
	Participant ParticipantReference `json:"participant"`
}

type AcceptEntryCommand struct {
	EntryCommandBase
}

type ApproveEntryCommand struct {
	EntryCommandBase
}

type RejectEntryCommand struct {
	EntryCommandBase
}

type RevokeInvitationCommand struct {
	EntryCommandBase
}

type WithdrawEntryCommand struct {
	EntryCommandBase
}

type LockEnrolmentCommand struct {
	Caller        CallerContext   `json:"caller"`
	Metadata      CommandMetadata `json:"metadata"`
	CompetitionID CompetitionID   `json:"competitionID"`
}

type SeedAssignment struct {
	EntryID EntryID `json:"entryID"`
	Seed    uint16  `json:"seed"`
}

type SeedCompetitionCommand struct {
	Caller        CallerContext    `json:"caller"`
	Metadata      CommandMetadata  `json:"metadata"`
	CompetitionID CompetitionID    `json:"competitionID"`
	Assignments   []SeedAssignment `json:"assignments"`
}

type EntryParticipantProjection struct {
	ParticipantID ParticipantID   `json:"participantID,omitempty"`
	Kind          ParticipantKind `json:"kind"`
	DisplayName   string          `json:"displayName,omitempty"`
}

type EntryProjection struct {
	EntryID          EntryID                          `json:"entryID"`
	AggregateVersion AggregateVersion                 `json:"aggregateVersion"`
	ContentRevision  ContentRevision                  `json:"contentRevision"`
	State            EntryState                       `json:"state"`
	Participant      EntryParticipantProjection       `json:"participant"`
	InvitationID     InvitationID                     `json:"invitationID,omitempty"`
	WaitlistPosition uint16                           `json:"waitlistPosition,omitempty"`
	AvailableActions []string                         `json:"availableActions,omitempty"`
	History          []EntryTransitionAuditProjection `json:"history,omitempty"`
}

type WaitlistEntryProjection struct {
	EntryID          EntryID                    `json:"entryID"`
	AggregateVersion AggregateVersion           `json:"aggregateVersion"`
	ContentRevision  ContentRevision            `json:"contentRevision"`
	Position         uint16                     `json:"position"`
	Participant      EntryParticipantProjection `json:"participant"`
}

type WaitlistProjection struct {
	AggregateVersion AggregateVersion          `json:"aggregateVersion"`
	ContentRevision  ContentRevision           `json:"contentRevision"`
	Entries          []WaitlistEntryProjection `json:"entries"`
}

type ContestSlotProjection struct {
	Slot        uint8                      `json:"slot"`
	EntryID     EntryID                    `json:"entryID,omitempty"`
	Participant EntryParticipantProjection `json:"participant,omitempty"`
}

type ContestProjection struct {
	ContestID        ContestID               `json:"contestID"`
	AggregateVersion AggregateVersion        `json:"aggregateVersion"`
	ContentRevision  ContentRevision         `json:"contentRevision"`
	StageID          StageID                 `json:"stageID"`
	ContestIndex     uint16                  `json:"contestIndex"`
	ParticipantCount uint8                   `json:"participantCount"`
	State            string                  `json:"state"`
	StartsAt         *time.Time              `json:"startsAt,omitempty"`
	Slots            []ContestSlotProjection `json:"slots"`
}

type BracketStageProjection struct {
	StageID  StageID             `json:"stageID"`
	Contests []ContestProjection `json:"contests"`
}

type BracketProjection struct {
	AggregateVersion AggregateVersion         `json:"aggregateVersion"`
	ContentRevision  ContentRevision          `json:"contentRevision"`
	Stages           []BracketStageProjection `json:"stages"`
}

type SchedulingState string

const (
	SchedulingPending   SchedulingState = "pending"
	SchedulingScheduled SchedulingState = "scheduled"
	SchedulingStarted   SchedulingState = "started"
	SchedulingComplete  SchedulingState = "complete"
)

type SchedulingProjection struct {
	State    SchedulingState `json:"state"`
	StartsAt *time.Time      `json:"startsAt,omitempty"`
}

type CompetitionState string

const (
	CompetitionEnrolling  CompetitionState = "enrolling"
	CompetitionLocked     CompetitionState = "locked"
	CompetitionScheduled  CompetitionState = "scheduled"
	CompetitionInProgress CompetitionState = "in-progress"
	CompetitionCompleted  CompetitionState = "completed"
	CompetitionCancelled  CompetitionState = "cancelled"
)

type CompetitionProjection struct {
	CompetitionID    CompetitionID         `json:"competitionID"`
	AggregateVersion AggregateVersion      `json:"aggregateVersion"`
	ContentRevision  ContentRevision       `json:"contentRevision"`
	State            CompetitionState      `json:"state"`
	Title            string                `json:"title"`
	GameID           GameID                `json:"gameID"`
	RulesetVersion   RulesetVersion        `json:"rulesetVersion"`
	ParticipantKind  ParticipantKind       `json:"participantKind"`
	Visibility       Visibility            `json:"visibility"`
	EnrolmentPolicy  EnrolmentPolicy       `json:"enrolmentPolicy"`
	Format           FormatSelection       `json:"format"`
	Capacity         uint16                `json:"capacity"`
	EnrolledCount    uint16                `json:"enrolledCount"`
	WaitlistedCount  uint16                `json:"waitlistedCount"`
	EnrolmentLocked  bool                  `json:"enrolmentLocked"`
	Scheduling       *SchedulingProjection `json:"scheduling,omitempty"`
	Entries          []EntryProjection     `json:"entries,omitempty"`
	ApprovalQueue    []EntryProjection     `json:"approvalQueue,omitempty"`
	Waitlist         *WaitlistProjection   `json:"waitlist,omitempty"`
	Bracket          *BracketProjection    `json:"bracket,omitempty"`
	AvailableActions []string              `json:"availableActions,omitempty"`
}

type TeamRosterMemberProjection struct {
	MemberID    UserID `json:"memberID"`
	DisplayName string `json:"displayName,omitempty"`
}

type TeamRosterProjection struct {
	TeamSpaceID      SpaceID                      `json:"teamSpaceID"`
	AggregateVersion AggregateVersion             `json:"aggregateVersion"`
	ContentRevision  ContentRevision              `json:"contentRevision"`
	Members          []TeamRosterMemberProjection `json:"members"`
}

type EntryListRequest struct {
	Caller        CallerContext      `json:"caller"`
	CompetitionID CompetitionID      `json:"competitionID"`
	Audience      ProjectionAudience `json:"audience"`
}

type GetCompetitionRequest struct {
	Caller        CallerContext      `json:"caller"`
	CompetitionID CompetitionID      `json:"competitionID"`
	Audience      ProjectionAudience `json:"audience"`
}

type GetEntryRequest struct {
	Caller        CallerContext      `json:"caller"`
	CompetitionID CompetitionID      `json:"competitionID"`
	EntryID       EntryID            `json:"entryID"`
	Audience      ProjectionAudience `json:"audience"`
}

type GetTeamRosterRequest struct {
	Caller      CallerContext `json:"caller"`
	TeamSpaceID SpaceID       `json:"teamSpaceID"`
}

type DraftOutcome struct {
	Draft    DraftProjection `json:"draft"`
	Replayed bool            `json:"replayed,omitempty"`
}

type SubmitDraftOutcome struct {
	Draft       DraftProjection       `json:"draft"`
	Competition CompetitionProjection `json:"competition"`
	Replayed    bool                  `json:"replayed,omitempty"`
}

type EntryOutcome struct {
	CompetitionID CompetitionID   `json:"competitionID"`
	Entry         EntryProjection `json:"entry"`
	Replayed      bool            `json:"replayed,omitempty"`
}

type CompetitionOutcome struct {
	Competition CompetitionProjection `json:"competition"`
	Replayed    bool                  `json:"replayed,omitempty"`
}

// DraftApplication is the surface-neutral application boundary. Host
// surfaces provide CallerContext and render only the projection returned for
// their authorised audience.
type DraftApplication interface {
	GetCapabilities(context.Context, CapabilitiesRequest) (CapabilitiesProjection, error)
	StartOrResumeDraft(context.Context, StartOrResumeDraftCommand) (DraftOutcome, error)
	CreateAdditionalDraft(context.Context, CreateAdditionalDraftCommand) (DraftOutcome, error)
	MakePrimaryDraft(context.Context, MakePrimaryDraftCommand) (DraftOutcome, error)
	GetDraft(context.Context, GetDraftRequest) (DraftProjection, error)
	ListDrafts(context.Context, ListDraftsRequest) (DraftListProjection, error)
	UpdateDraft(context.Context, UpdateDraftCommand) (DraftOutcome, error)
	AbandonDraft(context.Context, AbandonDraftCommand) (DraftOutcome, error)
	SubmitDraft(context.Context, SubmitDraftCommand) (SubmitDraftOutcome, error)
	ClaimAndSubmitDraft(context.Context, ClaimAndSubmitDraftCommand) (SubmitDraftOutcome, error)

	GetCompetition(context.Context, GetCompetitionRequest) (CompetitionProjection, error)
	ListEntries(context.Context, EntryListRequest) ([]EntryProjection, error)
	GetEntry(context.Context, GetEntryRequest) (EntryProjection, error)
	GetTeamRoster(context.Context, GetTeamRosterRequest) (TeamRosterProjection, error)
	InviteEntry(context.Context, InviteEntryCommand) (EntryOutcome, error)
	RequestEntry(context.Context, RequestEntryCommand) (EntryOutcome, error)
	AcceptEntry(context.Context, AcceptEntryCommand) (EntryOutcome, error)
	ApproveEntry(context.Context, ApproveEntryCommand) (EntryOutcome, error)
	RejectEntry(context.Context, RejectEntryCommand) (EntryOutcome, error)
	RevokeInvitation(context.Context, RevokeInvitationCommand) (EntryOutcome, error)
	WithdrawEntry(context.Context, WithdrawEntryCommand) (EntryOutcome, error)
	LockEnrolment(context.Context, LockEnrolmentCommand) (CompetitionOutcome, error)
	SeedCompetition(context.Context, SeedCompetitionCommand) (CompetitionOutcome, error)
}
