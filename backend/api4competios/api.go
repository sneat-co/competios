// Package api4competios exposes the bounded HTTP transport owned by Competios.
// It deliberately contains no host adapter, storage access, or Space authority.
package api4competios

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxBodyBytes       = 32 << 10
	maxJSONSafeInteger = int64(1<<53 - 1)
	publicCache        = "public, max-age=60, s-maxage=300"
	privateCache       = "private, no-store"
)

var (
	ErrNotFound     = errors.New("api4competios: not found")
	ErrUnauthorized = errors.New("api4competios: unauthorized")
	ErrForbidden    = errors.New("api4competios: forbidden")
	ErrConflict     = errors.New("api4competios: conflict")
	ErrStale        = errors.New("api4competios: stale version")
	ErrInvalid      = errors.New("api4competios: invalid request")
	ErrRateLimited  = errors.New("api4competios: rate limited")
)

var (
	slugPattern   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	keyPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)
	cursorPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
	// Selection handles are server-issued, sealed references. They intentionally
	// cannot be confused with a user, relation, roster, contest ID, or URL.
	selectionHandlePattern = regexp.MustCompile(`^ops1\.[A-Za-z0-9_-]{16,256}$`)
)

// The public DTOs mirror web/src/contracts.ts. They intentionally contain no
// Space IDs, authority evidence, contacts, private notes, or internal flags.
type PublicDatesDTO struct {
	NotAnnounced bool   `json:"-"`
	StartsAt     string `json:"startsAt"`
	EndsAt       string `json:"endsAt,omitempty"`
}

func (v PublicDatesDTO) MarshalJSON() ([]byte, error) {
	if v.NotAnnounced {
		return json.Marshal("not-announced")
	}
	return json.Marshal(struct {
		StartsAt string `json:"startsAt"`
		EndsAt   string `json:"endsAt,omitempty"`
	}{StartsAt: v.StartsAt, EndsAt: v.EndsAt})
}

type PublicCapacityDTO struct {
	Minimum   int `json:"minimum"`
	Target    int `json:"target"`
	Maximum   int `json:"maximum"`
	Confirmed int `json:"confirmed"`
}

type PublicMetricDTO struct {
	Type               string `json:"type"`
	ExactValue         int64  `json:"exactValue"`
	Source             string `json:"source"`
	VerificationStatus string `json:"verificationStatus"`
	ReportedAt         string `json:"reportedAt"`
	VerifiedAt         string `json:"verifiedAt,omitempty"`
}

type PublicPrimaryChannelDTO struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

type PublicCreatorDTO struct {
	DisplayName  string                  `json:"displayName"`
	AvatarURL    string                  `json:"avatarURL,omitempty"`
	CoarseRegion string                  `json:"coarseRegion,omitempty"`
	Category     string                  `json:"category,omitempty"`
	Primary      PublicPrimaryChannelDTO `json:"primary"`
	Status       string                  `json:"status"`
	Metrics      []PublicMetricDTO       `json:"metrics,omitempty"`
}

type PublicMomentumReceiptDTO struct {
	SourceRevision      string `json:"sourceRevision"`
	CountingRuleVersion string `json:"countingRuleVersion"`
}

type PublicMomentumDTO struct {
	AppliedCreators      int                      `json:"appliedCreators"`
	ConfirmedCreators    int                      `json:"confirmedCreators"`
	SubscribersFollowers int64                    `json:"subscribersFollowers"`
	MonthlyViews         int64                    `json:"monthlyViews"`
	ByRegion             map[string]int           `json:"byRegion,omitempty"`
	ByPlatform           map[string]int           `json:"byPlatform,omitempty"`
	Receipt              PublicMomentumReceiptDTO `json:"receipt"`
}

// PublicNavigationTargetDTO is the object form of the discriminated web union.
// Validation is the application's responsibility; the transport only serializes
// a pre-redacted public projection.
type PublicNavigationTargetDTO struct {
	Kind            string `json:"kind"`
	SeriesSlug      string `json:"seriesSlug,omitempty"`
	EditionSlug     string `json:"editionSlug,omitempty"`
	CompetitionSlug string `json:"competitionSlug,omitempty"`
	BattleReference string `json:"battleReference,omitempty"`
	DocumentVersion string `json:"documentVersion,omitempty"`
}

type PublicActionDTO struct {
	Label  string                    `json:"label"`
	Target PublicNavigationTargetDTO `json:"target"`
}

type PublicQualifierDTO struct {
	CreatorDisplayName           string `json:"creatorDisplayName"`
	Status                       string `json:"status"`
	SourceLabel                  string `json:"sourceLabel,omitempty"`
	CompetitionSlug              string `json:"competitionSlug,omitempty"`
	CommunityChampionDisplayName string `json:"communityChampionDisplayName,omitempty"`
}

type PublicEntrantDTO struct {
	DisplayName                  string `json:"displayName"`
	CreatorDisplayName           string `json:"creatorDisplayName"`
	CommunityChampionDisplayName string `json:"communityChampionDisplayName"`
}

type PublicFixtureDTO struct {
	Label                   string                     `json:"label"`
	Round                   int                        `json:"round"`
	Position                int                        `json:"position"`
	Status                  string                     `json:"status"`
	ParticipantDisplayNames []string                   `json:"participantDisplayNames,omitempty"`
	WinnerDisplayName       string                     `json:"winnerDisplayName,omitempty"`
	BattleTarget            *PublicNavigationTargetDTO `json:"battleTarget,omitempty"`
	// ScheduledAt is the organiser-confirmed start time for the contest.
	// Absent (omitted) when the contest has not yet been scheduled.
	ScheduledAt *time.Time `json:"scheduledAt,omitempty"`
}

// PublicStandingRowDTO is one entry's row in a public round-robin standings table.
type PublicStandingRowDTO struct {
	EntryID     string `json:"entryID"`
	DisplayName string `json:"displayName,omitempty"`
	Rank        int    `json:"rank"`
	Points      int    `json:"points"`
	Wins        int    `json:"wins"`
	Draws       int    `json:"draws"`
	Losses      int    `json:"losses"`
	Played      int    `json:"played"`
}

type PublicEditionDTO struct {
	Slug            string               `json:"slug"`
	CompetitionSlug string               `json:"competitionSlug"`
	Title           string               `json:"title"`
	Revision        string               `json:"revision"`
	Status          string               `json:"status"`
	Dates           PublicDatesDTO       `json:"dates"`
	Capacity        PublicCapacityDTO    `json:"capacity"`
	Champion        string               `json:"champion,omitempty"`
	Entrants        []PublicEntrantDTO   `json:"entrants,omitempty"`
	Qualifiers      []PublicQualifierDTO `json:"qualifiers,omitempty"`
	Fixtures        []PublicFixtureDTO   `json:"fixtures,omitempty"`
}

type PublicEditionSummaryDTO struct {
	Slug            string            `json:"slug"`
	CompetitionSlug string            `json:"competitionSlug"`
	Title           string            `json:"title"`
	Revision        string            `json:"revision"`
	Status          string            `json:"status"`
	Dates           PublicDatesDTO    `json:"dates"`
	Capacity        PublicCapacityDTO `json:"capacity"`
	Champion        string            `json:"champion,omitempty"`
}

