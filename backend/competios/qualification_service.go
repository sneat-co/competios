package competios

import (
	"context"
	"time"
)

type QualificationService struct {
	repository QualificationRepository
	authorizer QualificationAuthorizer
	evidence   QualificationEvidenceVerifier
	mirror     QualificationLinkMirror
	contests   TargetContestState
}

func NewQualificationService(repository QualificationRepository, authorizer QualificationAuthorizer, evidence QualificationEvidenceVerifier, mirror QualificationLinkMirror, contests TargetContestState) (*QualificationService, error) {
	if repository == nil || authorizer == nil || evidence == nil || mirror == nil || contests == nil {
		return nil, ErrPortNotConfigured
	}
	return &QualificationService{repository: repository, authorizer: authorizer, evidence: evidence, mirror: mirror, contests: contests}, nil
}

func (s *QualificationService) reserve(ctx context.Context, command QualificationCommand) (QualificationAuthorityReservation, error) {
	return s.reserveAction(ctx, command, assignQualifiedChampionAction)
}

func (s *QualificationService) reserveAction(ctx context.Context, command QualificationCommand, action string) (QualificationAuthorityReservation, error) {
	if command.TargetCompetitionID == "" || command.CommandID == "" {
		return QualificationAuthorityReservation{}, ErrInvalidQualification
	}
	// No target, repository, source result or contest has been read yet.
	grant, err := s.authorizer.ReserveQualificationAuthority(ctx, QualificationAuthorization{Action: action, Command: command, IsCorrection: command.SupersedesID != ""})
	if err != nil {
		return QualificationAuthorityReservation{}, err
	}
	if !grant.binds(command) {
		return QualificationAuthorityReservation{}, ErrInvalidQualification
	}
	return grant, nil
}

// authorize reserves the current authority of the actor and then verifies the
// evidence that the command names.
func (s *QualificationService) authorize(ctx context.Context, command QualificationCommand, action string) error {
	grant, err := s.reserveAction(ctx, command, action)
	if err != nil {
		return err
	}
	return s.evidence.VerifyQualificationEvidence(ctx, grant, command)
}

func (s *QualificationService) AssignQualifiedChampion(ctx context.Context, command QualificationCommand, now time.Time) (QualificationOutcome, error) {
	if err := s.authorize(ctx, command, assignQualifiedChampionAction); err != nil {
		return QualificationOutcome{}, err
	}
	state, err := s.repository.GetQualificationState(ctx, command.TargetCompetitionID)
	if err != nil {
		return QualificationOutcome{}, err
	}
	if err := state.Validate(); err != nil {
		return QualificationOutcome{}, err
	}
	isCorrection := command.SupersedesID != ""
	// admit runs on the state that has been read and, because another command
	// may have won since, again on the state of the transaction.
	admit := func(state *QualificationState) (replay QualificationOutcome, replayed bool, err error) {
		if replay, replayed, err = state.checkReceipt(command); err != nil || replayed {
			return replay, replayed, err
		}
		current := state.effectiveRelationForCreator(command.CreatorProgrammeRecordID)
		if isCorrection && (current == nil || current.ID != command.SupersedesID) {
			return replay, false, ErrInvalidQualification
		}
		if state.duplicatesChampion(command) {
			return replay, false, ErrDuplicateChampion
		}
		return replay, false, nil
	}
	if replay, replayed, err := admit(state); err != nil || replayed {
		return replay, err
	}
	// A correction is always fenced, even when a previous projection said that
	// no contest had started. Only the transaction which commits the correction
	// can safely decide whether its adjudication proof is required and relevant.
	var outcome QualificationOutcome
	updateState := func(candidate *QualificationState) error {
		var replayed bool
		var err error
		if outcome, replayed, err = admit(candidate); err != nil || replayed {
			return err
		}
		if isCorrection && candidate.EventRosters.ReferencesRelation(command.SupersedesID) {
			return ErrQualifiedRosterCorrectionRequired
		}
		outcome, err = candidate.appendRelation(command, now)
		return err
	}
	if isCorrection {
		fence, ok := s.repository.(QualificationCorrectionFence)
		if !ok {
			return QualificationOutcome{}, ErrPortNotConfigured
		}
		_, err = fence.UpdateQualificationStateWithCorrectionFence(ctx, command, updateState)
	} else if command.ExpectedCompetitionVersion > 0 {
		fence, ok := s.repository.(QualificationCompetitionVersionFence)
		if !ok {
			return QualificationOutcome{}, ErrPortNotConfigured
		}
		_, err = fence.UpdateQualificationStateWithCompetitionVersionFence(ctx, command.TargetCompetitionID, command.ExpectedCompetitionVersion, updateState)
	} else {
		_, err = s.repository.UpdateQualificationState(ctx, command.TargetCompetitionID, updateState)
	}
	if err != nil {
		return QualificationOutcome{}, err
	}
	if outcome.Replayed {
		return outcome, nil
	}
	if err := s.mirror.MirrorQualification(ctx, outcome.Relation); err != nil {
		return outcome, err
	}
	return outcome, s.markDelivered(ctx, command.TargetCompetitionID, outcome.Relation.ID, now)
}

