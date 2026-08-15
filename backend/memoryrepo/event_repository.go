package memoryrepo

import (
	"context"
	"sort"

	"github.com/sneat-co/competios/backend/competios"
)

// eventState holds the Event/Tournament aggregates and every mapping index the
// repository must keep consistent. The command index is what makes a replay
// converge instead of creating a second Event; the reverse Competition index is
// what makes an adopted Competition impossible to wrap twice.
type eventState struct {
	events                   map[competios.EventID]competios.EventRecord
	eventsBySlug             map[string]competios.EventID
	tournaments              map[competios.TournamentID]competios.TournamentRecord
	tournamentsByCompetition map[competios.CompetitionID]competios.TournamentID
	tournamentSlugs          map[eventSlugKey]competios.TournamentID
	commands                 map[eventCommandKey]eventCommandOutcome
	legacyWrappers           map[competios.CompetitionID]competios.LegacyCompetitionWrapperReceipt
}

type eventSlugKey struct {
	eventID competios.EventID
	slug    string
}

// eventCommandKey namespaces a durable command ID by the command shape it
// completed. A replay that reuses an ID for a different shape is a conflict,
// not a resumption.
type eventCommandKey struct {
	kind      competios.EventCommandKind
	commandID string
}

type eventCommandOutcome struct {
	payloadHash  string
	eventID      competios.EventID
	tournamentID competios.TournamentID
}

func newEventState() eventState {
	return eventState{
		events:                   make(map[competios.EventID]competios.EventRecord),
		eventsBySlug:             make(map[string]competios.EventID),
		tournaments:              make(map[competios.TournamentID]competios.TournamentRecord),
		tournamentsByCompetition: make(map[competios.CompetitionID]competios.TournamentID),
		tournamentSlugs:          make(map[eventSlugKey]competios.TournamentID),
		commands:                 make(map[eventCommandKey]eventCommandOutcome),
		legacyWrappers:           make(map[competios.CompetitionID]competios.LegacyCompetitionWrapperReceipt),
	}
}

var _ competios.EventRepository = (*Repository)(nil)

