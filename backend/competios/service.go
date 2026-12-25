package competios

import (
	"context"
	"errors"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type Service struct {
	repository             Repository
	enrollmentAuthorizer   EnrollmentAuthorizer
	teamAuthority          TeamAuthority
	adjudicationAuthorizer AdjudicationAuthorizer
	rulesets               RulesetValidator
	scheduling             SchedulingPort
	executionProvider      ExecutionProvider
}

func NewService(
	repository Repository,
	enrollmentAuthorizer EnrollmentAuthorizer,
	teamAuthority TeamAuthority,
	adjudicationAuthorizer AdjudicationAuthorizer,
	rulesets RulesetValidator,
	scheduling SchedulingPort,
	executionProvider ExecutionProvider,
) (*Service, error) {
	if repository == nil ||
		enrollmentAuthorizer == nil ||
		adjudicationAuthorizer == nil ||
		rulesets == nil ||
		scheduling == nil ||
		executionProvider == nil ||
		executionProvider.ProviderID() == "" ||
		executionProvider.AdapterID() == "" ||
		executionProvider.GameID() == "" {
		return nil, ErrPortNotConfigured
	}
	return &Service{
		repository:             repository,
		enrollmentAuthorizer:   enrollmentAuthorizer,
		teamAuthority:          teamAuthority,
		adjudicationAuthorizer: adjudicationAuthorizer,
		rulesets:               rulesets,
		scheduling:             scheduling,
		executionProvider:      executionProvider,
	}, nil
}

func (s *Service) CreateCompetition(
	ctx context.Context,
	commandID string,
	input NewCompetitionInput,
) (CreateCompetitionOutcome, *Competition, error) {
	existing, err := s.repository.Get(ctx, input.ID)
	if err == nil {
		return replayCreateCompetition(existing, commandID, input)
	}
	if !errors.Is(err, ErrCompetitionNotFound) {
		return CreateCompetitionOutcome{}, nil, err
	}
	if err := s.rulesets.ValidateCompetition(ctx, rulesetRefFromInput(input)); err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	competition, err := NewCompetitionGenesisCandidate(input, commandID)
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	if err := s.repository.Create(ctx, competition); err != nil {
		if !errors.Is(err, ErrCompetitionAlreadyExists) {
			return CreateCompetitionOutcome{}, nil, err
		}
		existing, err := s.repository.Get(ctx, input.ID)
		if err != nil {
			return CreateCompetitionOutcome{}, nil, err
		}
		return replayCreateCompetition(existing, commandID, input)
	}
	clone, err := CloneCompetition(competition)
	return CreateCompetitionOutcome{CompetitionID: competition.ID}, clone, err
}

func (s *Service) GetCompetition(
	ctx context.Context,
	competitionID CompetitionID,
) (*Competition, error) {
	return s.repository.Get(ctx, competitionID)
}

// change runs one command in a repository transaction. A command that fails or
// is not committed has no outcome.
func change[T any](ctx context.Context, repository Repository, id CompetitionID, command func(*Competition) (T, error)) (T, error) {
	var outcome T
	_, err := repository.Update(ctx, id, func(competition *Competition) error {
		var err error
		outcome, err = command(competition)
		return err
	})
	if err != nil {
		var none T
		return none, err
	}
	return outcome, nil
}

// reservation is the answer of a command that reserves a contest before it
// calls a provider. A completed command has nothing left to do.
type reservation[T any] struct {
	outcome   T
	completed bool
}

// refuseUnversioned refuses a protected command without an expected version.
func refuseUnversioned(expectedVersion int64) error {
	if expectedVersion < 1 {
		return ErrCompetitionStaleVersion
	}
	return nil
}

func (s *Service) Enroll(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	entry Entry,
	now time.Time,
) (EnrollOutcome, error) {
	return s.enroll(ctx, competitionID, commandID, unfenced, entry, now)
}

// EnrollAtVersion is the protected organiser form of enrollment. Authority
// and rules are checked against a current clone, while the expected aggregate
// revision is enforced inside the repository update transaction.
func (s *Service) EnrollAtVersion(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	expectedVersion int64,
	entry Entry,
	now time.Time,
) (EnrollOutcome, error) {
	if err := refuseUnversioned(expectedVersion); err != nil {
		return EnrollOutcome{}, err
	}
	return s.enroll(ctx, competitionID, commandID, expectedVersion, entry, now)
}

func (s *Service) enroll(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, entry Entry, now time.Time) (EnrollOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return EnrollOutcome{}, err
	}
	entry = current.enrollmentReplayPayload(commandID, entry)
	if _, outcome, replayed, err := startCommand[EnrollOutcome](current, commandID, "enroll", entry); err != nil || replayed {
		return outcome, err
	}
	if err := s.enrollmentAuthorizer.AuthorizeEnrollment(ctx, *current, cloneEntry(entry)); err != nil {
		return EnrollOutcome{}, err
	}
	if entry.Kind == ParticipantKindTeam {
		if s.teamAuthority == nil {
			return EnrollOutcome{}, ErrPortNotConfigured
		}
		if err := s.teamAuthority.ValidateTeamAcceptance(
			ctx,
			SpaceID(entry.ParticipantID),
			entry.Acceptance,
			append([]RosterMember(nil), entry.Roster...),
		); err != nil {
			return EnrollOutcome{}, err
		}
	}
	if err := s.rulesets.ValidateEntry(ctx, rulesetRef(*current), cloneEntry(entry)); err != nil {
		return EnrollOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (EnrollOutcome, error) {
		return competition.enrollAtVersion(commandID, entry, expectedVersion, now)
	})
}

