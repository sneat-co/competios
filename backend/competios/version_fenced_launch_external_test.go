package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

func TestVersionFencedLockAndLaunchRecoverOnlyExactReservation(t *testing.T) {
	ctx := context.Background()
	service, launcher, competitionID, contestID, expectedLaunchVersion := readyCompetitionForVersionFence(t)
	assignments := []competios.SideAssignmentInput{
		{EntryID: "white", Side: "white"},
		{EntryID: "black", Side: "black"},
	}

	if _, err := service.LaunchContestAtVersion(ctx, "missing-version-fenced-cup", "missing-competition", expectedLaunchVersion, contestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing competition = %v, want competition not found", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "missing-version-fenced-contest", expectedLaunchVersion, "missing-contest", assignments, serviceTestNow); !errors.Is(err, competios.ErrContestNotFound) {
		t.Fatalf("missing contest = %v, want contest not found", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "incomplete-version-fenced-lineups", expectedLaunchVersion, contestID, assignments[:1], serviceTestNow); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("incomplete launch assignments = %v, want invalid command", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "invalid-launch-version", 0, contestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("zero launch version = %v, want stale version", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "stale-launch-version", expectedLaunchVersion-1, contestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale launch version = %v, want stale version", err)
	}
	if launcher.calls != 0 {
		t.Fatalf("version failures reached game launcher %d times", launcher.calls)
	}

	launcher.err = errors.New("game adapter temporarily unavailable")
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion, contestID, assignments, serviceTestNow); !errors.Is(err, launcher.err) {
		t.Fatalf("interrupted launch = %v, want adapter failure", err)
	}
	pending, err := service.GetCompetition(ctx, competitionID)
	if err != nil {
		t.Fatal(err)
	}
	reserved := pending.Stages[0].Contests[0].PendingGameLaunch
	if pending.Version != expectedLaunchVersion+1 || reserved == nil || reserved.CommandID != "version-fenced-launch" || reserved.ReservedAggregateVersion != expectedLaunchVersion+1 {
		t.Fatalf("interrupted launch did not persist exact reservation: version=%d pending=%+v", pending.Version, reserved)
	}
	changedWhilePending := append([]competios.SideAssignmentInput(nil), assignments...)
	changedWhilePending[1].Side = "dark"
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion, contestID, changedWhilePending, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed pending launch = %v, want command conflict", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion+1, contestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("wrong recovery revision = %v, want stale version", err)
	}

	launcher.err = nil
	outcome, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion, contestID, assignments, serviceTestNow.Add(time.Minute))
	if err != nil || outcome.Replayed || outcome.ContestID != contestID || outcome.GameInstanceID == "" {
		t.Fatalf("exact reservation recovery = (%+v, %v)", outcome, err)
	}
	if launcher.calls != 2 {
		t.Fatalf("launcher calls after recovery = %d, want failed attempt plus recovery", launcher.calls)
	}

	replay, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion, contestID, assignments, serviceTestNow.Add(2*time.Minute))
	if err != nil || !replay.Replayed || replay.GameInstanceID != outcome.GameInstanceID || launcher.calls != 2 {
		t.Fatalf("durable launch replay = (%+v, %v), launcher calls=%d", replay, err, launcher.calls)
	}

	changed := append([]competios.SideAssignmentInput(nil), assignments...)
	changed[1].Side = "dark"
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "version-fenced-launch", expectedLaunchVersion, contestID, changed, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("changed replay payload = %v, want command conflict", err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, competitionID, "stale-after-launch", expectedLaunchVersion, contestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale post-launch command = %v, want stale version", err)
	}

	t.Run("rejects game mismatch before the adapter call", func(t *testing.T) {
		mismatchedService, mismatchedLauncher, mismatchedCompetitionID, mismatchedContestID, mismatchedVersion := readyCompetitionForVersionFenceWithGame(t, "other-game")
		if _, err := mismatchedService.LaunchContestAtVersion(ctx, mismatchedCompetitionID, "game-mismatch", mismatchedVersion, mismatchedContestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrInvalidCommand) {
			t.Fatalf("game mismatch = %v, want invalid command", err)
		}
		if mismatchedLauncher.calls != 0 {
			t.Fatalf("mismatched game reached launcher %d times", mismatchedLauncher.calls)
		}
	})

	t.Run("maps game command conflicts without binding", func(t *testing.T) {
		conflictingService, conflictingLauncher, conflictingCompetitionID, conflictingContestID, conflictingVersion := readyCompetitionForVersionFence(t)
		conflictingLauncher.err = contract4competios.ErrCommandConflict
		if _, err := conflictingService.LaunchContestAtVersion(ctx, conflictingCompetitionID, "adapter-command-conflict", conflictingVersion, conflictingContestID, assignments, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) {
			t.Fatalf("adapter command conflict = %v, want command conflict", err)
		}
		stored, err := conflictingService.GetCompetition(ctx, conflictingCompetitionID)
		if err != nil {
			t.Fatal(err)
		}
		contest := stored.Stages[0].Contests[0]
		if contest.GameBinding != nil || contest.PendingGameLaunch == nil {
			t.Fatalf("adapter conflict binding state = %+v", contest)
		}
	})
}

