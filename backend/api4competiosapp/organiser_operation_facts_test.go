package api4competiosapp

import (
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

// The staged plan is only a candidate. This test walks the qualification
// sequence against trusted snapshots and proves that the adapter progresses
// from a relation to a roster lock, then becomes a null action once the exact
// roster is already effective.
func TestDeriveQualificationSelectionRequiresCurrentExactFacts(t *testing.T) {
	now := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	competition := &competios.Competition{ID: "competition-one", Version: 4, ParticipantKind: competios.ParticipantKindTeam}
	candidate := coverageQualificationPlan("one", "creator-one", "champion-one", now)
	recordID := competios.CreatorProgrammeRecordID("series-space:creator-one")
	state := &competios.QualificationState{TargetCompetitionID: competition.ID}

	qualification, present, err := deriveQualificationSelection(candidate, recordID, state, competition)
	if err != nil || !present || qualification.Action != api4competios.OrganiserOperationQualifyChampion || qualification.Qualification == nil || !validPrivateSelection(qualification) {
		t.Fatalf("initial qualification selection = (%+v, %t, %v)", qualification, present, err)
	}

	relation := coverageInitialRelation(candidate, recordID, competition.ID, now)
	state.Relations = []competios.QualificationRelation{relation}
	rosterLock, present, err := deriveQualificationSelection(candidate, recordID, state, competition)
	if err != nil || !present || rosterLock.Action != api4competios.OrganiserOperationLockQualifiedRoster || rosterLock.RosterLock == nil || !validPrivateSelection(rosterLock) {
		t.Fatalf("roster-lock selection = (%+v, %t, %v)", rosterLock, present, err)
	}

	// The same exact immutable event-party snapshot must suppress a duplicate
	// operation instead of re-enrolling the participant.
	competition.Entries = []competios.Entry{rosterLock.RosterLock.Entry}
	state.EventRosters.Snapshots = []competios.EventRosterSnapshot{rosterLock.RosterLock.Roster}
	if duplicate, present, err := deriveQualificationSelection(candidate, recordID, state, competition); err != nil || present || duplicate.Action != "" {
		t.Fatalf("already locked selection = (%+v, %t, %v)", duplicate, present, err)
	}

	correction := coverageQualificationPlan("one-correction", "creator-one", "champion-one-corrected", now)
	correction.RelationID = "relation-one-corrected"
	correction.Roster.ID = "roster-one-corrected"
	correction.Roster.ParticipantID = candidate.Roster.ParticipantID
	correction.Roster.SlotID = candidate.Roster.SlotID
	correction.Roster.EntryID = candidate.Roster.EntryID
	correction.Roster.LockedAt = candidate.Roster.LockedAt
	correction.Roster.Acceptance = candidate.Roster.Acceptance
	correction.Correction = &competios.OrganiserRosterCorrectionPlan{
		SupersedesRelationID: relation.ID,
		SupersededRosterID:   rosterLock.RosterLock.Roster.ID,
		Reason:               "verified replacement",
	}
	corrected, present, err := deriveQualificationSelection(correction, recordID, state, competition)
	if err != nil || !present || corrected.Action != api4competios.OrganiserOperationCorrectQualifiedRoster || corrected.RosterCorrection == nil || !validPrivateSelection(corrected) {
		t.Fatalf("correction selection = (%+v, %t, %v)", corrected, present, err)
	}
	if corrected.RosterCorrection.Qualification.SupersedesID != relation.ID || corrected.RosterCorrection.ReplacementRoster.SupersedesID != "" || corrected.RosterCorrection.EntryID != candidate.Roster.EntryID {
		t.Fatalf("correction did not retain exact durable links: %+v", corrected.RosterCorrection)
	}
}

// Seeding is safe only if the staged policy names exactly the current durable
// entrant set. It must tolerate the explicit null action before minimum
// capacity, but reject duplicates or a ranking snapshot that no longer matches.
func TestDeriveSeedingSelectionBindsTheCurrentEntrantSet(t *testing.T) {
	competition := &competios.Competition{
		ID: "competition-one", Version: 8, Status: competios.CompetitionStatusEnrolling,
		Format:  competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		Entries: []competios.Entry{{ID: "entry-one", SeedRank: 1}, {ID: "entry-two", SeedRank: 2}},
	}
	admin := &competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-two", "entry-one"}}
	selection, present, err := deriveSeedingSelection(admin, competition)
	if err != nil || !present || selection.Action != api4competios.OrganiserOperationLockBracket || selection.Seeding == nil || !validPrivateSelection(selection) {
		t.Fatalf("admin selection = (%+v, %t, %v)", selection, present, err)
	}
	admin.AdminOrder[0] = "mutated-after-read"
	if selection.Seeding.AdminOrder[0] != "entry-two" {
		t.Fatalf("selection aliases mutable staged input: %+v", selection.Seeding)
	}

	if selection, present, err := deriveSeedingSelection(nil, competition); err != nil || present || selection.Action != "" {
		t.Fatalf("missing staged seed = (%+v, %t, %v)", selection, present, err)
	}
	if selection, present, err := deriveSeedingSelection(&competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-one", "entry-one"}}, competition); err == nil || present || selection.Action != "" {
		t.Fatalf("duplicate entrant order = (%+v, %t, %v)", selection, present, err)
	}
	short := *competition
	short.Entries = short.Entries[:1]
	if selection, present, err := deriveSeedingSelection(&competios.SeedInput{Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-one"}}, &short); err != nil || present || selection.Action != "" {
		t.Fatalf("below-capacity seed = (%+v, %t, %v)", selection, present, err)
	}
	if selection, present, err := deriveSeedingSelection(&competios.SeedInput{Policy: competios.SeedPolicyRanked, RankingSnapshotID: "ranking-v1"}, competition); err != nil || !present || selection.Seeding == nil || selection.Seeding.RankingSnapshotID != "ranking-v1" {
		t.Fatalf("ranked seed = (%+v, %t, %v)", selection, present, err)
	}
	competition.Entries[1].SeedRank = 1
	if selection, present, err := deriveSeedingSelection(&competios.SeedInput{Policy: competios.SeedPolicyRanked, RankingSnapshotID: "ranking-v1"}, competition); err == nil || present || selection.Action != "" {
		t.Fatalf("duplicate ranking = (%+v, %t, %v)", selection, present, err)
	}
}

// Launch handles are issued only for a fully scheduled, lineup-complete
// contest and preserve the exact side assignment set. The failure cases are
// deliberately distinct: a future contest is a null action, while a changed
// staged assignment is unsafe and therefore rejected.
func TestDeriveLaunchSelectionRequiresReadyExactContestAssignments(t *testing.T) {
	contest := competios.Contest{
		ID: "contest-one", Status: competios.ContestStatusReady, Scheduling: competios.SchedulingDetails{Status: competios.SchedulingStatusConfirmed},
		Slots:   []competios.Slot{{EntryID: "entry-one"}, {EntryID: "entry-two"}},
		Lineups: []competios.LineupSnapshot{{EntryID: "entry-one"}, {EntryID: "entry-two"}},
	}
	competition := &competios.Competition{ID: "competition-one", Version: 11, Stages: []competios.Stage{{Contests: []competios.Contest{contest}}}}
	plan := competios.OrganiserContestLaunchPlan{ContestID: contest.ID, Assignments: []competios.SideAssignmentInput{{EntryID: "entry-one", Side: "white"}, {EntryID: "entry-two", Side: "black"}}}
	selection, present, err := deriveLaunchSelection(plan, competition)
	if err != nil || !present || selection.Action != api4competios.OrganiserOperationLaunchContest || selection.ContestID != contest.ID || len(selection.Assignments) != 2 || !validPrivateSelection(selection) {
		t.Fatalf("launch selection = (%+v, %t, %v)", selection, present, err)
	}
	plan.Assignments[0].Side = "mutated-after-read"
	if selection.Assignments[0].Side != "white" {
		t.Fatalf("launch selection aliases staged assignments: %+v", selection.Assignments)
	}

	changed := contest
	changed.PendingGameLaunch = &competios.PendingGameLaunch{CommandID: "pending"}
	competition.Stages[0].Contests[0] = changed
	if selection, present, err := deriveLaunchSelection(plan, competition); err != nil || present || selection.Action != "" {
		t.Fatalf("pending launch = (%+v, %t, %v)", selection, present, err)
	}
	competition.Stages[0].Contests[0] = contest
	unsafe := plan
	unsafe.Assignments = []competios.SideAssignmentInput{{EntryID: "entry-one", Side: "white"}, {EntryID: "entry-two", Side: "white"}}
	if selection, present, err := deriveLaunchSelection(unsafe, competition); err == nil || present || selection.Action != "" {
		t.Fatalf("duplicate side assignment = (%+v, %t, %v)", selection, present, err)
	}
	if selection, present, err := deriveLaunchSelection(competios.OrganiserContestLaunchPlan{ContestID: "missing", Assignments: plan.Assignments}, competition); err == nil || present || selection.Action != "" {
		t.Fatalf("missing contest in non-empty bracket = (%+v, %t, %v)", selection, present, err)
	}
}

func coverageInitialRelation(plan competios.OrganiserQualificationPlan, recordID competios.CreatorProgrammeRecordID, target competios.CompetitionID, now time.Time) competios.QualificationRelation {
	return competios.QualificationRelation{
		ID: plan.RelationID, TargetCompetitionID: target, CreatorProgrammeRecordID: recordID,
		CreatorUserID: plan.CreatorID, ChampionUserID: plan.ChampionUserID, Evidence: plan.Evidence,
		RuleVersion: plan.RuleVersion, AuthorityEvidenceID: plan.AuthorityEvidenceID, CreatedAt: now,
	}
}