func (s *Service) Withdraw(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	entryID EntryID,
	now time.Time,
) (WithdrawalOutcome, error) {
	return change(ctx, s.repository, competitionID, func(competition *Competition) (WithdrawalOutcome, error) {
		return competition.withdraw(commandID, entryID, now)
	})
}

func (s *Service) AdjudicateContest(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	input AdjudicationInput,
	now time.Time,
) (AdjudicationOutcome, error) {
	input.Placements = append([]Placement(nil), input.Placements...)
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return AdjudicationOutcome{}, err
	}
	if _, outcome, replayed, err := startCommand[AdjudicationOutcome](current, commandID, "adjudicate-contest", input); err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(current.Stages, input.ContestID)
	if contest == nil {
		return AdjudicationOutcome{}, ErrContestNotFound
	}
	if err := s.adjudicationAuthorizer.AuthorizeAdjudication(ctx, *current, *contest, input); err != nil {
		return AdjudicationOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (AdjudicationOutcome, error) {
		return competition.adjudicate(commandID, input, now)
	})
}

func (s *Service) LockEnrollment(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	seeding SeedInput,
	now time.Time,
) (LockEnrollmentOutcome, error) {
	return change(ctx, s.repository, competitionID, func(competition *Competition) (LockEnrollmentOutcome, error) {
		return competition.lockEnrollment(commandID, seeding, now)
	})
}

// LockEnrollmentAtVersion is the protected organiser form of LockEnrollment.
// The expected revision is checked by Competition.lockEnrollment inside the
// repository Update callback, so another writer cannot win between a console
// refresh and bracket construction.
func (s *Service) LockEnrollmentAtVersion(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, seeding SeedInput, now time.Time) (LockEnrollmentOutcome, error) {
	if err := refuseUnversioned(expectedVersion); err != nil {
		return LockEnrollmentOutcome{}, err
	}
	seeding.ExpectedCompetitionVersion = expectedVersion
	return s.LockEnrollment(ctx, competitionID, commandID, seeding, now)
}

// participantScheduled loads a Competition whose contests people schedule. A
// provider-executed competition must never carry scheduling requests,
// confirmed human starts, negotiation deadlines or lineups.
func (s *Service) participantScheduled(ctx context.Context, competitionID CompetitionID) (*Competition, error) {
	competition, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return nil, err
	}
	if err := requireParticipantScheduled(competition.ExecutionPolicy); err != nil {
		return nil, err
	}
	return competition, nil
}

