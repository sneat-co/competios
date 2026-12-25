package competios

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// commandRefusal is a command that a Competition must refuse as a whole.
type commandRefusal struct {
	name string
	// fixture names one of recordedCompetitions.
	fixture string
	// prepare changes the fixture before the command.
	prepare func(*testing.T, *Competition)
	command func(*Competition) error
	want    error
}

func checkCommandRefusals(t *testing.T, refusals []commandRefusal) {
	t.Helper()
	fixtures := recordedCompetitions(t)
	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			competition := cloneFixture(t, fixtures, refusal.fixture)
			if refusal.prepare != nil {
				refusal.prepare(t, competition)
			}
			before := cloneFixture(t, map[string]*Competition{"": competition}, "")
			if err := refusal.command(competition); !errors.Is(err, refusal.want) {
				t.Fatalf("error = %v, want %v", err, refusal.want)
			}
			after := cloneFixture(t, map[string]*Competition{"": competition}, "")
			if !reflect.DeepEqual(before, after) {
				t.Errorf("a refused command changed the Competition:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

func cloneFixture(t *testing.T, fixtures map[string]*Competition, name string) *Competition {
	t.Helper()
	clone, err := CloneCompetition(fixtures[name])
	if err != nil {
		t.Fatalf("fixture %q: %v", name, err)
	}
	return clone
}

func contestAt(c *Competition, stage, index int) *Contest { return &c.Stages[stage].Contests[index] }

// providerResult is an acceptable next result of a launched contest.
func providerResult(contest *Contest, id string, at time.Time) OrderedResult {
	result := finishedResult(ResultID(id), contest)
	result.ExecutionCommandID = contract4competios.CommandID(id)
	result.ExecutionEventID = contract4competios.ExecutionEventID(id)
	result.SupersedesResultID = contest.EffectiveResultID
	result.SubmittedAt = at
	return result
}

func TestResultsAreRefused(t *testing.T) {
	t.Parallel()
	apply := func(stage, index int, change func(*OrderedResult)) func(*Competition) error {
		return func(c *Competition) error {
			result := providerResult(contestAt(c, stage, index), "next", testNow.Add(10*time.Minute))
			if change != nil {
				change(&result)
			}
			_, err := c.applyResult(result, result.SubmittedAt)
			return err
		}
	}
	takenDestination := func(_ *testing.T, c *Competition) { c.Stages[1].Contests[0].Slots[0].EntryID = "entry-4" }
	checkCommandRefusals(t, []commandRefusal{
		{name: "carries an outcome", fixture: "started and scheduling", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.Outcome.CompetitionEnded = true })},
		{name: "before the lock", fixture: "started and scheduling", want: ErrCompetitionNotLocked,
			prepare: func(_ *testing.T, c *Competition) { c.Status = CompetitionStatusEnrolling },
			command: apply(0, 0, nil)},
		{name: "unknown contest", fixture: "started and scheduling", want: ErrContestNotFound,
			command: apply(0, 0, func(result *OrderedResult) { result.ContestID = "other" })},
		{name: "completed contest", fixture: "play", want: ErrResultAlreadyFinal, command: apply(0, 0, nil)},
		{name: "contest that has not started", fixture: "byes", want: ErrContestNotStarted, command: apply(0, 0, nil)},
		{name: "another provider", fixture: "started and scheduling", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.ProviderID = "other" })},
		{name: "an entry of another contest", fixture: "started and scheduling", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.Placements[1].EntryID = "entry-3" })},
		{name: "older than the result it replaces", fixture: "tie", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.SubmittedAt = testNow.Add(30 * time.Second) })},
		{name: "tiebreak without the tied result", fixture: "tie", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.SupersedesResultID = "" })},
		{name: "first result that replaces another", fixture: "started and scheduling", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.SupersedesResultID = "earlier" })},
		{name: "result ID used before", fixture: "tie", want: ErrInvalidResult,
			command: apply(0, 0, func(result *OrderedResult) { result.ID = "tie" })},
		{name: "next contest is taken", fixture: "started and scheduling", want: ErrInvalidFormat,
			prepare: takenDestination, command: apply(0, 0, nil)},
		{name: "broken stage graph", fixture: "started and scheduling", want: ErrInvalidFormat,
			prepare: func(_ *testing.T, c *Competition) { c.Stages[1].Contests[0].Slots[0].Source = nil },
			command: apply(0, 0, nil)},
	})
}