// CorrectQualifiedEventRoster is deliberately separate from a bare
// qualification correction. It reserves current authority and verifies source
// evidence before replay, then delegates to one transaction-capable port.
func (s *QualificationService) CorrectQualifiedEventRoster(ctx context.Context, command QualifiedEventRosterCorrectionCommand, now time.Time) (QualifiedEventRosterCorrectionOutcome, error) {
	if !command.valid() || command.Qualification.SupersedesID == "" {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	if err := s.authorize(ctx, command.Qualification, qualifiedEventRosterCorrectionAction); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	corrector, ok := s.repository.(QualificationRosterCorrector)
	if !ok {
		return QualifiedEventRosterCorrectionOutcome{}, ErrPortNotConfigured
	}
	outcome, err := corrector.CorrectQualifiedEventRoster(ctx, command, now)
	if err != nil || outcome.Replayed {
		return outcome, err
	}
	if err := s.mirror.MirrorQualification(ctx, outcome.Relation); err != nil {
		return outcome, err
	}
	return outcome, s.markDelivered(ctx, command.Qualification.TargetCompetitionID, outcome.Relation.ID, now)
}

func (s *QualificationService) markDelivered(ctx context.Context, target CompetitionID, relationID QualificationRelationID, now time.Time) error {
	_, err := s.repository.UpdateQualificationState(ctx, target, func(state *QualificationState) error {
		for i := range state.Outbox {
			if state.Outbox[i].Relation.ID == relationID {
				state.Outbox[i].DeliveredAt = now.UTC()
				return nil
			}
		}
		return ErrInvalidQualification
	})
	return err
}

// LockQualifiedEventRoster only runs when the repository also implements the
// atomic entry-lock capability. This deliberately rejects detached ledgers.
func (s *QualificationService) LockQualifiedEventRoster(ctx context.Context, command EventRosterLockCommand, actor string) (EnrollOutcome, error) {
	if _, err := s.reserve(ctx, QualificationCommand{CommandID: command.CommandID, TargetCompetitionID: command.Roster.TargetCompetitionID, ActorUserID: actor}); err != nil {
		return EnrollOutcome{}, err
	}
	locker, ok := s.repository.(QualificationEntryLocker)
	if !ok {
		return EnrollOutcome{}, ErrPortNotConfigured
	}
	return locker.LockQualifiedEventRoster(ctx, command, func(state *QualificationState) error { return validateRosterProvenance(state, command.Roster) })
}

// validateRosterProvenance requires one creator, who names a programme record,
// and one champion, who names the relation that qualifies them for it.
func validateRosterProvenance(state *QualificationState, roster EventRosterSnapshot) error {
	if roster.Validate() != nil {
		return ErrInvalidEventRoster
	}
	var creators, champions []EventRosterMember
	for _, member := range roster.Members {
		isCreator, isChampion := member.Role == EventRosterRoleCreator, member.Role == EventRosterRoleCommunityChampion
		if isCreator != (member.CreatorProgrammeRecordID != "") || isChampion != (member.QualificationRelationID != "") {
			return ErrInvalidEventRoster
		}
		if isCreator {
			creators = append(creators, member)
		}
		if isChampion {
			champions = append(champions, member)
		}
	}
	if len(creators) != 1 || len(champions) != 1 {
		return ErrInvalidEventRoster
	}
	relation := state.effectiveRelationForCreator(creators[0].CreatorProgrammeRecordID)
	if relation == nil || relation.ID != champions[0].QualificationRelationID || relation.CreatorUserID != creators[0].UserID || relation.ChampionUserID != champions[0].UserID {
		return ErrInvalidEventRoster
	}
	return nil
}
