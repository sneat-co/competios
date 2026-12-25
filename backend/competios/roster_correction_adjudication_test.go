package competios_test

// This file protects two related integrity barriers around a locked bracket:
// a qualified-roster correction must refuse to touch an entry whose contest
// has already started, leaving every other contest's lineups untouched, and a
// post-lock adjudication (forfeit) must be tied to the exact recorded
// withdrawal it claims to resolve, with adjudication IDs unique across the
// whole competition rather than merely within one contest. See Task 13 of
// spec/plans/backend-test-coverage-headroom.md.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// lockLineupsForContest schedules, confirms and locks lineups for one contest,
// looking the contest's slots up fresh so it works for either bracket half
// regardless of pairing order.
func lockLineupsForContest(
	t *testing.T,
	service *competios.Service,
	competitionID competios.CompetitionID,
	contestID competios.ContestID,
	rosters map[competios.EntryID][]competios.RosterMember,
	now time.Time,
) {
	t.Helper()
	ctx := context.Background()
	if _, err := service.RequestScheduling(ctx, competitionID, "schedule-"+string(contestID), contestID, now, now.Add(2*time.Hour), now.Add(time.Hour), now); err != nil {
		t.Fatalf("request scheduling %s: %v", contestID, err)
	}
	if _, err := service.ConfirmSchedule(ctx, competitionID, "confirm-"+string(contestID), contestID, now.Add(30*time.Minute), now); err != nil {
		t.Fatalf("confirm schedule %s: %v", contestID, err)
	}
	current, err := service.GetCompetition(ctx, competitionID)
	if err != nil {
		t.Fatal(err)
	}
	contest := findContestByID(t, current, contestID)
	lineups := make([]competios.LineupSnapshot, 0, len(contest.Slots))
	for _, slot := range contest.Slots {
		lineups = append(lineups, competios.LineupSnapshot{EntryID: slot.EntryID, Members: append([]competios.RosterMember(nil), rosters[slot.EntryID]...)})
	}
	if _, err := service.LockLineups(ctx, competitionID, "lineups-"+string(contestID), contestID, lineups, now); err != nil {
		t.Fatalf("lock lineups %s: %v", contestID, err)
	}
}

func findContestByID(t *testing.T, competition *competios.Competition, contestID competios.ContestID) *competios.Contest {
	t.Helper()
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			if competition.Stages[stageIndex].Contests[contestIndex].ID == contestID {
				return &competition.Stages[stageIndex].Contests[contestIndex]
			}
		}
	}
	t.Fatalf("contest %s not found", contestID)
	return nil
}

