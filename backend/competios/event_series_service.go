package competios

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// SeriesSpaceAllocator is the trusted Space boundary that proposes the Space a
// new Series will be keyed by. Competios never invents a separate Series
// identity, so this is the only allocation the conversion performs, and it must
// be idempotent for one durable command ID: a retried conversion has to land on
// the same Series rather than a second one.
type SeriesSpaceAllocator interface {
	AllocateSeriesSpace(context.Context, string) (SeriesSpaceID, error)
}

// CommandDerivedSeriesSpaceAllocator is the default allocator, matching how
// every other Competios identity is issued: a domain-separated digest of the
// durable command ID, so a replay converges without a round trip and without
// any host capability being configured.
type CommandDerivedSeriesSpaceAllocator struct{}

const seriesSpaceIdentityDomain = "competios:series-space-id:v1"

func (CommandDerivedSeriesSpaceAllocator) AllocateSeriesSpace(_ context.Context, commandID string) (SeriesSpaceID, error) {
	value, err := derivedIdentity(seriesSpaceIdentityDomain, "srs", commandID)
	return SeriesSpaceID(value), err
}

var _ SeriesSpaceAllocator = CommandDerivedSeriesSpaceAllocator{}

// SeriesEditionRouteInput is the organiser's explicit season-or-no-season
// choice. Exactly one side may be filled: a complete season descriptor, or the
// Event's own non-seasonal segments. Leaving both empty is a rejected command
// rather than a silent default, because this choice is committed forever.
type SeriesEditionRouteInput struct {
	Season       *EventSeason
	PathSegments []string
}

// CreateSeriesFromEventCommand is the primary organiser action on a completed
// one-off Event page: use this Event as edition one of a new Series. The Series
// name and slug are organiser intent; the SeriesSpaceID is supplied by the
// trusted Space boundary and is never accepted from a browser.
type CreateSeriesFromEventCommand struct {
	CommandID            string
	EventID              EventID
	ExpectedEventVersion int64
	Slug                 string
	Name                 string
	ScoringPolicyID      SeriesScoringPolicyID
	ScoringPolicyVersion uint32
	Edition              SeriesEditionRouteInput
}

// AddEventToSeriesCommand is the secondary action: attach a completed one-off
// Event to a Series that already exists. It carries no scoring policy — the
// target Series's bound policy is used and cannot be selected or changed here.
type AddEventToSeriesCommand struct {
	CommandID             string
	SeriesSpaceID         SeriesSpaceID
	ExpectedSeriesVersion int64
	EventID               EventID
	ExpectedEventVersion  int64
	Edition               SeriesEditionRouteInput
}

// SeriesMutationOutcome carries the committed Series, the attachment receipt
// and the Event as it now stands. Replayed marks an identical retry that
// returned the original outcome without mutating anything.
type SeriesMutationOutcome struct {
	Series     EventSeries
	Attachment SeriesEditionAttachment
	Event      EventWorkspace
	Replayed   bool
}

// SeriesWorkspace is one Series with its editions oldest-route-first. Totals
// are the Series's own; an edition attached as historical contributed none.
type SeriesWorkspace struct {
	Series   EventSeries
	Editions []SeriesEditionAttachment
}

// EventSeriesService owns Series conversion. It composes the Event desk rather
// than duplicating it, so organiser authority, Event loading and the mapped
// Competition closure are resolved by exactly one implementation.
type EventSeriesService struct {
	events *EventService
	series EventSeriesRepository
	spaces SeriesSpaceAllocator
	now    func() time.Time
}

func NewEventSeriesService(events *EventService, series EventSeriesRepository, spaces SeriesSpaceAllocator, now func() time.Time) (*EventSeriesService, error) {
	if events == nil || series == nil {
		return nil, ErrPortNotConfigured
	}
	if spaces == nil {
		spaces = CommandDerivedSeriesSpaceAllocator{}
	}
	if now == nil {
		now = time.Now
	}
	service := &EventSeriesService{events: events, series: series, spaces: spaces, now: now}
	// The Event desk serves recurring edition URLs through this repository's
	// route index. Wiring it here means a host cannot configure Series
	// conversion and still leave every edition path unresolvable.
	events.editions = series
	return service, nil
}

