package api4competios

import (
	"context"
	"time"
)

// EventApplication exposes the Competios-owned Event and Tournament pages. No
// calendar capability participates. The public DTOs contain no opaque Event,
// Tournament, Competition, receipt or authority identity; protected manage DTOs
// carry the exact IDs their commands require.
type EventApplication interface {
	PublicEvents(context.Context) ([]EventDTO, error)
	PublicEventRoute(context.Context, string) (EventRouteDTO, error)
	PublicEvent(context.Context, string) (EventDTO, error)
	PublicTournament(context.Context, string) (TournamentDetailDTO, error)
	SportDescriptors(context.Context) ([]SportDescriptorDTO, error)
	TournamentActivityDescriptors(context.Context) ([]TournamentActivityDescriptorDTO, error)
	OrganiserEvents(context.Context, Principal, string) ([]EventManageDTO, error)
	OrganiserEvent(context.Context, Principal, string) (EventManageDTO, error)
	OrganiserEventAtPath(context.Context, Principal, string) (EventManageDTO, error)
	EventOwnerSpaces(context.Context, Principal) ([]EventOwnerSpaceDTO, error)
	CreateEvent(context.Context, Principal, CreateEventCommand) (EventMutationDTO, error)
	AddTournament(context.Context, Principal, AddTournamentCommand) (EventMutationDTO, error)
	PublishEvent(context.Context, Principal, PublishEventCommand) (EventMutationDTO, error)
	EnrollTournament(context.Context, Principal, EnrollTournamentCommand) (TournamentMutationDTO, error)
	LockTournamentEnrollment(context.Context, Principal, LockTournamentEnrollmentCommand) (TournamentMutationDTO, error)
	ScheduleTournamentContest(context.Context, Principal, ScheduleTournamentContestCommand) (TournamentMutationDTO, error)
	ConfirmTournamentSchedule(context.Context, Principal, ConfirmTournamentScheduleCommand) (TournamentMutationDTO, error)
	RecordTournamentResult(context.Context, Principal, RecordTournamentResultCommand) (TournamentMutationDTO, error)
}

// EventRouteDTO is safe for anonymous caches: it answers whether a cold public
// URL resolves and to which canonical spelling, exposing no opaque identity.
type EventRouteDTO struct {
	CanonicalPath string `json:"canonicalPath"`
	Alias         bool   `json:"alias"`
}

type TournamentActivityDescriptorDTO struct {
	Key                 string   `json:"key"`
	Label               string   `json:"label"`
	Description         string   `json:"description"`
	SupportedEntryKinds []string `json:"supportedEntryKinds"`
	SupportedFormats    []string `json:"supportedFormats"`
}

type SportDescriptorDTO struct {
	Key         string `json:"key"`
	LabelKey    string `json:"labelKey"`
	AllowsOther bool   `json:"allowsOther,omitempty"`
}

// ParticipationPriceDTO is the exact server-authored offer for one Tournament.
// The offer ID, version and checksum travel to the browser so a later
// registration attempt can be matched against the offer the participant saw,
// and every one of them is server-owned: a submitted amount, currency, version
// or checksum can never change an accepted offer.
type ParticipationPriceDTO struct {
	OfferID        string `json:"offerID"`
	OfferVersion   uint32 `json:"offerVersion"`
	AmountMinor    int64  `json:"amountMinor"`
	Currency       string `json:"currency"`
	ChargeBasis    string `json:"chargeBasis"`
	OfferChecksum  string `json:"offerChecksum"`
	FulfilmentMode string `json:"fulfilmentMode"`
}

type TournamentDTO struct {
	Slug               string                `json:"slug"`
	CanonicalPath      string                `json:"canonicalPath"`
	Name               string                `json:"name"`
	Description        string                `json:"description,omitempty"`
	ActivityKey        string                `json:"activityKey"`
	EntryKind          string                `json:"entryKind"`
	Format             string                `json:"format"`
	Capacity           int                   `json:"capacity"`
	Admission          string                `json:"admission"`
	Lifecycle          string                `json:"lifecycle"`
	Status             string                `json:"status"`
	Version            int64                 `json:"version"`
	CompetitionVersion int64                 `json:"competitionVersion"`
	EnrolledCount      int                   `json:"enrolledCount"`
	WaitlistedCount    int                   `json:"waitlistedCount"`
	Price              ParticipationPriceDTO `json:"price"`
}

type TournamentMatchParticipantDTO struct {
	DisplayName string `json:"displayName"`
	Rank        int    `json:"rank,omitempty"`
	Result      string `json:"result,omitempty"`
	Advanced    *bool  `json:"advanced,omitempty"`
}

