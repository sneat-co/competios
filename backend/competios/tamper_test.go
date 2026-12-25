package competios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// recordedCompetitions holds one valid Competition for every kind of record
// that the aggregate can carry.
func recordedCompetitions(t *testing.T) map[string]*Competition {
	t.Helper()
	fixtures := make(map[string]*Competition)
	script := func(name string, kind ParticipantKind, format Format, policy EnrollmentPolicy, steps func(*ledgerScript)) {
		s := newLedgerScript(t, kind, format, policy)
		steps(s)
		if err := s.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fixtures[name] = s.Competition
	}
	person, team := ParticipantKindPerson, ParticipantKindTeam

	script("individual entries", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.enrollPerson(1)
		s.request("request-2", 2)
		s.request("request-3", 3)
		s.enrollPerson(4)
		s.request("request-5", 5)
		s.withdrawIndividual("leave-2", 2) // promotes 3
		s.withdrawReleased("leave-1", "entry-1")
		s.request("return-2", 2)
		s.withdrawIndividual("leave-3", 3) // promotes 5
		s.withdrawIndividual("leave-2-again", 2)
		s.request("request-6", 6)
	})
	script("released commands continue individual entries", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.request("request-1", 1)
		s.request("request-2", 2)
		s.request("request-3", 3)
		s.withdrawReleased("leave-1", "entry-1") // promotes 3
		s.enrollPerson(1)
		s.withdrawReleased("leave-1-again", "entry-1")
		s.enrollPerson(4)
	})
	script("managed people", person, knockout, EnrollmentPolicyApprovalRequired, func(s *ledgerScript) {
		s.managed((*Competition).inviteManagedEntry, "invite-1", 1, "organiser")
		s.managed((*Competition).acceptManagedEntry, "accept-1", 1, "self")
		s.managed((*Competition).requestManagedEntry, "request-2", 2, "self")
		s.managed((*Competition).rejectManagedEntry, "reject-2", 2, "organiser")
		s.managed((*Competition).requestManagedEntry, "request-2-again", 2, "self")
		s.managed((*Competition).approveManagedEntry, "approve-2", 2, "organiser")
		s.managed((*Competition).requestManagedEntry, "request-3", 3, "self")
		s.managed((*Competition).approveManagedEntry, "approve-3", 3, "organiser") // waits
		s.managed((*Competition).inviteManagedEntry, "invite-4", 4, "organiser")
		s.managed((*Competition).revokeManagedInvitation, "revoke-4", 4, "organiser")
		s.managed((*Competition).inviteManagedEntry, "invite-5", 5, "organiser")
		s.managed((*Competition).withdrawManagedEntry, "withdraw-1", 1, "self") // promotes 3
		s.managed((*Competition).requestManagedEntry, "request-6", 6, "self")
		s.managed((*Competition).withdrawManagedEntry, "withdraw-6", 6, "self")
	})
	script("managed teams", team, knockout, EnrollmentPolicyApprovalRequired, func(s *ledgerScript) {
		s.managed((*Competition).requestManagedEntry, "request-1", 1, "captain")
		s.managed((*Competition).acceptManagedEntry, "accept-1", 1, "captain")
		s.managed((*Competition).approveManagedEntry, "approve-1", 1, "organiser")
		s.managed((*Competition).inviteManagedEntry, "invite-2", 2, "organiser")
		s.managed((*Competition).acceptManagedEntry, "accept-2", 2, "captain")
	})
	script("mixed ledgers", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.managed((*Competition).requestManagedEntry, "request-1", 1, "self")
		s.enrollPerson(2)
		s.enrollPerson(3) // waits
		s.managed((*Competition).requestManagedEntry, "request-4", 4, "self")
		s.managed((*Competition).withdrawManagedEntry, "withdraw-1", 1, "self") // promotes 3
		s.withdrawReleased("leave-2", "entry-2")                                // promotes 4
		s.managed((*Competition).requestManagedEntry, "request-5", 5, "self")
		s.request("request-6", 6)
		s.withdrawReleased("leave-3", "entry-3") // promotes 5
		s.managed((*Competition).requestManagedEntry, "request-7", 7, "self")
		s.managed((*Competition).withdrawManagedEntry, "withdraw-4", 4, "self") // promotes 6
		s.withdrawIndividual("leave-6", 6)                                      // promotes 7
		s.managed((*Competition).withdrawManagedEntry, "withdraw-7", 7, "self")
	})
	script("managed withdrawal after the lock", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.managed((*Competition).requestManagedEntry, "request-1", 1, "self")
		s.managed((*Competition).requestManagedEntry, "request-2", 2, "self")
		s.lock()
		s.managed((*Competition).withdrawManagedEntry, "withdraw-1", 1, "self")
		s.decide("forfeit", &s.Stages[0].Contests[0], AdjudicationActionForfeit, s.tick(), func(input *AdjudicationInput) {
			input.ForfeitedEntryID = "managed-entry-1"
		})
	})
	script("cancelled", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.enrollPerson(1)
		s.lock()
	})

	two := Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2}
	script("play", person, two, EnrollmentPolicyOpen, func(s *ledgerScript) {
		for index := 1; index <= 4; index++ {
			s.enrollPerson(index)
		}
		s.lock()
		first, second := &s.Stages[0].Contests[0], &s.Stages[0].Contests[1]
		prepareContestForPlay(t, s.Competition, first)
		scriptStep(s, func() (SubmitResultOutcome, error) {
			return submitCompletedExecutionEvent(t, s.Competition, "tie", finishedResult("tie", first, 1, 1), testNow.Add(time.Minute))
		})
		s.decide("replay", first, AdjudicationActionReplay, testNow.Add(2*time.Minute), nil)
		s.launch("launch-again", first, "instance-again", testNow.Add(3*time.Minute))
		s.event(contract4competios.LifecycleEventStarted, "start-again", first, testNow.Add(4*time.Minute))
		scriptStep(s, func() (SubmitResultOutcome, error) {
			return submitCompletedExecutionEvent(t, s.Competition, "settled", finishedResult("settled", first), testNow.Add(5*time.Minute))
		})
		prepareContestForLaunch(t, s.Competition, second)
	})
	script("replay waits for a launch", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.enrollPerson(1)
		s.enrollPerson(2)
		s.lock()
		contest := &s.Stages[0].Contests[0]
		prepareContestForPlay(t, s.Competition, contest)
		scriptStep(s, func() (SubmitResultOutcome, error) {
			return submitCompletedExecutionEvent(t, s.Competition, "tie", finishedResult("tie", contest, 1, 1), testNow.Add(time.Minute))
		})
		s.decide("replay", contest, AdjudicationActionReplay, testNow.Add(2*time.Minute), nil)
	})
	script("tie", person, knockout, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.enrollPerson(1)
		s.enrollPerson(2)
		s.lock()
		contest := &s.Stages[0].Contests[0]
		prepareContestForPlay(t, s.Competition, contest)
		scriptStep(s, func() (SubmitResultOutcome, error) {
			return submitCompletedExecutionEvent(t, s.Competition, "tie", finishedResult("tie", contest, 1, 1), testNow.Add(time.Minute))
		})
	})
	script("started and scheduling", person, two, EnrollmentPolicyOpen, func(s *ledgerScript) {
		for index := 1; index <= 4; index++ {
			s.enrollPerson(index)
		}
		s.lock()
		first, second := &s.Stages[0].Contests[0], &s.Stages[0].Contests[1]
		prepareContestForPlay(t, s.Competition, first)
		scriptStep(s, func() (SchedulingOutcome, error) {
			outcome, _, err := s.reserveScheduling("schedule-second", SchedulingIntent{ContestID: second.ID, WindowStartsAt: testNow, WindowEndsAt: testNow.Add(time.Hour), DeadlineAt: testNow.Add(30 * time.Minute)}, testNow)
			return outcome, err
		})
	})
	script("failed execution and missed deadline", person, two, EnrollmentPolicyOpen, func(s *ledgerScript) {
		for index := 1; index <= 4; index++ {
			s.enrollPerson(index)
		}
		s.lock()
		first, second := &s.Stages[0].Contests[0], &s.Stages[0].Contests[1]
		prepareContestForPlay(t, s.Competition, first)
		s.event(contract4competios.LifecycleEventCancelled, "stopped", first, testNow.Add(time.Minute))
		intent := SchedulingIntent{ContestID: second.ID, WindowStartsAt: testNow, WindowEndsAt: testNow.Add(5 * time.Hour), DeadlineAt: testNow.Add(time.Hour)}
		scriptStep(s, func() (SchedulingOutcome, error) {
			return s.requestScheduling("schedule-second", intent, "request-second", testNow)
		})
		scriptStep(s, func() (SchedulingOutcome, error) {
			return s.markSchedulingDeadlineMissed("late-second", second.ID, intent.DeadlineAt)
		})
		s.decide("confirm-second", second, AdjudicationActionConfirm, intent.DeadlineAt.Add(time.Minute), func(input *AdjudicationInput) {
			input.ConfirmedStartAt = testNow.Add(2 * time.Hour)
		})
		s.decide("void-second", second, AdjudicationActionVoid, intent.DeadlineAt.Add(2*time.Minute), nil)
	})
	script("byes", person, Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: 2}, EnrollmentPolicyOpen, func(s *ledgerScript) {
		for index := 1; index <= 3; index++ {
			s.enrollPerson(index)
		}
		s.lock()
	})
	script("round robin", person, Format{Kind: FormatKindRoundRobin}, EnrollmentPolicyOpen, func(s *ledgerScript) {
		s.enrollPerson(1)
		s.enrollPerson(2)
		s.lock()
		for index := range s.Stages[0].Contests {
			recordRRResult(t, s.Competition, s.Stages[0].Contests[index].ID, 1, 2)
		}
	})
	provider := newProviderExecutionFixture(t)
	if _, err := provider.competition.acceptExecutionEvent("provider-started", mustExecutionEvent(t, executionStartedPayload(provider.competition, provider.contest, "provider-started", testNow.Add(time.Minute)))); err != nil {
		t.Fatal(err)
	}
	fixtures["provider execution"] = provider.competition
	return fixtures
}