// SeriesScoringPolicies exposes the published catalogue the conversion form
// offers. It is a pure read of Competios-owned definitions.
func (s *EventSeriesService) SeriesScoringPolicies() []SeriesScoringPolicy {
	return SeriesScoringPolicies()
}

// CreateSeriesFromEvent commits, in one transaction, a Series keyed by its
// allocated Space, this unchanged Event attached as edition one, its immutable
// season/route vocabulary and exact totals seeded once from the Event's
// completed results. Event, Tournament and Competition identities and history
// are untouched: the only Event field group that changes is the assignment.
func (s *EventSeriesService) CreateSeriesFromEvent(ctx context.Context, caller contract4competios.CallerContext, command CreateSeriesFromEventCommand) (SeriesMutationOutcome, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return SeriesMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || ValidateEventID(command.EventID) != nil ||
		command.ExpectedEventVersion < 1 || !validSeriesSlug(command.Slug) ||
		!validEventText(strings.TrimSpace(command.Name), 1, 120) {
		return SeriesMutationOutcome{}, ErrInvalidSeriesCommand
	}
	season, segments, err := command.Edition.resolve()
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	policy, err := ResolveSeriesScoringPolicy(command.ScoringPolicyID, command.ScoringPolicyVersion)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	payloadHash := commandPayloadHash("create-series-from-event", command)
	current, workspace, err := s.attachmentSource(ctx, caller, command.EventID)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	outcome, handled, err := s.replayedAttachment(ctx, caller, EventCommandCreateSeriesFromEvent, command.CommandID, payloadHash, current)
	if handled || err != nil {
		return outcome, err
	}
	if current.Event.Version != command.ExpectedEventVersion {
		return SeriesMutationOutcome{}, ErrEventStaleVersion
	}
	if err = ValidateEventIsTerminallyCompleted(current.Event, workspace.Tournaments); err != nil {
		return SeriesMutationOutcome{}, err
	}
	spaceID, err := s.spaces.AllocateSeriesSpace(ctx, command.CommandID)
	if err != nil || !validSeriesSpaceID(spaceID) {
		return SeriesMutationOutcome{}, ErrInvalidSeriesRecord
	}
	attachedAt := s.now().UTC()
	next, contribution, err := attachEdition(current.Event, workspace.Tournaments, policy, spaceID, command.Slug, season, segments, SeriesTotalsSeededFirstEdition, attachedAt)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	// The store validates the whole creation, so it refuses totals that could
	// not be seeded.
	totals, _ := ApplySeriesContribution(nil, contribution)
	// A Series created from an unlisted Event stays unlisted: conversion is not
	// a publication, and it may not widen the audience of what it converts.
	series := &EventSeries{SeriesSpaceID: spaceID, OwnerSpaceID: current.Event.OwnerSpaceID, Slug: command.Slug,
		Name: strings.TrimSpace(command.Name), Visibility: current.Event.Visibility, ScoringPolicy: contribution.Policy,
		Totals: totals, EditionEventIDs: []EventID{next.ID}, Version: 1, CreatedAt: attachedAt, UpdatedAt: attachedAt}
	creation := SeriesCreationFromEvent{Series: series, ExpectedEventVersion: command.ExpectedEventVersion, Event: next}
	creation.SeriesReceipt, creation.EventReceipt, creation.Attachment = attachmentReceipts(
		EventCommandCreateSeriesFromEvent, command.CommandID, payloadHash, series, next, contribution, attachedAt)
	seriesRecord, eventRecord, attachment, created, err := s.series.CreateSeriesFromEvent(ctx, creation)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	return s.outcome(ctx, caller, seriesRecord, eventRecord, attachment, !created)
}