func organiserResult(contest *Contest) OrganiserContestResult {
	return OrganiserContestResult{
		ID: "decision", ContestID: contest.ID, ActorUserID: "organiser-1", RecordedAt: testNow.Add(time.Hour),
		Placements: finishedResult("", contest).Placements,
	}
}

func TestOrganiserResultsAreRefused(t *testing.T) {
	t.Parallel()
	record := func(stage, index int, change func(*OrganiserContestResult)) func(*Competition) error {
		return func(c *Competition) error {
			result := organiserResult(contestAt(c, stage, index))
			if change != nil {
				change(&result)
			}
			_, err := c.recordOrganiserResult("decision", result, result.RecordedAt)
			return err
		}
	}
	checkCommandRefusals(t, []commandRefusal{
		{name: "before the lock", fixture: "byes", want: ErrCompetitionNotLocked,
			prepare: func(_ *testing.T, c *Competition) { c.Status = CompetitionStatusEnrolling },
			command: record(0, 0, nil)},
		{name: "voided contest", fixture: "failed execution and missed deadline", want: ErrInvalidResult, command: record(0, 1, nil)},
		{name: "contest that waits for a decision", fixture: "failed execution and missed deadline", want: ErrContestNotStarted, command: record(0, 0, nil)},
		{name: "contest without all its entries", fixture: "byes", want: ErrContestNotReady,
			prepare: func(_ *testing.T, c *Competition) { contestAt(c, 1, 0).Status = ContestStatusReady },
			command: record(1, 0, nil)},
		{name: "contest that waits for a provider", fixture: "started and scheduling", want: ErrExternalOperationPending, command: record(0, 1, nil)},
		{name: "tie for the only place", fixture: "byes", want: ErrQualificationTie,
			command: record(0, 0, func(result *OrganiserContestResult) { result.Placements[1].Rank = 1 })},
		{name: "winner that did not finish", fixture: "byes", want: ErrInvalidResult,
			command: record(0, 0, func(result *OrganiserContestResult) { result.Placements[0].Status = PlacementStatusForfeited })},
		{name: "next contest is taken", fixture: "started and scheduling", want: ErrInvalidFormat,
			prepare: func(_ *testing.T, c *Competition) { contestAt(c, 1, 0).Slots[0].EntryID = "entry-4" },
			command: record(0, 0, nil)},
	})
}

func TestAdjudicationsAreRefused(t *testing.T) {
	t.Parallel()
	adjudicate := func(stage, index int, action AdjudicationAction, change func(*AdjudicationInput)) func(*Competition) error {
		return func(c *Competition) error {
			contest := contestAt(c, stage, index)
			input := AdjudicationInput{ID: "decision", ContestID: contest.ID, Action: action, ActorUserID: "organiser-1", Reason: "decided", ExpectedRevision: contest.Revision}
			if change != nil {
				change(&input)
			}
			_, err := c.adjudicate("decision", input, testNow.Add(time.Minute))
			return err
		}
	}
	forfeit := func(input *AdjudicationInput) { input.ForfeitedEntryID = "entry-2" }
	checkCommandRefusals(t, []commandRefusal{
		{name: "after the end", fixture: "round robin", want: ErrCompetitionNotLocked, command: adjudicate(0, 0, AdjudicationActionVoid, nil)},
		{name: "unknown contest", fixture: "byes", want: ErrContestNotFound,
			command: adjudicate(0, 0, AdjudicationActionVoid, func(input *AdjudicationInput) { input.ContestID = "other" })},
		{name: "contest that waits for a provider", fixture: "play", want: ErrExternalOperationPending, command: adjudicate(0, 1, AdjudicationActionVoid, nil)},
		{name: "unknown decision", fixture: "byes", want: ErrInvalidAdjudication, command: adjudicate(0, 0, "coin-toss", nil)},
		{name: "forfeit into a taken contest", fixture: "started and scheduling", want: ErrInvalidFormat,
			prepare: func(_ *testing.T, c *Competition) { contestAt(c, 1, 0).Slots[0].EntryID = "entry-4" },
			command: adjudicate(0, 0, AdjudicationActionForfeit, forfeit)},
		{name: "forfeit that leaves the loser first", fixture: "started and scheduling", want: ErrInvalidAdjudication,
			command: adjudicate(0, 0, AdjudicationActionForfeit, func(input *AdjudicationInput) {
				forfeit(input)
				input.Placements = []Placement{{EntryID: "entry-2", Rank: 1, Status: PlacementStatusForfeited}, {EntryID: "entry-1", Rank: 2, Status: PlacementStatusFinished}}
			})},
		{name: "replay not after the tie", fixture: "tie", want: ErrInvalidAdjudication, command: adjudicate(0, 0, AdjudicationActionReplay, nil)},
	})
}

