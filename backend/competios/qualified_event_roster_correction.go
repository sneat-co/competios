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
	// Members keep their stored order, so that the receipts of a correction
	// match the roster that it stores.
	canonical, err := command.ReplacementRoster.canonical()
	if err != nil || competition == nil || state == nil || now.IsZero() || !command.valid() ||
		competition.ID != state.TargetCompetitionID || competition.ID != command.Qualification.TargetCompetitionID {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	command.ReplacementRoster.Members = canonical.Members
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
	if oldRoster == nil || !oldRoster.mayBecome(command.ReplacementRoster) {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidEventRoster
	}
	entry := competition.findEntry(command.EntryID)
	if entry == nil || entry.ParticipantID != oldRoster.ParticipantID || !entry.WithdrawnAt.IsZero() {
		return QualifiedEventRosterCorrectionOutcome{}, ErrEntryNotFound
	}
	oldRelation := state.effectiveRelationForCreator(command.Qualification.CreatorProgrammeRecordID)
	if oldRelation == nil || oldRelation.ID != command.Qualification.SupersedesID ||
		command.Qualification.CreatorUserID != oldRelation.CreatorUserID ||
		!replacementRosterMatchesCorrection(oldRoster.Members, command.ReplacementRoster.Members, command.Qualification) {
		return QualifiedEventRosterCorrectionOutcome{}, ErrInvalidQualification
	}
	if state.duplicatesChampion(command.Qualification) {
		return QualifiedEventRosterCorrectionOutcome{}, ErrDuplicateChampion
	}
	if err := replaceQualifiedEntryAndSafeLineups(competition, entry, command.ReplacementRoster); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	if err := state.EventRosters.Supersede(command.ReplacementRoster); err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	relation, err := state.newRelation(command.Qualification, now)
	if err != nil {
		return QualifiedEventRosterCorrectionOutcome{}, err
	}
	outcome := QualifiedEventRosterCorrectionOutcome{Relation: relation, Roster: command.ReplacementRoster, EntryID: command.EntryID}
	state.record(command.CommandID, qualifiedEventRosterCorrectionAction, rosterCorrectionPayload(command), relation, outcome)
	competition.recordCommand(command.CommandID, qualifiedEventRosterCorrectionAction, competitionHash, outcome, now.UTC())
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

// replacementRosterMatchesCorrection requires that a correction replaces one
// champion, with the relation that qualified them, and nobody else.
func replacementRosterMatchesCorrection(old, replacement []EventRosterMember, command QualificationCommand) bool {
	replaced := 0
	difference := make(map[EventRosterMember]int, len(old)+1)
	for _, member := range old {
		if member.QualificationRelationID == command.SupersedesID {
			if member.UserID == command.ChampionUserID {
				return false
			}
			replaced++
			member.UserID, member.QualificationRelationID = command.ChampionUserID, command.RelationID
		}
		difference[member]++
	}
	for _, member := range replacement {
		difference[member]--
	}
	for _, count := range difference {
		if count != 0 {
			return false
		}
	}
	return replaced == 1
}

func replaceQualifiedEntryAndSafeLineups(competition *Competition, entry *Entry, roster EventRosterSnapshot) error {
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			contest := &competition.Stages[stageIndex].Contests[contestIndex]
			if !contestHasEntry(contest, entry.ID) {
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
				if contest.Lineups[lineupIndex].EntryID == entry.ID {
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
