package seriesmemory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

type EditionRepository struct {
	mu           sync.RWMutex
	editions     map[string]series.Edition
	slugs        map[string]series.EditionSummary
	slugIDs      map[string]series.EditionID
	targets      map[competios.CompetitionID]series.CompetitionSeriesReference
	competitions map[competios.CompetitionID]*competios.Competition
	receipts     map[competios.CompetitionID]competios.CompetitionCreationReceipt
	clock        func() time.Time
}

func NewEditionRepository(clock func() time.Time) *EditionRepository {
	if clock == nil {
		clock = time.Now
	}
	return &EditionRepository{
		editions:     make(map[string]series.Edition),
		slugs:        make(map[string]series.EditionSummary),
		slugIDs:      make(map[string]series.EditionID),
		targets:      make(map[competios.CompetitionID]series.CompetitionSeriesReference),
		competitions: make(map[competios.CompetitionID]*competios.Competition),
		receipts:     make(map[competios.CompetitionID]competios.CompetitionCreationReceipt),
		clock:        clock,
	}
}

func (r *EditionRepository) EnsureEdition(_ context.Context, candidate series.Edition, _ time.Time) (series.Edition, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !series.ValidEditionAtCommit(candidate, r.clock().UTC()) {
		return series.Edition{}, false, series.ErrInvalidSeries
	}
	key := editionKey(candidate.SpaceID, candidate.ID)
	if stored, exists := r.editions[key]; exists {
		if !r.validEditionClosure(stored) {
			return series.Edition{}, false, series.ErrInvalidSeries
		}
		return cloneEdition(stored), false, nil
	}
	slugKey := editionSlugKey(candidate.SpaceID, candidate.Slug)
	if _, exists := r.slugs[slugKey]; exists {
		if r.slugIDs[slugKey] != candidate.ID {
			return series.Edition{}, false, series.ErrCommandConflict
		}
		return series.Edition{}, false, series.ErrInvalidSeries
	}
	summary, _ := series.EditionSummaryFromEdition(candidate)
	r.editions[key] = cloneEdition(candidate)
	r.slugs[slugKey] = summary
	r.slugIDs[slugKey] = candidate.ID
	return cloneEdition(candidate), true, nil
}

func (r *EditionRepository) EnsureEditionTargetCompetition(
	_ context.Context,
	spaceID series.SpaceID,
	editionID series.EditionID,
	binding series.EditionCompetitionBinding,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (*competios.Competition, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	receipt = competios.CloneCompetitionCreationReceipt(receipt)
	persisted, err := competios.CloneCompetition(competition)
	if err != nil || competition.ID != binding.CompetitionID || competition.ID != receipt.Request.CompetitionID ||
		competition.OwnerSpaceID != competios.SpaceID(spaceID) || competition.OwnerSpaceID != receipt.Request.OwnerSpaceID ||
		!competios.ValidCompetitionGenesisCandidate(competition, receipt) || !competios.ValidCompetitionCreationReceiptAt(receipt, r.clock().UTC()) ||
		!series.ValidEditionCompetitionCreationReceipt(receipt, binding, spaceID) {
		return nil, false, competios.ErrInvalidCompetition
	}
	key := editionKey(spaceID, editionID)
	edition, exists := r.editions[key]
	if !exists {
		return nil, false, series.ErrEditionNotFound
	}
	if !r.validEditionIndex(edition) || !series.ValidEditionBindingAtCommit(spaceID, editionID, binding, r.clock().UTC()) {
		return nil, false, series.ErrInvalidSeries
	}
	existingCompetition, competitionExists := r.competitions[binding.CompetitionID]
	_, receiptExists := r.receipts[binding.CompetitionID]
	reference, targetExists := r.targets[binding.CompetitionID]
	if edition.Target != nil {
		if edition.Target.CompetitionID != binding.CompetitionID {
			return nil, false, series.ErrEditionTargetConflict
		}
		if !r.validEditionTargetClosure(edition) {
			return nil, false, series.ErrInvalidSeries
		}
		if !competios.SameImmutableCompetition(existingCompetition, competition) {
			return nil, false, series.ErrCommandConflict
		}
		clone, err := competios.CloneCompetition(existingCompetition)
		return clone, false, err
	}
	if targetExists {
		if reference.SeriesSpaceID != spaceID || reference.EditionID != editionID {
			return nil, false, series.ErrEditionTargetConflict
		}
		return nil, false, series.ErrInvalidSeries
	}
	if competitionExists || receiptExists {
		if competitionExists && !competios.SameImmutableCompetition(existingCompetition, competition) {
			return nil, false, series.ErrCommandConflict
		}
		return nil, false, series.ErrInvalidSeries
	}
	edition.Target = cloneBinding(&binding)
	r.editions[key] = edition
	// The public summary carries no target, so its index entry stays as it is.
	r.targets[binding.CompetitionID] = series.CompetitionSeriesReference{SeriesSpaceID: spaceID, EditionID: editionID}
	r.receipts[binding.CompetitionID] = receipt
	r.competitions[binding.CompetitionID] = persisted
	result, err := competios.CloneCompetition(persisted)
	return result, true, err
}

func (r *EditionRepository) GetEdition(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (series.Edition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	edition, exists := r.editions[editionKey(spaceID, editionID)]
	if !exists {
		return series.Edition{}, series.ErrEditionNotFound
	}
	if !r.validEditionClosure(edition) {
		return series.Edition{}, series.ErrInvalidSeries
	}
	return cloneEdition(edition), nil
}

func (r *EditionRepository) GetEditionBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, summary, err := r.editionBySlug(spaceID, slug)
	return summary, err
}

// ResolveEditionIDBySlug is the protected identity join behind the public
// summary lookup. It deliberately validates the same slug/index/aggregate
// closure before returning an internal ID.
func (r *EditionRepository) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	edition, _, err := r.editionBySlug(spaceID, slug)
	return edition.ID, err
}

