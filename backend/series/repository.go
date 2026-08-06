package series

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

const (
	MaxSeriesCataloguePageEntries         = 100
	MaxPrivateDataRedactionScanAggregates = 16
	MaxPrivateDataRedactionTargets        = 100
)

type SeriesCatalogueCursor string

// SeriesCatalogueEntry is intentionally lightweight and safe for discovery.
// Creator applications and private data remain in the Series aggregate.
type SeriesCatalogueEntry struct {
	SpaceID       SpaceID    `json:"spaceID"`
	Slug          string     `json:"slug"`
	Name          string     `json:"name"`
	Visibility    Visibility `json:"visibility"`
	EditorialRank int        `json:"editorialRank"`
}

type SeriesCataloguePage struct {
	Entries    []SeriesCatalogueEntry `json:"entries"`
	NextCursor SeriesCatalogueCursor  `json:"nextCursor,omitempty"`
}

type SeriesCataloguePager interface {
	ListSeriesCataloguePage(context.Context, SeriesCatalogueCursor, int) (SeriesCataloguePage, error)
}

func CatalogueEntry(value *Series) (SeriesCatalogueEntry, error) {
	if value == nil || value.SpaceID == "" || value.Slug == "" || value.Name == "" {
		return SeriesCatalogueEntry{}, ErrInvalidSeries
	}
	return SeriesCatalogueEntry{SpaceID: value.SpaceID, Slug: value.Slug, Name: value.Name, Visibility: value.Visibility, EditorialRank: value.EditorialRank}, nil
}

func NewSeriesCatalogueCursor(offset int) (SeriesCatalogueCursor, error) {
	if offset < 0 {
		return "", ErrInvalidCommand
	}
	if offset == 0 {
		return "", nil
	}
	return SeriesCatalogueCursor(fmt.Sprintf("v1:%d", offset)), nil
}

func SeriesCatalogueCursorOffset(cursor SeriesCatalogueCursor) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	var offset int
	if _, err := fmt.Sscanf(string(cursor), "v1:%d", &offset); err != nil || offset < 1 || string(cursor) != fmt.Sprintf("v1:%d", offset) {
		return 0, ErrInvalidCommand
	}
	return offset, nil
}

// PrivateDataRedactionTarget is deliberately limited to the aggregate and
// application identifiers required by the retention worker. It must never
// carry private application content or a reviewer-facing reason.
type PrivateDataRedactionTarget struct {
	SpaceID         SpaceID
	CreatorID       CreatorID
	ExpectedVersion int64
}

type PrivateDataRedactionCursor string

type PrivateDataRedactionScan struct {
	Targets           []PrivateDataRedactionTarget `json:"targets"`
	ScannedAggregates int                          `json:"scannedAggregates"`
	NextCursor        PrivateDataRedactionCursor   `json:"nextCursor,omitempty"`
}

type PrivateDataRedactionScanner interface {
	ScanPrivateDataRedactionDue(context.Context, time.Time, PrivateDataRedactionCursor, int) (PrivateDataRedactionScan, error)
}

type privateDataRedactionSource interface {
	SeriesCataloguePager
	Get(context.Context, SpaceID) (*Series, error)
}

type privateDataRedactionCursorState struct {
	Version         int                   `json:"version"`
	CatalogueCursor SeriesCatalogueCursor `json:"catalogueCursor,omitempty"`
	AfterCreatorID  CreatorID             `json:"afterCreatorID,omitempty"`
}

