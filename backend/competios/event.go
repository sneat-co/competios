package competios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"golang.org/x/text/unicode/norm"
)

// EventID and TournamentID are the published Competios aggregate identities.
// They are separately allocated opaque namespaces: equal raw bytes across
// EventID, TournamentID and CompetitionID are harmless and are never compared
// across kinds, but one kind's value may never be stored in another's field or
// key. Aliasing the published contract types keeps a single definition and
// makes an accidental cross-kind assignment a compile error.
type EventID = contract4competios.EventID
type TournamentID = contract4competios.TournamentID

type ParticipationPriceOfferID = contract4competios.ParticipationPriceOfferID
type ParticipationPrice = contract4competios.TournamentParticipationPrice
type RegistrationFulfilmentMode = contract4competios.RegistrationFulfilmentMode

// EventLifecycle is the Competios-owned publication state. A draft Event is
// visible only to its organiser; publication is the one transition that makes
// the Event and its Tournaments publicly addressable.
type EventLifecycle string

const (
	EventLifecycleDraft     EventLifecycle = "draft"
	EventLifecyclePublished EventLifecycle = "published"
)

// EventClassificationKind separates a Sport Event, which selects a descriptor
// through the server-owned lookup, from a non-sport Event, which uses tags.
// The two are mutually exclusive.
type EventClassificationKind string

const (
	EventClassificationSport    EventClassificationKind = "sport"
	EventClassificationNonSport EventClassificationKind = "other"
	OtherSportDescriptorKey                             = "other"
)

type SportDescriptor struct {
	Key         string `json:"key"`
	LabelKey    string `json:"labelKey"`
	AllowsOther bool   `json:"allowsOther,omitempty"`
}

type SportSelection struct {
	Descriptor SportDescriptor `json:"descriptor"`
	OtherName  string          `json:"otherName,omitempty"`
}

type EventClassification struct {
	Kind  EventClassificationKind `json:"kind"`
	Sport *SportSelection         `json:"sport,omitempty"`
	Tags  []string                `json:"tags,omitempty"`
}

type EventClassificationInput struct {
	Kind       EventClassificationKind
	SportKey   string
	OtherSport string
	Tags       []string
}

// Event is the Competios-owned registration and public-information umbrella.
// It owns membership, its public slug and its publication state. It owns no
// price: each Tournament carries its own offer, so one Event may mix free and
// paid Tournaments. No calendar Happening reference is synthesized.
//
// An Event belongs to zero or one Series and that assignment is write-once. An
// unattached one-off Event has seriesSpaceID, season and editionPathSegments
// all absent; creation cannot reserve or preselect any of them. The first
// successful attachment commits the one immutable season-or-no-season choice
// and its route vocabulary together.
type Event struct {
	ID                  EventID             `json:"id"`
	OwnerSpaceID        SpaceID             `json:"ownerSpaceID"`
	Slug                string              `json:"slug"`
	Name                string              `json:"name"`
	Description         string              `json:"description,omitempty"`
	Classification      EventClassification `json:"classification"`
	Lifecycle           EventLifecycle      `json:"lifecycle"`
	Visibility          Visibility          `json:"visibility"`
	PrimaryTournamentID TournamentID        `json:"primaryTournamentId"`
	TournamentIDs       []TournamentID      `json:"tournamentIds"`
	// SeriesSpaceID is the validated trusted Space reference of the Series this
	// Event was attached to. Its absence is the whole of "one-off": there is no
	// separate attached flag to disagree with it.
	SeriesSpaceID SeriesSpaceID `json:"seriesSpaceID,omitempty"`
	// SeriesSlug is the Series slug frozen into this Event's canonical route at
	// attachment, so a recurring path can be spelled without loading the Series.
	SeriesSlug string `json:"seriesSlug,omitempty"`
	// Season and EditionPathSegments are mutually exclusive: an absent season is
	// the sole non-seasonal representation and then the Event carries its own
	// non-empty immutable segments.
	Season                  *EventSeason            `json:"season,omitempty"`
	EditionPathSegments     []string                `json:"editionPathSegments,omitempty"`
	SeriesTotalsDisposition SeriesTotalsDisposition `json:"seriesTotalsDisposition,omitempty"`
	SeriesAttachedAt        time.Time               `json:"seriesAttachedAt,omitempty"`
	Version                 int64                   `json:"version"`
	CreatedAt               time.Time               `json:"createdAt"`
	UpdatedAt               time.Time               `json:"updatedAt"`
}

