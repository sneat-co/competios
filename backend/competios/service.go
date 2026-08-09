package competios

import (
	"context"
	"errors"
	"time"

	"github.com/sneat-co/ext-competios/backend/contract4competios"
)

type Service struct {
	repository             Repository
	enrollmentAuthorizer   EnrollmentAuthorizer
	teamAuthority          TeamAuthority
	adjudicationAuthorizer AdjudicationAuthorizer
	resultAuthorizer       ResultAuthorizer
	rulesets               RulesetValidator
	scheduling             SchedulingPort
	gameLauncher           GameLauncher
}

func NewService(
	repository Repository,
	enrollmentAuthorizer EnrollmentAuthorizer,
	teamAuthority TeamAuthority,
	adjudicationAuthorizer AdjudicationAuthorizer,
	resultAuthorizer ResultAuthorizer,
	rulesets RulesetValidator,
	scheduling SchedulingPort,
	gameLauncher GameLauncher,
) (*Service, error) {
	if repository == nil ||
		enrollmentAuthorizer == nil ||
		adjudicationAuthorizer == nil ||
		resultAuthorizer == nil ||
		rulesets == nil ||
		scheduling == nil ||
		gameLauncher == nil ||
		gameLauncher.AdapterID() == "" ||
		gameLauncher.GameID() == "" {
		return nil, ErrPortNotConfigured
	}
	return &Service{
		repository:             repository,
		enrollmentAuthorizer:   enrollmentAuthorizer,
		teamAuthority:          teamAuthority,
		adjudicationAuthorizer: adjudicationAuthorizer,
		resultAuthorizer:       resultAuthorizer,
		rulesets:               rulesets,
		scheduling:             scheduling,
		gameLauncher:           gameLauncher,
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

func (s *Service) MarkSchedulingDeadlineMissed(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	now time.Time,
) (SchedulingOutcome, error) {
	var outcome SchedulingOutcome
	_, err := s.repository.Update(ctx, competitionID, func(competition *Competition) error {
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

// acknowledgeContestStart atomically records an actual game start after the
// integration adapter has authenticated the delivering game source. It remains
// package-private so application callers cannot bypass ContestStartSinkAdapter.
func (s *Service) acknowledgeContestStart(
	ctx context.Context,
	commandID string,
	start contract4competios.ContestStart,
) (StartContestOutcome, error) {
	var outcome StartContestOutcome
	_, err := s.repository.Update(ctx, CompetitionID(start.CompetitionID), func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.acknowledgeContestStart(commandID, start)
		return updateErr
	})
	return outcome, err
}

func (s *Service) LaunchContest(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	contestID ContestID,
	sideAssignments []SideAssignmentInput,
	now time.Time,
) (LaunchContestOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if current.GameID != s.gameLauncher.GameID() {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	adapterID := s.gameLauncher.AdapterID()
	request, err := buildLaunchRequest(*current, *contest, commandID, sideAssignments)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	payload := launchCommandPayload{AdapterID: adapterID, Request: request}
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
		reservedOutcome, completed, reserveErr = competition.reserveGameLaunch(
			commandID,
			adapterID,
			request,
			now,
		)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}

	launch, err := s.gameLauncher.LaunchContest(ctx, cloneLaunchRequest(request))
	if err != nil {
		if errors.Is(err, contract4competios.ErrCommandConflict) {
			return LaunchContestOutcome{}, ErrCommandConflict
		}
		return LaunchContestOutcome{}, err
	}
	var outcome LaunchContestOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var bindErr error
		outcome, bindErr = competition.bindGame(
			commandID,
			adapterID,
			request,
			launch,
			now,
		)
		return bindErr
	})
	return outcome, err
}

// LaunchContestAtVersion fences both the reserve and bind sides of a launch.
// A pending launch is recoverable only when it is the exact reservation made
// from expectedVersion and the target has not advanced since that reservation.
func (s *Service) LaunchContestAtVersion(ctx context.Context, competitionID CompetitionID, commandID string, expectedVersion int64, contestID ContestID, sideAssignments []SideAssignmentInput, now time.Time) (LaunchContestOutcome, error) {
	if expectedVersion < 1 {
		return LaunchContestOutcome{}, ErrCompetitionStaleVersion
	}
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	contest := findContestInStages(current.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, ErrContestNotFound
	}
	if current.GameID != s.gameLauncher.GameID() {
		return LaunchContestOutcome{}, ErrInvalidCommand
	}
	adapterID := s.gameLauncher.AdapterID()
	request, err := buildLaunchRequest(*current, *contest, commandID, sideAssignments)
	if err != nil {
		return LaunchContestOutcome{}, err
	}
	var reservedOutcome LaunchContestOutcome
	var completed bool
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var reserveErr error
		reservedOutcome, completed, reserveErr = competition.reserveGameLaunchAtVersion(commandID, adapterID, request, expectedVersion, now)
		return reserveErr
	})
	if err != nil || completed {
		return reservedOutcome, err
	}
	launch, err := s.gameLauncher.LaunchContest(ctx, cloneLaunchRequest(request))
	if err != nil {
		if errors.Is(err, contract4competios.ErrCommandConflict) {
			return LaunchContestOutcome{}, ErrCommandConflict
		}
		return LaunchContestOutcome{}, err
	}
	var outcome LaunchContestOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var bindErr error
		outcome, bindErr = competition.bindGameAtVersion(commandID, adapterID, request, expectedVersion, launch, now)
		return bindErr
	})
	return outcome, err
}

