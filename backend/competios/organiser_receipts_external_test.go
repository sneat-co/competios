package competios_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
)

func TestOrganiserReceiptProbesReturnOnlyExactDurableCompetitionOutcomes(t *testing.T) {
	ctx := context.Background()
	start, _, _, service := buildContestStartSink(t)
	competitionID := competios.CompetitionID(start.CompetitionID)
	white := competios.Entry{
		ID:            "white",
		ParticipantID: "w1",
		Kind:          competios.ParticipantKindIndividual,
		Acceptance: competios.EntryAcceptance{
			ActorUserID: "w1", ActorRole: "self", EvidenceID: "accept-white", AcceptedAt: serviceTestNow,
		},
	}
	enrolled, enrollmentVersion, found, err := service.ProbeEnrollmentReceipt(ctx, competitionID, "enroll-white", white)
	if err != nil || !found || enrolled.Waitlisted || enrollmentVersion < 1 {
		t.Fatalf("enrolment receipt = (%+v, v%d, found=%t, %v)", enrolled, enrollmentVersion, found, err)
	}

	changedEntry := white
	changedEntry.ParticipantID = "forged-person"
	if _, _, _, err := service.ProbeEnrollmentReceipt(ctx, competitionID, "enroll-white", changedEntry); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed enrolment receipt payload = %v, want command conflict", err)
	}
	if _, _, found, err := service.ProbeEnrollmentReceipt(ctx, competitionID, "missing-enrolment", white); err != nil || found {
		t.Fatalf("missing enrolment receipt = found=%t err=%v", found, err)
	}

	seeding := competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"white", "black"}, ActorUserID: "organiser"}
	locked, lockVersion, found, err := service.ProbeLockEnrollmentReceipt(ctx, competitionID, "lock", seeding)
	if err != nil || !found || locked.Cancelled || lockVersion <= enrollmentVersion {
		t.Fatalf("lock receipt = (%+v, v%d, found=%t, %v)", locked, lockVersion, found, err)
	}
	changedSeeding := seeding
	changedSeeding.AdminOrder = []competios.EntryID{"black", "white"}
	if _, _, _, err := service.ProbeLockEnrollmentReceipt(ctx, competitionID, "lock", changedSeeding); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed lock receipt payload = %v, want command conflict", err)
	}

	assignments := []competios.SideAssignmentInput{{EntryID: "white", Side: "white"}, {EntryID: "black", Side: "black"}}
	launch, launchVersion, completed, pending, err := service.ProbeLaunchReceipt(ctx, competitionID, "launch", competios.ContestID(start.ContestID), assignments)
	if err != nil || !completed || pending || launch.ContestID != competios.ContestID(start.ContestID) || launch.GameInstanceID == "" || launchVersion <= lockVersion {
		t.Fatalf("launch receipt = (%+v, v%d, complete=%t pending=%t, %v)", launch, launchVersion, completed, pending, err)
	}
	changedAssignments := append([]competios.SideAssignmentInput(nil), assignments...)
	changedAssignments[1].Side = "dark"
	if _, _, _, _, err := service.ProbeLaunchReceipt(ctx, competitionID, "launch", competios.ContestID(start.ContestID), changedAssignments); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed launch receipt payload = %v, want command conflict", err)
	}
	if _, _, _, _, err := service.ProbeLaunchReceipt(ctx, competitionID, "launch", "missing-contest", assignments); !errors.Is(err, competios.ErrContestNotFound) {
		t.Fatalf("missing contest launch receipt = %v, want contest not found", err)
	}
}

func TestQualificationReceiptProbeReauthorizesAndRejectsMismatchedReplay(t *testing.T) {
	ctx := context.Background()
	service, _, authorizer, verifier, _, _ := qualificationService(t)
	command := qualificationCommand("probe-qualified-champion")
	assigned, err := service.AssignQualifiedChampion(ctx, command, qualificationNow())
	if err != nil || assigned.Replayed {
		t.Fatalf("assign qualification = %+v, %v", assigned, err)
	}

	state, err := service.ReadQualificationState(ctx, command.TargetCompetitionID)
	if err != nil || len(state.Relations) != 1 || state.Relations[0].ID != assigned.Relation.ID {
		t.Fatalf("validated qualification state = %+v, %v", state, err)
	}
	state.Relations[0].ChampionUserID = "local-mutation"
	reloaded, err := service.ReadQualificationState(ctx, command.TargetCompetitionID)
	if err != nil || reloaded.Relations[0].ChampionUserID != command.ChampionUserID {
		t.Fatalf("qualification state clone leaked mutation: %+v, %v", reloaded, err)
	}

	beforeAuthorizations, beforeEvidence := len(authorizer.seen), verifier.calls
	probed, found, err := service.ProbeQualifiedChampionReceipt(ctx, command)
	if err != nil || !found || probed.Relation != assigned.Relation || len(authorizer.seen) != beforeAuthorizations+1 || verifier.calls != beforeEvidence+1 {
		t.Fatalf("qualified champion receipt = (%+v, found=%t, %v); authorizations=%d evidence=%d", probed, found, err, len(authorizer.seen), verifier.calls)
	}

	mismatched := command
	mismatched.ChampionUserID = "forged-champion"
	if _, _, err := service.ProbeQualifiedChampionReceipt(ctx, mismatched); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("mismatched qualification replay = %v, want command conflict", err)
	}
	if _, err := (*competios.QualificationService)(nil).ReadQualificationState(ctx, command.TargetCompetitionID); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("nil qualification service read = %v, want invalid qualification", err)
	}
}