func TestSchedulingCommandsAreRefused(t *testing.T) {
	t.Parallel()
	intentFor := func(contest *Contest) SchedulingIntent {
		return SchedulingIntent{ContestID: contest.ID, WindowStartsAt: testNow, WindowEndsAt: testNow.Add(time.Hour), DeadlineAt: testNow.Add(30 * time.Minute)}
	}
	reserve := func(stage, index int, change func(*SchedulingIntent)) func(*Competition) error {
		return func(c *Competition) error {
			intent := intentFor(contestAt(c, stage, index))
			if change != nil {
				change(&intent)
			}
			_, _, err := c.reserveScheduling("schedule", intent, testNow)
			return err
		}
	}
	bind := func(index int, commandID, requestID string, version int64) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.bindSchedulingAtVersion(commandID, intentFor(contestAt(c, 0, index)), version, requestID, testNow)
			return err
		}
	}
	negotiate := func(t *testing.T, c *Competition) {
		if _, err := c.requestScheduling("negotiate", intentFor(contestAt(c, 0, 0)), "request", testNow); err != nil {
			t.Fatal(err)
		}
	}
	confirm := func(startsAt, now time.Time) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.confirmSchedule("confirm", contestAt(c, 0, 0).ID, startsAt, now)
			return err
		}
	}
	confirmed := func(t *testing.T, c *Competition) {
		negotiate(t, c)
		if err := confirm(testNow, testNow)(c); err != nil {
			t.Fatal(err)
		}
	}
	missed := func(commandID string, contestID func(*Competition) ContestID) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.markSchedulingDeadlineMissed(commandID, contestID(c), testNow)
			return err
		}
	}
	first := func(c *Competition) ContestID { return contestAt(c, 0, 0).ID }
	unknown := func(*Competition) ContestID { return "other" }
	lineupsOf := func(entryIDs ...EntryID) []LineupSnapshot {
		lineups := make([]LineupSnapshot, len(entryIDs))
		for index, id := range entryIDs {
			lineups[index] = LineupSnapshot{EntryID: id, Members: []RosterMember{{UserID: "participant-" + string(id[len(id)-1:])}}}
		}
		return lineups
	}
	lineup := func(commandID string, contestID func(*Competition) ContestID, lineups []LineupSnapshot) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.lockLineups(commandID, contestID(c), lineups, testNow)
			return err
		}
	}

	checkCommandRefusals(t, []commandRefusal{
		{name: "reserve before the lock", fixture: "byes", want: ErrCompetitionNotLocked,
			prepare: func(_ *testing.T, c *Competition) { c.Status = CompetitionStatusEnrolling }, command: reserve(0, 0, nil)},
		{name: "reserve an unknown contest", fixture: "byes", want: ErrContestNotFound,
			command: reserve(0, 0, func(intent *SchedulingIntent) { intent.ContestID = "other" })},
		{name: "reserve a contest without its entries", fixture: "byes", want: ErrContestNotReady, command: reserve(1, 0, nil)},
		{name: "reserve with a deadline after the window", fixture: "byes", want: ErrInvalidSchedule,
			command: reserve(0, 0, func(intent *SchedulingIntent) { intent.DeadlineAt = intent.WindowEndsAt.Add(time.Second) })},
		{name: "reserve while another command waits", fixture: "started and scheduling", want: ErrCommandConflict, command: reserve(0, 1, nil)},

		{name: "bind without a command", fixture: "byes", want: ErrInvalidCommand, command: bind(0, "", "request", unfenced)},
		{name: "bind a started contest", fixture: "started and scheduling", want: ErrContestNotReady, command: bind(0, "schedule", "request", unfenced)},
		{name: "bind what was not reserved", fixture: "byes", want: ErrCommandConflict, command: bind(0, "schedule", "request", unfenced)},
		{name: "bind an empty request", fixture: "started and scheduling", want: ErrCommandConflict, command: bind(1, "schedule-second", "", unfenced)},
		{name: "bind after another change", fixture: "started and scheduling", want: ErrCompetitionStaleVersion, command: bind(1, "schedule-second", "request", 1)},

		{name: "confirm an unknown contest", fixture: "byes", want: ErrContestNotFound, command: func(c *Competition) error {
			_, err := c.confirmSchedule("confirm", "other", testNow, testNow)
			return err
		}},
		{name: "confirm what is not negotiated", fixture: "byes", want: ErrScheduleNotNegotiating, command: confirm(testNow, testNow)},
		{name: "confirm at the deadline", fixture: "byes", want: ErrInvalidSchedule, prepare: negotiate, command: confirm(testNow, testNow.Add(30*time.Minute))},
		{name: "confirm a start after the window", fixture: "byes", want: ErrInvalidSchedule, prepare: negotiate, command: confirm(testNow.Add(61*time.Minute), testNow)},

		{name: "miss a deadline without a command", fixture: "byes", want: ErrInvalidCommand, command: missed("", first)},
		{name: "miss the deadline of an unknown contest", fixture: "byes", want: ErrContestNotFound, command: missed("missed", unknown)},
		{name: "miss a deadline that was not set", fixture: "byes", want: ErrScheduleNotNegotiating, command: missed("missed", first)},
		{name: "miss a deadline before it", fixture: "byes", want: ErrInvalidSchedule, prepare: negotiate, command: missed("missed", first)},

		{name: "lineups without a command", fixture: "byes", want: ErrInvalidCommand, command: lineup("", first, nil)},
		{name: "lineups of an unknown contest", fixture: "byes", want: ErrContestNotFound, command: lineup("lineups", unknown, nil)},
		{name: "lineups of a started contest", fixture: "started and scheduling", want: ErrContestNotReady, command: lineup("lineups", first, nil)},
		{name: "lineups before the schedule", fixture: "byes", want: ErrScheduleNotConfirmed, command: lineup("lineups", first, nil)},
		{name: "one lineup of two", fixture: "byes", want: ErrInvalidLineup, prepare: confirmed, command: lineup("lineups", first, lineupsOf("entry-2"))},
		{name: "empty lineup", fixture: "byes", want: ErrInvalidLineup, prepare: confirmed,
			command: lineup("lineups", first, []LineupSnapshot{{EntryID: "entry-2"}, {EntryID: "entry-3"}})},
		{name: "same lineup twice", fixture: "byes", want: ErrInvalidLineup, prepare: confirmed, command: lineup("lineups", first, lineupsOf("entry-2", "entry-2"))},
		{name: "lineup of another entry", fixture: "byes", want: ErrInvalidLineup, prepare: confirmed, command: lineup("lineups", first, lineupsOf("entry-1", "entry-2"))},
	})
}

