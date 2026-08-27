package seriesinteraction

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ResolvedTournamentBattleTarget is an internal, typed handoff to the
// Competios web adapter. The opaque client reference is not authority and never
// becomes a URL or a caller-selected battle identifier.
type ResolvedTournamentBattleTarget struct {
	AdapterID string
	BattleID  string
}

type TournamentBattleNavigationIssuer interface {
	IssueTournamentBattleNavigation(context.Context, TournamentBinding, competios.CompetitionID, competios.ContestID, *competios.ExecutionBinding) (string, error)
}

type tournamentBattleNavigationResolver interface {
	TournamentBattleNavigationIssuer
	ResolveTournamentBattleNavigation(context.Context, TournamentBinding, contract4competios.TournamentNavigationTarget) (ResolvedTournamentBattleTarget, error)
}

// CompetiosTournamentBattleNavigation deterministically authenticates an
// opaque nav1 reference, then re-resolves the exact Edition target and current
// validated Competition. No lookup table can drift and no raw ID crosses the
// projection boundary.
type CompetiosTournamentBattleNavigation struct {
	key            []byte
	editions       series.EditionSlugIdentityRepository
	competitions   competios.Repository
	qualifications competios.QualificationRepository
}

func NewCompetiosTournamentBattleNavigation(key []byte, editions series.EditionSlugIdentityRepository, competitions competios.Repository, qualifications competios.QualificationRepository) (*CompetiosTournamentBattleNavigation, error) {
	if len(key) != 32 || editions == nil || competitions == nil || qualifications == nil {
		return nil, ErrInvalidInteraction
	}
	return &CompetiosTournamentBattleNavigation{key: append([]byte(nil), key...), editions: editions, competitions: competitions, qualifications: qualifications}, nil
}

func (n *CompetiosTournamentBattleNavigation) IssueTournamentBattleNavigation(ctx context.Context, binding TournamentBinding, competitionID competios.CompetitionID, contestID competios.ContestID, execution *competios.ExecutionBinding) (string, error) {
	if n == nil || execution == nil || execution.Receipt.AdapterID == "" || execution.Receipt.ProviderInstanceID == "" {
		return "", ErrInvalidInteraction
	}
	competition, err := n.resolveCompetition(ctx, binding, competitionID)
	if err != nil {
		return "", ErrInvalidInteraction
	}
	position, err := n.currentCreatorPairing(ctx, binding, competition)
	if err != nil || position.Contest.ID != contestID || position.Contest.ExecutionBinding == nil || position.Contest.ExecutionBinding.Receipt.AdapterID != execution.Receipt.AdapterID || position.Contest.ExecutionBinding.Receipt.ProviderInstanceID != execution.Receipt.ProviderInstanceID {
		return "", ErrInvalidInteraction
	}
	return n.reference(binding, competition.ID, position.Contest.ID, *position.Contest.ExecutionBinding), nil
}

func (n *CompetiosTournamentBattleNavigation) ResolveTournamentBattleNavigation(ctx context.Context, binding TournamentBinding, target contract4competios.TournamentNavigationTarget) (ResolvedTournamentBattleTarget, error) {
	if n == nil || target.Kind != contract4competios.TournamentNavigationBattle || target.SeriesSlug != binding.SeriesSlug || target.EditionSlug != binding.EditionSlug || !validOpaqueRef(target.OpaqueRef, "nav1") {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	competition, err := n.resolveCompetition(ctx, binding, "")
	if err != nil {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	position, err := n.currentCreatorPairing(ctx, binding, competition)
	if err != nil || position.Contest.ExecutionBinding == nil {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	expected := n.reference(binding, competition.ID, position.Contest.ID, *position.Contest.ExecutionBinding)
	if hmac.Equal([]byte(target.OpaqueRef), []byte(expected)) {
		return ResolvedTournamentBattleTarget{AdapterID: string(position.Contest.ExecutionBinding.Receipt.AdapterID), BattleID: string(position.Contest.ExecutionBinding.Receipt.ProviderInstanceID)}, nil
	}
	return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
}

func (n *CompetiosTournamentBattleNavigation) resolveCompetition(ctx context.Context, binding TournamentBinding, requestedID competios.CompetitionID) (*competios.Competition, error) {
	edition, err := n.editions.GetEdition(ctx, binding.SpaceID, binding.EditionID)
	if err != nil || edition.SpaceID != binding.SpaceID || edition.ID != binding.EditionID || edition.Slug != binding.EditionSlug || edition.Target == nil || series.ValidatePersistedEdition(edition) != nil || (requestedID != "" && edition.Target.CompetitionID != requestedID) {
		return nil, ErrInvalidInteraction
	}
	competition, err := n.competitions.Get(ctx, edition.Target.CompetitionID)
	if err != nil || competition == nil || competition.Validate() != nil || competition.ID != edition.Target.CompetitionID || competition.OwnerSpaceID != competios.SpaceID(binding.SpaceID) {
		return nil, ErrInvalidInteraction
	}
	return competition, nil
}

func (n *CompetiosTournamentBattleNavigation) currentCreatorPairing(ctx context.Context, binding TournamentBinding, competition *competios.Competition) (*competios.EntryBracketPosition, error) {
	if n == nil || n.qualifications == nil || competition == nil {
		return nil, ErrInvalidInteraction
	}
	qualification, err := n.qualifications.GetQualificationState(ctx, competition.ID)
	if err != nil || qualification == nil || qualification.TargetCompetitionID != competition.ID || qualification.Validate() != nil {
		return nil, ErrInvalidInteraction
	}
	recordID := series.CreatorProgrammeRecordID(binding.SpaceID, binding.CreatorID)
	relation := qualification.EffectiveRelationForCreator(recordID)
	if relation == nil || relation.TargetCompetitionID != competition.ID || relation.CreatorUserID != string(binding.CreatorID) {
		return nil, ErrInvalidInteraction
	}
	roster, err := effectiveCreatorRoster(qualification, recordID, relation.ID)
	if err != nil || roster == nil {
		return nil, ErrInvalidInteraction
	}
	entry, err := rosterEntry(competition, *roster)
	if err != nil {
		return nil, ErrInvalidInteraction
	}
	position, err := competition.CurrentEntryBracketPosition(entry.ID)
	if err != nil || position == nil || position.Kind != competios.EntryBracketPositionPairing {
		return nil, ErrInvalidInteraction
	}
	return position, nil
}

func (n *CompetiosTournamentBattleNavigation) reference(binding TournamentBinding, competitionID competios.CompetitionID, contestID competios.ContestID, execution competios.ExecutionBinding) string {
	mac := hmac.New(sha256.New, n.key)
	for _, value := range []string{string(binding.Principal), string(binding.SpaceID), string(binding.CreatorID), string(binding.EditionID), string(competitionID), string(contestID), string(execution.Receipt.AdapterID), string(execution.Receipt.ProviderInstanceID)} {
		_, _ = mac.Write([]byte(value))
		_, _ = mac.Write([]byte{0})
	}
	return "nav1." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

var _ tournamentBattleNavigationResolver = (*CompetiosTournamentBattleNavigation)(nil)