// AddEventToSeries attaches a completed one-off Event to an existing Series as
// a historical edition. It appends the edition and leaves the Series's
// pre-existing totals byte-for-byte unchanged: the exclusion covers this
// Event's whole contribution forever, not only the results visible now.
func (s *EventSeriesService) AddEventToSeries(ctx context.Context, caller contract4competios.CallerContext, command AddEventToSeriesCommand) (SeriesMutationOutcome, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return SeriesMutationOutcome{}, err
	}
	if !validCommandID(command.CommandID) || ValidateEventID(command.EventID) != nil ||
		command.ExpectedEventVersion < 1 || command.ExpectedSeriesVersion < 1 || !validSeriesSpaceID(command.SeriesSpaceID) {
		return SeriesMutationOutcome{}, ErrInvalidSeriesCommand
	}
	season, segments, err := command.Edition.resolve()
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	payloadHash := commandPayloadHash("add-event-to-series", command)
	current, workspace, err := s.attachmentSource(ctx, caller, command.EventID)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	stored, err := s.series.GetEventSeries(ctx, command.SeriesSpaceID)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	// Authority over the Event is not authority over the Series it joins, so
	// the target Series's own owning Space is authorised separately.
	if err = s.events.authorizer.AuthorizeEventOrganiser(ctx, caller, stored.Series.OwnerSpaceID); err != nil {
		return SeriesMutationOutcome{}, err
	}
	outcome, handled, err := s.replayedAttachment(ctx, caller, EventCommandAddEventToSeries, command.CommandID, payloadHash, current)
	if handled || err != nil {
		return outcome, err
	}
	if current.Event.Version != command.ExpectedEventVersion {
		return SeriesMutationOutcome{}, ErrEventStaleVersion
	}
	if stored.Series.Version != command.ExpectedSeriesVersion {
		return SeriesMutationOutcome{}, ErrSeriesStaleVersion
	}
	if err = ValidateEventIsTerminallyCompleted(current.Event, workspace.Tournaments); err != nil {
		return SeriesMutationOutcome{}, err
	}
	// The target's bound policy governs. Re-resolving it proves the published
	// definition still checksums to what this Series was created under.
	policy, err := ResolveSeriesScoringPolicyRef(stored.Series.ScoringPolicy)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	attachedAt := s.now().UTC()
	// The delta is derived and receipted even though it is excluded, so an
	// excluded historical edition stays auditable without ever being applied.
	next, contribution, err := attachEdition(current.Event, workspace.Tournaments, policy, stored.Series.SeriesSpaceID, stored.Series.Slug,
		season, segments, SeriesTotalsExcludedHistorical, attachedAt)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	series := *stored.Series
	series.EditionEventIDs = append(append([]EventID(nil), series.EditionEventIDs...), next.ID)
	slices.Sort(series.EditionEventIDs)
	series.Version, series.UpdatedAt = stored.Series.Version+1, attachedAt
	addition := SeriesEditionAddition{ExpectedSeriesVersion: command.ExpectedSeriesVersion, Series: &series,
		ExpectedEventVersion: command.ExpectedEventVersion, Event: next}
	addition.SeriesReceipt, addition.EventReceipt, addition.Attachment = attachmentReceipts(
		EventCommandAddEventToSeries, command.CommandID, payloadHash, &series, next, contribution, attachedAt)
	seriesRecord, eventRecord, attachment, created, err := s.series.AttachEventToSeries(ctx, addition)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	return s.outcome(ctx, caller, seriesRecord, eventRecord, attachment, !created)
}

// OrganiserSeries loads one Series and its editions under current authority
// over the Series's own owning Space.
func (s *EventSeriesService) OrganiserSeries(ctx context.Context, caller contract4competios.CallerContext, id SeriesSpaceID) (SeriesWorkspace, error) {
	if _, err := authenticatedActor(caller); err != nil {
		return SeriesWorkspace{}, contract4competios.ErrNotFound
	}
	record, err := s.series.GetEventSeries(ctx, id)
	if err != nil {
		return SeriesWorkspace{}, err
	}
	if err = s.events.authorizer.AuthorizeEventOrganiser(ctx, caller, record.Series.OwnerSpaceID); err != nil {
		return SeriesWorkspace{}, err
	}
	return s.workspace(ctx, record)
}