// Tournament wraps exactly one Competition. Competition remains the sole
// authority for terms, Entry kind, format, Entries, fixtures, progression,
// standings, results and audit history; the wrapper stores Event membership,
// its parent-scoped slug, its participation offer and the immutable mapping.
type Tournament struct {
	ID              TournamentID                       `json:"id"`
	EventID         EventID                            `json:"eventId"`
	CompetitionID   CompetitionID                      `json:"competitionId"`
	OwnerSpaceID    SpaceID                            `json:"ownerSpaceID"`
	Slug            string                             `json:"slug"`
	Name            string                             `json:"name"`
	Description     string                             `json:"description,omitempty"`
	ActivityKey     string                             `json:"activityKey"`
	ParticipantKind contract4competios.ParticipantKind `json:"participantKind"`
	Price           ParticipationPrice                 `json:"price"`
	FulfilmentMode  RegistrationFulfilmentMode         `json:"fulfilmentMode"`
	Lifecycle       EventLifecycle                     `json:"lifecycle"`
	Visibility      Visibility                         `json:"visibility"`
	Version         int64                              `json:"version"`
	CreatedAt       time.Time                          `json:"createdAt"`
	UpdatedAt       time.Time                          `json:"updatedAt"`
}

// CanonicalPath is the Event's own public address. A one-off Event owns
// /events/:eventSlug; an attached edition owns /events/:seriesSlug plus its
// immutable route vocabulary, and its former one-off path survives only as a
// permanent alias.
func (value *Event) CanonicalPath() string {
	if value == nil {
		return ""
	}
	if value.AttachedToSeries() {
		segments := value.RouteSegments()
		if !validSeriesSlug(value.SeriesSlug) || !validEditionPathSegments(segments) {
			return ""
		}
		return "/events/" + value.SeriesSlug + "/" + strings.Join(segments, "/")
	}
	return "/events/" + value.Slug
}

// SupersededOneOffPath is the path the Event answered to before attachment. It
// stays resolvable as a permanent redirect to the canonical recurring path.
func (value *Event) SupersededOneOffPath() string {
	if value == nil || !value.AttachedToSeries() {
		return ""
	}
	return "/events/" + value.Slug
}

// CanonicalPathUnder nests a Tournament under whatever path its parent Event
// currently owns. A Tournament slug is unique only within its Event, so the
// Event's own canonical path is the only thing that can spell this one — and
// asking the Event for it is what makes a Tournament follow its Event from a
// one-off path onto a recurring edition path without a second rule to update.
func (value *Tournament) CanonicalPathUnder(eventCanonicalPath string) string {
	if value == nil || !validCanonicalEventPath(eventCanonicalPath) {
		return ""
	}
	return eventCanonicalPath + "/tournaments/" + value.Slug
}

func (value *Event) HasTournament(id TournamentID) bool {
	if value == nil {
		return false
	}
	for _, candidate := range value.TournamentIDs {
		if candidate == id {
			return true
		}
	}
	return false
}

var (
	profileSlugPattern      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	sportDescriptorKeyRunes = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
)

// Opaque aggregate identities are finite trimmed printable tokens. They are
// never narrowed to a slug: allocation is server-owned and a persistence layer
// hashes them into physical keys rather than embedding them.
func validAggregateOpaqueID(value string) bool {
	return validStableToken(value, 128)
}

