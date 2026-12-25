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
	payloadHash := commandPayloadHash("create-event", command)
	eventID, err := s.identities.IssueEventID(ctx, command.CommandID)
	if err != nil {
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
	creation := EventCreation{Event: event, PrimaryTournament: tournament}
	creation.EventReceipt, creation.TournamentReceipt = eventReceipts(EventCommandCreateEvent, command.CommandID, payloadHash, event, tournament, candidate, createdAt)
	if err = ValidateEventCreation(creation); err != nil {
		return EventMutationOutcome{}, err
	}
	return s.commitTournament(ctx, caller, competitionCommandID, competitionInput,
		func(competition *Competition, receipt CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error) {
			return s.events.CreateEvent(ctx, creation, competition, receipt)
		})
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
	payloadHash := commandPayloadHash("add-tournament", command)
	existing, replayed, err := s.openEventCommand(ctx, caller, EventCommandAddTournament, command.CommandID, payloadHash, command.EventID, command.ExpectedEventVersion)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if replayed {
		workspace, err := s.workspace(ctx, existing, true)
		return EventMutationOutcome{Workspace: workspace, Replayed: true}, err
	}
	updatedAt := s.now().UTC()
	tournament, competitionInput, err := s.newTournament(ctx, existing.Event.ID, command.CommandID+":tournament", existing.Event.OwnerSpaceID, command.Tournament, updatedAt)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	tournament.Lifecycle, tournament.Visibility = existing.Event.Lifecycle, existing.Event.Visibility
	next := *existing.Event
	next.TournamentIDs = appendSortedTournamentID(next.TournamentIDs, tournament.ID)
	next.Version, next.UpdatedAt = existing.Event.Version+1, updatedAt
	competitionCommandID := command.CommandID + ":competition"
	candidate, err := NewCompetitionGenesisCandidate(competitionInput, competitionCommandID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	addition := TournamentAddition{ExpectedEventVersion: command.ExpectedEventVersion, Event: &next, Tournament: tournament}
	addition.EventReceipt, addition.TournamentReceipt = eventReceipts(EventCommandAddTournament, command.CommandID, payloadHash, &next, tournament, candidate, updatedAt)
	if err = ValidateTournamentAddition(addition); err != nil {
		return EventMutationOutcome{}, err
	}
	return s.commitTournament(ctx, caller, competitionCommandID, competitionInput,
		func(competition *Competition, receipt CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error) {
			return s.events.AddTournament(ctx, addition, competition, receipt)
		})
}

// openEventCommand loads the Event a command changes, under current organiser
// authority. It reports a replay when the current revision of the Event is the
// one this very command committed, so that a retry after a lost response is not
// mistaken for a command that saw a stale Event.
func (s *EventService) openEventCommand(ctx context.Context, caller contract4competios.CallerContext, kind EventCommandKind, commandID, payloadHash string, id EventID, expectedVersion int64) (EventRecord, bool, error) {
	existing, err := s.events.GetEvent(ctx, id)
	if err != nil {
		return EventRecord{}, false, err
	}
	if err = s.authorizer.AuthorizeEventOrganiser(ctx, caller, existing.Event.OwnerSpaceID); err != nil {
		return EventRecord{}, false, err
	}
	if existing.Receipt.Kind == kind && existing.Receipt.CommandID == commandID {
		if existing.Receipt.PayloadHash != payloadHash {
			return EventRecord{}, false, ErrCommandConflict
		}
		return existing, true, nil
	}
	if existing.Event.Version != expectedVersion {
		return EventRecord{}, false, ErrEventStaleVersion
	}
	return existing, false, nil
}

// eventReceipts describes the Event and Tournament revisions of one command.
// A record that cannot be described gets an empty receipt, which the
// validators of every commit refuse.
func eventReceipts(kind EventCommandKind, commandID, payloadHash string, event *Event, tournament *Tournament, competition *Competition, at time.Time) (EventReceipt, TournamentReceipt) {
	eventReceipt, _ := NewEventReceipt(kind, commandID, payloadHash, event, at)
	tournamentReceipt, _ := NewTournamentReceipt(kind, commandID, payloadHash, tournament, competition, at)
	return eventReceipt, tournamentReceipt
}

// tournamentCommit writes a genesis Competition together with the Tournament
// it is mapped to.
type tournamentCommit func(*Competition, CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error)

// commitTournament commits a Tournament under the protected Competition
// creation authority and answers with the workspace of its Event.
func (s *EventService) commitTournament(ctx context.Context, caller contract4competios.CallerContext, competitionCommandID string, input NewCompetitionInput, commit tournamentCommit) (EventMutationOutcome, error) {
	adapter := &tournamentCreationAdapter{commit: commit}
	if _, _, err := s.creation.EnsureCompetitionUsingRepository(ctx, caller, competitionCommandID, input, adapter); err != nil {
		return EventMutationOutcome{}, err
	}
	workspace, err := s.organiserWorkspace(ctx, caller, adapter.event)
	return EventMutationOutcome{Workspace: workspace, Replayed: err == nil && !adapter.created}, err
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
	payloadHash := commandPayloadHash("publish-event", command)
	existing, replayed, err := s.openEventCommand(ctx, caller, EventCommandPublishEvent, command.CommandID, payloadHash, command.EventID, command.ExpectedEventVersion)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if replayed {
		workspace, err := s.workspace(ctx, existing, true)
		return EventMutationOutcome{Workspace: workspace, Replayed: true}, err
	}
	tournaments, err := s.events.ListEventTournaments(ctx, existing.Event.ID)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	if len(tournaments) != len(existing.Event.TournamentIDs) || len(tournaments) != len(command.ExpectedTournamentVersions) {
		return EventMutationOutcome{}, ErrEventStaleVersion
	}
	publishedAt := s.now().UTC()
	next := *existing.Event
	next.Lifecycle, next.Visibility = EventLifecyclePublished, VisibilityPublic
	next.Version, next.UpdatedAt = existing.Event.Version+1, publishedAt
	eventReceipt, _ := NewEventReceipt(EventCommandPublishEvent, command.CommandID, payloadHash, &next, publishedAt)
	transitions := make([]TournamentTransition, 0, len(tournaments))
	for _, record := range tournaments {
		expected, listed := command.ExpectedTournamentVersions[record.Tournament.ID]
		if !listed || record.Tournament.Version != expected {
			return EventMutationOutcome{}, ErrEventStaleVersion
		}
		competition, err := s.competitions.tournamentCompetition(ctx, record.Tournament, existing.Event.OwnerSpaceID)
		if err != nil {
			return EventMutationOutcome{}, err
		}
		published := *record.Tournament
		published.Lifecycle, published.Visibility = EventLifecyclePublished, VisibilityPublic
		published.Version, published.UpdatedAt = expected+1, publishedAt
		receipt, _ := NewTournamentReceipt(EventCommandPublishEvent, command.CommandID, payloadHash, &published, competition, publishedAt)
		transitions = append(transitions, TournamentTransition{ExpectedVersion: expected, Tournament: &published, Receipt: receipt})
	}
	sort.Slice(transitions, func(i, j int) bool { return transitions[i].Tournament.ID < transitions[j].Tournament.ID })
	publication := EventPublication{ExpectedEventVersion: command.ExpectedEventVersion, Event: &next, EventReceipt: eventReceipt, Tournaments: transitions}
	if err = ValidateEventPublication(publication); err != nil {
		return EventMutationOutcome{}, err
	}
	stored, _, created, err := s.events.PublishEvent(ctx, publication)
	if err != nil {
		return EventMutationOutcome{}, err
	}
	workspace, err := s.organiserWorkspace(ctx, caller, stored)
	return EventMutationOutcome{Workspace: workspace, Replayed: err == nil && !created}, err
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
	eventID, eventErr := s.identities.IssueEventID(ctx, command.CommandID)
	tournamentID, tournamentErr := s.identities.IssueTournamentID(ctx, command.CommandID)
	offerID, offerErr := s.identities.IssueParticipationOfferID(ctx, command.CommandID)
	if errors.Join(eventErr, tournamentErr, offerErr) != nil {
		return LegacyCompetitionMigrationOutcome{}, ErrInvalidEventRecord
	}
	eventPath := "/events/" + command.EventSlug
	aliases, err := canonicalMigrationAliases(command.LegacyAliases, competition.Visibility, eventPath, eventPath+"/tournaments/"+command.TournamentSlug)
	if err != nil {
		return LegacyCompetitionMigrationOutcome{}, err
	}
	payloadHash := commandPayloadHash("migrate-legacy-competition", struct {
		Command                MigrateLegacyCompetitionCommand
		CanonicalLegacyAliases []LegacyRouteAlias
	}{command, aliases})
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
	// The wrapper validation below refuses a kind or an offer that is missing.
	entryKind, _ := strictParticipantKindToContract(competition.ParticipantKind)
	// A migrated legacy Competition had no Competios offer, so it adopts the
	// only truthful one: an explicit free, direct offer. Charging for it later
	// requires a new offer, never an edit of this snapshot.
	price, mode, _ := NewParticipationOffer(offerID, 1, ParticipationOfferInput{Currency: "EUR", FulfilmentMode: contract4competios.RegistrationFulfilmentDirect})
	migratedAt := s.now().UTC()
	tournament := &Tournament{ID: tournamentID, EventID: eventID, CompetitionID: competition.ID, OwnerSpaceID: competition.OwnerSpaceID,
		Slug: command.TournamentSlug, Name: strings.TrimSpace(command.TournamentName), ActivityKey: activity.Key,
		ParticipantKind: entryKind, Price: price, FulfilmentMode: mode, Lifecycle: EventLifecycleDraft, Visibility: VisibilityUnlisted,
		Version: 1, CreatedAt: competition.CreatedAt, UpdatedAt: migratedAt}
	event := &Event{ID: eventID, OwnerSpaceID: competition.OwnerSpaceID, Slug: command.EventSlug, Name: strings.TrimSpace(command.EventName),
		Description: strings.TrimSpace(command.Description), Classification: classification, Lifecycle: EventLifecycleDraft,
		Visibility: VisibilityUnlisted, PrimaryTournamentID: tournamentID, TournamentIDs: []TournamentID{tournamentID},
		Version: 1, CreatedAt: competition.CreatedAt, UpdatedAt: migratedAt}
	eventReceipt, tournamentReceipt := eventReceipts(EventCommandLegacyWrapper, command.CommandID, payloadHash, event, tournament, competition, migratedAt)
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
	if err == nil && record.Event.CanonicalPath() != path {
		err = ErrEventNotFound
	}
	return record, err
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
	for _, record := range records {
		if record.Event.OwnerSpaceID != spaceID {
			return nil, ErrEventMappingConflict
		}
	}
	return s.workspaces(ctx, records, true)
}

// workspaces loads the workspace of each Event, in the order of their slugs.
func (s *EventService) workspaces(ctx context.Context, records []EventRecord, organiser bool) ([]EventWorkspace, error) {
	result := make([]EventWorkspace, 0, len(records))
	for _, record := range records {
		workspace, err := s.workspace(ctx, record, organiser)
		if err != nil {
			return nil, err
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
	for _, record := range records {
		if !publiclyAddressable(record.Event) {
			return nil, ErrEventMappingConflict
		}
	}
	return s.workspaces(ctx, records, false)
}

// publiclyAddressable reports whether anybody may know of the Event.
func publiclyAddressable(event *Event) bool {
	return event.Lifecycle == EventLifecyclePublished && event.Visibility == VisibilityPublic
}

// PublicEvent serves a cold canonical Event URL. A draft, unlisted or missing
// Event is deliberately indistinguishable.
func (s *EventService) PublicEvent(ctx context.Context, path string) (EventWorkspace, error) {
	record, err := s.eventAtCanonicalPath(ctx, path)
	if err != nil || !publiclyAddressable(record.Event) {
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
	if !validCanonicalTournamentPath(canonical) && !validCanonicalEventPath(canonical) {
		return PublicEventRoute{}, ErrEventNotFound
	}
	if s.servesPublicly(ctx, canonical) {
		return PublicEventRoute{CanonicalPath: canonical, Alias: canonical != path}, nil
	}
	return s.supersededEventRoute(ctx, canonical)
}

// servesPublicly reports whether a canonical Event or Tournament path resolves.
func (s *EventService) servesPublicly(ctx context.Context, path string) bool {
	var err error
	if validCanonicalTournamentPath(path) {
		_, _, err = s.PublicTournament(ctx, path)
	} else {
		_, err = s.PublicEvent(ctx, path)
	}
	return err == nil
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
	record, err := s.events.GetEventBySlug(ctx, strings.TrimPrefix(eventPath, "/events/"))
	if err != nil || record.Event.SupersededOneOffPath() != eventPath {
		return PublicEventRoute{}, ErrEventNotFound
	}
	canonical := record.Event.CanonicalPath() + suffix
	if !s.servesPublicly(ctx, canonical) {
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
	if err := s.authorizer.AuthorizeEventOrganiser(ctx, caller, record.Event.OwnerSpaceID); err != nil {
		return EventWorkspace{}, err
	}
	return s.workspace(ctx, record, true)
}

func (s *EventService) workspace(ctx context.Context, record EventRecord, organiser bool) (EventWorkspace, error) {
	if ValidateEventReceipt(record.Receipt, record.Event) != nil {
		return EventWorkspace{}, ErrInvalidEventRecord
	}
	result, err := loadEventWorkspace(ctx, s.events, s.competitions, record.Event)
	if err != nil {
		return EventWorkspace{}, err
	}
	for _, tournament := range result.Tournaments {
		if !organiser && (tournament.Tournament.Lifecycle != EventLifecyclePublished || tournament.Tournament.Visibility != VisibilityPublic) {
			return EventWorkspace{}, ErrEventNotFound
		}
	}
	return result, nil
}

// loadEventWorkspace loads every Tournament of an Event with its mapped
// Competition, in the order of their slugs, and refuses a closure whose parts
// do not agree.
func loadEventWorkspace(ctx context.Context, events EventRepository, competitions *Service, event *Event) (EventWorkspace, error) {
	records, err := events.ListEventTournaments(ctx, event.ID)
	if err != nil {
		return EventWorkspace{}, err
	}
	if len(records) != len(event.TournamentIDs) {
		return EventWorkspace{}, ErrEventMappingConflict
	}
	result := EventWorkspace{Event: *event, Tournaments: make([]TournamentWorkspace, 0, len(records))}
	for _, record := range records {
		if ValidateTournamentReceipt(record.Receipt, record.Tournament) != nil ||
			record.Tournament.EventID != event.ID || !event.HasTournament(record.Tournament.ID) {
			return EventWorkspace{}, ErrEventMappingConflict
		}
		competition, err := competitions.tournamentCompetition(ctx, record.Tournament, event.OwnerSpaceID)
		if err != nil {
			return EventWorkspace{}, err
		}
		result.Tournaments = append(result.Tournaments, TournamentWorkspace{Tournament: *record.Tournament,
			EventCanonicalPath: event.CanonicalPath(), Competition: competition})
	}
	sort.Slice(result.Tournaments, func(i, j int) bool {
		return result.Tournaments[i].Tournament.Slug < result.Tournaments[j].Tournament.Slug
	})
	return result, nil
}

// tournamentCompetition loads the Competition a Tournament is mapped to, which
// must belong to the owner of the Event.
func (s *Service) tournamentCompetition(ctx context.Context, tournament *Tournament, owner SpaceID) (*Competition, error) {
	competition, err := s.GetCompetition(ctx, tournament.CompetitionID)
	if err != nil || competition.ID != tournament.CompetitionID || competition.OwnerSpaceID != owner {
		return nil, ErrEventMappingConflict
	}
	return competition, nil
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
	if record.Tournament.EventID != eventID || !event.Event.HasTournament(tournamentID) {
		return TournamentWorkspace{}, "", ErrEventMappingConflict
	}
	competition, err := s.competitions.tournamentCompetition(ctx, record.Tournament, event.Event.OwnerSpaceID)
	if err != nil {
		return TournamentWorkspace{}, "", err
	}
	return TournamentWorkspace{Tournament: *record.Tournament, EventCanonicalPath: event.Event.CanonicalPath(), Competition: competition}, actor, nil
}

// changeTournament runs one organiser command on the Competition mapped to a
// Tournament. complete reports whether the command has everything but the
// reference; change returns whether the Competition had already seen it.
func (s *EventService) changeTournament(
	ctx context.Context,
	caller contract4competios.CallerContext,
	ref TournamentDeskRef,
	complete bool,
	change func(competition *Competition, actor string, now time.Time) (bool, error),
) (TournamentMutationOutcome, error) {
	workspace, actor, err := s.organiserTournament(ctx, caller, ref.EventID, ref.TournamentID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	if !complete || !validCommandID(ref.CommandID) || ref.ExpectedCompetitionVersion < 1 {
		return TournamentMutationOutcome{}, ErrInvalidCommand
	}
	replayed, err := change(workspace.Competition, actor, s.now().UTC())
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	workspace.Competition, err = s.competitions.tournamentCompetition(ctx, &workspace.Tournament, workspace.Tournament.OwnerSpaceID)
	if err != nil {
		return TournamentMutationOutcome{}, err
	}
	return TournamentMutationOutcome{Workspace: workspace, Replayed: replayed}, nil
}

func (s *EventService) OrganiserTournament(ctx context.Context, caller contract4competios.CallerContext, eventID EventID, tournamentID TournamentID) (TournamentWorkspace, error) {
	workspace, _, err := s.organiserTournament(ctx, caller, eventID, tournamentID)
	return workspace, err
}

func (s *EventService) EnrollTournament(ctx context.Context, caller contract4competios.CallerContext, command EnrollTournamentCommand) (TournamentMutationOutcome, error) {
	name := strings.TrimSpace(command.DisplayName)
	complete := command.EntryID != "" && command.ParticipantID != "" && validEventText(name, 1, 120)
	return s.changeTournament(ctx, caller, command.TournamentDeskRef, complete, func(competition *Competition, actor string, now time.Time) (bool, error) {
		entry := Entry{ID: command.EntryID, ParticipantID: command.ParticipantID, Kind: competition.ParticipantKind,
			Roster: append([]RosterMember(nil), command.Roster...), DisplayName: name, PublicDisplayName: command.PublicDisplayName,
			Acceptance: EntryAcceptance{ActorUserID: actor, ActorRole: "organiser",
				EvidenceID: TournamentEnrollmentEvidencePrefix + string(command.TournamentID), AcceptedAt: now}}
		outcome, err := s.competitions.EnrollAtVersion(ctx, competition.ID, command.CommandID, command.ExpectedCompetitionVersion, entry, now)
		return outcome.Replayed, err
	})
}

func (s *EventService) LockTournamentEnrollment(ctx context.Context, caller contract4competios.CallerContext, command LockTournamentEnrollmentCommand) (TournamentMutationOutcome, error) {
	return s.changeTournament(ctx, caller, command.TournamentDeskRef, true, func(competition *Competition, actor string, now time.Time) (bool, error) {
		seeding := SeedInput{Policy: command.Policy, RandomSeed: command.RandomSeed, AdminOrder: append([]EntryID(nil), command.AdminOrder...),
			RankingSnapshotID: command.RankingSnapshotID, ActorUserID: actor}
		outcome, err := s.competitions.LockEnrollmentAtVersion(ctx, competition.ID, command.CommandID, command.ExpectedCompetitionVersion, seeding, now)
		return outcome.Replayed, err
	})
}

func (s *EventService) ScheduleTournamentContest(ctx context.Context, caller contract4competios.CallerContext, command ScheduleTournamentContestCommand) (TournamentMutationOutcome, error) {
	return s.changeTournament(ctx, caller, command.TournamentDeskRef, command.ContestID != "", func(competition *Competition, _ string, now time.Time) (bool, error) {
		outcome, err := s.competitions.RequestSchedulingAtVersion(ctx, competition.ID, command.CommandID, command.ExpectedCompetitionVersion, command.ContestID, command.WindowStartsAt, command.WindowEndsAt, command.DeadlineAt, now)
		return outcome.Replayed, err
	})
}

func (s *EventService) ConfirmTournamentSchedule(ctx context.Context, caller contract4competios.CallerContext, command ConfirmTournamentScheduleCommand) (TournamentMutationOutcome, error) {
	complete := command.ContestID != "" && !command.StartsAt.IsZero()
	return s.changeTournament(ctx, caller, command.TournamentDeskRef, complete, func(competition *Competition, _ string, now time.Time) (bool, error) {
		outcome, err := s.competitions.ConfirmScheduleAtVersion(ctx, competition.ID, command.CommandID, command.ExpectedCompetitionVersion, command.ContestID, command.StartsAt, now)
		return outcome.Replayed, err
	})
}

func (s *EventService) RecordTournamentResult(ctx context.Context, caller contract4competios.CallerContext, command RecordTournamentResultCommand) (TournamentMutationOutcome, error) {
	complete := command.ResultID != "" && command.ContestID != ""
	return s.changeTournament(ctx, caller, command.TournamentDeskRef, complete, func(competition *Competition, actor string, now time.Time) (bool, error) {
		result := OrganiserContestResult{ID: command.ResultID, ContestID: command.ContestID, ActorUserID: actor,
			Placements: append([]Placement(nil), command.Placements...), RecordedAt: now}
		outcome, err := s.competitions.RecordOrganiserResultAtVersion(ctx, competition.ID, command.CommandID, command.ExpectedCompetitionVersion, result, now)
		return outcome.Replayed, err
	})
}

func (s *EventService) classification(ctx context.Context, input EventClassificationInput) (EventClassification, error) {
	return eventClassificationWithResolver(input, func(key string) (SportDescriptor, error) {
		return s.sports.ResolveSportDescriptor(ctx, key)
	})
}

// newTournament authors one Tournament wrapper plus the Competition input its
// immutable mapping will point at. The offer is authored here, never accepted.
func (s *EventService) newTournament(ctx context.Context, eventID EventID, commandID string, ownerSpaceID SpaceID, input EventTournamentInput, createdAt time.Time) (*Tournament, NewCompetitionInput, error) {
	if !validEventText(strings.TrimSpace(input.Name), 1, 120) || !validTournamentSlug(input.Slug) {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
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
	activity, err := s.activities.ResolveTournamentActivity(ctx, input.ActivityKey)
	if err != nil || !activity.Supports(input.EntryKind, input.Format) {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
	}
	tournamentID, tournamentErr := s.identities.IssueTournamentID(ctx, commandID)
	competitionID, competitionErr := s.identities.IssueCompetitionID(ctx, commandID)
	offerID, offerErr := s.identities.IssueParticipationOfferID(ctx, commandID)
	if errors.Join(tournamentErr, competitionErr, offerErr) != nil || IsDraftCompetitionID(competitionID) {
		return nil, NewCompetitionInput{}, ErrInvalidEventRecord
	}
	price, mode, err := NewParticipationOffer(offerID, 1, input.Price)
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

// tournamentCreationAdapter lets the protected Competition creation authority
// commit the Competition, the Event, the Tournament and their mapping in one
// transaction without bypassing authority reservation.
type tournamentCreationAdapter struct {
	commit  tournamentCommit
	event   EventRecord
	created bool
}

func (a *tournamentCreationAdapter) EnsureCompetitionCreation(_ context.Context, competition *Competition, receipt CompetitionCreationReceipt) (*Competition, bool, error) {
	event, tournament, stored, created, err := a.commit(competition, receipt)
	if err != nil {
		return nil, false, err
	}
	if tournament.Tournament.CompetitionID != competition.ID || stored.ID != competition.ID {
		return nil, false, ErrEventMappingConflict
	}
	a.event, a.created = event, created
	return stored, created, nil
}

// NewEventReceipt is the one place an Event receipt's checksum is computed.
// Repository conformance builds its fixtures through it rather than restating
// the checksum rule, so a suite can never certify a receipt shape the service
// would not produce.
func NewEventReceipt(kind EventCommandKind, commandID, payloadHash string, event *Event, committedAt time.Time) (EventReceipt, error) {
	// An Event without a checksum is refused with its receipt.
	checksum, _ := canonicalSHA256(event)
	receipt := EventReceipt{Kind: kind, CommandID: commandID, PayloadHash: payloadHash, EventID: event.ID,
		EventVersion: event.Version, EventChecksum: checksum, CommittedAt: committedAt}
	if err := ValidateEventReceipt(receipt, event); err != nil {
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
	tournamentChecksum, _ := canonicalSHA256(tournament)
	competitionChecksum, _ := canonicalSHA256(competition)
	receipt := TournamentReceipt{Kind: kind, CommandID: commandID, PayloadHash: payloadHash, EventID: tournament.EventID,
		TournamentID: tournament.ID, TournamentVersion: tournament.Version, TournamentChecksum: tournamentChecksum,
		CompetitionID: competition.ID, CompetitionVersion: competition.Version, CompetitionChecksum: competitionChecksum,
		CommittedAt: committedAt}
	if err := ValidateTournamentReceipt(receipt, tournament); err != nil {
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
	policy := RosterPolicy{}
	switch participantKind {
	case ParticipantKindPair:
		policy = RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}
	case ParticipantKindTeam:
		policy = RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 256}
	}
	return participantKind, policy, nil
}

func tournamentFormat(value string, capacity int) (Format, error) {
	if capacity < 2 || capacity > 256 {
		return Format{}, ErrInvalidEventRecord
	}
	switch value {
	case "single-elimination", string(FormatKindFixedKnockout), string(FormatKindByeCapableKnockoutV1):
		return Format{Kind: FormatKindByeCapableKnockoutV1, KnockoutRounds: bits.Len(uint(capacity - 1))}, nil
	case "round-robin":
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