func TestExecutionsAreRefused(t *testing.T) {
	t.Parallel()
	checkCommandRefusals(t, []commandRefusal{
		{name: "bind what was not reserved", fixture: "replay waits for a launch", want: ErrCommandConflict, command: func(c *Competition) error {
			request, err := buildParticipantScheduledExecutionRequest(*c, *contestAt(c, 0, 0), "late", testExecutionProvider{})
			if err != nil {
				return err
			}
			_, err = c.bindExecution("late", request, ExecutionReceiptForTest(request, "late"), testNow.Add(3*time.Minute))
			return err
		}},
		{name: "provider execution of a scheduled contest", fixture: "provider execution", want: ErrInvalidCommand,
			prepare: func(_ *testing.T, c *Competition) {
				contestAt(c, 0, 0).Scheduling.Status = SchedulingStatusConfirmed
			},
			command: func(c *Competition) error {
				contest := contestAt(c, 0, 0)
				request := contest.ExecutionBinding.Request
				return validateExecutionRequest(c, contest, string(request.CommandID), request)
			}},
	})
}

func TestEnrolmentCommandsAreRefused(t *testing.T) {
	t.Parallel()
	enroll := func(commandID string, index int, change func(*Entry)) func(*Competition) error {
		return func(c *Competition) error {
			entry := testEntry(index, c.ParticipantKind)
			if change != nil {
				change(&entry)
			}
			_, err := c.enroll(commandID, entry, testNow)
			return err
		}
	}
	registered := func(entry *Entry) {
		entry.Acceptance.ActorRole, entry.Acceptance.EvidenceID = "self", RegistrationEnrollmentEvidencePrefix+"1"
	}
	withdraw := func(entryID EntryID) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.withdraw("leave", entryID, testNow)
			return err
		}
	}
	lock := func(change func(*SeedInput)) func(*Competition) error {
		return func(c *Competition) error {
			input := SeedInput{Policy: SeedPolicyRandom, ActorUserID: "organiser-1"}
			if change != nil {
				change(&input)
			}
			_, err := c.lockEnrollment("lock", input, testNow)
			return err
		}
	}
	const open = "released commands continue individual entries"
	fullWaitlist := func(_ *testing.T, c *Competition) {
		c.Waitlist = slices.Repeat([]Entry{testEntry(9, c.ParticipantKind)}, math.MaxUint16)
	}
	checkCommandRefusals(t, []commandRefusal{
		{name: "enroll after the lock", fixture: "byes", want: ErrCompetitionNotEnrolling, command: enroll("late", 9, nil)},
		{name: "enroll on a full waitlist", fixture: open, want: ErrCompetitionFull, prepare: fullWaitlist, command: enroll("late", 8, nil)},
		{name: "enroll another kind", fixture: open, want: ErrInvalidEntry,
			command: enroll("late", 9, func(entry *Entry) { entry.Kind = ParticipantKindTeam })},
		{name: "enroll again", fixture: open, want: ErrDuplicateParticipant, command: enroll("again", 2, nil)},
		{name: "enroll a person with a roster", fixture: open, want: ErrInvalidEntry,
			command: enroll("late", 9, func(entry *Entry) { entry.Roster = []RosterMember{{UserID: "user-9"}} })},
		{name: "enroll a member without an ID", fixture: "managed teams", want: ErrInvalidEntry,
			command: enroll("late", 9, func(entry *Entry) { entry.Roster = []RosterMember{{}} })},
		{name: "enroll a member twice", fixture: "managed teams", want: ErrDuplicateRosterMember,
			command: enroll("late", 9, func(entry *Entry) { entry.Roster = []RosterMember{{UserID: "user-9"}, {UserID: "user-9"}} })},
		{name: "enroll an empty team", fixture: "managed teams", want: ErrInvalidEntry,
			command: enroll("late", 9, func(entry *Entry) { entry.Roster = nil })},
		{name: "retry with an unknown entry", fixture: open, want: ErrCommandConflict, command: enroll("enroll-1", 9, registered)},
		{name: "retry with a role that nobody mints", fixture: open, want: ErrCommandConflict,
			command: enroll("enroll-1", 1, func(entry *Entry) { registered(entry); entry.Acceptance.ActorRole = "friend" })},

		{name: "withdraw an unknown entry", fixture: open, want: ErrEntryNotFound, command: withdraw("other")},
		{name: "withdraw after the end", fixture: "round robin", want: ErrCompetitionNotLocked, command: withdraw("entry-1")},
		{name: "withdraw under an unknown policy", fixture: "byes", want: ErrInvalidCompetition,
			prepare: func(_ *testing.T, c *Competition) { c.PostLockWithdrawalPolicy = "refund" }, command: withdraw("entry-1")},
		{name: "withdraw an unknown entry after the lock", fixture: "byes", want: ErrEntryNotFound, command: withdraw("other")},
		{name: "withdraw twice after the lock", fixture: "byes", want: ErrEntryAlreadyWithdrawn,
			prepare: func(t *testing.T, c *Competition) {
				if _, err := c.withdraw("left", "entry-1", testNow); err != nil {
					t.Fatal(err)
				}
			}, command: withdraw("entry-1")},
		{name: "withdraw after losing", fixture: "play", want: ErrContestNotFound, command: withdraw("entry-2")},

		{name: "lock twice", fixture: "byes", want: ErrCompetitionNotEnrolling, command: func(c *Competition) error {
			_, err := c.lockEnrollment("lock again", SeedInput{Policy: SeedPolicyRandom, ActorUserID: "organiser-1"}, testNow)
			return err
		}},
		{name: "lock without an execution policy", fixture: open, want: ErrExecutionPolicyRequired,
			prepare: func(_ *testing.T, c *Competition) { c.ExecutionPolicy = ExecutionPolicy{} }, command: lock(nil)},
		{name: "lock an unknown format", fixture: open, want: ErrInvalidFormat,
			prepare: func(_ *testing.T, c *Competition) { c.Format.Kind = "ladder" }, command: lock(nil)},
		{name: "lock more entries than places", fixture: open, want: ErrCompetitionFull,
			prepare: func(_ *testing.T, c *Competition) { c.Entries = append(c.Entries, c.Waitlist...) }, command: lock(nil)},
		{name: "lock without a seeding", fixture: "individual entries", want: ErrInvalidSeeding,
			prepare: func(_ *testing.T, c *Competition) { c.Entries = append(c.Entries, testEntry(9, c.ParticipantKind))[:2] },
			command: lock(func(input *SeedInput) { input.Policy = "" })},
		{name: "launch command reused", fixture: "play", want: ErrCommandConflict, command: func(c *Competition) error {
			_, err := c.withdraw(contestAt(c, 0, 1).PendingExecution.CommandID, "entry-1", testNow)
			return err
		}},
		{name: "retry of a damaged receipt", fixture: "cancelled", want: ErrInvalidCommand,
			prepare: func(_ *testing.T, c *Competition) {
				receipt := c.ProcessedCommands["lock"]
				receipt.Outcome = json.RawMessage(`[]`)
				c.ProcessedCommands["lock"] = receipt
			}, command: lock(func(input *SeedInput) {
				*input = SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{"entry-1"}, ActorUserID: "organiser-1"}
			})},
		{name: "payload that cannot be stored", fixture: "byes", want: ErrInvalidCommand, command: func(c *Competition) error {
			_, err := c.confirmSchedule("confirm", contestAt(c, 0, 0).ID, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), testNow)
			return err
		}},
	})
}