// editionBySlug is the one read of the slug index. It fails closed when the
// indexed summary, the Edition aggregate and its target disagree.
func (r *EditionRepository) editionBySlug(spaceID series.SpaceID, slug string) (series.Edition, series.EditionSummary, error) {
	if slug == "" || !series.ValidEditionSummaryPageRequest(spaceID, slug, 1) {
		return series.Edition{}, series.EditionSummary{}, series.ErrInvalidSeries
	}
	key := editionSlugKey(spaceID, slug)
	summary, exists := r.slugs[key]
	if !exists {
		return series.Edition{}, series.EditionSummary{}, series.ErrEditionNotFound
	}
	edition := r.editions[editionKey(spaceID, r.slugIDs[key])]
	if edition.SpaceID != spaceID || edition.Slug != slug || !r.validEditionClosure(edition) {
		return series.Edition{}, series.EditionSummary{}, series.ErrInvalidSeries
	}
	return edition, summary, nil
}

func (r *EditionRepository) ListEditionSummaries(_ context.Context, spaceID series.SpaceID, pageToken string, limit int) (series.EditionSummaryPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !series.ValidEditionSummaryPageRequest(spaceID, pageToken, limit) {
		return series.EditionSummaryPage{}, series.ErrInvalidSeries
	}
	prefix := string(spaceID) + "\x00"
	summaries := make([]series.EditionSummary, 0)
	for key := range r.slugs {
		slug, listed := strings.CutPrefix(key, prefix)
		if !listed {
			continue
		}
		_, summary, err := r.editionBySlug(spaceID, slug)
		if err != nil {
			return series.EditionSummaryPage{}, series.ErrInvalidSeries
		}
		if summary.Slug > pageToken {
			summaries = append(summaries, summary)
		}
	}
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].Slug < summaries[j].Slug })
	page := series.EditionSummaryPage{Editions: summaries}
	if len(page.Editions) > limit {
		page.Editions = page.Editions[:limit]
		page.NextPageToken = page.Editions[len(page.Editions)-1].Slug
	}
	return page, nil
}

func (r *EditionRepository) GetCompetitionSeriesReference(_ context.Context, competitionID competios.CompetitionID) (series.CompetitionSeriesReference, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	reference, exists := r.targets[competitionID]
	if !exists {
		return series.CompetitionSeriesReference{}, series.ErrEditionNotFound
	}
	edition := r.editions[editionKey(reference.SeriesSpaceID, reference.EditionID)]
	if edition.Target == nil || edition.Target.CompetitionID != competitionID || !r.validEditionClosure(edition) {
		return series.CompetitionSeriesReference{}, series.ErrInvalidSeries
	}
	return reference, nil
}

func (r *EditionRepository) validEditionClosure(edition series.Edition) bool {
	return r.validEditionIndex(edition) && r.validEditionTargetClosure(edition)
}

// validEditionIndex requires a valid Edition whose slug entry names exactly it.
func (r *EditionRepository) validEditionIndex(edition series.Edition) bool {
	key := editionSlugKey(edition.SpaceID, edition.Slug)
	summary, exists := r.slugs[key]
	return series.ValidatePersistedEdition(edition) == nil && exists && r.slugIDs[key] == edition.ID && series.EditionSummaryMatchesEdition(summary, edition)
}

func (r *EditionRepository) validEditionTargetClosure(edition series.Edition) bool {
	if edition.Target == nil {
		for _, reference := range r.targets {
			if reference.SeriesSpaceID == edition.SpaceID && reference.EditionID == edition.ID {
				return false
			}
		}
		return true
	}
	competitionID := edition.Target.CompetitionID
	reference, targetExists := r.targets[competitionID]
	competition, competitionExists := r.competitions[competitionID]
	receipt, receiptExists := r.receipts[competitionID]
	return targetExists && reference.SeriesSpaceID == edition.SpaceID && reference.EditionID == edition.ID &&
		competitionExists && competition != nil && competition.ID == competitionID &&
		competition.OwnerSpaceID == competios.SpaceID(edition.SpaceID) && competition.Validate() == nil &&
		receiptExists && competios.ValidLoadedCompetitionCreation(competition, receipt) && series.ValidEditionCompetitionCreationReceipt(receipt, *edition.Target, edition.SpaceID)
}

func editionKey(spaceID series.SpaceID, editionID series.EditionID) string {
	return string(spaceID) + "\x00" + string(editionID)
}

func editionSlugKey(spaceID series.SpaceID, slug string) string {
	return string(spaceID) + "\x00" + slug
}

func cloneEdition(value series.Edition) series.Edition {
	value.Target = cloneBinding(value.Target)
	return value
}

func cloneBinding(value *series.EditionCompetitionBinding) *series.EditionCompetitionBinding {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

var _ series.EditionRepository = (*EditionRepository)(nil)
var _ series.EditionSlugIdentityRepository = (*EditionRepository)(nil)
var _ series.EditionTargetCompetitionRepository = (*EditionRepository)(nil)