// documentMutator changes one JSON document in one place at a time.
type documentMutator struct {
	document any
	// seen holds the values that the fields of any document use, so that a
	// forged value can be a plausible one.
	seen  map[string][]any
	visit func(change string)
}

const maxForgedValues = 2

func decodeDocument(t *testing.T, encoded []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		t.Fatal(err)
	}
	return document
}

func collectFieldValues(seen map[string][]any, field string, value any) {
	if value == nil {
		return
	}
	known := slices.ContainsFunc(seen[field], func(other any) bool { return fmt.Sprint(other) == fmt.Sprint(value) })
	if !known && len(seen[field]) < 40 {
		seen[field] = append(seen[field], value)
	}
	switch value := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(value)) {
			collectFieldValues(seen, key, value[key])
		}
	case []any:
		for _, item := range value {
			collectFieldValues(seen, field+"[]", item)
		}
	}
}

func (m *documentMutator) walk(path, field string, value any, set func(any)) {
	replace := func(change string, replacement any) {
		set(replacement)
		m.visit(path + " " + change)
		set(value)
	}
	forged := 0
	for _, other := range m.seen[field] {
		if forged == maxForgedValues {
			break
		}
		if fmt.Sprint(other) != fmt.Sprint(value) {
			forged++
			replace("forged", other)
		}
	}
	switch value := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(value)) {
			item := value[key]
			if !isZeroValue(item) {
				delete(value, key)
				m.visit(path + "." + key + " removed")
				value[key] = item
			}
			m.walk(path+"."+key, key, item, func(next any) { value[key] = next })
		}
	case []any:
		for index, item := range value {
			replace(fmt.Sprintf("without [%d]", index), slices.Concat(value[:index], value[index+1:]))
			replace(fmt.Sprintf("with [%d] twice", index), slices.Concat(value[:index+1], value[index:]))
			if index > 0 {
				swapped := slices.Clone(value)
				swapped[index-1], swapped[index] = swapped[index], swapped[index-1]
				replace(fmt.Sprintf("with [%d] moved", index), swapped)
			}
			m.walk(fmt.Sprintf("%s[%d]", path, index), field+"[]", item, func(next any) { value[index] = next })
		}
	case string:
		if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
			replace("later", at.Add(17*time.Second).Format(time.RFC3339Nano))
			replace("earlier", at.Add(-17*time.Second).Format(time.RFC3339Nano))
			if isZeroValue(value) {
				return
			}
			replace("never", time.Time{}.Format(time.RFC3339Nano))
			return
		}
		if value != "" {
			replace("emptied", "")
		}
		replace("changed", value+"x")
	case json.Number:
		number, err := value.Int64()
		if err != nil {
			panic(err)
		}
		for _, next := range []int64{number + 1, number - 1, -1} {
			replace("changed", next)
		}
	case bool:
		replace("flipped", !value)
	}
}

