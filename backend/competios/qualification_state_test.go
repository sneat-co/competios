package competios

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/internal/faulttest"
)

// qualifiedParty is a team that a creator and their qualified champion form,
// entered into a Competition by one lock command.
type qualifiedParty struct {
	competition *Competition
	state       *QualificationState
	lock        EventRosterLockCommand
}

func assignChampion(record, champion string) QualificationCommand {
	return QualificationCommand{
		CommandID: "assign-" + record, RelationID: QualificationRelationID("relation-" + record), TargetCompetitionID: "cup-1",
		CreatorProgrammeRecordID: CreatorProgrammeRecordID(record), CreatorUserID: "creator-" + record, ChampionUserID: champion,
		Evidence:    QualificationEvidence{Kind: QualificationSourceExternalManual, ExternalEvidenceID: "evidence", ManualReason: "seen"},
		RuleVersion: "v1", ActorUserID: "organiser", AuthorityEvidenceID: "authority",
	}
}

func partyMembers(command QualificationCommand) []EventRosterMember {
	return []EventRosterMember{ // not in the order in which they are stored
		{UserID: command.CreatorUserID, Role: EventRosterRoleCreator, CreatorProgrammeRecordID: command.CreatorProgrammeRecordID},
		{UserID: command.ChampionUserID, Role: EventRosterRoleCommunityChampion, QualificationRelationID: command.RelationID},
	}
}

func partyLock(command QualificationCommand, index int) EventRosterLockCommand {
	record := string(command.CreatorProgrammeRecordID)
	entry := testEntry(index, ParticipantKindTeam)
	entry.Roster = []RosterMember{{UserID: command.CreatorUserID}, {UserID: command.ChampionUserID}}
	return EventRosterLockCommand{
		CommandID: "lock-" + record, Entry: entry,
		Roster: EventRosterSnapshot{
			ID: EventRosterID("roster-" + record), TargetCompetitionID: "cup-1", ParticipantID: entry.ParticipantID, SlotID: "slot-" + record,
			Members: partyMembers(command), LockedAt: testNow,
			Policy: EventRosterPolicy{Roles: []EventRosterRolePolicy{{Role: EventRosterRoleCreator, ExactCount: 1}, {Role: EventRosterRoleCommunityChampion, ExactCount: 1}}},
		},
	}
}

func newQualifiedParty(t *testing.T) *qualifiedParty {
	t.Helper()
	party := &qualifiedParty{
		competition: newTestCompetition(t, ParticipantKindTeam, knockout),
		state:       &QualificationState{TargetCompetitionID: "cup-1"},
	}
	party.assign(t, assignChampion("a", "champion"))
	party.lock = partyLock(assignChampion("a", "champion"), 1)
	if _, err := LockQualifiedEventRoster(party.competition, &party.state.EventRosters, party.lock); err != nil {
		t.Fatal(err)
	}
	party.validate(t)
	return party
}

func (party *qualifiedParty) assign(t *testing.T, command QualificationCommand) {
	t.Helper()
	if _, err := party.state.appendRelation(command, testNow); err != nil {
		t.Fatal(err)
	}
}

func (party *qualifiedParty) validate(t *testing.T) {
	t.Helper()
	if err := errors.Join(party.competition.Validate(), party.state.Validate()); err != nil {
		t.Fatal(err)
	}
}

// correction replaces the champion of the party before play.
func (party *qualifiedParty) correction() QualifiedEventRosterCorrectionCommand {
	qualification := assignChampion("a", "new-champion")
	qualification.CommandID, qualification.RelationID = "correct", "relation-a2"
	qualification.SupersedesID, qualification.CorrectionReason = "relation-a", "injury"
	roster := party.lock.Roster
	roster.ID, roster.EntryID, roster.Members = "roster-a2", party.lock.Entry.ID, partyMembers(qualification)
	return QualifiedEventRosterCorrectionCommand{
		CommandID: "correct", ExpectedCompetitionVersion: party.competition.Version, Qualification: qualification,
		SupersededRosterID: "roster-a", ReplacementRoster: roster, EntryID: party.lock.Entry.ID,
	}
}

func (party *qualifiedParty) correct(command QualifiedEventRosterCorrectionCommand) (QualifiedEventRosterCorrectionOutcome, error) {
	return ApplyQualifiedEventRosterCorrection(party.competition, party.state, command, testNow.Add(time.Minute))
}