func decodePrivateDataRedactionCursor(cursor PrivateDataRedactionCursor) (privateDataRedactionCursorState, error) {
	if cursor == "" {
		return privateDataRedactionCursorState{Version: 1}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(string(cursor))
	if err != nil {
		return privateDataRedactionCursorState{}, ErrInvalidCommand
	}
	var state privateDataRedactionCursorState
	if err := json.Unmarshal(raw, &state); err != nil || state.Version != 1 {
		return privateDataRedactionCursorState{}, ErrInvalidCommand
	}
	canonical, err := json.Marshal(state)
	if err != nil || base64.RawURLEncoding.EncodeToString(canonical) != string(cursor) {
		return privateDataRedactionCursorState{}, ErrInvalidCommand
	}
	if _, err := SeriesCatalogueCursorOffset(state.CatalogueCursor); err != nil {
		return privateDataRedactionCursorState{}, err
	}
	return state, nil
}

func encodePrivateDataRedactionCursor(state privateDataRedactionCursorState) (PrivateDataRedactionCursor, error) {
	state.Version = 1
	if state.CatalogueCursor == "" && state.AfterCreatorID == "" {
		return "", nil
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return "", ErrInvalidCommand
	}
	return PrivateDataRedactionCursor(base64.RawURLEncoding.EncodeToString(raw)), nil
}

// ScanPrivateDataRedactionDueFromSource is the shared bounded scanner used by
// every repository adapter. A continuation is returned after the fixed
// aggregate budget even when the page contains no due applications.
func ScanPrivateDataRedactionDueFromSource(ctx context.Context, source privateDataRedactionSource, before time.Time, cursor PrivateDataRedactionCursor, limit int) (PrivateDataRedactionScan, error) {
	if source == nil || before.IsZero() || limit < 1 || limit > MaxPrivateDataRedactionTargets {
		return PrivateDataRedactionScan{}, ErrInvalidCommand
	}
	state, err := decodePrivateDataRedactionCursor(cursor)
	if err != nil {
		return PrivateDataRedactionScan{}, err
	}
	result := PrivateDataRedactionScan{Targets: make([]PrivateDataRedactionTarget, 0, limit)}
	for result.ScannedAggregates < MaxPrivateDataRedactionScanAggregates {
		page, err := source.ListSeriesCataloguePage(ctx, state.CatalogueCursor, 1)
		if err != nil {
			return PrivateDataRedactionScan{}, err
		}
		if len(page.Entries) == 0 {
			return result, nil
		}
		entry := page.Entries[0]
		value, err := source.Get(ctx, entry.SpaceID)
		if err != nil {
			return PrivateDataRedactionScan{}, err
		}
		result.ScannedAggregates++
		creatorIDs := make([]string, 0, len(value.Applications))
		for creatorID := range value.Applications {
			if state.AfterCreatorID == "" || creatorID > state.AfterCreatorID {
				creatorIDs = append(creatorIDs, string(creatorID))
			}
		}
		sort.Strings(creatorIDs)
		for _, rawCreatorID := range creatorIDs {
			creatorID := CreatorID(rawCreatorID)
			application := value.Applications[creatorID]
			if PrivateDataRedactionDue(application, before) {
				result.Targets = append(result.Targets, PrivateDataRedactionTarget{SpaceID: value.SpaceID, CreatorID: creatorID, ExpectedVersion: value.Version})
				if len(result.Targets) == limit {
					next, err := encodePrivateDataRedactionCursor(privateDataRedactionCursorState{CatalogueCursor: state.CatalogueCursor, AfterCreatorID: creatorID})
					if err != nil {
						return PrivateDataRedactionScan{}, err
					}
					result.NextCursor = next
					return result, nil
				}
			}
		}
		state.CatalogueCursor = page.NextCursor
		state.AfterCreatorID = ""
		if state.CatalogueCursor == "" {
			return result, nil
		}
	}
	next, err := encodePrivateDataRedactionCursor(state)
	if err != nil {
		return PrivateDataRedactionScan{}, err
	}
	result.NextCursor = next
	return result, nil
}

// Repository serializes every callback for one Series aggregate. A callback
// error must leave state unchanged, including the command receipt namespace.
type Repository interface {
	SeriesCataloguePager
	PrivateDataRedactionScanner
	Create(context.Context, *Series) error
	Get(context.Context, SpaceID) (*Series, error)
	// GetBySlug and Create form the durable global-slug uniqueness contract.
	// Create must reject a concurrent collision, rather than relying on a
	// service-side preflight lookup.
	GetBySlug(context.Context, string) (*Series, error)
	List(context.Context) ([]*Series, error)
	Update(context.Context, SpaceID, func(*Series) error) (*Series, error)
}

type SeriesCatalogueBootstrapReceipt struct {
	Provenance BootstrapProvenance                    `json:"provenance"`
	Authority  ReferenceBootstrapAuthorityReservation `json:"authority"`
}

// SeriesCatalogueBootstrapRepository binds bootstrap authority in the same
// serialized operation that creates or observes the stable Series aggregate.
type SeriesCatalogueBootstrapRepository interface {
	EnsureSeriesCatalogueBootstrap(context.Context, *Series, SeriesCatalogueBootstrapReceipt) (series *Series, created bool, err error)
}

func ValidSeriesCatalogueBootstrapReceiptAt(receipt SeriesCatalogueBootstrapReceipt, spaceID SpaceID, now time.Time) bool {
	return receipt.Provenance.Stage == BootstrapStageSeries &&
		ValidReferenceBootstrapAuthorityReservation(receipt.Authority, receipt.Provenance, spaceID, now)
}

// ValidSeriesCatalogueBootstrapCandidateAt verifies the immutable genesis
// candidate against the stage receipt. Storage adapters use this at their
// commit boundary so a malformed aggregate cannot be made authoritative merely
// by attaching an otherwise-valid external authority reservation.
func ValidSeriesCatalogueBootstrapCandidateAt(value *Series, receipt SeriesCatalogueBootstrapReceipt, now time.Time) bool {
	if value == nil || value.Version != 1 || len(value.Applications) != 0 || len(value.Commands) != 1 ||
		!ValidSeriesCatalogueBootstrapReceiptAt(receipt, value.SpaceID, now) {
		return false
	}
	command := CreateSeriesCommand{
		CommandID: CommandID(receipt.Provenance.StageCommandID), SpaceID: value.SpaceID, Slug: value.Slug, Name: value.Name,
		Visibility: value.Visibility, EditorialRank: value.EditorialRank, ConfirmedCapacity: value.ConfirmedCapacity,
	}
	if validateCreate(CallerContext{SubjectID: receipt.Provenance.ActorID}, command) != nil {
		return false
	}
	stored, exists := value.Commands[command.CommandID]
	if !exists || stored.Action != "create-series" || stored.Outcome != (Outcome{SeriesVersion: 1}) {
		return false
	}
	fingerprint, err := commandFingerprint("create-series", command)
	return err == nil && stored.Fingerprint == fingerprint
}

// SameSeriesCatalogueBootstrapCandidate compares the immutable catalogue
// genesis contract. Later creator-programme state is intentionally excluded:
// it belongs to ordinary aggregate updates, not a retry of the initial
// configured catalogue write.
func SameSeriesCatalogueBootstrapCandidate(stored, candidate *Series) bool {
	return stored != nil && candidate != nil &&
		stored.SpaceID == candidate.SpaceID && stored.Slug == candidate.Slug && stored.Name == candidate.Name &&
		stored.Visibility == candidate.Visibility && stored.EditorialRank == candidate.EditorialRank &&
		stored.ConfirmedCapacity == candidate.ConfirmedCapacity
}

// SameSeriesCatalogueBootstrapReceipt checks the full durable authority
// evidence, comparing timestamps by instant because Firestore does not retain
// a time.Location value. It is used only for a replay of the same stage
// command; a different root command may converge on an already-created Series.
func SameSeriesCatalogueBootstrapReceipt(left, right SeriesCatalogueBootstrapReceipt) bool {
	return left.Provenance == right.Provenance &&
		left.Authority.ProviderID == right.Authority.ProviderID &&
		left.Authority.ReservationID == right.Authority.ReservationID &&
		left.Authority.RootCommandID == right.Authority.RootCommandID &&
		left.Authority.StageCommandID == right.Authority.StageCommandID &&
		left.Authority.ActorID == right.Authority.ActorID &&
		left.Authority.SpaceID == right.Authority.SpaceID &&
		left.Authority.Stage == right.Authority.Stage &&
		left.Authority.Revision == right.Authority.Revision &&
		left.Authority.EvidenceID == right.Authority.EvidenceID &&
		left.Authority.ReservedAt.Equal(right.Authority.ReservedAt) &&
		left.Authority.ExpiresAt.Equal(right.Authority.ExpiresAt)
}

// ValidatePersistedSeries is the shared aggregate storage boundary. Series
// names also appear in unchunked slug/catalogue/bootstrap records, so they must
// retain the same bounded display-name contract as create and bootstrap
// commands even when a repository is called directly.
func ValidatePersistedSeries(value *Series) error {
	if value == nil || value.SpaceID == "" || value.Slug == "" ||
		!validBoundedBootstrapValue(value.Name, MaxReferenceBootstrapDisplayLength) ||
		value.ConfirmedCapacity < 1 || value.Version < 1 ||
		value.Applications == nil || value.Commands == nil {
		return ErrInvalidSeries
	}
	return nil
}

func Clone(value *Series) (*Series, error) {
	if value == nil {
		return nil, ErrInvalidSeries
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var clone Series
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}