// TestRosterCorrectionRefusesAStartedContestAndLeavesOtherLineupsUntouched is
// the Task 13 floor: an organiser fixing a wrong result must not be able to
// rewrite a bracket whose contest has already started. It builds a 4-entry
// knockout so one first-round contest can be started while its sibling
// carries real, locked lineups of its own — proving a refused correction
// leaves the ENTIRE competition, not just the touched entry, byte-identical.
func TestRosterCorrectionRefusesAStartedContestAndLeavesOtherLineupsUntouched(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := serviceTestNow
	repository := memoryrepo.New()
	service, err := competios.NewService(repository, serviceEnrollment{}, fakeTeamAuthority{}, serviceAdjudication{}, serviceRulesets{}, serviceScheduling{}, &serviceProvider{})
	if err != nil {
		t.Fatal(err)
	}
	_, competition, err := service.CreateCompetition(ctx, "create-roster-correction", competios.NewCompetitionInput{
		ID: "roster-correction-cup", Name: "Roster Correction Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format:          competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2},
		RosterPolicy:    competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4},
		ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	rosters := map[competios.EntryID][]competios.RosterMember{
		"entry-party": {{UserID: "creator"}, {UserID: "champion"}},
		"entry-b":     {{UserID: "user-b"}},
		"entry-c":     {{UserID: "user-c"}},
		"entry-d":     {{UserID: "user-d"}},
	}
	for entryID, members := range rosters {
		entry := competios.Entry{ID: entryID, ParticipantID: competios.ParticipantID(entryID), Kind: competios.ParticipantKindTeam,
			Roster:     append([]competios.RosterMember(nil), members...),
			Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: string(entryID), AcceptedAt: now}}
		if _, err := service.Enroll(ctx, competition.ID, "enrol-"+string(entryID), entry, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-party", "entry-b", "entry-c", "entry-d"}, ActorUserID: "organiser",
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	locked, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(locked.Stages) == 0 || len(locked.Stages[0].Contests) != 2 {
		t.Fatalf("expected a 4-entry knockout to seed two first-round contests, got %+v", locked.Stages)
	}
	var partyContestID, otherContestID competios.ContestID
	for _, contest := range locked.Stages[0].Contests {
		if contestHasSlotFor(contest, "entry-party") {
			partyContestID = contest.ID
		} else {
			otherContestID = contest.ID
		}
	}
	if partyContestID == "" || otherContestID == "" {
		t.Fatalf("could not locate party/other contests: %+v", locked.Stages[0].Contests)
	}
	// Both contests get real, locked lineups: this is what proves a refused
	// correction leaves an unrelated, fully-prepared contest untouched, not
	// merely an empty one.
	lockLineupsForContest(t, service, competition.ID, partyContestID, rosters, now)
	lockLineupsForContest(t, service, competition.ID, otherContestID, rosters, now)

	afterLineups, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	partyContest := findContestByID(t, afterLineups, partyContestID)
	placements := []competios.Placement{
		{EntryID: partyContest.Slots[0].EntryID, Rank: 1, Status: competios.PlacementStatusFinished},
		{EntryID: partyContest.Slots[1].EntryID, Rank: 2, Status: competios.PlacementStatusFinished},
	}
	// RecordOrganiserResultAtVersion (rather than the unfenced
	// RecordOrganiserResult) exercises the same version fence family Task 2
	// covers elsewhere: the organiser's desk snapshot version must still match
	// when the result lands.
	if _, err := service.RecordOrganiserResultAtVersion(ctx, competition.ID, "record-party-contest", afterLineups.Version, competios.OrganiserContestResult{
		ID: "result-party-contest", ContestID: partyContestID, ActorUserID: "organiser", Placements: placements, RecordedAt: now,
	}, now); err != nil {
		t.Fatal(err)
	}

	// Bind a qualification relation into entry-party's roster: this is the
	// party the correction below will try, and fail, to change.
	qualification := competiostest.QualificationFixture("roster-correction-original")
	qualification.TargetCompetitionID = competition.ID
	qualification.RelationID = "roster-correction-original-relation"
	qualService, qualRepository, _, _, _, _ := qualificationService(t)
	if _, err := qualService.AssignQualifiedChampion(ctx, qualification, now); err != nil {
		t.Fatal(err)
	}
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}
	oldRoster, err := competios.NewEventRosterSnapshot("roster-correction-old-roster", competition.ID, "entry-party", "bracket-slot", policy,
		[]competios.EventRosterMember{
			{UserID: qualification.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: qualification.CreatorProgrammeRecordID},
			{UserID: qualification.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: qualification.RelationID},
		}, now)
	if err != nil {
		t.Fatal(err)
	}
	oldRoster.EntryID = "entry-party"
	if _, err := qualRepository.UpdateQualificationState(ctx, competition.ID, func(state *competios.QualificationState) error {
		return state.EventRosters.Lock(oldRoster)
	}); err != nil {
		t.Fatal(err)
	}
	state, err := qualRepository.GetQualificationState(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}

	correction := qualification
	correction.CommandID = "roster-correction-attempt"
	correction.RelationID = "roster-correction-replacement-relation"
	correction.ChampionUserID = "replacement-champion"
	correction.SupersedesID = qualification.RelationID
	correction.CorrectionReason = "attempted after the party's contest started"
	replacement, err := competios.NewEventRosterSnapshot("roster-correction-replacement", competition.ID, "entry-party", oldRoster.SlotID, policy,
		[]competios.EventRosterMember{
			{UserID: correction.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: correction.CreatorProgrammeRecordID},
			{UserID: correction.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: correction.RelationID},
		}, oldRoster.LockedAt)
	if err != nil {
		t.Fatal(err)
	}
	replacement.EntryID = "entry-party"

	before, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	command := competios.QualifiedEventRosterCorrectionCommand{
		CommandID: correction.CommandID, ExpectedCompetitionVersion: before.Version, Qualification: correction,
		SupersededRosterID: oldRoster.ID, ReplacementRoster: replacement, EntryID: "entry-party",
	}
	if _, err := competios.ApplyQualifiedEventRosterCorrection(before, state, command, now.Add(time.Hour)); !errors.Is(err, competios.ErrQualificationRosterCorrectionRequiresAdjudication) {
		t.Fatalf("correction on a started contest = %v, want ErrQualificationRosterCorrectionRequiresAdjudication", err)
	}
	afterJSON, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeJSON) != string(afterJSON) {
		t.Fatalf("a refused correction mutated the competition, including the untouched contest's lineups:\nbefore=%s\nafter=%s", beforeJSON, afterJSON)
	}
	otherContest := findContestByID(t, before, otherContestID)
	if len(otherContest.Lineups) != 2 {
		t.Fatalf("the untouched contest's locked lineups went missing: %+v", otherContest.Lineups)
	}
}

