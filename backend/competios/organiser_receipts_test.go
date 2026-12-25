package competios

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/internal/faulttest"
)

func TestReceiptProbesNoticeEveryPortFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		service, ports := newQualificationPorts(t, script)
		party := ports.party
		if outcome, found, err := service.ProbeQualifiedChampionReceipt(ctx, assignChampion("a", "champion")); err != nil {
			return err
		} else if !found || outcome.Relation.ID != "relation-a" {
			t.Errorf("assignment = %+v, %t", outcome, found)
		}
		if committed, err := service.ProbeQualifiedEventRoster(ctx, party.lock, "organiser"); err != nil {
			return err
		} else if !committed {
			t.Error("the locked roster was not found")
		}
		changed := party.lock
		changed.Roster.SlotID = "slot-b"
		if committed, err := service.ProbeQualifiedEventRoster(ctx, changed, "organiser"); err != nil {
			return err
		} else if committed {
			t.Error("another slot was accepted as the locked roster")
		}
		command := party.correction()
		if outcome, found, err := service.ProbeQualifiedRosterCorrectionReceipt(ctx, command); err != nil {
			return err
		} else if found {
			t.Errorf("correction that never happened = %+v", outcome)
		}
		missing := party.lock
		missing.Roster = command.ReplacementRoster
		if committed, err := service.ProbeQualifiedEventRoster(ctx, missing, "organiser"); err != nil {
			return err
		} else if committed {
			t.Error("a roster was found before its correction")
		}
		corrected, err := party.correct(command)
		if err != nil {
			t.Fatal(err)
		}
		outcome, found, err := service.ProbeQualifiedRosterCorrectionReceipt(ctx, command)
		if err == nil && (!found || outcome.Roster.ID != corrected.Roster.ID) {
			t.Errorf("correction = %+v, %t, want %+v", outcome, found, corrected)
		}
		return err
	})
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		party := newQualifiedParty(t)
		command := party.correction()
		if _, err := party.correct(command); err != nil {
			t.Fatal(err)
		}
		service, _, err := newScriptedService(script, party.competition)
		if err != nil {
			return err
		}
		outcome, version, found, err := service.ProbeQualifiedRosterCorrectionReceipt(ctx, party.competition.ID, command)
		if err == nil && (!found || version != party.competition.Version || outcome.Roster.ID != command.ReplacementRoster.ID) {
			t.Errorf("correction = %+v at %d, %t", outcome, version, found)
		}
		return err
	})
}

// The roster of an organiser plan may name its Entry only once and its members
// in any order.
func TestRosterProbeFindsWhatTheLockStored(t *testing.T) {
	t.Parallel()
	service, ports := newQualificationPorts(t, &faulttest.Script{})
	command := ports.party.lock
	if command.Roster.EntryID != "" || command.Roster.Members[0].Role != EventRosterRoleCreator {
		t.Fatalf("the fixture is already in its stored form: %+v", command.Roster)
	}
	if committed, err := service.ProbeQualifiedEventRoster(t.Context(), command, "organiser"); err != nil || !committed {
		t.Errorf("committed roster = %t, %v", committed, err)
	}
	command.Roster.Members = nil
	if committed, err := service.ProbeQualifiedEventRoster(t.Context(), command, "organiser"); !errors.Is(err, ErrInvalidEventRoster) || committed {
		t.Errorf("roster without members = %t, %v", committed, err)
	}
}

func TestProbesRefuseAnotherLedger(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*QualificationState){
		"of another Competition": func(state *QualificationState) { state.TargetCompetitionID = "cup-2" },
		"damaged":                func(state *QualificationState) { state.Relations[0].ChampionUserID = "" },
	} {
		service, ports := newQualificationPorts(t, &faulttest.Script{})
		change(ports.party.state)
		if state, err := service.ReadQualificationState(t.Context(), "cup-1"); !errors.Is(err, ErrInvalidQualification) || state != nil {
			t.Errorf("%s: %+v, %v", name, state, err)
		}
	}
}

func TestLaunchProbeFindsThePendingLaunch(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, knockout)
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := contestAt(competition, 0, 0)
	prepareContestForLaunch(t, competition, contest)
	service, _, err := newScriptedService(&faulttest.Script{}, competition)
	if err != nil {
		t.Fatal(err)
	}
	probe := func(name, commandID string, wantVersion int64, wantPending bool, want error) {
		t.Helper()
		outcome, version, completed, pending, err := service.ProbeLaunchReceipt(t.Context(), competition.ID, commandID, contest.ID)
		if outcome != (LaunchContestOutcome{}) || version != wantVersion || completed || pending != wantPending || !errors.Is(err, want) {
			t.Errorf("%s: %+v at %d, completed %t, pending %t, %v; want version %d, pending %t, %v", name, outcome, version, completed, pending, err, wantVersion, wantPending, want)
		}
	}
	contest.PendingExecution, contest.Revision, competition.Version = nil, contest.Revision-1, competition.Version-1
	probe("before the launch", "launch", 0, false, nil)
	_, _, request, err := service.participantScheduledLaunch(t.Context(), competition.ID, "launch", contest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = competition.reserveExecution("launch", request, testNow); err != nil {
		t.Fatal(err)
	}
	contest = contestAt(competition, 0, 0)
	probe("reserved", "launch", competition.Version, true, nil)
	probe("another command", "launch-2", 0, false, ErrCommandConflict)
	contest.PendingExecution.PayloadHash = "other"
	probe("another payload", "launch", 0, false, ErrCommandConflict)
}
