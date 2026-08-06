package competios

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxOrganiserQualificationPlans = 100
	MaxOrganiserContestLaunchPlans = 100
	MaxOrganiserOperationPlanBytes = 256 * 1024
)

// OrganiserOperationPlan is the durable Competios-owned staging aggregate for
// organiser decisions which do not exist in Competition, QualificationState,
// or Series application/commitment records yet. It carries opaque identities
// and evidence only; all current-state and cross-aggregate joins are performed
// again by the protected organiser adapter before a capability is issued.
type OrganiserOperationPlan struct {
	SeriesSpaceID       SpaceID                      `json:"seriesSpaceID"`
	EditionID           string                       `json:"editionID"`
	TargetCompetitionID CompetitionID                `json:"targetCompetitionID"`
	Version             int64                        `json:"version"`
	Qualifications      []OrganiserQualificationPlan `json:"qualifications,omitempty"`
	Seeding             *SeedInput                   `json:"seeding,omitempty"`
	ContestLaunches     []OrganiserContestLaunchPlan `json:"contestLaunches,omitempty"`
}

// OrganiserQualificationPlan stages one exact programme/champion relation and
// the immutable two-person event-party identities which follow it. Correction
// is nil for an initial relation and names the exact effective relation/roster
// that a replacement must supersede otherwise.
type OrganiserQualificationPlan struct {
	ID                            string                         `json:"id"`
	CreatorID                     string                         `json:"creatorID"`
	ChampionUserID                string                         `json:"championUserID"`
	RelationID                    QualificationRelationID        `json:"relationID"`
	Evidence                      QualificationEvidence          `json:"evidence"`
	RuleVersion                   string                         `json:"ruleVersion"`
	AuthorityEvidenceID           string                         `json:"authorityEvidenceID"`
	DuplicateChampionResolutionID string                         `json:"duplicateChampionResolutionID,omitempty"`
	Roster                        OrganiserEventRosterPlan       `json:"roster"`
	Correction                    *OrganiserRosterCorrectionPlan `json:"correction,omitempty"`
}

type OrganiserEventRosterPlan struct {
	ID            EventRosterID   `json:"id"`
	ParticipantID ParticipantID   `json:"participantID"`
	SlotID        string          `json:"slotID"`
	EntryID       EntryID         `json:"entryID"`
	Acceptance    EntryAcceptance `json:"acceptance"`
	LockedAt      time.Time       `json:"lockedAt"`
}

type OrganiserRosterCorrectionPlan struct {
	SupersedesRelationID QualificationRelationID `json:"supersedesRelationID"`
	SupersededRosterID   EventRosterID           `json:"supersededRosterID"`
	Reason               string                  `json:"reason"`
	AdjudicationID       string                  `json:"adjudicationID,omitempty"`
}

type OrganiserContestLaunchPlan struct {
	ContestID   ContestID             `json:"contestID"`
	Assignments []SideAssignmentInput `json:"assignments"`
}

// OrganiserOperationPlanRepository is a durable aggregate boundary. Update
// must serialize callbacks for one Series/Edition key and reject a candidate
// whose Version did not advance by exactly one.
type OrganiserOperationPlanRepository interface {
	CreateOrganiserOperationPlan(context.Context, *OrganiserOperationPlan) error
	GetOrganiserOperationPlan(context.Context, SpaceID, string) (*OrganiserOperationPlan, error)
	UpdateOrganiserOperationPlan(context.Context, SpaceID, string, func(*OrganiserOperationPlan) error) (*OrganiserOperationPlan, error)
}