func (r *Repository) CreateEvent(
	_ context.Context,
	creation competios.EventCreation,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	if err := competios.ValidateEventCreation(creation); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	candidate, err := competitionGenesisCandidate(competition, receipt, creation.PrimaryTournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := eventCommandKey{kind: competios.EventCommandCreateEvent, commandID: creation.EventReceipt.CommandID}
	if replayed, found, replayErr := r.replayEventCommand(key, creation.EventReceipt.PayloadHash); found || replayErr != nil {
		if replayErr != nil {
			return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, replayErr
		}
		stored, storedErr := r.loadCompetitionLocked(replayed.Tournament.Tournament.CompetitionID)
		return replayed.Event, replayed.Tournament, stored, false, storedErr
	}
	if err = r.reserveEventLocked(creation.Event); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	if err = r.reserveTournamentLocked(creation.PrimaryTournament); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	stored, _, err := r.ensureCompetitionCreationLocked(candidate, receipt)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	event, tournament, err := r.commitEventLocked(key, creation.EventReceipt.PayloadHash,
		competios.EventRecord{Event: creation.Event, Receipt: creation.EventReceipt},
		competios.TournamentRecord{Tournament: creation.PrimaryTournament, Receipt: creation.TournamentReceipt})
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	return event, tournament, stored, true, nil
}

func (r *Repository) AddTournament(
	_ context.Context,
	addition competios.TournamentAddition,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	if err := competios.ValidateTournamentAddition(addition); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	candidate, err := competitionGenesisCandidate(competition, receipt, addition.Tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := eventCommandKey{kind: competios.EventCommandAddTournament, commandID: addition.EventReceipt.CommandID}
	if replayed, found, replayErr := r.replayEventCommand(key, addition.EventReceipt.PayloadHash); found || replayErr != nil {
		if replayErr != nil {
			return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, replayErr
		}
		stored, storedErr := r.loadCompetitionLocked(replayed.Tournament.Tournament.CompetitionID)
		return replayed.Event, replayed.Tournament, stored, false, storedErr
	}
	current, exists := r.events.events[addition.Event.ID]
	if !exists {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, competios.ErrEventNotFound
	}
	if current.Event.Version != addition.ExpectedEventVersion {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, competios.ErrEventStaleVersion
	}
	// The next Event revision must be the observed one plus exactly this
	// Tournament: an addition may not smuggle a rename or a membership edit.
	if err = eventAppendsOnly(current.Event, addition.Event, addition.Tournament.ID); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	if err = r.reserveTournamentLocked(addition.Tournament); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	stored, _, err := r.ensureCompetitionCreationLocked(candidate, receipt)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	event, tournament, err := r.commitEventLocked(key, addition.EventReceipt.PayloadHash,
		competios.EventRecord{Event: addition.Event, Receipt: addition.EventReceipt},
		competios.TournamentRecord{Tournament: addition.Tournament, Receipt: addition.TournamentReceipt})
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	return event, tournament, stored, true, nil
}

func (r *Repository) PublishEvent(
	_ context.Context,
	publication competios.EventPublication,
) (competios.EventRecord, []competios.TournamentRecord, bool, error) {
	if err := competios.ValidateEventPublication(publication); err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := eventCommandKey{kind: competios.EventCommandPublishEvent, commandID: publication.EventReceipt.CommandID}
	if outcome, found := r.events.commands[key]; found {
		if outcome.payloadHash != publication.EventReceipt.PayloadHash {
			return competios.EventRecord{}, nil, false, competios.ErrCommandConflict
		}
		event, tournaments, err := r.loadEventClosureLocked(outcome.eventID)
		return event, tournaments, false, err
	}
	current, exists := r.events.events[publication.Event.ID]
	if !exists {
		return competios.EventRecord{}, nil, false, competios.ErrEventNotFound
	}
	if current.Event.Version != publication.ExpectedEventVersion {
		return competios.EventRecord{}, nil, false, competios.ErrEventStaleVersion
	}
	// Publication changes lifecycle and visibility only. Comparing against the
	// observed revision with those two fields forced back proves nothing else
	// rode along on the transition.
	if err := eventPublicationPreservesIdentity(current.Event, publication.Event); err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	for _, transition := range publication.Tournaments {
		storedTournament, tournamentExists := r.events.tournaments[transition.Tournament.ID]
		if !tournamentExists {
			return competios.EventRecord{}, nil, false, competios.ErrTournamentNotFound
		}
		if storedTournament.Tournament.Version != transition.ExpectedVersion {
			return competios.EventRecord{}, nil, false, competios.ErrEventStaleVersion
		}
		if err := tournamentPublicationPreservesIdentity(storedTournament.Tournament, transition.Tournament); err != nil {
			return competios.EventRecord{}, nil, false, err
		}
	}
	event, err := storableEventRecord(competios.EventRecord{Event: publication.Event, Receipt: publication.EventReceipt})
	if err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	published := make([]competios.TournamentRecord, 0, len(publication.Tournaments))
	for _, transition := range publication.Tournaments {
		record, storeErr := storableTournamentRecord(competios.TournamentRecord{Tournament: transition.Tournament, Receipt: transition.Receipt})
		if storeErr != nil {
			return competios.EventRecord{}, nil, false, storeErr
		}
		published = append(published, record)
	}
	r.events.events[publication.Event.ID] = event
	for _, record := range published {
		r.events.tournaments[record.Tournament.ID] = record
	}
	r.events.commands[key] = eventCommandOutcome{payloadHash: publication.EventReceipt.PayloadHash, eventID: publication.Event.ID}
	loadedEvent, loadedTournaments, err := r.loadEventClosureLocked(publication.Event.ID)
	return loadedEvent, loadedTournaments, true, err
}

func (r *Repository) EnsureLegacyCompetitionWrapper(
	_ context.Context,
	wrapper competios.LegacyCompetitionWrapper,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
	if err := competios.ValidateLegacyCompetitionWrapper(wrapper); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if stored, exists := r.events.legacyWrappers[wrapper.Competition.ID]; exists {
		if stored.CommandID != wrapper.Receipt.CommandID || stored.PayloadHash != wrapper.Receipt.PayloadHash {
			return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, competios.ErrCommandConflict
		}
		event, tournament, competition, loadErr := r.loadWrapperLocked(stored)
		return event, tournament, competition, competios.CloneLegacyCompetitionWrapperReceipt(stored), false, loadErr
	}
	// Migration adopts an existing Competition; it never writes one. A missing
	// or drifted source is a conflict, not an opportunity to create.
	existing, exists := r.state.competitions[wrapper.Competition.ID]
	if !exists {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, competios.ErrCompetitionNotFound
	}
	if existing.Version != wrapper.Receipt.CompetitionVersion {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, competios.ErrCompetitionStaleVersion
	}
	// One command ID may not wrap two different Competitions, so the command
	// index is consulted before any reservation is taken.
	key := eventCommandKey{kind: competios.EventCommandLegacyWrapper, commandID: wrapper.Receipt.CommandID}
	if _, found := r.events.commands[key]; found {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, competios.ErrCommandConflict
	}
	if err := r.reserveEventLocked(wrapper.Event); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	if err := r.reserveTournamentLocked(wrapper.Tournament); err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	event, tournament, err := r.commitEventLocked(key, wrapper.Receipt.PayloadHash,
		competios.EventRecord{Event: wrapper.Event, Receipt: wrapper.EventReceipt},
		competios.TournamentRecord{Tournament: wrapper.Tournament, Receipt: wrapper.TournamentReceipt})
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	r.events.legacyWrappers[wrapper.Competition.ID] = competios.CloneLegacyCompetitionWrapperReceipt(wrapper.Receipt)
	competition, err := r.loadCompetitionLocked(wrapper.Competition.ID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	return event, tournament, competition, competios.CloneLegacyCompetitionWrapperReceipt(wrapper.Receipt), true, nil
}

func (r *Repository) GetLegacyCompetitionWrapper(
	_ context.Context,
	competitionID competios.CompetitionID,
) (competios.LegacyCompetitionWrapperReceipt, error) {
	if err := competios.ValidateCompetitionID(competitionID); err != nil {
		return competios.LegacyCompetitionWrapperReceipt{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.events.legacyWrappers[competitionID]
	if !exists {
		return competios.LegacyCompetitionWrapperReceipt{}, competios.ErrEventNotFound
	}
	return competios.CloneLegacyCompetitionWrapperReceipt(stored), nil
}

func (r *Repository) GetEvent(_ context.Context, id competios.EventID) (competios.EventRecord, error) {
	if err := competios.ValidateEventID(id); err != nil {
		return competios.EventRecord{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loadEventLocked(id)
}

func (r *Repository) GetEventBySlug(_ context.Context, slug string) (competios.EventRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, exists := r.events.eventsBySlug[slug]
	if !exists {
		return competios.EventRecord{}, competios.ErrEventNotFound
	}
	return r.loadEventLocked(id)
}

func (r *Repository) GetTournament(_ context.Context, id competios.TournamentID) (competios.TournamentRecord, error) {
	if err := competios.ValidateTournamentID(id); err != nil {
		return competios.TournamentRecord{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loadTournamentLocked(id)
}

func (r *Repository) GetTournamentByCompetition(_ context.Context, id competios.CompetitionID) (competios.TournamentRecord, error) {
	if err := competios.ValidateCompetitionID(id); err != nil {
		return competios.TournamentRecord{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	tournamentID, exists := r.events.tournamentsByCompetition[id]
	if !exists {
		return competios.TournamentRecord{}, competios.ErrTournamentNotFound
	}
	return r.loadTournamentLocked(tournamentID)
}

func (r *Repository) ListEventTournaments(_ context.Context, id competios.EventID) ([]competios.TournamentRecord, error) {
	if err := competios.ValidateEventID(id); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	event, exists := r.events.events[id]
	if !exists {
		return nil, competios.ErrEventNotFound
	}
	result := make([]competios.TournamentRecord, 0, len(event.Event.TournamentIDs))
	for _, tournamentID := range event.Event.TournamentIDs {
		record, err := r.loadTournamentLocked(tournamentID)
		if err != nil {
			return nil, err
		}
		if record.Tournament.EventID != id {
			return nil, competios.ErrEventMappingConflict
		}
		result = append(result, record)
	}
	return result, nil
}

func (r *Repository) ListEventsByOwner(_ context.Context, spaceID competios.SpaceID) ([]competios.EventRecord, error) {
	if spaceID == "" {
		return nil, competios.ErrInvalidCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.listEventsLocked(func(event *competios.Event) bool { return event.OwnerSpaceID == spaceID })
}

// ListPublishedEvents is the public projection. A draft Event is absent rather
// than redacted, so an anonymous caller cannot learn that it exists.
func (r *Repository) ListPublishedEvents(_ context.Context) ([]competios.EventRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.listEventsLocked(func(event *competios.Event) bool {
		return event.Lifecycle == competios.EventLifecyclePublished && event.Visibility == competios.VisibilityPublic
	})
}

func (r *Repository) listEventsLocked(include func(*competios.Event) bool) ([]competios.EventRecord, error) {
	result := make([]competios.EventRecord, 0, len(r.events.events))
	for _, stored := range r.events.events {
		if !include(stored.Event) {
			continue
		}
		clone, err := competios.CloneEventRecord(stored)
		if err != nil {
			return nil, err
		}
		result = append(result, clone)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Event.Slug < result[j].Event.Slug })
	return result, nil
}

func (r *Repository) loadEventLocked(id competios.EventID) (competios.EventRecord, error) {
	stored, exists := r.events.events[id]
	if !exists {
		return competios.EventRecord{}, competios.ErrEventNotFound
	}
	if competios.ValidateEventReceipt(stored.Receipt, stored.Event) != nil {
		return competios.EventRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneEventRecord(stored)
}

func (r *Repository) loadTournamentLocked(id competios.TournamentID) (competios.TournamentRecord, error) {
	stored, exists := r.events.tournaments[id]
	if !exists {
		return competios.TournamentRecord{}, competios.ErrTournamentNotFound
	}
	if competios.ValidateTournamentReceipt(stored.Receipt, stored.Tournament) != nil {
		return competios.TournamentRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneTournamentRecord(stored)
}

func (r *Repository) loadEventClosureLocked(id competios.EventID) (competios.EventRecord, []competios.TournamentRecord, error) {
	event, err := r.loadEventLocked(id)
	if err != nil {
		return competios.EventRecord{}, nil, err
	}
	tournaments := make([]competios.TournamentRecord, 0, len(event.Event.TournamentIDs))
	for _, tournamentID := range event.Event.TournamentIDs {
		record, loadErr := r.loadTournamentLocked(tournamentID)
		if loadErr != nil {
			return competios.EventRecord{}, nil, loadErr
		}
		tournaments = append(tournaments, record)
	}
	return event, tournaments, nil
}

func (r *Repository) loadCompetitionLocked(id competios.CompetitionID) (*competios.Competition, error) {
	stored, exists := r.state.competitions[id]
	if !exists {
		return nil, competios.ErrCompetitionNotFound
	}
	return competios.CloneCompetition(stored)
}

func (r *Repository) loadWrapperLocked(receipt competios.LegacyCompetitionWrapperReceipt) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, error) {
	event, err := r.loadEventLocked(receipt.EventID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	tournament, err := r.loadTournamentLocked(receipt.TournamentID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	competition, err := r.loadCompetitionLocked(receipt.CompetitionID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	return event, tournament, competition, nil
}

// replayEventCommand answers whether this exact command already committed. A
// reused ID carrying a different payload is refused instead of resumed.
func (r *Repository) replayEventCommand(key eventCommandKey, payloadHash string) (struct {
	Event      competios.EventRecord
	Tournament competios.TournamentRecord
}, bool, error) {
	var result struct {
		Event      competios.EventRecord
		Tournament competios.TournamentRecord
	}
	outcome, found := r.events.commands[key]
	if !found {
		return result, false, nil
	}
	if outcome.payloadHash != payloadHash {
		return result, false, competios.ErrCommandConflict
	}
	event, err := r.loadEventLocked(outcome.eventID)
	if err != nil {
		return result, false, err
	}
	tournament, err := r.loadTournamentLocked(outcome.tournamentID)
	if err != nil {
		return result, false, err
	}
	result.Event, result.Tournament = event, tournament
	return result, true, nil
}

// reserveEventLocked refuses an Event whose identity or public slug is already
// taken by a different Event.
func (r *Repository) reserveEventLocked(event *competios.Event) error {
	if _, exists := r.events.events[event.ID]; exists {
		return competios.ErrEventMappingConflict
	}
	if _, exists := r.events.eventsBySlug[event.Slug]; exists {
		return competios.ErrEventMappingConflict
	}
	return nil
}

// reserveTournamentLocked refuses a duplicate Tournament identity, a second
// wrapper over an already-mapped Competition, and a slug already used inside
// the same parent Event. The Competition check is what makes the 1:1 mapping
// immutable: a remap has to create a new mapping, and this rejects it.
func (r *Repository) reserveTournamentLocked(tournament *competios.Tournament) error {
	if _, exists := r.events.tournaments[tournament.ID]; exists {
		return competios.ErrEventMappingConflict
	}
	if _, exists := r.events.tournamentsByCompetition[tournament.CompetitionID]; exists {
		return competios.ErrEventMappingConflict
	}
	if _, exists := r.events.tournamentSlugs[eventSlugKey{eventID: tournament.EventID, slug: tournament.Slug}]; exists {
		return competios.ErrEventMappingConflict
	}
	return nil
}

func (r *Repository) commitEventLocked(
	key eventCommandKey,
	payloadHash string,
	event competios.EventRecord,
	tournament competios.TournamentRecord,
) (competios.EventRecord, competios.TournamentRecord, error) {
	storableEvent, err := storableEventRecord(event)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	storableTournament, err := storableTournamentRecord(tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	r.events.events[storableEvent.Event.ID] = storableEvent
	r.events.eventsBySlug[storableEvent.Event.Slug] = storableEvent.Event.ID
	r.events.tournaments[storableTournament.Tournament.ID] = storableTournament
	r.events.tournamentsByCompetition[storableTournament.Tournament.CompetitionID] = storableTournament.Tournament.ID
	r.events.tournamentSlugs[eventSlugKey{eventID: storableTournament.Tournament.EventID, slug: storableTournament.Tournament.Slug}] = storableTournament.Tournament.ID
	r.events.commands[key] = eventCommandOutcome{payloadHash: payloadHash, eventID: storableEvent.Event.ID, tournamentID: storableTournament.Tournament.ID}
	loadedEvent, err := r.loadEventLocked(storableEvent.Event.ID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	loadedTournament, err := r.loadTournamentLocked(storableTournament.Tournament.ID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, err
	}
	return loadedEvent, loadedTournament, nil
}

func storableEventRecord(value competios.EventRecord) (competios.EventRecord, error) {
	if competios.ValidateEventReceipt(value.Receipt, value.Event) != nil {
		return competios.EventRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneEventRecord(value)
}

func storableTournamentRecord(value competios.TournamentRecord) (competios.TournamentRecord, error) {
	if competios.ValidateTournamentReceipt(value.Receipt, value.Tournament) != nil {
		return competios.TournamentRecord{}, competios.ErrInvalidEventRecord
	}
	return competios.CloneTournamentRecord(value)
}

func competitionGenesisCandidate(
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
	tournament *competios.Tournament,
) (*competios.Competition, error) {
	if competition == nil || tournament == nil || competition.ID != tournament.CompetitionID ||
		competition.OwnerSpaceID != tournament.OwnerSpaceID || competition.ID != receipt.Request.CompetitionID ||
		competition.OwnerSpaceID != receipt.Request.OwnerSpaceID || competios.IsDraftCompetitionID(competition.ID) {
		return nil, competios.ErrEventMappingConflict
	}
	candidate, err := competios.CloneCompetition(competition)
	if err != nil || !competios.ValidCompetitionGenesisCandidate(candidate, receipt) {
		return nil, competios.ErrInvalidCompetition
	}
	return candidate, nil
}

// eventAppendsOnly proves the next Event revision differs from the observed one
// only by the appended Tournament, its version and its timestamp.
func eventAppendsOnly(current, next *competios.Event, added competios.TournamentID) error {
	rebuilt, err := competios.CloneEvent(next)
	if err != nil {
		return err
	}
	remaining := make([]competios.TournamentID, 0, len(rebuilt.TournamentIDs))
	for _, id := range rebuilt.TournamentIDs {
		if id != added {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) != len(rebuilt.TournamentIDs)-1 {
		return competios.ErrEventMappingConflict
	}
	rebuilt.TournamentIDs = remaining
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !competios.EventsEqual(current, rebuilt) {
		return competios.ErrEventMappingConflict
	}
	return nil
}

func eventPublicationPreservesIdentity(current, next *competios.Event) error {
	rebuilt, err := competios.CloneEvent(next)
	if err != nil {
		return err
	}
	rebuilt.Lifecycle, rebuilt.Visibility = current.Lifecycle, current.Visibility
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !competios.EventsEqual(current, rebuilt) {
		return competios.ErrEventMappingConflict
	}
	return nil
}

func tournamentPublicationPreservesIdentity(current, next *competios.Tournament) error {
	rebuilt, err := competios.CloneTournament(next)
	if err != nil {
		return err
	}
	rebuilt.Lifecycle, rebuilt.Visibility = current.Lifecycle, current.Visibility
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !competios.TournamentsEqual(current, rebuilt) {
		return competios.ErrEventMappingConflict
	}
	return nil
}
