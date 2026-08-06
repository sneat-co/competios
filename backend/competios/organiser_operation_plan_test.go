package competios

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func organiserOperationPlanFixture() *OrganiserOperationPlan {
	lockedAt := time.Date(2026, time.August, 6, 12, 0, 0, 0, time.UTC)
	return &OrganiserOperationPlan{
		SeriesSpaceID:       "series-space",
		EditionID:           "edition-1",
		TargetCompetitionID: "competition-1",
		Version:             1,
		Qualifications: []OrganiserQualificationPlan{{
			ID:                            "qualification-plan-1",
			CreatorID:                     "creator-1",
			ChampionUserID:                "champion-1",
			RelationID:                    "relation-1",
			Evidence:                      QualificationEvidence{Kind: QualificationSourceExternalManual, ExternalEvidenceID: "winner-attestation-1", ManualReason: "verified external qualifier"},
			RuleVersion:                   "rules-v1",
			AuthorityEvidenceID:           "authority-evidence-1",
			DuplicateChampionResolutionID: "duplicate-resolution-1",
			Roster: OrganiserEventRosterPlan{
				ID:            "roster-1",
				ParticipantID: "participant-1",
				SlotID:        "champion-slot",
				EntryID:       "entry-1",
				Acceptance:    EntryAcceptance{ActorUserID: "organiser-1", ActorRole: "organiser", EvidenceID: "acceptance-evidence-1", AcceptedAt: lockedAt},
				LockedAt:      lockedAt,
			},
			Correction: &OrganiserRosterCorrectionPlan{
				SupersedesRelationID: "relation-previous",
				SupersededRosterID:   "roster-previous",
				Reason:               "verified roster correction",
				AdjudicationID:       "adjudication-1",
			},
		}},
		Seeding: &SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"entry-1", "entry-2"}},
		ContestLaunches: []OrganiserContestLaunchPlan{{
			ContestID: "contest-1",
			Assignments: []SideAssignmentInput{
				{EntryID: "entry-1", Side: "side-a"},
				{EntryID: "entry-2", Side: "side-b"},
			},
		}},
	}
}

func TestOrganiserOperationPlanValidationAndCloneProtectStagedDecision(t *testing.T) {
	plan := organiserOperationPlanFixture()
	if err := plan.Validate(); err != nil {
		t.Fatalf("valid staged organiser plan rejected: %v", err)
	}

	clone, err := CloneOrganiserOperationPlan(plan)
	if err != nil {
		t.Fatalf("clone valid plan: %v", err)
	}
	if clone == plan || !reflect.DeepEqual(clone, plan) {
		t.Fatalf("clone = %#v, want deep equal independent copy of %#v", clone, plan)
	}
	clone.Qualifications[0].Roster.EntryID = "replacement-entry"
	clone.Seeding.AdminOrder[0] = "replacement-entry"
	clone.ContestLaunches[0].Assignments[0].Side = "replacement-side"
	if plan.Qualifications[0].Roster.EntryID != "entry-1" ||
		plan.Seeding.AdminOrder[0] != "entry-1" ||
		plan.ContestLaunches[0].Assignments[0].Side != "side-a" {
		t.Fatalf("clone mutation aliased durable staged plan: %#v", plan)
	}

	if _, err := CloneOrganiserOperationPlan(nil); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("nil plan clone = %v, want invalid command", err)
	}
	invalid := organiserOperationPlanFixture()
	invalid.Version = 0
	if _, err := CloneOrganiserOperationPlan(invalid); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("invalid persisted plan clone = %v, want invalid command", err)
	}
}

func TestOrganiserOperationPlanRejectsAmbiguousOrUntrustedStagedOperations(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*OrganiserOperationPlan)
		want   error
	}{
		{
			name: "duplicate-qualification-plan-id",
			mutate: func(plan *OrganiserOperationPlan) {
				duplicate := plan.Qualifications[0]
				duplicate.CreatorID = "creator-2"
				plan.Qualifications = append(plan.Qualifications, duplicate)
			},
			want: ErrInvalidCommand,
		},
		{
			name: "duplicate-creator-across-relations",
			mutate: func(plan *OrganiserOperationPlan) {
				duplicate := plan.Qualifications[0]
				duplicate.ID = "qualification-plan-2"
				duplicate.RelationID = "relation-2"
				duplicate.Roster.ID = "roster-2"
				duplicate.Roster.EntryID = "entry-3"
				plan.Qualifications = append(plan.Qualifications, duplicate)
			},
			want: ErrInvalidCommand,
		},
		{
			name: "roster-lock-must-be-utc-snapshot",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.Qualifications[0].Roster.LockedAt = time.Date(2026, time.August, 6, 13, 0, 0, 0, time.FixedZone("local", 3600))
			},
			want: ErrInvalidCommand,
		},
		{
			name: "correction-cannot-supersede-itself",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.Qualifications[0].Correction.SupersedesRelationID = plan.Qualifications[0].RelationID
			},
			want: ErrInvalidCommand,
		},
		{
			name: "admin-seeding-cannot-name-actor",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.Seeding.ActorUserID = "organiser-1"
			},
			want: ErrInvalidSeeding,
		},
		{
			name: "ranked-seeding-requires-snapshot",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.Seeding = &SeedInput{Policy: SeedPolicyRanked}
			},
			want: ErrInvalidSeeding,
		},
		{
			name: "admin-seeding-rejects-duplicate-entry",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.Seeding.AdminOrder = []EntryID{"entry-1", "entry-1"}
			},
			want: ErrInvalidSeeding,
		},
		{
			name: "duplicate-contest-launch",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.ContestLaunches = append(plan.ContestLaunches, plan.ContestLaunches[0])
			},
			want: ErrInvalidCommand,
		},
		{
			name: "duplicate-entry-in-launch-assignment",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.ContestLaunches[0].Assignments[1].EntryID = "entry-1"
			},
			want: ErrInvalidCommand,
		},
		{
			name: "duplicate-side-in-launch-assignment",
			mutate: func(plan *OrganiserOperationPlan) {
				plan.ContestLaunches[0].Assignments[1].Side = "side-a"
			},
			want: ErrInvalidCommand,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := organiserOperationPlanFixture()
			test.mutate(plan)
			if err := plan.Validate(); !errors.Is(err, test.want) {
				t.Fatalf("Validate() = %v, want %v", err, test.want)
			}
		})
	}
}

func TestOrganiserOperationPlanRejectsUnsafeTextAndReferences(t *testing.T) {
	for _, value := range []string{"", "contains space", "contains\x7fcontrol", string([]byte{0xff})} {
		if validOrganiserPlanRef(value, 128) {
			t.Fatalf("unsafe identifier %q accepted", value)
		}
	}
	for _, value := range []string{"", " leading", "trailing ", "line\nbreak", string([]byte{0xff})} {
		if validOrganiserPlanText(value, 512) {
			t.Fatalf("unsafe correction text %q accepted", value)
		}
	}
	if !validOrganiserPlanRef("safe-reference", 128) || !validOrganiserPlanText("verified correction", 512) {
		t.Fatal("safe organiser plan evidence was rejected")
	}
}
