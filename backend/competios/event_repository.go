package competios

import (
	"context"
	"strings"
	"time"
)

// EventCommandKind names the durable business command a receipt completes.
// It is stored so a replay can prove it is resuming the same command shape
// rather than a different mutation that happens to reuse the command ID.
type EventCommandKind string

const (
	EventCommandCreateEvent           EventCommandKind = "create-event"
	EventCommandAddTournament         EventCommandKind = "add-tournament"
	EventCommandPublishEvent          EventCommandKind = "publish-event"
	EventCommandLegacyWrapper         EventCommandKind = "legacy-competition-wrapper"
	EventCommandCreateSeriesFromEvent EventCommandKind = "create-series-from-event"
	EventCommandAddEventToSeries      EventCommandKind = "add-event-to-series"
)

// EventReceipt is the small durable coordination receipt for one Event
// mutation. It binds the command, its payload fingerprint and the exact
// committed Event revision; it copies no Event or Competition state.
type EventReceipt struct {
	Kind          EventCommandKind `json:"kind"`
	CommandID     string           `json:"commandID"`
	PayloadHash   string           `json:"payloadHash"`
	EventID       EventID          `json:"eventId"`
	EventVersion  int64            `json:"eventVersion"`
	EventChecksum string           `json:"eventChecksum"`
	CommittedAt   time.Time        `json:"committedAt"`
}

// TournamentReceipt additionally binds the mapped Competition revision, so a
// replay can prove the wrapper still points at the same unchanged authority.
type TournamentReceipt struct {
	Kind                EventCommandKind `json:"kind"`
	CommandID           string           `json:"commandID"`
	PayloadHash         string           `json:"payloadHash"`
	EventID             EventID          `json:"eventId"`
	TournamentID        TournamentID     `json:"tournamentId"`
	TournamentVersion   int64            `json:"tournamentVersion"`
	TournamentChecksum  string           `json:"tournamentChecksum"`
	CompetitionID       CompetitionID    `json:"competitionId"`
	CompetitionVersion  int64            `json:"competitionVersion"`
	CompetitionChecksum string           `json:"competitionChecksum"`
	CommittedAt         time.Time        `json:"committedAt"`
}

type EventRecord struct {
	Event   *Event       `json:"event"`
	Receipt EventReceipt `json:"receipt"`
}

type TournamentRecord struct {
	Tournament *Tournament       `json:"tournament"`
	Receipt    TournamentReceipt `json:"receipt"`
}

// EventCreation commits an Event, its separately allocated primary Tournament,
// the bidirectional Tournament↔Competition mapping and the genesis Competition
// in one transaction. No calendar Happening participates.
type EventCreation struct {
	Event             *Event
	EventReceipt      EventReceipt
	PrimaryTournament *Tournament
	TournamentReceipt TournamentReceipt
}

// TournamentAddition carries the next Event revision with the new Tournament
// appended, fenced on the exact observed Event version.
type TournamentAddition struct {
	ExpectedEventVersion int64
	Event                *Event
	EventReceipt         EventReceipt
	Tournament           *Tournament
	TournamentReceipt    TournamentReceipt
}

type TournamentTransition struct {
	ExpectedVersion int64
	Tournament      *Tournament
	Receipt         TournamentReceipt
}

// EventPublication flips the Event and every one of its Tournaments to the
// published, publicly addressable revision under one version fence each.
type EventPublication struct {
	ExpectedEventVersion int64
	Event                *Event
	EventReceipt         EventReceipt
	Tournaments          []TournamentTransition
}

// LegacyRouteAlias is the visibility-preserving permanent redirect reservation
// carried by migration. Competios stores the immutable receipt evidence; an
// alias is never mutation authority.
type LegacyRouteAlias struct {
	Path          string     `json:"path"`
	CanonicalPath string     `json:"canonicalPath"`
	Visibility    Visibility `json:"visibility"`
}