func ValidateEventID(value EventID) error {
	if !validAggregateOpaqueID(string(value)) {
		return ErrInvalidEventRecord
	}
	return nil
}

func ValidateTournamentID(value TournamentID) error {
	if !validAggregateOpaqueID(string(value)) {
		return ErrInvalidEventRecord
	}
	return nil
}

func ValidateEvent(value *Event) error {
	if value == nil || ValidateEventID(value.ID) != nil || !validProviderSpaceID(string(value.OwnerSpaceID)) ||
		!validNewEventSlug(value.Slug) || !validEventText(value.Name, 1, 120) ||
		(value.Description != "" && !validEventText(value.Description, 1, 2000)) ||
		validateEventClassification(value.Classification) != nil || !validEventLifecycle(value.Lifecycle) ||
		!validEventVisibility(value.Visibility) || value.Version < 1 || value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() ||
		value.UpdatedAt.Before(value.CreatedAt) {
		return ErrInvalidEventRecord
	}
	if (value.Lifecycle == EventLifecyclePublished) != (value.Visibility == VisibilityPublic) {
		return ErrInvalidEventRecord
	}
	if len(value.TournamentIDs) < 1 || len(value.TournamentIDs) > 64 {
		return ErrInvalidEventRecord
	}
	seen := make(map[TournamentID]struct{}, len(value.TournamentIDs))
	for index, id := range value.TournamentIDs {
		if ValidateTournamentID(id) != nil {
			return ErrInvalidEventRecord
		}
		if _, duplicate := seen[id]; duplicate {
			return ErrInvalidEventRecord
		}
		if index > 0 && value.TournamentIDs[index-1] >= id {
			return ErrInvalidEventRecord
		}
		seen[id] = struct{}{}
	}
	// primaryTournamentId must name a Tournament of this Event, never a
	// foreign Tournament and never an Event ID coerced into the field.
	if _, member := seen[value.PrimaryTournamentID]; !member {
		return ErrInvalidEventRecord
	}
	return validateEventSeriesAssignment(value)
}

func ValidateTournament(value *Tournament) error {
	if value == nil || ValidateTournamentID(value.ID) != nil || ValidateEventID(value.EventID) != nil ||
		ValidateCompetitionID(value.CompetitionID) != nil || !validProviderSpaceID(string(value.OwnerSpaceID)) ||
		!validTournamentSlug(value.Slug) || !validEventText(value.Name, 1, 120) ||
		(value.Description != "" && !validEventText(value.Description, 1, 2000)) ||
		!profileSlugPattern.MatchString(value.ActivityKey) || !validContractParticipantKind(value.ParticipantKind) ||
		!validEventLifecycle(value.Lifecycle) || !validEventVisibility(value.Visibility) || value.Version < 1 ||
		value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() || value.UpdatedAt.Before(value.CreatedAt) {
		return ErrInvalidEventRecord
	}
	if (value.Lifecycle == EventLifecyclePublished) != (value.Visibility == VisibilityPublic) {
		return ErrInvalidEventRecord
	}
	return ValidateParticipationOffer(value.Price, value.FulfilmentMode)
}

// ValidateParticipationOffer enforces both the published offer shape and the
// Competios fulfilment rule: a positive price must be fulfilled through Book
// Online, where Bookius owns capacity; an explicit free offer may use either
// mode. amountMinor=0 is a real free offer, never an absent price.
func ValidateParticipationOffer(price ParticipationPrice, mode RegistrationFulfilmentMode) error {
	if contract4competios.ValidateTournamentParticipationPrice(price) != nil {
		return ErrInvalidParticipationOffer
	}
	checksum, err := ParticipationOfferChecksum(price)
	if err != nil || checksum != price.OfferChecksum {
		return ErrInvalidParticipationOffer
	}
	switch mode {
	case contract4competios.RegistrationFulfilmentBookOnline:
		return nil
	case contract4competios.RegistrationFulfilmentDirect:
		if !price.IsFree() {
			return ErrInvalidParticipationOffer
		}
		return nil
	default:
		return ErrInvalidParticipationOffer
	}
}