func TestIndividualEntryCommandsAreRefused(t *testing.T) {
	t.Parallel()
	const open = "individual entries"
	command := func(c *Competition, index int) individualEntryCommand {
		return individualEntryCommand{
			CommandID: "next", ExpectedAggregateVersion: c.Version, ActorUserID: "user", AuthorityEvidenceID: "evidence",
			EntryID: EntryID(fmt.Sprintf("entry-%d", index)), ParticipantID: ParticipantID(fmt.Sprintf("participant-%d", index)),
		}
	}
	request := func(index int, change func(*individualEntryCommand)) func(*Competition) error {
		return func(c *Competition) error {
			next := command(c, index)
			if change != nil {
				change(&next)
			}
			_, err := c.requestIndividualEntry(requestIndividualEntryCommand(next), testNow)
			return err
		}
	}
	withdraw := func(index int) func(*Competition) error {
		return func(c *Competition) error {
			_, err := c.withdrawIndividualEntry(withdrawIndividualEntryCommand(command(c, index)), testNow)
			return err
		}
	}
	damagedLedger := func(_ *testing.T, c *Competition) {
		receipt := c.ProcessedCommands["request-1"]
		receipt.Outcome = json.RawMessage(`{}`)
		c.ProcessedCommands["request-1"] = receipt
	}
	checkCommandRefusals(t, []commandRefusal{
		{name: "without an entry", fixture: open, want: ErrInvalidCommand, command: request(9, func(next *individualEntryCommand) { next.EntryID = "" })},
		{name: "without a command", fixture: open, want: ErrInvalidCommand, command: request(9, func(next *individualEntryCommand) { next.CommandID = "" })},
		{name: "after the lock", fixture: "byes", want: ErrCompetitionNotEnrolling, command: request(9, nil)},
		{name: "while still entered", fixture: open, want: ErrDuplicateParticipant, command: request(4, nil)},
		{name: "with the entry of somebody else", fixture: open, want: ErrDuplicateParticipant,
			command: request(4, func(next *individualEntryCommand) { next.ParticipantID = "participant-9" })},
		{name: "on a full waitlist", fixture: open, want: ErrCompetitionFull,
			prepare: func(_ *testing.T, c *Competition) {
				c.Waitlist = slices.Repeat([]Entry{testEntry(8, c.ParticipantKind)}, math.MaxUint16)
			}, command: request(9, nil)},
		{name: "again with a damaged ledger", fixture: "mixed ledgers", want: ErrInvalidCompetition, prepare: damagedLedger, command: request(6, nil)},
		{name: "withdraw with a damaged ledger", fixture: "mixed ledgers", want: ErrInvalidCompetition, prepare: damagedLedger, command: withdraw(6)},
		{name: "withdraw an unknown entry", fixture: open, want: ErrEntryNotFound, command: withdraw(9)},
		{name: "withdraw twice", fixture: open, want: ErrEntryNotFound, command: withdraw(1)},
	})
}

