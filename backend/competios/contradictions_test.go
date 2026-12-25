package competios

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// TestValidateRefusesContradictions stores facts that are plausible one by one
// but cannot be true together. TestValidateNoticesStoredChanges covers changes
// of a single field.
func TestValidateRefusesContradictions(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	for _, test := range []struct {
		name, fixture string
		change        func(*Competition)
	}{
		{"withdrawn entry still waits after the lock", "byes", func(c *Competition) {
			s := newLedgerScript(t, ParticipantKindPerson, knockout, EnrollmentPolicyOpen)
			for index := 1; index <= 3; index++ {
				s.request(fmt.Sprintf("request-%d", index), index)
			}
			s.lock()
			if err := s.Validate(); err != nil {
				t.Fatal(err)
			}
			*c = *s.Competition
			c.Waitlist[0].WithdrawnAt = s.now
		}},
		{"decided final of an active Competition", "round robin", func(c *Competition) {
			c.Status, c.CompletedAt = CompetitionStatusActive, time.Time{}
		}},
		{"two withdrawals from one contest", "byes", func(c *Competition) {
			var recorded []WithdrawalRecord
			for _, entryID := range []EntryID{"entry-2", "entry-3"} {
				c.Withdrawals = nil // or the second withdrawal is a conflict
				if _, err := c.withdraw("leave-"+string(entryID), entryID, testNow); err != nil {
					t.Fatal(err)
				}
				recorded = append(recorded, c.Withdrawals...)
			}
			c.Withdrawals = recorded
		}},
		{"one provider instance plays two contests", "play", func(c *Competition) {
			second := contestAt(c, 0, 1)
			pending := second.PendingExecution
			receipt := ExecutionReceiptForTest(pending.Request, "instance-again")
			if _, err := c.bindExecution(pending.CommandID, pending.Request, receipt, testNow.Add(10*time.Minute)); err == nil {
				t.Fatal("the command allows it")
			}
			receipt.ProviderInstanceID = "second"
			if _, err := c.bindExecution(pending.CommandID, pending.Request, receipt, testNow.Add(10*time.Minute)); err != nil {
				t.Fatal(err)
			}
			second.ExecutionBinding.Receipt.ProviderInstanceID = "instance-again"
			command := c.ProcessedCommands[pending.CommandID]
			command.Outcome = json.RawMessage(strings.Replace(string(command.Outcome), `"second"`, `"instance-again"`, 1))
			c.ProcessedCommands[pending.CommandID] = command
		}},
		{"launch before the replay that asked for it", "play", func(c *Competition) {
			first := contestAt(c, 0, 0)
			first.Adjudications[0].CreatedAt = testNow.Add(3*time.Minute + time.Second)
			command := c.ProcessedCommands["replay"]
			command.ProcessedAt = first.Adjudications[0].CreatedAt
			c.ProcessedCommands["replay"] = command
		}},
		{"reservation before the replay that asked for it", "replay waits for a launch", func(c *Competition) {
			contest := contestAt(c, 0, 0)
			request, err := buildParticipantScheduledExecutionRequest(*c, *contest, "early", testExecutionProvider{})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = c.reserveExecution("early", request, testNow); err != nil {
				t.Fatal(err)
			}
		}},
		{"one event under two commands", "play", func(c *Competition) {
			first := contestAt(c, 0, 0)
			payload := first.ExecutionEvents[0].Event.Payload()
			payload.CommandID = "again"
			event := mustExecutionEvent(t, payload)
			first.ExecutionEvents = append(first.ExecutionEvents, ExecutionEventAttestation{CommandID: "again", Event: event})
		}},
		{"ordinary command with a reservation", "cancelled", func(c *Competition) {
			c.Version++
			command := c.ProcessedCommands["lock"]
			command.ReservedAggregateVersion = command.AggregateVersion
			command.AggregateVersion++
			command.PreviousAggregateVersion++
			c.ProcessedCommands["lock"] = command
		}},
		{"one command waits for two contests", "play", func(c *Competition) {
			pending := *contestAt(c, 0, 1).PendingExecution
			contestAt(c, 1, 0).PendingExecution = &pending
		}},
		{"outcome of another type", "cancelled", func(c *Competition) {
			command := c.ProcessedCommands["lock"]
			command.Outcome = json.RawMessage(strings.Replace(string(command.Outcome), `:2`, `:"two"`, 1))
			c.ProcessedCommands["lock"] = command
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			competition := cloneFixture(t, fixtures, test.fixture)
			if err := competition.Validate(); err != nil {
				t.Fatal(err)
			}
			test.change(competition)
			if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want ErrInvalidCompetition", err)
			}
		})
	}
}