func (s *Service) SubmitResult(
	ctx context.Context,
	competitionID CompetitionID,
	commandID string,
	result OrderedResult,
	now time.Time,
) (SubmitResultOutcome, error) {
	current, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return SubmitResultOutcome{}, err
	}
	payload := canonicalSubmitResultCommandPayload(result)
	if _, processed, err := current.checkCommand(commandID, "submit-result", payload); err != nil {
		return SubmitResultOutcome{}, err
	} else if processed != nil {
		if result.SubmittedAtDefaulted &&
			!result.SubmittedAt.Equal(processed.ProcessedAt) {
			return SubmitResultOutcome{}, ErrCommandConflict
		}
		outcome, replayErr := replayOutcome[SubmitResultOutcome](processed)
		outcome.Replayed = true
		return outcome, replayErr
	}
	contest := findContestInStages(current.Stages, result.ContestID)
	if contest == nil {
		return SubmitResultOutcome{}, ErrContestNotFound
	}
	if err := s.resultAuthorizer.AuthorizeResult(
		ctx,
		*current,
		*contest,
		cloneResult(result),
	); err != nil {
		return SubmitResultOutcome{}, err
	}
	if err := s.rulesets.ValidateResult(
		ctx,
		rulesetRef(*current),
		*contest,
		cloneResult(result),
	); err != nil {
		return SubmitResultOutcome{}, err
	}
	var outcome SubmitResultOutcome
	_, err = s.repository.Update(ctx, competitionID, func(competition *Competition) error {
		var updateErr error
		outcome, updateErr = competition.submitResult(commandID, result, now)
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
	return result
}

func buildLaunchRequest(
	competition Competition,
	contest Contest,
	commandID string,
	sideAssignments []SideAssignmentInput,
) (contract4competios.LaunchRequest, error) {
	if len(sideAssignments) != len(contest.Lineups) {
		return contract4competios.LaunchRequest{}, ErrInvalidCommand
	}
	sides := make(map[EntryID]string, len(sideAssignments))
	seenSides := make(map[string]struct{}, len(sideAssignments))
	for _, assignment := range sideAssignments {
		if assignment.EntryID == "" || assignment.Side == "" {
			return contract4competios.LaunchRequest{}, ErrInvalidCommand
		}
		if _, duplicate := sides[assignment.EntryID]; duplicate {
			return contract4competios.LaunchRequest{}, ErrInvalidCommand
		}
		if _, duplicate := seenSides[assignment.Side]; duplicate {
			return contract4competios.LaunchRequest{}, ErrInvalidCommand
		}
		sides[assignment.EntryID] = assignment.Side
		seenSides[assignment.Side] = struct{}{}
	}
	assignments := make([]contract4competios.SideAssignment, len(contest.Lineups))
	for i, lineup := range contest.Lineups {
		side, exists := sides[lineup.EntryID]
		if !exists {
			return contract4competios.LaunchRequest{}, ErrInvalidCommand
		}
		members := make([]contract4competios.LineupMember, len(lineup.Members))
		for memberIndex, member := range lineup.Members {
			members[memberIndex] = contract4competios.LineupMember{UserID: member.UserID}
		}
		assignments[i] = contract4competios.SideAssignment{
			EntryID: contract4competios.EntryID(lineup.EntryID),
			Side:    side,
			Lineup:  members,
		}
	}
	return contract4competios.LaunchRequest{
		CompetitionID:  contract4competios.CompetitionID(competition.ID),
		ContestID:      contract4competios.ContestID(contest.ID),
		CommandID:      commandID,
		GameID:         competition.GameID,
		RulesetVersion: competition.RulesetVersion,
		Assignments:    assignments,
		StartsAt:       contest.Scheduling.ConfirmedStartAt,
	}, nil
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