// LegacyCompetitionWrapperReceipt is the durable, idempotent phase-completion
// receipt for adopting one unchanged Competition into new Event/Tournament
// wrappers. Nothing about the Competition, its Entries, results or audit
// history is copied, rewritten or re-keyed.
type LegacyCompetitionWrapperReceipt struct {
	CommandID           string             `json:"commandID"`
	PayloadHash         string             `json:"payloadHash"`
	CompetitionID       CompetitionID      `json:"competitionId"`
	CompetitionVersion  int64              `json:"competitionVersion"`
	CompetitionChecksum string             `json:"competitionChecksum"`
	EventID             EventID            `json:"eventId"`
	TournamentID        TournamentID       `json:"tournamentId"`
	EventChecksum       string             `json:"eventChecksum"`
	TournamentChecksum  string             `json:"tournamentChecksum"`
	TargetVisibility    Visibility         `json:"targetVisibility"`
	LegacyAliases       []LegacyRouteAlias `json:"legacyAliases"`
	MigratedAt          time.Time          `json:"migratedAt"`
}

type LegacyCompetitionWrapper struct {
	Event             *Event
	EventReceipt      EventReceipt
	Tournament        *Tournament
	TournamentReceipt TournamentReceipt
	Competition       *Competition
	Receipt           LegacyCompetitionWrapperReceipt
}

// EventRepository owns Event/Tournament persistence and every mapping
// invariant. Real and fake implementations run the same conformance suite:
// an Event may not be written through a Tournament key, a Tournament may not
// be mapped twice, a Competition may not be adopted twice, a mapping may not
// be remapped, a primary Tournament may not live outside its Event, and a
// public projection may not expose a draft.
type EventRepository interface {
	// CreateEvent is atomic across the Event, its primary Tournament, the
	// mapping and the genesis Competition. It returns created=false when the
	// same command already committed an identical result.
	CreateEvent(context.Context, EventCreation, *Competition, CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error)
	AddTournament(context.Context, TournamentAddition, *Competition, CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error)
	PublishEvent(context.Context, EventPublication) (EventRecord, []TournamentRecord, bool, error)
	EnsureLegacyCompetitionWrapper(context.Context, LegacyCompetitionWrapper) (EventRecord, TournamentRecord, *Competition, LegacyCompetitionWrapperReceipt, bool, error)
	GetLegacyCompetitionWrapper(context.Context, CompetitionID) (LegacyCompetitionWrapperReceipt, error)
	GetEvent(context.Context, EventID) (EventRecord, error)
	GetEventBySlug(context.Context, string) (EventRecord, error)
	GetTournament(context.Context, TournamentID) (TournamentRecord, error)
	GetTournamentByCompetition(context.Context, CompetitionID) (TournamentRecord, error)
	ListEventTournaments(context.Context, EventID) ([]TournamentRecord, error)
	ListEventsByOwner(context.Context, SpaceID) ([]EventRecord, error)
	ListPublishedEvents(context.Context) ([]EventRecord, error)
}

func ValidateEventReceipt(receipt EventReceipt, event *Event) error {
	if ValidateEvent(event) != nil || !validCommandID(receipt.CommandID) || !validPayloadHash(receipt.PayloadHash) ||
		receipt.EventID != event.ID || receipt.EventVersion != event.Version || !validCanonicalSHA256(receipt.EventChecksum) ||
		receipt.CommittedAt.IsZero() || !validEventCommandKind(receipt.Kind) {
		return ErrInvalidEventRecord
	}
	checksum, err := canonicalSHA256(event)
	if err != nil || checksum != receipt.EventChecksum {
		return ErrInvalidEventRecord
	}
	return nil
}

func ValidateTournamentReceipt(receipt TournamentReceipt, tournament *Tournament) error {
	if ValidateTournament(tournament) != nil || !validCommandID(receipt.CommandID) || !validPayloadHash(receipt.PayloadHash) ||
		receipt.EventID != tournament.EventID || receipt.TournamentID != tournament.ID ||
		receipt.TournamentVersion != tournament.Version || receipt.CompetitionID != tournament.CompetitionID ||
		receipt.CompetitionVersion < 1 || !validCanonicalSHA256(receipt.CompetitionChecksum) ||
		!validCanonicalSHA256(receipt.TournamentChecksum) || receipt.CommittedAt.IsZero() || !validEventCommandKind(receipt.Kind) {
		return ErrInvalidEventRecord
	}
	checksum, err := canonicalSHA256(tournament)
	if err != nil || checksum != receipt.TournamentChecksum {
		return ErrInvalidEventRecord
	}
	return nil
}

