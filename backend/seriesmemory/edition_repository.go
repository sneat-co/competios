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
		summary, summaryExists := r.slugs[editionSlugKey(stored.SpaceID, stored.Slug)]
		if series.ValidatePersistedEdition(stored) != nil || !summaryExists || r.slugIDs[editionSlugKey(stored.SpaceID, stored.Slug)] != stored.ID || !series.EditionSummaryMatchesEdition(summary, stored) ||
			!r.validEditionTargetClosure(stored) {
			return series.Edition{}, false, series.ErrInvalidSeries
		}
		return cloneEdition(stored), false, nil
	}
	if _, exists := r.slugs[editionSlugKey(candidate.SpaceID, candidate.Slug)]; exists {
		if r.slugIDs[editionSlugKey(candidate.SpaceID, candidate.Slug)] != candidate.ID {
			return series.Edition{}, false, series.ErrCommandConflict
		}
		return series.Edition{}, false, series.ErrInvalidSeries
	}
	summary, _ := series.EditionSummaryFromEdition(candidate)
	r.editions[key] = cloneEdition(candidate)
	r.slugs[editionSlugKey(candidate.SpaceID, candidate.Slug)] = summary
	r.slugIDs[editionSlugKey(candidate.SpaceID, candidate.Slug)] = candidate.ID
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
	if competition == nil || competition.ID != binding.CompetitionID || competition.ID != receipt.Request.CompetitionID ||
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
	if series.ValidatePersistedEdition(edition) != nil || !series.ValidEditionBindingAtCommit(spaceID, editionID, binding, r.clock().UTC()) {
		return nil, false, series.ErrInvalidSeries
	}
	summaryKey := editionSlugKey(spaceID, edition.Slug)
	summary, summaryExists := r.slugs[summaryKey]
	if !summaryExists || r.slugIDs[summaryKey] != edition.ID || !series.EditionSummaryMatchesEdition(summary, edition) {
		return nil, false, series.ErrInvalidSeries
	}
	existingCompetition, competitionExists := r.competitions[binding.CompetitionID]
	existingReceipt, receiptExists := r.receipts[binding.CompetitionID]
	reference, targetExists := r.targets[binding.CompetitionID]
	if edition.Target != nil {
		if edition.Target.CompetitionID != binding.CompetitionID {
			return nil, false, series.ErrEditionTargetConflict
		}
		if !targetExists || reference.SeriesSpaceID != spaceID || reference.EditionID != editionID ||
			!competitionExists || existingCompetition == nil || existingCompetition.OwnerSpaceID != competios.SpaceID(spaceID) ||
			!receiptExists || !competios.ValidLoadedCompetitionCreation(existingCompetition, existingReceipt) || !series.ValidEditionCompetitionCreationReceipt(existingReceipt, *edition.Target, spaceID) {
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
	persistedClone, err := competios.CloneCompetition(competition)
	if err != nil {
		return nil, false, err
	}
	result, err := competios.CloneCompetition(competition)
	if err != nil {
		return nil, false, err
	}
	edition.Target = cloneBinding(&binding)
	r.editions[key] = edition
	boundSummary, _ := series.EditionSummaryFromEdition(edition)
	r.slugs[summaryKey] = boundSummary
	r.slugIDs[summaryKey] = edition.ID
	r.targets[binding.CompetitionID] = series.CompetitionSeriesReference{SeriesSpaceID: spaceID, EditionID: editionID}
	r.receipts[binding.CompetitionID] = competios.CloneCompetitionCreationReceipt(receipt)
	r.competitions[binding.CompetitionID] = persistedClone
	return result, true, nil
}

func (r *EditionRepository) GetEdition(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (series.Edition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	edition, exists := r.editions[editionKey(spaceID, editionID)]
	if !exists {
		return series.Edition{}, series.ErrEditionNotFound
	}
	if series.ValidatePersistedEdition(edition) != nil {
		return series.Edition{}, series.ErrInvalidSeries
	}
	summary, exists := r.slugs[editionSlugKey(spaceID, edition.Slug)]
	if !exists || r.slugIDs[editionSlugKey(spaceID, edition.Slug)] != edition.ID || !series.EditionSummaryMatchesEdition(summary, edition) || !r.validEditionTargetClosure(edition) {
		return series.Edition{}, series.ErrInvalidSeries
	}
	return cloneEdition(edition), nil
}

func (r *EditionRepository) GetEditionBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if slug == "" || !series.ValidEditionSummaryPageRequest(spaceID, slug, 1) {
		return series.EditionSummary{}, series.ErrInvalidSeries
	}
	summary, exists := r.slugs[editionSlugKey(spaceID, slug)]
	if !exists {
		return series.EditionSummary{}, series.ErrEditionNotFound
	}
	editionID, indexValid := r.slugIDs[editionSlugKey(spaceID, slug)]
	edition, exists := r.editions[editionKey(spaceID, editionID)]
	if !indexValid || edition.Slug != slug || !exists || !series.EditionSummaryMatchesEdition(summary, edition) || !r.validEditionTargetClosure(edition) {
		return series.EditionSummary{}, series.ErrInvalidSeries
	}
	return summary, nil
}

// ResolveEditionIDBySlug is the protected identity join behind the public
// summary lookup. It deliberately validates the same slug/index/aggregate
// closure before returning an internal ID.
func (r *EditionRepository) ResolveEditionIDBySlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if slug == "" || !series.ValidEditionSummaryPageRequest(spaceID, slug, 1) {
		return "", series.ErrInvalidSeries
	}
	key := editionSlugKey(spaceID, slug)
	editionID, indexed := r.slugIDs[key]
	edition, exists := r.editions[editionKey(spaceID, editionID)]
	summary, summaryExists := r.slugs[key]
	if !indexed || !exists || !summaryExists {
		return "", series.ErrEditionNotFound
	}
	if edition.SpaceID != spaceID || edition.ID != editionID || edition.Slug != slug ||
		!series.EditionSummaryMatchesEdition(summary, edition) || !r.validEditionTargetClosure(edition) {
		return "", series.ErrInvalidSeries
	}
	return editionID, nil
}