func TestExecutionEventSequence(t *testing.T) {
	t.Parallel()
	const started, completed, failed = contract4competios.LifecycleEventStarted, contract4competios.LifecycleEventCompleted, contract4competios.LifecycleEventFailed
	// The execution has been replaced, so only its own events decide.
	binding, contest := &ExecutionBinding{}, &Contest{}
	for _, test := range []struct {
		name    string
		kinds   []contract4competios.LifecycleEventKind
		minutes []int
		want    bool
	}{
		{"completed", []contract4competios.LifecycleEventKind{started, completed}, []int{1, 2}, true},
		{"failed before the start", []contract4competios.LifecycleEventKind{failed}, []int{1}, true},
		{"never ended", []contract4competios.LifecycleEventKind{started}, []int{1}, false},
		{"started twice", []contract4competios.LifecycleEventKind{started, started, completed}, []int{1, 2, 3}, false},
		{"completed without a start", []contract4competios.LifecycleEventKind{completed}, []int{1}, false},
		{"continued after the end", []contract4competios.LifecycleEventKind{started, completed, failed}, []int{1, 2, 3}, false},
		{"ended before the start", []contract4competios.LifecycleEventKind{started, completed}, []int{2, 1}, false},
	} {
		events := make([]contract4competios.ExecutionEvent, len(test.kinds))
		for index, kind := range test.kinds {
			events[index].Kind = kind
			events[index].OccurredAt = testNow.Add(time.Duration(test.minutes[index]) * time.Minute)
		}
		if got := validateExecutionEventSequence(events, binding, contest); got != test.want {
			t.Errorf("%s: valid = %t, want %t", test.name, got, test.want)
		}
	}
}

func damageReceipt(c *Competition, commandID string) {
	command := c.ProcessedCommands[commandID]
	command.Outcome = json.RawMessage(`{}`)
	c.ProcessedCommands[commandID] = command
}