// ValidateEventCreation proves the complete cross-record closure before any
// repository writes: one Event at version one, one primary Tournament that
// belongs to it, and the same command binding both.
func ValidateEventCreation(value EventCreation) error {
	if ValidateEventReceipt(value.EventReceipt, value.Event) != nil ||
		ValidateTournamentReceipt(value.TournamentReceipt, value.PrimaryTournament) != nil ||
		value.EventReceipt.Kind != EventCommandCreateEvent || value.TournamentReceipt.Kind != EventCommandCreateEvent ||
		value.EventReceipt.CommandID != value.TournamentReceipt.CommandID ||
		value.Event.Version != 1 || value.PrimaryTournament.Version != 1 ||
		value.PrimaryTournament.EventID != value.Event.ID || value.Event.PrimaryTournamentID != value.PrimaryTournament.ID ||
		len(value.Event.TournamentIDs) != 1 || value.Event.TournamentIDs[0] != value.PrimaryTournament.ID ||
		value.PrimaryTournament.OwnerSpaceID != value.Event.OwnerSpaceID ||
		value.Event.Lifecycle != EventLifecycleDraft || value.PrimaryTournament.Lifecycle != EventLifecycleDraft ||
		value.TournamentReceipt.CompetitionVersion != 1 {
		return ErrInvalidEventRecord
	}
	return nil
}

func ValidateTournamentAddition(value TournamentAddition) error {
	if ValidateEventReceipt(value.EventReceipt, value.Event) != nil ||
		ValidateTournamentReceipt(value.TournamentReceipt, value.Tournament) != nil ||
		value.EventReceipt.Kind != EventCommandAddTournament || value.TournamentReceipt.Kind != EventCommandAddTournament ||
		value.EventReceipt.CommandID != value.TournamentReceipt.CommandID ||
		value.ExpectedEventVersion < 1 || value.Event.Version != value.ExpectedEventVersion+1 ||
		value.Tournament.Version != 1 || value.Tournament.EventID != value.Event.ID ||
		!value.Event.HasTournament(value.Tournament.ID) || len(value.Event.TournamentIDs) < 2 ||
		value.Event.PrimaryTournamentID == value.Tournament.ID ||
		value.Tournament.OwnerSpaceID != value.Event.OwnerSpaceID ||
		value.Tournament.Lifecycle != value.Event.Lifecycle || value.TournamentReceipt.CompetitionVersion != 1 {
		return ErrInvalidEventRecord
	}
	return nil
}

func ValidateEventPublication(value EventPublication) error {
	if ValidateEventReceipt(value.EventReceipt, value.Event) != nil || value.EventReceipt.Kind != EventCommandPublishEvent ||
		value.ExpectedEventVersion < 1 || value.Event.Version != value.ExpectedEventVersion+1 ||
		value.Event.Lifecycle != EventLifecyclePublished || value.Event.Visibility != VisibilityPublic ||
		len(value.Tournaments) != len(value.Event.TournamentIDs) {
		return ErrInvalidEventRecord
	}
	seen := make(map[TournamentID]struct{}, len(value.Tournaments))
	for _, transition := range value.Tournaments {
		tournament := transition.Tournament
		if ValidateTournamentReceipt(transition.Receipt, tournament) != nil || transition.Receipt.Kind != EventCommandPublishEvent ||
			transition.Receipt.CommandID != value.EventReceipt.CommandID || transition.ExpectedVersion < 1 ||
			tournament.Version != transition.ExpectedVersion+1 || tournament.EventID != value.Event.ID ||
			!value.Event.HasTournament(tournament.ID) || tournament.Lifecycle != EventLifecyclePublished ||
			tournament.Visibility != VisibilityPublic {
			return ErrInvalidEventRecord
		}
		if _, duplicate := seen[tournament.ID]; duplicate {
			return ErrInvalidEventRecord
		}
		seen[tournament.ID] = struct{}{}
	}
	return nil
}

