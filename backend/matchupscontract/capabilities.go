package matchupscontract

type EconomicMode string

const (
	EconomicModeFree EconomicMode = "free"
	// EconomicModeGoldCommitment is a future provider-gated competition mode.
	EconomicModeGoldCommitment EconomicMode = "gold-commitment"
)

type FormatParameters struct {
	Rounds uint8 `json:"rounds,omitempty"`
}

// FormatSelection contains only bounded, approved template parameters. The
// participant capacity and topology derive from the approved template and
// cannot be supplied independently by a caller.
type FormatSelection struct {
	TemplateID FormatTemplateID `json:"templateID"`
	Parameters FormatParameters `json:"parameters,omitempty"`
}

type FormatCapacityOption struct {
	Rounds   uint8  `json:"rounds"`
	Capacity uint16 `json:"capacity"`
}

// QualificationDestination maps one qualifier from one source contest to a
// stable destination. It supports N-player contests with multiple qualifiers.
type QualificationDestination struct {
	DestinationID  DestinationID `json:"destinationID"`
	SourceContest  uint16        `json:"sourceContest"`
	QualifierIndex uint8         `json:"qualifierIndex"`
	TargetStageID  StageID       `json:"targetStageID"`
	TargetContest  uint16        `json:"targetContest"`
	TargetSlot     uint8         `json:"targetSlot"`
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
					{DestinationID: DestinationID("final-slot-1"), SourceContest: 1, QualifierIndex: 1, TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 1},
					{DestinationID: DestinationID("final-slot-2"), SourceContest: 2, QualifierIndex: 1, TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 2},
					{DestinationID: DestinationID("final-slot-3"), SourceContest: 3, QualifierIndex: 1, TargetStageID: StageID("final"), TargetContest: 1, TargetSlot: 3},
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

type EconomicModeCapability struct {
	Mode        EconomicMode `json:"mode"`
	DisplayName string       `json:"displayName"`
	Advanced    bool         `json:"advanced,omitempty"`
}

type CapabilityID string
type CapabilityCategory string

const (
	CapabilityPaidParticipantEligibility  CapabilityID = "paid-participant-eligibility"
	CapabilityServiceFee                  CapabilityID = "service-fee"
	CapabilityTelegramStarsServicePayment CapabilityID = "telegram-stars-service-payment"
)

const (
	CapabilityCategoryParticipantEligibility CapabilityCategory = "participant-eligibility"
	CapabilityCategoryServiceFee             CapabilityCategory = "service-fee"
	CapabilityCategoryServicePayment         CapabilityCategory = "service-payment"
)

// CapabilityDescriptor describes an independently gated service capability.
// Telegram Stars service payment pays only for an eligible service; it cannot
// select or mint Gold or Coins.
type CapabilityDescriptor struct {
	ID          CapabilityID       `json:"id"`
	Category    CapabilityCategory `json:"category"`
	DisplayName string             `json:"displayName"`
	Advanced    bool               `json:"advanced,omitempty"`
}

type CapabilitiesRequest struct {
	Caller CallerContext `json:"caller"`
	GameID GameID        `json:"gameID,omitempty"`
}

type CapabilitiesProjection struct {
	Games             []GameCapability         `json:"games"`
	Formats           []FormatCapability       `json:"formats"`
	EconomicModes     []EconomicModeCapability `json:"economicModes"`
	GatedCapabilities []CapabilityDescriptor   `json:"gatedCapabilities,omitempty"`
}

func FreeEconomicModeCapability() EconomicModeCapability {
	return EconomicModeCapability{Mode: EconomicModeFree, DisplayName: "Free"}
}

// FreeOnlyEconomicModeCapabilities is the first-slice economic baseline.
func FreeOnlyEconomicModeCapabilities() []EconomicModeCapability {
	return []EconomicModeCapability{FreeEconomicModeCapability()}
}

func PaidParticipantEligibilityCapability() CapabilityDescriptor {
	return CapabilityDescriptor{
		ID:          CapabilityPaidParticipantEligibility,
		Category:    CapabilityCategoryParticipantEligibility,
		DisplayName: "Paid participant eligibility",
	}
}

func ServiceFeeCapability() CapabilityDescriptor {
	return CapabilityDescriptor{
		ID:          CapabilityServiceFee,
		Category:    CapabilityCategoryServiceFee,
		DisplayName: "Service fee",
	}
}

func TelegramStarsServicePaymentCapability() CapabilityDescriptor {
	return CapabilityDescriptor{
		ID:          CapabilityTelegramStarsServicePayment,
		Category:    CapabilityCategoryServicePayment,
		DisplayName: "Telegram Stars service payment",
	}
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