type PublicSeriesSummaryDTO struct {
	Slug           string                   `json:"slug"`
	Title          string                   `json:"title"`
	Revision       string                   `json:"revision"`
	EditorialRank  *int                     `json:"editorialRank,omitempty"`
	Official       bool                     `json:"official"`
	Description    string                   `json:"description"`
	CurrentEdition *PublicEditionSummaryDTO `json:"currentEdition,omitempty"`
}

type PublicSeriesDTO struct {
	Slug           string                    `json:"slug"`
	Title          string                    `json:"title"`
	Revision       string                    `json:"revision"`
	EditorialRank  *int                      `json:"editorialRank,omitempty"`
	Official       bool                      `json:"official"`
	Description    string                    `json:"description"`
	Rules          []string                  `json:"rules,omitempty"`
	CurrentEdition *PublicEditionDTO         `json:"currentEdition,omitempty"`
	History        []PublicEditionSummaryDTO `json:"history,omitempty"`
	Creators       []PublicCreatorDTO        `json:"creators,omitempty"`
	Momentum       PublicMomentumDTO         `json:"momentum"`
	Actions        []PublicActionDTO         `json:"actions,omitempty"`
}

type PublicCompetitionDTO struct {
	Slug          string             `json:"slug"`
	Title         string             `json:"title"`
	Revision      string             `json:"revision"`
	Status        string             `json:"status"`
	Dates         PublicDatesDTO     `json:"dates"`
	Capacity      PublicCapacityDTO  `json:"capacity"`
	SeriesSlug    string             `json:"seriesSlug,omitempty"`
	LegacyAliases []string           `json:"legacyAliases,omitempty"`
	Entrants      []PublicEntrantDTO `json:"entrants,omitempty"`
	Fixtures      []PublicFixtureDTO `json:"fixtures,omitempty"`
	Champion      string             `json:"champion,omitempty"`
	// Format is the competition's format kind (e.g. "fixed-knockout",
	// "bye-capable-knockout-v1", "round-robin"). Lets the page label bracket
	// vs standings authoritatively without re-deriving it from fixture shape.
	Format string `json:"format,omitempty"`
	// Standings holds the live round-robin points table for round-robin
	// competitions. Nil/absent for knockout competitions (bracket + champion
	// already covers those).
	Standings []PublicStandingRowDTO `json:"standings,omitempty"`
}

type PublicCatalogueDTO struct {
	Revision     string                   `json:"revision"`
	Series       []PublicSeriesSummaryDTO `json:"series"`
	Competitions []PublicCompetitionDTO   `json:"competitions"`
}

type CompetitionAliasDTO struct {
	CanonicalSlug string `json:"canonicalSlug"`
}

// PublicDocumentDTO is a bounded, origin-neutral immutable document. It is
// intentionally plain text so public document rendering cannot introduce a
// rich-content or private-data escape hatch.
type PublicDocumentDTO struct {
	Version string   `json:"version"`
	Title   string   `json:"title"`
	Blocks  []string `json:"blocks"`
}

type Principal struct{ Subject string }
type TrustedClient struct{ ID string }

type BearerVerifier interface {
	VerifyBearer(context.Context, string) (Principal, error)
}
type AppCheckVerifier interface {
	VerifyAppCheck(context.Context, string) error
}
type ClientKeyResolver interface {
	// ResolveClientKey derives a trusted caller identity from server-owned
	// request context installed by the host. Browser headers are never input.
	ResolveClientKey(context.Context) (TrustedClient, error)
}
type RateLimiter interface {
	Allow(context.Context, RateLimitRequest) error
}

// RateLimitPolicy is immutable host-supplied capacity configuration for a
// Competios-owned durable limiter. It carries no caller identity or secret.
// The production constructor validates the bounded values before it creates
// durable state.
type RateLimitPolicy struct {
	// Version is a non-secret, immutable deployment policy revision. Bump it
	// when intentionally rotating a policy even if its capacity values happen
	// to be unchanged.
	Version     string
	Window      time.Duration
	MaxRequests int
	Retention   time.Duration
}

type RateLimitRequest struct {
	Principal Principal
	Client    TrustedClient
	Route     string
}

type AppCheckMode string

const (
	AppCheckDisabled AppCheckMode = "disabled"
	AppCheckOptional AppCheckMode = "optional"
	AppCheckRequired AppCheckMode = "required"
)

// Application is the only Competios behaviour this transport may call. Hosts
// wire an implementation; they do not get a place to add business logic here.
type Application interface {
	PublicCatalogue(context.Context) (PublicCatalogueDTO, error)
	PublicSeries(context.Context, string) (PublicSeriesDTO, error)
	PublicEdition(context.Context, string, string) (PublicEditionDTO, error)
	PublicCompetition(context.Context, string) (PublicCompetitionDTO, error)
	PublicCompetitionAlias(context.Context, string) (CompetitionAliasDTO, error)
	ApplicationPrivacyNotice(context.Context, string, string) (PublicDocumentDTO, error)
	CurrentApplicationPrivacyNotice(context.Context, string) (PublicDocumentDTO, error)
	ParticipationRequirements(context.Context, string, string, string) (PublicDocumentDTO, error)
	SubmitCreatorApplication(context.Context, Principal, string, SubmitCreatorApplicationCommand) (MutationDTO, error)
	MyCreatorApplication(context.Context, Principal, string, string) (CreatorApplicationDTO, error)
	WithdrawCreatorApplication(context.Context, Principal, string, WithdrawCreatorApplicationCommand) (MutationDTO, error)
	UpdateCreatorProfile(context.Context, Principal, string, CreatorProfileCommand) (MutationDTO, error)
	UpdateCreatorConsents(context.Context, Principal, string, CreatorConsentsCommand) (MutationDTO, error)
	ReportCreatorMetric(context.Context, Principal, string, CreatorMetricCommand) (MutationDTO, error)
	CreatorApplicationQueue(context.Context, Principal, string, ReviewerQueuePageRequest) (CreatorApplicationQueueDTO, error)
	ReviewCreatorApplication(context.Context, Principal, string, string, ReviewCreatorApplicationCommand) (MutationDTO, error)
	ModerateCreatorPublicListing(context.Context, Principal, string, string, ModeratePublicListingCommand) (MutationDTO, error)
	Commitment(context.Context, Principal, string, string, string, CommitmentCommand) (MutationDTO, error)
	// OrganiserOperation is the deliberately narrow, protected bridge into the
	// existing qualification, event-roster and competition services. Public
	// routes never call it, and the browser cannot provide authority evidence,
	// raw provenance, internal IDs, or a result payload.
	OrganiserOperation(context.Context, Principal, string, string, OrganiserOperationCommand) (OrganiserOperationDTO, error)
	OrganiserOperationsWorkspace(context.Context, Principal, string, string) (OrganiserOperationsWorkspaceDTO, error)

	// --- Offline-tournament organiser pilot routes ---

	// EnrollOrganiserEntry lets the organiser add a display-name person entry
	// with no account. The entrant has no Competios principal; the organiser's
	// authenticated identity is the sole authority.
	EnrollOrganiserEntry(context.Context, Principal, string, string, EnrollOrganiserEntryCommand) (OfflineMutationDTO, error)

	// RequestMatchSchedule opens a scheduling window for one contest so the
	// organiser (acting as the scheduling authority) can then confirm a start
	// time. This creates an immediate self-owned scheduling request.
	RequestMatchSchedule(context.Context, Principal, string, string, RequestMatchScheduleCommand) (OfflineMutationDTO, error)

	// ConfirmMatchSchedule records the organiser-chosen fixed start time for a
	// contest whose scheduling request is in the "negotiating" state.
	ConfirmMatchSchedule(context.Context, Principal, string, string, ConfirmMatchScheduleCommand) (OfflineMutationDTO, error)

	// RecordOrganiserResult enters the organiser-authored result for one
	// completed contest. The organiser is the sole authority; no execution
	// binding or provider receipt is required.
	RecordOrganiserResult(context.Context, Principal, string, string, RecordOrganiserResultCommand) (OfflineMutationDTO, error)

	// AdjudicateContest applies a void / replay / forfeit correction to a
	// previously recorded contest result.
	AdjudicateContest(context.Context, Principal, string, string, AdjudicateContestCommand) (OfflineMutationDTO, error)
}

