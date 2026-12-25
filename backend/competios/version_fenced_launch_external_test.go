package competios_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

func TestVersionFencedLaunchRecoversOnlyExactReservedExecution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	provider := &serviceProvider{err: errors.New("temporary game outage")}
	repository := memoryrepo.New()
	service, err := competios.NewService(repository, serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, provider)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.LaunchContestAtVersion(ctx, "missing-competition", "launch", 1, "missing-contest", serviceTestNow); !errors.Is(err, competios.ErrCompetitionNotFound) || len(provider.issued) != 0 || len(provider.launched) != 0 {
		t.Fatalf("missing competition launch = %v; provider calls=%d/%d", err, len(provider.issued), len(provider.launched))
	}
	_, competition, err := service.CreateCompetition(ctx, "create", competios.NewCompetitionInput{ID: "cup", Name: "Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{ID: id, ParticipantID: competios.ParticipantID("player-" + string(id)), Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: "player-" + string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow}}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	competition, err = service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := competition.Stages[0].Contests[0]
	if _, err = service.RequestScheduling(ctx, competition.ID, "schedule", contest.ID, serviceTestNow, serviceTestNow.Add(2*time.Hour), serviceTestNow.Add(time.Hour), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmSchedule(ctx, competition.ID, "confirm", contest.ID, serviceTestNow.Add(30*time.Minute), serviceTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err = service.LockLineups(ctx, competition.ID, "lineups", contest.ID, []competios.LineupSnapshot{{EntryID: "one", Members: []competios.RosterMember{{UserID: "player-one"}}}, {EntryID: "two", Members: []competios.RosterMember{{UserID: "player-two"}}}}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	ready, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	version := ready.Version
	mismatchedProvider := &serviceProvider{gameID: "other-game"}
	mismatchedService, err := competios.NewService(repository, serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, mismatchedProvider)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mismatchedService.LaunchContestAtVersion(ctx, competition.ID, "mismatched-game", version, contest.ID, serviceTestNow); !errors.Is(err, competios.ErrInvalidCommand) || len(mismatchedProvider.issued) != 0 || len(mismatchedProvider.launched) != 0 {
		t.Fatalf("provider/game mismatch = %v; calls=%d/%d", err, len(mismatchedProvider.issued), len(mismatchedProvider.launched))
	}
	if _, err = service.LaunchContestAtVersion(ctx, competition.ID, "launch-invalid-version", 0, contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) || len(provider.issued) != 0 {
		t.Fatalf("invalid version launch = %v; issued=%d", err, len(provider.issued))
	}
	if _, err = service.LaunchContestAtVersion(ctx, competition.ID, "launch-missing-contest", version, "missing", serviceTestNow); !errors.Is(err, competios.ErrContestNotFound) || len(provider.issued) != 0 {
		t.Fatalf("missing contest launch = %v; issued=%d", err, len(provider.issued))
	}
	if _, err = service.LaunchContestAtVersion(ctx, competition.ID, "launch", version, contest.ID, serviceTestNow); !errors.Is(err, provider.err) {
		t.Fatalf("outage = %v", err)
	}
	pending, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Version != version+1 || pending.Stages[0].Contests[0].PendingExecution == nil {
		t.Fatalf("reservation = %+v", pending)
	}
	if _, err = service.LaunchContestAtVersion(ctx, competition.ID, "changed-pending-command", version, contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) || len(provider.issued) != 1 || len(provider.launched) != 1 {
		t.Fatalf("changed pending version-fenced command = %v; provider calls=%d/%d", err, len(provider.issued), len(provider.launched))
	}
	if _, err = service.LaunchContest(ctx, competition.ID, "changed-pending-command", contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) || len(provider.issued) != 1 || len(provider.launched) != 1 {
		t.Fatalf("changed pending payload = %v; provider calls=%d/%d", err, len(provider.issued), len(provider.launched))
	}
	if _, err = service.LaunchContestAtVersion(ctx, competition.ID, "launch", version+1, contest.ID, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("wrong recovery version = %v", err)
	}
	provider.err = nil
	outcome, err := service.LaunchContestAtVersion(ctx, competition.ID, "launch", version, contest.ID, serviceTestNow.Add(time.Minute))
	if err != nil || outcome.Replayed || outcome.ExecutionRequestID == "" {
		t.Fatalf("recovery = %+v, %v", outcome, err)
	}
	replay, err := service.LaunchContestAtVersion(ctx, competition.ID, "launch", version, contest.ID, serviceTestNow.Add(2*time.Minute))
	if err != nil || !replay.Replayed {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
}

func TestLockEnrollmentAtVersionRejectsStaleVersionsAndLocksAtExactVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service := newService(t, &serviceProvider{})
	_, competition, err := service.CreateCompetition(ctx, "create-version-lock", competios.NewCompetitionInput{ID: "version-lock", Name: "Version Lock", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-lock-"+string(id), competios.Entry{ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson, Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow}}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	current, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	seeding := competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser"}
	for _, test := range []struct {
		name     string
		expected int64
	}{{"zero", 0}, {"previous", current.Version - 1}, {"future", current.Version + 1}} {
		if _, err = service.LockEnrollmentAtVersion(ctx, competition.ID, "lock-version-"+test.name, test.expected, seeding, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
			t.Fatalf("%s version %d = %v, want stale", test.name, test.expected, err)
		}
	}
	outcome, err := service.LockEnrollmentAtVersion(ctx, competition.ID, "lock-exact", current.Version, seeding, serviceTestNow)
	if err != nil || outcome.Cancelled {
		t.Fatalf("exact version lock = %+v, %v", outcome, err)
	}
	locked, err := service.GetCompetition(ctx, competition.ID)
	if err != nil || locked.Status != competios.CompetitionStatusLocked || len(locked.Stages) == 0 {
		t.Fatalf("exact version did not lock aggregate: %+v, %v", locked, err)
	}
}
