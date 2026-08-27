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
	const action = "create-competition"
	if existing, err := s.repository.Get(ctx, input.ID); err == nil {
		outcome, replayErr := replayCreateCompetition(existing, commandID, action, input)
		if replayErr != nil {
			return CreateCompetitionOutcome{}, nil, replayErr
		}
		return outcome, existing, nil
	} else if !errors.Is(err, ErrCompetitionNotFound) {
		return CreateCompetitionOutcome{}, nil, err
	}
	ruleset := rulesetRefFromInput(input)
	if err := s.rulesets.ValidateCompetition(ctx, ruleset); err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	competition, err := NewCompetition(input)
	if err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	hash, processed, err := competition.checkCommand(commandID, action, input)
	if err != nil || processed != nil {
		if err == nil {
			err = ErrInvalidCommand
		}
		return CreateCompetitionOutcome{}, nil, err
	}
	outcome := CreateCompetitionOutcome{CompetitionID: competition.ID}
	if err := competition.recordCommand(commandID, action, hash, outcome, input.CreatedAt); err != nil {
		return CreateCompetitionOutcome{}, nil, err
	}
	if err := s.repository.Create(ctx, competition); err != nil {
		if !errors.Is(err, ErrCompetitionAlreadyExists) {
			return CreateCompetitionOutcome{}, nil, err
		}
		existing, getErr := s.repository.Get(ctx, input.ID)
		if getErr != nil {
			return CreateCompetitionOutcome{}, nil, getErr
		}
		replayed, replayErr := replayCreateCompetition(existing, commandID, action, input)
		if replayErr != nil {
			return CreateCompetitionOutcome{}, nil, replayErr
		}
		return replayed, existing, nil
	}
	clone, err := CloneCompetition(competition)
	return outcome, clone, err
}

func (s *Service) GetCompetition(
	ctx context.Context,
	competitionID CompetitionID,
) (*Competition, error) {
	return s.repository.Get(ctx, competitionID)
}

func (s *Service) Enroll(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	entry Entry,
	now time.Time,
) (EnrollOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return EnrollOutcome{}, err
	}
	entry = current.enrollmentReplayPayload(commandID, entry)
	if _, processed, err := current.checkCommand(commandID, "enroll", entry); err != nil {
		return EnrollOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[EnrollOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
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
	var outcome EnrollOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.enroll(commandID, entry, now)
		return updateErr
	})
	return outcome, err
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
	if expectedVersion < 1 {
		return EnrollOutcome{}, ErrCompetitionStaleVersion
	}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return EnrollOutcome{}, err
	}
	entry = current.enrollmentReplayPayload(commandID, entry)
	if _, processed, checkErr := current.checkCommand(commandID, "enroll", entry); checkErr != nil {
		return EnrollOutcome{}, checkErr
	} else if processed != nil {
		outcome, replayErr := replayOutcome[EnrollOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if err = s.enrollmentAuthorizer.AuthorizeEnrollment(ctx, *current, cloneEntry(entry)); err != nil {
		return EnrollOutcome{}, err
	}
	if entry.Kind == ParticipantKindTeam {
		if s.teamAuthority == nil {
			return EnrollOutcome{}, ErrPortNotConfigured
		}
		if err = s.teamAuthority.ValidateTeamAcceptance(ctx, SpaceID(entry.ParticipantID), entry.Acceptance, append([]RosterMember(nil), entry.Roster...)); err != nil {
			return EnrollOutcome{}, err
		}
	}
	if err = s.rulesets.ValidateEntry(ctx, rulesetRef(*current), cloneEntry(entry)); err != nil {
		return EnrollOutcome{}, err
	}
	var outcome EnrollOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.enrollAtVersion(commandID, entry, expectedVersion, now)
		return updateErr
	})
	return outcome, err
}

func (s *Service) Withdraw(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	entryID EntryID,
	now time.Time,
) (WithdrawalOutcome, error) {
	var outcome WithdrawalOutcome
	_, err := s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.withdraw(commandID, entryID, now)
		return updateErr
	})
	return outcome, err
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
	if _, processed, err := current.checkCommand(
		commandID,
		"adjudicate-contest",
		input,
	); err != nil {
		return AdjudicationOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[AdjudicationOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(current.Stages, input.ContestID)
	if contest == nil {
		return AdjudicationOutcome{}, ErrContestNotFound
	}
	if err := s.adjudicationAuthorizer.AuthorizeAdjudication(
		ctx,
		*current,
		*contest,
		input,
	); err != nil {
		return AdjudicationOutcome{}, err
	}
	var outcome AdjudicationOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.adjudicate(commandID, input, now)
		return updateErr
	})
	return outcome, err
}

