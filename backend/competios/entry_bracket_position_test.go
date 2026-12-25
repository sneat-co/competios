package competios

import (
	"testing"
	"time"
)

func TestCurrentEntryBracketPositionFollowsRealByeProgression(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(4))
	enrollEntries(t, competition, 9)
	lockWithAdminOrder(t, competition)
	bye := competition.ByeAdvances()[0]

	position, err := competition.CurrentEntryBracketPosition(bye.EntryID)
	if err != nil || position == nil || position.Kind != EntryBracketPositionBye || position.Contest.ID != bye.DestinationContestID {
		t.Fatalf("unresolved bye position=%+v err=%v", position, err)
	}
	target := findContestInStages(competition.Stages, bye.DestinationContestID)
	if target == nil {
		t.Fatal("bye destination missing")
	}
	var sourceID ContestID
	for _, slot := range target.Slots {
		if slot.Source != nil {
			sourceID = slot.Source.ContestID
		}
	}
	source := findContestInStages(competition.Stages, sourceID)
	if source == nil {
		t.Fatal("bye opponent source missing")
	}
	prepareContestForPlay(t, competition, source)
	if _, err := submitCompletedExecutionEvent(t, competition, "source-result", finishedResult("source-result", source), testNow.Add(2)); err != nil {
		t.Fatal(err)
	}
	position, err = competition.CurrentEntryBracketPosition(bye.EntryID)
	if err != nil || position == nil || position.Kind != EntryBracketPositionPairing || position.Contest.ID != target.ID || position.Contest.Status != ContestStatusReady {
		t.Fatalf("actionable pairing position=%+v err=%v", position, err)
	}

	prepareContestForPlay(t, competition, target)
	result := finishedResult("bye-loses", target)
	if target.Slots[0].EntryID == bye.EntryID {
		result.Placements[0].EntryID, result.Placements[1].EntryID = result.Placements[1].EntryID, result.Placements[0].EntryID
	}
	if _, err := submitCompletedExecutionEvent(t, competition, "bye-loses", result, testNow.Add(3)); err != nil {
		t.Fatalf("submit bye destination result: %v contest=%+v", err, target)
	}
	position, err = competition.CurrentEntryBracketPosition(bye.EntryID)
	if err != nil || position == nil || position.Kind != EntryBracketPositionEliminated || position.Contest.ID != target.ID {
		t.Fatalf("eliminated position regressed to historical bye: %+v err=%v", position, err)
	}
}

func TestCurrentEntryBracketPositionDistinguishesFinalWinnerAndLoser(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, byeCapableFormat(1))
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	final := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, final)
	winner, loser := final.Slots[0].EntryID, final.Slots[1].EntryID
	if _, err := submitCompletedExecutionEvent(t, competition, "final-result", finishedResult("final-result", final), testNow.Add(2)); err != nil {
		t.Fatal(err)
	}
	for entryID, want := range map[EntryID]EntryBracketPositionKind{winner: EntryBracketPositionChampion, loser: EntryBracketPositionEliminated} {
		position, err := competition.CurrentEntryBracketPosition(entryID)
		if err != nil || position == nil || position.Kind != want {
			t.Fatalf("entry %q position=%+v want=%q err=%v", entryID, position, want, err)
		}
	}
}

func TestCurrentEntryBracketPositionProjectsRealVoidForEveryAffectedEntry(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	enrollEntries(t, competition, 2)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	entryIDs := []EntryID{contest.Slots[0].EntryID, contest.Slots[1].EntryID}
	if _, err := competition.adjudicate("void-final", AdjudicationInput{
		ID:               "void-final",
		ContestID:        contest.ID,
		Action:           AdjudicationActionVoid,
		ActorUserID:      "organiser",
		Reason:           "fixture void",
		ExpectedRevision: contest.Revision,
	}, testNow.Add(time.Minute)); err != nil {
		t.Fatalf("void real final: %v", err)
	}

	for _, entryID := range entryIDs {
		position, err := competition.CurrentEntryBracketPosition(entryID)
		if err != nil || position == nil || position.Kind != EntryBracketPositionVoided || position.Contest.ID != contest.ID {
			t.Fatalf("entry %q position=%+v err=%v", entryID, position, err)
		}
		// The read model must not hand callers an alias to the durable bracket.
		position.Contest.Status = ContestStatusCompleted
		position.Contest.Slots[0].EntryID = "tampered"
		if contest.Status != ContestStatusVoided || contest.Slots[0].EntryID != entryIDs[0] {
			t.Fatalf("entry %q position leaked a mutable contest alias: %+v", entryID, contest)
		}
	}
}