func ValidateLegacyCompetitionWrapper(value LegacyCompetitionWrapper) error {
	if value.Competition == nil || value.Competition.Validate() != nil ||
		ValidateEventReceipt(value.EventReceipt, value.Event) != nil ||
		ValidateTournamentReceipt(value.TournamentReceipt, value.Tournament) != nil ||
		value.EventReceipt.Kind != EventCommandLegacyWrapper || value.TournamentReceipt.Kind != EventCommandLegacyWrapper ||
		value.EventReceipt.CommandID != value.TournamentReceipt.CommandID ||
		value.Event.Version != 1 || value.Tournament.Version != 1 ||
		value.Tournament.EventID != value.Event.ID || value.Event.PrimaryTournamentID != value.Tournament.ID ||
		len(value.Event.TournamentIDs) != 1 || value.Tournament.CompetitionID != value.Competition.ID ||
		value.Event.OwnerSpaceID != value.Competition.OwnerSpaceID || value.Tournament.OwnerSpaceID != value.Competition.OwnerSpaceID ||
		value.Event.Lifecycle != EventLifecycleDraft || value.Tournament.Lifecycle != EventLifecycleDraft ||
		ValidateLegacyCompetitionWrapperReceipt(value.Receipt) != nil {
		return ErrInvalidEventRecord
	}
	competitionChecksum, err := canonicalSHA256(value.Competition)
	if err != nil || competitionChecksum != value.Receipt.CompetitionChecksum ||
		competitionChecksum != value.TournamentReceipt.CompetitionChecksum ||
		value.TournamentReceipt.CompetitionVersion != value.Competition.Version {
		return ErrInvalidEventRecord
	}
	if value.Receipt.CommandID != value.EventReceipt.CommandID || value.Receipt.PayloadHash != value.EventReceipt.PayloadHash ||
		value.Receipt.CompetitionID != value.Competition.ID || value.Receipt.CompetitionVersion != value.Competition.Version ||
		value.Receipt.EventID != value.Event.ID || value.Receipt.TournamentID != value.Tournament.ID ||
		value.Receipt.EventChecksum != value.EventReceipt.EventChecksum ||
		value.Receipt.TournamentChecksum != value.TournamentReceipt.TournamentChecksum ||
		value.Receipt.TargetVisibility != value.Competition.Visibility {
		return ErrInvalidEventRecord
	}
	for _, alias := range value.Receipt.LegacyAliases {
		if alias.CanonicalPath != value.Event.CanonicalPath() && alias.CanonicalPath != value.Tournament.CanonicalPathUnder(value.Event.CanonicalPath()) {
			return ErrInvalidEventRecord
		}
	}
	return nil
}

func ValidateLegacyCompetitionWrapperReceipt(value LegacyCompetitionWrapperReceipt) error {
	if !validCommandID(value.CommandID) || !validPayloadHash(value.PayloadHash) || ValidateCompetitionID(value.CompetitionID) != nil ||
		value.CompetitionVersion < 1 || !validCanonicalSHA256(value.CompetitionChecksum) ||
		ValidateEventID(value.EventID) != nil || ValidateTournamentID(value.TournamentID) != nil ||
		!validCanonicalSHA256(value.EventChecksum) || !validCanonicalSHA256(value.TournamentChecksum) ||
		!validEventVisibility(value.TargetVisibility) || value.MigratedAt.IsZero() ||
		len(value.LegacyAliases) < 1 || len(value.LegacyAliases) > 16 {
		return ErrInvalidEventRecord
	}
	previous := ""
	for _, alias := range value.LegacyAliases {
		if !validLegacyRouteAlias(alias) || alias.Visibility != value.TargetVisibility || alias.Path <= previous {
			return ErrInvalidEventRecord
		}
		previous = alias.Path
	}
	return nil
}

func CloneEventReceipt(value EventReceipt) EventReceipt { return value }

func CloneTournamentReceipt(value TournamentReceipt) TournamentReceipt { return value }

