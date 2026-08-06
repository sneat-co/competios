package competiostest

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

type OrganiserOperationPlanRepositoryFactory func() competios.OrganiserOperationPlanRepository

func CheckOrganiserOperationPlanRepository(factory OrganiserOperationPlanRepositoryFactory) []error {
	if factory == nil {
		return []error{fmt.Errorf("organiser plan repository factory is nil")}
	}
	ctx := context.Background()
	repository := factory()
	plan := organiserPlanConformanceValue()
	if err := repository.CreateOrganiserOperationPlan(ctx, plan); err != nil {
		return []error{fmt.Errorf("create: %w", err)}
	}
	if err := repository.CreateOrganiserOperationPlan(ctx, plan); err == nil {
		return []error{fmt.Errorf("duplicate create succeeded")}
	}
	plan.Qualifications[0].ChampionUserID = "mutated"
	plan.Seeding.AdminOrder[0] = "mutated"
	plan.ContestLaunches[0].Assignments[0].Side = "mutated"
	stored, err := repository.GetOrganiserOperationPlan(ctx, "space", "edition")
	if err != nil || !organiserPlanConformanceSentinels(stored) {
		return []error{fmt.Errorf("create alias = %+v, %v", stored, err)}
	}
	stored.Qualifications[0].ChampionUserID = "mutated"
	stored.Seeding.AdminOrder[0] = "mutated"
	stored.ContestLaunches[0].Assignments[0].Side = "mutated"
	again, err := repository.GetOrganiserOperationPlan(ctx, "space", "edition")
	if err != nil || !organiserPlanConformanceSentinels(again) {
		return []error{fmt.Errorf("read alias = %+v, %v", again, err)}
	}
	if _, err := repository.UpdateOrganiserOperationPlan(ctx, "space", "edition", func(candidate *competios.OrganiserOperationPlan) error {
		candidate.Qualifications[0].AuthorityEvidenceID = "changed-without-version"
		return nil
	}); err == nil {
		return []error{fmt.Errorf("non-advancing update succeeded")}
	}

	const workers = 8
	var wait sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := repository.UpdateOrganiserOperationPlan(ctx, "space", "edition", func(candidate *competios.OrganiserOperationPlan) error {
				candidate.Version++
				candidate.Qualifications[0].AuthorityEvidenceID = fmt.Sprintf("authority-%d", candidate.Version)
				return nil
			})
			errs <- err
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return []error{fmt.Errorf("serialized concurrent update: %w", err)}
		}
	}
	final, err := repository.GetOrganiserOperationPlan(ctx, "space", "edition")
	if err != nil || final.Version != 1+workers {
		return []error{fmt.Errorf("final version = %d, %v", final.Version, err)}
	}
	return nil
}

func organiserPlanConformanceValue() *competios.OrganiserOperationPlan {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	return &competios.OrganiserOperationPlan{
		SeriesSpaceID: "space", EditionID: "edition", TargetCompetitionID: "competition", Version: 1,
		Qualifications: []competios.OrganiserQualificationPlan{{
			ID: "candidate", CreatorID: "creator", ChampionUserID: "champion", RelationID: "relation",
			Evidence:    competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "result", ManualReason: "verified result"},
			RuleVersion: "rules-v1", AuthorityEvidenceID: "authority",
			Roster: competios.OrganiserEventRosterPlan{ID: "roster", ParticipantID: "participant", SlotID: "slot", EntryID: "entry",
				Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance", AcceptedAt: now}, LockedAt: now},
		}},
		Seeding:         &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry", "entry-two"}},
		ContestLaunches: []competios.OrganiserContestLaunchPlan{{ContestID: "contest", Assignments: []competios.SideAssignmentInput{{EntryID: "entry", Side: "side-one"}, {EntryID: "entry-two", Side: "side-two"}}}},
	}
}

func organiserPlanConformanceSentinels(value *competios.OrganiserOperationPlan) bool {
	return value != nil && value.Qualifications[0].ChampionUserID == "champion" && value.Seeding.AdminOrder[0] == "entry" && value.ContestLaunches[0].Assignments[0].Side == "side-one"
}
