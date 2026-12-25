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
	return r.createTournament(
		competios.EventRecord{Event: creation.Event, Receipt: creation.EventReceipt},
		competios.TournamentRecord{Tournament: creation.PrimaryTournament, Receipt: creation.TournamentReceipt},
		competition, receipt,
		func() error { return r.reserveEventLocked(creation.Event) },
	)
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
	return r.createTournament(
		competios.EventRecord{Event: addition.Event, Receipt: addition.EventReceipt},
		competios.TournamentRecord{Tournament: addition.Tournament, Receipt: addition.TournamentReceipt},
		competition, receipt,
		func() error {
			current, err := r.observedEventLocked(addition.Event.ID, addition.ExpectedEventVersion)
			if err != nil {
				return err
			}
			// The next Event revision must be the observed one plus exactly this
			// Tournament: an addition may not smuggle a rename or a membership edit.
			return competios.ValidateEventAppendsOnly(current, addition.Event, addition.Tournament.ID)
		},
	)
}

// createTournament commits a new Tournament with the genesis of its
// Competition and the Event revision that lists it, or answers a replay of the
// command that did. The records carry validated receipts; reserve decides
// whether the Event revision may be written.
func (r *Repository) createTournament(
	event competios.EventRecord,
	tournament competios.TournamentRecord,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
	reserve func() error,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, bool, error) {
	candidate, err := competitionGenesisCandidate(competition, receipt, tournament.Tournament)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := eventCommandKey{kind: event.Receipt.Kind, commandID: event.Receipt.CommandID}
	outcome, replayed := r.events.commands[key]
	switch {
	case replayed && outcome.payloadHash != event.Receipt.PayloadHash:
		err = competios.ErrCommandConflict
	case !replayed:
		if err = reserve(); err == nil {
			err = r.reserveTournamentLocked(tournament.Tournament)
		}
		if err == nil {
			_, _, err = r.ensureCompetitionCreationLocked(candidate, receipt)
		}
		if err == nil {
			outcome = r.commitEventLocked(key, event, tournament)
		}
	}
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, false, err
	}
	storedEvent, storedTournament, stored, err := r.loadMappingLocked(outcome.eventID, outcome.tournamentID)
	return storedEvent, storedTournament, stored, !replayed, err
}

// observedEventLocked returns the stored Event if the caller has seen its
// latest revision.
func (r *Repository) observedEventLocked(id competios.EventID, expectedVersion int64) (*competios.Event, error) {
	current, exists := r.events.events[id]
	if !exists {
		return nil, competios.ErrEventNotFound
	}
	if current.Event.Version != expectedVersion {
		return nil, competios.ErrEventStaleVersion
	}
	return current.Event, nil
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
	current, err := r.observedEventLocked(publication.Event.ID, publication.ExpectedEventVersion)
	if err != nil {
		return competios.EventRecord{}, nil, false, err
	}
	// Publication changes lifecycle and visibility only. Comparing against the
	// observed revision with those two fields forced back proves nothing else
	// rode along on the transition.
	if err := competios.ValidateEventPublicationPreservesIdentity(current, publication.Event); err != nil {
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
		if err := competios.ValidateTournamentPublicationPreservesIdentity(storedTournament.Tournament, transition.Tournament); err != nil {
			return competios.EventRecord{}, nil, false, err
		}
	}
	r.events.events[publication.Event.ID] = validated(competios.CloneEventRecord(
		competios.EventRecord{Event: publication.Event, Receipt: publication.EventReceipt}))
	for _, transition := range publication.Tournaments {
		r.events.tournaments[transition.Tournament.ID] = validated(competios.CloneTournamentRecord(
			competios.TournamentRecord{Tournament: transition.Tournament, Receipt: transition.Receipt}))
	}
	r.events.commands[key] = eventCommandOutcome{payloadHash: publication.EventReceipt.PayloadHash, eventID: publication.Event.ID}
	loadedEvent, loadedTournaments, err := r.loadEventClosureLocked(publication.Event.ID)
	return loadedEvent, loadedTournaments, true, err
}

