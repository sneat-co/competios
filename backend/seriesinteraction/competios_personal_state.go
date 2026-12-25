package seriesinteraction

import (
	"context"
	"errors"
	"strconv"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// CompetiosTournamentCreatorResolver resolves a product principal only when it
// owns a durable creator application. The Series aggregate is Competios-owned,
// so this does not make a host identity an implicit creator-programme record.
type CompetiosTournamentCreatorResolver struct{ series series.Repository }

func NewCompetiosTournamentCreatorResolver(repository series.Repository) (*CompetiosTournamentCreatorResolver, error) {
	if repository == nil {
		return nil, ErrInvalidInteraction
	}
	return &CompetiosTournamentCreatorResolver{series: repository}, nil
}

func (r *CompetiosTournamentCreatorResolver) ResolveTournamentCreator(ctx context.Context, subject Subject, spaceID series.SpaceID, editionID series.EditionID) (series.CreatorID, error) {
	if r == nil || r.series == nil || subject.PrincipalRef == "" || spaceID == "" || editionID == "" {
		return "", ErrInvalidInteraction
	}
	aggregate, err := r.series.Get(ctx, spaceID)
	if err != nil {
		return "", ErrInvalidInteraction
	}
	creatorID := series.CreatorID(subject.PrincipalRef)
	if _, err := series.ValidateBoundCreatorApplication(aggregate, creatorID, editionID); err != nil {
		return "", ErrInvalidInteraction
	}
	return creatorID, nil
}

var _ TournamentCreatorResolver = (*CompetiosTournamentCreatorResolver)(nil)

// CompetiosTournamentPersonalStateConfig is the narrow set of authoritative
// Competios readers used to build a personal card. No host service performs a
// qualification, roster, bracket, or battle join.
type CompetiosTournamentPersonalStateConfig struct {
	Editions         series.EditionSlugIdentityRepository
	Competitions     competios.Repository
	Qualifications   competios.QualificationRepository
	BattleNavigation TournamentBattleNavigationIssuer
}

// CompetiosTournamentPersonalState projects the creator's durable tournament
// state into the deliberately small bot/web contract. It never copies an
// account, relation, roster, entry, contest, battle, or competition ID.
type CompetiosTournamentPersonalState struct {
	editions         series.EditionSlugIdentityRepository
	competitions     competios.Repository
	qualifications   competios.QualificationRepository
	battleNavigation TournamentBattleNavigationIssuer
}

func NewCompetiosTournamentPersonalState(config CompetiosTournamentPersonalStateConfig) (*CompetiosTournamentPersonalState, error) {
	if config.Editions == nil || config.Competitions == nil || config.Qualifications == nil || config.BattleNavigation == nil {
		return nil, ErrInvalidInteraction
	}
	return &CompetiosTournamentPersonalState{editions: config.Editions, competitions: config.Competitions, qualifications: config.Qualifications, battleNavigation: config.BattleNavigation}, nil
}

func (p *CompetiosTournamentPersonalState) PersonalTournamentState(ctx context.Context, binding TournamentBinding, aggregate *series.Series) (TournamentPersonalState, error) {
	if p == nil || p.editions == nil || p.competitions == nil || p.qualifications == nil || p.battleNavigation == nil || !validPersonalTournamentBinding(binding) || series.ValidatePersistedSeries(aggregate) != nil || aggregate.SpaceID != binding.SpaceID {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	bound, err := series.ValidateBoundCreatorApplication(aggregate, binding.CreatorID, binding.EditionID)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	_, competition, err := resolveTargetCompetition(ctx, p.editions, p.competitions, binding.SpaceID, binding.EditionID, binding.EditionSlug)
	if err != nil {
		return TournamentPersonalState{}, err
	}
	standing, err := resolveCreatorStanding(ctx, p.qualifications, competition, binding)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	state := TournamentPersonalState{NextAction: personalNextAction(bound.Application.State, bound.Commitment.State), SourceRevision: standing.sourceRevision}
	if standing.relation == nil {
		return state, nil
	}
	state.Qualifier = &contract4competios.PersonalQualifierProjection{
		State:        "qualified",
		Registration: tournamentTarget(contract4competios.TournamentNavigationQualifier, binding),
	}
	if standing.roster == nil {
		state.NextAction = "awaiting-roster"
		return state, nil
	}
	state.EntryRoster = rosterProjection(*standing.roster)
	state.NextAction = "awaiting-bracket"
	if standing.position == nil {
		return state, nil
	}
	if err := p.applyBracketPosition(ctx, binding, competition.ID, standing.position, &state); err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	return state, nil
}

// resolveTargetCompetition reads one exact Edition of a Space and its
// validated target competition.
func resolveTargetCompetition(ctx context.Context, editions series.EditionSlugIdentityRepository, competitions competios.Repository, spaceID series.SpaceID, editionID series.EditionID, editionSlug string) (series.Edition, *competios.Competition, error) {
	edition, err := editions.GetEdition(ctx, spaceID, editionID)
	if err != nil || edition.SpaceID != spaceID || edition.ID != editionID || edition.Slug != editionSlug || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil {
		return series.Edition{}, nil, ErrInvalidInteraction
	}
	competition, err := competitions.Get(ctx, edition.Target.CompetitionID)
	if err != nil || competition == nil || competition.Validate() != nil || competition.ID != edition.Target.CompetitionID || competition.OwnerSpaceID != competios.SpaceID(spaceID) {
		return series.Edition{}, nil, ErrInvalidInteraction
	}
	return edition, competition, nil
}

// creatorStanding is how far a bound creator has progressed in one
// competition. Each later field is nil until the stage before it is reached.
type creatorStanding struct {
	sourceRevision string
	relation       *competios.QualificationRelation
	roster         *competios.EventRosterSnapshot
	position       *competios.EntryBracketPosition
}

func resolveCreatorStanding(ctx context.Context, qualifications competios.QualificationRepository, competition *competios.Competition, binding TournamentBinding) (standing creatorStanding, err error) {
	qualification, err := qualifications.GetQualificationState(ctx, competition.ID)
	if err != nil || qualification == nil || qualification.TargetCompetitionID != competition.ID || qualification.Validate() != nil {
		return creatorStanding{}, ErrInvalidInteraction
	}
	standing.sourceRevision, err = projectionRevision("", qualification, strconv.FormatInt(competition.Version, 10))
	recordID := series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID)
	standing.relation = qualification.EffectiveRelationForCreator(recordID)
	if standing.relation == nil {
		return standing, err
	}
	if standing.relation.TargetCompetitionID != competition.ID || standing.relation.CreatorUserID != string(binding.CreatorID) {
		return creatorStanding{}, ErrInvalidInteraction
	}
	standing.roster, err = effectiveCreatorRoster(qualification, recordID, standing.relation.ID)
	if err != nil || standing.roster == nil {
		return standing, err
	}
	entry, err := rosterEntry(competition, *standing.roster)
	if err != nil {
		return creatorStanding{}, err
	}
	standing.position, err = competition.CurrentEntryBracketPosition(entry.ID)
	return standing, err
}

func (p *CompetiosTournamentPersonalState) applyBracketPosition(ctx context.Context, binding TournamentBinding, competitionID competios.CompetitionID, position *competios.EntryBracketPosition, state *TournamentPersonalState) error {
	switch position.Kind {
	case competios.EntryBracketPositionBye:
		state.Pairing = &contract4competios.PersonalPairingProjection{State: "bye"}
		state.NextAction = "awaiting-opponent"
	case competios.EntryBracketPositionPairing:
		state.Pairing = &contract4competios.PersonalPairingProjection{State: string(position.Contest.Status)}
		hasBattle := position.Contest.ExecutionBinding != nil
		if hasBattle {
			ref, err := p.battleNavigation.IssueTournamentBattleNavigation(ctx, binding, competitionID, position.Contest.ID, position.Contest.ExecutionBinding)
			if err != nil {
				return ErrInvalidInteraction
			}
			state.Pairing.Battle = tournamentTarget(contract4competios.TournamentNavigationBattle, binding)
			state.Pairing.Battle.OpaqueRef = ref
		}
		switch status := position.Contest.Status; {
		case status == competios.ContestStatusPending:
			state.NextAction = "awaiting-opponent"
		case status == competios.ContestStatusReady && !hasBattle:
			state.NextAction = "awaiting-battle"
		case (status == competios.ContestStatusReady || status == competios.ContestStatusStarted) && hasBattle:
			state.NextAction = "open-pairing"
		case status == competios.ContestStatusAwaitingTiebreak && hasBattle:
			state.NextAction = "awaiting-tiebreak"
		case status == competios.ContestStatusAwaitingAdjudication:
			state.NextAction = "awaiting-adjudication"
		default:
			return ErrInvalidInteraction
		}
	case competios.EntryBracketPositionEliminated, competios.EntryBracketPositionChampion, competios.EntryBracketPositionVoided:
		state.Completion = &contract4competios.PersonalCompletionProjection{EditionSlug: binding.EditionSlug, State: string(position.Kind), History: tournamentTarget(contract4competios.TournamentNavigationHistory, binding)}
		state.NextAction = "open-history"
	default:
		return ErrInvalidInteraction
	}
	return nil
}

var _ TournamentPersonalStatePort = (*CompetiosTournamentPersonalState)(nil)

func validPersonalTournamentBinding(binding TournamentBinding) bool {
	return binding.SpaceID != "" && binding.CreatorID != "" && binding.EditionID != "" && validSlug(binding.SeriesSlug) && validSlug(binding.EditionSlug)
}

func personalNextAction(application series.ApplicationState, commitment series.CommitmentState) string {
	switch application {
	case series.ApplicationDraft:
		return "submit-application"
	case series.ApplicationSubmitted, series.ApplicationUnderReview:
		return "awaiting-review"
	case series.ApplicationShortlisted:
		return "awaiting-decision"
	case series.ApplicationApproved:
		switch commitment {
		case series.CommitmentNone:
			return "awaiting-invitation"
		case series.CommitmentInvited:
			return "accept-invitation"
		case series.CommitmentAccepted:
			return "awaiting-confirmation"
		case series.CommitmentConfirmed:
			return "open-qualifier"
		}
	}
	return ""
}

func tournamentTarget(kind contract4competios.TournamentNavigationKind, binding TournamentBinding) contract4competios.TournamentNavigationTarget {
	return contract4competios.TournamentNavigationTarget{Kind: kind, SeriesSlug: binding.SeriesSlug, EditionSlug: binding.EditionSlug}
}

func effectiveCreatorRoster(state *competios.QualificationState, recordID competios.CreatorProgrammeRecordID, relationID competios.QualificationRelationID) (*competios.EventRosterSnapshot, error) {
	var found *competios.EventRosterSnapshot
	for _, candidate := range state.EventRosters.Snapshots {
		effective := state.EventRosters.EffectiveSnapshot(candidate.ID)
		if effective == nil || effective.ID != candidate.ID || !rosterBindsCreator(*effective, recordID, relationID) {
			continue
		}
		if found != nil {
			return nil, errors.New("multiple effective creator rosters")
		}
		found = effective
	}
	return found, nil
}

func rosterBindsCreator(roster competios.EventRosterSnapshot, recordID competios.CreatorProgrammeRecordID, relationID competios.QualificationRelationID) bool {
	creator, champion := false, false
	for _, member := range roster.Members {
		if member.CreatorProgrammeRecordID == recordID {
			creator = true
		}
		if member.QualificationRelationID == relationID {
			champion = true
		}
	}
	return creator && champion
}

func rosterEntry(competition *competios.Competition, roster competios.EventRosterSnapshot) (competios.Entry, error) {
	var found *competios.Entry
	for i := range competition.Entries {
		entry := &competition.Entries[i]
		if (roster.EntryID != "" && entry.ID == roster.EntryID) || (roster.EntryID == "" && entry.ParticipantID == roster.ParticipantID) {
			if found != nil {
				return competios.Entry{}, ErrInvalidInteraction
			}
			found = entry
		}
	}
	if found == nil || !sameRosterMembers(found.Roster, roster.Members) {
		return competios.Entry{}, ErrInvalidInteraction
	}
	return *found, nil
}

func sameRosterMembers(entry []competios.RosterMember, roster []competios.EventRosterMember) bool {
	if len(entry) != len(roster) {
		return false
	}
	seen := make(map[string]struct{}, len(entry))
	for _, member := range entry {
		seen[member.UserID] = struct{}{}
	}
	for _, member := range roster {
		if _, exists := seen[member.UserID]; !exists {
			return false
		}
	}
	return true
}

func rosterProjection(roster competios.EventRosterSnapshot) *contract4competios.PersonalEntryRosterProjection {
	members := make([]contract4competios.PersonalEventRosterMemberProjection, 0, len(roster.Members))
	for _, member := range roster.Members {
		members = append(members, contract4competios.PersonalEventRosterMemberProjection{Role: contract4competios.EventRosterRole(member.Role)})
	}
	return &contract4competios.PersonalEntryRosterProjection{Members: members, LockedAt: roster.LockedAt}
}