// OrganiserOperationsReadiness is optional so focused transport fakes do not
// need production composition. A real application that exposes organiser
// operation routes must prove at startup that its trusted adapter exists.
type OrganiserOperationsReadiness interface {
	OrganiserOperationsConfigured() bool
}

type SubmitCreatorApplicationCommand struct {
	IdempotencyKey            string
	EditionSlug               string
	DisplayName               string
	Platform                  string
	ChannelURL                string
	CoarseRegion              string
	Category                  string
	Contact                   string
	Motivation                string
	QualifierPlan             string
	ListingConsent            bool
	MetricsConsent            bool
	ApplicationNoticeAccepted bool
	ApplicationNoticeVersion  string
	InitialMetrics            []InitialMetricInput
}

// InitialMetricInput is deliberately limited to a metric kind and exact
// count. The facade derives channel identity/platform, source, verification,
// provenance and observation time from trusted application context.
type InitialMetricInput struct {
	Type       string
	ExactValue int64
}
type ReviewCreatorApplicationCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	State           string
	Reason          string
	ReviewerNotes   string
}
type WithdrawCreatorApplicationCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	Reason          string
}

// CreatorProfileCommand deliberately contains only public profile attributes.
// Contact, application free text and audit provenance are not updateable
// through this self-service route.
type CreatorProfileCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	DisplayName     string
	Platform        string
	ChannelURL      string
	CoarseRegion    string
	Category        string
}
type CreatorConsentsCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	ListingConsent  bool
	MetricsConsent  bool
}

// CreatorMetricCommand accepts an assertion only. The application facade
// derives its channel, platform, source, verification, recorder and time.
type CreatorMetricCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	Type            string
	ExactValue      int64
}
type ModeratePublicListingCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	Hidden          bool
}
type CommitmentCommand struct {
	IdempotencyKey  string
	ExpectedVersion int64
	Action          string
	TermsVersion    string
	Reason          string
}
type MutationDTO struct {
	SeriesVersion    int64  `json:"seriesVersion"`
	CreatorID        string `json:"creatorID,omitempty"`
	ApplicationState string `json:"applicationState,omitempty"`
	CommitmentState  string `json:"commitmentState,omitempty"`
	Replayed         bool   `json:"replayed"`
}

// replayedMutation is how a written answer tells the transport it resumed a
// command rather than performing one. Every mutation DTO answers it beside its
// own Replayed field, so the header cannot drift from the payload.
type replayedMutation interface{ IsReplayed() bool }

func (m MutationDTO) IsReplayed() bool { return m.Replayed }

// OrganiserOperationAction names a lifecycle step. Each command is persisted
// under IdempotencyKey by the underlying aggregate service; ExpectedVersion is
// required for every mutation so a stale organiser console cannot overwrite a
// newer tournament state.
type OrganiserOperationAction string

const (
	OrganiserOperationQualifyChampion        OrganiserOperationAction = "qualify-champion"
	OrganiserOperationCorrectQualifiedRoster OrganiserOperationAction = "correct-qualified-roster"
	OrganiserOperationLockQualifiedRoster    OrganiserOperationAction = "lock-qualified-roster"
	OrganiserOperationLockBracket            OrganiserOperationAction = "lock-bracket"
	OrganiserOperationLaunchContest          OrganiserOperationAction = "launch-contest"
)

// OrganiserOperationCommand accepts exactly one sealed selection handle from
// a protected Competios-owned read projection. The handle binds the intended
// creator/champion/evidence/roster/contest selection to the current organiser
// and operation. It is not an internal identifier and cannot be replaced with
// browser-authored authority or provenance.
type OrganiserOperationCommand struct {
	Action          OrganiserOperationAction
	IdempotencyKey  string
	ExpectedVersion int64
	SelectionHandle string
}

type OrganiserOperationDTO struct {
	CompetitionVersion int64  `json:"competitionVersion"`
	Action             string `json:"action"`
	Replayed           bool   `json:"replayed"`
}

func (m OrganiserOperationDTO) IsReplayed() bool { return m.Replayed }

// OrganiserOperationsWorkspaceDTO is a protected, bounded set of sealed
// action choices. It intentionally discloses no creator, champion, relation,
// roster, contest, authority, or provenance identifiers.
type OrganiserOperationsWorkspaceDTO struct {
	CompetitionVersion int64                         `json:"competitionVersion"`
	Options            []OrganiserOperationOptionDTO `json:"options"`
}
type OrganiserOperationOptionDTO struct {
	Action          string `json:"action"`
	Label           string `json:"label"`
	SelectionHandle string `json:"selectionHandle"`
}

// EditionCommitmentDTO is one creator's participation state for one selected
// edition. Protected readers select its edition explicitly so an application
// that spans many editions never turns into an unbounded wire collection.
type EditionCommitmentDTO struct {
	EditionSlug         string                     `json:"editionSlug"`
	State               string                     `json:"state"`
	TermsVersion        string                     `json:"termsVersion,omitempty"`
	TermsDocumentTarget *PublicNavigationTargetDTO `json:"termsDocumentTarget,omitempty"`
}
type CreatorApplicationDTO struct {
	CreatorID            string                  `json:"creatorID"`
	State                string                  `json:"state"`
	SeriesVersion        int64                   `json:"seriesVersion"`
	SubmittedEditionSlug string                  `json:"submittedEditionSlug"`
	Commitment           EditionCommitmentDTO    `json:"commitment"`
	Profile              CreatorPublicProfileDTO `json:"profile"`
	ListingConsent       bool                    `json:"listingConsent"`
	MetricsConsent       bool                    `json:"metricsConsent"`
	PubliclyHidden       bool                    `json:"publiclyHidden"`
}