func TestRosterCommandsReplayWhateverTheOrderOfTheirMembers(t *testing.T) {
	t.Parallel()
	party := newQualifiedParty(t)
	if outcome, err := LockQualifiedEventRoster(party.competition, &party.state.EventRosters, party.lock); err != nil || !outcome.Replayed {
		t.Errorf("a retry of the lock = %+v, %v, want a replay", outcome, err)
	}
	command := party.correction()
	first, err := party.correct(command)
	if err != nil {
		t.Fatal(err)
	}
	party.validate(t)
	slices.Reverse(command.ReplacementRoster.Members)
	again, err := party.correct(command)
	if err != nil || !again.Replayed || again.Relation != first.Relation || !eventRosterSnapshotsEqual(again.Roster, first.Roster) {
		t.Errorf("a retry of the correction = %+v, %v, want %+v replayed", again, err, first)
	}
	if got, want := party.competition.Entries[0].Roster, []RosterMember{{UserID: "new-champion"}, {UserID: "creator-a"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("entry roster = %+v, want %+v", got, want)
	}
	if party.state.EventRosters.EffectiveSnapshot("roster-a") != nil || party.state.EventRosters.Snapshot("roster-a") == nil || party.state.EventRosters.Snapshot("other") != nil {
		t.Error("the replaced roster must stay in the history only")
	}
}

func TestRosterLocksAreRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(*qualifiedParty, *EventRosterLockCommand)
		want   error
	}{
		"without a command":           {func(_ *qualifiedParty, command *EventRosterLockCommand) { command.CommandID = "" }, ErrInvalidEventRoster},
		"for another entry":           {func(_ *qualifiedParty, command *EventRosterLockCommand) { command.Roster.EntryID = "other" }, ErrInvalidEventRoster},
		"another roster under its ID": {func(_ *qualifiedParty, command *EventRosterLockCommand) { command.Roster.ID = "roster-a" }, ErrEventRosterAlreadyLocked},
		"in a slot that is taken":     {func(_ *qualifiedParty, command *EventRosterLockCommand) { command.Roster.SlotID = "slot-a" }, ErrEventRosterAlreadyLocked},
		"from an earlier version":     {func(_ *qualifiedParty, command *EventRosterLockCommand) { command.ExpectedCompetitionVersion = 99 }, ErrCompetitionStaleVersion},
		"beside a damaged earlier one": {func(party *qualifiedParty, _ *EventRosterLockCommand) {
			party.state.EventRosters.Snapshots[0].SlotID = ""
		}, ErrInvalidEventRoster},
	} {
		party := newQualifiedParty(t)
		command := partyLock(assignChampion("b", "second-champion"), 2)
		test.change(party, &command)
		if outcome, err := LockQualifiedEventRoster(party.competition, &party.state.EventRosters, command); !errors.Is(err, test.want) || outcome != (EnrollOutcome{}) {
			t.Errorf("lock %s = %+v, %v, want %v", name, outcome, err, test.want)
		}
		if len(party.competition.Entries) != 1 || len(party.state.EventRosters.Snapshots) != 1 {
			t.Errorf("lock %s has changed the Competition or the rosters", name)
		}
	}
}

func TestRosterBookRefuses(t *testing.T) {
	t.Parallel()
	party := newQualifiedParty(t)
	if _, err := party.correct(party.correction()); err != nil {
		t.Fatal(err)
	}
	book := party.state.EventRosters
	replacement := cloneEventRosterSnapshot(book.Snapshots[1])
	other := partyLock(assignChampion("b", "second-champion"), 2).Roster

	if err := (&EventRosterBook{}).Lock(EventRosterSnapshot{}); !errors.Is(err, ErrInvalidEventRoster) {
		t.Errorf("lock of an empty roster = %v", err)
	}
	locked := EventRosterBook{Snapshots: slices.Clone(book.Snapshots)}
	if err := locked.Lock(replacement); !errors.Is(err, ErrEventRosterAlreadyLocked) {
		t.Errorf("lock of a known roster = %v", err)
	}
	// The replaced champion is free to join another party.
	other.Members = partyMembers(assignChampion("b", "champion"))
	if err := locked.Lock(other); err != nil || len(locked.Snapshots) != 3 {
		t.Errorf("lock of the replaced champion = %v", err)
	}
	for name, test := range map[string]struct {
		change func(*EventRosterSnapshot)
		want   error
	}{
		"nothing":                {func(roster *EventRosterSnapshot) { *roster = roster.withoutCorrection() }, ErrInvalidEventRoster},
		"without a reason":       {func(roster *EventRosterSnapshot) { roster.CorrectionReason = "" }, ErrInvalidEventRoster},
		"an unknown roster":      {func(roster *EventRosterSnapshot) { roster.SupersedesID = "other" }, ErrInvalidEventRoster},
		"a roster already known": {func(roster *EventRosterSnapshot) { roster.ID, roster.SupersedesID = "roster-a", "roster-a2" }, ErrEventRosterAlreadyLocked},
		"a roster in other roles": {func(roster *EventRosterSnapshot) {
			roster.Members[0].Role = "guest"
			roster.Policy.Roles = []EventRosterRolePolicy{{Role: "guest", ExactCount: 1}, {Role: EventRosterRoleCreator, ExactCount: 1}}
		}, ErrInvalidEventRoster},
	} {
		attempt := cloneEventRosterSnapshot(replacement)
		attempt.ID, attempt.SupersedesID = "roster-a3", "roster-a2"
		test.change(&attempt)
		candidate := EventRosterBook{Snapshots: slices.Clone(book.Snapshots)}
		if err := candidate.Supersede(attempt); !errors.Is(err, test.want) || len(candidate.Snapshots) != 2 {
			t.Errorf("replace %s = %v with %d rosters, want %v", name, err, len(candidate.Snapshots), test.want)
		}
	}

	stored := func(changes ...func(*EventRosterSnapshot)) []EventRosterSnapshot {
		snapshots := []EventRosterSnapshot{cloneEventRosterSnapshot(book.Snapshots[0]), cloneEventRosterSnapshot(book.Snapshots[1]), cloneEventRosterSnapshot(other)}
		snapshots[2].Members = partyMembers(assignChampion("b", "second-champion"))
		for index, change := range changes {
			if change != nil {
				change(&snapshots[index])
			}
		}
		return snapshots
	}
	if err := (EventRosterBook{Snapshots: stored()}).Validate("cup-1"); err != nil {
		t.Fatal(err)
	}
	correctionOf := func(id EventRosterID) func(*EventRosterSnapshot) {
		return func(roster *EventRosterSnapshot) {
			roster.SupersedesID, roster.CorrectionReason, roster.CorrectionCommandID = id, "reason", "command"
			roster.CorrectionActorID, roster.AuthorityEvidenceID, roster.CorrectedAt = "actor", "authority", testNow
		}
	}
	for name, snapshots := range map[string][]EventRosterSnapshot{
		"same ID":                     stored(nil, nil, func(roster *EventRosterSnapshot) { roster.ID = "roster-a" }),
		"unknown predecessor":         stored(nil, nil, correctionOf("other")),
		"reason without a correction": stored(nil, nil, func(roster *EventRosterSnapshot) { roster.CorrectionReason = "reason" }),
		"replaced twice": stored(nil, nil, func(roster *EventRosterSnapshot) {
			*roster = cloneEventRosterSnapshot(replacement)
			roster.ID = "roster-a3"
		}),
		"replace each other": stored(func(roster *EventRosterSnapshot) {
			roster.EntryID = replacement.EntryID
			correctionOf("roster-a2")(roster)
		}),
		"same participant": stored(nil, nil, func(roster *EventRosterSnapshot) { roster.ParticipantID = replacement.ParticipantID }),
		"same slot":        stored(nil, nil, func(roster *EventRosterSnapshot) { roster.SlotID = replacement.SlotID }),
		"same person":      stored(nil, nil, func(roster *EventRosterSnapshot) { roster.Members[1].UserID = "new-champion" }),
	} {
		if err := (EventRosterBook{Snapshots: snapshots}).Validate("cup-1"); !errors.Is(err, ErrInvalidEventRoster) {
			t.Errorf("rosters with the %s: %v, want ErrInvalidEventRoster", name, err)
		}
	}
}