// ParticipationOfferChecksum binds the canonical server representation of an
// offer. It deliberately excludes the checksum field itself so a browser can
// never round-trip a self-consistent forgery of a different amount.
func ParticipationOfferChecksum(price ParticipationPrice) (contract4competios.ParticipationOfferChecksum, error) {
	encoded, err := json.Marshal(struct {
		OfferID      ParticipationPriceOfferID      `json:"offerID"`
		OfferVersion uint32                         `json:"offerVersion"`
		AmountMinor  int64                          `json:"amountMinor"`
		Currency     string                         `json:"currency"`
		ChargeBasis  contract4competios.ChargeBasis `json:"chargeBasis"`
	}{price.OfferID, price.OfferVersion, price.AmountMinor, price.Currency, price.ChargeBasis})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return contract4competios.ParticipationOfferChecksum("sha256:" + hex.EncodeToString(sum[:])), nil
}

// ParticipationOfferInput is the untrusted part of an organiser price choice.
// The offer ID, version and checksum are server-authored, never submitted.
type ParticipationOfferInput struct {
	AmountMinor    int64
	Currency       string
	FulfilmentMode RegistrationFulfilmentMode
}

// NewParticipationOffer authors version one of an offer. A caller that wants
// to replace a draft offer, or open a new offer after registration has begun,
// allocates a new offer ID and starts again at version one for that ID; an
// accepted offer snapshot is never edited in place.
func NewParticipationOffer(offerID ParticipationPriceOfferID, version uint32, input ParticipationOfferInput) (ParticipationPrice, RegistrationFulfilmentMode, error) {
	if offerID == "" || version == 0 || input.AmountMinor < 0 || !validCurrency(input.Currency) {
		return ParticipationPrice{}, "", ErrInvalidParticipationOffer
	}
	mode := input.FulfilmentMode
	if mode == "" {
		// The organiser may omit a mode only when it is forced: a positive
		// price is always Book Online and a free offer defaults to direct.
		mode = contract4competios.RegistrationFulfilmentDirect
		if input.AmountMinor > 0 {
			mode = contract4competios.RegistrationFulfilmentBookOnline
		}
	}
	price := ParticipationPrice{OfferID: offerID, OfferVersion: version, AmountMinor: input.AmountMinor,
		Currency: input.Currency, ChargeBasis: contract4competios.ChargeBasisPerEntry}
	checksum, err := ParticipationOfferChecksum(price)
	if err != nil {
		return ParticipationPrice{}, "", err
	}
	price.OfferChecksum = checksum
	if err = ValidateParticipationOffer(price, mode); err != nil {
		return ParticipationPrice{}, "", err
	}
	return price, mode, nil
}