// PublicSeries serves a cold /events/:seriesSlug URL. An unlisted or missing
// Series is deliberately indistinguishable.
func (s *EventSeriesService) PublicSeries(ctx context.Context, path string) (SeriesWorkspace, error) {
	if !validCanonicalSeriesPath(path) {
		return SeriesWorkspace{}, ErrSeriesNotFound
	}
	record, err := s.series.GetEventSeriesBySlug(ctx, strings.TrimPrefix(path, seriesPathPrefix))
	if err != nil || record.Series.Visibility != VisibilityPublic {
		return SeriesWorkspace{}, ErrSeriesNotFound
	}
	return s.workspace(ctx, record)
}

func (s *EventSeriesService) workspace(ctx context.Context, record EventSeriesRecord) (SeriesWorkspace, error) {
	if ValidateEventSeriesReceipt(record.Receipt, record.Series) != nil {
		return SeriesWorkspace{}, ErrInvalidSeriesRecord
	}
	editions, err := s.series.ListEventSeriesEditions(ctx, record.Series.SeriesSpaceID)
	if err != nil {
		return SeriesWorkspace{}, err
	}
	if len(editions) != len(record.Series.EditionEventIDs) {
		return SeriesWorkspace{}, ErrInvalidSeriesRecord
	}
	for _, edition := range editions {
		if edition.SeriesSpaceID != record.Series.SeriesSpaceID || !record.Series.HasEdition(edition.EventID) {
			return SeriesWorkspace{}, ErrInvalidSeriesRecord
		}
	}
	return SeriesWorkspace{Series: *record.Series, Editions: editions}, nil
}

// attachmentSource loads the exact Event revision a conversion will act on,
// under current organiser authority, together with every mapped Competition
// the completion gate and the totals derivation both read.
func (s *EventSeriesService) attachmentSource(ctx context.Context, caller contract4competios.CallerContext, id EventID) (EventRecord, EventWorkspace, error) {
	record, err := s.events.events.GetEvent(ctx, id)
	if err != nil {
		return EventRecord{}, EventWorkspace{}, err
	}
	workspace, err := s.events.organiserWorkspace(ctx, caller, record)
	return record, workspace, err
}

// replayedAttachment consults the durable (Event → attachment) index before any
// version fence, which is what makes both answers possible at once: an
// identical retry of the original command returns its committed outcome, while
// every other command for an already attached Event — a same-Series
// reattachment, a cross-Series move, a season change, a route reassignment or a
// reused command ID carrying a different payload — is refused as final.
func (s *EventSeriesService) replayedAttachment(
	ctx context.Context,
	caller contract4competios.CallerContext,
	kind EventCommandKind,
	commandID, payloadHash string,
	event EventRecord,
) (SeriesMutationOutcome, bool, error) {
	attachment, err := s.series.GetEventSeriesAttachment(ctx, event.Event.ID)
	if errors.Is(err, ErrSeriesNotFound) {
		return SeriesMutationOutcome{}, false, nil
	}
	if err != nil {
		return SeriesMutationOutcome{}, false, err
	}
	if attachment.Kind != kind || attachment.CommandID != commandID || attachment.PayloadHash != payloadHash {
		return SeriesMutationOutcome{}, false, ErrSeriesAssignmentFinal
	}
	series, err := s.series.GetEventSeries(ctx, attachment.SeriesSpaceID)
	if err != nil {
		return SeriesMutationOutcome{}, false, err
	}
	outcome, err := s.outcome(ctx, caller, series, event, attachment, true)
	return outcome, err == nil, err
}

