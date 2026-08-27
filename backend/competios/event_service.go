package competios

import (
	"context"
	"errors"
	"math/bits"
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// EventOrganiserAuthorizer is the narrow Space-authority port. Competios never
// decides organiser membership itself; it only refuses to act without a
// current authorisation for the exact owning Space.
type EventOrganiserAuthorizer interface {
	AuthorizeEventOrganiser(context.Context, contract4competios.CallerContext, SpaceID) error
}

// EventTournamentInput is the untrusted organiser draft for one Tournament.
// The price amount and currency are organiser intent; the offer ID, version
// and checksum are authored by the server and never accepted from a browser.
type EventTournamentInput struct {
	Name        string
	Description string
	Slug        string
	ActivityKey string
	EntryKind   contract4competios.ParticipantKind
	Format      string
	Capacity    int
	Admission   string
	Price       ParticipationOfferInput
}

type CreateEventCommand struct {
	CommandID       string
	ExpectedVersion int64
	OwnerSpaceID    SpaceID
	Slug            string
	Name            string
	Description     string
	Classification  EventClassificationInput
	Primary         EventTournamentInput
}

type AddTournamentCommand struct {
	CommandID            string
	EventID              EventID
	ExpectedEventVersion int64
	Tournament           EventTournamentInput
}

type PublishEventCommand struct {
	CommandID                  string
	EventID                    EventID
	ExpectedEventVersion       int64
	ExpectedTournamentVersions map[TournamentID]int64
}

// MigrateLegacyCompetitionCommand adopts one unchanged Competition into new
// Event/Tournament wrappers. A trusted, writer-fenced migration runner supplies
// the exact source version and legacy alias reservations; it is deliberately
// not an HTTP command.
type MigrateLegacyCompetitionCommand struct {
	CommandID                  string
	ExpectedCompetitionVersion int64
	CompetitionID              CompetitionID
	EventSlug                  string
	EventName                  string
	Description                string
	TournamentSlug             string
	TournamentName             string
	Classification             EventClassificationInput
	LegacyAliases              []LegacyRouteAlias
}

type TournamentDeskRef struct {
	CommandID                  string
	EventID                    EventID
	TournamentID               TournamentID
	ExpectedCompetitionVersion int64
}

type EnrollTournamentCommand struct {
	TournamentDeskRef
	EntryID           EntryID
	ParticipantID     ParticipantID
	DisplayName       string
	PublicDisplayName bool
	Roster            []RosterMember
}

type LockTournamentEnrollmentCommand struct {
	TournamentDeskRef
	Policy            SeedPolicy
	RandomSeed        int64
	AdminOrder        []EntryID
	RankingSnapshotID string
}

type ScheduleTournamentContestCommand struct {
	TournamentDeskRef
	ContestID      ContestID
	WindowStartsAt time.Time
	WindowEndsAt   time.Time
	DeadlineAt     time.Time
}

type ConfirmTournamentScheduleCommand struct {
	TournamentDeskRef
	ContestID ContestID
	StartsAt  time.Time
}

type RecordTournamentResultCommand struct {
	TournamentDeskRef
	ResultID   OrganiserResultID
	ContestID  ContestID
	Placements []Placement
}

// NewTournamentDeskCommand builds the exact Tournament reference every desk
// operation requires. A browser supplies the Event and Tournament identities;
// the mapped Competition ID is always resolved by the server.
func NewTournamentDeskRef(commandID string, eventID EventID, tournamentID TournamentID, expectedCompetitionVersion int64) TournamentDeskRef {
	return TournamentDeskRef{CommandID: commandID, EventID: eventID, TournamentID: tournamentID, ExpectedCompetitionVersion: expectedCompetitionVersion}
}

// TournamentWorkspace carries the parent Event's canonical path because a
// Tournament slug is unique only inside its Event, so no caller can spell the
// Tournament's public path from the Tournament alone. It carries the resolved
// path rather than the Event slug so a Tournament under an attached Series
// edition follows its Event's recurring path without a second rule deciding.
type TournamentWorkspace struct {
	Tournament         Tournament
	EventCanonicalPath string
	Competition        *Competition
}

type EventWorkspace struct {
	Event       Event
	Tournaments []TournamentWorkspace
}

type EventMutationOutcome struct {
	Workspace EventWorkspace
	Replayed  bool
}

type TournamentMutationOutcome struct {
	Workspace TournamentWorkspace
	Replayed  bool
}

type LegacyCompetitionMigrationOutcome struct {
	Workspace EventWorkspace
	Receipt   LegacyCompetitionWrapperReceipt
	Replayed  bool
}

// PublicEventRoute is the small redacted routing answer for a cold public URL.
// It exposes no opaque identity, so it is safe for an anonymous cache.
type PublicEventRoute struct {
	CanonicalPath string `json:"canonicalPath"`
	Alias         bool   `json:"alias"`
}

// EventService owns the Competios Event/Tournament lifecycle. No Calendarius
// capability participates: creation, publication and reads all succeed in a
// host with no calendar provider configured and never synthesize a Happening
// reference.
type EventService struct {
	events       EventRepository
	competitions *Service
	creation     *CompetitionCreationService
	authorizer   EventOrganiserAuthorizer
	identities   EventIdentityIssuer
	sports       SportDescriptorLookup
	activities   TournamentActivityCatalog
	// editions resolves recurring edition URLs. A host with no Series
	// conversion configured leaves it nil, and every multi-segment Event path
	// is then simply not found — never guessed at from the Event slug index.
	editions SeriesEditionRouteResolver
	now      func() time.Time
}

func NewEventService(events EventRepository, competitions *Service, creation *CompetitionCreationService, authorizer EventOrganiserAuthorizer, identities EventIdentityIssuer, sports SportDescriptorLookup, now func() time.Time) (*EventService, error) {
	if events == nil || competitions == nil || creation == nil || authorizer == nil {
		return nil, ErrPortNotConfigured
	}
	if identities == nil {
		identities = CommandDerivedIdentityIssuer{}
	}
	if sports == nil {
		sports = DefaultSportDescriptorLookup()
	}
	if now == nil {
		now = time.Now
	}
	return &EventService{events: events, competitions: competitions, creation: creation, authorizer: authorizer,
		identities: identities, sports: sports, activities: DefaultTournamentActivityCatalog(), now: now}, nil
}

func (s *EventService) SportDescriptors(ctx context.Context) ([]SportDescriptor, error) {
	return s.sports.ListSportDescriptors(ctx)
}

func (s *EventService) TournamentActivityDescriptors(ctx context.Context) ([]TournamentActivityDescriptor, error) {
	return s.activities.ListTournamentActivities(ctx)
}

// CreateEvent commits one Event, one separately allocated primary Tournament,
// one Competition and the bidirectional mapping atomically. The Event is born
// unattached: no seriesSpaceID, season or edition route vocabulary is
// collected, and no calendar reference exists.
func (s *EventService) CreateEvent(ctx context.Context, caller contract4competios.CallerContext, command CreateEventCommand) (EventMutationOutcome, error) {
	_, err := authenticatedActor(caller)
	if err != nil || !validCommandID(command.CommandID) || command.ExpectedVersion != 0 || command.OwnerSpaceID == "" ||
		!validNewEventSlug(command.Slug) || !validEventText(strings.TrimSpace(command.Name), 1, 120) {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, command.OwnerSpaceID); err != nil {
		return EventMutationOutcome{}, err
	}
	classification, err := s.classification(ctx, command.Classification)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if err = validateTournamentInput(command.Primary); err != nil {
		return EventMutationOutcome{}, err
	}
	payloadHash, err := commandPayloadHash("create-event", command)
	if err != nil {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	eventID, err := s.identities.IssueEventID(ctx, command.CommandID)
	if err != nil || ValidateEventID(eventID) != nil {
		return EventMutationOutcome{}, ErrInvalidEventRecord
	}
	createdAt := s.now().UTC()
	tournament, competitionInput, err := s.newTournament(ctx, eventID, command.CommandID+":primary-tournament", command.OwnerSpaceID, command.Primary, createdAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	event := &Event{ID: eventID, OwnerSpaceID: command.OwnerSpaceID, Slug: command.Slug, Name: strings.TrimSpace(command.Name),
		Description: strings.TrimSpace(command.Description), Classification: classification, Lifecycle: EventLifecycleDraft,
		Visibility: VisibilityUnlisted, PrimaryTournamentID: tournament.ID, TournamentIDs: []TournamentID{tournament.ID},
		Version: 1, CreatedAt: createdAt, UpdatedAt: createdAt}
	competitionCommandID := command.CommandID + ":primary-competition"
	candidate, err := NewCompetitionGenesisCandidate(competitionInput, competitionCommandID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	eventReceipt, err := NewEventReceipt(EventCommandCreateEvent, command.CommandID, payloadHash, event, createdAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	tournamentReceipt, err := NewTournamentReceipt(EventCommandCreateEvent, command.CommandID, payloadHash, tournament, candidate, createdAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	creation := EventCreation{Event: event, EventReceipt: eventReceipt, PrimaryTournament: tournament, TournamentReceipt: tournamentReceipt}
	if err = ValidateEventCreation(creation); err != nil {
		return EventMutationOutcome{}, err
	}
	adapter := &eventCreationAdapter{repository: s.events, creation: creation}
	outcome, _, err := s.creation.EnsureCompetitionUsingRepository(ctx, caller, competitionCommandID, competitionInput, adapter)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if adapter.event.Event == nil || adapter.tournament.Tournament == nil ||
		adapter.tournament.Tournament.CompetitionID != outcome.CompetitionID {
		return EventMutationOutcome{}, ErrEventMappingConflict
	}
	workspace, err := s.organiserWorkspace(ctx, caller, adapter.event)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	return EventMutationOutcome{Workspace: workspace, Replayed: !adapter.created}, nil
}

// AddTournament appends a second (or later) Tournament with its own participant
// kind and its own offer. The Event carries no aggregate price, so a free and a
// paid Tournament may live under the same Event.
func (s *EventService) AddTournament(ctx context.Context, caller contract4competios.CallerContext, command AddTournamentCommand) (EventMutationOutcome, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return EventMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || ValidateEventID(command.EventID) != nil || command.ExpectedEventVersion < 1 {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	if err := validateTournamentInput(command.Tournament); err != nil {
		return EventMutationOutcome{}, err
	}
	existing, err := s.events.GetEvent(ctx, command.EventID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, existing.Event.OwnerSpaceID); err != nil {
		return EventMutationOutcome{}, err
	}
	if existing.Event.Version != command.ExpectedEventVersion {
		return EventMutationOutcome{}, ErrEventStaleVersion
	}
	payloadHash, err := commandPayloadHash("add-tournament", command)
	if err != nil {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	updatedAt := s.now().UTC()
	tournament, competitionInput, err := s.newTournament(ctx, existing.Event.ID, command.CommandID+":tournament", existing.Event.OwnerSpaceID, command.Tournament, updatedAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	tournament.Lifecycle, tournament.Visibility = existing.Event.Lifecycle, existing.Event.Visibility
	next, err := CloneEvent(existing.Event)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	next.TournamentIDs = appendSortedTournamentID(next.TournamentIDs, tournament.ID)
	next.Version, next.UpdatedAt = existing.Event.Version+1, updatedAt
	competitionCommandID := command.CommandID + ":competition"
	candidate, err := NewCompetitionGenesisCandidate(competitionInput, competitionCommandID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	eventReceipt, err := NewEventReceipt(EventCommandAddTournament, command.CommandID, payloadHash, next, updatedAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	tournamentReceipt, err := NewTournamentReceipt(EventCommandAddTournament, command.CommandID, payloadHash, tournament, candidate, updatedAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	addition := TournamentAddition{ExpectedEventVersion: command.ExpectedEventVersion, Event: next, EventReceipt: eventReceipt,
		Tournament: tournament, TournamentReceipt: tournamentReceipt}
	if err = ValidateTournamentAddition(addition); err != nil {
		return EventMutationOutcome{}, err
	}
	adapter := &eventAdditionAdapter{repository: s.events, addition: addition}
	outcome, _, err := s.creation.EnsureCompetitionUsingRepository(ctx, caller, competitionCommandID, competitionInput, adapter)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if adapter.event.Event == nil || adapter.tournament.Tournament == nil ||
		adapter.tournament.Tournament.CompetitionID != outcome.CompetitionID {
		return EventMutationOutcome{}, ErrEventMappingConflict
	}
	workspace, err := s.organiserWorkspace(ctx, caller, adapter.event)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	return EventMutationOutcome{Workspace: workspace, Replayed: !adapter.created}, nil
}

// PublishEvent is the one transition that makes an Event and every Tournament
// under it publicly addressable. It fences the observed Event version and each
// observed Tournament version so a concurrent addition cannot be published by
// accident.
func (s *EventService) PublishEvent(ctx context.Context, caller contract4competios.CallerContext, command PublishEventCommand) (EventMutationOutcome, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return EventMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || ValidateEventID(command.EventID) != nil || command.ExpectedEventVersion < 1 ||
		len(command.ExpectedTournamentVersions) == 0 || len(command.ExpectedTournamentVersions) > 64 {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	existing, err := s.events.GetEvent(ctx, command.EventID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, existing.Event.OwnerSpaceID); err != nil {
		return EventMutationOutcome{}, err
	}
	if existing.Event.Version != command.ExpectedEventVersion {
		return EventMutationOutcome{}, ErrEventStaleVersion
	}
	tournaments, err := s.events.ListEventTournaments(ctx, existing.Event.ID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if len(tournaments) != len(existing.Event.TournamentIDs) || len(tournaments) != len(command.ExpectedTournamentVersions) {
		return EventMutationOutcome{}, ErrEventStaleVersion
	}
	payloadHash, err := commandPayloadHash("publish-event", command)
	if err != nil {
		return EventMutationOutcome{}, ErrInvalidCommand
	}
	publishedAt := s.now().UTC()
	next, err := CloneEvent(existing.Event)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	next.Lifecycle, next.Visibility = EventLifecyclePublished, VisibilityPublic
	next.Version, next.UpdatedAt = existing.Event.Version+1, publishedAt
	eventReceipt, err := NewEventReceipt(EventCommandPublishEvent, command.CommandID, payloadHash, next, publishedAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	transitions := make([]TournamentTransition, 0, len(tournaments))
	for _, record := range tournaments {
		expected, listed := command.ExpectedTournamentVersions[record.Tournament.ID]
		if !listed || record.Tournament.Version != expected {
			return EventMutationOutcome{}, ErrEventStaleVersion
		}
		competition, getErr := s.competitions.GetCompetition(ctx, record.Tournament.CompetitionID)
		if getErr != nil || competition == nil || competition.OwnerSpaceID != existing.Event.OwnerSpaceID {
			return EventMutationOutcome{}, ErrEventMappingConflict
		}
		published, cloneErr := CloneTournament(record.Tournament)
		if cloneErr != nil {
			return EventMutationOutcome{}, cloneErr
		}
		published.Lifecycle, published.Visibility = EventLifecyclePublished, VisibilityPublic
		published.Version, published.UpdatedAt = record.Tournament.Version+1, publishedAt
		receipt, receiptErr := NewTournamentReceipt(EventCommandPublishEvent, command.CommandID, payloadHash, published, competition, publishedAt)
		if receiptErr != nil {
			return EventMutationOutcome{}, receiptErr
		}
		transitions = append(transitions, TournamentTransition{ExpectedVersion: expected, Tournament: published, Receipt: receipt})
	}
	sort.Slice(transitions, func(i, j int) bool { return transitions[i].Tournament.ID < transitions[j].Tournament.ID })
	publication := EventPublication{ExpectedEventVersion: command.ExpectedEventVersion, Event: next, EventReceipt: eventReceipt, Tournaments: transitions}
	if err = ValidateEventPublication(publication); err != nil {
		return EventMutationOutcome{}, err
	}
	stored, _, created, err := s.events.PublishEvent(ctx, publication)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	workspace, err := s.organiserWorkspace(ctx, caller, stored)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	return EventMutationOutcome{Workspace: workspace, Replayed: !created}, nil
}

// MigrateLegacyCompetition wraps one unchanged Competition. It creates only the
// Event and Tournament records plus the immutable bidirectional mapping, makes
// that Tournament primary, and records the legacy public path as a
// visibility-preserving alias reservation. It never copies, rewrites, retargets
// or re-keys the Competition, its Entries, results or audit history.
func (s *EventService) MigrateLegacyCompetition(ctx context.Context, caller contract4competios.CallerContext, command MigrateLegacyCompetitionCommand) (LegacyCompetitionMigrationOutcome, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || ValidateCompetitionID(command.CompetitionID) != nil ||
		command.ExpectedCompetitionVersion < 1 || !validNewEventSlug(command.EventSlug) || !validTournamentSlug(command.TournamentSlug) ||
		!validEventText(strings.TrimSpace(command.EventName), 1, 120) || !validEventText(strings.TrimSpace(command.TournamentName), 1, 120) {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidCommand
	}
	competition, err := s.competitions.GetCompetition(ctx, command.CompetitionID)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, competition.OwnerSpaceID); err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	eventID, err := s.identities.IssueEventID(ctx, command.CommandID)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidEventRecord
	}
	tournamentID, err := s.identities.IssueTournamentID(ctx, command.CommandID)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidEventRecord
	}
	eventPath := "/events/" + command.EventSlug
	aliases, err := canonicalMigrationAliases(command.LegacyAliases, competition.Visibility, eventPath, eventPath+"/tournaments/"+command.TournamentSlug)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	payloadHash, err := commandPayloadHash("migrate-legacy-competition", struct {
		Command                MigrateLegacyCompetitionCommand
		CanonicalLegacyAliases []LegacyRouteAlias
	}{command, aliases})
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidCommand
	}
	if stored, loadErr := s.events.GetLegacyCompetitionWrapper(ctx, competition.ID); loadErr == nil {
		if stored.CommandID != command.CommandID || stored.PayloadHash != payloadHash {
			return LegacyCompetitionMigrationOutcome{}, ErrCommandConflict
		}
		record, getErr := s.events.GetEvent(ctx, stored.EventID)
		if getErr != nil {
			return LegacyCompetitionMigrationOutcome{}, getErr
		}
		workspace, workspaceErr := s.organiserWorkspace(ctx, caller, record)
		if workspaceErr != nil {
			return LegacyCompetitionMigrationOutcome{}, workspaceErr
		}
		return LegacyCompetitionMigrationOutcome{Workspace: workspace, Receipt: CloneLegacyCompetitionWrapperReceipt(stored), Replayed: true}, nil
	} else if !errors.Is(loadErr, ErrEventNotFound) {
		return LegacyCompetitionMigrationOutcome{}, loadErr
	}
	if competition.Version != command.ExpectedCompetitionVersion {
		return LegacyCompetitionMigrationOutcome{}, ErrCompetitionStaleVersion
	}
	classification, err := s.classification(ctx, command.Classification)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	activity, err := s.activities.ResolveTournamentRuleset(ctx, competition.GameID, competition.RulesetVersion)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidEventRecord
	}
	entryKind, err := strictParticipantKindToContract(competition.ParticipantKind)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	offerID, err := s.identities.IssueParticipationOfferID(ctx, command.CommandID)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidParticipationOffer
	}
	// A migrated legacy Competition had no Competios offer, so it adopts the
	// only truthful one: an explicit free, direct offer. Charging for it later
	// requires a new offer, never an edit of this snapshot.
	price, mode, err := NewParticipationOffer(offerID, 1, ParticipationOfferInput{Currency: "EUR", FulfilmentMode: contract4competios.RegistrationFulfilmentDirect})
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	migratedAt := s.now().UTC()
	tournament := &Tournament{ID: tournamentID, EventID: eventID, CompetitionID: competition.ID, OwnerSpaceID: competition.OwnerSpaceID,
		Slug: command.TournamentSlug, Name: strings.TrimSpace(command.TournamentName), ActivityKey: activity.Key,
		ParticipantKind: entryKind, Price: price, FulfilmentMode: mode, Lifecycle: EventLifecycleDraft, Visibility: VisibilityUnlisted,
		Version: 1, CreatedAt: competition.CreatedAt, UpdatedAt: migratedAt}
	event := &Event{ID: eventID, OwnerSpaceID: competition.OwnerSpaceID, Slug: command.EventSlug, Name: strings.TrimSpace(command.EventName),
		Description: strings.TrimSpace(command.Description), Classification: classification, Lifecycle: EventLifecycleDraft,
		Visibility: VisibilityUnlisted, PrimaryTournamentID: tournamentID, TournamentIDs: []TournamentID{tournamentID},
		Version: 1, CreatedAt: competition.CreatedAt, UpdatedAt: migratedAt}
	eventReceipt, err := NewEventReceipt(EventCommandLegacyWrapper, command.CommandID, payloadHash, event, migratedAt)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	tournamentReceipt, err := NewTournamentReceipt(EventCommandLegacyWrapper, command.CommandID, payloadHash, tournament, competition, migratedAt)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	receipt := LegacyCompetitionWrapperReceipt{CommandID: command.CommandID, PayloadHash: payloadHash, CompetitionID: competition.ID,
		CompetitionVersion: competition.Version, CompetitionChecksum: tournamentReceipt.CompetitionChecksum, EventID: eventID,
		TournamentID: tournamentID, EventChecksum: eventReceipt.EventChecksum, TournamentChecksum: tournamentReceipt.TournamentChecksum,
		TargetVisibility: competition.Visibility, LegacyAliases: aliases, MigratedAt: migratedAt}
	wrapper := LegacyCompetitionWrapper{Event: event, EventReceipt: eventReceipt, Tournament: tournament,
		TournamentReceipt: tournamentReceipt, Competition: competition, Receipt: receipt}
	if err = ValidateLegacyCompetitionWrapper(wrapper); err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	eventRecord, _, _, storedReceipt, created, err := s.events.EnsureLegacyCompetitionWrapper(ctx, wrapper)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	workspace, err := s.organiserWorkspace(ctx, caller, eventRecord)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	return LegacyCompetitionMigrationOutcome{Workspace: workspace, Receipt: storedReceipt, Replayed: !created}, nil
}

func (s *EventService) OrganiserEvent(ctx context.Context, caller contract4competios.CallerContext, id EventID) (EventWorkspace, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return EventWorkspace{}, contract4competios.ErrNotFound
	}
	record, err := s.events.GetEvent(ctx, id)
	if err != nil {
		return EventWorkspace{}, err
	}
	return s.organiserWorkspace(ctx, caller, record)
}

// OrganiserEventAtPath is the cold-manage loader. It resolves the canonical
// public slug and then re-checks current organiser authority; a public slug is
// never mutation authority by itself.
func (s *EventService) OrganiserEventAtPath(ctx context.Context, caller contract4competios.CallerContext, path string) (EventWorkspace, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return EventWorkspace{}, contract4competios.ErrNotFound
	}
	record, err := s.eventAtCanonicalPath(ctx, path)
	if err != nil {
		return EventWorkspace{}, err
	}
	return s.organiserWorkspace(ctx, caller, record)
}

// eventAtCanonicalPath resolves a path an Event currently owns. One segment is
// a one-off Event slug; more is a recurring edition, which only the Series
// route index can answer. A path the loaded Event no longer calls canonical —
// the one-off address of an Event since attached to a Series — resolves to
// nothing here, because it is an alias and aliases are answered by the route
// lookup rather than served as if they were the canonical address.
func (s *EventService) eventAtCanonicalPath(ctx context.Context, path string) (EventRecord, error) {
	if !validCanonicalEventPath(path) {
		return EventRecord{}, ErrEventNotFound
	}
	rest := strings.TrimPrefix(path, "/events/")
	if strings.Contains(rest, "/") {
		if s.editions == nil {
			return EventRecord{}, ErrEventNotFound
		}
		attachment, err := s.editions.GetEventSeriesEditionByPath(ctx, path)
		if err != nil {
			return EventRecord{}, ErrEventNotFound
		}
		return s.events.GetEvent(ctx, attachment.EventID)
	}
	record, err := s.events.GetEventBySlug(ctx, rest)
	if err != nil {
		return EventRecord{}, err
	}
	if record.Event.CanonicalPath() != path {
		return EventRecord{}, ErrEventNotFound
	}
	return record, nil
}

func (s *EventService) OrganiserEvents(ctx context.Context, caller contract4competios.CallerContext, spaceID SpaceID) ([]EventWorkspace, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return nil, contract4competios.ErrNotFound
	}
	if spaceID == "" {
		return nil, contract4competios.ErrNotFound
	}
	if err := s.authorizer.AuthorizeEventOrganiser(ctx, caller, spaceID); err != nil {
		return nil, err
	}
	records, err := s.events.ListEventsByOwner(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]EventWorkspace, 0, len(records))
	for _, record := range records {
		if record.Event == nil || record.Event.OwnerSpaceID != spaceID {
			return nil, ErrEventMappingConflict
		}
		workspace, loadErr := s.workspace(ctx, record, true)
		if loadErr != nil {
			return nil, loadErr
		}
		result = append(result, workspace)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Event.Slug < result[j].Event.Slug })
	return result, nil
}

func (s *EventService) PublicEvents(ctx context.Context) ([]EventWorkspace, error) {
	records, err := s.events.ListPublishedEvents(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]EventWorkspace, 0, len(records))
	for _, record := range records {
		if record.Event == nil || record.Event.Lifecycle != EventLifecyclePublished || record.Event.Visibility != VisibilityPublic {
			return nil, ErrEventMappingConflict
		}
		workspace, loadErr := s.workspace(ctx, record, false)
		if loadErr != nil {
			return nil, loadErr
		}
		result = append(result, workspace)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Event.Slug < result[j].Event.Slug })
	return result, nil
}

// PublicEvent serves a cold canonical Event URL. A draft, unlisted or missing
// Event is deliberately indistinguishable.
func (s *EventService) PublicEvent(ctx context.Context, path string) (EventWorkspace, error) {
	record, err := s.eventAtCanonicalPath(ctx, path)
	if err != nil || record.Event == nil || record.Event.Lifecycle != EventLifecyclePublished || record.Event.Visibility != VisibilityPublic {
		return EventWorkspace{}, ErrEventNotFound
	}
	return s.workspace(ctx, record, false)
}

func (s *EventService) PublicTournament(ctx context.Context, path string) (TournamentWorkspace, string, error) {
	if !validCanonicalTournamentPath(path) {
		return TournamentWorkspace{}, "", ErrEventNotFound
	}
	marker := strings.LastIndex(path, "/tournaments/")
	event, err := s.PublicEvent(ctx, path[:marker])
	if err != nil {
		return TournamentWorkspace{}, "", err
	}
	slug := path[marker+len("/tournaments/"):]
	for _, tournament := range event.Tournaments {
		if tournament.Tournament.Slug == slug {
			return tournament, event.Event.CanonicalPath(), nil
		}
	}
	return TournamentWorkspace{}, "", ErrEventNotFound
}

// PublicEventRouteFor answers whether a requested public path resolves, and to
// which canonical spelling. Only case, unreserved percent-encoding and one
// trailing slash are permitted variants; the caller normalises before asking.
func (s *EventService) PublicEventRouteFor(ctx context.Context, path string) (PublicEventRoute, error) {
	if !validPublicRouteLookupPath(path) {
		return PublicEventRoute{}, ErrEventNotFound
	}
	canonical := canonicalPublicRouteCandidate(path)
	if validCanonicalTournamentPath(canonical) {
		if _, _, err := s.PublicTournament(ctx, canonical); err == nil {
			return PublicEventRoute{CanonicalPath: canonical, Alias: canonical != path}, nil
		}
		return s.supersededEventRoute(ctx, canonical)
	}
	if !validCanonicalEventPath(canonical) {
		return PublicEventRoute{}, ErrEventNotFound
	}
	if _, err := s.PublicEvent(ctx, canonical); err != nil {
		return s.supersededEventRoute(ctx, canonical)
	}
	return PublicEventRoute{CanonicalPath: canonical, Alias: canonical != path}, nil
}

// supersededEventRoute answers the permanent redirect for a path an Event used
// to own. Attaching an Event to a Series moves its canonical address, and the
// one-off address it was shared under keeps resolving — to the new one —
// instead of becoming a not-found for everyone who already holds the link. A
// Tournament under that Event moves with it, so the same answer covers both.
func (s *EventService) supersededEventRoute(ctx context.Context, path string) (PublicEventRoute, error) {
	eventPath, suffix := path, ""
	if marker := strings.LastIndex(path, "/tournaments/"); marker > 0 {
		eventPath, suffix = path[:marker], path[marker:]
	}
	slug := strings.TrimPrefix(eventPath, "/events/")
	if !validCanonicalEventPath(eventPath) || strings.Contains(slug, "/") {
		return PublicEventRoute{}, ErrEventNotFound
	}
	record, err := s.events.GetEventBySlug(ctx, slug)
	if err != nil || record.Event == nil || record.Event.SupersededOneOffPath() != eventPath {
		return PublicEventRoute{}, ErrEventNotFound
	}
	canonical := record.Event.CanonicalPath() + suffix
	if suffix == "" {
		_, err = s.PublicEvent(ctx, canonical)
	} else {
		_, _, err = s.PublicTournament(ctx, canonical)
	}
	if err != nil {
		return PublicEventRoute{}, ErrEventNotFound
	}
	return PublicEventRoute{CanonicalPath: canonical, Alias: true}, nil
}

func canonicalPublicRouteCandidate(path string) string {
	result := strings.ToLower(path)
	for len(result) > 1 && strings.HasSuffix(result, "/") {
		result = strings.TrimSuffix(result, "/")
	}
	return result
}

func (s *EventService) organiserWorkspace(ctx context.Context, caller contract4competios.CallerContext, record EventRecord) (EventWorkspace, error) {
	if record.Event == nil || ValidateEvent(record.Event) != nil {
		return EventWorkspace{}, ErrInvalidEventRecord
	}
	if err := s.authorizer.AuthorizeEventOrganiser(ctx, caller, record.Event.OwnerSpaceID); err != nil {
		return EventWorkspace{}, err
	}
	return s.workspace(ctx, record, true)
}

func (s *EventService) workspace(ctx context.Context, record EventRecord, organiser bool) (EventWorkspace, error) {
	if record.Event == nil || ValidateEventReceipt(record.Receipt, record.Event) != nil {
		return EventWorkspace{}, ErrInvalidEventRecord
	}
	tournaments, err := s.events.ListEventTournaments(ctx, record.Event.ID)
	if err != nil {
		return EventWorkspace{}, err
	}
	if len(tournaments) != len(record.Event.TournamentIDs) {
		return EventWorkspace{}, ErrEventMappingConflict
	}
	result := EventWorkspace{Event: *record.Event, Tournaments: make([]TournamentWorkspace, 0, len(tournaments))}
	for _, tournament := range tournaments {
		if tournament.Tournament == nil || ValidateTournamentReceipt(tournament.Receipt, tournament.Tournament) != nil ||
			tournament.Tournament.EventID != record.Event.ID || !record.Event.HasTournament(tournament.Tournament.ID) {
			return EventWorkspace{}, ErrEventMappingConflict
		}
		if !organiser && (tournament.Tournament.Lifecycle != EventLifecyclePublished || tournament.Tournament.Visibility != VisibilityPublic) {
			return EventWorkspace{}, ErrEventNotFound
		}
		competition, getErr := s.competitions.GetCompetition(ctx, tournament.Tournament.CompetitionID)
		if getErr != nil || competition == nil || competition.OwnerSpaceID != record.Event.OwnerSpaceID {
			return EventWorkspace{}, ErrEventMappingConflict
		}
		result.Tournaments = append(result.Tournaments, TournamentWorkspace{Tournament: *tournament.Tournament,
			EventCanonicalPath: record.Event.CanonicalPath(), Competition: competition})
	}
	sort.Slice(result.Tournaments, func(i, j int) bool {
		return result.Tournaments[i].Tournament.Slug < result.Tournaments[j].Tournament.Slug
	})
	return result, nil
}

// organiserTournament resolves one exact Tournament and its mapped Competition
// under current organiser authority. It is the only path a desk mutation takes
// to a Competition ID; a browser never supplies one.
func (s *EventService) organiserTournament(ctx context.Context, caller contract4competios.CallerContext, eventID EventID, tournamentID TournamentID) (TournamentWorkspace, string, error) {
	actor, err := authenticatedActor(caller)
	if err != nil || ValidateEventID(eventID) != nil || ValidateTournamentID(tournamentID) != nil {
		return TournamentWorkspace{}, "", contract4competios.ErrNotFound
	}
	event, err := s.events.GetEvent(ctx, eventID)
	if err != nil {
		return TournamentWorkspace{}, "", err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, event.Event.OwnerSpaceID); err != nil {
		return TournamentWorkspace{}, "", err
	}
	record, err := s.events.GetTournament(ctx, tournamentID)
	if err != nil {
		return TournamentWorkspace{}, "", err
	}
	if record.Tournament == nil || record.Tournament.EventID != eventID || !event.Event.HasTournament(tournamentID) {
		return TournamentWorkspace{}, "", ErrEventMappingConflict
	}
	competition, err := s.competitions.GetCompetition(ctx, record.Tournament.CompetitionID)
	if err != nil || competition == nil || competition.OwnerSpaceID != event.Event.OwnerSpaceID {
		return TournamentWorkspace{}, "", ErrEventMappingConflict
	}
	return TournamentWorkspace{Tournament: *record.Tournament, EventCanonicalPath: event.Event.CanonicalPath(), Competition: competition}, actor, nil
}

func (s *EventService) reloadTournament(ctx context.Context, workspace TournamentWorkspace) (TournamentWorkspace, error) {
	competition, err := s.competitions.GetCompetition(ctx, workspace.Tournament.CompetitionID)
	if err != nil || competition == nil || competition.OwnerSpaceID != workspace.Tournament.OwnerSpaceID {
		return TournamentWorkspace{}, ErrEventMappingConflict
	}
	workspace.Competition = competition
	return workspace, nil
}

func (s *EventService) OrganiserTournament(ctx context.Context, caller contract4competios.CallerContext, eventID EventID, tournamentID TournamentID) (TournamentWorkspace, error) {
	workspace, _, err := s.organiserTournament(ctx, caller, eventID, tournamentID)
	return workspace, err
}

func (s *EventService) EnrollTournament(ctx context.Context, caller contract4competios.CallerContext, command EnrollTournamentCommand) (TournamentMutationOutcome, error) {
	workspace, actor, err := s.organiserTournament(ctx, caller, command.EventID, command.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || command.ExpectedCompetitionVersion < 1 || command.EntryID == "" ||
		command.ParticipantID == "" || !validEventText(strings.TrimSpace(command.DisplayName), 1, 120) {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	now := s.now().UTC()
	entry := Entry{ID: command.EntryID, ParticipantID: command.ParticipantID, Kind: workspace.Competition.ParticipantKind,
		Roster: append([]RosterMember(nil), command.Roster...), DisplayName: strings.TrimSpace(command.DisplayName),
		PublicDisplayName: command.PublicDisplayName,
		Acceptance: EntryAcceptance{ActorUserID: actor, ActorRole: "organiser",
			EvidenceID: TournamentEnrollmentEvidencePrefix + string(command.TournamentID), AcceptedAt: now}}
	outcome, err := s.competitions.EnrollAtVersion(ctx, workspace.Tournament.CompetitionID, command.CommandID, command.ExpectedCompetitionVersion, entry, now)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	updated, err := s.reloadTournament(ctx, workspace)
	return TournamentMutationOutcome{Workspace: updated, Replayed: outcome.Replayed}, err
}

func (s *EventService) LockTournamentEnrollment(ctx context.Context, caller contract4competios.CallerContext, command LockTournamentEnrollmentCommand) (TournamentMutationOutcome, error) {
	workspace, actor, err := s.organiserTournament(ctx, caller, command.EventID, command.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || command.ExpectedCompetitionVersion < 1 {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	seeding := SeedInput{Policy: command.Policy, RandomSeed: command.RandomSeed, AdminOrder: append([]EntryID(nil), command.AdminOrder...),
		RankingSnapshotID: command.RankingSnapshotID, ActorUserID: actor}
	outcome, err := s.competitions.LockEnrollmentAtVersion(ctx, workspace.Tournament.CompetitionID, command.CommandID, command.ExpectedCompetitionVersion, seeding, s.now().UTC())
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	updated, err := s.reloadTournament(ctx, workspace)
	return TournamentMutationOutcome{Workspace: updated, Replayed: outcome.Replayed}, err
}

func (s *EventService) ScheduleTournamentContest(ctx context.Context, caller contract4competios.CallerContext, command ScheduleTournamentContestCommand) (TournamentMutationOutcome, error) {
	workspace, _, err := s.organiserTournament(ctx, caller, command.EventID, command.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || command.ExpectedCompetitionVersion < 1 || command.ContestID == "" {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	outcome, err := s.competitions.RequestSchedulingAtVersion(ctx, workspace.Tournament.CompetitionID, command.CommandID, command.ExpectedCompetitionVersion, command.ContestID, command.WindowStartsAt, command.WindowEndsAt, command.DeadlineAt, s.now().UTC())
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	updated, err := s.reloadTournament(ctx, workspace)
	return TournamentMutationOutcome{Workspace: updated, Replayed: outcome.Replayed}, err
}

func (s *EventService) ConfirmTournamentSchedule(ctx context.Context, caller contract4competios.CallerContext, command ConfirmTournamentScheduleCommand) (TournamentMutationOutcome, error) {
	workspace, _, err := s.organiserTournament(ctx, caller, command.EventID, command.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || command.ExpectedCompetitionVersion < 1 || command.ContestID == "" || command.StartsAt.IsZero() {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	outcome, err := s.competitions.ConfirmScheduleAtVersion(ctx, workspace.Tournament.CompetitionID, command.CommandID, command.ExpectedCompetitionVersion, command.ContestID, command.StartsAt, s.now().UTC())
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	updated, err := s.reloadTournament(ctx, workspace)
	return TournamentMutationOutcome{Workspace: updated, Replayed: outcome.Replayed}, err
}

func (s *EventService) RecordTournamentResult(ctx context.Context, caller contract4competios.CallerContext, command RecordTournamentResultCommand) (TournamentMutationOutcome, error) {
	workspace, actor, err := s.organiserTournament(ctx, caller, command.EventID, command.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || command.ExpectedCompetitionVersion < 1 || command.ResultID == "" || command.ContestID == "" {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	now := s.now().UTC()
	result := OrganiserContestResult{ID: command.ResultID, ContestID: command.ContestID, ActorUserID: actor,
		Placements: append([]Placement(nil), command.Placements...), RecordedAt: now}
	outcome, err := s.competitions.RecordOrganiserResultAtVersion(ctx, workspace.Tournament.CompetitionID, command.CommandID, command.ExpectedCompetitionVersion, result, now)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	updated, err := s.reloadTournament(ctx, workspace)
	return TournamentMutationOutcome{Workspace: updated, Replayed: outcome.Replayed}, err
}

func (s *EventService) classification(ctx context.Context, input EventClassificationInput) (EventClassification, error) {
	return eventClassificationWithResolver(input, func(key string) (SportDescriptor, error) {
		return s.sports.ResolveSportDescriptor(ctx, key)
	})
}

// newTournament authors one Tournament wrapper plus the Competition input its
// immutable mapping will point at. The offer is authored here, never accepted.
func (s *EventService) newTournament(ctx context.Context, eventID EventID, commandID string, ownerSpaceID SpaceID, input EventTournamentInput, createdAt time.Time) (*Tournament, NewCompetitionInput, error) {
	activity, err := s.activities.ResolveTournamentActivity(ctx, input.ActivityKey)
	if err != nil || !activity.Supports(input.EntryKind, input.Format) {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
	}
	tournamentID, err := s.identities.IssueTournamentID(ctx, commandID)
	if err != nil || ValidateTournamentID(tournamentID) != nil {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
	}
	competitionID, err := s.identities.IssueCompetitionID(ctx, commandID)
	if err != nil || ValidateCompetitionID(competitionID) != nil || IsDraftCompetitionID(competitionID) {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
	}
	offerID, err := s.identities.IssueParticipationOfferID(ctx, commandID)
	if err != nil {
		return nil, NewCompetitionInput{}, ErrInvalidParticipationOffer
	}
	price, mode, err := NewParticipationOffer(offerID, 1, input.Price)
	if err != nil {
		return nil, NewCompetitionInput{}, err
	}
	participantKind, roster, err := tournamentParticipantKind(input.EntryKind)
	if err != nil {
		return nil, NewCompetitionInput{}, err
	}
	format, err := tournamentFormat(input.Format, input.Capacity)
	if err != nil {
		return nil, NewCompetitionInput{}, err
	}
	enrollment, err := tournamentAdmission(input.Admission)
	if err != nil {
		return nil, NewCompetitionInput{}, err
	}
	tournament := &Tournament{ID: tournamentID, EventID: eventID, CompetitionID: competitionID, OwnerSpaceID: ownerSpaceID,
		Slug: input.Slug, Name: strings.TrimSpace(input.Name), Description: strings.TrimSpace(input.Description),
		ActivityKey: activity.Key, ParticipantKind: input.EntryKind, Price: price, FulfilmentMode: mode,
		Lifecycle: EventLifecycleDraft, Visibility: VisibilityUnlisted, Version: 1, CreatedAt: createdAt, UpdatedAt: createdAt}
	competitionInput := NewCompetitionInput{ID: competitionID, Name: tournament.Name, OwnerSpaceID: ownerSpaceID,
		GameID: activity.GameID, RulesetVersion: activity.RulesetVersion, ParticipantKind: participantKind,
		Visibility: VisibilityUnlisted, EnrollmentPolicy: enrollment, Format: format, RosterPolicy: roster,
		ExecutionPolicy: ExecutionPolicy{Kind: ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &ParticipantScheduledPolicy{}},
		CreatedAt:       createdAt}
	return tournament, competitionInput, nil
}

// eventCreationAdapter lets the protected Competition creation authority commit
// the Competition, the Event, the primary Tournament and their mapping in one
// transaction without bypassing authority reservation.
type eventCreationAdapter struct {
	repository EventRepository
	creation   EventCreation
	event      EventRecord
	tournament TournamentRecord
	created    bool
}

func (a *eventCreationAdapter) EnsureCompetitionCreation(ctx context.Context, competition *Competition, receipt CompetitionCreationReceipt) (*Competition, bool, error) {
	event, tournament, stored, created, err := a.repository.CreateEvent(ctx, a.creation, competition, receipt)
	if err != nil {
		return nil, false, err
	}
	if event.Event == nil || tournament.Tournament == nil || stored == nil || tournament.Tournament.CompetitionID != stored.ID {
		return nil, false, ErrEventMappingConflict
	}
	a.event, a.tournament, a.created = event, tournament, created
	return stored, created, nil
}

type eventAdditionAdapter struct {
	repository EventRepository
	addition   TournamentAddition
	event      EventRecord
	tournament TournamentRecord
	created    bool
}

func (a *eventAdditionAdapter) EnsureCompetitionCreation(ctx context.Context, competition *Competition, receipt CompetitionCreationReceipt) (*Competition, bool, error) {
	event, tournament, stored, created, err := a.repository.AddTournament(ctx, a.addition, competition, receipt)
	if err != nil {
		return nil, false, err
	}
	if event.Event == nil || tournament.Tournament == nil || stored == nil || tournament.Tournament.CompetitionID != stored.ID {
		return nil, false, ErrEventMappingConflict
	}
	a.event, a.tournament, a.created = event, tournament, created
	return stored, created, nil
}

// NewEventReceipt is the one place an Event receipt's checksum is computed.
// Repository conformance builds its fixtures through it rather than restating
// the checksum rule, so a suite can never certify a receipt shape the service
// would not produce.
func NewEventReceipt(kind EventCommandKind, commandID, payloadHash string, event *Event, committedAt time.Time) (EventReceipt, error) {
	checksum, err := canonicalSHA256(event)
	if err != nil {
		return EventReceipt{}, err
	}
	receipt := EventReceipt{Kind: kind, CommandID: commandID, PayloadHash: payloadHash, EventID: event.ID,
		EventVersion: event.Version, EventChecksum: checksum, CommittedAt: committedAt}
	if err = ValidateEventReceipt(receipt, event); err != nil {
		return EventReceipt{}, err
	}
	return receipt, nil
}

// NewTournamentReceipt additionally binds the mapped Competition revision, so
// it refuses to describe a Tournament pointed at a different Competition.
func NewTournamentReceipt(kind EventCommandKind, commandID, payloadHash string, tournament *Tournament, competition *Competition, committedAt time.Time) (TournamentReceipt, error) {
	if competition == nil || competition.ID != tournament.CompetitionID {
		return TournamentReceipt{}, ErrEventMappingConflict
	}
	tournamentChecksum, err := canonicalSHA256(tournament)
	if err != nil {
		return TournamentReceipt{}, err
	}
	competitionChecksum, err := canonicalSHA256(competition)
	if err != nil {
		return TournamentReceipt{}, err
	}
	receipt := TournamentReceipt{Kind: kind, CommandID: commandID, PayloadHash: payloadHash, EventID: tournament.EventID,
		TournamentID: tournament.ID, TournamentVersion: tournament.Version, TournamentChecksum: tournamentChecksum,
		CompetitionID: competition.ID, CompetitionVersion: competition.Version, CompetitionChecksum: competitionChecksum,
		CommittedAt: committedAt}
	if err = ValidateTournamentReceipt(receipt, tournament); err != nil {
		return TournamentReceipt{}, err
	}
	return receipt, nil
}

func appendSortedTournamentID(values []TournamentID, id TournamentID) []TournamentID {
	result := append(append([]TournamentID(nil), values...), id)
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

func tournamentParticipantKind(value contract4competios.ParticipantKind) (ParticipantKind, RosterPolicy, error) {
	participantKind, err := participantKindFromContract(value)
	if err != nil {
		return "", RosterPolicy{}, err
	}
	switch participantKind {
	case ParticipantKindPerson:
		return participantKind, RosterPolicy{}, nil
	case ParticipantKindPair:
		return participantKind, RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}, nil
	case ParticipantKindTeam:
		return participantKind, RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 256}, nil
	default:
		return "", RosterPolicy{}, ErrInvalidEventRecord
	}
}

func tournamentFormat(value string, capacity int) (Format, error) {
	switch value {
	case "single-elimination", string(FormatKindFixedKnockout), string(FormatKindByeCapableKnockoutV1):
		if capacity < 2 || capacity > 256 {
			return Format{}, ErrInvalidEventRecord
		}
		return Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: bits.Len(uint(capacity - 1))}, nil
	case "round-robin":
		if capacity < 2 || capacity > 256 {
			return Format{}, ErrInvalidEventRecord
		}
		return Format{Kind: FormatKindRoundRobin}, nil
	default:
		return Format{}, ErrInvalidEventRecord
	}
}

func tournamentAdmission(value string) (EnrollmentPolicy, error) {
	switch value {
	case "open":
		return EnrollmentPolicyOpen, nil
	case "approval", "approval-required":
		return EnrollmentPolicyApprovalRequired, nil
	case "invite-only":
		return EnrollmentPolicyInviteOnly, nil
	default:
		return "", ErrInvalidEventRecord
	}
}

func validateTournamentInput(value EventTournamentInput) error {
	if !validEventText(strings.TrimSpace(value.Name), 1, 120) || !validTournamentSlug(value.Slug) ||
		!profileSlugPattern.MatchString(value.ActivityKey) || value.Capacity < 2 || value.Capacity > 256 {
		return ErrInvalidEventRecord
	}
	if value.Price.AmountMinor < 0 || !validCurrency(value.Price.Currency) {
		return ErrInvalidParticipationOffer
	}
	if value.Price.FulfilmentMode != "" && value.Price.FulfilmentMode != contract4competios.RegistrationFulfilmentDirect &&
		value.Price.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline {
		return ErrInvalidParticipationOffer
	}
	if value.Price.AmountMinor > 0 && value.Price.FulfilmentMode == contract4competios.RegistrationFulfilmentDirect {
		return ErrInvalidParticipationOffer
	}
	if _, _, err := tournamentParticipantKind(value.EntryKind); err != nil {
		return err
	}
	if _, err := tournamentFormat(value.Format, value.Capacity); err != nil {
		return err
	}
	_, err := tournamentAdmission(value.Admission)
	return err
}

func canonicalMigrationAliases(values []LegacyRouteAlias, visibility Visibility, eventCanonicalPath, tournamentCanonicalPath string) ([]LegacyRouteAlias, error) {
	if len(values) < 1 || len(values) > 16 || !validEventVisibility(visibility) {
		return nil, ErrInvalidEventRecord
	}
	result := append([]LegacyRouteAlias(nil), values...)
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	for index, value := range result {
		if !validLegacyRouteAlias(value) || value.Visibility != visibility ||
			(value.CanonicalPath != eventCanonicalPath && value.CanonicalPath != tournamentCanonicalPath) ||
			(index > 0 && result[index-1].Path == value.Path) {
			return nil, ErrInvalidEventRecord
		}
	}
	return result, nil
}

func authenticatedActor(caller contract4competios.CallerContext) (string, error) {
	if !validAuthenticatedEnrollmentCaller(caller) || caller.Principal.ActorID == "" {
		return "", contract4competios.ErrNotFound
	}
	return string(caller.Principal.ActorID), nil
}
