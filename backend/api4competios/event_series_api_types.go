package api4competios

import "context"

// EventSeriesApplication exposes Series conversion: turning one completed
// one-off Event into the first edition of a recurring Series, and attaching a
// completed one-off Event to a Series that already exists. A host that does not
// offer conversion simply does not implement it, and the routes answer "not
// available" rather than half-converting anything.
type EventSeriesApplication interface {
	SeriesScoringPolicies(context.Context) ([]SeriesScoringPolicyDTO, error)
	PublicEventSeries(context.Context, string) (EventSeriesDTO, error)
	OrganiserEventSeries(context.Context, Principal, string) (EventSeriesManageDTO, error)
	CreateSeriesFromEvent(context.Context, Principal, CreateSeriesFromEventCommand) (EventSeriesMutationDTO, error)
	AddEventToSeries(context.Context, Principal, AddEventToSeriesCommand) (EventSeriesMutationDTO, error)
}

// SeriesScoringPolicyDTO is one published, immutable points definition the
// conversion form may offer. Rank one earns PlacementPoints[0]; a rank past the
// table earns nothing.
type SeriesScoringPolicyDTO struct {
	PolicyID        string  `json:"policyID"`
	Version         uint32  `json:"version"`
	PlacementPoints []int64 `json:"placementPoints,omitempty"`
}

// SeriesScoringPolicyRefDTO is the definition one Series bound when it was
// created. It cannot be reselected later, so it is a read everywhere it appears.
type SeriesScoringPolicyRefDTO struct {
	PolicyID string `json:"policyID"`
	Version  uint32 `json:"version"`
}

// SeriesEditionDTO is one edition's immutable address. SupersededPath is the
// one-off path the Event answered to before conversion, kept as a permanent
// redirect so links already shared keep working.
type SeriesEditionDTO struct {
	CanonicalPath     string   `json:"canonicalPath"`
	SupersededPath    string   `json:"supersededPath,omitempty"`
	SeasonKey         string   `json:"seasonKey,omitempty"`
	SeasonLabel       string   `json:"seasonLabel,omitempty"`
	PathSegments      []string `json:"pathSegments"`
	TotalsDisposition string   `json:"totalsDisposition"`
}

// SeriesEditionManageDTO adds the Event identity the organiser desk needs to
// link an edition back to the Event page it converts.
type SeriesEditionManageDTO struct {
	SeriesEditionDTO
	EventID string `json:"eventID"`
}

// SeriesStandingDTO is one exact integer total. It appears only in organiser
// projections: totals are keyed by durable participant identity, and the public
// page has no display name to show one under.
type SeriesStandingDTO struct {
	ParticipantID string `json:"participantID"`
	Points        int64  `json:"points"`
}

// EventSeriesDTO is the anonymous Series page: its identity, its bound scoring
// policy and the editions it indexes. It exposes no opaque Series, Event or
// participant identity.
type EventSeriesDTO struct {
	Slug          string                    `json:"slug"`
	CanonicalPath string                    `json:"canonicalPath"`
	Name          string                    `json:"name"`
	Status        string                    `json:"status"`
	Version       int64                     `json:"version"`
	ScoringPolicy SeriesScoringPolicyRefDTO `json:"scoringPolicy"`
	Editions      []SeriesEditionDTO        `json:"editions"`
}

// EventSeriesManageDTO adds exactly the identities an organiser command
// requires: the Series Space that keys it, its owning Space and each edition's
// Event.
type EventSeriesManageDTO struct {
	Slug          string                    `json:"slug"`
	CanonicalPath string                    `json:"canonicalPath"`
	Name          string                    `json:"name"`
	Status        string                    `json:"status"`
	Version       int64                     `json:"version"`
	SeriesSpaceID string                    `json:"seriesSpaceID"`
	SpaceID       string                    `json:"spaceID"`
	ScoringPolicy SeriesScoringPolicyRefDTO `json:"scoringPolicy"`
	Editions      []SeriesEditionManageDTO  `json:"editions"`
	Standings     []SeriesStandingDTO       `json:"standings"`
}

// EventSeriesMutationDTO answers one conversion with both aggregates it
// touched: the Series as it now stands and the Event as it now stands, so the
// desk can redraw the Event page at its new address without a second round trip.
type EventSeriesMutationDTO struct {
	Series   EventSeriesManageDTO `json:"series"`
	Event    EventManageDTO       `json:"event"`
	Replayed bool                 `json:"-"`
}

func (m EventSeriesMutationDTO) IsReplayed() bool { return m.Replayed }

// SeriesEditionRouteInput is the organiser's explicit season-or-no-season
// choice. A season key names a season and its segments spell the address; with
// no season key the segments stand alone. The choice is committed forever, so
// leaving it unstated is a rejected command rather than a silent default.
type SeriesEditionRouteInput struct {
	SeasonKey    string   `json:"seasonKey,omitempty"`
	SeasonLabel  string   `json:"seasonLabel,omitempty"`
	PathSegments []string `json:"pathSegments"`
}

type CreateSeriesFromEventCommand struct {
	IdempotencyKey       string
	EventID              string
	ExpectedEventVersion int64
	Slug                 string
	Name                 string
	ScoringPolicyID      string
	ScoringPolicyVersion uint32
	Edition              SeriesEditionRouteInput
}

type AddEventToSeriesCommand struct {
	IdempotencyKey        string
	SeriesSpaceID         string
	ExpectedSeriesVersion int64
	EventID               string
	ExpectedEventVersion  int64
	Edition               SeriesEditionRouteInput
}

type createSeriesFromEventBody struct {
	ExpectedEventVersion int64                   `json:"expectedEventVersion"`
	Slug                 string                  `json:"slug"`
	Name                 string                  `json:"name"`
	ScoringPolicyID      string                  `json:"scoringPolicyID"`
	ScoringPolicyVersion uint32                  `json:"scoringPolicyVersion"`
	Edition              SeriesEditionRouteInput `json:"edition"`
}

type addEventToSeriesBody struct {
	ExpectedSeriesVersion int64                   `json:"expectedSeriesVersion"`
	EventID               string                  `json:"eventID"`
	ExpectedEventVersion  int64                   `json:"expectedEventVersion"`
	Edition               SeriesEditionRouteInput `json:"edition"`
}