func TestRosterPolicies(t *testing.T) {
	t.Parallel()
	player := EventRosterRolePolicy{Role: "player", ExactCount: 1}
	for name, roles := range map[string][]EventRosterRolePolicy{
		"no roles": nil, "a role without a name": {{ExactCount: 1}}, "a role for nobody": {{Role: "player"}}, "a role twice": {player, player},
	} {
		if err := (EventRosterPolicy{Roles: roles}).Validate(); !errors.Is(err, ErrInvalidEventRoster) {
			t.Errorf("%s: %v, want ErrInvalidEventRoster", name, err)
		}
	}
	policy := EventRosterPolicy{Roles: []EventRosterRolePolicy{player}}
	for name, members := range map[string][]EventRosterMember{
		"nobody": nil, "a member without a role": {{UserID: "user"}}, "a member of another role": {{UserID: "user", Role: "player"}, {UserID: "guest", Role: "guest"}},
	} {
		if roster, err := NewEventRosterSnapshot("roster", "cup-1", "team", "slot", policy, members, testNow); !errors.Is(err, ErrInvalidEventRoster) || !reflect.DeepEqual(roster, EventRosterSnapshot{}) {
			t.Errorf("%s: %+v, %v, want ErrInvalidEventRoster", name, roster, err)
		}
	}
	if eventRosterPoliciesEqual(policy, EventRosterPolicy{}) {
		t.Error("a policy equals one without roles")
	}
}

func TestRosterCorrectionsAreRefused(t *testing.T) {
	t.Parallel()
	type command = QualifiedEventRosterCorrectionCommand
	for _, test := range []struct {
		name    string
		prepare func(*testing.T, *qualifiedParty)
		change  func(*command)
		want    error
	}{
		{"two commands in one", nil, func(c *command) { c.Qualification.CommandID = "other" }, ErrInvalidQualification},
		{"payload that cannot be stored", nil, func(c *command) { c.ReplacementRoster.LockedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) }, ErrInvalidCommand},
		{"earlier version", nil, func(c *command) { c.ExpectedCompetitionVersion++ }, ErrCompetitionStaleVersion},
		{"another slot", nil, func(c *command) { c.ReplacementRoster.SlotID = "other" }, ErrInvalidEventRoster},
		{"withdrawn entry", func(_ *testing.T, party *qualifiedParty) { party.competition.Entries[0].WithdrawnAt = testNow }, nil, ErrEntryNotFound},
		{"another creator", nil, func(c *command) { c.Qualification.CreatorUserID = "other" }, ErrInvalidQualification},
		{"nobody new", nil, func(c *command) {
			c.Qualification.ChampionUserID, c.ReplacementRoster.Members[1].UserID = "champion", "champion"
		}, ErrInvalidQualification},
		{"another creator in the roster", nil, func(c *command) { c.ReplacementRoster.Members[0].UserID = "other" }, ErrInvalidQualification},
		{"champion of another creator", func(t *testing.T, party *qualifiedParty) { party.assign(t, assignChampion("b", "new-champion")) }, nil, ErrDuplicateChampion},
		{"known roster", nil, func(c *command) { c.ReplacementRoster.ID = "roster-a" }, ErrEventRosterAlreadyLocked},
		{"without evidence", nil, func(c *command) { c.Qualification.Evidence = QualificationEvidence{} }, ErrInvalidQualification},
		{"command of the ledger alone", func(_ *testing.T, party *qualifiedParty) {
			party.state.Receipts["correct"] = party.state.Receipts["assign-a"]
		}, nil, ErrCommandConflict},
		{"started contest", func(t *testing.T, party *qualifiedParty) { party.play(t).StartedAt = testNow }, nil, ErrQualificationRosterCorrectionRequiresAdjudication},
		{"launched contest", func(t *testing.T, party *qualifiedParty) {
			prepareContestForLaunch(t, party.competition, party.play(t))
		}, nil, ErrQualificationRosterCorrectionRequiresAdjudication},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			party := newQualifiedParty(t)
			if test.prepare != nil {
				test.prepare(t, party)
			}
			command := party.correction()
			if test.change != nil {
				test.change(&command)
			}
			relations, receipts := len(party.state.Relations), len(party.competition.ProcessedCommands)
			if outcome, err := party.correct(command); !errors.Is(err, test.want) || !reflect.DeepEqual(outcome, QualifiedEventRosterCorrectionOutcome{}) {
				t.Errorf("correction = %+v, %v, want %v", outcome, err, test.want)
			}
			if len(party.state.Relations) != relations || len(party.competition.ProcessedCommands) != receipts {
				t.Error("a refused correction has a receipt or a relation")
			}
		})
	}
}

