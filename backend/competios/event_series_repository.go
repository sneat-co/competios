package competios

import (
	"context"
	"time"
)

// EventSeriesReceipt is the small durable coordination receipt for one Series
// mutation. Like every other Competios receipt it binds the command, its
// payload fingerprint and the exact committed revision, and it always names the
// exact SeriesSpaceID the command acted on.
type EventSeriesReceipt struct {
	Kind           EventCommandKind `json:"kind"`
	CommandID      string           `json:"commandID"`
	PayloadHash    string           `json:"payloadHash"`
	SeriesSpaceID  SeriesSpaceID    `json:"seriesSpaceID"`
	SeriesVersion  int64            `json:"seriesVersion"`
	SeriesChecksum string           `json:"seriesChecksum"`
	CommittedAt    time.Time        `json:"committedAt"`
}

type EventSeriesRecord struct {
	Series  *EventSeries       `json:"series"`
	Receipt EventSeriesReceipt `json:"receipt"`
}

// SeriesEditionAttachment is the one durable record of an Event becoming an
// edition. It is unique by (SeriesSpaceID, EventID) and carries the attachment,
// the immutable route vocabulary and the totals contribution together, so a
// retry cannot resume one of them without the others.
type SeriesEditionAttachment struct {
	Kind          EventCommandKind `json:"kind"`
	CommandID     string           `json:"commandID"`
	PayloadHash   string           `json:"payloadHash"`
	SeriesSpaceID SeriesSpaceID    `json:"seriesSpaceID"`
	SeriesSlug    string           `json:"seriesSlug"`
	SeriesVersion int64            `json:"seriesVersion"`
	EventID       EventID          `json:"eventId"`
	EventVersion  int64            `json:"eventVersion"`
	EventChecksum string           `json:"eventChecksum"`
	// Season and EditionPathSegments repeat the Event's committed choice so the
	// uniqueness indexes and the receipt read the same bytes the Event does.
	Season              *EventSeason `json:"season,omitempty"`
	EditionPathSegments []string     `json:"editionPathSegments,omitempty"`
	CanonicalPath       string       `json:"canonicalPath"`
	// SupersededPath is the Event's former one-off path, retained as a
	// permanent visibility-safe redirect to CanonicalPath.
	SupersededPath string             `json:"supersededPath"`
	Contribution   SeriesContribution `json:"contribution"`
	AttachedAt     time.Time          `json:"attachedAt"`
}

// RouteSegments answers the committed route vocabulary of this attachment,
// reading the season when there is one exactly as the Event does.
func (value SeriesEditionAttachment) RouteSegments() []string {
	if value.Season != nil {
		return append([]string(nil), value.Season.PathSegments...)
	}
	return append([]string(nil), value.EditionPathSegments...)
}

// SeasonKey answers the season key an attachment reserves, or an empty string
// for an explicitly non-seasonal edition.
func (value SeriesEditionAttachment) SeasonKey() string {
	if value.Season == nil {
		return ""
	}
	return value.Season.Key
}

// RouteKey is the uniqueness key for one edition route inside one Series. It
// is the committed path vocabulary itself, never the Event ID, so two editions
// of one Series cannot claim the same address whichever Event holds it.
func (value SeriesEditionAttachment) RouteKey() string {
	return seriesEditionRouteKey(value.RouteSegments())
}

// SeriesCreationFromEvent commits a new Series keyed by its SeriesSpaceID, the
// attachment of one completed Event as edition one, its immutable route
// vocabulary and exactly-once seeded totals in a single transaction.
type SeriesCreationFromEvent struct {
	Series               *EventSeries
	SeriesReceipt        EventSeriesReceipt
	ExpectedEventVersion int64
	Event                *Event
	EventReceipt         EventReceipt
	Attachment           SeriesEditionAttachment
}

// SeriesEditionAddition attaches a completed Event to an existing Series as a
// historical edition. It fences both aggregate versions and leaves the Series's
// pre-existing totals byte-for-byte unchanged.
type SeriesEditionAddition struct {
	ExpectedSeriesVersion int64
	Series                *EventSeries
	SeriesReceipt         EventSeriesReceipt
	ExpectedEventVersion  int64
	Event                 *Event
	EventReceipt          EventReceipt
	Attachment            SeriesEditionAttachment
}

