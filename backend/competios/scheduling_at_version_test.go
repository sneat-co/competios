package competios_test

// This file protects the version fence around external scheduling: a stale or
// out-of-order command from a scheduling provider must never mutate a
// competition it no longer describes, and a transient provider failure must
// recover onto the exact reservation it left rather than starting over. See
// Task 2 of spec/plans/backend-test-coverage-headroom.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// fakeVersionedScheduling is a scheduling port whose external request can be
// made to fail exactly once, so a test can exercise the "resume after a
// transient provider failure" path deterministically.
type fakeVersionedScheduling struct {
	requestErr error
	calls      int
}

func (f *fakeVersionedScheduling) CreateSchedulingRequest(
	_ context.Context,
	commandID string,
	_ competios.CompetitionID,
	_ competios.Contest,
	_ time.Time,
	_ time.Time,
	_ time.Time,
) (string, error) {
	f.calls++
	if f.requestErr != nil {
		return "", f.requestErr
	}
	return "schedule-" + commandID, nil
}

func (f *fakeVersionedScheduling) AuthorizeScheduleConfirmation(
	context.Context, string, competios.CompetitionID, competios.Contest, time.Time,
) error {
	return nil
}

// TestVersionFencedSchedulingRecoversOnlyExactReservedRequest is the Task 2
// floor at the Service layer: a retried RequestSchedulingAtVersion resumes
// only the exact pending reservation it left after a transient provider
// outage, a stale expectedVersion is refused without mutating anything, and a
// retried command whose payload changed is refused as a conflict rather than
// silently adopting the new payload. The same fence is then proven again for
// ConfirmScheduleAtVersion, one contest-state transition further on.
func TestVersionFencedSchedulingRecoversOnlyExactReservedRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	scheduling := &fakeVersionedScheduling{requestErr: errors.New("temporary provider outage")}
	provider := &serviceProvider{}
	repository := memoryrepo.New()
	service, err := competios.NewService(repository, serviceEnrollment{}, nil, serviceAdjudication{}, serviceRulesets{}, scheduling, provider)
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create", competios.NewCompetitionInput{
		ID: "cup", Name: "Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic,
		EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: serviceTestNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two"} {
		if _, err = service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{
			ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: serviceTestNow},
		}, serviceTestNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two"}, ActorUserID: "organiser",
	}, serviceTestNow); err != nil {
		t.Fatal(err)
	}
	ready, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := ready.Stages[0].Contests[0]
	version := ready.Version
	windowStart, windowEnd, deadline := serviceTestNow.Add(time.Hour), serviceTestNow.Add(3*time.Hour), serviceTestNow.Add(90*time.Minute)

	// A command carrying no aggregate version at all is refused before the
	// provider is ever called.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule-zero-version", 0, contest.ID, windowStart, windowEnd, deadline, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) || scheduling.calls != 0 {
		t.Fatalf("zero version request = %v; provider calls=%d", err, scheduling.calls)
	}
	// An unknown contest is refused before the provider is called.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule-missing-contest", version, "missing", windowStart, windowEnd, deadline, serviceTestNow); !errors.Is(err, competios.ErrContestNotFound) || scheduling.calls != 0 {
		t.Fatalf("missing contest request = %v; provider calls=%d", err, scheduling.calls)
	}

	// The provider fails on the first attempt. The reservation must survive
	// the failure so a retry has something exact to resume.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version, contest.ID, windowStart, windowEnd, deadline, serviceTestNow); !errors.Is(err, scheduling.requestErr) {
		t.Fatalf("outage request = %v", err)
	}
	pending, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Version != version+1 || pending.Stages[0].Contests[0].PendingScheduling == nil {
		t.Fatalf("failed request did not retain an exact reservation: %+v", pending)
	}

	// The same command ID retried with a changed payload (a wider window) is a
	// conflict, not a resumption: it must not be allowed to silently swap the
	// terms of the pending reservation.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version, contest.ID, windowStart, windowEnd.Add(time.Hour), deadline, serviceTestNow); !errors.Is(err, competios.ErrCommandConflict) || scheduling.calls != 1 {
		t.Fatalf("changed pending payload = %v; provider calls=%d", err, scheduling.calls)
	}

	// Recovering at the wrong version (one past the version that reserved the
	// pending request) is refused rather than silently accepted.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version+1, contest.ID, windowStart, windowEnd, deadline, serviceTestNow); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("wrong recovery version = %v", err)
	}

	// The provider recovers. Recovering at the exact version that reserved the
	// pending request resumes and completes it.
	scheduling.requestErr = nil
	outcome, err := service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version, contest.ID, windowStart, windowEnd, deadline, serviceTestNow.Add(time.Minute))
	if err != nil || outcome.Replayed || outcome.Status != competios.SchedulingStatusNegotiating {
		t.Fatalf("recovery = %+v, %v", outcome, err)
	}
	replay, err := service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version, contest.ID, windowStart, windowEnd, deadline, serviceTestNow.Add(2*time.Minute))
	if err != nil || !replay.Replayed {
		t.Fatalf("replay = %+v, %v", replay, err)
	}

	// Once committed, the same command ID with a different payload hash is
	// refused as a conflict rather than reinterpreted as a fresh request.
	if _, err = service.RequestSchedulingAtVersion(ctx, competition.ID, "schedule", version, contest.ID, windowStart, windowEnd.Add(time.Hour), deadline, serviceTestNow.Add(3*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("committed command with changed payload = %v", err)
	}

	negotiating, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	confirmVersion := negotiating.Version
	before, err := json.Marshal(negotiating)
	if err != nil {
		t.Fatal(err)
	}

	// Confirming with no version, and with a stale version, must both refuse
	// without mutating the negotiating schedule.
	if _, err = service.ConfirmScheduleAtVersion(ctx, competition.ID, "confirm-zero", 0, contest.ID, windowStart.Add(30*time.Minute), serviceTestNow.Add(4*time.Minute)); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("zero version confirm = %v", err)
	}
	if _, err = service.ConfirmScheduleAtVersion(ctx, competition.ID, "confirm-stale", confirmVersion-1, contest.ID, windowStart.Add(30*time.Minute), serviceTestNow.Add(4*time.Minute)); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale version confirm = %v", err)
	}
	afterStaleConfirm, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(afterStaleConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("refused confirmation mutated the stored competition")
	}

	// Confirming at the exact version succeeds; a replay converges; a changed
	// payload under the same command ID is refused.
	startsAt := windowStart.Add(30 * time.Minute)
	confirmed, err := service.ConfirmScheduleAtVersion(ctx, competition.ID, "confirm", confirmVersion, contest.ID, startsAt, serviceTestNow.Add(5*time.Minute))
	if err != nil || confirmed.Replayed || confirmed.Status != competios.SchedulingStatusConfirmed {
		t.Fatalf("exact version confirm = %+v, %v", confirmed, err)
	}
	replayConfirm, err := service.ConfirmScheduleAtVersion(ctx, competition.ID, "confirm", confirmVersion, contest.ID, startsAt, serviceTestNow.Add(6*time.Minute))
	if err != nil || !replayConfirm.Replayed {
		t.Fatalf("confirm replay = %+v, %v", replayConfirm, err)
	}
	if _, err = service.ConfirmScheduleAtVersion(ctx, competition.ID, "confirm", confirmVersion, contest.ID, startsAt.Add(time.Minute), serviceTestNow.Add(7*time.Minute)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("committed confirm with changed payload = %v", err)
	}
}