func CloneEvent(value *Event) (*Event, error) {
	if ValidateEvent(value) != nil {
		return nil, ErrInvalidEventRecord
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var result Event
	if json.Unmarshal(encoded, &result) != nil || ValidateEvent(&result) != nil {
		return nil, ErrInvalidEventRecord
	}
	return &result, nil
}

func CloneTournament(value *Tournament) (*Tournament, error) {
	if ValidateTournament(value) != nil {
		return nil, ErrInvalidEventRecord
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var result Tournament
	if json.Unmarshal(encoded, &result) != nil || ValidateTournament(&result) != nil {
		return nil, ErrInvalidEventRecord
	}
	return &result, nil
}

func EventsEqual(left, right *Event) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func TournamentsEqual(left, right *Tournament) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

func eventClassificationWithResolver(input EventClassificationInput, resolve func(string) (SportDescriptor, error)) (EventClassification, error) {
	switch input.Kind {
	case EventClassificationSport:
		if len(input.Tags) != 0 || input.SportKey == "" {
			return EventClassification{}, ErrInvalidEventClassification
		}
		descriptor, err := resolve(input.SportKey)
		if err != nil {
			return EventClassification{}, ErrInvalidEventClassification
		}
		result := EventClassification{Kind: input.Kind, Sport: &SportSelection{Descriptor: descriptor, OtherName: strings.TrimSpace(norm.NFC.String(input.OtherSport))}}
		if validateEventClassification(result) != nil {
			return EventClassification{}, ErrInvalidEventClassification
		}
		return result, nil
	case EventClassificationNonSport:
		if input.SportKey != "" || input.OtherSport != "" {
			return EventClassification{}, ErrInvalidEventClassification
		}
		tags, err := canonicalEventTags(input.Tags)
		if err != nil {
			return EventClassification{}, err
		}
		return EventClassification{Kind: input.Kind, Tags: tags}, nil
	default:
		return EventClassification{}, ErrInvalidEventClassification
	}
}

func validateEventClassification(value EventClassification) error {
	switch value.Kind {
	case EventClassificationSport:
		if value.Sport == nil || len(value.Tags) != 0 || !sportDescriptorKeyRunes.MatchString(value.Sport.Descriptor.Key) ||
			!validEventText(value.Sport.Descriptor.LabelKey, 1, 128) {
			return ErrInvalidEventClassification
		}
		if value.Sport.Descriptor.Key == OtherSportDescriptorKey {
			if !value.Sport.Descriptor.AllowsOther || !validEventText(value.Sport.OtherName, 1, 80) {
				return ErrInvalidEventClassification
			}
		} else if value.Sport.OtherName != "" || value.Sport.Descriptor.AllowsOther {
			return ErrInvalidEventClassification
		}
	case EventClassificationNonSport:
		if value.Sport != nil || len(value.Tags) < 1 || len(value.Tags) > 16 {
			return ErrInvalidEventClassification
		}
		seen := make(map[string]struct{}, len(value.Tags))
		for _, tag := range value.Tags {
			if !validEventText(tag, 1, 32) {
				return ErrInvalidEventClassification
			}
			key := strings.ToLower(norm.NFC.String(tag))
			if _, duplicate := seen[key]; duplicate {
				return ErrInvalidEventClassification
			}
			seen[key] = struct{}{}
		}
	default:
		return ErrInvalidEventClassification
	}
	return nil
}

func canonicalEventTags(values []string) ([]string, error) {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = strings.TrimSpace(norm.NFC.String(value))
	}
	if validateEventClassification(EventClassification{Kind: EventClassificationNonSport, Tags: result}) != nil {
		return nil, ErrInvalidEventClassification
	}
	sort.SliceStable(result, func(i, j int) bool { return strings.ToLower(result[i]) < strings.ToLower(result[j]) })
	return result, nil
}

func validEventText(value string, minimum, maximum int) bool {
	return utf8.ValidString(value) && value == strings.TrimSpace(value) && len(value) >= minimum && len(value) <= maximum && !strings.ContainsRune(value, '\x00')
}

func validTrimmedUTF8(value string, minimum, maximum int) bool {
	return validEventText(value, minimum, maximum)
}

func validProviderSpaceID(value string) bool { return validTrimmedUTF8(value, 1, 200) }

func validStableToken(value string, maximum int) bool {
	if value == "" || len(value) > maximum {
		return false
	}
	for _, character := range []byte(value) {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '-' || character == '_' || character == '.' || character == ':' {
			continue
		}
		return false
	}
	return true
}

func validCommandID(value string) bool { return validStableToken(value, 128) }

func validPayloadHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validCanonicalSHA256(value string) bool {
	return strings.HasPrefix(value, "sha256:") && validPayloadHash(strings.TrimPrefix(value, "sha256:"))
}

func canonicalSHA256(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func validEventLifecycle(value EventLifecycle) bool {
	return value == EventLifecycleDraft || value == EventLifecyclePublished
}

func validEventVisibility(value Visibility) bool {
	return value == VisibilityPublic || value == VisibilityUnlisted
}

func validCurrency(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, character := range []byte(value) {
		if character < 'A' || character > 'Z' {
			return false
		}
	}
	return true
}

func validCanonicalEventPath(value string) bool {
	if !strings.HasPrefix(value, "/events/") || len(value) > 255 || strings.HasSuffix(value, "/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(value, "/"), "/")
	if len(parts) < 2 || len(parts) > 6 || parts[0] != "events" {
		return false
	}
	for _, part := range parts[1:] {
		if !profileSlugPattern.MatchString(part) || reservedEventPathSegment(part) {
			return false
		}
	}
	// /events/new is the creation screen. A terminal /manage is the protected
	// organiser screen for its parent Event. A terminal /register is the public
	// participant registration form. None of these can also be canonical public
	// Event ownership.
	if len(parts) == 2 && parts[1] == "new" {
		return false
	}
	if len(parts) > 2 {
		switch parts[len(parts)-1] {
		case "manage", "register":
			return false
		}
	}
	return true
}

func validCanonicalTournamentPath(value string) bool {
	if value == "" || len(value) > 255 || strings.HasSuffix(value, "/") {
		return false
	}
	marker := strings.LastIndex(value, "/tournaments/")
	if marker < len("/events/x") {
		return false
	}
	tournamentSlug := value[marker+len("/tournaments/"):]
	return validCanonicalEventPath(value[:marker]) && validTournamentSlug(tournamentSlug)
}

func validNewEventSlug(value string) bool {
	return profileSlugPattern.MatchString(value) && value != "new" && !reservedEventPathSegment(value)
}

func validTournamentSlug(value string) bool {
	return profileSlugPattern.MatchString(value) && !reservedEventPathSegment(value)
}

// reservedEventPathSegment names the words the Event URL space spends on
// nested resources rather than on an Event or a Tournament. Owning them here,
// beside the path grammar that enforces them, is what keeps a route like the
// public registration draft from ever colliding with a real Event slug.
func reservedEventPathSegment(value string) bool {
	switch value {
	case "tournaments", "registration-draft":
		return true
	default:
		return false
	}
}

// validPublicRouteLookupPath accepts anything a browser could legitimately ask
// for so a not-found answer stays indistinguishable from a private resource.
// Grammar violations are rejected by the canonical validators, not here.
func validPublicRouteLookupPath(value string) bool {
	if len(value) < 2 || len(value) > 512 || !utf8.ValidString(value) || value[0] != '/' || value != strings.TrimSpace(value) {
		return false
	}
	for _, character := range value {
		if character == '\x00' || character == '?' || character == '#' || character == '\\' || character < ' ' || character == '\x7f' {
			return false
		}
	}
	return true
}

func validContractParticipantKind(value contract4competios.ParticipantKind) bool {
	return value == contract4competios.ParticipantIndividual || value == contract4competios.ParticipantPair || value == contract4competios.ParticipantTeam
}

func participantKindFromContract(value contract4competios.ParticipantKind) (ParticipantKind, error) {
	switch value {
	case contract4competios.ParticipantIndividual:
		return ParticipantKindPerson, nil
	case contract4competios.ParticipantPair:
		return ParticipantKindPair, nil
	case contract4competios.ParticipantTeam:
		return ParticipantKindTeam, nil
	default:
		return "", ErrInvalidEventRecord
	}
}

// strictParticipantKindToContract refuses the kinds an Event Tournament may
// not carry instead of falling back the way the total mapping does. It reads
// that one mapping rather than restating it, so a kind added there cannot be
// mapped two different ways.
func strictParticipantKindToContract(value ParticipantKind) (contract4competios.ParticipantKind, error) {
	switch value {
	case ParticipantKindPerson, ParticipantKindPair, ParticipantKindTeam:
		return participantKindToContract(value), nil
	default:
		return "", ErrInvalidEventRecord
	}
}