func (r *EditionRepository) ListEditionSummaries(_ context.Context, spaceID series.SpaceID, pageToken string, limit int) (series.EditionSummaryPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !series.ValidEditionSummaryPageRequest(spaceID, pageToken, limit) {
		return series.EditionSummaryPage{}, series.ErrInvalidSeries
	}
	prefix := string(spaceID) + "\x00"
	summaries := make([]series.EditionSummary, 0)
	for key, summary := range r.slugs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		editionID, indexValid := r.slugIDs[key]
		edition, exists := r.editions[editionKey(spaceID, editionID)]
		if !indexValid || edition.Slug != strings.TrimPrefix(key, prefix) || !exists || !series.EditionSummaryMatchesEdition(summary, edition) || !r.validEditionTargetClosure(edition) {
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
	edition, editionExists := r.editions[editionKey(reference.SeriesSpaceID, reference.EditionID)]
	competition, competitionExists := r.competitions[competitionID]
	receipt, receiptExists := r.receipts[competitionID]
	if !editionExists || series.ValidatePersistedEdition(edition) != nil || edition.Target == nil || edition.Target.CompetitionID != competitionID ||
		!competitionExists || competition == nil || competition.OwnerSpaceID != competios.SpaceID(reference.SeriesSpaceID) || !competios.ValidLoadedCompetitionCreation(competition, receipt) ||
		!receiptExists || !series.ValidEditionCompetitionCreationReceipt(receipt, *edition.Target, reference.SeriesSpaceID) {
		return series.CompetitionSeriesReference{}, series.ErrInvalidSeries
	}
	summary, summaryExists := r.slugs[editionSlugKey(reference.SeriesSpaceID, edition.Slug)]
	if !summaryExists || r.slugIDs[editionSlugKey(reference.SeriesSpaceID, edition.Slug)] != edition.ID || !series.EditionSummaryMatchesEdition(summary, edition) {
		return series.CompetitionSeriesReference{}, series.ErrInvalidSeries
	}
	return reference, nil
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
