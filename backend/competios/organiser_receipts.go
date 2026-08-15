package competios

import "context"

// ReadQualificationState exposes the validated ledger through the same service
// instance that owns qualification mutations and receipt probes. Production
// composition therefore cannot accidentally derive organiser choices from a
// different repository than the one it executes against.
func (s *QualificationService) ReadQualificationState(ctx context.Context, target CompetitionID) (*QualificationState, error) {
	if s == nil || s.repository == nil || target == "" {
		return nil, ErrInvalidQualification
	}
	state, err := s.repository.GetQualificationState(ctx, target)
	if err != nil {
		return nil, err
	}
	if state == nil || state.TargetCompetitionID != target || state.Validate() != nil {
		return nil, ErrInvalidQualification
	}
	return CloneQualificationState(state)
}

// ProbeQualifiedChampionReceipt validates the complete canonical command
// before returning a durable qualification outcome. Current qualification
// authority and evidence are checked before the protected ledger is read.
func (s *QualificationService) ProbeQualifiedChampionReceipt(ctx context.Context, command QualificationCommand) (QualificationOutcome, bool, error) {
	grant, err := s.reserve(ctx, command)
	if err != nil {
		return QualificationOutcome{}, false, err
	}
	if err := s.evidence.VerifyQualificationEvidence(ctx, grant, command); err != nil {
		return QualificationOutcome{}, false, err
	}
	state, err := s.ReadQualificationState(ctx, command.TargetCompetitionID)
	if err != nil {
		return QualificationOutcome{}, false, err
	}
	return state.checkReceipt(command)
}

// ProbeQualifiedRosterCorrectionReceipt validates the qualification side of
// an atomic correction. Callers must also require the exact competition-side
// receipt before treating the operation as completed.
func (s *QualificationService) ProbeQualifiedRosterCorrectionReceipt(ctx context.Context, command QualifiedEventRosterCorrectionCommand) (QualifiedEventRosterCorrectionOutcome, bool, error) {
	grant, err := s.reserveAction(ctx, command.Qualification, qualifiedEventRosterCorrectionAction)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, false, err
	}
	if err := s.evidence.VerifyQualificationEvidence(ctx, grant, command.Qualification); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, false, err
	}
	state, err := s.ReadQualificationState(ctx, command.Qualification.TargetCompetitionID)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, false, err
	}
	return state.checkRosterCorrectionReceipt(command)
}

// ProbeQualifiedEventRoster proves the exact roster snapshot was durably
// committed. The corresponding exact competition enrolment receipt is a
// separate required probe because production commits both atomically.
func (s *QualificationService) ProbeQualifiedEventRoster(ctx context.Context, command EventRosterLockCommand, actor string) (bool, error) {
	if _, err := s.reserve(ctx, QualificationCommand{CommandID: command.CommandID, TargetCompetitionID: command.Roster.TargetCompetitionID, ActorUserID: actor}); err != nil {
		return false, err
	}
	state, err := s.ReadQualificationState(ctx, command.Roster.TargetCompetitionID)
	if err != nil {
		return false, err
	}
	for _, snapshot := range state.EventRosters.Snapshots {
		if snapshot.ID == command.Roster.ID {
			return eventRosterSnapshotsEqual(snapshot, command.Roster), nil
		}
	}
	return false, nil
}

func (s *Service) ProbeEnrollmentReceipt(ctx context.Context, competitionID CompetitionID, commandID string, entry Entry) (EnrollOutcome, int64, bool, error) {
	competition, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return EnrollOutcome{}, 0, false, err
	}
	entry = competition.enrollmentReplayPayload(commandID, entry)
	_, processed, err := competition.checkRecordedCommand(commandID, "enroll", entry)
	if err != nil || processed == nil {
		return EnrollOutcome{}, 0, false, err
	}
	outcome, err := replayOutcome[EnrollOutcome](processed)
	return outcome, processed.AggregateVersion, err == nil, err
}

func (s *Service) ProbeLockEnrollmentReceipt(ctx context.Context, competitionID CompetitionID, commandID string, seeding SeedInput) (LockEnrollmentOutcome, int64, bool, error) {
	competition, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LockEnrollmentOutcome{}, 0, false, err
	}
	_, processed, err := competition.checkRecordedCommand(commandID, "lock-enrollment", seeding)
	if err != nil || processed == nil {
		return LockEnrollmentOutcome{}, 0, false, err
	}
	outcome, err := replayOutcome[LockEnrollmentOutcome](processed)
	return outcome, processed.AggregateVersion, err == nil, err
}

func (s *Service) ProbeQualifiedRosterCorrectionReceipt(ctx context.Context, competitionID CompetitionID, command QualifiedEventRosterCorrectionCommand) (QualifiedEventRosterCorrectionOutcome, int64, bool, error) {
	competition, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, 0, false, err
	}
	_, processed, err := competition.checkRecordedCommand(command.CommandID, qualifiedEventRosterCorrectionAction, rosterCorrectionPayload(command))
	if err != nil || processed == nil {
		return QualifiedEventRosterCorrectionOutcome{}, 0, false, err
	}
	outcome, err := replayOutcome[QualifiedEventRosterCorrectionOutcome](processed)
	return outcome, processed.AggregateVersion, err == nil, err
}

// ProbeLaunchReceipt distinguishes exact completed and exact pending launch
// commands. A matching pending result is safe to resume through LaunchContest,
// whose adapter command ID is already durable and idempotent.
func (s *Service) ProbeLaunchReceipt(ctx context.Context, competitionID CompetitionID, commandID string, contestID ContestID) (LaunchContestOutcome, int64, bool, bool, error) {
	competition, err := s.repository.Get(ctx, competitionID)
	if err != nil {
		return LaunchContestOutcome{}, 0, false, false, err
	}
	contest := findContestInStages(competition.Stages, contestID)
	if contest == nil {
		return LaunchContestOutcome{}, 0, false, false, ErrContestNotFound
	}
	if competition.GameID != s.executionProvider.GameID() {
		return LaunchContestOutcome{}, 0, false, false, ErrInvalidCommand
	}
	request, err := buildParticipantScheduledExecutionRequest(*competition, *contest, commandID, s.executionProvider)
	if err != nil {
		return LaunchContestOutcome{}, 0, false, false, err
	}
	payload := executionCommandPayload{AdapterID: request.AdapterID, Request: request}
	hash, processed, err := competition.checkReservedCommand(commandID, "launch-contest", payload)
	if err != nil {
		return LaunchContestOutcome{}, 0, false, false, err
	}
	if processed != nil {
		outcome, replayErr := replayOutcome[LaunchContestOutcome](processed)
		return outcome, processed.AggregateVersion, replayErr == nil, false, replayErr
	}
	if err := competition.checkPendingCommand(commandID, "launch-contest", hash, contestID); err != nil {
		return LaunchContestOutcome{}, 0, false, false, err
	}
	pending := contest.PendingExecution
	if pending == nil {
		return LaunchContestOutcome{}, 0, false, false, nil
	}
	if pending.CommandID != commandID || pending.AdapterID != request.AdapterID || pending.PayloadHash != hash {
		return LaunchContestOutcome{}, 0, false, false, ErrCommandConflict
	}
	return LaunchContestOutcome{}, pending.ReservedAggregateVersion, false, true, nil
}