func CloneLegacyCompetitionWrapperReceipt(value LegacyCompetitionWrapperReceipt) LegacyCompetitionWrapperReceipt {
	value.LegacyAliases = append([]LegacyRouteAlias(nil), value.LegacyAliases...)
	return value
}

func EventReceiptsEqual(left, right EventReceipt) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func TournamentReceiptsEqual(left, right TournamentReceipt) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func LegacyCompetitionWrapperReceiptsEqual(left, right LegacyCompetitionWrapperReceipt) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func CloneEventRecord(value EventRecord) (EventRecord, error) {
	event, err := CloneEvent(value.Event)
	if err != nil {
		return EventRecord{}, err
	}
	return EventRecord{Event: event, Receipt: CloneEventReceipt(value.Receipt)}, nil
}

func CloneTournamentRecord(value TournamentRecord) (TournamentRecord, error) {
	tournament, err := CloneTournament(value.Tournament)
	if err != nil {
		return TournamentRecord{}, err
	}
	return TournamentRecord{Tournament: tournament, Receipt: CloneTournamentReceipt(value.Receipt)}, nil
}

func validEventCommandKind(value EventCommandKind) bool {
	switch value {
	case EventCommandCreateEvent, EventCommandAddTournament, EventCommandPublishEvent, EventCommandLegacyWrapper:
		return true
	default:
		return validSeriesCommandKind(value)
	}
}

func validLegacyRouteAlias(value LegacyRouteAlias) bool {
	return value.Path != value.CanonicalPath && validFinitePublicPath(value.Path) &&
		(validCanonicalEventPath(value.CanonicalPath) || validCanonicalTournamentPath(value.CanonicalPath)) &&
		validEventVisibility(value.Visibility)
}

func validFinitePublicPath(value string) bool {
	if len(value) < 2 || len(value) > 255 || value[0] != '/' || strings.HasSuffix(value, "/") || strings.Contains(value, "//") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(value, "/"), "/")
	if len(parts) < 1 || len(parts) > 8 {
		return false
	}
	for _, part := range parts {
		if !profileSlugPattern.MatchString(part) {
			return false
		}
	}
	return true
}

// ValidateEventAppendsOnly proves the next Event revision differs from the
// observed one only by the appended Tournament, its version and its timestamp.
// Both repositories consult this one rule rather than each deciding for itself
// what an addition may change, so an addition cannot smuggle a rename, a
// reclassification or a membership edit past one of them.
func ValidateEventAppendsOnly(current, next *Event, added TournamentID) error {
	rebuilt, err := CloneEvent(next)
	if err != nil {
		return err
	}
	remaining := make([]TournamentID, 0, len(rebuilt.TournamentIDs))
	for _, id := range rebuilt.TournamentIDs {
		if id != added {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) != len(rebuilt.TournamentIDs)-1 {
		return ErrEventMappingConflict
	}
	rebuilt.TournamentIDs = remaining
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !EventsEqual(current, rebuilt) {
		return ErrEventMappingConflict
	}
	return nil
}

// ValidateEventPublicationPreservesIdentity proves publication changed only the
// lifecycle, visibility, version and timestamp. Comparing the candidate with
// those forced back to the observed values is what makes any other edit
// riding along on the transition detectable.
func ValidateEventPublicationPreservesIdentity(current, next *Event) error {
	rebuilt, err := CloneEvent(next)
	if err != nil {
		return err
	}
	rebuilt.Lifecycle, rebuilt.Visibility = current.Lifecycle, current.Visibility
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !EventsEqual(current, rebuilt) {
		return ErrEventMappingConflict
	}
	return nil
}

// ValidateTournamentPublicationPreservesIdentity is the Tournament half of the
// same rule. In particular it refuses a publication that also rewrites the
// participation offer, so an accepted price cannot change under a participant.
func ValidateTournamentPublicationPreservesIdentity(current, next *Tournament) error {
	rebuilt, err := CloneTournament(next)
	if err != nil {
		return err
	}
	rebuilt.Lifecycle, rebuilt.Visibility = current.Lifecycle, current.Visibility
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !TournamentsEqual(current, rebuilt) {
		return ErrEventMappingConflict
	}
	return nil
}