func (s *Service) LockEnrollment(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	seeding SeedInput,
	now time.Time,
) (LockEnrollmentOutcome, error) {
	var outcome LockEnrollmentOutcome
	_, err := s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.lockEnrollment(commandID, seeding, now)
		return updateErr
	})
	return outcome, err
}

// LockEnrollmentAtVersion is the protected organiser form of LockEnrollment.
// The expected revision is checked by Competition.lockEnrollment inside the
// repository Update callback, so another writer cannot win between a console
// refresh and bracket construction.
func (s *Service) LockEnrollmentAtVersion(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, seeding SeedInput, now time.Time) (LockEnrollmentOutcome, error) {
	if expectedVersion < 1 {
		return LockEnrollmentOutcome{}, ErrCompetitionStaleVersion
	}
	seeding.ExpectedCompetitionVersion = expectedVersion
	return s.LockEnrollment(ctx, competitionID, commandID, seeding, now)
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
	intent := SchedulingIntent{
		ContestID:      contestID,
		WindowStartsAt: windowStartsAt,
		WindowEndsAt:   windowEndsAt,
		DeadlineAt:     deadlineAt,
	}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	// Scheduling is exclusive to participant-scheduled competitions. Calling
	// this on a provider-executed competition is cross-profile: the policy gate
	// prevents the creation of a ToGethered request that can never be consumed.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return SchedulingOutcome{}, err
	}
	hash, processed, err := current.checkReservedCommand(
		commandID,
		"request-scheduling",
		intent,
	)
	if err != nil {
		return SchedulingOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if err := current.checkPendingCommand(
		commandID,
		"request-scheduling",
		hash,
		contestID,
	); err != nil {
		return SchedulingOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	var reservedOutcome SchedulingOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var reserveErr error
		reservedOutcome, completed, reserveErr = competition.reserveScheduling(
			commandID,
			intent,
			now,
		)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}
	requestID, err := s.scheduling.CreateSchedulingRequest(
		ctx,
		commandID,
		competitionID,
		*contest,
		windowStartsAt,
		windowEndsAt,
		deadlineAt,
	)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	var outcome SchedulingOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.bindScheduling(commandID, intent, requestID, now)
		return updateErr
	})
	return outcome, err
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
	if expectedVersion < 1 {
		return SchedulingOutcome{}, ErrCompetitionStaleVersion
	}
	intent := SchedulingIntent{ContestID: contestID, WindowStartsAt: windowStartsAt, WindowEndsAt: windowEndsAt, DeadlineAt: deadlineAt}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if err = requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return SchedulingOutcome{}, err
	}
	hash, processed, err := current.checkReservedCommand(commandID, "request-scheduling", intent)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if err = current.checkPendingCommand(commandID, "request-scheduling", hash, contestID); err != nil {
		return SchedulingOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	var reservedOutcome SchedulingOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var reserveErr error
		reservedOutcome, completed, reserveErr = competition.reserveSchedulingAtVersion(commandID, intent, expectedVersion, now)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}
	requestID, err := s.scheduling.CreateSchedulingRequest(ctx, commandID, competitionID, *contest, windowStartsAt, windowEndsAt, deadlineAt)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	var outcome SchedulingOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.bindSchedulingAtVersion(commandID, intent, expectedVersion, requestID, now)
		return updateErr
	})
	return outcome, err
}

