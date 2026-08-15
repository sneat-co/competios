package memoryrepo

import (
	"context"
	"sort"

	"github.com/sneat-co/competios/backend/competios"
)

// seriesState holds the Series aggregates and every uniqueness index Series
// conversion must keep. The attachment index keyed by Event is what makes both
// a replay and a rejected reattachment answerable without a race: the durable
// answer exists before any command runs.
type seriesState struct {
	series             map[competios.SeriesSpaceID]competios.EventSeriesRecord
	seriesBySlug       map[string]competios.SeriesSpaceID
	attachmentsByEvent map[competios.EventID]competios.SeriesEditionAttachment
	editionsByPath     map[string]competios.EventID
	seasonKeys         map[seriesScopedKey]competios.EventID
	editionRoutes      map[seriesScopedKey]competios.EventID
	commands           map[eventCommandKey]competios.EventID
}

// seriesScopedKey scopes a season key or an edition route to its own Series.
// Two Series may both hold a `2026` season; one Series may not.
type seriesScopedKey struct {
	spaceID competios.SeriesSpaceID
	value   string
}

func newSeriesState() seriesState {
	return seriesState{
		series:             make(map[competios.SeriesSpaceID]competios.EventSeriesRecord),
		seriesBySlug:       make(map[string]competios.SeriesSpaceID),
		attachmentsByEvent: make(map[competios.EventID]competios.SeriesEditionAttachment),
		editionsByPath:     make(map[string]competios.EventID),
		seasonKeys:         make(map[seriesScopedKey]competios.EventID),
		editionRoutes:      make(map[seriesScopedKey]competios.EventID),
		commands:           make(map[eventCommandKey]competios.EventID),
	}
}

var _ competios.EventSeriesRepository = (*Repository)(nil)

func (r *Repository) CreateSeriesFromEvent(
	_ context.Context,
	creation competios.SeriesCreationFromEvent,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	if err := competios.ValidateSeriesCreationFromEvent(creation); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if series, event, attachment, replayed, err := r.replaySeriesAttachmentLocked(creation.Attachment); replayed || err != nil {
		return series, event, attachment, false, err
	}
	// A Series Space is created once. A second creation naming the same Space
	// is a conflict, never an update of the Series already keyed by it.
	if _, exists := r.series.series[creation.Series.SeriesSpaceID]; exists {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrSeriesAlreadyExists
	}
	if r.slugTakenLocked(creation.Series.Slug) {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrSeriesRouteConflict
	}
	series, event, attachment, err := r.commitAttachmentLocked(creation.Series, creation.Event, creation.EventReceipt,
		creation.SeriesReceipt, creation.Attachment, creation.ExpectedEventVersion)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	return series, event, attachment, true, nil
}

func (r *Repository) AttachEventToSeries(
	_ context.Context,
	addition competios.SeriesEditionAddition,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	if err := competios.ValidateSeriesEditionAddition(addition); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if series, event, attachment, replayed, err := r.replaySeriesAttachmentLocked(addition.Attachment); replayed || err != nil {
		return series, event, attachment, false, err
	}
	stored, exists := r.series.series[addition.Series.SeriesSpaceID]
	if !exists {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrSeriesNotFound
	}
	if stored.Series.Version != addition.ExpectedSeriesVersion {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, competios.ErrSeriesStaleVersion
	}
	// The next Series revision must be the observed one plus exactly this
	// edition: adding a historical Event may not move a single total, and may
	// not smuggle a rename, a visibility change or a rebound scoring policy.
	if err := competios.ValidateSeriesAppendsEditionOnly(stored.Series, addition.Series, addition.Event.ID); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	series, event, attachment, err := r.commitAttachmentLocked(addition.Series, addition.Event, addition.EventReceipt,
		addition.SeriesReceipt, addition.Attachment, addition.ExpectedEventVersion)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, err
	}
	return series, event, attachment, true, nil
}

func (r *Repository) GetEventSeries(_ context.Context, id competios.SeriesSpaceID) (competios.EventSeriesRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loadSeriesLocked(id)
}