var pathIndex = regexp.MustCompile(`\[\d+\]`)

// resealEntryReceipts gives every entry receipt the payload hash that fits its
// content, as a forger who knows the format would. It reports whether that
// changed any hash.
func resealEntryReceipts(c *Competition) bool {
	changed := false
	for commandID, command := range c.ProcessedCommands {
		hash := command.PayloadHash
		switch {
		case isManagedEntryAction(command.Action):
			var receipt managedEntryMutationReceipt
			if json.Unmarshal(command.Outcome, &receipt) == nil {
				hash = commandPayloadHash(command.Action, managedMutationPayloadForReceipt(c.ID, command.PreviousAggregateVersion, receipt))
			}
		case command.Action == entryActionRequestIndividual || command.Action == entryActionWithdrawIndividual:
			var outcome IndividualEntryMutationOutcome
			if json.Unmarshal(command.Outcome, &outcome) == nil && len(outcome.Entry.History) > 0 {
				last := outcome.Entry.History[len(outcome.Entry.History)-1]
				hash = commandPayloadHash(command.Action, individualEntryCommandPayload{
					ExpectedAggregateVersion: command.PreviousAggregateVersion, EntryID: outcome.Entry.EntryID, ParticipantID: outcome.Entry.ParticipantID,
					ActorUserID: last.ActorUserID, AuthorityEvidenceID: last.AuthorityEvidenceID,
				})
			}
		}
		if hash != command.PayloadHash {
			command.PayloadHash = hash
			c.ProcessedCommands[commandID] = command
			changed = true
		}
	}
	return changed
}

