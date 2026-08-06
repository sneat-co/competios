package api4competiosapp

import (
	"context"
	"sort"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

// repositoryOrganiserOperationFacts is the sole production facts join. It
// combines a Competios-owned staging aggregate with the canonical Series
// application/commitment binding, QualificationState, and Competition. Staged
// values cannot become executable unless all four durable views agree.
type repositoryOrganiserOperationFacts struct {
	series         series.Repository
	qualifications *competios.QualificationService
	plans          competios.OrganiserOperationPlanRepository
}

func newRepositoryOrganiserOperationFacts(seriesRepository series.Repository, qualifications *competios.QualificationService, plans competios.OrganiserOperationPlanRepository) (*repositoryOrganiserOperationFacts, error) {
	if seriesRepository == nil || qualifications == nil || plans == nil {
		return nil, errOrganiserOperation
	}
	return &repositoryOrganiserOperationFacts{series: seriesRepository, qualifications: qualifications, plans: plans}, nil
}

func (f *repositoryOrganiserOperationFacts) DeriveOrganiserOperationSelections(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID, competition *competios.Competition) ([]OrganiserOperationSelection, error) {
	if f == nil || f.series == nil || f.qualifications == nil || f.plans == nil || spaceID == "" || editionID == "" || competition == nil ||
		competition.ID == "" || competition.OwnerSpaceID != competios.SpaceID(spaceID) || competition.Validate() != nil {
		return nil, errOrganiserOperation
	}
	seriesAggregate, err := f.series.Get(ctx, spaceID)
	if err != nil || seriesAggregate == nil || seriesAggregate.SpaceID != spaceID || series.ValidatePersistedSeries(seriesAggregate) != nil {
		return nil, errOrganiserOperation
	}
	qualificationState, err := f.qualifications.ReadQualificationState(ctx, competition.ID)
	if err != nil || qualificationState == nil || qualificationState.TargetCompetitionID != competition.ID || qualificationState.Validate() != nil {
		return nil, errOrganiserOperation
	}
	plan, err := f.plans.GetOrganiserOperationPlan(ctx, competios.SpaceID(spaceID), string(editionID))
	if err != nil || plan == nil || plan.Validate() != nil || plan.SeriesSpaceID != competios.SpaceID(spaceID) || plan.EditionID != string(editionID) || plan.TargetCompetitionID != competition.ID {
		return nil, errOrganiserOperation
	}
	selections := make([]OrganiserOperationSelection, 0, len(plan.Qualifications)+1+len(plan.ContestLaunches))
	for _, candidate := range plan.Qualifications {
		bound, bindErr := series.ValidateBoundCreatorApplication(seriesAggregate, series.CreatorID(candidate.CreatorID), editionID)
		if bindErr != nil || bound.Application.State != series.ApplicationApproved || bound.Commitment.State != series.CommitmentConfirmed ||
			bound.Commitment.EditionID != editionID || bound.Commitment.RecipientID != series.CreatorID(candidate.CreatorID) {
			return nil, errOrganiserOperation
		}
		recordID := competios.CreatorProgrammeRecordID(series.CreatorProgrammeRecordID(spaceID, series.CreatorID(candidate.CreatorID)))
		if recordID == "" {
			return nil, errOrganiserOperation
		}
		selection, present, deriveErr := deriveQualificationSelection(candidate, recordID, qualificationState, competition)
		if deriveErr != nil {
			return nil, deriveErr
		}
		if present {
			selections = append(selections, selection)
		}
	}
	if selection, present, deriveErr := deriveSeedingSelection(plan.Seeding, competition); deriveErr != nil {
		return nil, deriveErr
	} else if present {
		selections = append(selections, selection)
	}
	for _, launch := range plan.ContestLaunches {
		if selection, present, deriveErr := deriveLaunchSelection(launch, competition); deriveErr != nil {
			return nil, deriveErr
		} else if present {
			selections = append(selections, selection)
		}
	}
	if len(selections) > maxOrganiserChoices {
		return nil, errOrganiserOperation
	}
	return selections, nil
}

func deriveQualificationSelection(candidate competios.OrganiserQualificationPlan, recordID competios.CreatorProgrammeRecordID, state *competios.QualificationState, competition *competios.Competition) (OrganiserOperationSelection, bool, error) {
	current := state.EffectiveRelationForCreator(recordID)
	if candidate.Correction != nil {
		if current != nil && current.ID == candidate.RelationID {
			entry := competitionEntry(competition, candidate.Roster.EntryID)
			roster := state.EventRosters.EffectiveSnapshot(candidate.Roster.ID)
			if entry == nil || roster == nil || !relationMatchesCorrectionPlan(*current, candidate, recordID, competition.ID) ||
				!initialRosterMatchesPlan(*roster, *entry, candidate, recordID, current.ID, competition.ID) ||
				roster.SupersedesID != candidate.Correction.SupersededRosterID || roster.CorrectionReason != candidate.Correction.Reason ||
				roster.AdjudicationID != candidate.Correction.AdjudicationID {
				return OrganiserOperationSelection{}, false, errOrganiserOperation
			}
			return OrganiserOperationSelection{}, false, nil
		}
		if current == nil || current.ID != candidate.Correction.SupersedesRelationID || current.CreatorProgrammeRecordID != recordID || current.CreatorUserID != candidate.CreatorID {
			return OrganiserOperationSelection{}, false, errOrganiserOperation
		}
		oldRoster := state.EventRosters.EffectiveSnapshot(candidate.Correction.SupersededRosterID)
		entry := competitionEntry(competition, candidate.Roster.EntryID)
		if oldRoster == nil || entry == nil || oldRoster.TargetCompetitionID != competition.ID || oldRoster.ParticipantID != candidate.Roster.ParticipantID ||
			oldRoster.SlotID != candidate.Roster.SlotID || oldRoster.EntryID != candidate.Roster.EntryID || !oldRoster.LockedAt.Equal(candidate.Roster.LockedAt) ||
			entry.ParticipantID != candidate.Roster.ParticipantID || entry.Acceptance != candidate.Roster.Acceptance || !rosterReferencesRelation(*oldRoster, recordID, current.ID) ||
			!entryRosterMatches(entry.Roster, current.CreatorUserID, current.ChampionUserID) {
			return OrganiserOperationSelection{}, false, errOrganiserOperation
		}
		replacement, err := competios.NewEventRosterSnapshot(candidate.Roster.ID, competition.ID, oldRoster.ParticipantID, oldRoster.SlotID, oldRoster.Policy, []competios.EventRosterMember{
			{UserID: candidate.CreatorID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: recordID},
			{UserID: candidate.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: candidate.RelationID},
		}, oldRoster.LockedAt)
		if err != nil {
			return OrganiserOperationSelection{}, false, errOrganiserOperation
		}
		replacement.EntryID = candidate.Roster.EntryID
		command := competios.QualifiedEventRosterCorrectionCommand{
			Qualification: competios.QualificationCommand{
				RelationID: candidate.RelationID, TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: recordID,
				CreatorUserID: candidate.CreatorID, ChampionUserID: candidate.ChampionUserID, Evidence: candidate.Evidence,
				RuleVersion: candidate.RuleVersion, AuthorityEvidenceID: candidate.AuthorityEvidenceID,
				SupersedesID: candidate.Correction.SupersedesRelationID, CorrectionReason: candidate.Correction.Reason,
				AdjudicationID: candidate.Correction.AdjudicationID, DuplicateChampionResolutionID: candidate.DuplicateChampionResolutionID,
			},
			SupersededRosterID: candidate.Correction.SupersededRosterID, ReplacementRoster: replacement, EntryID: candidate.Roster.EntryID,
		}
		return finaliseSelection(OrganiserOperationSelection{
			Key: "qualification-" + candidate.ID + "-correction", Action: api4competios.OrganiserOperationCorrectQualifiedRoster, Label: "Correct qualified roster",
			CompetitionID: competition.ID, CompetitionVersion: competition.Version, RosterCorrection: &command,
		}), true, nil
	}
	if current == nil {
		command := competios.QualificationCommand{
			RelationID: candidate.RelationID, TargetCompetitionID: competition.ID, CreatorProgrammeRecordID: recordID,
			CreatorUserID: candidate.CreatorID, ChampionUserID: candidate.ChampionUserID, Evidence: candidate.Evidence,
			RuleVersion: candidate.RuleVersion, AuthorityEvidenceID: candidate.AuthorityEvidenceID,
			DuplicateChampionResolutionID: candidate.DuplicateChampionResolutionID,
		}
		return finaliseSelection(OrganiserOperationSelection{
			Key: "qualification-" + candidate.ID, Action: api4competios.OrganiserOperationQualifyChampion, Label: "Qualify champion",
			CompetitionID: competition.ID, CompetitionVersion: competition.Version, Qualification: &command,
		}), true, nil
	}
	if !relationMatchesInitialPlan(*current, candidate, recordID) {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	if roster := state.EventRosters.EffectiveSnapshot(candidate.Roster.ID); roster != nil {
		entry := competitionEntry(competition, candidate.Roster.EntryID)
		if entry == nil || !initialRosterMatchesPlan(*roster, *entry, candidate, recordID, current.ID, competition.ID) {
			return OrganiserOperationSelection{}, false, errOrganiserOperation
		}
		return OrganiserOperationSelection{}, false, nil
	}
	if effectiveRosterReferences(state.EventRosters, recordID, current.ID) {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	if competition.ParticipantKind != competios.ParticipantKindTeam || competitionEntry(competition, candidate.Roster.EntryID) != nil {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: competios.EventRosterRoleCreator, ExactCount: 1}, {Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1}}}
	roster, err := competios.NewEventRosterSnapshot(candidate.Roster.ID, competition.ID, candidate.Roster.ParticipantID, candidate.Roster.SlotID, policy, []competios.EventRosterMember{
		{UserID: candidate.CreatorID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: recordID},
		{UserID: candidate.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: current.ID},
	}, candidate.Roster.LockedAt)
	if err != nil {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	roster.EntryID = candidate.Roster.EntryID
	entry := competios.Entry{ID: candidate.Roster.EntryID, ParticipantID: candidate.Roster.ParticipantID, Kind: competios.ParticipantKindTeam,
		Roster: []competios.RosterMember{{UserID: candidate.CreatorID}, {UserID: candidate.ChampionUserID}}, Acceptance: candidate.Roster.Acceptance}
	command := competios.EventRosterLockCommand{Roster: roster, Entry: entry}
	return finaliseSelection(OrganiserOperationSelection{
		Key: "qualification-" + candidate.ID + "-roster", Action: api4competios.OrganiserOperationLockQualifiedRoster, Label: "Lock qualified roster",
		CompetitionID: competition.ID, CompetitionVersion: competition.Version, RosterLock: &command,
	}), true, nil
}

func deriveSeedingSelection(input *competios.SeedInput, competition *competios.Competition) (OrganiserOperationSelection, bool, error) {
	if input == nil || competition.Status != competios.CompetitionStatusEnrolling || competition.Seeding != nil {
		return OrganiserOperationSelection{}, false, nil
	}
	required, err := competition.Format.RequiredEntries()
	if err != nil {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	minimum, err := competition.Format.MinimumEntriesToLock()
	if err != nil {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	if len(competition.Entries) < minimum {
		return OrganiserOperationSelection{}, false, nil
	}
	if len(competition.Entries) > required ||
		(competition.Format.Kind != competios.FormatKindByeCapableKnockoutV1 && len(competition.Entries) != required) || !stagedSeedingMatchesEntries(*input, competition.Entries) {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	copy := *input
	copy.AdminOrder = append([]competios.EntryID(nil), input.AdminOrder...)
	return finaliseSelection(OrganiserOperationSelection{
		Key: "lock-bracket", Action: api4competios.OrganiserOperationLockBracket, Label: "Lock tournament bracket",
		CompetitionID: competition.ID, CompetitionVersion: competition.Version, Seeding: &copy,
	}), true, nil
}

func deriveLaunchSelection(plan competios.OrganiserContestLaunchPlan, competition *competios.Competition) (OrganiserOperationSelection, bool, error) {
	contest := competitionContest(competition, plan.ContestID)
	if contest == nil {
		if len(competition.Stages) == 0 {
			return OrganiserOperationSelection{}, false, nil
		}
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	if contest.GameBinding != nil {
		return OrganiserOperationSelection{}, false, nil
	}
	if contest.PendingGameLaunch != nil {
		return OrganiserOperationSelection{}, false, nil
	}
	if contest.Status != competios.ContestStatusReady || contest.Scheduling.Status != competios.SchedulingStatusConfirmed || len(contest.Lineups) != len(contest.Slots) {
		return OrganiserOperationSelection{}, false, nil
	}
	if !stagedAssignmentsMatchContest(plan.Assignments, contest) {
		return OrganiserOperationSelection{}, false, errOrganiserOperation
	}
	return finaliseSelection(OrganiserOperationSelection{
		Key: "launch-" + string(contest.ID), Action: api4competios.OrganiserOperationLaunchContest, Label: "Launch scheduled contest",
		CompetitionID: competition.ID, CompetitionVersion: competition.Version, ContestID: contest.ID,
		Assignments: append([]competios.SideAssignmentInput(nil), plan.Assignments...),
	}), true, nil
}

func finaliseSelection(value OrganiserOperationSelection) OrganiserOperationSelection {
	value.StateDigest = canonicalSelectionDigest(value)
	return value
}

func relationMatchesInitialPlan(relation competios.QualificationRelation, plan competios.OrganiserQualificationPlan, recordID competios.CreatorProgrammeRecordID) bool {
	return relation.ID == plan.RelationID && relation.TargetCompetitionID != "" && relation.CreatorProgrammeRecordID == recordID &&
		relation.CreatorUserID == plan.CreatorID && relation.ChampionUserID == plan.ChampionUserID && relation.Evidence == plan.Evidence &&
		relation.RuleVersion == plan.RuleVersion && relation.AuthorityEvidenceID == plan.AuthorityEvidenceID && relation.SupersedesID == "" &&
		relation.CorrectionReason == "" && relation.AdjudicationID == ""
}

func relationMatchesCorrectionPlan(relation competios.QualificationRelation, plan competios.OrganiserQualificationPlan, recordID competios.CreatorProgrammeRecordID, target competios.CompetitionID) bool {
	return plan.Correction != nil && relation.ID == plan.RelationID && relation.TargetCompetitionID == target && relation.CreatorProgrammeRecordID == recordID &&
		relation.CreatorUserID == plan.CreatorID && relation.ChampionUserID == plan.ChampionUserID && relation.Evidence == plan.Evidence &&
		relation.RuleVersion == plan.RuleVersion && relation.AuthorityEvidenceID == plan.AuthorityEvidenceID &&
		relation.SupersedesID == plan.Correction.SupersedesRelationID && relation.CorrectionReason == plan.Correction.Reason && relation.AdjudicationID == plan.Correction.AdjudicationID
}

func rosterReferencesRelation(roster competios.EventRosterSnapshot, recordID competios.CreatorProgrammeRecordID, relationID competios.QualificationRelationID) bool {
	var creator, champion bool
	for _, member := range roster.Members {
		creator = creator || (member.Role == competios.EventRosterRoleCreator && member.CreatorProgrammeRecordID == recordID)
		champion = champion || (member.Role == competios.EventRosterRoleCommunityChampion && member.QualificationRelationID == relationID)
	}
	return creator && champion
}

func initialRosterMatchesPlan(roster competios.EventRosterSnapshot, entry competios.Entry, plan competios.OrganiserQualificationPlan, recordID competios.CreatorProgrammeRecordID, relationID competios.QualificationRelationID, target competios.CompetitionID) bool {
	return roster.ID == plan.Roster.ID && roster.TargetCompetitionID == target && roster.ParticipantID == plan.Roster.ParticipantID && roster.SlotID == plan.Roster.SlotID &&
		roster.EntryID == plan.Roster.EntryID && roster.LockedAt.Equal(plan.Roster.LockedAt) && rosterReferencesRelation(roster, recordID, relationID) &&
		entry.ID == plan.Roster.EntryID && entry.ParticipantID == plan.Roster.ParticipantID && entry.Acceptance == plan.Roster.Acceptance &&
		entryRosterMatches(entry.Roster, plan.CreatorID, plan.ChampionUserID)
}

func entryRosterMatches(roster []competios.RosterMember, creatorID, championID string) bool {
	if len(roster) != 2 || creatorID == "" || championID == "" || creatorID == championID {
		return false
	}
	seen := map[string]bool{}
	for _, member := range roster {
		if member.UserID == "" || seen[member.UserID] {
			return false
		}
		seen[member.UserID] = true
	}
	return seen[creatorID] && seen[championID]
}

func effectiveRosterReferences(book competios.EventRosterBook, recordID competios.CreatorProgrammeRecordID, relationID competios.QualificationRelationID) bool {
	superseded := make(map[competios.EventRosterID]struct{}, len(book.Snapshots))
	for _, snapshot := range book.Snapshots {
		if snapshot.SupersedesID != "" {
			superseded[snapshot.SupersedesID] = struct{}{}
		}
	}
	for _, snapshot := range book.Snapshots {
		if _, historical := superseded[snapshot.ID]; !historical && rosterReferencesRelation(snapshot, recordID, relationID) {
			return true
		}
	}
	return false
}

func competitionEntry(competition *competios.Competition, id competios.EntryID) *competios.Entry {
	for i := range competition.Entries {
		if competition.Entries[i].ID == id {
			entry := competition.Entries[i]
			entry.Roster = append([]competios.RosterMember(nil), entry.Roster...)
			return &entry
		}
	}
	return nil
}

func competitionContest(competition *competios.Competition, id competios.ContestID) *competios.Contest {
	for stageIndex := range competition.Stages {
		for contestIndex := range competition.Stages[stageIndex].Contests {
			if competition.Stages[stageIndex].Contests[contestIndex].ID == id {
				contest := competition.Stages[stageIndex].Contests[contestIndex]
				return &contest
			}
		}
	}
	return nil
}

func stagedSeedingMatchesEntries(input competios.SeedInput, entries []competios.Entry) bool {
	switch input.Policy {
	case competios.SeedPolicyRandom:
		return len(input.AdminOrder) == 0 && input.RankingSnapshotID == ""
	case competios.SeedPolicyRanked:
		if input.RankingSnapshotID == "" || len(input.AdminOrder) != 0 {
			return false
		}
		ranks := make(map[int]struct{}, len(entries))
		for _, entry := range entries {
			if entry.SeedRank < 1 {
				return false
			}
			if _, duplicate := ranks[entry.SeedRank]; duplicate {
				return false
			}
			ranks[entry.SeedRank] = struct{}{}
		}
		return true
	case competios.SeedPolicyAdmin:
		if len(input.AdminOrder) != len(entries) {
			return false
		}
		left := append([]competios.EntryID(nil), input.AdminOrder...)
		right := make([]competios.EntryID, len(entries))
		for i := range entries {
			right[i] = entries[i].ID
		}
		sort.Slice(left, func(i, j int) bool { return left[i] < left[j] })
		sort.Slice(right, func(i, j int) bool { return right[i] < right[j] })
		for i := range left {
			if left[i] == "" || left[i] != right[i] || (i > 0 && left[i] == left[i-1]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func stagedAssignmentsMatchContest(assignments []competios.SideAssignmentInput, contest *competios.Contest) bool {
	if contest == nil || len(assignments) != len(contest.Slots) || len(contest.Lineups) != len(contest.Slots) {
		return false
	}
	lineups := make(map[competios.EntryID]struct{}, len(contest.Lineups))
	for _, lineup := range contest.Lineups {
		lineups[lineup.EntryID] = struct{}{}
	}
	entries, sides := make(map[competios.EntryID]struct{}, len(assignments)), make(map[string]struct{}, len(assignments))
	for _, assignment := range assignments {
		if assignment.EntryID == "" || assignment.Side == "" {
			return false
		}
		if _, exists := lineups[assignment.EntryID]; !exists {
			return false
		}
		if _, duplicate := entries[assignment.EntryID]; duplicate {
			return false
		}
		if _, duplicate := sides[assignment.Side]; duplicate {
			return false
		}
		entries[assignment.EntryID], sides[assignment.Side] = struct{}{}, struct{}{}
	}
	if len(entries) != len(lineups) {
		return false
	}
	for _, slot := range contest.Slots {
		if slot.EntryID == "" {
			return false
		}
		if _, exists := entries[slot.EntryID]; !exists {
			return false
		}
	}
	return true
}