// CreatorPublicProfileDTO is safe for the owning creator and contains no
// private application fields. It is intentionally shared by self-service and
// reviewer projections instead of introducing a parallel profile type.
type CreatorPublicProfileDTO struct {
	DisplayName  string                  `json:"displayName"`
	AvatarURL    string                  `json:"avatarURL,omitempty"`
	CoarseRegion string                  `json:"coarseRegion,omitempty"`
	Category     string                  `json:"category,omitempty"`
	Primary      PublicPrimaryChannelDTO `json:"primary"`
}
type ReviewerApplicationDTO struct {
	CreatorID            string                  `json:"creatorID"`
	State                string                  `json:"state"`
	SeriesVersion        int64                   `json:"seriesVersion"`
	SubmittedEditionSlug string                  `json:"submittedEditionSlug"`
	Commitment           EditionCommitmentDTO    `json:"commitment"`
	DisplayName          string                  `json:"displayName"`
	Primary              PublicPrimaryChannelDTO `json:"primary"`
	CoarseRegion         string                  `json:"coarseRegion,omitempty"`
	Category             string                  `json:"category,omitempty"`
	ListingConsent       bool                    `json:"listingConsent"`
	MetricsConsent       bool                    `json:"metricsConsent"`
	PubliclyHidden       bool                    `json:"publiclyHidden"`
	Contact              string                  `json:"contact,omitempty"`
	Motivation           string                  `json:"motivation,omitempty"`
	QualifierPlan        string                  `json:"qualifierPlan,omitempty"`
	ReviewerNotes        string                  `json:"reviewerNotes,omitempty"`
	DeclineReason        string                  `json:"declineReason,omitempty"`
}
type ReviewerQueuePageRequest struct {
	Cursor      string
	Limit       int
	EditionSlug string
}
type CreatorApplicationQueueDTO struct {
	Revision     string                   `json:"revision"`
	Applications []ReviewerApplicationDTO `json:"applications"`
	NextCursor   string                   `json:"nextCursor,omitempty"`
}

// Config uses AppCheckRequired whenever a web client configuration publishes
// an App Check site key. Optional and disabled modes exist only for deployments
// that do not publish client App Check configuration.
type Config struct {
	Application              Application
	BearerVerifier           BearerVerifier
	AppCheckMode             AppCheckMode
	AppCheckVerifier         AppCheckVerifier
	ClientAppCheckConfigured bool
	ClientKeyResolver        ClientKeyResolver
	RateLimiter              RateLimiter
}

// ProductionHandler validates every required production dependency up front.
// Handler is intentionally lenient enough for focused httptest fakes.
func ProductionHandler(config Config) (http.Handler, error) {
	if config.Application == nil || config.BearerVerifier == nil || config.AppCheckVerifier == nil || config.ClientKeyResolver == nil || config.RateLimiter == nil {
		return nil, errors.New("api4competios: incomplete production configuration")
	}
	if config.AppCheckMode != AppCheckDisabled && config.AppCheckMode != AppCheckOptional && config.AppCheckMode != AppCheckRequired {
		return nil, errors.New("api4competios: invalid app check mode")
	}
	if config.ClientAppCheckConfigured && config.AppCheckMode != AppCheckRequired {
		return nil, errors.New("api4competios: client App Check requires required verification mode")
	}
	readiness, ok := config.Application.(OrganiserOperationsReadiness)
	if !ok || !readiness.OrganiserOperationsConfigured() {
		return nil, errors.New("api4competios: organiser operations adapter is required")
	}
	return Handler(config), nil
}

func Handler(config Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serve(config, w, r) })
}

func serve(c Config, w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	segments := splitPath(r.URL.Path)
	if len(segments) < 3 || segments[0] != "v1" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if segments[1] == "public" {
		servePublic(c, w, r, segments[2:])
		return
	}
	serveProtected(c, w, r, segments[1:])
}

func servePublic(c Config, w http.ResponseWriter, r *http.Request, p []string) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if c.Application == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if servePublicRegistrationDraft(c, w, r, p) {
		return
	}
	if servePublicEvents(c, w, r, p) {
		return
	}
	if servePublicEventRoute(c, w, r, p) {
		return
	}
	if servePublicEventSeries(c, w, r, p) {
		return
	}
	var value any
	var err error
	switch {
	case len(p) == 1 && p[0] == "catalogue":
		value, err = c.Application.PublicCatalogue(r.Context())
	case len(p) == 2 && p[0] == "series" && validSlug(p[1]):
		value, err = c.Application.PublicSeries(r.Context(), p[1])
	case len(p) == 4 && p[0] == "series" && p[2] == "editions" && validSlug(p[1]) && validSlug(p[3]):
		value, err = c.Application.PublicEdition(r.Context(), p[1], p[3])
	case len(p) == 4 && p[0] == "series" && p[2] == "application-privacy-notices" && validSlug(p[1]) && p[3] == "current":
		value, err = c.Application.CurrentApplicationPrivacyNotice(r.Context(), p[1])
	case len(p) == 4 && p[0] == "series" && p[2] == "application-privacy-notices" && validSlug(p[1]) && validID(p[3]):
		value, err = c.Application.ApplicationPrivacyNotice(r.Context(), p[1], p[3])
	case len(p) == 6 && p[0] == "series" && p[2] == "editions" && p[4] == "participation-requirements" && validSlug(p[1]) && validSlug(p[3]) && validID(p[5]):
		value, err = c.Application.ParticipationRequirements(r.Context(), p[1], p[3], p[5])
	case len(p) == 2 && p[0] == "competitions" && validSlug(p[1]):
		value, err = c.Application.PublicCompetition(r.Context(), p[1])
	case len(p) == 2 && p[0] == "competition-aliases" && validSlug(p[1]):
		value, err = c.Application.PublicCompetitionAlias(r.Context(), p[1])
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		writeApplicationError(w, err, false)
		return
	}
	writePublicJSON(w, r, value, revision(value))
}