// isZeroValue reports whether a field reads the same when it is missing.
func isZeroValue(value any) bool {
	switch fmt.Sprint(value) {
	case "", "0", "false", "[]", "map[]", "<nil>", "0001-01-01T00:00:00Z":
		return true
	}
	return false
}

// TestValidateNoticesStoredChanges changes every stored field of a set of
// valid Competitions, one at a time, and lists the ones that Validate accepts.
// The list is the record of what a Competition does not prove about itself: a
// path that appears in it, or leaves it, is a change of that guarantee.
func TestValidateNoticesStoredChanges(t *testing.T) {
	t.Parallel()
	fixtures := recordedCompetitions(t)
	seen := make(map[string][]any)
	encoded := make(map[string][]byte)
	for _, name := range slices.Sorted(maps.Keys(fixtures)) {
		document, err := json.Marshal(fixtures[name])
		if err != nil {
			t.Fatal(err)
		}
		encoded[name] = document
		collectFieldValues(seen, "", decodeDocument(t, document))
	}
	var mutex sync.Mutex
	accepted := make(map[string]string)
	accept := func(name, change string) {
		path, _, _ := strings.Cut(commandInPath.ReplaceAllString(pathIndex.ReplaceAllString(change, "[]"), "processedCommands.*"), " ")
		mutex.Lock()
		defer mutex.Unlock()
		accepted[path] = name + ": " + change
	}
	t.Run("fixtures", func(t *testing.T) {
		for name, original := range encoded {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				mutator := &documentMutator{document: decodeDocument(t, original), seen: seen}
				mutator.visit = func(change string) {
					mutated, err := json.Marshal(mutator.document)
					if err != nil {
						t.Fatal(err)
					}
					var competition Competition
					if json.Unmarshal(mutated, &competition) != nil {
						return
					}
					if competition.Validate() == nil {
						accept(name, change)
					} else if resealEntryReceipts(&competition) && competition.Validate() == nil {
						accept(name, "resealed:"+change)
					}
				}
				root := mutator.document.(map[string]any)
				for _, key := range slices.Sorted(maps.Keys(root)) {
					mutator.walk(key, key, root[key], func(next any) { root[key] = next })
				}
			})
		}
	})
	want := strings.Fields(unprotectedFields)
	for _, path := range slices.Sorted(maps.Keys(accepted)) {
		if !slices.Contains(want, path) {
			t.Errorf("Validate accepts a change of %s (%s)", path, accepted[path])
		}
	}
	for _, path := range want {
		if accepted[path] == "" {
			t.Errorf("Validate protects %s now; drop it from the list", path)
		}
	}
}