type TournamentMatchDTO struct {
	Round            int                             `json:"round"`
	RoundName        string                          `json:"roundName"`
	Position         int                             `json:"position"`
	Status           string                          `json:"status"`
	SchedulingStatus string                          `json:"schedulingStatus"`
	ScheduledAt      string                          `json:"scheduledAt,omitempty"`
	Participants     []TournamentMatchParticipantDTO `json:"participants"`
}

type TournamentStandingDTO struct {
	Rank        int    `json:"rank"`
	DisplayName string `json:"displayName"`
	Played      int    `json:"played"`
	Wins        int    `json:"wins"`
	Draws       int    `json:"draws"`
	Losses      int    `json:"losses"`
	Points      int    `json:"points"`
}

type TournamentDetailDTO struct {
	EventCanonicalPath string                  `json:"eventCanonicalPath"`
	Tournament         TournamentDTO           `json:"tournament"`
	Matches            []TournamentMatchDTO    `json:"matches"`
	Standings          []TournamentStandingDTO `json:"standings,omitempty"`
	Champion           string                  `json:"champion,omitempty"`
}

type EventOwnerSpaceDTO struct {
	SpaceID   string `json:"spaceID"`
	Title     string `json:"title"`
	SpaceType string `json:"spaceType"`
}

// EventDTO carries no aggregate price. Each Tournament owns its own offer, so
// one Event may mix a free and a paid Tournament.
type EventDTO struct {
	Slug          string          `json:"slug"`
	CanonicalPath string          `json:"canonicalPath"`
	Name          string          `json:"name"`
	Description   string          `json:"description,omitempty"`
	Kind          string          `json:"kind"`
	Sport         string          `json:"sport,omitempty"`
	OtherSport    string          `json:"otherSport,omitempty"`
	Tags          []string        `json:"tags,omitempty"`
	Status        string          `json:"status"`
	Version       int64           `json:"version"`
	Tournaments   []TournamentDTO `json:"tournaments"`
}

type EntryDeskDTO struct {
	EntryID           string `json:"entryID"`
	DisplayName       string `json:"displayName"`
	PublicDisplayName bool   `json:"publicDisplayName"`
}

type ContestDeskDTO struct {
	ContestID        string   `json:"contestID"`
	Revision         int64    `json:"revision"`
	Round            int      `json:"round"`
	Position         int      `json:"position"`
	Status           string   `json:"status"`
	SchedulingStatus string   `json:"schedulingStatus"`
	EntryIDs         []string `json:"entryIDs,omitempty"`
	ScheduledAt      string   `json:"scheduledAt,omitempty"`
}

type TournamentManageDTO struct {
	TournamentDTO
	Champion      string           `json:"champion,omitempty"`
	TournamentID  string           `json:"tournamentID"`
	CompetitionID string           `json:"competitionID"`
	Entries       []EntryDeskDTO   `json:"entries"`
	Waitlist      []EntryDeskDTO   `json:"waitlist"`
	Contests      []ContestDeskDTO `json:"contests"`
}

type EventManageDTO struct {
	Slug                string                `json:"slug"`
	CanonicalPath       string                `json:"canonicalPath"`
	Name                string                `json:"name"`
	Description         string                `json:"description,omitempty"`
	Kind                string                `json:"kind"`
	Sport               string                `json:"sport,omitempty"`
	OtherSport          string                `json:"otherSport,omitempty"`
	Tags                []string              `json:"tags,omitempty"`
	Status              string                `json:"status"`
	Version             int64                 `json:"version"`
	SpaceID             string                `json:"spaceID"`
	EventID             string                `json:"eventID"`
	PrimaryTournamentID string                `json:"primaryTournamentId"`
	Tournaments         []TournamentManageDTO `json:"tournaments"`
}

type EventMutationDTO struct {
	EventManageDTO
	Replayed bool `json:"-"`
}

func (m EventMutationDTO) IsReplayed() bool { return m.Replayed }

type TournamentMutationDTO struct {
	TournamentManageDTO
	Replayed bool `json:"-"`
}

func (m TournamentMutationDTO) IsReplayed() bool { return m.Replayed }

// ParticipationPriceInput is the organiser's price intent. Only the amount,
// currency and requested fulfilment mode are accepted; the offer ID, version
// and checksum are authored by the server.
type ParticipationPriceInput struct {
	AmountMinor    int64  `json:"amountMinor"`
	Currency       string `json:"currency"`
	FulfilmentMode string `json:"fulfilmentMode,omitempty"`
}

type EventTournamentInput struct {
	Name        string                  `json:"name"`
	Description string                  `json:"description,omitempty"`
	Slug        string                  `json:"slug"`
	ActivityKey string                  `json:"activityKey"`
	EntryKind   string                  `json:"entryKind"`
	Format      string                  `json:"format"`
	Capacity    int                     `json:"capacity"`
	Admission   string                  `json:"admission"`
	Price       ParticipationPriceInput `json:"price"`
}