func serveProtected(c Config, w http.ResponseWriter, r *http.Request, p []string) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	// Series conversion claims /organiser/events/{id}/series, so it is offered
	// the request before the Event desk, which owns every other path there.
	if serveOrganiserSeries(c, w, r, p) {
		return
	}
	if serveOrganiserEvents(c, w, r, p) {
		return
	}
	if serveEventOwnerSpaces(c, w, r, p) {
		return
	}
	if serveParticipantRegistrations(c, w, r, p) {
		return
	}
	if c.Application == nil || c.BearerVerifier == nil || c.ClientKeyResolver == nil || c.RateLimiter == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	route, found := classifyProtectedRoute(r.Method, p)
	if !found {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	principal, _, ok := authenticate(c, w, r, route.rateLimitKey)
	if !ok {
		return
	}
	switch route.kind {
	case protectedRouteSubmit:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body submitBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validSubmit(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		command := SubmitCreatorApplicationCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), EditionSlug: body.EditionSlug, DisplayName: body.DisplayName, Platform: body.Platform, ChannelURL: body.ChannelURL, CoarseRegion: body.CoarseRegion, Category: body.Category, Contact: body.Contact, Motivation: body.Motivation, QualifierPlan: body.QualifierPlan, ListingConsent: body.ListingConsent, MetricsConsent: body.MetricsConsent, ApplicationNoticeAccepted: body.ApplicationNoticeAccepted, ApplicationNoticeVersion: body.ApplicationNoticeVersion, InitialMetrics: mapInitialMetrics(body.InitialMetrics)}
		value, err := c.Application.SubmitCreatorApplication(r.Context(), principal, route.seriesSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	case protectedRouteMe:
		editionSlug, valid := selectedEdition(r.URL.RawQuery)
		if !valid {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.MyCreatorApplication(r.Context(), principal, route.seriesSlug, editionSlug)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteWithdraw:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body withdrawBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validWithdraw(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.WithdrawCreatorApplication(r.Context(), principal, route.seriesSlug, WithdrawCreatorApplicationCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, Reason: body.Reason})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteProfile:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body profileBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validProfile(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.UpdateCreatorProfile(r.Context(), principal, route.seriesSlug, CreatorProfileCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, DisplayName: body.DisplayName, Platform: body.Platform, ChannelURL: body.ChannelURL, CoarseRegion: body.CoarseRegion, Category: body.Category})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteConsents:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body consentsBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validConsents(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.UpdateCreatorConsents(r.Context(), principal, route.seriesSlug, CreatorConsentsCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, ListingConsent: *body.ListingConsent, MetricsConsent: *body.MetricsConsent})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteMetric:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body metricBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validMetric(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.ReportCreatorMetric(r.Context(), principal, route.seriesSlug, CreatorMetricCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, Type: body.Type, ExactValue: body.ExactValue})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteQueue:
		page, valid := reviewerQueuePage(r.URL.RawQuery)
		if !valid {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.CreatorApplicationQueue(r.Context(), principal, route.seriesSlug, page)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteReview:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body reviewBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validReview(body) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.ReviewCreatorApplication(r.Context(), principal, route.seriesSlug, route.creatorID, ReviewCreatorApplicationCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, State: body.State, Reason: body.Reason, ReviewerNotes: body.ReviewerNotes})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteModerateListing:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body moderateListingBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || body.Hidden == nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.ModerateCreatorPublicListing(r.Context(), principal, route.seriesSlug, route.creatorID, ModeratePublicListingCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, Hidden: *body.Hidden})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteCommitment:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body commitmentBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validCommitment(body, route.action) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.Commitment(r.Context(), principal, route.seriesSlug, route.creatorID, route.editionSlug, CommitmentCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, Action: route.action, TermsVersion: body.TermsVersion, Reason: body.Reason})
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteOrganiserOperationsWorkspace:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		value, err := c.Application.OrganiserOperationsWorkspace(r.Context(), principal, route.seriesSlug, route.editionSlug)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteOrganiserOperation:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body organiserOperationBody
		if !decodeBody(w, r, &body) {
			return
		}
		expectedVersion, validVersion := expectedVersion(r, body.ExpectedVersion)
		body.ExpectedVersion = expectedVersion
		if !validVersion || !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validOrganiserOperation(body, route.action) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		command := OrganiserOperationCommand{Action: OrganiserOperationAction(route.action), IdempotencyKey: r.Header.Get("Idempotency-Key"), ExpectedVersion: body.ExpectedVersion, SelectionHandle: body.SelectionHandle}
		value, err := c.Application.OrganiserOperation(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusOK, value)
	case protectedRouteOfflineEnrollEntry:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body enrollOrganiserEntryBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || !validID(body.EntryID) || !validText(body.DisplayName, 120, true) || body.ExpectedVersion < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		command := EnrollOrganiserEntryCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), EntryID: body.EntryID, DisplayName: body.DisplayName}
		value, err := c.Application.EnrollOrganiserEntry(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	case protectedRouteOfflineRequestSchedule:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body requestMatchScheduleBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || body.ContestID != route.contestID || body.WindowStartsAt == "" || body.WindowEndsAt == "" || body.DeadlineAt == "" || body.ExpectedVersion < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		command := RequestMatchScheduleCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ContestID: body.ContestID, WindowStartsAt: body.WindowStartsAt, WindowEndsAt: body.WindowEndsAt, DeadlineAt: body.DeadlineAt}
		value, err := c.Application.RequestMatchSchedule(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	case protectedRouteOfflineConfirmSchedule:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body confirmMatchScheduleBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || body.ContestID != route.contestID || body.StartsAt == "" || body.ExpectedVersion < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		command := ConfirmMatchScheduleCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ContestID: body.ContestID, StartsAt: body.StartsAt}
		value, err := c.Application.ConfirmMatchSchedule(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	case protectedRouteOfflineRecordResult:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body recordOrganiserResultBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || body.ContestID != route.contestID || !validID(body.ResultID) || len(body.Placements) < 1 || body.ExpectedVersion < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		placements := make([]PlacementInput, len(body.Placements))
		for i, p := range body.Placements {
			placements[i] = PlacementInput(p)
		}
		command := RecordOrganiserResultCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), ResultID: body.ResultID, ContestID: body.ContestID, Placements: placements}
		value, err := c.Application.RecordOrganiserResult(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	case protectedRouteOfflineAdjudicate:
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var body adjudicateContestBody
		if !decodeBody(w, r, &body) {
			return
		}
		if !validKeyHeader(r.Header.Get("Idempotency-Key")) || body.ContestID != route.contestID || !validID(body.AdjudicationID) || !validAdjudicationAction(body.Action) || body.Reason == "" || body.ExpectedRevision < 1 || body.ExpectedVersion < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		placements := make([]PlacementInput, len(body.Placements))
		for i, p := range body.Placements {
			placements[i] = PlacementInput(p)
		}
		command := AdjudicateContestCommand{IdempotencyKey: r.Header.Get("Idempotency-Key"), AdjudicationID: body.AdjudicationID, ContestID: body.ContestID, Action: body.Action, Reason: body.Reason, ExpectedRevision: body.ExpectedRevision, ForfeitedEntryID: body.ForfeitedEntryID, Placements: placements}
		value, err := c.Application.AdjudicateContest(r.Context(), principal, route.seriesSlug, route.editionSlug, command)
		if err != nil {
			writeApplicationError(w, err, true)
			return
		}
		writePrivateJSON(w, http.StatusAccepted, value)
	default:
		writeError(w, http.StatusNotFound, "not_found")
	}
}

type protectedRouteKind uint8

const (
	protectedRouteSubmit protectedRouteKind = iota + 1
	protectedRouteMe
	protectedRouteWithdraw
	protectedRouteProfile
	protectedRouteConsents
	protectedRouteMetric
	protectedRouteQueue
	protectedRouteReview
	protectedRouteModerateListing
	protectedRouteCommitment
	protectedRouteOrganiserOperationsWorkspace
	protectedRouteOrganiserOperation
	// Offline organiser pilot routes.
	protectedRouteOfflineEnrollEntry
	protectedRouteOfflineRequestSchedule
	protectedRouteOfflineConfirmSchedule
	protectedRouteOfflineRecordResult
	protectedRouteOfflineAdjudicate
)

type protectedRoute struct {
	kind         protectedRouteKind
	rateLimitKey string
	seriesSlug   string
	creatorID    string
	editionSlug  string
	action       string
	contestID    string // offline pilot: per-contest operations
}