var commandInPath = regexp.MustCompile(`processedCommands\.[^. ]+`)

// unprotectedFields are what Validate cannot check. "resealed" means that the
// receipt's payload hash refuses the change, and only a forger who recomputes
// the hash gets past it.
const unprotectedFields = `
cancelledAt
completedAt
createdAt
enrollmentPolicy
entries
entries[]
entries[].acceptance
entries[].acceptance.acceptedAt
entries[].acceptance.actorRole
entries[].acceptance.actorUserID
entries[].acceptance.evidenceID
entries[].id
entries[].participantID
entries[].seedRank
entries[].withdrawnAt
executionPolicy.participantScheduled
executionPolicy.providerExecuted.runWindowEnd
executionPolicy.providerExecuted.runWindowStart
lockedAt
name
ownerSpaceID
processedCommands.*
processedCommands.*.outcome
processedCommands.*.outcome.Action
processedCommands.*.outcome.AdvancedEntryIDs
processedCommands.*.outcome.Cancelled
processedCommands.*.outcome.CompetitionEnded
processedCommands.*.outcome.ContestID
processedCommands.*.outcome.ContestStatus
processedCommands.*.outcome.Status
processedCommands.*.outcome.Waitlisted
processedCommands.*.outcome.entry.waitlistPosition
processedCommands.*.payloadHash
processedCommands.*.processedAt
resealed:processedCommands.*.outcome.attempt.acceptedEntry.acceptance.acceptedAt
resealed:processedCommands.*.outcome.attempt.acceptedEntry.roster
resealed:processedCommands.*.outcome.attempt.acceptedEntry.roster[].userID
resealed:processedCommands.*.outcome.attempt.acceptedEntry.withdrawnAt
resealed:processedCommands.*.outcome.attempt.entryID
resealed:processedCommands.*.outcome.attempt.participantID
resealed:processedCommands.*.outcome.attempt.reset.acceptedEntry.acceptance.acceptedAt
resealed:processedCommands.*.outcome.attempt.reset.acceptedEntry.withdrawnAt
resealed:processedCommands.*.outcome.attempt.reset.selectedMembers
resealed:processedCommands.*.outcome.attempt.transition.authorityReservation.expiresAt
resealed:processedCommands.*.outcome.attempt.transition.authorityReservation.providerID
resealed:processedCommands.*.outcome.attempt.transition.authorityReservation.reservationID
resealed:processedCommands.*.outcome.attempt.transition.authorityReservation.reservedAt
resealed:processedCommands.*.outcome.attempt.transition.authorityReservation.revision
resealed:processedCommands.*.outcome.entry.history[].actorUserID
resealed:processedCommands.*.outcome.entry.history[].authorityEvidenceID
resealed:processedCommands.*.outcome.promotedAttempt.transition.authorityReservation.expiresAt
resealed:processedCommands.*.outcome.promotedAttempt.transition.authorityReservation.providerID
resealed:processedCommands.*.outcome.promotedAttempt.transition.authorityReservation.reservationID
resealed:processedCommands.*.outcome.promotedAttempt.transition.authorityReservation.reservedAt
resealed:processedCommands.*.outcome.promotedAttempt.transition.authorityReservation.revision
resealed:processedCommands.*.payloadHash
rosterPolicy
rosterPolicy.maxTeamMembers
rosterPolicy.minTeamMembers
seeding.actorUserID
seeding.frozenAt
stages[].contests[].adjudications
stages[].contests[].adjudications[].actorUserID
stages[].contests[].adjudications[].affectedRevision
stages[].contests[].adjudications[].confirmedStartAt
stages[].contests[].adjudications[].createdAt
stages[].contests[].adjudications[].id
stages[].contests[].adjudications[].placements[].rank
stages[].contests[].adjudications[].reason
stages[].contests[].executionEvents
stages[].contests[].executionEvents[].event.result.evidence.participantScheduled
stages[].contests[].index
stages[].contests[].lineups[].lockedAt
stages[].contests[].pendingExecution.requestedAt
stages[].contests[].pendingScheduling.commandID
stages[].contests[].pendingScheduling.requestedAt
stages[].contests[].results
stages[].contests[].results[].adapterID
stages[].contests[].results[].evidence
stages[].contests[].results[].evidence.participantScheduled
stages[].contests[].results[].evidence.profileKind
stages[].contests[].results[].evidence.replay
stages[].contests[].results[].evidence.replay.reference
stages[].contests[].results[].evidence.replay.state
stages[].contests[].results[].executionCommandID
stages[].contests[].results[].executionEventID
stages[].contests[].results[].executionRequestID
stages[].contests[].results[].id
stages[].contests[].results[].outcome.CompetitionEnded
stages[].contests[].results[].placements
stages[].contests[].results[].placements[].rank
stages[].contests[].results[].providerID
stages[].contests[].results[].providerInstanceID
stages[].contests[].results[].rulesetVersion
stages[].contests[].results[].submittedAt
stages[].contests[].revision
stages[].contests[].scheduling
stages[].contests[].scheduling.confirmedStartAt
stages[].contests[].scheduling.deadlineAt
stages[].contests[].scheduling.requestID
stages[].contests[].scheduling.windowEndsAt
stages[].contests[].scheduling.windowStartsAt
stages[].contests[].stageIndex
stages[].contests[].startedAt
stages[].contests[].status
stages[].index
stages[].name
waitlist
withdrawals
withdrawals[].entrySnapshot
withdrawals[].entrySnapshot.acceptance
withdrawals[].entrySnapshot.acceptance.acceptedAt
withdrawals[].entrySnapshot.acceptance.actorRole
withdrawals[].entrySnapshot.acceptance.actorUserID
withdrawals[].entrySnapshot.acceptance.evidenceID
withdrawals[].entrySnapshot.participantID
withdrawals[].entrySnapshot.seedRank
`