// attachmentReceipts builds the three records one attachment commits together.
// They are authored in one place so a Series receipt, an Event receipt and an
// attachment can never disagree about the command, its payload or the exact
// revisions. A record that cannot be described gets an empty receipt, which
// the store refuses.
func attachmentReceipts(
	kind EventCommandKind,
	commandID, payloadHash string,
	series *EventSeries,
	event *Event,
	contribution SeriesContribution,
	attachedAt time.Time,
) (EventSeriesReceipt, EventReceipt, SeriesEditionAttachment) {
	seriesReceipt, _ := NewEventSeriesReceipt(kind, commandID, payloadHash, series, attachedAt)
	eventReceipt, _ := NewEventReceipt(kind, commandID, payloadHash, event, attachedAt)
	attachment, _ := NewSeriesEditionAttachment(kind, commandID, payloadHash, series, event, contribution, attachedAt)
	return seriesReceipt, eventReceipt, attachment
}

func (s *EventSeriesService) outcome(
	ctx context.Context,
	caller contract4competios.CallerContext,
	series EventSeriesRecord,
	event EventRecord,
	attachment SeriesEditionAttachment,
	replayed bool,
) (SeriesMutationOutcome, error) {
	if ValidateEventSeriesReceipt(series.Receipt, series.Series) != nil ||
		ValidateSeriesEditionAttachment(attachment, event.Event) != nil ||
		!series.Series.HasEdition(event.Event.ID) {
		return SeriesMutationOutcome{}, ErrInvalidSeriesRecord
	}
	workspace, err := s.events.organiserWorkspace(ctx, caller, event)
	if err != nil {
		return SeriesMutationOutcome{}, err
	}
	return SeriesMutationOutcome{Series: *series.Series, Attachment: attachment, Event: workspace, Replayed: replayed}, nil
}

// resolve turns the organiser's explicit choice into the one representation the
// Event stores. Both sides filled, or neither, is a rejected command: the
// choice is committed forever, so it may not be guessed.
func (value SeriesEditionRouteInput) resolve() (*EventSeason, []string, error) {
	switch {
	case value.Season != nil && len(value.PathSegments) == 0:
		season := *value.Season
		season.Label = strings.TrimSpace(season.Label)
		season.PathSegments = append([]string(nil), value.Season.PathSegments...)
		if err := validateEventSeason(&season); err != nil {
			return nil, nil, ErrInvalidSeriesCommand
		}
		return &season, nil, nil
	case value.Season == nil && len(value.PathSegments) > 0:
		segments := append([]string(nil), value.PathSegments...)
		if !validEditionPathSegments(segments) {
			return nil, nil, ErrInvalidSeriesCommand
		}
		return nil, segments, nil
	default:
		return nil, nil, ErrInvalidSeriesCommand
	}
}

// attachEdition is the one place the write-once assignment is written onto an
// Event. Everything else about the Event — its ID, slug, name, classification,
// lifecycle, visibility and Tournament membership — is carried through
// unchanged, which is what preserves the converted Event's history. It also
// derives what the new edition contributes under the policy of the Series.
func attachEdition(
	current *Event,
	tournaments []TournamentWorkspace,
	policy SeriesScoringPolicy,
	spaceID SeriesSpaceID,
	slug string,
	season *EventSeason,
	segments []string,
	disposition SeriesTotalsDisposition,
	attachedAt time.Time,
) (*Event, SeriesContribution, error) {
	next := *current
	next.SeriesSpaceID, next.SeriesSlug = spaceID, slug
	next.Season, next.EditionPathSegments = season, segments
	next.SeriesTotalsDisposition, next.SeriesAttachedAt = disposition, attachedAt
	next.Version, next.UpdatedAt = current.Version+1, attachedAt
	if err := ValidateEventSeriesAttachmentAppliesOnce(current, &next); err != nil {
		return nil, SeriesContribution{}, err
	}
	contribution, err := DeriveSeriesContribution(policy, &next, tournaments, disposition)
	return &next, contribution, err
}

// seriesPathPrefix is spelled once because the Series landing page shares the
// /events/ namespace with the Events and editions it indexes.
const seriesPathPrefix = "/events/"

func validCanonicalSeriesPath(value string) bool {
	return strings.HasPrefix(value, seriesPathPrefix) && validSeriesSlug(strings.TrimPrefix(value, seriesPathPrefix))
}