func TestManagedEntryCommandsAreRefused(t *testing.T) {
	t.Parallel()
	script := func(t *testing.T, c *Competition) *ledgerScript {
		return &ledgerScript{Competition: c, t: t, now: testNow.Add(time.Hour)}
	}
	refusal := func(name, fixture string, want error, step managedEntryStep, commandID string, index int, role string, prepare func(*ledgerScript), change func(*Competition, *managedEntryCommand)) commandRefusal {
		var command managedEntryCommand
		var now time.Time
		return commandRefusal{
			name: name, fixture: fixture, want: want,
			prepare: func(t *testing.T, c *Competition) {
				s := script(t, c)
				if prepare != nil {
					prepare(s)
				}
				command = s.managedCommand(commandID, index, role)
				if change != nil {
					change(c, &command)
				}
				now = s.now
			},
			command: func(c *Competition) error {
				_, err := step(c, command, now)
				return err
			},
		}
	}
	const people, teams = "managed people", "managed teams"
	sharedMember := func(s *ledgerScript) {
		for _, index := range []int{3, 4} {
			id := string(rune('0' + index))
			s.managed((*Competition).requestManagedEntry, "request-"+id, index, "captain")
			command := s.managedCommand("accept-"+id, index, "captain")
			command.AcceptedRoster = append(command.AcceptedRoster, RosterMember{UserID: "shared"})
			scriptStep(s, func() (ManagedEntryMutationOutcome, error) { return s.acceptManagedEntry(command, s.now) })
		}
		s.managed((*Competition).approveManagedEntry, "approve-3", 3, "organiser")
	}
	checkCommandRefusals(t, []commandRefusal{
		refusal("damaged ledger", people, ErrInvalidCompetition, (*Competition).requestManagedEntry, "request-7", 7, "self", nil,
			func(c *Competition, _ *managedEntryCommand) { damageReceipt(c, "request-3") }),
		refusal("command that waits for a provider", people, ErrCommandConflict, (*Competition).withdrawManagedEntry, "withdraw-late", 2, "self",
			func(s *ledgerScript) {
				s.lock()
				scriptStep(s, func() (SchedulingOutcome, error) {
					outcome, _, err := s.reserveScheduling("withdraw-late", SchedulingIntent{ContestID: contestAt(s.Competition, 0, 0).ID, WindowStartsAt: testNow, WindowEndsAt: testNow.Add(time.Hour), DeadlineAt: testNow.Add(time.Minute)}, s.now)
					return outcome, err
				})
			}, nil),
		refusal("request while taking part", people, ErrDuplicateParticipant, (*Competition).requestManagedEntry, "request-more", 2, "self", nil, nil),
		refusal("request under another entry", people, ErrDuplicateParticipant, (*Competition).requestManagedEntry, "request-more", 9, "self", nil,
			func(_ *Competition, command *managedEntryCommand) {
				command.ParticipantID = "managed-participant-2"
				command.AuthorityReservation.ScopeID = "managed-participant-2"
			}),
		refusal("personal request with a roster", people, ErrInvalidCommand, (*Competition).requestManagedEntry, "request-7", 7, "self", nil,
			func(_ *Competition, command *managedEntryCommand) {
				command.AcceptedRoster = []RosterMember{{UserID: "user-7"}}
			}),
		refusal("request with the entry of somebody else", "mixed ledgers", ErrDuplicateParticipant, (*Competition).requestManagedEntry, "request-8", 8, "self", nil,
			func(_ *Competition, command *managedEntryCommand) { command.EntryID = "entry-2" }),
		refusal("acceptance of an unknown entry", people, ErrEntryNotFound, (*Competition).acceptManagedEntry, "accept-9", 9, "self", nil, nil),
		refusal("personal acceptance with a roster", people, ErrEntryTransitionNotAllowed, (*Competition).acceptManagedEntry, "accept-5", 5, "self", nil,
			func(_ *Competition, command *managedEntryCommand) {
				command.AcceptedRoster = []RosterMember{{UserID: "user-5"}}
			}),
		refusal("acceptance from the future", people, ErrEntryTransitionNotAllowed, (*Competition).acceptManagedEntry, "accept-5", 5, "self", nil,
			func(_ *Competition, command *managedEntryCommand) {
				command.AcceptedAt = command.AcceptedAt.Add(time.Second)
			}),
		refusal("approval of an invitation", people, ErrEntryTransitionNotAllowed, (*Competition).approveManagedEntry, "approve-5", 5, "organiser", nil, nil),
		refusal("approval that accepts", people, ErrInvalidCommand, (*Competition).approveManagedEntry, "approve-7", 7, "organiser",
			func(s *ledgerScript) {
				s.managed((*Competition).requestManagedEntry, "request-7", 7, "self")
			},
			func(_ *Competition, command *managedEntryCommand) { command.AcceptedAt = testNow }),
		refusal("approval of a member who plays already", teams, ErrDuplicateRosterMember, (*Competition).approveManagedEntry, "approve-4", 4, "organiser", sharedMember, nil),
		refusal("rejection of an earlier version", people, ErrCompetitionStaleVersion, (*Competition).rejectManagedEntry, "reject-2-again", 2, "organiser", nil,
			func(_ *Competition, command *managedEntryCommand) { command.ExpectedAggregateVersion-- }),
		refusal("withdrawal of a revoked invitation", people, ErrEntryTransitionNotAllowed, (*Competition).withdrawManagedEntry, "withdraw-4", 4, "self", nil, nil),
		refusal("withdrawal after the end", "managed withdrawal after the lock", ErrEntryTransitionNotAllowed, (*Competition).withdrawManagedEntry, "withdraw-2", 2, "self", nil, nil),
		refusal("withdrawal of a lost entry", people, ErrInvalidCompetition, (*Competition).withdrawManagedEntry, "withdraw-2", 2, "self", nil,
			func(c *Competition, _ *managedEntryCommand) { c.Entries = nil }),
	})
}