func classifyProtectedRoute(method string, p []string) (protectedRoute, bool) {
	if len(p) < 3 || p[0] != "series" || !validSlug(p[1]) {
		return protectedRoute{}, false
	}
	base := protectedRoute{seriesSlug: p[1]}
	if len(p) == 5 && method == http.MethodGet && p[2] == "editions" && validSlug(p[3]) && p[4] == "organiser-operations" {
		base.kind, base.rateLimitKey, base.editionSlug = protectedRouteOrganiserOperationsWorkspace, "organiser-operations.workspace", p[3]
		return base, true
	}
	if len(p) == 6 && method == http.MethodPost && p[2] == "editions" && validSlug(p[3]) && p[4] == "organiser-operations" && validOrganiserOperationAction(p[5]) {
		base.kind, base.rateLimitKey, base.editionSlug, base.action = protectedRouteOrganiserOperation, "organiser-operations."+p[5], p[3], p[5]
		return base, true
	}
	// Offline organiser pilot routes: /v1/series/{slug}/editions/{editionSlug}/offline/...
	if len(p) >= 5 && method == http.MethodPost && p[2] == "editions" && validSlug(p[3]) && p[4] == "offline" {
		base.editionSlug = p[3]
		switch {
		case len(p) == 6 && p[5] == "entries":
			base.kind, base.rateLimitKey = protectedRouteOfflineEnrollEntry, "offline.enroll"
			return base, true
		case len(p) == 8 && p[5] == "contests" && validID(p[6]) && p[7] == "request-schedule":
			base.kind, base.rateLimitKey, base.contestID = protectedRouteOfflineRequestSchedule, "offline.request-schedule", p[6]
			return base, true
		case len(p) == 8 && p[5] == "contests" && validID(p[6]) && p[7] == "confirm-schedule":
			base.kind, base.rateLimitKey, base.contestID = protectedRouteOfflineConfirmSchedule, "offline.confirm-schedule", p[6]
			return base, true
		case len(p) == 8 && p[5] == "contests" && validID(p[6]) && p[7] == "result":
			base.kind, base.rateLimitKey, base.contestID = protectedRouteOfflineRecordResult, "offline.result", p[6]
			return base, true
		case len(p) == 8 && p[5] == "contests" && validID(p[6]) && p[7] == "adjudication":
			base.kind, base.rateLimitKey, base.contestID = protectedRouteOfflineAdjudicate, "offline.adjudicate", p[6]
			return base, true
		}
	}
	if p[2] != "creator-applications" {
		return protectedRoute{}, false
	}
	switch {
	case len(p) == 3 && method == http.MethodPost:
		base.kind, base.rateLimitKey = protectedRouteSubmit, "creator-applications.submit"
	case len(p) == 3 && method == http.MethodGet:
		base.kind, base.rateLimitKey = protectedRouteQueue, "creator-applications.queue"
	case len(p) == 4 && method == http.MethodGet && p[3] == "me":
		base.kind, base.rateLimitKey = protectedRouteMe, "creator-applications.me"
	case len(p) == 5 && method == http.MethodPost && p[3] == "me" && p[4] == "withdraw":
		base.kind, base.rateLimitKey = protectedRouteWithdraw, "creator-applications.withdraw"
	case len(p) == 5 && method == http.MethodPost && p[3] == "me" && p[4] == "profile":
		base.kind, base.rateLimitKey = protectedRouteProfile, "creator-applications.profile"
	case len(p) == 5 && method == http.MethodPost && p[3] == "me" && p[4] == "consents":
		base.kind, base.rateLimitKey = protectedRouteConsents, "creator-applications.consents"
	case len(p) == 5 && method == http.MethodPost && p[3] == "me" && p[4] == "metrics":
		base.kind, base.rateLimitKey = protectedRouteMetric, "creator-applications.metrics"
	case len(p) == 5 && method == http.MethodPost && validID(p[3]) && p[4] == "review":
		base.kind, base.rateLimitKey, base.creatorID = protectedRouteReview, "creator-applications.review", p[3]
	case len(p) == 5 && method == http.MethodPost && validID(p[3]) && p[4] == "public-listing":
		base.kind, base.rateLimitKey, base.creatorID = protectedRouteModerateListing, "creator-applications.moderate-listing", p[3]
	case len(p) == 7 && method == http.MethodPost && validID(p[3]) && p[4] == "commitments" && validSlug(p[5]) && validCommitmentAction(p[6]):
		base.kind, base.creatorID, base.editionSlug, base.action = protectedRouteCommitment, p[3], p[5], p[6]
		base.rateLimitKey = commitmentRateLimitKey(p[6])
	default:
		return protectedRoute{}, false
	}
	return base, true
}

func commitmentRateLimitKey(action string) string {
	switch action {
	case "invite":
		return "creator-commitments.invite"
	case "accept":
		return "creator-commitments.accept"
	case "decline":
		return "creator-commitments.decline"
	case "confirm":
		return "creator-commitments.confirm"
	case "revoke":
		return "creator-commitments.revoke"
	case "correct":
		return "creator-commitments.correct"
	default:
		return ""
	}
}

func authenticate(c Config, w http.ResponseWriter, r *http.Request, route string) (Principal, TrustedClient, bool) {
	// Bearer authentication deliberately comes first: no application lookup,
	// App Check result, client key, rate-limit decision, or replay is exposed to
	// an unauthenticated caller.
	authorization := r.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "Bearer ") || strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer ")) == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return Principal{}, TrustedClient{}, false
	}
	principal, err := c.BearerVerifier.VerifyBearer(r.Context(), strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer ")))
	if err != nil || principal.Subject == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return Principal{}, TrustedClient{}, false
	}
	if c.AppCheckMode == AppCheckRequired || (c.AppCheckMode == AppCheckOptional && r.Header.Get("X-Firebase-AppCheck") != "") {
		if c.AppCheckVerifier == nil || c.AppCheckVerifier.VerifyAppCheck(r.Context(), r.Header.Get("X-Firebase-AppCheck")) != nil {
			writeError(w, http.StatusForbidden, "forbidden")
			return Principal{}, TrustedClient{}, false
		}
	}
	client, err := c.ClientKeyResolver.ResolveClientKey(r.Context())
	if err != nil || client.ID == "" {
		writeError(w, http.StatusForbidden, "forbidden")
		return Principal{}, TrustedClient{}, false
	}
	if err = c.RateLimiter.Allow(r.Context(), RateLimitRequest{Principal: principal, Client: client, Route: route}); err != nil {
		if errors.Is(err, ErrRateLimited) {
			writeError(w, http.StatusTooManyRequests, "rate_limited")
		} else {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
		}
		return Principal{}, TrustedClient{}, false
	}
	return principal, client, true
}