func (p *OrganiserOperationPlan) Validate() error {
	if p == nil || !validOrganiserPlanRef(string(p.SeriesSpaceID), 128) || !validOrganiserPlanRef(p.EditionID, 128) ||
		ValidateCompetitionID(p.TargetCompetitionID) != nil || p.Version < 1 || len(p.Qualifications) > MaxOrganiserQualificationPlans ||
		len(p.ContestLaunches) > MaxOrganiserContestLaunchPlans || len(p.Qualifications)+len(p.ContestLaunches)+organiserSeedingCount(p.Seeding) > MaxOrganiserQualificationPlans {
		return ErrInvalidCommand
	}
	seenPlanIDs := make(map[string]struct{}, len(p.Qualifications))
	seenCreators := make(map[string]struct{}, len(p.Qualifications))
	for _, candidate := range p.Qualifications {
		if !validOrganiserQualificationPlan(candidate) {
			return ErrInvalidCommand
		}
		if _, duplicate := seenPlanIDs[candidate.ID]; duplicate {
			return ErrInvalidCommand
		}
		if _, duplicate := seenCreators[candidate.CreatorID]; duplicate {
			return ErrInvalidCommand
		}
		seenPlanIDs[candidate.ID] = struct{}{}
		seenCreators[candidate.CreatorID] = struct{}{}
	}
	if p.Seeding != nil {
		if p.Seeding.ActorUserID != "" || len(p.Seeding.AdminOrder) > 256 {
			return ErrInvalidSeeding
		}
		switch p.Seeding.Policy {
		case SeedPolicyRandom:
			if len(p.Seeding.AdminOrder) != 0 || p.Seeding.RankingSnapshotID != "" {
				return ErrInvalidSeeding
			}
		case SeedPolicyRanked:
			if !validOrganiserPlanRef(p.Seeding.RankingSnapshotID, 128) || len(p.Seeding.AdminOrder) != 0 {
				return ErrInvalidSeeding
			}
		case SeedPolicyAdmin:
			if len(p.Seeding.AdminOrder) == 0 || p.Seeding.RankingSnapshotID != "" || p.Seeding.RandomSeed != 0 {
				return ErrInvalidSeeding
			}
			seenEntries := make(map[EntryID]struct{}, len(p.Seeding.AdminOrder))
			for _, entryID := range p.Seeding.AdminOrder {
				if !validOrganiserPlanRef(string(entryID), 128) {
					return ErrInvalidSeeding
				}
				if _, duplicate := seenEntries[entryID]; duplicate {
					return ErrInvalidSeeding
				}
				seenEntries[entryID] = struct{}{}
			}
		default:
			return ErrInvalidSeeding
		}
	}
	seenContests := make(map[ContestID]struct{}, len(p.ContestLaunches))
	for _, launch := range p.ContestLaunches {
		if !validOrganiserPlanRef(string(launch.ContestID), 128) || len(launch.Assignments) == 0 || len(launch.Assignments) > 256 {
			return ErrInvalidCommand
		}
		if _, duplicate := seenContests[launch.ContestID]; duplicate {
			return ErrInvalidCommand
		}
		seenContests[launch.ContestID] = struct{}{}
		entries, sides := make(map[EntryID]struct{}, len(launch.Assignments)), make(map[string]struct{}, len(launch.Assignments))
		for _, assignment := range launch.Assignments {
			if !validOrganiserPlanRef(string(assignment.EntryID), 128) || !validOrganiserPlanRef(assignment.Side, 128) {
				return ErrInvalidCommand
			}
			if _, duplicate := entries[assignment.EntryID]; duplicate {
				return ErrInvalidCommand
			}
			if _, duplicate := sides[assignment.Side]; duplicate {
				return ErrInvalidCommand
			}
			entries[assignment.EntryID], sides[assignment.Side] = struct{}{}, struct{}{}
		}
	}
	encoded, err := json.Marshal(p)
	if err != nil || len(encoded) == 0 || len(encoded) > MaxOrganiserOperationPlanBytes {
		return ErrInvalidCommand
	}
	return nil
}

func organiserSeedingCount(value *SeedInput) int {
	if value == nil {
		return 0
	}
	return 1
}

func validOrganiserQualificationPlan(value OrganiserQualificationPlan) bool {
	if !validOrganiserPlanRef(value.ID, 128) || !validOrganiserPlanRef(value.CreatorID, 128) || !validOrganiserPlanRef(value.ChampionUserID, 128) ||
		value.CreatorID == value.ChampionUserID || !validOrganiserPlanRef(string(value.RelationID), 128) || value.Evidence.Validate() != nil ||
		!validOrganiserPlanRef(value.RuleVersion, 128) || !validOrganiserPlanRef(value.AuthorityEvidenceID, 128) ||
		(value.DuplicateChampionResolutionID != "" && !validOrganiserPlanRef(value.DuplicateChampionResolutionID, 128)) {
		return false
	}
	roster := value.Roster
	if !validOrganiserPlanRef(string(roster.ID), 128) || !validOrganiserPlanRef(string(roster.ParticipantID), 128) ||
		!validOrganiserPlanRef(roster.SlotID, 128) || !validOrganiserPlanRef(string(roster.EntryID), 128) || roster.LockedAt.IsZero() || roster.LockedAt.Location() != time.UTC ||
		!validOrganiserPlanRef(roster.Acceptance.ActorUserID, 128) || !validOrganiserPlanRef(roster.Acceptance.ActorRole, 128) ||
		!validOrganiserPlanRef(roster.Acceptance.EvidenceID, 128) || roster.Acceptance.AcceptedAt.IsZero() || roster.Acceptance.AcceptedAt.Location() != time.UTC {
		return false
	}
	if value.Correction == nil {
		return true
	}
	correction := value.Correction
	return correction.SupersedesRelationID != value.RelationID && validOrganiserPlanRef(string(correction.SupersedesRelationID), 128) &&
		correction.SupersededRosterID != value.Roster.ID && validOrganiserPlanRef(string(correction.SupersededRosterID), 128) &&
		validOrganiserPlanText(correction.Reason, 512) && (correction.AdjudicationID == "" || validOrganiserPlanRef(correction.AdjudicationID, 128))
}

func validOrganiserPlanRef(value string, limit int) bool {
	if value == "" || len(value) > limit || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}

func validOrganiserPlanText(value string, limit int) bool {
	if value == "" || len(value) > limit || !utf8.ValidString(value) || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func CloneOrganiserOperationPlan(value *OrganiserOperationPlan) (*OrganiserOperationPlan, error) {
	if value == nil {
		return nil, ErrInvalidCommand
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var clone OrganiserOperationPlan
	if err := json.Unmarshal(encoded, &clone); err != nil || clone.Validate() != nil {
		return nil, ErrInvalidCommand
	}
	return &clone, nil
}