func (r *Repository) GetEventSeriesBySlug(_ context.Context, slug string) (competios.EventSeriesRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, exists := r.series.seriesBySlug[slug]
	if !exists {
		return competios.EventSeriesRecord{}, competios.ErrSeriesNotFound
	}
	return r.loadSeriesLocked(id)
}

func (r *Repository) GetEventSeriesAttachment(_ context.Context, id competios.EventID) (competios.SeriesEditionAttachment, error) {
	if err := competios.ValidateEventID(id); err != nil {
		return competios.SeriesEditionAttachment{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.series.attachmentsByEvent[id]
	if !exists {
		return competios.SeriesEditionAttachment{}, competios.ErrSeriesNotFound
	}
	return competios.CloneSeriesEditionAttachment(stored), nil
}

func (r *Repository) GetEventSeriesEditionByPath(_ context.Context, path string) (competios.SeriesEditionAttachment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	eventID, exists := r.series.editionsByPath[path]
	if !exists {
		return competios.SeriesEditionAttachment{}, competios.ErrSeriesNotFound
	}
	stored, attached := r.series.attachmentsByEvent[eventID]
	if !attached || stored.CanonicalPath != path {
		return competios.SeriesEditionAttachment{}, competios.ErrInvalidSeriesRecord
	}
	return competios.CloneSeriesEditionAttachment(stored), nil
}

func (r *Repository) ListEventSeriesEditions(_ context.Context, id competios.SeriesSpaceID) ([]competios.SeriesEditionAttachment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.series.series[id]
	if !exists {
		return nil, competios.ErrSeriesNotFound
	}
	result := make([]competios.SeriesEditionAttachment, 0, len(stored.Series.EditionEventIDs))
	for _, eventID := range stored.Series.EditionEventIDs {
		attachment, attached := r.series.attachmentsByEvent[eventID]
		if !attached || attachment.SeriesSpaceID != id {
			return nil, competios.ErrInvalidSeriesRecord
		}
		result = append(result, competios.CloneSeriesEditionAttachment(attachment))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CanonicalPath < result[j].CanonicalPath })
	return result, nil
}

func (r *Repository) loadSeriesLocked(id competios.SeriesSpaceID) (competios.EventSeriesRecord, error) {
	stored, exists := r.series.series[id]
	if !exists {
		return competios.EventSeriesRecord{}, competios.ErrSeriesNotFound
	}
	if competios.ValidateEventSeriesReceipt(stored.Receipt, stored.Series) != nil {
		return competios.EventSeriesRecord{}, competios.ErrInvalidSeriesRecord
	}
	return competios.CloneEventSeriesRecord(stored)
}

// replaySeriesAttachmentLocked answers an already-attached Event. An identical
// retry of the command that attached it returns the committed outcome; every
// other command naming that Event is refused as final, which is what makes a
// reattachment a durable audited rejection rather than a lost race.
func (r *Repository) replaySeriesAttachmentLocked(
	candidate competios.SeriesEditionAttachment,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, bool, error) {
	stored, exists := r.series.attachmentsByEvent[candidate.EventID]
	if !exists {
		// One durable command ID attaches one Event. Reusing it to attach a
		// second Event is a conflict, not a resumption of the first.
		if committed, reused := r.series.commands[seriesCommandKey(candidate)]; reused && committed != candidate.EventID {
			return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, competios.ErrCommandConflict
		}
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, false, nil
	}
	if stored.Kind != candidate.Kind || stored.CommandID != candidate.CommandID || stored.PayloadHash != candidate.PayloadHash {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, competios.ErrSeriesAssignmentFinal
	}
	series, err := r.loadSeriesLocked(stored.SeriesSpaceID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, err
	}
	event, err := r.loadEventLocked(stored.EventID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, true, err
	}
	return series, event, competios.CloneSeriesEditionAttachment(stored), true, nil
}

// slugTakenLocked answers the one shared /events/ slug namespace. Events and
// Series address different resources, but a reader of /events/spring-open
// beside /events/spring-open/2026 cannot tell which resource owns which, so
// both reservation paths ask this one question rather than each keeping its
// own list of what a slug might collide with.
func (r *Repository) slugTakenLocked(slug string) bool {
	if _, taken := r.events.eventsBySlug[slug]; taken {
		return true
	}
	_, claimed := r.series.seriesBySlug[slug]
	return claimed
}

// commitAttachmentLocked writes the Series revision, the attached Event
// revision and the attachment together with every uniqueness reservation. It
// is the only writer, so the create and add commands cannot disagree about
// which invariants an attachment must satisfy.
func (r *Repository) commitAttachmentLocked(
	series *competios.EventSeries,
	event *competios.Event,
	eventReceipt competios.EventReceipt,
	seriesReceipt competios.EventSeriesReceipt,
	attachment competios.SeriesEditionAttachment,
	expectedEventVersion int64,
) (competios.EventSeriesRecord, competios.EventRecord, competios.SeriesEditionAttachment, error) {
	current, exists := r.events.events[event.ID]
	if !exists {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, competios.ErrEventNotFound
	}
	if current.Event.Version != expectedEventVersion {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, competios.ErrEventStaleVersion
	}
	// The attachment is the only change the Event may carry. Anything else
	// riding along — a rename, a reclassification, a membership edit — is
	// detected here rather than silently committed.
	if err := competios.ValidateEventSeriesAttachmentAppliesOnce(current.Event, event); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	if err := r.reserveEditionRoutesLocked(attachment); err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	storedEvent, err := storableEventRecord(competios.EventRecord{Event: event, Receipt: eventReceipt})
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	storedSeries, err := competios.CloneEventSeriesRecord(competios.EventSeriesRecord{Series: series, Receipt: seriesReceipt})
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	r.events.events[storedEvent.Event.ID] = storedEvent
	r.series.series[storedSeries.Series.SeriesSpaceID] = storedSeries
	r.series.seriesBySlug[storedSeries.Series.Slug] = storedSeries.Series.SeriesSpaceID
	r.series.attachmentsByEvent[attachment.EventID] = competios.CloneSeriesEditionAttachment(attachment)
	r.series.editionsByPath[attachment.CanonicalPath] = attachment.EventID
	r.series.editionRoutes[editionRouteKey(attachment)] = attachment.EventID
	r.series.commands[seriesCommandKey(attachment)] = attachment.EventID
	if key := attachment.SeasonKey(); key != "" {
		r.series.seasonKeys[seriesScopedKey{spaceID: attachment.SeriesSpaceID, value: key}] = attachment.EventID
	}
	loadedSeries, err := r.loadSeriesLocked(storedSeries.Series.SeriesSpaceID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	loadedEvent, err := r.loadEventLocked(storedEvent.Event.ID)
	if err != nil {
		return competios.EventSeriesRecord{}, competios.EventRecord{}, competios.SeriesEditionAttachment{}, err
	}
	return loadedSeries, loadedEvent, competios.CloneSeriesEditionAttachment(attachment), nil
}

// reserveEditionRoutesLocked refuses a season key or an edition route already
// taken inside the same Series, and a canonical path already owned anywhere.
func (r *Repository) reserveEditionRoutesLocked(attachment competios.SeriesEditionAttachment) error {
	if _, taken := r.series.editionsByPath[attachment.CanonicalPath]; taken {
		return competios.ErrSeriesRouteConflict
	}
	if _, taken := r.series.editionRoutes[editionRouteKey(attachment)]; taken {
		return competios.ErrSeriesRouteConflict
	}
	if key := attachment.SeasonKey(); key != "" {
		if _, taken := r.series.seasonKeys[seriesScopedKey{spaceID: attachment.SeriesSpaceID, value: key}]; taken {
			return competios.ErrSeriesRouteConflict
		}
	}
	return nil
}

func editionRouteKey(attachment competios.SeriesEditionAttachment) seriesScopedKey {
	return seriesScopedKey{spaceID: attachment.SeriesSpaceID, value: attachment.RouteKey()}
}

func seriesCommandKey(attachment competios.SeriesEditionAttachment) eventCommandKey {
	return eventCommandKey{kind: attachment.Kind, commandID: attachment.CommandID}
}