func contestHasSlotFor(contest competios.Contest, entryID competios.EntryID) bool {
	for _, slot := range contest.Slots {
		if slot.EntryID == entryID {
			return true
		}
	}
	return false
}

// TestAdjudicationIDMustBeUniqueAcrossTheWholeCompetition covers
// adjudicationIDExists: a duplicate ID reused on an unrelated contest must be
// refused just as surely as a duplicate within the same contest, because two
// independent adjudication decisions sharing one ID would corrupt any lookup
// by that ID (audit trail, outbox, replay).
func TestAdjudicationIDMustBeUniqueAcrossTheWholeCompetition(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := serviceTestNow
	service := newService(t, &serviceProvider{})
	_, competition, err := service.CreateCompetition(ctx, "create-duplicate-adjudication", competios.NewCompetitionInput{
		ID: "duplicate-adjudication-cup", Name: "Duplicate Adjudication Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 2}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"one", "two", "three", "four"} {
		if _, err := service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{
			ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: now},
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"one", "two", "three", "four"}, ActorUserID: "organiser",
	}, now); err != nil {
		t.Fatal(err)
	}
	locked, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(locked.Stages) == 0 || len(locked.Stages[0].Contests) != 2 {
		t.Fatalf("expected two first-round contests, got %+v", locked.Stages)
	}
	first, second := locked.Stages[0].Contests[0], locked.Stages[0].Contests[1]

	if _, err := service.AdjudicateContest(ctx, competition.ID, "void-first", competios.AdjudicationInput{
		ID: "shared-adjudication", ContestID: first.ID, Action: competios.AdjudicationActionVoid,
		ActorUserID: "organiser", Reason: "administrative void", ExpectedRevision: first.Revision,
	}, now); err != nil {
		t.Fatal(err)
	}

	// Reusing the same adjudication ID on an unrelated contest must be refused,
	// not merely a duplicate within the same contest.
	if _, err := service.AdjudicateContest(ctx, competition.ID, "void-second-duplicate", competios.AdjudicationInput{
		ID: "shared-adjudication", ContestID: second.ID, Action: competios.AdjudicationActionVoid,
		ActorUserID: "organiser", Reason: "duplicate id on an unrelated contest", ExpectedRevision: second.Revision,
	}, now); !errors.Is(err, competios.ErrInvalidAdjudication) {
		t.Fatalf("duplicate adjudication id across contests = %v, want ErrInvalidAdjudication", err)
	}

	// A positive control proves the refusal above was specifically about the
	// reused ID, not some other property of the second contest.
	if _, err := service.AdjudicateContest(ctx, competition.ID, "void-second-unique", competios.AdjudicationInput{
		ID: "second-adjudication", ContestID: second.ID, Action: competios.AdjudicationActionVoid,
		ActorUserID: "organiser", Reason: "administrative void", ExpectedRevision: second.Revision,
	}, now); err != nil {
		t.Fatalf("unique adjudication id on the second contest = %v, want nil", err)
	}
}