// TestScheduleTournamentContestFencesOnExpectedVersion covers the same fence
// one layer up, through the organiser-facing EventService entry points that
// an HTTP handler actually calls. A stale ExpectedCompetitionVersion must be
// refused without mutating the Tournament's mapped Competition, and an
// incoherent command must be rejected before it ever reaches the fence.
func TestScheduleTournamentContestFencesOnExpectedVersion(t *testing.T) {
	t.Parallel()
	now := serviceTestNow
	service, _, _ := newEventDesk(t, now)
	command := createEventCommand("create-schedule-fence", "schedule-fence")
	command.Primary.Capacity = 2
	created, err := service.CreateEvent(t.Context(), eventDeskCaller(), command)
	if err != nil {
		t.Fatal(err)
	}
	event := created.Workspace.Event
	desk := created.Workspace.Tournaments[0]
	for index, participant := range []string{"alice", "bob"} {
		enrolled, enrollErr := service.EnrollTournament(t.Context(), eventDeskCaller(), competios.EnrollTournamentCommand{
			TournamentDeskRef: competios.NewTournamentDeskRef(fmt.Sprintf("enrol-fence-%d", index), event.ID, desk.Tournament.ID, desk.Competition.Version),
			EntryID:           competios.EntryID(fmt.Sprintf("entry-fence-%d", index)), ParticipantID: competios.ParticipantID(participant),
			DisplayName: participant, PublicDisplayName: true,
		})
		if enrollErr != nil {
			t.Fatal(enrollErr)
		}
		desk = enrolled.Workspace
	}
	locked, err := service.LockTournamentEnrollment(t.Context(), eventDeskCaller(), competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("lock-fence", event.ID, desk.Tournament.ID, desk.Competition.Version),
		Policy:            competios.SeedPolicyAdmin,
		AdminOrder:        []competios.EntryID{"entry-fence-0", "entry-fence-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	contest := locked.Workspace.Competition.Stages[0].Contests[0]
	version := locked.Workspace.Competition.Version
	windowStart, windowEnd, deadline := now.Add(time.Hour), now.Add(3*time.Hour), now.Add(90*time.Minute)

	// A stale ExpectedCompetitionVersion is refused and leaves the mapped
	// Competition exactly as it was: an organiser retrying an old page must
	// never be able to schedule a contest window nobody currently agreed to.
	if _, err = service.ScheduleTournamentContest(t.Context(), eventDeskCaller(), competios.ScheduleTournamentContestCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("schedule-stale", event.ID, desk.Tournament.ID, version-1),
		ContestID:         contest.ID, WindowStartsAt: windowStart, WindowEndsAt: windowEnd, DeadlineAt: deadline,
	}); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale schedule = %v", err)
	}
	unaffected, err := service.OrganiserTournament(t.Context(), eventDeskCaller(), event.ID, desk.Tournament.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unaffected.Competition.Version != version || unaffected.Competition.Stages[0].Contests[0].Scheduling.Status != competios.SchedulingStatusNotRequested {
		t.Fatalf("a stale schedule command mutated the aggregate: %+v", unaffected.Competition.Stages[0].Contests[0].Scheduling)
	}

	// An incoherent command (no ContestID) is rejected before it ever reaches
	// the version fence.
	if _, err = service.ScheduleTournamentContest(t.Context(), eventDeskCaller(), competios.ScheduleTournamentContestCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("schedule-invalid", event.ID, desk.Tournament.ID, version),
		WindowStartsAt:    windowStart, WindowEndsAt: windowEnd, DeadlineAt: deadline,
	}); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("missing contest id = %v", err)
	}

	scheduled, err := service.ScheduleTournamentContest(t.Context(), eventDeskCaller(), competios.ScheduleTournamentContestCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("schedule-exact", event.ID, desk.Tournament.ID, version),
		ContestID:         contest.ID, WindowStartsAt: windowStart, WindowEndsAt: windowEnd, DeadlineAt: deadline,
	})
	if err != nil || scheduled.Replayed || scheduled.Workspace.Competition.Stages[0].Contests[0].Scheduling.Status != competios.SchedulingStatusNegotiating {
		t.Fatalf("exact version schedule = %+v, %v", scheduled, err)
	}
	scheduleVersion := scheduled.Workspace.Competition.Version

	// Confirmation carries the identical fence one transition further: a stale
	// version is refused and an incoherent command (no StartsAt) never reaches
	// it.
	if _, err = service.ConfirmTournamentSchedule(t.Context(), eventDeskCaller(), competios.ConfirmTournamentScheduleCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("confirm-stale", event.ID, desk.Tournament.ID, scheduleVersion-1),
		ContestID:         contest.ID, StartsAt: windowStart.Add(30 * time.Minute),
	}); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale confirm = %v", err)
	}
	if _, err = service.ConfirmTournamentSchedule(t.Context(), eventDeskCaller(), competios.ConfirmTournamentScheduleCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("confirm-invalid", event.ID, desk.Tournament.ID, scheduleVersion),
		ContestID:         contest.ID,
	}); !errors.Is(err, competios.ErrInvalidCommand) {
		t.Fatalf("missing starts-at = %v", err)
	}

	confirmed, err := service.ConfirmTournamentSchedule(t.Context(), eventDeskCaller(), competios.ConfirmTournamentScheduleCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("confirm-exact", event.ID, desk.Tournament.ID, scheduleVersion),
		ContestID:         contest.ID, StartsAt: windowStart.Add(30 * time.Minute),
	})
	if err != nil || confirmed.Replayed || confirmed.Workspace.Competition.Stages[0].Contests[0].Scheduling.Status != competios.SchedulingStatusConfirmed {
		t.Fatalf("exact version confirm = %+v, %v", confirmed, err)
	}
}