func TestDamagedManagedLedgers(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	if attempts, err := (&Competition{}).ManagedEntryAttemptsSnapshot(); attempts != nil || !errors.Is(err, ErrInvalidCompetition) {
		t.Errorf("attempts of an invalid Competition = %+v, %v", attempts, err)
	}
	damaged := cloneFixture(t, fixtures, "managed people")
	damageReceipt(damaged, "request-3")
	if _, found, err := damaged.managedAttemptForCommand("managed-entry-2", "next", managedEntryActionWithdraw); found || !errors.Is(err, ErrInvalidCompetition) {
		t.Errorf("attempt in a damaged ledger: found %t, %v", found, err)
	}

	// An individual withdrawal that claims to promote an entry with a place.
	promoted := cloneFixture(t, fixtures, "mixed ledgers")
	command := promoted.ProcessedCommands["leave-6"]
	command.Outcome = json.RawMessage(strings.ReplaceAll(string(command.Outcome), "managed-entry-7", "managed-entry-5"))
	promoted.ProcessedCommands["leave-6"] = command
	if attempts, err := promoted.managedEntryAttemptsSnapshot(); attempts != nil || !errors.Is(err, ErrInvalidCompetition) {
		t.Errorf("attempts after an impossible promotion = %+v, %v", attempts, err)
	}
}

func TestManagedAttemptShape(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	for name, test := range map[string]struct {
		fixture string
		entryID EntryID
		change  func(*ManagedEntryAttempt)
	}{
		"invitation without its command": {"managed people", "managed-entry-5", func(attempt *ManagedEntryAttempt) { attempt.InvitationCommandID = "" }},
		"request with an invitation":     {"managed people", "managed-entry-2", func(attempt *ManagedEntryAttempt) { attempt.InvitationCommandID = "invite-5" }},
		"authority for an automatic promotion": {"mixed ledgers", "managed-entry-4", func(attempt *ManagedEntryAttempt) {
			attempt.History[1].AuthorityReservation = attempt.History[0].AuthorityReservation
		}},
		"rejected before anything else": {"managed people", "managed-entry-5", func(attempt *ManagedEntryAttempt) {
			attempt.State, attempt.History[0].ToState = ManagedEntryStateRejected, ManagedEntryStateRejected
		}},
	} {
		competition := fixtures[test.fixture]
		attempt, _, err := competition.managedAttemptByEntryID(test.entryID)
		if err != nil || !validManagedEntryAttemptShape(competition, attempt) {
			t.Fatalf("%s: the recorded attempt is invalid: %v", name, err)
		}
		if test.change(&attempt); validManagedEntryAttemptShape(competition, attempt) {
			t.Errorf("%s is valid: %+v", name, attempt)
		}
	}

	competition := cloneFixture(t, fixtures, "managed people")
	attempt, _, _ := competition.managedAttemptByEntryID("managed-entry-5")
	competition.Withdrawals = append(competition.Withdrawals, WithdrawalRecord{CommandID: "other", EntrySnapshot: Entry{ID: attempt.EntryID, ParticipantID: attempt.ParticipantID}})
	if competition.validManagedAttemptCurrentBinding(attempt) {
		t.Error("an invited entry can have left by a command outside its history")
	}

	oversized := cloneFixture(t, fixtures, "managed people")
	oversized.Name = strings.Repeat("x", maxManagedAggregateJSONBytes)
	if attempts, err := oversized.managedEntryAttemptsSnapshot(); err != nil || oversized.validateManagedEntryAttempts(attempts) {
		t.Errorf("a managed Competition of %d bytes is valid (%v)", len(oversized.Name), err)
	}
}