func readyCompetitionForVersionFence(t *testing.T) (*competios.Service, *fakeGameLauncher, competios.CompetitionID, competios.ContestID, int64) {
	return readyCompetitionForVersionFenceWithGame(t, "chess-raiders")
}

func readyCompetitionForVersionFenceWithGame(t *testing.T, gameID string) (*competios.Service, *fakeGameLauncher, competios.CompetitionID, competios.ContestID, int64) {
	t.Helper()
	ctx := context.Background()
	repository := memoryrepo.New()
	launcher := &fakeGameLauncher{}
	service, err := competios.NewService(
		repository,
		&fakeEnrollmentAuthorizer{},
		nil,
		&fakeAdjudicationAuthorizer{},
		&fakeResultAuthorizer{},
		&fakeRulesets{},
		&fakeScheduling{},
		launcher,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, created, err := service.CreateCompetition(ctx, "create-version-fenced-cup", competios.NewCompetitionInput{
		ID:               "version-fenced-cup",
		Name:             "Version Fenced Cup",
		OwnerSpaceID:     "owner",
		GameID:           gameID,
		RulesetVersion:   "v1",
		ParticipantKind:  competios.ParticipantKindIndividual,
		Visibility:       competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:           competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		CreatedAt:        serviceTestNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []competios.Entry{
		{
			ID: "white", ParticipantID: "white-player", Kind: competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{ActorUserID: "white-player", ActorRole: "self", EvidenceID: "white-acceptance", AcceptedAt: serviceTestNow},
		},
		{
			ID: "black", ParticipantID: "black-player", Kind: competios.ParticipantKindIndividual,
			Acceptance: competios.EntryAcceptance{ActorUserID: "black-player", ActorRole: "self", EvidenceID: "black-acceptance", AcceptedAt: serviceTestNow},
		},
	} {
		if _, err := service.Enroll(ctx, created.ID, "enroll-"+string(entry.ID), entry, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	beforeLock, err := service.GetCompetition(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	seeding := competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"white", "black"}, ActorUserID: "organiser"}
	if _, err := service.LockEnrollmentAtVersion(ctx, created.ID, "invalid-lock-version", 0, seeding, serviceTestNow.Add(time.Hour)); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("zero lock version = %v, want stale version", err)
	}
	if _, err := service.LockEnrollmentAtVersion(ctx, created.ID, "lock-at-version", beforeLock.Version, seeding, serviceTestNow.Add(time.Hour)); err != nil {
		t.Fatalf("version-fenced lock = %v", err)
	}
	locked, err := service.GetCompetition(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	contestID := locked.Stages[0].Contests[0].ID
	if _, err := service.RequestScheduling(ctx, created.ID, "request-version-fenced-schedule", contestID, serviceTestNow, serviceTestNow.Add(2*time.Hour), serviceTestNow.Add(time.Hour), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	startsAt := serviceTestNow.Add(30 * time.Minute)
	if _, err := service.ConfirmSchedule(ctx, created.ID, "confirm-version-fenced-schedule", contestID, startsAt, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LockLineups(ctx, created.ID, "lock-version-fenced-lineups", contestID, []competios.LineupSnapshot{
		{EntryID: "white", Members: []competios.RosterMember{{UserID: "white-player"}}},
		{EntryID: "black", Members: []competios.RosterMember{{UserID: "black-player"}}},
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	ready, err := service.GetCompetition(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ready.Stages[0].Contests[0].Status != competios.ContestStatusReady || ready.Version < 1 {
		t.Fatalf("ready competition = %+v", ready)
	}
	return service, launcher, created.ID, contestID, ready.Version
}