func (s *Service) ConfirmSchedule(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	startsAt time.Time,
	now time.Time,
) (SchedulingOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	// Schedule confirmation belongs to the participant-scheduled profile. A
	// provider-executed competition must never carry a confirmed human start.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return SchedulingOutcome{}, err
	}
	payload := struct {
		ContestID ContestID `json:"contestID"`
		StartsAt  time.Time `json:"startsAt"`
	}{ContestID: contestID, StartsAt: startsAt}
	if _, processed, err := current.checkCommand(
		commandID,
		"confirm-schedule",
		payload,
	); err != nil {
		return SchedulingOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if err := s.scheduling.AuthorizeScheduleConfirmation(
		ctx,
		commandID,
		competitionID,
		*contest,
		startsAt,
	); err != nil {
		return SchedulingOutcome{}, err
	}
	var outcome SchedulingOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.confirmSchedule(commandID, contestID, startsAt, now)
		return updateErr
	})
	return outcome, err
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
	if expectedVersion < 1 {
		return SchedulingOutcome{}, ErrCompetitionStaleVersion
	}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	if err = requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return SchedulingOutcome{}, err
	}
	payload := struct {
		ContestID ContestID `json:"contestID"`
		StartsAt  time.Time `json:"startsAt"`
	}{ContestID: contestID, StartsAt: startsAt}
	if _, processed, checkErr := current.checkCommand(commandID, "confirm-schedule", payload); checkErr != nil {
		return SchedulingOutcome{}, checkErr
	} else if processed != nil {
		outcome, replayErr := replayOutcome[SchedulingOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return SchedulingOutcome{}, ErrContestNotFound
	}
	if err = s.scheduling.AuthorizeScheduleConfirmation(ctx, commandID, competitionID, *contest, startsAt); err != nil {
		return SchedulingOutcome{}, err
	}
	var outcome SchedulingOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.confirmScheduleAtVersion(commandID, contestID, startsAt, expectedVersion, now)
		return updateErr
	})
	return outcome, err
}

func (s *Service) MarkSchedulingDeadlineMissed(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	now time.Time,
) (SchedulingOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SchedulingOutcome{}, err
	}
	// Scheduling deadlines only apply to participant-scheduled competitions.
	// Provider-executed contests have a frozen run window, not a negotiation
	// deadline managed by the scheduling port.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return SchedulingOutcome{}, err
	}
	var outcome SchedulingOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.markSchedulingDeadlineMissed(commandID, contestID, now)
		return updateErr
	})
	return outcome, err
}

func (s *Service) LockLineups(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	lineups []LineupSnapshot,
	now time.Time,
) (LockLineupsOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LockLineupsOutcome{}, err
	}
	// Lineup locking belongs to the participant-scheduled profile. Provider-
	// executed competitions use frozen participant-version slots rather than
	// human lineup selections; creating a lineup record on that profile is
	// cross-profile state and must be prevented at the service boundary.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return LockLineupsOutcome{}, err
	}
	payload := lockLineupsCommandPayload{ContestID: contestID, Lineups: lineups}
	if _, processed, err := current.checkCommand(commandID, "lock-lineups", payload); err != nil {
		return LockLineupsOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[LockLineupsOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LockLineupsOutcome{}, ErrContestNotFound
	}
	if err := s.rulesets.ValidateLineups(
		ctx,
		rulesetRef(*current),
		*contest,
		cloneLineups(lineups),
	); err != nil {
		return LockLineupsOutcome{}, err
	}
	var outcome LockLineupsOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.lockLineups(commandID, contestID, lineups, now)
		return updateErr
	})
	return outcome, err
}

// acceptExecutionEvent is package-private so callers cannot bypass the
// authenticated inbound adapter. That adapter validates raw bearer authority
// and exact grant binding before this method is reachable.
func (s *Service) acceptExecutionEvent(ctx context.Context, commandID string, event contract4competios.ExecutionEvent) (EventAcknowledgementOutcome, error) {
	var outcome EventAcknowledgementOutcome
	_, err := s.repository.Update(ctx, CompetitionID(event.CompetitionID), func(competition *Competition) error {
		if event.Kind == contract4competios.LifecycleEventCompleted {
			contest := findContestInStages(competition.Stages, ContestID(event.ContestID))
			if contest == nil {
				return ErrContestNotFound
			}
			result, resultErr := orderedResultFromExecutionEvent(competition, contest, event)
			if resultErr != nil {
				return resultErr
			}
			if resultErr = s.rulesets.ValidateResult(ctx, rulesetRef(*competition), *contest, cloneResult(result)); resultErr != nil {
				return resultErr
			}
		}
		var updateErr error
		outcome, updateErr = competition.acceptExecutionEvent(commandID, event)
		return updateErr
	})
	return outcome, err
}