func (s *Service) RequestScheduling(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	windowStartsAt time.Time,
	windowEndsAt time.Time,
	deadlineAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	intent := SchedulingIntent{ContestID: contestID, WindowStartsAt: windowStartsAt, WindowEndsAt: windowEndsAt, DeadlineAt: deadlineAt}
	return s.requestScheduling(ctx, competitionID, commandID, unfenced, intent, now)
}

// RequestSchedulingAtVersion fences both sides of the external scheduling
// request. An exact pending reservation may resume after a transient provider
// failure; any intervening aggregate mutation makes the command stale.
func (s *Service) RequestSchedulingAtVersion(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	expectedVersion int64,
	contestID ContestID,
	windowStartsAt time.Time,
	windowEndsAt time.Time,
	deadlineAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	if err := refuseUnversioned(expectedVersion); err != nil {
		return SchedulingOutcome{}, err
	}
	intent := SchedulingIntent{ContestID: contestID, WindowStartsAt: windowStartsAt, WindowEndsAt: windowEndsAt, DeadlineAt: deadlineAt}
	return s.requestScheduling(ctx, competitionID, commandID, expectedVersion, intent, now)
}

func (s *Service) requestScheduling(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, intent SchedulingIntent, now time.Time) (SchedulingOutcome, error) {
	current, err := s.participantScheduled(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if _, outcome, replayed, err := startReservedCommand[SchedulingOutcome](current, commandID, "request-scheduling", intent, intent.ContestID); err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(current.Stages, intent.ContestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	reserved, err := change(ctx, s.repository, competitionID, func(competition *Competition) (reserved reservation[SchedulingOutcome], err error) {
		reserved.outcome, reserved.completed, err = competition.reserveSchedulingAtVersion(commandID, intent, expectedVersion, now)
		return reserved, err
	})
	if err != nil || reserved.completed {
		return reserved.outcome, err
	}
	requestID, err := s.scheduling.CreateSchedulingRequest(
		ctx, commandID, competitionID, *contest, intent.WindowStartsAt, intent.WindowEndsAt, intent.DeadlineAt,
	)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (SchedulingOutcome, error) {
		return competition.bindSchedulingAtVersion(commandID, intent, expectedVersion, requestID, now)
	})
}

func (s *Service) ConfirmSchedule(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	startsAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	return s.confirmSchedule(ctx, competitionID, commandID, unfenced, contestID, startsAt, now)
}

func (s *Service) ConfirmScheduleAtVersion(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	expectedVersion int64,
	contestID ContestID,
	startsAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	if err := refuseUnversioned(expectedVersion); err != nil {
		return SchedulingOutcome{}, err
	}
	return s.confirmSchedule(ctx, competitionID, commandID, expectedVersion, contestID, startsAt, now)
}

func (s *Service) confirmSchedule(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, contestID ContestID, startsAt, now time.Time) (SchedulingOutcome, error) {
	current, err := s.participantScheduled(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	payload := confirmScheduleCommandPayload{ContestID: contestID, StartsAt: startsAt}
	if _, outcome, replayed, err := startCommand[SchedulingOutcome](current, commandID, "confirm-schedule", payload); err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if err := s.scheduling.AuthorizeScheduleConfirmation(ctx, commandID, competitionID, *contest, startsAt); err != nil {
		return SchedulingOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (SchedulingOutcome, error) {
		return competition.confirmScheduleAtVersion(commandID, contestID, startsAt, expectedVersion, now)
	})
}

func (s *Service) MarkSchedulingDeadlineMissed(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	now time.Time,
) (SchedulingOutcome, error) {
	if _, err := s.participantScheduled(ctx, competitionID); err != nil {
		return SchedulingOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (SchedulingOutcome, error) {
		return competition.markSchedulingDeadlineMissed(commandID, contestID, now)
	})
}

func (s *Service) LockLineups(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	lineups []LineupSnapshot,
	now time.Time,
) (LockLineupsOutcome, error) {
	current, err := s.participantScheduled(ctx, competitionID)
	if err != nil {
		return LockLineupsOutcome{}, err
	}
	payload := lockLineupsCommandPayload{ContestID: contestID, Lineups: lineups}
	if _, outcome, replayed, err := startCommand[LockLineupsOutcome](current, commandID, "lock-lineups", payload); err != nil || replayed {
		return outcome, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LockLineupsOutcome{}, ErrContestNotFound
	}
	if err := s.rulesets.ValidateLineups(ctx, rulesetRef(*current), *contest, cloneLineups(lineups)); err != nil {
		return LockLineupsOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (LockLineupsOutcome, error) {
		return competition.lockLineups(commandID, contestID, lineups, now)
	})
}

// acceptExecutionEvent is package-private so callers cannot bypass the
// authenticated inbound adapter. That adapter validates raw bearer authority
// and exact grant binding before this method is reachable.
func (s *Service) acceptExecutionEvent(ctx context.Context, commandID string, event contract4competios.ExecutionEvent) (EventAcknowledgementOutcome, error) {
	return change(ctx, s.repository, CompetitionID(event.CompetitionID), func(competition *Competition) (EventAcknowledgementOutcome, error) {
		if event.Kind == contract4competios.LifecycleEventCompleted {
			contest := findContestInStages(competition.Stages, ContestID(event.ContestID))
			if contest == nil {
				return EventAcknowledgementOutcome{}, ErrContestNotFound
			}
			result, err := orderedResultFromExecutionEvent(competition, contest, event)
			if err != nil {
				return EventAcknowledgementOutcome{}, err
			}
			if err := s.rulesets.ValidateResult(ctx, rulesetRef(*competition), *contest, cloneResult(result)); err != nil {
				return EventAcknowledgementOutcome{}, err
			}
		}
		return competition.acceptExecutionEvent(commandID, event)
	})
}

func (s *Service) LaunchContest(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	now time.Time,
) (LaunchContestOutcome, error) {
	_, _, request, err := s.participantScheduledLaunch(ctx, competitionID, commandID, contestID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	return s.launch(ctx, competitionID, commandID, unfenced, request, now)
}

// LaunchContestAtVersion fences both the reserve and bind sides of a launch.
// A pending launch is recoverable only when it is the exact reservation made
// from expectedVersion and the target has not advanced since that reservation.
func (s *Service) LaunchContestAtVersion(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, contestID ContestID, now time.Time) (LaunchContestOutcome, error) {
	if err := refuseUnversioned(expectedVersion); err != nil {
		return LaunchContestOutcome{}, err
	}
	_, _, request, err := s.participantScheduledLaunch(ctx, competitionID, commandID, contestID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	return s.launch(ctx, competitionID, commandID, expectedVersion, request, now)
}

// LaunchProviderExecutedContest reserves and launches one automated execution
// from its frozen provider facts. Human participant scheduling remains the
// separate LaunchContest journey and cannot be smuggled into this profile.
//
// Idempotency: calling this method when a PendingExecution already exists for
// the same commandID and payload returns the existing reservation without
// creating a second outbox fact. A different commandID on an already-reserved
// contest fails with ErrCommandConflict, preserving the single-fact invariant.
func (s *Service) LaunchProviderExecutedContest(ctx context.Context, competitionID CompetitionID, commandID string, contestID ContestID, input ProviderExecutedLaunchInput, now time.Time) (LaunchContestOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	// This path is exclusive to provider-executed competitions. A participant-
	// scheduled competition must use LaunchContest instead. The gate prevents
	// cross-profile state from being produced: a participant-scheduled
	// competition can never accumulate a provider-executed execution binding.
	if err := requireProviderExecuted(current.ExecutionPolicy); err != nil {
		return LaunchContestOutcome{}, err
	}
	// Outbox eligibility: the competition's run window must be open at now.
	// A tick arriving before the window opens or after it closes cannot emit
	// an execution fact.
	if !current.ExecutionPolicy.ProviderExecuted.IsEligibleForOutbox(now) {
		return LaunchContestOutcome{}, ErrExecutionPolicyMismatch
	}
	contest, err := s.contestToLaunch(current, contestID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	request, err := buildProviderExecutedExecutionRequest(*current, *contest, commandID, input, s.executionProvider)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	return s.launch(ctx, competitionID, commandID, unfenced, request, now)
}

// participantScheduledLaunch builds the launch request of a contest from its
// confirmed schedule and locked lineups.
func (s *Service) participantScheduledLaunch(ctx context.Context, competitionID CompetitionID, commandID string, contestID ContestID) (*Competition, *Contest, contract4competios.ExecutionRequest, error) {
	fail := func(err error) (*Competition, *Contest, contract4competios.ExecutionRequest, error) {
		return nil, nil, contract4competios.ExecutionRequest{}, err
	}
	competition, err := s.participantScheduled(ctx, competitionID)
	if err != nil {
		return fail(err)
	}
	contest, err := s.contestToLaunch(competition, contestID)
	if err != nil {
		return fail(err)
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, commandID, s.executionProvider)
	if err != nil {
		return fail(err)
	}
	return competition, contest, request, nil
}

func (s *Service) contestToLaunch(competition *Competition, contestID ContestID) (*Contest, error) {
	contest := findContestInStages(competition.Stages, contestID)
	if contest == nil {
		return nil, ErrContestNotFound
	}
	if competition.GameID != s.executionProvider.GameID() {
		return nil, ErrInvalidCommand
	}
	return contest, nil
}

// launch reserves the request, calls the provider and binds its receipt. The
// provider answers a repeated request with the same execution, so a failed
// launch resumes from its reservation.
func (s *Service) launch(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, request contract4competios.ExecutionRequest, now time.Time) (LaunchContestOutcome, error) {
	reserved, err := change(ctx, s.repository, competitionID, func(competition *Competition) (reserved reservation[LaunchContestOutcome], err error) {
		reserved.outcome, reserved.completed, err = competition.reserveExecutionAtVersion(commandID, request, expectedVersion, now)
		return reserved, err
	})
	if err != nil || reserved.completed {
		return reserved.outcome, err
	}
	envelope, err := s.executionProvider.IssueExecutionLaunchEnvelope(ctx, cloneExecutionRequest(request))
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	if contract4competios.ValidateExecutionLaunchEnvelope(envelope) != nil {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	receipt, err := s.executionProvider.LaunchRawExecution(ctx, contract4competios.CloneExecutionLaunchEnvelope(envelope))
	if errors.Is(err, contract4competios.ErrCommandConflict) {
		return LaunchContestOutcome{}, ErrCommandConflict
	}
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	return change(ctx, s.repository, competitionID, func(competition *Competition) (LaunchContestOutcome, error) {
		return competition.bindExecutionAtVersion(commandID, request, expectedVersion, receipt, now)
	})
}

func rulesetRef(competition Competition) RulesetRef {
	return RulesetRef{
		GameID:          competition.GameID,
		RulesetVersion:  competition.RulesetVersion,
		ParticipantKind: competition.ParticipantKind,
		RosterPolicy:    competition.RosterPolicy,
	}
}

func rulesetRefFromInput(input NewCompetitionInput) RulesetRef {
	return RulesetRef{
		GameID:          input.GameID,
		RulesetVersion:  input.RulesetVersion,
		ParticipantKind: input.ParticipantKind,
		RosterPolicy:    input.RosterPolicy,
	}
}

func cloneLineups(lineups []LineupSnapshot) []LineupSnapshot {
	cloned := make([]LineupSnapshot, len(lineups))
	for i, lineup := range lineups {
		lineup.Members = append([]RosterMember(nil), lineup.Members...)
		cloned[i] = lineup
	}
	return cloned
}

func cloneResult(result OrderedResult) OrderedResult {
	result.Placements = append([]Placement(nil), result.Placements...)
	result.Evidence = cloneCompletionEvidence(result.Evidence)
	return result
}

func buildParticipantScheduledExecutionRequest(competition Competition, contest Contest, commandID string, provider ExecutionProvider) (contract4competios.ExecutionRequest, error) {
	if contest.Scheduling.Status != SchedulingStatusConfirmed || len(contest.Lineups) != len(contest.Slots) {
		return contract4competios.ExecutionRequest{}, ErrInvalidCommand
	}
	lineups := make(map[EntryID]LineupSnapshot, len(contest.Lineups))
	for _, lineup := range contest.Lineups {
		lineups[lineup.EntryID] = lineup
	}
	slots := make([]contract4competios.ParticipantScheduledSlot, len(contest.Slots))
	for index, contestSlot := range contest.Slots {
		lineup, ok := lineups[contestSlot.EntryID]
		if !ok || len(lineup.Members) == 0 {
			return contract4competios.ExecutionRequest{}, ErrInvalidCommand
		}
		participants := make([]contract4competios.ParticipantID, len(lineup.Members))
		for memberIndex, member := range lineup.Members {
			participants[memberIndex] = contract4competios.ParticipantID(member.UserID)
		}
		slots[index] = contract4competios.ParticipantScheduledSlot{Ordinal: uint16(index), EntryID: contract4competios.EntryID(contestSlot.EntryID), Participants: participants}
	}
	requestID := contract4competios.ExecutionRequestID("execution:" + string(competition.ID) + ":" + string(contest.ID) + ":" + commandID)
	return contract4competios.NewExecutionRequest(contract4competios.ExecutionRequestPayload{
		ID: requestID, ProviderID: provider.ProviderID(), AdapterID: provider.AdapterID(),
		CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID),
		CommandID: contract4competios.CommandID(commandID), GameID: contract4competios.GameID(competition.GameID), RulesetVersion: contract4competios.RulesetVersion(competition.RulesetVersion),
		Profile:  contract4competios.ExecutionProfile{Kind: contract4competios.ExecutionProfileParticipantScheduled, ParticipantScheduled: &contract4competios.ParticipantScheduledProfile{StartsAt: contest.Scheduling.ConfirmedStartAt, Slots: slots}},
		Callback: provider.CallbackResource(requestID),
	})
}

func buildProviderExecutedExecutionRequest(competition Competition, contest Contest, commandID string, input ProviderExecutedLaunchInput, provider ExecutionProvider) (contract4competios.ExecutionRequest, error) {
	if len(input.Slots) != 2 || len(contest.Slots) != 2 || len(contest.Lineups) != 0 || contest.Scheduling.Status != SchedulingStatusNotRequested {
		return contract4competios.ExecutionRequest{}, ErrInvalidCommand
	}
	slots := append([]contract4competios.ExecutionSlot(nil), input.Slots...)
	for index, slot := range slots {
		if slot.Ordinal != uint16(index) || slot.EntryID != contract4competios.EntryID(contest.Slots[index].EntryID) {
			return contract4competios.ExecutionRequest{}, ErrInvalidCommand
		}
	}
	requestID := contract4competios.ExecutionRequestID("execution:" + string(competition.ID) + ":" + string(contest.ID) + ":" + commandID)
	return contract4competios.NewExecutionRequest(contract4competios.ExecutionRequestPayload{ID: requestID, ProviderID: provider.ProviderID(), AdapterID: provider.AdapterID(), CompetitionID: contract4competios.CompetitionID(competition.ID), ContestID: contract4competios.ContestID(contest.ID), CommandID: contract4competios.CommandID(commandID), GameID: contract4competios.GameID(competition.GameID), RulesetVersion: contract4competios.RulesetVersion(competition.RulesetVersion), Callback: provider.CallbackResource(requestID), Profile: contract4competios.ExecutionProfile{Kind: contract4competios.ExecutionProfileProviderExecuted, ProviderExecuted: &contract4competios.ProviderExecutedProfile{Slots: slots, Configuration: input.Configuration, NotBefore: input.NotBefore, Deadline: input.Deadline}}})
}

func replayCreateCompetition(existing *Competition, commandID string, input NewCompetitionInput) (CreateCompetitionOutcome, *Competition, error) {
	_, outcome, replayed, err := startCommand[CreateCompetitionOutcome](existing, commandID, "create-competition", input)
	if err == nil && !replayed {
		err = ErrCompetitionAlreadyExists
	}
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	return outcome, existing, nil
}