func TestWithdrawalAfterTheLockFollowsAnEarlierOne(t *testing.T) {
	t.Parallel()
	s := newLedgerScript(t, ParticipantKindPerson, knockout, EnrollmentPolicyOpen)
	for index := 1; index <= 3; index++ {
		s.enrollPerson(index)
	}
	s.withdrawReleased("leave-1", "entry-1") // promotes 3
	s.lock()
	s.withdrawReleased("leave-3", "entry-3")
	contest := contestAt(s.Competition, 0, 0)
	last := s.Withdrawals[len(s.Withdrawals)-1]
	if !last.PostLock || last.EntrySnapshot.ID != "entry-3" || !reflect.DeepEqual(last.AwaitingAdjudicationContestIDs, []ContestID{contest.ID}) || contest.Status != ContestStatusAwaitingAdjudication {
		t.Errorf("withdrawal = %+v, contest %s", last, contest.Status)
	}
	if err := s.Validate(); err != nil {
		t.Error(err)
	}
}

func TestSetExecutionPolicy(t *testing.T) {
	t.Parallel()
	competition := newTestCompetition(t, ParticipantKindPerson, knockout)
	before := competition.ExecutionPolicy
	if err := competition.SetExecutionPolicy(ExecutionPolicy{Kind: "human"}); !errors.Is(err, ErrInvalidExecutionPolicy) || !reflect.DeepEqual(competition.ExecutionPolicy, before) {
		t.Errorf("an unknown policy: %v, stored %+v", err, competition.ExecutionPolicy)
	}
	want := defaultTestProviderExecutedPolicy()
	if err := competition.SetExecutionPolicy(want); err != nil || !reflect.DeepEqual(competition.ExecutionPolicy, want) {
		t.Errorf("a valid policy: %v, stored %+v", err, competition.ExecutionPolicy)
	}
	if (ProviderExecutedPolicy{RunWindowEnd: testNow}).IsEligibleForOutbox(testNow.Add(-time.Minute)) {
		t.Error("a policy without a start of its run window is open")
	}
}

