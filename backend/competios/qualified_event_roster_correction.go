package competios

import (
	"bytes"
	"encoding/json"
	"time"
)

const qualifiedEventRosterCorrectionAction = "correct-qualified-event-roster"

// ApplyQualifiedEventRosterCorrection is called only while the target
// Competition and QualificationState are isolated by the same transaction.
// Keeping the transition here lets every storage adapter prove the same
// append-only and no-detached-write invariants.
func ApplyQualifiedEventRosterCorrection(
	competition *Competition,
	state *QualificationState,
	command QualifiedEventRosterCorrectionCommand,
	now time.Time,
) (QualifiedEventRosterCorrectionOutcome, error) {
	// Correction provenance is derived from the authorised qualification
	// command, never accepted as a free-standing roster claim.
	command.ReplacementRoster.SupersedesID = command.SupersededRosterID
	command.ReplacementRoster.CorrectionReason = command.Qualification.CorrectionReason
	command.ReplacementRoster.CorrectionCommandID = command.CommandID
	command.ReplacementRoster.CorrectionActorID = command.Qualification.ActorUserID
	command.ReplacementRoster.AuthorityEvidenceID = command.Qualification.AuthorityEvidenceID
	command.ReplacementRoster.AdjudicationID = command.Qualification.AdjudicationID
	command.ReplacementRoster.CorrectedAt = now.UTC()
	if competition == nil || state == nil || now.IsZero() ||
		command.CommandID == "" || command.CommandID != command.Qualification.CommandID ||
		competition.ID != state.TargetCompetitionID || competition.ID != command.Qualification.TargetCompetitionID ||
		command.ExpectedCompetitionVersion < 1 || command.EntryID == "" ||
		command.SupersededRosterID == "" || command.ReplacementRoster.ID == "" ||
		command.ReplacementRoster.EntryID != command.EntryID ||
		command.ReplacementRoster.TargetCompetitionID != competition.ID ||
		command.ReplacementRoster.Validate() != nil {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	// The qualification ledger and competition share this command namespace.
	// Check the competition receipt before touching either aggregate so a caller
	// cannot replace an unrelated enrolment, launch, or other durable outcome
	// through the correction path.
	competitionHash, processed, err := competition.checkCommand(
		command.CommandID,
		qualifiedEventRosterCorrectionAction,
		rosterCorrectionPayload(command),
	)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	if replay, exists, err := state.checkRosterCorrectionReceipt(command); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	} else if exists {
		// A valid replay must be present in both aggregates. A receipt in only
		// one aggregate is corrupt/incomplete durable state, never an invitation
		// to recreate or overwrite the missing side.
		if processed == nil || !qualificationCorrectionOutcomeMatchesCompetitionReceipt(replay, processed.Outcome) {
			return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
		}
		return replay, nil
	}
	if processed != nil {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	if competition.Version != command.ExpectedCompetitionVersion {
		return QualifiedEventRosterCorrectionOutcome{}, ErrCompetitionStaleVersion
	}
	oldRoster := state.EventRosters.EffectiveSnapshot(command.SupersededRosterID)
	if oldRoster == nil || oldRoster.ParticipantID != command.ReplacementRoster.ParticipantID ||
		oldRoster.SlotID != command.ReplacementRoster.SlotID ||
		(oldRoster.EntryID != "" && oldRoster.EntryID != command.EntryID) ||
		!oldRoster.LockedAt.Equal(command.ReplacementRoster.LockedAt) ||
		!eventRosterPoliciesEqual(oldRoster.Policy, command.ReplacementRoster.Policy) {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidEventRoster
	}
	entry := competition.findEntry(command.EntryID)
	if entry == nil || entry.ParticipantID != oldRoster.ParticipantID || !entry.WithdrawnAt.IsZero() {
		return QualifiedEventRosterCorrectionOutcome{}, ErrEntryNotFound
	}
	oldRelation := state.effectiveRelationForCreator(command.Qualification.CreatorProgrammeRecordID)
	if oldRelation == nil || oldRelation.ID != command.Qualification.SupersedesID ||
		!oldRosterReferencesRelation(*oldRoster, oldRelation.ID) ||
		command.Qualification.CreatorUserID != oldRelation.CreatorUserID ||
		command.Qualification.CorrectionReason == "" ||
		!replacementRosterMatchesCorrection(*oldRoster, command.ReplacementRoster, command.Qualification, oldRelation) {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	if qualificationHasOtherEffectiveChampion(state, command.Qualification) && command.Qualification.DuplicateChampionResolutionID == "" {
		return QualifiedEventRosterCorrectionOutcome{}, ErrDuplicateChampion
	}
	if err := replaceQualifiedEntryAndSafeLineups(competition, command.EntryID, command.ReplacementRoster); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	if err := state.EventRosters.Supersede(command.ReplacementRoster); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	relation, err := state.appendCorrectionRelation(command.Qualification, now)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	outcome := QualifiedEventRosterCorrectionOutcome{Relation: relation, Roster: command.ReplacementRoster, EntryID: command.EntryID}
	encoded, err := json.Marshal(outcome)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	if state.Receipts == nil {
		state.Receipts = make(map[string]QualificationCommandReceipt)
	}
	payloadCommand := rosterCorrectionPayload(command)
	payload, err := json.Marshal(payloadCommand)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	hash, err := commandPayloadHash(qualifiedEventRosterCorrectionAction, payloadCommand)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	state.Receipts[command.CommandID] = QualificationCommandReceipt{Action: qualifiedEventRosterCorrectionAction, Payload: payload, PayloadHash: hash, Outcome: encoded}
	state.Outbox = append(state.Outbox, QualificationOutboxItem{Relation: relation})
	if err := competition.recordCommand(command.CommandID, qualifiedEventRosterCorrectionAction, competitionHash, outcome, now.UTC()); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	return outcome, nil
}

// qualificationCorrectionOutcomeMatchesCompetitionReceipt proves that the two
// aggregates did not merely reserve the same command ID: they committed the
// exact same correction outcome. The replay flag is a transport concern and is
// never part of either durable receipt.
func qualificationCorrectionOutcomeMatchesCompetitionReceipt(outcome QualifiedEventRosterCorrectionOutcome, recorded []byte) bool {
	outcome.Replayed = false
	expected, err := json.Marshal(outcome)
	return err == nil && bytes.Equal(expected, recorded)
}

func (s *QualificationState) appendCorrectionRelation(command QualificationCommand, now time.Time) (QualificationRelation, error) {
	if s == nil || command.SupersedesID == "" || command.CorrectionReason == "" || command.RelationID == "" || command.TargetCompetitionID != s.TargetCompetitionID || command.CreatorProgrammeRecordID == "" || command.CreatorUserID == "" || command.ChampionUserID == "" || command.CreatorUserID == command.ChampionUserID || command.RuleVersion == "" || command.ActorUserID == "" || command.AuthorityEvidenceID == "" || command.Evidence.Validate() != nil {
		return QualificationRelation{}, ErrInvalidQualification
	}
	for _, relation := range s.Relations {
		if relation.ID == command.RelationID {
			return QualificationRelation{}, ErrInvalidQualification
		}
	}
	current := s.effectiveRelationForCreator(command.CreatorProgrammeRecordID)
	if current == nil || current.ID != command.SupersedesID {
		return QualificationRelation{}, ErrInvalidQualification
	}
	relation := QualificationRelation{ID: command.RelationID, TargetCompetitionID: command.TargetCompetitionID, CreatorProgrammeRecordID: command.CreatorProgrammeRecordID, CreatorUserID: command.CreatorUserID, ChampionUserID: command.ChampionUserID, Evidence: command.Evidence, RuleVersion: command.RuleVersion, ActorUserID: command.ActorUserID, AuthorityEvidenceID: command.AuthorityEvidenceID, SupersedesID: command.SupersedesID, CorrectionReason: command.CorrectionReason, AdjudicationID: command.AdjudicationID, CreatedAt: now.UTC()}
	s.Relations = append(s.Relations, relation)
	return relation, nil
}

func oldRosterReferencesRelation(roster EventRosterSnapshot, relationID QualificationRelationID) bool {
	for _, member := range roster.Members {
		if member.QualificationRelationID == relationID {
			return true
		}
	}
	return false
}

func replacementRosterMatchesCorrection(old, replacement EventRosterSnapshot, command QualificationCommand, previous *QualificationRelation) bool {
	if previous == nil || len(old.Members) != len(replacement.Members) {
		return false
	}
	var oldChampion EventRosterMember
	championCount := 0
	unchanged := make(map[EventRosterMember]int, len(old.Members))
	for _, member := range old.Members {
		if member.QualificationRelationID == previous.ID {
			oldChampion = member
			championCount++
			continue
		}
		unchanged[member]++
	}
	if championCount != 1 || oldChampion.UserID == command.ChampionUserID {
		return false
	}
	newChampionCount := 0
	for _, member := range replacement.Members {
		if member.Role == oldChampion.Role && member.UserID == command.ChampionUserID && member.QualificationRelationID == command.RelationID && member.CreatorProgrammeRecordID == oldChampion.CreatorProgrammeRecordID {
			newChampionCount++
			continue
		}
		if unchanged[member] == 0 {
			return false
		}
		unchanged[member]--
	}
	if newChampionCount != 1 {
		return false
	}
	for _, count := range unchanged {
		if count != 0 {
			return false
		}
	}
	return true
}

func qualificationHasOtherEffectiveChampion(state *QualificationState, command QualificationCommand) bool {
	for _, relation := range state.Relations {
		if current := state.effectiveRelationForCreator(relation.CreatorProgrammeRecordID); current != nil && current.ID == relation.ID && relation.CreatorProgrammeRecordID != command.CreatorProgrammeRecordID && relation.ChampionUserID == command.ChampionUserID {
			return true
		}
	}
	return false
}

func replaceQualifiedEntryAndSafeLineups(competition *Competition, entryID EntryID, roster EventRosterSnapshot) error {
	entry := competition.findEntry(entryID)
	if entry == nil {
		return ErrEntryNotFound
	}
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			contest := &competition.Stages[stageIndex].Contests[contestIndex]
			if !contestHasEntry(contest, entryID) {
				continue
			}
			if !contest.StartedAt.IsZero() || contest.Status == ContestStatusStarted || contest.Status == ContestStatusCompleted || len(contest.Results) != 0 {
				return ErrQualificationRosterCorrectionRequiresAdjudication
			}
			if len(contest.Lineups) != 0 && (contest.Status != ContestStatusReady || contest.ExecutionBinding != nil || contest.PendingExecution != nil) {
				return ErrQualificationRosterCorrectionRequiresAdjudication
			}
		}
	}
	entry.Roster = eventRosterMembersAsRoster(roster.Members)
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			contest := &competition.Stages[stageIndex].Contests[contestIndex]
			for lineupIndex := range contest.Lineups {
				if contest.Lineups[lineupIndex].EntryID == entryID {
					contest.Lineups[lineupIndex].Members = eventRosterMembersAsRoster(roster.Members)
					contest.Revision++
				}
			}
		}
	}
	return nil
}

func eventRosterMembersAsRoster(members []EventRosterMember) []RosterMember {
	roster := make([]RosterMember, len(members))
	for i, member := range members {
		roster[i] = RosterMember{UserID: member.UserID}
	}
	return roster
}