// EventSeriesRepository owns Series persistence and every attachment
// uniqueness invariant. Real and fake implementations run the same conformance
// suite: a Series Space may be created once, an Event may be attached once, a
// season key and an edition route are unique inside their Series, an existing
// Series's totals never move on a later attachment, and a replay of the exact
// command returns the original outcome rather than counting an Event twice.
type EventSeriesRepository interface {
	CreateSeriesFromEvent(context.Context, SeriesCreationFromEvent) (EventSeriesRecord, EventRecord, SeriesEditionAttachment, bool, error)
	AttachEventToSeries(context.Context, SeriesEditionAddition) (EventSeriesRecord, EventRecord, SeriesEditionAttachment, bool, error)
	GetEventSeries(context.Context, SeriesSpaceID) (EventSeriesRecord, error)
	GetEventSeriesBySlug(context.Context, string) (EventSeriesRecord, error)
	// GetEventSeriesAttachment is what makes reattachment a durable audited
	// rejection rather than a race: the answer exists before any command runs.
	GetEventSeriesAttachment(context.Context, EventID) (SeriesEditionAttachment, error)
	GetEventSeriesEditionByPath(context.Context, string) (SeriesEditionAttachment, error)
	ListEventSeriesEditions(context.Context, SeriesSpaceID) ([]SeriesEditionAttachment, error)
}

// SeriesEditionRouteResolver is the narrow read the Event desk needs to serve a
// recurring edition URL. It is deliberately smaller than the whole Series
// repository: resolving a public path may not reach totals or receipts.
type SeriesEditionRouteResolver interface {
	GetEventSeriesEditionByPath(context.Context, string) (SeriesEditionAttachment, error)
}

func NewEventSeriesReceipt(kind EventCommandKind, commandID, payloadHash string, series *EventSeries, committedAt time.Time) (EventSeriesReceipt, error) {
	checksum, err := canonicalSHA256(series)
	if err != nil {
		return EventSeriesReceipt{}, err
	}
	receipt := EventSeriesReceipt{Kind: kind, CommandID: commandID, PayloadHash: payloadHash,
		SeriesSpaceID: series.SeriesSpaceID, SeriesVersion: series.Version, SeriesChecksum: checksum,
		CommittedAt: committedAt}
	if err = ValidateEventSeriesReceipt(receipt, series); err != nil {
		return EventSeriesReceipt{}, err
	}
	return receipt, nil
}

func ValidateEventSeriesReceipt(receipt EventSeriesReceipt, series *EventSeries) error {
	if ValidateEventSeries(series) != nil || !validCommandID(receipt.CommandID) || !validPayloadHash(receipt.PayloadHash) ||
		receipt.SeriesSpaceID != series.SeriesSpaceID || receipt.SeriesVersion != series.Version ||
		!validCanonicalSHA256(receipt.SeriesChecksum) || receipt.CommittedAt.IsZero() ||
		!validSeriesCommandKind(receipt.Kind) {
		return ErrInvalidSeriesRecord
	}
	checksum, err := canonicalSHA256(series)
	if err != nil || checksum != receipt.SeriesChecksum {
		return ErrInvalidSeriesRecord
	}
	return nil
}

// NewSeriesEditionAttachment is the one place an attachment record is built. It
// reads the committed Event for its route vocabulary rather than accepting a
// second copy of it, so an attachment can never describe a route the Event does
// not actually own.
func NewSeriesEditionAttachment(
	kind EventCommandKind,
	commandID, payloadHash string,
	series *EventSeries,
	event *Event,
	contribution SeriesContribution,
	attachedAt time.Time,
) (SeriesEditionAttachment, error) {
	if ValidateEventSeries(series) != nil || ValidateEvent(event) != nil || !event.AttachedToSeries() ||
		event.SeriesSpaceID != series.SeriesSpaceID || event.SeriesSlug != series.Slug {
		return SeriesEditionAttachment{}, ErrInvalidSeriesRecord
	}
	checksum, err := canonicalSHA256(event)
	if err != nil {
		return SeriesEditionAttachment{}, err
	}
	attachment := SeriesEditionAttachment{Kind: kind, CommandID: commandID, PayloadHash: payloadHash,
		SeriesSpaceID: series.SeriesSpaceID, SeriesSlug: series.Slug, SeriesVersion: series.Version,
		EventID: event.ID, EventVersion: event.Version, EventChecksum: checksum, Season: event.Season,
		EditionPathSegments: append([]string(nil), event.EditionPathSegments...),
		CanonicalPath:       event.CanonicalPath(), SupersededPath: event.SupersededOneOffPath(),
		Contribution: CloneSeriesContribution(contribution), AttachedAt: attachedAt}
	if attachment.Season != nil {
		season := *event.Season
		season.PathSegments = append([]string(nil), event.Season.PathSegments...)
		attachment.Season = &season
	}
	if err = ValidateSeriesEditionAttachment(attachment, event); err != nil {
		return SeriesEditionAttachment{}, err
	}
	return attachment, nil
}

