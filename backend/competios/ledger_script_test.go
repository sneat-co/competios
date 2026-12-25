package competios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ledgerScript applies commands to a Competition one minute apart.
type ledgerScript struct {
	*Competition
	t   *testing.T
	now time.Time
}

func newLedgerScript(t *testing.T, kind ParticipantKind, format Format, policy EnrollmentPolicy) *ledgerScript {
	t.Helper()
	input := newTestCompetition(t, kind, format).creationInput()
	input.EnrollmentPolicy = policy
	competition, err := NewCompetitionGenesisCandidate(input, "create")
	if err != nil {
		t.Fatal(err)
	}
	return &ledgerScript{Competition: competition, t: t, now: testNow}
}

func scriptStep[T any](s *ledgerScript, step func() (T, error)) T {
	s.t.Helper()
	outcome, err := step()
	if err != nil {
		s.t.Fatal(err)
	}
	return outcome
}

func (s *ledgerScript) tick() time.Time {
	s.now = s.now.Add(time.Minute)
	return s.now
}

// enrollPerson uses the released command that predates the entry ledgers.
func (s *ledgerScript) enrollPerson(index int) {
	entry := testEntry(index, s.ParticipantKind)
	entry.Acceptance.ActorRole = "self"
	entry.Acceptance.AcceptedAt = s.tick()
	scriptStep(s, func() (EnrollOutcome, error) {
		return s.enroll(fmt.Sprintf("enroll-%d", index), entry, s.now)
	})
}

func (s *ledgerScript) request(commandID string, index int) {
	scriptStep(s, func() (IndividualEntryMutationOutcome, error) {
		return s.requestIndividualEntry(requestIndividualEntryCommand{
			CommandID: commandID, ExpectedAggregateVersion: s.Version,
			EntryID: EntryID(fmt.Sprintf("entry-%d", index)), ParticipantID: ParticipantID(fmt.Sprintf("participant-%d", index)),
			ActorUserID: fmt.Sprintf("user-%d", index), AuthorityEvidenceID: "evidence-" + commandID,
		}, s.tick())
	})
}

func (s *ledgerScript) withdrawIndividual(commandID string, index int) {
	scriptStep(s, func() (IndividualEntryMutationOutcome, error) {
		return s.withdrawIndividualEntry(withdrawIndividualEntryCommand{
			CommandID: commandID, ExpectedAggregateVersion: s.Version,
			EntryID: EntryID(fmt.Sprintf("entry-%d", index)), ParticipantID: ParticipantID(fmt.Sprintf("participant-%d", index)),
			ActorUserID: fmt.Sprintf("user-%d", index), AuthorityEvidenceID: "evidence-" + commandID,
		}, s.tick())
	})
}

func (s *ledgerScript) withdrawReleased(commandID string, entryID EntryID) {
	scriptStep(s, func() (WithdrawalOutcome, error) { return s.withdraw(commandID, entryID, s.tick()) })
}

type managedEntryStep func(*Competition, managedEntryCommand, time.Time) (ManagedEntryMutationOutcome, error)

// managed applies one managed entry command. The entry's participant acts for
// itself, or the organiser when actorRole says so.
func (s *ledgerScript) managed(step managedEntryStep, commandID string, index int, actorRole string) ManagedEntryMutationOutcome {
	s.t.Helper()
	command := s.managedCommand(commandID, index, actorRole)
	return scriptStep(s, func() (ManagedEntryMutationOutcome, error) { return step(s.Competition, command, s.now) })
}

func (s *ledgerScript) managedCommand(commandID string, index int, actorRole string) managedEntryCommand {
	s.t.Helper()
	entryID := EntryID(fmt.Sprintf("managed-entry-%d", index))
	attempt, position, err := s.managedAttemptByEntryID(entryID)
	if err != nil {
		s.t.Fatal(err)
	}
	starts := strings.HasPrefix(commandID, "invite") || strings.HasPrefix(commandID, "request")
	if position < 0 || starts {
		attempt = ManagedEntryAttempt{EntryID: entryID, ParticipantID: ParticipantID(fmt.Sprintf("managed-participant-%d", index)), Kind: s.ParticipantKind, Origin: ManagedEntryOriginRequest}
		if strings.HasPrefix(commandID, "invite") {
			attempt.Origin = ManagedEntryOriginInvitation
		}
		if s.ParticipantKind == ParticipantKindTeam {
			attempt.SelectedMembers = []RosterMember{{UserID: fmt.Sprintf("member-%d-a", index)}}
		}
	}
	actorID := fmt.Sprintf("user-%d", index)
	if actorRole == "organiser" {
		actorID = "organiser-1"
	}
	command := managedCommandForAttempt(s.Competition, commandID, attempt, actorID, actorRole, "evidence-"+commandID)
	now := s.tick()
	command.AuthorityReservation.ReservedAt = now
	command.AuthorityReservation.ExpiresAt = now.Add(time.Minute)
	switch {
	case strings.HasPrefix(commandID, "accept"):
		command.AcceptedAt = now
		if s.ParticipantKind == ParticipantKindTeam {
			command.AcceptedRoster = []RosterMember{{UserID: fmt.Sprintf("member-%d-a", index)}, {UserID: fmt.Sprintf("member-%d-b", index)}}
		}
	case strings.HasPrefix(commandID, "request") && s.ParticipantKind == ParticipantKindPerson:
		command.AcceptedAt = now
	}
	return command
}

func (s *ledgerScript) lock() {
	order := make([]EntryID, len(s.Entries))
	for index, entry := range s.Entries {
		order[index] = entry.ID
	}
	scriptStep(s, func() (LockEnrollmentOutcome, error) {
		return s.lockEnrollment("lock", SeedInput{Policy: SeedPolicyAdmin, AdminOrder: order, ActorUserID: "organiser-1"}, s.tick())
	})
}

func (s *ledgerScript) decide(commandID string, contest *Contest, action AdjudicationAction, at time.Time, change func(*AdjudicationInput)) {
	input := AdjudicationInput{ID: commandID, ContestID: contest.ID, Action: action, ActorUserID: "organiser-1", Reason: "decided", ExpectedRevision: contest.Revision}
	if change != nil {
		change(&input)
	}
	scriptStep(s, func() (AdjudicationOutcome, error) { return s.adjudicate(commandID, input, at) })
}

func (s *ledgerScript) launch(commandID string, contest *Contest, instance string, at time.Time) {
	request := scriptStep(s, func() (contract4competios.ExecutionRequest, error) {
		return buildParticipantScheduledExecutionRequest(*s.Competition, *contest, commandID, testExecutionProvider{})
	})
	scriptStep(s, func() (LaunchContestOutcome, error) {
		outcome, _, err := s.reserveExecution(commandID, request, at)
		return outcome, err
	})
	scriptStep(s, func() (LaunchContestOutcome, error) {
		return s.bindExecution(commandID, request, ExecutionReceiptForTest(request, instance), at)
	})
}

func (s *ledgerScript) event(kind contract4competios.LifecycleEventKind, commandID string, contest *Contest, at time.Time) {
	payload := executionStartedPayload(s.Competition, contest, commandID, at)
	payload.Kind = kind
	if kind == contract4competios.LifecycleEventCancelled {
		payload.Failure = &contract4competios.ExecutionFailure{Code: "operator-cancelled"}
	}
	scriptStep(s, func() (EventAcknowledgementOutcome, error) {
		return s.acceptExecutionEvent(commandID, mustExecutionEvent(s.t, payload))
	})
}

var knockout = Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}