func TestLineupsReplay(t *testing.T) {
	t.Parallel()
	competition := cloneFixture(t, recordedCompetitions(t), "play")
	contest := contestAt(competition, 0, 1)
	lineups := cloneLineups(contest.Lineups)
	for index := range lineups {
		lineups[index].LockedAt = time.Time{}
	}
	version := competition.Version
	outcome, err := competition.lockLineups("lineups-"+string(contest.ID), contest.ID, lineups, testNow.Add(time.Hour))
	if want := (LockLineupsOutcome{ContestID: contest.ID, Replayed: true}); err != nil || outcome != want || competition.Version != version {
		t.Errorf("a retry = %+v, %v at version %d, want %+v at %d", outcome, err, competition.Version, want, version)
	}
}

func TestHasStartedContest(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	for name, want := range map[string]bool{"none": false, "individual entries": false, "byes": false, "started and scheduling": true, "play": true} {
		if got := fixtures[name].HasStartedContest(); got != want {
			t.Errorf("%s: started = %t, want %t", name, got, want)
		}
	}
}

func TestCloneCompetitionRefuses(t *testing.T) {
	t.Parallel()
	if clone, err := CloneCompetition(nil); clone != nil || !errors.Is(err, ErrInvalidCompetition) {
		t.Errorf("no Competition: %v, %v", clone, err)
	}
	competition := newTestCompetition(t, ParticipantKindPerson, knockout)
	competition.CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if clone, err := CloneCompetition(competition); clone != nil || err == nil {
		t.Errorf("a date without a stored form: %v, %v", clone, err)
	}
}
