// Package seriesmemory supplies the transactional in-memory Series repository
// used by domain tests and host integration fixtures.
package seriesmemory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/series"
)

type Repository struct {
	mu                sync.RWMutex
	series            map[series.SpaceID]*series.Series
	slugs             map[string]series.SpaceID
	catalogue         []series.SpaceID
	catalogueOrdinals map[series.SpaceID]int
	bootstrapReceipts map[series.SpaceID]series.SeriesCatalogueBootstrapReceipt
	bootstrapGenesis  map[series.SpaceID]*series.Series
	clock             func() time.Time
}

func NewRepository() *Repository {
	return NewRepositoryWithClock(time.Now)
}

func NewRepositoryWithClock(clock func() time.Time) *Repository {
	if clock == nil {
		clock = time.Now
	}
	return &Repository{series: make(map[series.SpaceID]*series.Series), slugs: make(map[string]series.SpaceID), catalogueOrdinals: make(map[series.SpaceID]int), bootstrapReceipts: make(map[series.SpaceID]series.SeriesCatalogueBootstrapReceipt), bootstrapGenesis: make(map[series.SpaceID]*series.Series), clock: clock}
}

func (r *Repository) EnsureSeriesCatalogueBootstrap(_ context.Context, value *series.Series, receipt series.SeriesCatalogueBootstrapReceipt) (*series.Series, bool, error) {
	if err := validate(value); err != nil {
		return nil, false, err
	}
	candidate, err := series.Clone(value)
	if err != nil {
		return nil, false, err
	}
	genesis, err := series.Clone(candidate)
	if err != nil {
		return nil, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !series.ValidSeriesCatalogueBootstrapCandidateAt(value, receipt, r.clock().UTC()) {
		return nil, false, series.ErrInvalidSeries
	}
	if existing, exists := r.series[value.SpaceID]; exists {
		storedReceipt, receiptExists := r.bootstrapReceipts[value.SpaceID]
		genesis, genesisExists := r.bootstrapGenesis[value.SpaceID]
		if !receiptExists || !genesisExists || !series.ValidSeriesCatalogueBootstrapCandidateAt(genesis, storedReceipt, storedReceipt.Authority.ReservedAt) ||
			existing.Commands[series.CommandID(storedReceipt.Provenance.StageCommandID)] != genesis.Commands[series.CommandID(storedReceipt.Provenance.StageCommandID)] {
			return nil, false, series.ErrInvalidSeries
		}
		if !series.SameSeriesCatalogueBootstrapCandidate(existing, value) {
			return nil, false, series.ErrCommandConflict
		}
		if storedReceipt.Provenance.StageCommandID == receipt.Provenance.StageCommandID &&
			!series.SameSeriesCatalogueBootstrapReceipt(storedReceipt, receipt) {
			return nil, false, series.ErrCommandConflict
		}
		clone, err := series.Clone(existing)
		return clone, false, err
	}
	if existing, exists := r.slugs[value.Slug]; exists && existing != value.SpaceID {
		return nil, false, series.ErrSeriesSlugTaken
	}
	r.series[value.SpaceID] = candidate
	r.slugs[value.Slug] = value.SpaceID
	r.catalogueOrdinals[value.SpaceID] = len(r.catalogue)
	r.catalogue = append(r.catalogue, value.SpaceID)
	r.bootstrapReceipts[value.SpaceID] = receipt
	r.bootstrapGenesis[value.SpaceID] = genesis
	clone, err := series.Clone(candidate)
	return clone, true, err
}

func (r *Repository) Create(_ context.Context, value *series.Series) error {
	if err := validate(value); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.series[value.SpaceID]; exists {
		return series.ErrSeriesAlreadyExists
	}
	if existing, exists := r.slugs[value.Slug]; exists && existing != value.SpaceID {
		return series.ErrSeriesSlugTaken
	}
	clone, err := series.Clone(value)
	if err != nil {
		return err
	}
	r.series[value.SpaceID] = clone
	r.slugs[value.Slug] = value.SpaceID
	r.catalogueOrdinals[value.SpaceID] = len(r.catalogue)
	r.catalogue = append(r.catalogue, value.SpaceID)
	return nil
}

func (r *Repository) GetBySlug(_ context.Context, slug string) (*series.Series, error) {
	if slug == "" {
		return nil, series.ErrInvalidSeries
	}
	r.mu.RLock()
	id, exists := r.slugs[slug]
	value := r.series[id]
	r.mu.RUnlock()
	if !exists || value == nil {
		return nil, series.ErrSeriesNotFound
	}
	return series.Clone(value)
}

func (r *Repository) Get(_ context.Context, id series.SpaceID) (*series.Series, error) {
	if id == "" {
		return nil, series.ErrInvalidSeries
	}
	r.mu.RLock()
	value, exists := r.series[id]
	r.mu.RUnlock()
	if !exists {
		return nil, series.ErrSeriesNotFound
	}
	return series.Clone(value)
}

func (r *Repository) List(_ context.Context) ([]*series.Series, error) {
	r.mu.RLock()
	ids := make([]string, 0, len(r.series))
	for id := range r.series {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	values := make([]*series.Series, 0, len(ids))
	for _, id := range ids {
		clone, err := series.Clone(r.series[series.SpaceID(id)])
		if err != nil {
			r.mu.RUnlock()
			return nil, err
		}
		values = append(values, clone)
	}
	r.mu.RUnlock()
	return values, nil
}

func (r *Repository) ListSeriesCataloguePage(_ context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	if limit < 1 || limit > series.MaxSeriesCataloguePageEntries {
		return series.SeriesCataloguePage{}, series.ErrInvalidCommand
	}
	offset, err := series.SeriesCatalogueCursorOffset(cursor)
	if err != nil {
		return series.SeriesCataloguePage{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if offset > len(r.catalogue) {
		return series.SeriesCataloguePage{}, series.ErrInvalidCommand
	}
	end := min(offset+limit, len(r.catalogue))
	page := series.SeriesCataloguePage{Entries: make([]series.SeriesCatalogueEntry, 0, end-offset)}
	for index, id := range r.catalogue[offset:end] {
		if ordinal, exists := r.catalogueOrdinals[id]; !exists || ordinal != offset+index {
			return series.SeriesCataloguePage{}, series.ErrInvalidSeries
		}
		entry, err := series.CatalogueEntry(r.series[id])
		if err != nil {
			return series.SeriesCataloguePage{}, err
		}
		page.Entries = append(page.Entries, entry)
	}
	if end < len(r.catalogue) {
		page.NextCursor, err = series.NewSeriesCatalogueCursor(end)
		if err != nil {
			return series.SeriesCataloguePage{}, err
		}
	}
	return page, nil
}

func (r *Repository) ScanPrivateDataRedactionDue(ctx context.Context, before time.Time, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionScan, error) {
	return series.ScanPrivateDataRedactionDueFromSource(ctx, r, before, cursor, limit)
}

func (r *Repository) Update(_ context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	if id == "" || update == nil {
		return nil, series.ErrInvalidCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.series[id]
	if !exists {
		return nil, series.ErrSeriesNotFound
	}
	candidate, err := series.Clone(stored)
	if err != nil {
		return nil, err
	}
	if err := update(candidate); err != nil {
		return nil, err
	}
	if candidate.SpaceID != id {
		return nil, series.ErrInvalidSeries
	}
	if candidate.Slug != stored.Slug {
		return nil, series.ErrInvalidSeries
	}
	if err := validate(candidate); err != nil {
		return nil, err
	}
	r.series[id] = candidate
	return series.Clone(candidate)
}

func validate(value *series.Series) error {
	return series.ValidatePersistedSeries(value)
}

var _ series.Repository = (*Repository)(nil)
