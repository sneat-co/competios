package competios_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
)

func TestOrganiserReceiptProbesReturnOnlyExactDurableGenericExecutionOutcomes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{}
	service := newService(t, provider)
	_, competition, err := service.CreateCompetition(ctx, "create", competios.NewCompetitionInput{ID: "receipt-cup", Name: "Receipt Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	entries := []competios.Entry{{ID: "one", ParticipantID: "one", Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: "one", ActorRole: "self", EvidenceID: "one", AcceptedAt: serviceTestNow}}, {ID: "two", ParticipantID: "two", Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: "two", ActorRole: "self", EvidenceID: "two", AcceptedAt: serviceTestNow}}}
	for _, entry := range entries {
		_, err = service.Enroll(ctx, competition.ID, "enrol-"+string(entry.ID), entry, serviceTestNow)
		if err != nil {
			t.Fatal(err)
		}
	}
	enrolled, enrolVersion, found, err := service.ProbeEnrollmentReceipt(ctx, competition.ID, "enrol-one", entries[0])
	if err != nil || !found || enrolled.Waitlisted || enrolVersion < 1 {
		t.Fatalf("enrolment receipt = %+v v=%d found=%t err=%v", enrolled, enrolVersion, found, err)
	}
	changedEntry := entries[0]
	changedEntry.ParticipantID = "forged"
	if _, _, _, err := service.ProbeEnrollmentReceipt(ctx, competition.ID, "enrol-one", changedEntry); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed enrolment receipt = %v, want conflict", err)
	}
	seeding := competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", seeding, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	locked, lockVersion, found, err := service.ProbeLockEnrollmentReceipt(ctx, competition.ID, "lock", seeding)
	if err != nil || !found || locked.Cancelled || lockVersion <= enrolVersion {
		t.Fatalf("lock receipt = %+v v=%d found=%t err=%v", locked, lockVersion, found, err)
	}
	changedSeeding := seeding
	changedSeeding.AdminOrder = []competios.EntryID{"two", "one"}
	if _, _, _, err := service.ProbeLockEnrollmentReceipt(ctx, competition.ID, "lock", changedSeeding); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed lock receipt = %v, want conflict", err)
	}
	competition, _ = service.GetCompetition(ctx, competition.ID)
	contest := competition.Stages[0].Contests[0]
	if _, err = service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, serviceTestNow, serviceTestNow.AddDate(0, 0, 1), serviceTestNow.AddDate(0, 0, 1), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmSchedule(ctx, competition.ID, "confirm", contest.ID, serviceTestNow.AddDate(0, 0, 1), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LockLineups(ctx, competition.ID, "lineups", contest.ID, []competios.LineupSnapshot{{EntryID: "one", Members: []competios.RosterMember{{UserID: "one"}}}, {EntryID: "two", Members: []competios.RosterMember{{UserID: "two"}}}}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LaunchContest(ctx, competition.ID, "launch", contest.ID, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	receipt, launchVersion, completed, pending, err := service.ProbeLaunchReceipt(ctx, competition.ID, "launch", contest.ID)
	if err != nil || !completed || pending || receipt.ExecutionRequestID == "" || launchVersion <= lockVersion {
		t.Fatalf("launch probe = %+v v=%d completed=%t pending=%t err=%v", receipt, launchVersion, completed, pending, err)
	}
	if _, _, _, _, err := service.ProbeLaunchReceipt(ctx, competition.ID, "launch", "missing-contest"); !errors.Is(err, competios.ErrContestNotFound) {
		t.Fatalf("missing contest launch receipt = %v, want not found", err)
	}
}

func TestQualificationReceiptProbeReauthorizesAndRejectsMismatchedReplay(t *testing.T) {
	t.Parallel()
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
