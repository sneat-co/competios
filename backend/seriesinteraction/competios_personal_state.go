package seriesinteraction

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
	edition, err := p.editions.GetEdition(ctx, binding.SpaceID, binding.EditionID)
	if err != nil || edition.SpaceID != binding.SpaceID || edition.ID != binding.EditionID || edition.Slug != binding.EditionSlug || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	competition, err := p.competitions.Get(ctx, edition.Target.CompetitionID)
	if err != nil || competition == nil || competition.Validate() != nil || competition.ID != edition.Target.CompetitionID || competition.OwnerSpaceID != competios.SpaceID(binding.SpaceID) {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	qualification, err := p.qualifications.GetQualificationState(ctx, competition.ID)
	if err != nil || qualification == nil || qualification.TargetCompetitionID != competition.ID || qualification.Validate() != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}

	sourceRevision, err := personalSourceRevision(competition, qualification)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	state := TournamentPersonalState{NextAction: personalNextAction(bound.Application.State, bound.Commitment.State), SourceRevision: sourceRevision}
	recordID := series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID)
	relation := qualification.EffectiveRelationForCreator(recordID)
	if relation == nil {
		return state, nil
	}
	if relation.TargetCompetitionID != competition.ID || relation.CreatorUserID != string(binding.CreatorID) {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	state.Qualifier = &contract4competios.PersonalQualifierProjection{
		State:        "qualified",
		Registration: tournamentTarget(contract4competios.TournamentNavigationQualifier, binding),
	}

	roster, err := effectiveCreatorRoster(qualification, recordID, relation.ID)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	if roster == nil {
		state.NextAction = "awaiting-roster"
		return state, nil
	}
	entry, err := rosterEntry(competition, *roster)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	state.EntryRoster = rosterProjection(*roster)
	state.NextAction = "awaiting-bracket"
	position, err := competition.CurrentEntryBracketPosition(entry.ID)
	if err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	if position == nil {
		return state, nil
	}
	if err := p.applyBracketPosition(ctx, binding, competition.ID, position, &state); err != nil {
		return TournamentPersonalState{}, ErrInvalidInteraction
	}
	return state, nil
}

func (p *CompetiosTournamentPersonalState) applyBracketPosition(ctx context.Context, binding TournamentBinding, competitionID competios.CompetitionID, position *competios.EntryBracketPosition, state *TournamentPersonalState) error {
	if p == nil || p.battleNavigation == nil || position == nil || state == nil {
		return ErrInvalidInteraction
	}
	switch position.Kind {
	case competios.EntryBracketPositionBye:
		state.Pairing = &contract4competios.PersonalPairingProjection{State: "bye"}
		state.NextAction = "awaiting-opponent"
	case competios.EntryBracketPositionPairing:
		state.Pairing = &contract4competios.PersonalPairingProjection{State: string(position.Contest.Status)}
		hasBattle := false
		if position.Contest.ExecutionBinding != nil {
			ref, err := p.battleNavigation.IssueTournamentBattleNavigation(ctx, binding, competitionID, position.Contest.ID, position.Contest.ExecutionBinding)
			if err != nil {
				return ErrInvalidInteraction
			}
			state.Pairing.Battle = tournamentTarget(contract4competios.TournamentNavigationBattle, binding)
			state.Pairing.Battle.OpaqueRef = ref
			hasBattle = true
		}
		switch position.Contest.Status {
		case competios.ContestStatusPending:
			state.NextAction = "awaiting-opponent"
		case competios.ContestStatusReady:
			if !hasBattle {
				state.NextAction = "awaiting-battle"
				break
			}
			state.NextAction = "open-pairing"
		case competios.ContestStatusStarted:
			if !hasBattle {
				return ErrInvalidInteraction
			}
			state.NextAction = "open-pairing"
		case competios.ContestStatusAwaitingTiebreak:
			if !hasBattle {
				return ErrInvalidInteraction
			}
			state.NextAction = "awaiting-tiebreak"
		case competios.ContestStatusAwaitingAdjudication:
			state.NextAction = "awaiting-adjudication"
		default:
			return ErrInvalidInteraction
		}
	case competios.EntryBracketPositionEliminated:
		state.Completion = &contract4competios.PersonalCompletionProjection{EditionSlug: binding.EditionSlug, State: "eliminated", History: tournamentTarget(contract4competios.TournamentNavigationHistory, binding)}
		state.NextAction = "open-history"
	case competios.EntryBracketPositionChampion:
		state.Completion = &contract4competios.PersonalCompletionProjection{EditionSlug: binding.EditionSlug, State: "champion", History: tournamentTarget(contract4competios.TournamentNavigationHistory, binding)}
		state.NextAction = "open-history"
	case competios.EntryBracketPositionVoided:
		state.Completion = &contract4competios.PersonalCompletionProjection{EditionSlug: binding.EditionSlug, State: "voided", History: tournamentTarget(contract4competios.TournamentNavigationHistory, binding)}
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
	case series.ApplicationDeclined, series.ApplicationWithdrawn:
		return ""
	case series.ApplicationApproved:
	default:
		return ""
	}
	if commitment == series.CommitmentNone {
		return "awaiting-invitation"
	}
	switch commitment {
	case series.CommitmentInvited:
		return "accept-invitation"
	case series.CommitmentAccepted:
		return "awaiting-confirmation"
	case series.CommitmentConfirmed:
		return "open-qualifier"
	default:
		return ""
	}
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

func personalSourceRevision(competition *competios.Competition, qualification *competios.QualificationState) (string, error) {
	hash := sha256.New()
	_, _ = hash.Write([]byte(strconv.FormatInt(competition.Version, 10)))
	_, _ = hash.Write([]byte{0})
	encoded, err := json.Marshal(qualification)
	if err != nil {
		return "", err
	}
	_, _ = hash.Write(encoded)
	return base64.RawURLEncoding.EncodeToString(hash.Sum(nil)[:9]), nil
}