func ValidateSeriesEditionAttachment(value SeriesEditionAttachment, event *Event) error {
	if ValidateEvent(event) != nil || !event.AttachedToSeries() || !validSeriesCommandKind(value.Kind) ||
		!validCommandID(value.CommandID) || !validPayloadHash(value.PayloadHash) ||
		value.SeriesSpaceID != event.SeriesSpaceID || value.SeriesSlug != event.SeriesSlug ||
		value.SeriesVersion < 1 || value.EventID != event.ID || value.EventVersion != event.Version ||
		!validCanonicalSHA256(value.EventChecksum) || value.AttachedAt.IsZero() {
		return ErrInvalidSeriesRecord
	}
	checksum, err := canonicalSHA256(event)
	if err != nil || checksum != value.EventChecksum {
		return ErrInvalidSeriesRecord
	}
	if value.CanonicalPath != event.CanonicalPath() || value.SupersededPath != event.SupersededOneOffPath() ||
		!validCanonicalEventPath(value.CanonicalPath) || !validCanonicalEventPath(value.SupersededPath) ||
		value.CanonicalPath == value.SupersededPath {
		return ErrInvalidSeriesRecord
	}
	if !sameRouteVocabulary(value, event) {
		return ErrInvalidSeriesRecord
	}
	if value.Contribution.EventID != event.ID || value.Contribution.EventVersion != event.Version ||
		value.Contribution.Disposition != event.SeriesTotalsDisposition {
		return ErrInvalidSeriesRecord
	}
	return ValidateSeriesContribution(value.Contribution)
}

// sameRouteVocabulary refuses an attachment whose stored season or segments
// disagree with the Event's own committed choice, in either direction.
func sameRouteVocabulary(value SeriesEditionAttachment, event *Event) bool {
	if (value.Season == nil) != (event.Season == nil) {
		return false
	}
	if value.Season != nil {
		if value.Season.Key != event.Season.Key || value.Season.Label != event.Season.Label ||
			!equalStringSlices(value.Season.PathSegments, event.Season.PathSegments) {
			return false
		}
	}
	return equalStringSlices(value.EditionPathSegments, event.EditionPathSegments)
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index, value := range left {
		if right[index] != value {
			return false
		}
	}
	return true
}

// ValidateSeriesCreationFromEvent proves the whole cross-record closure before
// any repository writes: a Series at version one, its edition-one attachment,
// the Event revision that carries the assignment, and totals that are exactly
// the seeded delta rather than an arbitrary starting table.
func ValidateSeriesCreationFromEvent(value SeriesCreationFromEvent) error {
	if ValidateEventSeriesReceipt(value.SeriesReceipt, value.Series) != nil ||
		ValidateEventReceipt(value.EventReceipt, value.Event) != nil ||
		value.SeriesReceipt.Kind != EventCommandCreateSeriesFromEvent ||
		value.EventReceipt.Kind != EventCommandCreateSeriesFromEvent ||
		value.Attachment.Kind != EventCommandCreateSeriesFromEvent ||
		value.SeriesReceipt.CommandID != value.EventReceipt.CommandID ||
		value.Attachment.CommandID != value.EventReceipt.CommandID ||
		value.SeriesReceipt.PayloadHash != value.EventReceipt.PayloadHash ||
		value.Attachment.PayloadHash != value.EventReceipt.PayloadHash ||
		value.Series.Version != 1 || value.ExpectedEventVersion < 1 ||
		value.Event.Version != value.ExpectedEventVersion+1 ||
		len(value.Series.EditionEventIDs) != 1 || value.Series.EditionEventIDs[0] != value.Event.ID ||
		value.Event.SeriesTotalsDisposition != SeriesTotalsSeededFirstEdition ||
		value.Attachment.SeriesVersion != value.Series.Version {
		return ErrInvalidSeriesRecord
	}
	if err := ValidateSeriesEditionAttachment(value.Attachment, value.Event); err != nil {
		return err
	}
	// Totals are the seeded delta and nothing else: a creation that arrived
	// with a starting table nobody derived is refused.
	seeded, err := ApplySeriesContribution(nil, value.Attachment.Contribution)
	if err != nil {
		return err
	}
	if !SeriesTotalsUnchanged(&EventSeries{Totals: seeded}, &EventSeries{Totals: value.Series.Totals}) {
		return ErrInvalidSeriesRecord
	}
	if value.Series.ScoringPolicy != value.Attachment.Contribution.Policy {
		return ErrInvalidSeriesRecord
	}
	return nil
}

