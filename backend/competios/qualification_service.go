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
	return s.reserveAction(ctx, command, "assign-qualified-champion")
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

func (s *QualificationService) AssignQualifiedChampion(ctx context.Context, command QualificationCommand, now time.Time) (QualificationOutcome, error) {
	grant, err := s.reserve(ctx, command)
	if err != nil {
		return QualificationOutcome{}, err
	}
	if err := s.evidence.VerifyQualificationEvidence(ctx, grant, command); err != nil {
		return QualificationOutcome{}, err
	}
	state, err := s.repository.GetQualificationState(ctx, command.TargetCompetitionID)
	if err != nil {
		return QualificationOutcome{}, err
	}
	if err := state.Validate(); err != nil {
		return QualificationOutcome{}, err
	}
	if replay, exists, receiptErr := state.checkReceipt(command); receiptErr != nil {
		return QualificationOutcome{}, receiptErr
	} else if exists {
		return replay, nil
	}
	current := state.effectiveRelationForCreator(command.CreatorProgrammeRecordID)
	isCorrection := command.SupersedesID != ""
	if isCorrection && (current == nil || current.ID != command.SupersedesID) {
		return QualificationOutcome{}, ErrInvalidQualification
	}
	// A correction is always fenced, even when a previous projection said that
	// no contest had started. Only the transaction which commits the correction
	// can safely decide whether its adjudication proof is required and relevant.
	if s.hasOtherEffectiveChampion(state, command) && command.DuplicateChampionResolutionID == "" {
		return QualificationOutcome{}, ErrDuplicateChampion
	}
	var outcome QualificationOutcome
	updateState := func(candidate *QualificationState) error {
		if replay, exists, receiptErr := candidate.checkReceipt(command); receiptErr != nil {
			return receiptErr
		} else if exists {
			outcome = replay
			return nil
		}
		latest := candidate.effectiveRelationForCreator(command.CreatorProgrammeRecordID)
		if (latest != nil) != isCorrection || (latest != nil && latest.ID != command.SupersedesID) {
			return ErrInvalidQualification
		}
		if s.hasOtherEffectiveChampion(candidate, command) && command.DuplicateChampionResolutionID == "" {
			return ErrDuplicateChampion
		}
		if isCorrection && candidate.EventRosters.ReferencesRelation(command.SupersedesID) {
			return ErrQualifiedRosterCorrectionRequired
		}
		var appendErr error
		outcome, appendErr = candidate.appendRelation(command, now)
		if appendErr != nil {
			return appendErr
		}
		candidate.Outbox = append(candidate.Outbox, QualificationOutboxItem{Relation: outcome.Relation})
		return nil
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
	if err != nil || outcome.Replayed {
		return outcome, err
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
	if command.CommandID == "" || command.CommandID != command.Qualification.CommandID || command.ExpectedCompetitionVersion < 1 || command.EntryID == "" || command.SupersededRosterID == "" || command.ReplacementRoster.ID == "" || command.ReplacementRoster.EntryID != command.EntryID || command.Qualification.SupersedesID == "" || command.ReplacementRoster.TargetCompetitionID != command.Qualification.TargetCompetitionID {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	grant, err := s.reserveAction(ctx, command.Qualification, "correct-qualified-event-roster")
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	if err := s.evidence.VerifyQualificationEvidence(ctx, grant, command.Qualification); err != nil {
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

func validateRosterProvenance(state *QualificationState, roster EventRosterSnapshot) error {
	if state == nil || roster.Validate() != nil {
		return ErrInvalidEventRoster
	}
	var creator, champion *EventRosterMember
	for i := range roster.Members {
		member := &roster.Members[i]
		switch member.Role {
		case EventRosterRoleCreator:
			if creator != nil || member.CreatorProgrammeRecordID == "" || member.QualificationRelationID != "" {
				return ErrInvalidEventRoster
			}
			creator = member
		case EventRosterRoleCommunityChampion:
			if champion != nil || member.QualificationRelationID == "" || member.CreatorProgrammeRecordID != "" {
				return ErrInvalidEventRoster
			}
			champion = member
		default:
			if member.CreatorProgrammeRecordID != "" || member.QualificationRelationID != "" {
				return ErrInvalidEventRoster
			}
		}
	}
	if creator == nil || champion == nil || creator.CreatorProgrammeRecordID == "" || champion.QualificationRelationID == "" {
		return ErrInvalidEventRoster
	}
	relation := state.effectiveRelationForCreator(creator.CreatorProgrammeRecordID)
	if relation == nil || relation.ID != champion.QualificationRelationID || relation.CreatorUserID != creator.UserID || relation.ChampionUserID != champion.UserID {
		return ErrInvalidEventRoster
	}
	return nil
}

func (s *QualificationService) hasOtherEffectiveChampion(state *QualificationState, command QualificationCommand) bool {
	superseded := make(map[QualificationRelationID]struct{}, len(state.Relations))
	for _, relation := range state.Relations {
		if relation.SupersedesID != "" {
			superseded[relation.SupersedesID] = struct{}{}
		}
	}
	for _, relation := range state.Relations {
		if _, old := superseded[relation.ID]; !old && relation.CreatorProgrammeRecordID != command.CreatorProgrammeRecordID && relation.ChampionUserID == command.ChampionUserID {
			return true
		}
	}
	return false
}