// play locks the Competition with a second team and returns its only contest.
func (party *qualifiedParty) play(t *testing.T) *Contest {
	t.Helper()
	if _, err := party.competition.enroll("enroll-2", testEntry(2, ParticipantKindTeam), testNow); err != nil {
		t.Fatal(err)
	}
	lockWithAdminOrder(t, party.competition)
	return contestAt(party.competition, 0, 0)
}

func TestRosterCorrectionReplacesALockedLineup(t *testing.T) {
	t.Parallel()
	party := newQualifiedParty(t)
	contest := party.play(t)
	contest.Lineups = []LineupSnapshot{
		{EntryID: party.lock.Entry.ID, Members: []RosterMember{{UserID: "champion"}}, LockedAt: testNow},
		{EntryID: "entry-2", Members: []RosterMember{{UserID: "member"}}, LockedAt: testNow},
	}
	// A bye bracket can hold contests without the corrected entry.
	party.competition.Stages[0].Contests = append(party.competition.Stages[0].Contests, Contest{ID: "elsewhere", StartedAt: testNow})
	contest, revision := contestAt(party.competition, 0, 0), contestAt(party.competition, 0, 0).Revision
	if _, err := party.correct(party.correction()); err != nil {
		t.Fatal(err)
	}
	if want := []RosterMember{{UserID: "new-champion"}, {UserID: "creator-a"}}; !reflect.DeepEqual(contest.Lineups[0].Members, want) || contest.Revision != revision+1 {
		t.Errorf("lineup = %+v at revision %d, want %+v at %d", contest.Lineups[0].Members, contest.Revision, want, revision+1)
	}
	if contest.Lineups[1].Members[0].UserID != "member" {
		t.Error("the lineup of the opponent changed")
	}
}

func TestRosterCorrectionNeedsBothReceipts(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*qualifiedParty){
		"ledger":      func(party *qualifiedParty) { delete(party.state.Receipts, "correct") },
		"Competition": func(party *qualifiedParty) { delete(party.competition.ProcessedCommands, "correct") },
		"readable ledger": func(party *qualifiedParty) {
			receipt := party.state.Receipts["correct"]
			receipt.Outcome = []byte("[]")
			party.state.Receipts["correct"] = receipt
		},
	} {
		party := newQualifiedParty(t)
		command := party.correction()
		if _, err := party.correct(command); err != nil {
			t.Fatal(err)
		}
		change(party)
		if outcome, err := party.correct(command); !errors.Is(err, ErrInvalidQualification) || outcome.Replayed {
			t.Errorf("without a receipt in the %s: %+v, %v, want ErrInvalidQualification", name, outcome, err)
		}
	}
}

func TestQualificationStateRefusesContradictions(t *testing.T) {
	t.Parallel()
	changeReceipt := func(state *QualificationState, id string, change func(*QualificationCommandReceipt)) {
		receipt := state.Receipts[id]
		change(&receipt)
		state.Receipts[id] = receipt
	}
	for name, change := range map[string]func(*QualificationState){
		"no target":               func(state *QualificationState) { state.TargetCompetitionID = "" },
		"relation without a rule": func(state *QualificationState) { state.Relations[0].RuleVersion = "" },
		"relation twice":          func(state *QualificationState) { state.Relations[1] = state.Relations[0] },
		"too many relations": func(state *QualificationState) {
			state.Relations = make([]QualificationRelation, MaxQualificationRelations+1)
		},
		"undelivered unknown fact": func(state *QualificationState) { state.Outbox[0].Relation.ID = "other" },
		"correction undone": func(state *QualificationState) {
			state.Relations[1].SupersedesID, state.Relations[1].CorrectionReason = "", ""
		},
		"fact without a receipt": func(state *QualificationState) { delete(state.Receipts, "assign-a") },
		"receipt without a name": func(state *QualificationState) {
			state.Receipts[""] = state.Receipts["assign-a"]
			delete(state.Receipts, "assign-a")
		},
		"receipt of another kind": func(state *QualificationState) {
			changeReceipt(state, "assign-a", func(receipt *QualificationCommandReceipt) { receipt.Action = "other" })
		},
		"receipt that is not JSON": func(state *QualificationState) {
			changeReceipt(state, "assign-a", func(receipt *QualificationCommandReceipt) { receipt.Payload = nil })
		},
		"correction of another payload": func(state *QualificationState) {
			changeReceipt(state, "correct", func(receipt *QualificationCommandReceipt) { receipt.PayloadHash = "other" })
		},
		"damaged roster": func(state *QualificationState) { state.EventRosters.Snapshots[1].SlotID = "" },
		"champion by another one": func(state *QualificationState) {
			state.EventRosters.Snapshots[0].Members[0].QualificationRelationID = "relation-a2"
		},
		"party of replaced champion": func(state *QualificationState) {
			state.EventRosters.Snapshots = state.EventRosters.Snapshots[:1]
		},
	} {
		party := newQualifiedParty(t)
		if _, err := party.correct(party.correction()); err != nil {
			t.Fatal(err)
		}
		party.validate(t)
		change(party.state)
		if err := party.state.Validate(); !errors.Is(err, ErrInvalidQualification) {
			t.Errorf("%s: %v, want ErrInvalidQualification", name, err)
		}
	}

	twins := newQualifiedParty(t).state
	roster := &twins.EventRosters.Snapshots[0]
	roster.Members = append(roster.Members, EventRosterMember{UserID: "twin", Role: "twin", CreatorProgrammeRecordID: "a"})
	roster.Policy.Roles = append(roster.Policy.Roles, EventRosterRolePolicy{Role: "twin", ExactCount: 1})
	if err := twins.Validate(); !errors.Is(err, ErrInvalidQualification) {
		t.Errorf("two creators for one record: %v, want ErrInvalidQualification", err)
	}

	// A valid ledger must also fit into one document.
	large := &QualificationState{TargetCompetitionID: "cup-1"}
	command := assignChampion("a", "champion")
	command.RuleVersion = strings.Repeat("v", maxQualificationStateBytes/4)
	if _, err := large.appendRelation(command, testNow); err != nil {
		t.Fatal(err)
	}
	if err := large.Validate(); !errors.Is(err, ErrInvalidQualification) {
		t.Errorf("oversized ledger: %v, want ErrInvalidQualification", err)
	}
	if clone, err := CloneQualificationState(nil); clone != nil || !errors.Is(err, ErrInvalidQualification) {
		t.Errorf("clone of no ledger = %v, %v", clone, err)
	}
}

