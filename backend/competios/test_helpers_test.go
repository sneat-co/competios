package competios

import (
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

var testNow = time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)

func newTestCompetition(t *testing.T, kind ParticipantKind, format Format) *Competition {
	t.Helper()
	rosterPolicy := RosterPolicy{}
	if kind == ParticipantKindTeam {
		rosterPolicy = RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}
	}
	competition, err := NewCompetition(NewCompetitionInput{
		ID:               "cup-1",
		Name:             "Chess Raiders Cup",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  kind,
		Visibility:       VisibilityPublic,
		EnrollmentPolicy: EnrollmentPolicyApprovalRequired,
		Format:           format,
		RosterPolicy:     rosterPolicy,
		CreatedAt:        testNow,
	})
	if err != nil {
		t.Fatalf("NewCompetition() error = %v", err)
	}
	return competition
}

func testEntry(index int, kind ParticipantKind) Entry {
	entry := Entry{
		ID:            EntryID(fmt.Sprintf("entry-%d", index)),
		ParticipantID: ParticipantID(fmt.Sprintf("participant-%d", index)),
		Kind:          kind,
		Acceptance: EntryAcceptance{
			ActorUserID: fmt.Sprintf("user-%d", index),
			ActorRole:   "captain",
			EvidenceID:  fmt.Sprintf("authority-%d", index),
			AcceptedAt:  testNow,
		},
		SeedRank: index,
	}
	if kind == ParticipantKindTeam {
		entry.Roster = []RosterMember{{UserID: fmt.Sprintf("user-%d", index)}}
	}
	return entry
}

func enrollEntries(t *testing.T, competition *Competition, count int) {
	t.Helper()
	for i := 1; i <= count; i++ {
		if _, err := competition.enroll(
			fmt.Sprintf("enroll-%d", i),
			testEntry(i, competition.ParticipantKind),
			testNow.Add(time.Duration(i)*time.Minute),
		); err != nil {
			t.Fatalf("Enroll(%d) error = %v", i, err)
		}
	}
}

func lockWithAdminOrder(t *testing.T, competition *Competition) {
	t.Helper()
	order := make([]EntryID, len(competition.Entries))
	for i := range competition.Entries {
		order[i] = competition.Entries[i].ID
	}
	if _, err := competition.lockEnrollment("lock", SeedInput{
		Policy:      SeedPolicyAdmin,
		AdminOrder:  order,
		ActorUserID: "organiser-1",
	}, testNow.Add(time.Hour)); err != nil {
		t.Fatalf("LockEnrollment() error = %v", err)
	}
}

func finishedResult(id ResultID, contest *Contest, ranks ...int) OrderedResult {
	placements := make([]Placement, len(contest.Slots))
	for i, slot := range contest.Slots {
		rank := i + 1
		if i < len(ranks) {
			rank = ranks[i]
		}
		placements[i] = Placement{
			EntryID: slot.EntryID,
			Rank:    rank,
			Status:  PlacementStatusFinished,
		}
	}
	result := OrderedResult{
		ID:             id,
		ContestID:      contest.ID,
		RulesetVersion: "standard-v1",
		Placements:     placements,
	}
	if contest.GameBinding != nil {
		result.GameAdapterID = contest.GameBinding.AdapterID
		result.GameInstanceID = contest.GameBinding.GameInstanceID
	}
	return result
}

func prepareContestForPlay(t *testing.T, competition *Competition, contest *Contest) {
	t.Helper()
	request := prepareContestForLaunch(t, competition, contest)
	prefix := string(contest.ID)
	if _, err := competition.bindGame(
		"launch-"+prefix,
		"test-game",
		request,
		contract4competios.LaunchOutcome{GameInstanceID: "game-" + prefix},
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("bindGame(%s) error = %v", contest.ID, err)
	}
	if _, err := competition.startContest(
		"start-"+prefix,
		contest.ID,
		testNow,
	); err != nil {
		t.Fatalf("startContest(%s) error = %v", contest.ID, err)
	}
}

func prepareContestForLaunch(
	t *testing.T,
	competition *Competition,
	contest *Contest,
) contract4competios.LaunchRequest {
	t.Helper()
	prefix := string(contest.ID)
	intent := SchedulingIntent{
		ContestID:      contest.ID,
		WindowStartsAt: testNow.Add(-time.Hour),
		WindowEndsAt:   testNow.Add(time.Hour),
		DeadlineAt:     testNow.Add(30 * time.Minute),
	}
	if _, err := competition.requestScheduling(
		"request-"+prefix,
		intent,
		"schedule-"+prefix,
		testNow.Add(-2*time.Hour),
	); err != nil {
		t.Fatalf("requestScheduling(%s) error = %v", contest.ID, err)
	}
	if _, err := competition.confirmSchedule(
		"confirm-"+prefix,
		contest.ID,
		testNow,
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("confirmSchedule(%s) error = %v", contest.ID, err)
	}
	lineups := make([]LineupSnapshot, len(contest.Slots))
	for i, slot := range contest.Slots {
		entry := competition.findEntry(slot.EntryID)
		if entry == nil {
			t.Fatalf("entry %q not found for contest %s", slot.EntryID, contest.ID)
		}
		members := entry.Roster
		if entry.Kind == ParticipantKindIndividual {
			members = []RosterMember{{UserID: string(entry.ParticipantID)}}
		}
		lineups[i] = LineupSnapshot{
			EntryID: entry.ID,
			Members: append([]RosterMember(nil), members...),
		}
	}
	if _, err := competition.lockLineups(
		"lineups-"+prefix,
		contest.ID,
		lineups,
		testNow.Add(-time.Minute),
	); err != nil {
		t.Fatalf("lockLineups(%s) error = %v", contest.ID, err)
	}
	assignmentInputs := make([]SideAssignmentInput, len(contest.Slots))
	for index, slot := range contest.Slots {
		assignmentInputs[index] = SideAssignmentInput{
			EntryID: slot.EntryID,
			Side:    fmt.Sprintf("side-%d", index+1),
		}
	}
	request, err := buildLaunchRequest(
		*competition,
		*contest,
		"launch-"+prefix,
		assignmentInputs,
	)
	if err != nil {
		t.Fatalf("buildLaunchRequest(%s) error = %v", contest.ID, err)
	}
	if _, completed, err := competition.reserveGameLaunch(
		"launch-"+prefix,
		"test-game",
		request,
		testNow.Add(-time.Minute),
	); err != nil || completed {
		t.Fatalf(
			"reserveGameLaunch(%s) = completed=%v, err=%v",
			contest.ID,
			completed,
			err,
		)
	}
	return request
}