func (s *Service) LaunchContest(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	now time.Time,
) (LaunchContestOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	// LaunchContest is the participant-scheduled launch path. A provider-
	// executed competition must use LaunchProviderExecutedContest instead.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return LaunchContestOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if current.GameID != s.executionProvider.GameID() {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	request, err := buildParticipantScheduledExecutionRequest(*current, *contest, commandID, s.executionProvider)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	payload := executionCommandPayload{AdapterID: request.AdapterID, Request: request}
	hash, processed, err := current.checkReservedCommand(commandID, "launch-contest", payload)
	if err != nil {
		return LaunchContestOutcome{}, err
	} else if processed != nil {
		outcome, replayErr := replayOutcome[LaunchContestOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	if err := current.checkPendingCommand(
		commandID,
		"launch-contest",
		hash,
		contestID,
	); err != nil {
		return LaunchContestOutcome{}, err
	}

	var reservedOutcome LaunchContestOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var reserveErr error
		reservedOutcome, completed, reserveErr = competition.reserveExecution(commandID, request, now)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}

	envelope, err := s.executionProvider.IssueExecutionLaunchEnvelope(ctx, cloneExecutionRequest(request))
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	if contract4competios.ValidateExecutionLaunchEnvelope(envelope) != nil {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	receipt, err := s.executionProvider.LaunchRawExecution(ctx, contract4competios.CloneExecutionLaunchEnvelope(envelope))
	if err != nil {
		if errors.Is(err, contract4competios.ErrCommandConflict) {
			return LaunchContestOutcome{}, ErrCommandConflict
		}
		return LaunchContestOutcome{}, err
	}
	var outcome LaunchContestOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var bindErr error
		outcome, bindErr = competition.bindExecution(commandID, request, receipt, now)
		return bindErr
	})
	return outcome, err
}

// LaunchContestAtVersion fences both the reserve and bind sides of a launch.
// A pending launch is recoverable only when it is the exact reservation made
// from expectedVersion and the target has not advanced since that reservation.
func (s *Service) LaunchContestAtVersion(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, contestID ContestID, now time.Time) (LaunchContestOutcome, error) {
	if expectedVersion < 1 {
		return LaunchContestOutcome{}, ErrCompetitionStaleVersion
	}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	// LaunchContestAtVersion is the fenced participant-scheduled launch path.
	if err := requireParticipantScheduled(current.ExecutionPolicy); err != nil {
		return LaunchContestOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if current.GameID != s.executionProvider.GameID() {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	request, err := buildParticipantScheduledExecutionRequest(*current, *contest, commandID, s.executionProvider)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	var reservedOutcome LaunchContestOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var reserveErr error
		reservedOutcome, completed, reserveErr = competition.reserveExecutionAtVersion(commandID, request, expectedVersion, now)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}
	envelope, err := s.executionProvider.IssueExecutionLaunchEnvelope(ctx, cloneExecutionRequest(request))
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	if contract4competios.ValidateExecutionLaunchEnvelope(envelope) != nil {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	receipt, err := s.executionProvider.LaunchRawExecution(ctx, contract4competios.CloneExecutionLaunchEnvelope(envelope))
	if err != nil {
		if errors.Is(err, contract4competios.ErrCommandConflict) {
			return LaunchContestOutcome{}, ErrCommandConflict
		}
		return LaunchContestOutcome{}, err
	}
	var outcome LaunchContestOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var bindErr error
		outcome, bindErr = competition.bindExecutionAtVersion(commandID, request, expectedVersion, receipt, now)
		return bindErr
	})
	return outcome, err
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
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if current.GameID != s.executionProvider.GameID() {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	request, err := buildProviderExecutedExecutionRequest(*current, *contest, commandID, input, s.executionProvider)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	var reserved LaunchContestOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(c *Competition) error {
		var updateErr error
		reserved, completed, updateErr = c.reserveExecution(commandID, request, now)
		return updateErr
	})
	if err != nil || completed {
		return reserved, err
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
	var outcome LaunchContestOutcome
	_, err = s.repository.Update(ctx, competitionID, func(c *Competition) error {
		var updateErr error
		outcome, updateErr = c.bindExecution(commandID, request, receipt, now)
		return updateErr
	})
	return outcome, err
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
	if provider == nil || contest.Scheduling.Status != SchedulingStatusConfirmed || len(contest.Lineups) != len(contest.Slots) {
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
	if provider == nil || len(input.Slots) != 2 || len(contest.Slots) != 2 || len(contest.Lineups) != 0 || contest.Scheduling.Status != SchedulingStatusNotRequested {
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

func replayCreateCompetition(
	existing *Competition,
	commandID, action string,
	input NewCompetitionInput,
) (CreateCompetitionOutcome, error) {
	_, processed, err := existing.checkCommand(commandID, action, input)
	if err != nil {
		return CreateCompetitionOutcome{}, err
	}
	if processed == nil {
		return CreateCompetitionOutcome{}, ErrCompetitionAlreadyExists
	}
	outcome, err := replayOutcome[CreateCompetitionOutcome](processed)
	outcome.Replayed = true
	return outcome, err
}