func TestQualificationEvidenceNamesOneSource(t *testing.T) {
	t.Parallel()
	for name, evidence := range map[string]QualificationEvidence{
		"no kind": {}, "created without a result": {Kind: QualificationSourceCreated, SourceCompetitionID: "cup-0"},
		"manual with a result": {Kind: QualificationSourceExternalManual, ExternalEvidenceID: "evidence", ManualReason: "seen", SourceResultID: "result"},
	} {
		if err := evidence.Validate(); !errors.Is(err, ErrInvalidQualification) {
			t.Errorf("%s: %v, want ErrInvalidQualification", name, err)
		}
	}
}

func TestQualificationReaders(t *testing.T) {
	t.Parallel()
	state := &QualificationState{TargetCompetitionID: "cup-1"}
	for index, record := range []string{"late", "early", "manual"} {
		command := assignChampion(record, "champion-"+record)
		if record != "manual" {
			command.Evidence = QualificationEvidence{Kind: QualificationSourceCreated, SourceCompetitionID: "cup-0", SourceResultID: "result", SourceResultRevision: 1}
		}
		if _, err := state.appendRelation(command, testNow.Add(-time.Duration(index)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	from := state.QualifiedFrom("cup-0")
	if len(from) != 2 || from[0].ID != "relation-early" || from[1].ID != "relation-late" {
		t.Errorf("qualified from cup-0 = %+v, want the early and the late relation", from)
	}
	to := state.QualifiesTo()
	if !reflect.DeepEqual(to, state.Relations) {
		t.Errorf("qualifies to = %+v", to)
	}
	to[0].ID = "changed"
	if effective := state.EffectiveRelationForCreator("late"); effective == nil || effective.ID != "relation-late" {
		t.Errorf("effective relation = %+v, want relation-late", effective)
	}
	if state.EffectiveRelationForCreator("") != nil || (*QualificationState)(nil).EffectiveRelationForCreator("late") != nil {
		t.Error("a relation of nobody is in effect")
	}
}

func TestRelationsAreRefused(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*QualificationCommand){
		"without a rule":     func(command *QualificationCommand) { command.RuleVersion = "" },
		"with a known ID":    func(command *QualificationCommand) { command.RelationID = "relation-a" },
		"second for creator": func(command *QualificationCommand) { command.CreatorProgrammeRecordID = "a" },
		"without a reason": func(command *QualificationCommand) {
			command.CreatorProgrammeRecordID, command.SupersedesID = "a", "relation-a"
		},
		"with a reason for nothing": func(command *QualificationCommand) { command.CorrectionReason = "reason" },
	} {
		party := newQualifiedParty(t)
		command := assignChampion("b", "second-champion")
		change(&command)
		if outcome, err := party.state.appendRelation(command, testNow); !errors.Is(err, ErrInvalidQualification) || outcome != (QualificationOutcome{}) || len(party.state.Relations) != 1 {
			t.Errorf("relation %s = %+v, %v with %d relations", name, outcome, err, len(party.state.Relations))
		}
	}
}

func TestRosterProvenance(t *testing.T) {
	t.Parallel()
	party := newQualifiedParty(t)
	for name, change := range map[string]func(*EventRosterSnapshot){
		"valid":                        nil,
		"no roster":                    func(roster *EventRosterSnapshot) { *roster = EventRosterSnapshot{} },
		"creator without a record":     func(roster *EventRosterSnapshot) { roster.Members[0].CreatorProgrammeRecordID = "" },
		"champion without a relation":  func(roster *EventRosterSnapshot) { roster.Members[1].QualificationRelationID = "" },
		"champion of another relation": func(roster *EventRosterSnapshot) { roster.Members[1].QualificationRelationID = "other" },
		"no champion": func(roster *EventRosterSnapshot) {
			roster.Members, roster.Policy.Roles = roster.Members[:1], roster.Policy.Roles[:1]
		},
	} {
		roster := cloneEventRosterSnapshot(party.lock.Roster)
		var want error
		if change != nil {
			change(&roster)
			want = ErrInvalidEventRoster
		}
		if err := validateRosterProvenance(party.state, roster); !errors.Is(err, want) || (err == nil) != (want == nil) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
}

// qualificationPorts implements the ports of the qualification services over
// one state. The script can fail each of their calls.
type qualificationPorts struct {
	*faulttest.Script
	party   *qualifiedParty
	grant   func(*QualificationAuthorityReservation)
	job     func(*QualificationOutboxAuthorityReservation)
	targets []QualificationOutboxTarget
	read    *QualificationState
}

func (p *qualificationPorts) ReserveQualificationAuthority(_ context.Context, authorization QualificationAuthorization) (QualificationAuthorityReservation, error) {
	command := authorization.Command
	grant := QualificationAuthorityReservation{ID: "grant", CommandID: command.CommandID, TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID}
	if p.grant != nil {
		p.grant(&grant)
	}
	return grant, p.Result("ReserveQualificationAuthority", nil)
}

func (p *qualificationPorts) VerifyQualificationEvidence(context.Context, QualificationAuthorityReservation, QualificationCommand) error {
	return p.Result("VerifyQualificationEvidence", nil)
}

func (p *qualificationPorts) MirrorQualification(context.Context, QualificationRelation) error {
	return p.Result("MirrorQualification", nil)
}

func (p *qualificationPorts) HasStartedContest(context.Context, CompetitionID) (bool, error) {
	return false, nil
}

func (p *qualificationPorts) GetQualificationState(context.Context, CompetitionID) (*QualificationState, error) {
	state := p.party.state
	if p.read != nil {
		state = p.read
	}
	clone, err := CloneQualificationState(state)
	return clone, p.Result("GetQualificationState", err)
}

func (p *qualificationPorts) UpdateQualificationState(_ context.Context, _ CompetitionID, update func(*QualificationState) error) (*QualificationState, error) {
	candidate, err := CloneQualificationState(p.party.state)
	if err == nil {
		err = update(candidate)
	}
	if err == nil {
		err = candidate.Validate()
	}
	if err = p.Result("UpdateQualificationState", err); err != nil {
		return nil, err
	}
	p.party.state = candidate
	return candidate, nil
}

func (p *qualificationPorts) ReserveQualificationOutboxRepair(_ context.Context, job QualificationOutboxJob) (QualificationOutboxAuthorityReservation, error) {
	grant := QualificationOutboxAuthorityReservation{ID: "grant", DeploymentID: job.DeploymentID, JobID: job.JobID, Purpose: job.Purpose}
	if p.job != nil {
		p.job(&grant)
	}
	return grant, p.Result("ReserveQualificationOutboxRepair", nil)
}

func (p *qualificationPorts) BackfillLegacyQualificationOutboxIndexes(context.Context, int) error {
	return p.Result("BackfillLegacyQualificationOutboxIndexes", nil)
}

func (p *qualificationPorts) ListPendingQualificationOutboxTargets(context.Context, int) ([]QualificationOutboxTarget, error) {
	return p.targets, p.Result("ListPendingQualificationOutboxTargets", nil)
}

func (p *qualificationPorts) MarkQualificationOutboxDelivered(_ context.Context, _ CompetitionID, id QualificationRelationID, at time.Time) error {
	for index := range p.party.state.Outbox {
		if p.party.state.Outbox[index].Relation.ID == id {
			p.party.state.Outbox[index].DeliveredAt = at
		}
	}
	return p.Result("MarkQualificationOutboxDelivered", nil)
}

// correctingPorts adds the optional capabilities of a repository that stores
// the Competition too.
type correctingPorts struct{ *qualificationPorts }

func (p correctingPorts) CorrectQualifiedEventRoster(_ context.Context, command QualifiedEventRosterCorrectionCommand, now time.Time) (QualifiedEventRosterCorrectionOutcome, error) {
	outcome, err := ApplyQualifiedEventRosterCorrection(p.party.competition, p.party.state, command, now)
	return outcome, p.Result("CorrectQualifiedEventRoster", err)
}

func (p correctingPorts) UpdateQualificationStateWithCompetitionVersionFence(ctx context.Context, id CompetitionID, version int64, update func(*QualificationState) error) (*QualificationState, error) {
	if p.party.competition.Version != version {
		return nil, ErrCompetitionStaleVersion
	}
	return p.UpdateQualificationState(ctx, id, update)
}

func newQualificationPorts(t *testing.T, script *faulttest.Script) (*QualificationService, *qualificationPorts) {
	t.Helper()
	ports := &qualificationPorts{Script: script, party: newQualifiedParty(t)}
	service, err := NewQualificationService(ports, ports, ports, ports, ports)
	if err != nil {
		t.Fatal(err)
	}
	return service, ports
}

func TestQualificationNoticesEveryPortFailure(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		service, ports := newQualificationPorts(t, script)
		_, err := service.AssignQualifiedChampion(context.Background(), assignChampion("b", "second-champion"), testNow)
		if err == nil && ports.party.state.Outbox[1].DeliveredAt.IsZero() {
			t.Error("the mirrored relation is still pending")
		}
		return err
	})
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		service, ports := newQualificationPorts(t, script)
		service.repository = correctingPorts{ports}
		_, err := service.CorrectQualifiedEventRoster(context.Background(), ports.party.correction(), testNow)
		return err
	})
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		_, ports := newQualificationPorts(t, script)
		ports.targets = []QualificationOutboxTarget{{CompetitionID: "cup-1", PendingCount: 1}}
		stats, err := repairOutbox(t, ports, DefaultQualificationOutboxRepairLimits())
		if want := (QualificationOutboxRepairStats{ScannedTargets: 1, Delivered: 1, Pending: 1}); err == nil && stats != want {
			t.Errorf("repair = %+v, want %+v", stats, want)
		}
		return err
	})
}