type submitBody struct {
	EditionSlug               string              `json:"editionSlug"`
	DisplayName               string              `json:"displayName"`
	Platform                  string              `json:"platform"`
	ChannelURL                string              `json:"channelURL"`
	CoarseRegion              string              `json:"coarseRegion,omitempty"`
	Category                  string              `json:"category,omitempty"`
	Contact                   string              `json:"contact"`
	Motivation                string              `json:"motivation"`
	QualifierPlan             string              `json:"qualifierPlan"`
	ListingConsent            bool                `json:"listingConsent"`
	MetricsConsent            bool                `json:"metricsConsent"`
	ApplicationNoticeAccepted bool                `json:"applicationNoticeAccepted"`
	ApplicationNoticeVersion  string              `json:"applicationNoticeVersion"`
	InitialMetrics            []initialMetricBody `json:"initialMetrics"`
}
type initialMetricBody struct {
	Type       string `json:"type"`
	ExactValue int64  `json:"exactValue"`
}
type reviewBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	State           string `json:"state"`
	Reason          string `json:"reason,omitempty"`
	ReviewerNotes   string `json:"reviewerNotes,omitempty"`
}
type withdrawBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	Reason          string `json:"reason,omitempty"`
}
type profileBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	DisplayName     string `json:"displayName"`
	Platform        string `json:"platform"`
	ChannelURL      string `json:"channelURL"`
	CoarseRegion    string `json:"coarseRegion,omitempty"`
	Category        string `json:"category,omitempty"`
}
type consentsBody struct {
	ExpectedVersion int64 `json:"expectedVersion"`
	ListingConsent  *bool `json:"listingConsent"`
	MetricsConsent  *bool `json:"metricsConsent"`
}
type metricBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	Type            string `json:"type"`
	ExactValue      int64  `json:"exactValue"`
}
type moderateListingBody struct {
	ExpectedVersion int64 `json:"expectedVersion"`
	Hidden          *bool `json:"hidden"`
}
type commitmentBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	TermsVersion    string `json:"termsVersion,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// organiserOperationBody intentionally carries only a sealed selection handle
// issued by protected, server-derived operations data. No authority grant,
// rule version, roster member, source result, or ordered result can be supplied
// by the browser.
type organiserOperationBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	SelectionHandle string `json:"selectionHandle"`
}

// OfflineMutationDTO is the response for offline organiser mutation routes.
// It carries the new competition aggregate version so callers can chain
// subsequent requests with a valid expectedVersion.
type OfflineMutationDTO struct {
	CompetitionVersion int64 `json:"competitionVersion"`
	Replayed           bool  `json:"replayed"`
}

func (m OfflineMutationDTO) IsReplayed() bool { return m.Replayed }

// EnrollOrganiserEntryCommand enrolls a display-name person entry on behalf of
// the organiser. The entrant has no Competios account and no Sneat principal.
// EntryID is a caller-supplied stable opaque identifier for idempotency.
type EnrollOrganiserEntryCommand struct {
	IdempotencyKey string
	EntryID        string
	DisplayName    string
}

// RequestMatchScheduleCommand opens a scheduling window for one contest. For
// the offline pilot the organiser IS the scheduling authority, so the window
// can be a tight interval around the intended fixed time. ContestID is the
// string identifier of the contest within the competition.
type RequestMatchScheduleCommand struct {
	IdempotencyKey string
	ContestID      string
	WindowStartsAt string // RFC3339
	WindowEndsAt   string // RFC3339
	DeadlineAt     string // RFC3339
}

// ConfirmMatchScheduleCommand records the organiser-chosen start time for a
// contest in the "negotiating" scheduling state.
type ConfirmMatchScheduleCommand struct {
	IdempotencyKey string
	ContestID      string
	StartsAt       string // RFC3339
}

// PlacementInput is one entry's placement in an organiser-recorded result.
type PlacementInput struct {
	EntryID string `json:"entryID"`
	Rank    int    `json:"rank"`
	Status  string `json:"status"` // "finished" | "forfeited" | "did-not-finish" | "disqualified"
}

// RecordOrganiserResultCommand carries the organiser-authored result for one
// contest. All placed entries must appear in Placements.
type RecordOrganiserResultCommand struct {
	IdempotencyKey string
	ResultID       string
	ContestID      string
	Placements     []PlacementInput
}

// AdjudicateContestCommand applies an administrative correction to a contest.
// Action is one of "void", "replay", "forfeit". ForfeitedEntryID is required
// for "forfeit" and must be omitted for other actions.
type AdjudicateContestCommand struct {
	IdempotencyKey   string
	AdjudicationID   string
	ContestID        string
	Action           string
	Reason           string
	ExpectedRevision int64
	ForfeitedEntryID string           // for "forfeit" only
	Placements       []PlacementInput // for "replay" only
}

// --- offline organiser HTTP request bodies ---

type enrollOrganiserEntryBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	EntryID         string `json:"entryID"`
	DisplayName     string `json:"displayName"`
}

type requestMatchScheduleBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	ContestID       string `json:"contestID"`
	WindowStartsAt  string `json:"windowStartsAt"`
	WindowEndsAt    string `json:"windowEndsAt"`
	DeadlineAt      string `json:"deadlineAt"`
}

type confirmMatchScheduleBody struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	ContestID       string `json:"contestID"`
	StartsAt        string `json:"startsAt"`
}

type placementBody struct {
	EntryID string `json:"entryID"`
	Rank    int    `json:"rank"`
	Status  string `json:"status"`
}

type recordOrganiserResultBody struct {
	ExpectedVersion int64           `json:"expectedVersion"`
	ResultID        string          `json:"resultID"`
	ContestID       string          `json:"contestID"`
	Placements      []placementBody `json:"placements"`
}

type adjudicateContestBody struct {
	ExpectedVersion  int64           `json:"expectedVersion"`
	AdjudicationID   string          `json:"adjudicationID"`
	ContestID        string          `json:"contestID"`
	Action           string          `json:"action"`
	Reason           string          `json:"reason"`
	ExpectedRevision int64           `json:"expectedRevision"`
	ForfeitedEntryID string          `json:"forfeitedEntryID,omitempty"`
	Placements       []placementBody `json:"placements,omitempty"`
}

func validSubmit(b submitBody) bool {
	return validSlug(b.EditionSlug) && validText(b.DisplayName, 80, true) && validText(b.Platform, 80, true) && validHTTPSURL(b.ChannelURL, 500) && validText(b.CoarseRegion, 80, false) && validText(b.Category, 80, false) && validText(b.Contact, 320, true) && validText(b.Motivation, 2000, true) && validText(b.QualifierPlan, 2000, true) && b.ApplicationNoticeAccepted && validID(b.ApplicationNoticeVersion) && validInitialMetrics(b.InitialMetrics)
}

func validInitialMetrics(values []initialMetricBody) bool {
	if len(values) != 2 {
		return false
	}
	seen := make(map[string]bool, len(values))
	audience, monthlyViews := false, false
	for _, value := range values {
		if value.ExactValue < 0 || value.ExactValue > maxJSONSafeInteger || seen[value.Type] {
			return false
		}
		seen[value.Type] = true
		switch value.Type {
		case "subscribers", "followers":
			if audience {
				return false
			}
			audience = true
		case "monthly-views":
			monthlyViews = true
		default:
			return false
		}
	}
	return audience && monthlyViews
}

func mapInitialMetrics(values []initialMetricBody) []InitialMetricInput {
	result := make([]InitialMetricInput, 0, len(values))
	for _, value := range values {
		result = append(result, InitialMetricInput(value))
	}
	return result
}
func validReview(b reviewBody) bool {
	return b.ExpectedVersion > 0 && (b.State == "under-review" || b.State == "shortlisted" || b.State == "approved" || b.State == "declined") && validText(b.Reason, 2000, b.State == "declined") && validText(b.ReviewerNotes, 4000, false)
}
func validWithdraw(b withdrawBody) bool {
	return b.ExpectedVersion > 0 && validText(b.Reason, 2000, false)
}
func validProfile(b profileBody) bool {
	return b.ExpectedVersion > 0 && validText(b.DisplayName, 80, true) && validText(b.Platform, 80, true) && validHTTPSURL(b.ChannelURL, 500) && validText(b.CoarseRegion, 80, false) && validText(b.Category, 80, false)
}
func validConsents(b consentsBody) bool {
	return b.ExpectedVersion > 0 && b.ListingConsent != nil && b.MetricsConsent != nil
}
func validMetric(b metricBody) bool {
	return b.ExpectedVersion > 0 && b.ExactValue >= 0 && b.ExactValue <= maxJSONSafeInteger && (b.Type == "subscribers" || b.Type == "followers" || b.Type == "monthly-views")
}
func validCommitment(b commitmentBody, action string) bool {
	if b.ExpectedVersion < 1 {
		return false
	}
	if action == "invite" {
		return validText(b.TermsVersion, 128, true)
	}
	return validText(b.Reason, 2000, action == "revoke" || action == "correct")
}
func validOrganiserOperationAction(action string) bool {
	switch OrganiserOperationAction(action) {
	case OrganiserOperationQualifyChampion, OrganiserOperationCorrectQualifiedRoster, OrganiserOperationLockQualifiedRoster, OrganiserOperationLockBracket, OrganiserOperationLaunchContest:
		return true
	default:
		return false
	}
}
func validOrganiserOperation(b organiserOperationBody, action string) bool {
	if b.ExpectedVersion < 1 || !validOrganiserOperationAction(action) {
		return false
	}
	return validSelectionHandle(b.SelectionHandle)
}
func validText(s string, max int, required bool) bool {
	s = strings.TrimSpace(s)
	return len(s) <= max && (!required || s != "") && !strings.ContainsRune(s, '\x00')
}
func validHTTPSURL(value string, max int) bool {
	if value == "" || len(value) > max || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return false
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.Hostname() != "" && parsed.User == nil && parsed.Opaque == ""
}
func validSlug(value string) bool            { return slugPattern.MatchString(value) }
func validID(value string) bool              { return idPattern.MatchString(value) }
func validSelectionHandle(value string) bool { return selectionHandlePattern.MatchString(value) }
func validKeyHeader(value string) bool       { return keyPattern.MatchString(value) }
func validCommitmentAction(v string) bool {
	switch v {
	case "invite", "accept", "decline", "confirm", "revoke", "correct":
		return true
	}
	return false
}

func validAdjudicationAction(v string) bool {
	switch v {
	case "void", "replay", "forfeit":
		return true
	}
	return false
}

func reviewerQueuePage(rawQuery string) (ReviewerQueuePageRequest, bool) {
	page := ReviewerQueuePageRequest{Limit: 25}
	if rawQuery == "" {
		return page, true
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return ReviewerQueuePageRequest{}, false
	}
	for key, values := range query {
		if (key != "cursor" && key != "limit" && key != "edition") || len(values) != 1 || values[0] == "" {
			return ReviewerQueuePageRequest{}, false
		}
	}
	if value, exists := query["cursor"]; exists {
		if !cursorPattern.MatchString(value[0]) {
			return ReviewerQueuePageRequest{}, false
		}
		page.Cursor = value[0]
	}
	if value, exists := query["limit"]; exists {
		limit, err := strconv.Atoi(value[0])
		if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != value[0] {
			return ReviewerQueuePageRequest{}, false
		}
		page.Limit = limit
	}
	if value, exists := query["edition"]; exists {
		if !validSlug(value[0]) {
			return ReviewerQueuePageRequest{}, false
		}
		page.EditionSlug = value[0]
	}
	return page, true
}

func selectedEdition(rawQuery string) (string, bool) {
	if rawQuery == "" {
		return "", true
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query) != 1 {
		return "", false
	}
	values, exists := query["edition"]
	if !exists || len(values) != 1 || !validSlug(values[0]) {
		return "", false
	}
	return values[0], true
}

func decodeBody(w http.ResponseWriter, r *http.Request, destination any) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return false
	}
	de := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	de.DisallowUnknownFields()
	if err := de.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	var extra any
	if err := de.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func writePublicJSON(w http.ResponseWriter, r *http.Request, value any, tag string) {
	w.Header().Set("Cache-Control", publicCache)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Add, not Set: this response is shared-cacheable (publicCache carries
	// s-maxage) and the host mount in front of this handler has already varied
	// on Origin so that its per-Origin Access-Control-Allow-Origin cannot be
	// replayed from cache to a different allowed origin. Replacing the header
	// would silently discard that.
	w.Header().Add("Vary", "Accept")
	if tag != "" {
		w.Header().Set("ETag", `W/"`+tag+`"`)
		if r.Header.Get("If-None-Match") == `W/"`+tag+`"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_ = json.NewEncoder(w).Encode(value)
}
func writePrivateJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", privateCache)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// One question, asked of the answer itself. This used to be a type switch
	// naming every mutation DTO, which meant a new one was replay-silent until
	// somebody remembered to add a line to it.
	if mutation, ok := value.(replayedMutation); ok && mutation.IsReplayed() {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", privateCache)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code}})
}
func writeApplicationError(w http.ResponseWriter, err error, protected bool) {
	status, code := http.StatusInternalServerError, "unavailable"
	switch {
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, ErrStale):
		status, code = http.StatusPreconditionFailed, "stale_version"
	case errors.Is(err, ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_request"
	}
	if !protected && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		status, code = http.StatusNotFound, "not_found"
	}
	writeError(w, status, code)
}
func splitPath(path string) []string {
	if path == "" || path[0] != '/' {
		return nil
	}
	p := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, s := range p {
		if s == "" || strings.Contains(s, "%") {
			return nil
		}
	}
	return p
}
func revision(value any) string {
	switch v := value.(type) {
	case PublicCatalogueDTO:
		return v.Revision
	case PublicSeriesDTO:
		return v.Revision
	case PublicEditionDTO:
		return v.Revision
	case PublicCompetitionDTO:
		return v.Revision
	case PublicDocumentDTO:
		return "document-" + v.Version
	default:
		return ""
	}
}
func expectedVersionFromHeader(r *http.Request) (int64, bool, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return 0, false, true
	}
	if len(values) != 1 {
		return 0, true, false
	}
	value := values[0]
	if len(value) < 4 || value[:2] != `"v` || value[len(value)-1] != '"' {
		return 0, true, false
	}
	digits := value[2 : len(value)-1]
	if digits == "" || digits[0] == '0' {
		return 0, true, false
	}
	version, err := strconv.ParseInt(digits, 10, 64)
	return version, true, err == nil && version > 0 && strconv.FormatInt(version, 10) == digits
}

func expectedVersion(r *http.Request, bodyVersion int64) (int64, bool) {
	headerVersion, headerPresent, headerValid := expectedVersionFromHeader(r)
	if !headerValid || bodyVersion < 0 {
		return 0, false
	}
	if bodyVersion > 0 && headerPresent && bodyVersion != headerVersion {
		return 0, false
	}
	if bodyVersion > 0 {
		return bodyVersion, true
	}
	if headerPresent {
		return headerVersion, true
	}
	return 0, false
}
