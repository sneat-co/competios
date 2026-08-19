package api4competiosapp

import (
	"context"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

// These tests extend the qualification-family production fixture defined in
// organiser_operations_qualification_production_test.go one step further than
// TestProductionOrganiserOperationsRecoverQualificationRosterAndCorrection: they
// re-derive selections AFTER a correction has been durably committed. That is
// the only way to reach relationMatchesCorrectionPlan, which is otherwise
// exercised by nothing -- the existing recovery test only ever reads
// selections BEFORE the correction lands, and its final replay short-circuits
// on the cached handle outcome before selections are re-derived at all.
//
// Behaviour protected: once a staged correction has actually been applied,
// re-deriving organiser selections must recognise the plan as already
// satisfied (present=false) rather than re-offering it, and if the plan's
// description of the correction has since drifted from what was actually
// recorded, derivation must refuse rather than silently reinterpreting a
// different correction as a match.

func TestDeriveOrganiserOperationSelections_AppliedCorrectionStopsOfferingItself(t *testing.T) {
	fixture := newCoverageQualificationActionFixture(t)
	ctx := context.Background()

	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-two")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-two")

	if err := stageCoverageCorrection(t, fixture); err != nil {
		t.Fatal(err)
	}
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationCorrectQualifiedRoster, "correct-roster-one")

	// Re-deriving selections against the SAME, unchanged plan after the
	// correction committed must find nothing left to do for creator-one: the
	// stored relation now equals what the plan describes.
	workspace, err := fixture.operations.ReadOrganiserOperations(ctx, fixture.context)
	if err != nil {
		t.Fatalf("read after applied correction: %v", err)
	}
	for _, option := range workspace.Options {
		if option.Action == string(api4competios.OrganiserOperationCorrectQualifiedRoster) || option.Action == string(api4competios.OrganiserOperationQualifyChampion) {
			t.Fatalf("an already-applied correction must not be re-offered: %+v", option)
		}
	}
}

func TestDeriveOrganiserOperationSelections_DriftedCorrectionPlanIsRefused(t *testing.T) {
	fixture := newCoverageQualificationActionFixture(t)
	ctx := context.Background()

	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationQualifyChampion, "qualify-two")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-one")
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationLockQualifiedRoster, "lock-roster-two")

	if err := stageCoverageCorrection(t, fixture); err != nil {
		t.Fatal(err)
	}
	fixture.executeWithRecovery(t, api4competios.OrganiserOperationCorrectQualifiedRoster, "correct-roster-one")

	// The plan's RelationID still points at the corrected relation (so
	// derivation takes the "already applied" branch and calls
	// relationMatchesCorrectionPlan), but its recorded evidence has drifted
	// from what was actually committed -- a corrupted or stale plan entry.
	if _, err := fixture.plans.UpdateOrganiserOperationPlan(ctx, competios.SpaceID(fixture.context.SeriesSpace), string(fixture.context.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		candidate := plan.Qualifications[0]
		candidate.Evidence.ExternalEvidenceID = "result-one-corrected-drifted"
		plan.Qualifications[0] = candidate
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := fixture.operations.ReadOrganiserOperations(ctx, fixture.context); err == nil {
		t.Fatal("a plan whose relation no longer matches the stored correction must be refused, got nil error")
	}
}

// stageCoverageCorrection replays the plan mutation from
// TestProductionOrganiserOperationsRecoverQualificationRosterAndCorrection so
// both tests above reach an identical, already-committed correction before
// diverging.
func stageCoverageCorrection(t *testing.T, fixture *coverageQualificationActionFixture) error {
	t.Helper()
	_, err := fixture.plans.UpdateOrganiserOperationPlan(context.Background(), competios.SpaceID(fixture.context.SeriesSpace), string(fixture.context.EditionID), func(plan *competios.OrganiserOperationPlan) error {
		plan.Version++
		candidate := plan.Qualifications[0]
		candidate.ChampionUserID = "champion-one-corrected"
		candidate.RelationID = "relation-one-corrected"
		candidate.Roster.ID = "roster-one-corrected"
		candidate.Evidence = competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "result-one-corrected", ManualReason: "verified correction", ConsentEvidenceID: "consent-one-corrected"}
		candidate.AuthorityEvidenceID = "authority-one-corrected"
		candidate.Correction = &competios.OrganiserRosterCorrectionPlan{SupersedesRelationID: "relation-one", SupersededRosterID: "roster-one", Reason: "verified correction"}
		plan.Qualifications[0] = candidate
		return nil
	})
	return err
}