// TestForfeitMustMatchTheRecordedPostLockWithdrawal covers
// forfeitMatchesPostLockWithdrawal: a forfeit naming an entry other than the
// one that actually withdrew post-lock must be refused. Left unchecked, an
// organiser (or a bug) could resolve one entry's withdrawal by forfeiting a
// different, uninvolved entry.
func TestForfeitMustMatchTheRecordedPostLockWithdrawal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := serviceTestNow
	service := newService(t, &serviceProvider{})
	_, competition, err := service.CreateCompetition(ctx, "create-forfeit-mismatch", competios.NewCompetitionInput{
		ID: "forfeit-mismatch-cup", Name: "Forfeit Mismatch Cup", OwnerSpaceID: "owner", GameID: "chess-raiders", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, ExecutionPolicy: serviceTestParticipantScheduledPolicy, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []competios.EntryID{"entry-1", "entry-2"} {
		if _, err := service.Enroll(ctx, competition.ID, "enrol-"+string(id), competios.Entry{
			ID: id, ParticipantID: competios.ParticipantID(id), Kind: competios.ParticipantKindPerson,
			Acceptance: competios.EntryAcceptance{ActorUserID: string(id), ActorRole: "self", EvidenceID: string(id), AcceptedAt: now},
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.LockEnrollment(ctx, competition.ID, "lock", competios.SeedInput{
		Policy: competios.SeedPolicyAdmin, AdminOrder: []competios.EntryID{"entry-1", "entry-2"}, ActorUserID: "organiser",
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Withdraw(ctx, competition.ID, "withdraw-entry-1", "entry-1", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	withdrawn, err := service.GetCompetition(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	contest := withdrawn.Stages[0].Contests[0]
	if contest.Status != competios.ContestStatusAwaitingAdjudication {
		t.Fatalf("post-lock withdrawal did not put the contest into ContestStatusAwaitingAdjudication: %+v", contest)
	}

	// entry-2 never withdrew: forfeiting it does not resolve entry-1's recorded
	// withdrawal and must be refused.
	if _, err := service.AdjudicateContest(ctx, competition.ID, "forfeit-wrong-entry", competios.AdjudicationInput{
		ID: "forfeit-wrong-entry", ContestID: contest.ID, Action: competios.AdjudicationActionForfeit,
		ActorUserID: "organiser", Reason: "wrong entry forfeited", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-2",
	}, now.Add(2*time.Minute)); !errors.Is(err, competios.ErrInvalidAdjudication) {
		t.Fatalf("forfeit against the entry that did not withdraw = %v, want ErrInvalidAdjudication", err)
	}

	// The matching forfeit (entry-1, the entry that actually withdrew) is what
	// the fixture exists to prove is still reachable.
	forfeited, err := service.AdjudicateContest(ctx, competition.ID, "forfeit-correct-entry", competios.AdjudicationInput{
		ID: "forfeit-correct-entry", ContestID: contest.ID, Action: competios.AdjudicationActionForfeit,
		ActorUserID: "organiser", Reason: "resolves entry-1's post-lock withdrawal", ExpectedRevision: contest.Revision, ForfeitedEntryID: "entry-1",
	}, now.Add(3*time.Minute))
	if err != nil || forfeited.ContestStatus != competios.ContestStatusCompleted {
		t.Fatalf("matching forfeit = %+v, %v", forfeited, err)
	}
}