type CreateEventCommand struct {
	IdempotencyKey    string
	ExpectedVersion   int64
	OwnerSpaceID      string
	Slug              string
	Name              string
	Description       string
	Kind              string
	SportKey          string
	OtherSport        string
	Tags              []string
	PrimaryTournament EventTournamentInput
}

type AddTournamentCommand struct {
	IdempotencyKey       string
	EventID              string
	ExpectedEventVersion int64
	Tournament           EventTournamentInput
}

type PublishEventCommand struct {
	IdempotencyKey             string
	EventID                    string
	ExpectedEventVersion       int64
	ExpectedTournamentVersions map[string]int64
}

// TournamentDeskRef is the exact Event and Tournament a desk operation names.
// A caller never supplies a Competition ID; the server resolves it through the
// immutable mapping.
type TournamentDeskRef struct {
	EventID        string
	TournamentID   string
	IdempotencyKey string
}

type EnrollTournamentCommand struct {
	TournamentDeskRef
	ExpectedCompetitionVersion int64
	EntryID                    string
	ParticipantID              string
	DisplayName                string
	PublicDisplayName          bool
	RosterUserIDs              []string
}

type LockTournamentEnrollmentCommand struct {
	TournamentDeskRef
	ExpectedCompetitionVersion int64
	Policy                     string
	RandomSeed                 int64
	AdminOrder                 []string
	RankingSnapshotID          string
}

type ScheduleTournamentContestCommand struct {
	TournamentDeskRef
	ExpectedCompetitionVersion int64
	ContestID                  string
	WindowStartsAt             time.Time
	WindowEndsAt               time.Time
	DeadlineAt                 time.Time
}

type ConfirmTournamentScheduleCommand struct {
	TournamentDeskRef
	ExpectedCompetitionVersion int64
	ContestID                  string
	StartsAt                   time.Time
}

type RecordTournamentResultCommand struct {
	TournamentDeskRef
	ExpectedCompetitionVersion int64
	ResultID                   string
	ContestID                  string
	Placements                 []PlacementInput
}

type createEventBody struct {
	ExpectedVersion   int64                `json:"expectedVersion"`
	OwnerSpaceID      string               `json:"ownerSpaceID"`
	Slug              string               `json:"slug"`
	Name              string               `json:"name"`
	Description       string               `json:"description"`
	Kind              string               `json:"kind"`
	SportKey          string               `json:"sportKey,omitempty"`
	OtherSport        string               `json:"otherSport,omitempty"`
	Tags              []string             `json:"tags,omitempty"`
	PrimaryTournament EventTournamentInput `json:"primaryTournament"`
}

type addTournamentBody struct {
	ExpectedEventVersion int64 `json:"expectedEventVersion"`
	EventTournamentInput
}

type publishEventBody struct {
	ExpectedEventVersion       int64            `json:"expectedEventVersion"`
	ExpectedTournamentVersions map[string]int64 `json:"expectedTournamentVersions"`
}

type enrollTournamentBody struct {
	ExpectedCompetitionVersion int64    `json:"expectedCompetitionVersion"`
	EntryID                    string   `json:"entryID"`
	ParticipantID              string   `json:"participantID"`
	DisplayName                string   `json:"displayName"`
	PublicDisplayName          bool     `json:"publicDisplayName"`
	RosterUserIDs              []string `json:"rosterUserIDs,omitempty"`
}

type lockTournamentBody struct {
	ExpectedCompetitionVersion int64    `json:"expectedCompetitionVersion"`
	Policy                     string   `json:"policy"`
	RandomSeed                 int64    `json:"randomSeed,omitempty"`
	AdminOrder                 []string `json:"adminOrder,omitempty"`
	RankingSnapshotID          string   `json:"rankingSnapshotID,omitempty"`
}

type scheduleTournamentBody struct {
	ExpectedCompetitionVersion int64     `json:"expectedCompetitionVersion"`
	WindowStartsAt             time.Time `json:"windowStartsAt"`
	WindowEndsAt               time.Time `json:"windowEndsAt"`
	DeadlineAt                 time.Time `json:"deadlineAt"`
}

type confirmTournamentScheduleBody struct {
	ExpectedCompetitionVersion int64     `json:"expectedCompetitionVersion"`
	StartsAt                   time.Time `json:"startsAt"`
}

type recordTournamentResultBody struct {
	ExpectedCompetitionVersion int64            `json:"expectedCompetitionVersion"`
	ResultID                   string           `json:"resultID"`
	Placements                 []PlacementInput `json:"placements"`
}