func (r *Repository) EnsureLegacyCompetitionWrapper(
	_ context.Context,
	wrapper competios.LegacyCompetitionWrapper,
) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
	fail := func(err error) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, competios.LegacyCompetitionWrapperReceipt, bool, error) {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, competios.LegacyCompetitionWrapperReceipt{}, false, err
	}
	if err := competios.ValidateLegacyCompetitionWrapper(wrapper); err != nil {
		return fail(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.events.legacyWrappers[wrapper.Competition.ID]
	if !exists {
		if err := r.reserveWrapperLocked(wrapper); err != nil {
			return fail(err)
		}
		r.commitEventLocked(eventCommandKey{kind: competios.EventCommandLegacyWrapper, commandID: wrapper.Receipt.CommandID},
			competios.EventRecord{Event: wrapper.Event, Receipt: wrapper.EventReceipt},
			competios.TournamentRecord{Tournament: wrapper.Tournament, Receipt: wrapper.TournamentReceipt})
		stored = competios.CloneLegacyCompetitionWrapperReceipt(wrapper.Receipt)
		r.events.legacyWrappers[wrapper.Competition.ID] = stored
	} else if stored.CommandID != wrapper.Receipt.CommandID || stored.PayloadHash != wrapper.Receipt.PayloadHash {
		return fail(competios.ErrCommandConflict)
	}
	event, tournament, competition, err := r.loadMappingLocked(stored.EventID, stored.TournamentID)
	if err != nil {
		return fail(err)
	}
	return event, tournament, competition, competios.CloneLegacyCompetitionWrapperReceipt(stored), !exists, nil
}

// reserveWrapperLocked decides whether an existing Competition may be adopted.
func (r *Repository) reserveWrapperLocked(wrapper competios.LegacyCompetitionWrapper) error {
	// Migration adopts an existing Competition; it never writes one. A missing
	// or drifted source is a conflict, not an opportunity to create.
	existing, exists := r.state.competitions[wrapper.Competition.ID]
	if !exists {
		return competios.ErrCompetitionNotFound
	}
	if existing.Version != wrapper.Receipt.CompetitionVersion {
		return competios.ErrCompetitionStaleVersion
	}
	// One command ID may not wrap two different Competitions, so the command
	// index is consulted before any reservation is taken.
	if _, found := r.events.commands[eventCommandKey{kind: competios.EventCommandLegacyWrapper, commandID: wrapper.Receipt.CommandID}]; found {
		return competios.ErrCommandConflict
	}
	if err := r.reserveEventLocked(wrapper.Event); err != nil {
		return err
	}
	return r.reserveTournamentLocked(wrapper.Tournament)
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
	_, tournaments, err := r.loadEventClosureLocked(id)
	return tournaments, err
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
		if record.Tournament.EventID != id {
			return competios.EventRecord{}, nil, competios.ErrEventMappingConflict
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

// loadMappingLocked returns a Tournament with its Event and its Competition.
func (r *Repository) loadMappingLocked(eventID competios.EventID, tournamentID competios.TournamentID) (competios.EventRecord, competios.TournamentRecord, *competios.Competition, error) {
	event, err := r.loadEventLocked(eventID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	tournament, err := r.loadTournamentLocked(tournamentID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	competition, err := r.loadCompetitionLocked(tournament.Tournament.CompetitionID)
	if err != nil {
		return competios.EventRecord{}, competios.TournamentRecord{}, nil, err
	}
	return event, tournament, competition, nil
}

// reserveEventLocked refuses an Event whose identity or public slug is already
// taken by a different Event.
func (r *Repository) reserveEventLocked(event *competios.Event) error {
	if _, exists := r.events.events[event.ID]; exists {
		return competios.ErrEventMappingConflict
	}
	if r.slugTakenLocked(event.Slug) {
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

// commitEventLocked stores both records and every index that maps them.
func (r *Repository) commitEventLocked(key eventCommandKey, event competios.EventRecord, tournament competios.TournamentRecord) eventCommandOutcome {
	storedEvent := validated(competios.CloneEventRecord(event))
	storedTournament := validated(competios.CloneTournamentRecord(tournament))
	eventID, tournamentID := storedEvent.Event.ID, storedTournament.Tournament.ID
	r.events.events[eventID] = storedEvent
	r.events.eventsBySlug[storedEvent.Event.Slug] = eventID
	r.events.tournaments[tournamentID] = storedTournament
	r.events.tournamentsByCompetition[storedTournament.Tournament.CompetitionID] = tournamentID
	r.events.tournamentSlugs[eventSlugKey{eventID: storedTournament.Tournament.EventID, slug: storedTournament.Tournament.Slug}] = tournamentID
	outcome := eventCommandOutcome{payloadHash: event.Receipt.PayloadHash, eventID: eventID, tournamentID: tournamentID}
	r.events.commands[key] = outcome
	return outcome
}

// validated unwraps the copy of a record whose receipt was checked. The receipt
// holds the checksum of the encoded record, so the record is known to encode.
func validated[Record any](record Record, _ error) Record { return record }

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