// ValidateSeriesEditionAddition proves the non-retroactive rule structurally:
// the next Series revision appends exactly this edition, keeps the bound
// policy, and moves no total at all.
func ValidateSeriesEditionAddition(value SeriesEditionAddition) error {
	if ValidateEventSeriesReceipt(value.SeriesReceipt, value.Series) != nil ||
		ValidateEventReceipt(value.EventReceipt, value.Event) != nil ||
		value.SeriesReceipt.Kind != EventCommandAddEventToSeries ||
		value.EventReceipt.Kind != EventCommandAddEventToSeries ||
		value.Attachment.Kind != EventCommandAddEventToSeries ||
		value.SeriesReceipt.CommandID != value.EventReceipt.CommandID ||
		value.Attachment.CommandID != value.EventReceipt.CommandID ||
		value.SeriesReceipt.PayloadHash != value.EventReceipt.PayloadHash ||
		value.Attachment.PayloadHash != value.EventReceipt.PayloadHash ||
		value.ExpectedSeriesVersion < 1 || value.Series.Version != value.ExpectedSeriesVersion+1 ||
		value.ExpectedEventVersion < 1 || value.Event.Version != value.ExpectedEventVersion+1 ||
		len(value.Series.EditionEventIDs) < 2 || !value.Series.HasEdition(value.Event.ID) ||
		value.Event.SeriesTotalsDisposition != SeriesTotalsExcludedHistorical ||
		value.Attachment.SeriesVersion != value.Series.Version {
		return ErrInvalidSeriesRecord
	}
	return ValidateSeriesEditionAttachment(value.Attachment, value.Event)
}

// ValidateSeriesAppendsEditionOnly proves the next Series revision differs from
// the observed one only by the appended edition, its version and its timestamp.
// Totals, slug, name, visibility and the bound policy all have to survive.
func ValidateSeriesAppendsEditionOnly(current, next *EventSeries, added EventID) error {
	rebuilt, err := CloneEventSeries(next)
	if err != nil {
		return err
	}
	if !SeriesTotalsUnchanged(current, next) {
		return ErrInvalidSeriesRecord
	}
	remaining := make([]EventID, 0, len(rebuilt.EditionEventIDs))
	for _, id := range rebuilt.EditionEventIDs {
		if id != added {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) != len(rebuilt.EditionEventIDs)-1 {
		return ErrInvalidSeriesRecord
	}
	rebuilt.EditionEventIDs = remaining
	rebuilt.Version, rebuilt.UpdatedAt = current.Version, current.UpdatedAt
	if !EventSeriesEqual(current, rebuilt) {
		return ErrInvalidSeriesRecord
	}
	return nil
}

func CloneEventSeriesRecord(value EventSeriesRecord) (EventSeriesRecord, error) {
	series, err := CloneEventSeries(value.Series)
	if err != nil {
		return EventSeriesRecord{}, err
	}
	return EventSeriesRecord{Series: series, Receipt: value.Receipt}, nil
}

func CloneSeriesEditionAttachment(value SeriesEditionAttachment) SeriesEditionAttachment {
	if value.Season != nil {
		season := *value.Season
		season.PathSegments = append([]string(nil), value.Season.PathSegments...)
		value.Season = &season
	}
	value.EditionPathSegments = append([]string(nil), value.EditionPathSegments...)
	value.Contribution = CloneSeriesContribution(value.Contribution)
	return value
}

func SeriesEditionAttachmentsEqual(left, right SeriesEditionAttachment) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func validSeriesCommandKind(value EventCommandKind) bool {
	return value == EventCommandCreateSeriesFromEvent || value == EventCommandAddEventToSeries
}