func outboxRepairJob() QualificationOutboxJob {
	return QualificationOutboxJob{DeploymentID: "deployment", JobID: "job", Purpose: QualificationOutboxRepairPurpose}
}

func repairOutbox(t *testing.T, ports *qualificationPorts, limits QualificationOutboxRepairLimits) (QualificationOutboxRepairStats, error) {
	t.Helper()
	service, err := NewQualificationOutboxRepairService(ports, ports, ports, func() time.Time { return testNow })
	if err != nil {
		t.Fatal(err)
	}
	return service.RepairQualificationOutbox(context.Background(), outboxRepairJob(), limits)
}

func TestQualificationServiceRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if service, err := NewQualificationService(nil, nil, nil, nil, nil); service != nil || !errors.Is(err, ErrPortNotConfigured) {
		t.Errorf("a service without ports = %v, %v", service, err)
	}
	correction := func(command QualificationCommand) QualificationCommand {
		command.SupersedesID, command.CorrectionReason = "relation-a", "injury"
		command.CreatorProgrammeRecordID, command.CreatorUserID = "a", "creator-a"
		return command
	}
	for _, test := range []struct {
		name    string
		prepare func(*testing.T, *QualificationService, *qualificationPorts)
		call    func(*QualificationService, *qualificationPorts) error
		want    error
	}{
		{"assignment without a command", nil, func(service *QualificationService, _ *qualificationPorts) error {
			_, err := service.AssignQualifiedChampion(ctx, QualificationCommand{}, testNow)
			return err
		}, ErrInvalidQualification},
		{"assignment under the authority of another", func(_ *testing.T, _ *QualificationService, ports *qualificationPorts) {
			ports.grant = func(grant *QualificationAuthorityReservation) { grant.ActorUserID = "other" }
		}, nil, ErrInvalidQualification},
		{"correction of a relation that is not in effect", nil, func(service *QualificationService, _ *qualificationPorts) error {
			command := correction(assignChampion("b", "second-champion"))
			command.SupersedesID = "other"
			_, err := service.AssignQualifiedChampion(ctx, command, testNow)
			return err
		}, ErrInvalidQualification},
		{"correction without a fence", nil, func(service *QualificationService, _ *qualificationPorts) error {
			_, err := service.AssignQualifiedChampion(ctx, correction(assignChampion("b", "second-champion")), testNow)
			return err
		}, ErrPortNotConfigured},
		{"assignment at a version without a fence", nil, func(service *QualificationService, _ *qualificationPorts) error {
			command := assignChampion("b", "second-champion")
			command.ExpectedCompetitionVersion = 1
			_, err := service.AssignQualifiedChampion(ctx, command, testNow)
			return err
		}, ErrPortNotConfigured},
		{"assignment after another one of the champion", func(t *testing.T, _ *QualificationService, ports *qualificationPorts) {
			ports.read, _ = CloneQualificationState(ports.party.state)
			ports.party.assign(t, assignChampion("c", "second-champion"))
		}, nil, ErrDuplicateChampion},
		{"assignment that is invalid", nil, func(service *QualificationService, _ *qualificationPorts) error {
			command := assignChampion("b", "second-champion")
			command.RuleVersion = ""
			_, err := service.AssignQualifiedChampion(ctx, command, testNow)
			return err
		}, ErrInvalidQualification},
		{"roster correction without an entry", nil, func(service *QualificationService, ports *qualificationPorts) error {
			command := ports.party.correction()
			command.EntryID = ""
			_, err := service.CorrectQualifiedEventRoster(ctx, command, testNow)
			return err
		}, ErrInvalidQualification},
		{"roster correction in a detached ledger", nil, func(service *QualificationService, ports *qualificationPorts) error {
			_, err := service.CorrectQualifiedEventRoster(ctx, ports.party.correction(), testNow)
			return err
		}, ErrPortNotConfigured},
		{"roster lock without a command", nil, func(service *QualificationService, _ *qualificationPorts) error {
			_, err := service.LockQualifiedEventRoster(ctx, EventRosterLockCommand{}, "organiser")
			return err
		}, ErrInvalidQualification},
		{"roster lock in a detached ledger", nil, func(service *QualificationService, ports *qualificationPorts) error {
			_, err := service.LockQualifiedEventRoster(ctx, ports.party.lock, "organiser")
			return err
		}, ErrPortNotConfigured},
		{"delivery of an unknown relation", nil, func(service *QualificationService, _ *qualificationPorts) error {
			return service.markDelivered(ctx, "cup-1", "other", testNow)
		}, ErrInvalidQualification},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, ports := newQualificationPorts(t, &faulttest.Script{})
			if test.prepare != nil {
				test.prepare(t, service, ports)
			}
			if test.call == nil {
				test.call = func(service *QualificationService, _ *qualificationPorts) error {
					outcome, err := service.AssignQualifiedChampion(ctx, assignChampion("b", "second-champion"), testNow)
					if outcome != (QualificationOutcome{}) {
						t.Errorf("a refused assignment has the outcome %+v", outcome)
					}
					return err
				}
			}
			if err := test.call(service, ports); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestAssignmentAtAVersionUsesTheFence(t *testing.T) {
	t.Parallel()
	service, ports := newQualificationPorts(t, &faulttest.Script{})
	service.repository = correctingPorts{ports}
	command := assignChampion("b", "second-champion")
	command.ExpectedCompetitionVersion = ports.party.competition.Version + 1
	if _, err := service.AssignQualifiedChampion(context.Background(), command, testNow); !errors.Is(err, ErrCompetitionStaleVersion) {
		t.Errorf("assignment at another version = %v, want ErrCompetitionStaleVersion", err)
	}
	command.ExpectedCompetitionVersion--
	if outcome, err := service.AssignQualifiedChampion(context.Background(), command, testNow); err != nil || outcome.Relation.ID != "relation-b" {
		t.Errorf("assignment at the current version = %+v, %v", outcome, err)
	}
}

func TestAssignmentThatLostItsRaceReplays(t *testing.T) {
	t.Parallel()
	service, ports := newQualificationPorts(t, &faulttest.Script{})
	command := assignChampion("b", "second-champion")
	ports.read, _ = CloneQualificationState(ports.party.state)
	ports.party.assign(t, command)
	outcome, err := service.AssignQualifiedChampion(context.Background(), command, testNow.Add(time.Hour))
	if err != nil || !outcome.Replayed || outcome.Relation != ports.party.state.Relations[1] || !ports.party.state.Outbox[1].DeliveredAt.IsZero() {
		t.Errorf("outcome = %+v, %v, want a replay that delivers nothing", outcome, err)
	}
}

func TestOutboxRepairRefuses(t *testing.T) {
	t.Parallel()
	if !outboxRepairJob().Valid() || (QualificationOutboxJob{DeploymentID: "a b", JobID: "job", Purpose: QualificationOutboxRepairPurpose}).Valid() {
		t.Error("a job ID has letters, digits, dots, dashes and underscores")
	}
	if !DefaultQualificationOutboxRepairLimits().Valid() || (QualificationOutboxRepairLimits{}).Valid() {
		t.Error("the default limits are valid and empty ones are not")
	}
	if service, err := NewQualificationOutboxRepairService(nil, nil, nil, nil); service != nil || !errors.Is(err, ErrPortNotConfigured) {
		t.Errorf("a service without ports = %v, %v", service, err)
	}
	pending := QualificationOutboxTarget{CompetitionID: "cup-1", PendingCount: 1}
	limits := QualificationOutboxRepairLimits{TargetLimit: 1, DeliveryLimit: 1, MaxRuntime: time.Second}
	for name, change := range map[string]func(*qualificationPorts){
		"authority of another job": func(ports *qualificationPorts) {
			ports.job = func(grant *QualificationOutboxAuthorityReservation) { grant.JobID = "other" }
		},
		"more targets than asked for": func(ports *qualificationPorts) { ports.targets = []QualificationOutboxTarget{pending, pending} },
		"target without work":         func(ports *qualificationPorts) { ports.targets = []QualificationOutboxTarget{{CompetitionID: "cup-1"}} },
		"damaged ledger":              func(ports *qualificationPorts) { ports.read = &QualificationState{} },
	} {
		_, ports := newQualificationPorts(t, &faulttest.Script{})
		ports.targets = []QualificationOutboxTarget{pending}
		change(ports)
		if stats, err := repairOutbox(t, ports, limits); !errors.Is(err, ErrInvalidQualification) || stats.Delivered != 0 {
			t.Errorf("%s: %+v, %v, want ErrInvalidQualification", name, stats, err)
		}
	}

	_, ports := newQualificationPorts(t, &faulttest.Script{})
	ports.targets = []QualificationOutboxTarget{pending}
	ports.party.assign(t, assignChampion("b", "second-champion"))
	if stats, err := repairOutbox(t, ports, limits); err != nil || stats != (QualificationOutboxRepairStats{ScannedTargets: 1, Delivered: 1, Pending: 2}) {
		t.Errorf("repair of two with a limit of one = %+v, %v", stats, err)
	}
	service, err := NewQualificationOutboxRepairService(ports, ports, ports, func() time.Time { return time.Time{} })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RepairQualificationOutbox(context.Background(), outboxRepairJob(), limits); !errors.Is(err, ErrInvalidQualification) {
		t.Errorf("repair without a clock = %v", err)
	}
}

func TestQualificationReceiptsReplayOnlyThemselves(t *testing.T) {
	t.Parallel()
	party := newQualifiedParty(t)
	if _, _, err := party.state.checkReceipt(QualificationCommand{}); !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("a command without an ID = %v", err)
	}
	encoded, err := json.Marshal(party.state)
	if err != nil {
		t.Fatal(err)
	}
	outcome, replayed, err := party.state.checkReceipt(assignChampion("a", "champion"))
	if err != nil || !replayed || !outcome.Replayed || outcome.Relation != party.state.Relations[0] {
		t.Errorf("replay = %+v, %t, %v", outcome, replayed, err)
	}
	if after, _ := json.Marshal(party.state); string(after) != string(encoded) {
		t.Error("a replay changed the ledger")
	}
}
