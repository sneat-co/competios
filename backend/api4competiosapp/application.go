// Package api4competiosapp wires the api4competios transport contract to the
// Competios-owned Tournament Series application service. Host code supplies
// only narrow authority-owned projection and edition ports.
package api4competiosapp

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

var (
	navigationSlugPattern     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
	navigationOpaquePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	organiserSelectionPattern = regexp.MustCompile(`^ops1\.[A-Za-z0-9_-]{16,256}$`)
)

// EditionSlugResolver is the sole trusted bridge from a public edition slug to
// its aggregate identifier. Implementations must verify that the resolved
// edition belongs to the supplied Series Space; a public slug alone is never
// sufficient authority to mutate a commitment.
type EditionSlugResolver interface {
	ResolveEditionSlug(context.Context, series.SpaceID, string) (series.EditionID, error)
	EditionSlug(context.Context, series.SpaceID, series.EditionID) (string, error)
}

// PublicPresentationPort provides already-public facts that the Series
// aggregate does not own yet (edition and competition presentation). It has no
// generic URL or aggregate escape hatches, and none of its types carry Space
// IDs, receipt IDs, contacts, notes, or authority evidence.
type PublicPresentationPort interface {
	SeriesPresentation(context.Context, string) (SeriesPresentation, error)
	EditionPresentation(context.Context, series.SpaceID, series.EditionID, string) (EditionPresentation, error)
	CompetitionPresentation(context.Context, string) (CompetitionPresentation, error)
	CompetitionAlias(context.Context, string) (string, error)
}

type SeriesPresentation struct {
	Description    string
	Rules          []string
	CurrentEdition *EditionPresentation
	History        []EditionSummary
	Actions        []Action
}

type EditionSummary struct {
	Slug            string
	CompetitionSlug string
	Title           string
	Revision        string
	Status          string
	Dates           Dates
	Capacity        Capacity
	Champion        string
}

type EditionPresentation struct {
	EditionSummary
	Entrants   []Entrant
	Qualifiers []Qualifier
	Fixtures   []Fixture
}

type CompetitionPresentation struct {
	Slug          string
	Title         string
	Revision      string
	Status        string
	Dates         Dates
	Capacity      Capacity
	SeriesSlug    string
	LegacyAliases []string
	Entrants      []Entrant
	Fixtures      []Fixture
	Champion      string
	// Format is the competition's FormatKind string, e.g. "round-robin".
	Format string
	// Standings is the live round-robin points table. Non-nil for round-robin
	// competitions; nil for knockout competitions.
	Standings []StandingRow
}

type Dates struct {
	NotAnnounced bool
	StartsAt     time.Time
	EndsAt       time.Time
}
type Capacity struct{ Minimum, Target, Maximum, Confirmed int }
type Entrant struct{ DisplayName, CreatorDisplayName, CommunityChampionDisplayName string }
type Qualifier struct{ CreatorDisplayName, Status, SourceLabel, CompetitionSlug, CommunityChampionDisplayName string }
type Fixture struct {
	Label, Status, WinnerDisplayName string
	Round, Position                  int
	ParticipantDisplayNames          []string
	BattleTarget                     *NavigationTarget
	// ScheduledAt is the organiser-confirmed start time. Nil when not yet scheduled.
	ScheduledAt *time.Time
}

// StandingRow is one entry's row in a round-robin standings table.
type StandingRow struct {
	EntryID     string
	DisplayName string
	Rank        int
	Points      int
	Wins        int
	Draws       int
	Losses      int
	Played      int
}
type NavigationTarget struct{ Kind, SeriesSlug, EditionSlug, CompetitionSlug, BattleReference, DocumentVersion string }
type Action struct {
	Label  string
	Target NavigationTarget
}

type Config struct {
	Service      *series.Service
	Competitions *competios.Service
	Events       *competios.EventService
	// Registrations and Attendance are optional. A host that publishes Events
	// without accepting participant registrations, or one with no Eventius
	// capability, leaves them nil and the corresponding routes answer "not
	// available" rather than half-registering somebody.
	Registrations *competios.EventRegistrationService
	Attendance    *competios.EventAttendanceService
	// EventSeries is optional. A host that does not offer Series conversion
	// leaves it nil, and the conversion routes answer "not available" rather
	// than converting anything half-way.
	EventSeries      *competios.EventSeriesService
	EventOwnerSpaces EventOwnerSpaceDirectory
	Editions         EditionSlugResolver
	Public           PublicPresentationPort
	Operations       OrganiserOperations
	// Offline is the authority+edition resolver for offline-tournament mutations.
	// If nil, offline mutation routes will fail with ErrInvalid (fail closed).
	Offline OfflineTournamentPort
	Now     func() time.Time
	// CursorKey protects reviewer pagination boundaries from clients. It must be
	// a deployment secret, never a browser-provided value.
	CursorKey []byte
}

// Application is the concrete Competios-owned api facade.
type Application struct {
	service          *series.Service
	competitions     *competios.Service
	events           *competios.EventService
	registrations    *competios.EventRegistrationService
	attendance       *competios.EventAttendanceService
	eventSeries      *competios.EventSeriesService
	eventOwnerSpaces EventOwnerSpaceDirectory
	editions         EditionSlugResolver
	public           PublicPresentationPort
	operations       OrganiserOperations
	offline          OfflineTournamentPort
	now              func() time.Time
	cursor           cipher.AEAD
}

// OrganiserOperationContext is assembled only after public series and edition
// routes have been resolved by this facade. It deliberately has no browser
// supplied Space, competition, authority, or provenance fields.
type OrganiserOperationContext struct {
	ActorSubject string
	SeriesSpace  series.SpaceID
	EditionID    series.EditionID
}

// OrganiserOperations is the application seam implemented in production by
// NewProductionOrganiserOperations. That Competios-owned adapter derives the
// target, programme record, current authority, evidence, exact roster, bracket
// and launch payload from durable module state. Command fields never become
// authority or provenance claims. An absent adapter fails closed.
type OrganiserOperations interface {
	ReadOrganiserOperations(context.Context, OrganiserOperationContext) (api4competios.OrganiserOperationsWorkspaceDTO, error)
	ExecuteOrganiserOperation(context.Context, OrganiserOperationContext, api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error)
}

var _ api4competios.Application = (*Application)(nil)
var _ api4competios.OrganiserOperationsReadiness = (*Application)(nil)

// OrganiserOperationsConfigured lets the production HTTP constructor fail
// before serving a route whose authoritative selection adapter is absent.
func (a *Application) OrganiserOperationsConfigured() bool { return a != nil && a.operations != nil }

func New(config Config) (*Application, error) {
	if config.Service == nil || config.Editions == nil || config.Public == nil {
		return nil, errors.New("api4competiosapp: incomplete configuration")
	}
	if config.Now == nil || len(config.CursorKey) < 16 {
		return nil, errors.New("api4competiosapp: clock and cursor key are required")
	}
	key := sha256.Sum256(config.CursorKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	cursor, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Application{service: config.Service, competitions: config.Competitions, events: config.Events, registrations: config.Registrations, attendance: config.Attendance, eventSeries: config.EventSeries, eventOwnerSpaces: config.EventOwnerSpaces, editions: config.Editions, public: config.Public, operations: config.Operations, offline: config.Offline, now: config.Now, cursor: cursor}, nil
}

func (a *Application) PublicCatalogue(ctx context.Context) (api4competios.PublicCatalogueDTO, error) {
	values, err := a.service.PublicCatalogue(ctx)
	if err != nil {
		return api4competios.PublicCatalogueDTO{}, mapError(err)
	}
	result := api4competios.PublicCatalogueDTO{Series: make([]api4competios.PublicSeriesSummaryDTO, 0, len(values)), Competitions: []api4competios.PublicCompetitionDTO{}}
	for _, value := range values {
		presentation, err := a.public.SeriesPresentation(ctx, value.Slug)
		if err != nil {
			return api4competios.PublicCatalogueDTO{}, mapError(err)
		}
		result.Series = append(result.Series, mapSeriesSummary(value, presentation))
		if valueVersion(value) > 0 {
			result.Revision = maxRevision(result.Revision, revision(valueVersion(value)))
		}
	}
	if result.Revision == "" {
		result.Revision = revision(0)
	}
	return result, nil
}

func (a *Application) PublicSeries(ctx context.Context, slug string) (api4competios.PublicSeriesDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.PublicSeriesDTO{}, err
	}
	presentation, err := a.public.SeriesPresentation(ctx, value.Slug)
	if err != nil {
		return api4competios.PublicSeriesDTO{}, mapError(err)
	}
	return mapSeries(value, presentation, a.now().UTC()), nil
}

func (a *Application) PublicEdition(ctx context.Context, seriesSlug, editionSlug string) (api4competios.PublicEditionDTO, error) {
	value, err := a.resolvePublicSeries(ctx, seriesSlug)
	if err != nil {
		return api4competios.PublicEditionDTO{}, err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, editionSlug)
	if err != nil {
		return api4competios.PublicEditionDTO{}, mapError(err)
	}
	presentation, err := a.public.EditionPresentation(ctx, value.SpaceID, editionID, editionSlug)
	if err != nil {
		return api4competios.PublicEditionDTO{}, mapError(err)
	}
	return mapEdition(presentation), nil
}

func (a *Application) PublicCompetition(ctx context.Context, slug string) (api4competios.PublicCompetitionDTO, error) {
	presentation, err := a.public.CompetitionPresentation(ctx, slug)
	if err != nil {
		return api4competios.PublicCompetitionDTO{}, mapError(err)
	}
	return mapCompetition(presentation), nil
}

func (a *Application) PublicCompetitionAlias(ctx context.Context, slug string) (api4competios.CompetitionAliasDTO, error) {
	canonical, err := a.public.CompetitionAlias(ctx, slug)
	if err != nil {
		return api4competios.CompetitionAliasDTO{}, mapError(err)
	}
	if canonical == "" {
		return api4competios.CompetitionAliasDTO{}, api4competios.ErrNotFound
	}
	return api4competios.CompetitionAliasDTO{CanonicalSlug: canonical}, nil
}

func (a *Application) ApplicationPrivacyNotice(ctx context.Context, slug, version string) (api4competios.PublicDocumentDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.PublicDocumentDTO{}, err
	}
	document, err := a.service.ApplicationPrivacyNotice(ctx, value.SpaceID, version)
	if err != nil {
		if errors.Is(err, series.ErrInvalidCommand) {
			return api4competios.PublicDocumentDTO{}, api4competios.ErrNotFound
		}
		return api4competios.PublicDocumentDTO{}, mapError(err)
	}
	return mapPublicDocument(document), nil
}

func (a *Application) CurrentApplicationPrivacyNotice(ctx context.Context, slug string) (api4competios.PublicDocumentDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.PublicDocumentDTO{}, err
	}
	document, err := a.service.CurrentApplicationPrivacyNotice(ctx, value.SpaceID)
	if err != nil {
		return api4competios.PublicDocumentDTO{}, mapError(err)
	}
	return mapPublicDocument(document), nil
}

func (a *Application) ParticipationRequirements(ctx context.Context, slug, editionSlug, version string) (api4competios.PublicDocumentDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.PublicDocumentDTO{}, err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, editionSlug)
	if err != nil {
		return api4competios.PublicDocumentDTO{}, mapError(err)
	}
	document, err := a.service.ParticipationRequirements(ctx, value.SpaceID, editionID, version)
	if err != nil {
		if errors.Is(err, series.ErrInvalidCommand) {
			return api4competios.PublicDocumentDTO{}, api4competios.ErrNotFound
		}
		return api4competios.PublicDocumentDTO{}, mapError(err)
	}
	return mapPublicDocument(document), nil
}

func mapPublicDocument(value series.PublicDocument) api4competios.PublicDocumentDTO {
	return api4competios.PublicDocumentDTO{Version: value.Version, Title: value.Title, Blocks: append([]string(nil), value.Blocks...)}
}

func (a *Application) SubmitCreatorApplication(ctx context.Context, principal api4competios.Principal, slug string, command api4competios.SubmitCreatorApplicationCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, command.EditionSlug)
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	profile, err := applicationProfile(command.Platform, command.ChannelURL, command.DisplayName, command.CoarseRegion, command.Category)
	if err != nil {
		return api4competios.MutationDTO{}, api4competios.ErrInvalid
	}
	listing, metrics := command.ListingConsent, command.MetricsConsent
	initialMetrics := make([]series.InitialMetric, 0, len(command.InitialMetrics))
	for _, metric := range command.InitialMetrics {
		initialMetrics = append(initialMetrics, series.InitialMetric{Type: series.MetricType(metric.Type), ExactValue: metric.ExactValue})
	}
	outcome, err := a.service.Apply(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{
		CommandID:                 series.CommandID(command.IdempotencyKey),
		CreatorID:                 series.CreatorID(principal.Subject),
		EditionID:                 editionID,
		Profile:                   profile,
		Private:                   series.PrivateData{Contact: command.Contact, Motivation: command.Motivation, QualifierPlan: command.QualifierPlan},
		ListingConsent:            &listing,
		MetricsConsent:            &metrics,
		ApplicationNoticeAccepted: command.ApplicationNoticeAccepted,
		ApplicationNoticeVersion:  command.ApplicationNoticeVersion,
		InitialMetrics:            initialMetrics,
	})
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

// MyCreatorApplication returns the creator's Series-scoped application and one
// explicitly selected edition commitment. Without an edition query it preserves
// the old useful default: the edition for which the application was submitted.
// A selector keeps a long-lived creator programme from becoming an unbounded
// protected response as future editions accumulate.
func (a *Application) MyCreatorApplication(ctx context.Context, principal api4competios.Principal, slug, selectedEditionSlug string) (api4competios.CreatorApplicationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.CreatorApplicationDTO{}, err
	}
	application, err := a.service.Applicant(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.CreatorID(principal.Subject))
	if err != nil {
		return api4competios.CreatorApplicationDTO{}, mapError(err)
	}
	submittedEditionSlug, err := a.editions.EditionSlug(ctx, value.SpaceID, application.SubmittedForEdition)
	if err != nil {
		return api4competios.CreatorApplicationDTO{}, mapError(err)
	}
	editionID := application.SubmittedForEdition
	editionSlug := submittedEditionSlug
	if selectedEditionSlug != "" {
		editionID, err = a.editions.ResolveEditionSlug(ctx, value.SpaceID, selectedEditionSlug)
		if err != nil {
			return api4competios.CreatorApplicationDTO{}, mapError(err)
		}
		editionSlug = selectedEditionSlug
	}
	return api4competios.CreatorApplicationDTO{CreatorID: string(application.CreatorID), State: string(application.State), SeriesVersion: valueVersion(value), SubmittedEditionSlug: submittedEditionSlug, Commitment: mapCommitment(application.Commitments, editionID, editionSlug, value.Slug), Profile: mapCreatorProfile(application.Profile), ListingConsent: application.PublicListingConsent, MetricsConsent: application.PublicMetricsConsent, PubliclyHidden: application.PubliclyHidden}, nil
}

func (a *Application) WithdrawCreatorApplication(ctx context.Context, principal api4competios.Principal, slug string, command api4competios.WithdrawCreatorApplicationCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	outcome, err := a.service.Withdraw(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(principal.Subject), Reason: command.Reason})
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

func (a *Application) UpdateCreatorProfile(ctx context.Context, principal api4competios.Principal, slug string, command api4competios.CreatorProfileCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	profile, err := applicationProfile(command.Platform, command.ChannelURL, command.DisplayName, command.CoarseRegion, command.Category)
	if err != nil {
		return api4competios.MutationDTO{}, api4competios.ErrInvalid
	}
	// Preserve the currently held avatar rather than letting a self-service
	// profile update erase a value supplied by a future trusted image flow.
	current, err := a.service.Applicant(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.CreatorID(principal.Subject))
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	profile.AvatarURL = current.Profile.AvatarURL
	outcome, err := a.service.SetPublicProfile(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(principal.Subject), Profile: profile})
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

func (a *Application) UpdateCreatorConsents(ctx context.Context, principal api4competios.Principal, slug string, command api4competios.CreatorConsentsCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	listing, metrics := command.ListingConsent, command.MetricsConsent
	outcome, err := a.service.SetConsents(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(principal.Subject), ListingConsent: &listing, MetricsConsent: &metrics})
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

func (a *Application) ReportCreatorMetric(ctx context.Context, principal api4competios.Principal, slug string, command api4competios.CreatorMetricCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	// The aggregate checks the canonical profile too. These fields are derived
	// from the owned application rather than accepted from the browser.
	current, err := a.service.Applicant(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.CreatorID(principal.Subject))
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	typeValue := series.MetricType(command.Type)
	if typeValue != series.MetricSubscribers && typeValue != series.MetricFollowers && typeValue != series.MetricMonthlyViews || command.ExactValue < 0 || command.ExactValue > series.MaxMetricExactValue {
		return api4competios.MutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.service.ReportMetric(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(principal.Subject), Observation: series.MetricObservation{ChannelID: current.Profile.Primary.ID, Platform: current.Profile.Primary.Platform, Type: typeValue, ExactValue: command.ExactValue, Source: series.MetricSourceCreatorReported, ReportedAt: a.now().UTC(), VerificationStatus: series.VerificationUnverified}})
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

func (a *Application) CreatorApplicationQueue(ctx context.Context, principal api4competios.Principal, slug string, page api4competios.ReviewerQueuePageRequest) (api4competios.CreatorApplicationQueueDTO, error) {
	// Resolve the public Series first; ReviewerQueue itself authorizes before it
	// reads aggregate state, preserving authority-before-existence behaviour.
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.CreatorApplicationQueueDTO{}, err
	}
	after, err := a.decodeCursor(value.SpaceID, page.Cursor)
	if err != nil {
		return api4competios.CreatorApplicationQueueDTO{}, api4competios.ErrInvalid
	}
	items, next, version, err := a.service.ReviewerQueue(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, after, page.Limit)
	if err != nil {
		return api4competios.CreatorApplicationQueueDTO{}, mapError(err)
	}
	// ReviewerQueue authorizes before reading the aggregate. Resolve an optional
	// non-public edition only after that successful authority boundary.
	selectedEditionID := series.EditionID("")
	if page.EditionSlug != "" {
		selectedEditionID, err = a.editions.ResolveEditionSlug(ctx, value.SpaceID, page.EditionSlug)
		if err != nil {
			return api4competios.CreatorApplicationQueueDTO{}, mapError(err)
		}
	}
	result := api4competios.CreatorApplicationQueueDTO{Revision: revision(version), Applications: make([]api4competios.ReviewerApplicationDTO, 0, len(items))}
	if next != "" {
		result.NextCursor, err = a.encodeCursor(value.SpaceID, next)
		if err != nil {
			return api4competios.CreatorApplicationQueueDTO{}, err
		}
	}
	for _, item := range items {
		editionSlug, err := a.editions.EditionSlug(ctx, value.SpaceID, item.SubmittedForEdition)
		if err != nil {
			return api4competios.CreatorApplicationQueueDTO{}, mapError(err)
		}
		commitmentEditionID := item.SubmittedForEdition
		commitmentEditionSlug := editionSlug
		if selectedEditionID != "" {
			commitmentEditionID, commitmentEditionSlug = selectedEditionID, page.EditionSlug
		}
		result.Applications = append(result.Applications, api4competios.ReviewerApplicationDTO{CreatorID: string(item.CreatorID), State: string(item.State), SeriesVersion: version, SubmittedEditionSlug: editionSlug, Commitment: mapCommitment(item.Commitments, commitmentEditionID, commitmentEditionSlug, value.Slug), DisplayName: item.Profile.DisplayName, Primary: api4competios.PublicPrimaryChannelDTO{Platform: item.Profile.Primary.Platform, URL: item.Profile.Primary.URL}, CoarseRegion: item.Profile.CoarseRegion, Category: item.Profile.Category, ListingConsent: item.PublicListingConsent, MetricsConsent: item.PublicMetricsConsent, PubliclyHidden: item.PubliclyHidden, Contact: item.Private.Contact, Motivation: item.Private.Motivation, QualifierPlan: item.Private.QualifierPlan, ReviewerNotes: item.Private.ReviewerNotes, DeclineReason: item.Private.DeclineReason})
	}
	return result, nil
}

func (a *Application) ModerateCreatorPublicListing(ctx context.Context, principal api4competios.Principal, slug, creatorID string, command api4competios.ModeratePublicListingCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	outcome, err := a.service.HidePublicListing(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(creatorID)}, command.Hidden)
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

// mapCommitment normalises both an absent map entry and a legacy zero-value
// record to the only API spelling for no participation: "none".
func mapCommitment(values map[series.EditionID]series.Commitment, editionID series.EditionID, editionSlug, seriesSlug string) api4competios.EditionCommitmentDTO {
	value, exists := values[editionID]
	state := value.State
	if !exists || state == "" {
		state = series.CommitmentNone
	}
	result := api4competios.EditionCommitmentDTO{EditionSlug: editionSlug, State: string(state), TermsVersion: value.TermsVersion}
	if value.TermsVersion != "" {
		result.TermsDocumentTarget = &api4competios.PublicNavigationTargetDTO{Kind: "edition-participation-requirements", SeriesSlug: seriesSlug, EditionSlug: editionSlug, DocumentVersion: value.TermsVersion}
	}
	return result
}

func mapCreatorProfile(value series.PublicProfile) api4competios.CreatorPublicProfileDTO {
	return api4competios.CreatorPublicProfileDTO{DisplayName: value.DisplayName, AvatarURL: value.AvatarURL, CoarseRegion: value.CoarseRegion, Category: value.Category, Primary: api4competios.PublicPrimaryChannelDTO{Platform: value.Primary.Platform, URL: value.Primary.URL}}
}

func (a *Application) encodeCursor(spaceID series.SpaceID, creatorID string) (string, error) {
	nonce := make([]byte, a.cursor.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := a.cursor.Seal(nil, nonce, []byte(creatorID), []byte(spaceID))
	return base64.RawURLEncoding.EncodeToString(append(nonce, sealed...)), nil
}
func (a *Application) decodeCursor(spaceID series.SpaceID, token string) (string, error) {
	if token == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) <= a.cursor.NonceSize() {
		return "", errors.New("invalid cursor")
	}
	plain, err := a.cursor.Open(nil, raw[:a.cursor.NonceSize()], raw[a.cursor.NonceSize():], []byte(spaceID))
	if err != nil || len(plain) == 0 || len(plain) > 128 {
		return "", errors.New("invalid cursor")
	}
	return string(plain), nil
}

func (a *Application) ReviewCreatorApplication(ctx context.Context, principal api4competios.Principal, slug, creatorID string, command api4competios.ReviewCreatorApplicationCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	target, ok := reviewState(command.State)
	if !ok {
		return api4competios.MutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.service.Review(ctx, series.CallerContext{SubjectID: principal.Subject}, value.SpaceID, series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(creatorID), Reason: command.Reason, Private: series.PrivateData{ReviewerNotes: command.ReviewerNotes}}, target)
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

// OrganiserOperation resolves the browser-visible Series and Edition route
// before handing the operation to Competios composition. Neither the browser
// nor a host route can pass the internal Space/Edition identifiers through the
// HTTP contract.
func (a *Application) OrganiserOperation(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error) {
	if command.IdempotencyKey == "" || command.ExpectedVersion < 1 || !validOrganiserAction(string(command.Action)) || !validOpaqueSelectionHandle(command.SelectionHandle) {
		return api4competios.OrganiserOperationDTO{}, api4competios.ErrInvalid
	}
	operationContext, err := a.resolveOrganiserOperationContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OrganiserOperationDTO{}, err
	}
	if a.operations == nil {
		// Do not infer that a CreatorID is a programme-record ID, derive a
		// competition target from public presentation, or manufacture current
		// Space authority. Those are production composition responsibilities.
		return api4competios.OrganiserOperationDTO{}, errors.New("api4competiosapp: organiser operations are not configured")
	}
	result, err := a.operations.ExecuteOrganiserOperation(ctx, operationContext, command)
	if err != nil {
		return api4competios.OrganiserOperationDTO{}, mapError(err)
	}
	if result.Action != string(command.Action) || result.CompetitionVersion < 1 {
		return api4competios.OrganiserOperationDTO{}, api4competios.ErrInvalid
	}
	return result, nil
}

func (a *Application) OrganiserOperationsWorkspace(ctx context.Context, principal api4competios.Principal, slug, editionSlug string) (api4competios.OrganiserOperationsWorkspaceDTO, error) {
	operationContext, err := a.resolveOrganiserOperationContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, err
	}
	if a.operations == nil {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, errors.New("api4competiosapp: organiser operations are not configured")
	}
	result, err := a.operations.ReadOrganiserOperations(ctx, operationContext)
	if err != nil {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, mapError(err)
	}
	if result.CompetitionVersion < 1 || len(result.Options) > 100 {
		return api4competios.OrganiserOperationsWorkspaceDTO{}, api4competios.ErrInvalid
	}
	seen := make(map[string]struct{}, len(result.Options))
	for _, option := range result.Options {
		if !validOrganiserAction(option.Action) || !validOpaqueSelectionHandle(option.SelectionHandle) || !validOrganiserOptionLabel(option.Label) {
			return api4competios.OrganiserOperationsWorkspaceDTO{}, api4competios.ErrInvalid
		}
		if _, duplicate := seen[option.SelectionHandle]; duplicate {
			return api4competios.OrganiserOperationsWorkspaceDTO{}, api4competios.ErrInvalid
		}
		seen[option.SelectionHandle] = struct{}{}
	}
	return result, nil
}

func (a *Application) resolveOrganiserOperationContext(ctx context.Context, principal api4competios.Principal, slug, editionSlug string) (OrganiserOperationContext, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return OrganiserOperationContext{}, err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, editionSlug)
	if err != nil {
		return OrganiserOperationContext{}, mapError(err)
	}
	return OrganiserOperationContext{ActorSubject: principal.Subject, SeriesSpace: value.SpaceID, EditionID: editionID}, nil
}

func validOrganiserAction(action string) bool {
	switch api4competios.OrganiserOperationAction(action) {
	case api4competios.OrganiserOperationQualifyChampion, api4competios.OrganiserOperationCorrectQualifiedRoster, api4competios.OrganiserOperationLockQualifiedRoster, api4competios.OrganiserOperationLockBracket, api4competios.OrganiserOperationLaunchContest:
		return true
	default:
		return false
	}
}
func validOpaqueSelectionHandle(handle string) bool {
	return organiserSelectionPattern.MatchString(handle)
}
func validOrganiserOptionLabel(label string) bool {
	if !utf8.ValidString(label) || label == "" || label != strings.TrimSpace(label) || len(label) > 160 || strings.ContainsAny(label, "\r\n\x00") {
		return false
	}
	for _, value := range label {
		if value < 0x20 || value == 0x7f {
			return false
		}
	}
	lower := strings.ToLower(label)
	for _, marker := range []string{"ops1.", "creatorid", "championuserid", "relationid", "rosterid", "contestid", "authority", "provenance"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

func (a *Application) Commitment(ctx context.Context, principal api4competios.Principal, slug, creatorID, editionSlug string, command api4competios.CommitmentCommand) (api4competios.MutationDTO, error) {
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return api4competios.MutationDTO{}, err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, editionSlug)
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	base := series.Command{CommandID: series.CommandID(command.IdempotencyKey), ExpectedVersion: command.ExpectedVersion, CreatorID: series.CreatorID(creatorID), EditionID: editionID, Reason: command.Reason}
	caller := series.CallerContext{SubjectID: principal.Subject}
	var outcome series.Outcome
	switch command.Action {
	case "invite":
		if command.TermsVersion == "" || command.Reason != "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		base.TermsVersion = command.TermsVersion
		outcome, err = a.service.Invite(ctx, caller, value.SpaceID, base)
	case "accept":
		if command.TermsVersion != "" || command.Reason != "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		outcome, err = a.service.Accept(ctx, caller, value.SpaceID, base)
	case "decline":
		if command.TermsVersion != "" || command.Reason != "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		outcome, err = a.service.DeclineInvite(ctx, caller, value.SpaceID, base)
	case "confirm":
		if command.TermsVersion != "" || command.Reason != "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		outcome, err = a.service.Confirm(ctx, caller, value.SpaceID, base)
	case "revoke":
		if command.TermsVersion != "" || command.Reason == "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		outcome, err = a.service.RevokeOrCorrect(ctx, caller, value.SpaceID, base, false)
	case "correct":
		if command.TermsVersion != "" || command.Reason == "" {
			return api4competios.MutationDTO{}, api4competios.ErrInvalid
		}
		outcome, err = a.service.RevokeOrCorrect(ctx, caller, value.SpaceID, base, true)
	default:
		return api4competios.MutationDTO{}, api4competios.ErrInvalid
	}
	if err != nil {
		return api4competios.MutationDTO{}, mapError(err)
	}
	return mapMutation(outcome), nil
}

// resolveOfflineContext is the common prelude for offline organiser mutations.
// It resolves public series → SpaceID → EditionID, then calls the offline port
// for authority + edition-to-competition join. Returns ErrInvalid when the
// offline port is not configured (fail closed).
func (a *Application) resolveOfflineContext(ctx context.Context, principal api4competios.Principal, slug, editionSlug string) (OrganiserOperationContext, competios.CompetitionID, error) {
	if a.offline == nil || a.competitions == nil {
		return OrganiserOperationContext{}, "", api4competios.ErrInvalid
	}
	value, err := a.resolvePublicSeries(ctx, slug)
	if err != nil {
		return OrganiserOperationContext{}, "", err
	}
	editionID, err := a.editions.ResolveEditionSlug(ctx, value.SpaceID, editionSlug)
	if err != nil {
		return OrganiserOperationContext{}, "", mapError(err)
	}
	opCtx := OrganiserOperationContext{ActorSubject: principal.Subject, SeriesSpace: value.SpaceID, EditionID: editionID}
	competitionID, err := a.offline.ResolveOfflineCompetition(ctx, opCtx)
	if err != nil {
		return OrganiserOperationContext{}, "", mapError(err)
	}
	return opCtx, competitionID, nil
}

// EnrollOrganiserEntry adds a display-name person entry to the competition on
// behalf of the organiser. The entrant has no Competios account; the organiser
// is the accepting actor (ActorRole = "organiser").
func (a *Application) EnrollOrganiserEntry(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.EnrollOrganiserEntryCommand) (api4competios.OfflineMutationDTO, error) {
	_, competitionID, err := a.resolveOfflineContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, err
	}
	now := a.now()
	entry := competios.Entry{
		ID:            competios.EntryID(command.EntryID),
		ParticipantID: competios.ParticipantID(command.EntryID),
		Kind:          competios.ParticipantKindPerson,
		DisplayName:   command.DisplayName,
		Acceptance: competios.EntryAcceptance{
			ActorUserID: principal.Subject,
			ActorRole:   "organiser",
			EvidenceID:  "offline-registration-" + command.IdempotencyKey,
			AcceptedAt:  now,
		},
	}
	outcome, err := a.competitions.Enroll(ctx, competitionID, command.IdempotencyKey, entry, now)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, mapError(err)
	}
	return api4competios.OfflineMutationDTO{Replayed: outcome.Replayed}, nil
}

// RequestMatchSchedule opens a scheduling negotiation window for one contest.
// For the offline pilot the organiser acts as scheduling authority: call this
// first and then ConfirmMatchSchedule with the chosen start time.
func (a *Application) RequestMatchSchedule(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.RequestMatchScheduleCommand) (api4competios.OfflineMutationDTO, error) {
	_, competitionID, err := a.resolveOfflineContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, err
	}
	windowStartsAt, err := time.Parse(time.RFC3339, command.WindowStartsAt)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, api4competios.ErrInvalid
	}
	windowEndsAt, err := time.Parse(time.RFC3339, command.WindowEndsAt)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, api4competios.ErrInvalid
	}
	deadlineAt, err := time.Parse(time.RFC3339, command.DeadlineAt)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.competitions.RequestScheduling(ctx, competitionID, command.IdempotencyKey, competios.ContestID(command.ContestID), windowStartsAt, windowEndsAt, deadlineAt, a.now())
	if err != nil {
		return api4competios.OfflineMutationDTO{}, mapError(err)
	}
	return api4competios.OfflineMutationDTO{Replayed: outcome.Replayed}, nil
}

// ConfirmMatchSchedule records the organiser-chosen start time for a contest
// that is in the scheduling-negotiating state.
func (a *Application) ConfirmMatchSchedule(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.ConfirmMatchScheduleCommand) (api4competios.OfflineMutationDTO, error) {
	_, competitionID, err := a.resolveOfflineContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, err
	}
	startsAt, err := time.Parse(time.RFC3339, command.StartsAt)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, api4competios.ErrInvalid
	}
	outcome, err := a.competitions.ConfirmSchedule(ctx, competitionID, command.IdempotencyKey, competios.ContestID(command.ContestID), startsAt, a.now())
	if err != nil {
		return api4competios.OfflineMutationDTO{}, mapError(err)
	}
	return api4competios.OfflineMutationDTO{Replayed: outcome.Replayed}, nil
}

// RecordOrganiserResult records the match result authored directly by the
// organiser (offline / participant-scheduled path). No ExecutionBinding is
// required. Corrections after the fact must go through AdjudicateContest.
func (a *Application) RecordOrganiserResult(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.RecordOrganiserResultCommand) (api4competios.OfflineMutationDTO, error) {
	_, competitionID, err := a.resolveOfflineContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, err
	}
	placements := make([]competios.Placement, len(command.Placements))
	for i, p := range command.Placements {
		placements[i] = competios.Placement{EntryID: competios.EntryID(p.EntryID), Rank: p.Rank, Status: competios.PlacementStatus(p.Status)}
	}
	result := competios.OrganiserContestResult{
		ID:          competios.OrganiserResultID(command.ResultID),
		ContestID:   competios.ContestID(command.ContestID),
		ActorUserID: principal.Subject,
		Placements:  placements,
		RecordedAt:  a.now(),
	}
	outcome, err := a.competitions.RecordOrganiserResult(ctx, competitionID, command.IdempotencyKey, result, a.now())
	if err != nil {
		return api4competios.OfflineMutationDTO{}, mapError(err)
	}
	return api4competios.OfflineMutationDTO{Replayed: outcome.Replayed}, nil
}

// AdjudicateContest applies an administrative correction (void/replay/forfeit)
// to a completed or voided contest.
func (a *Application) AdjudicateContest(ctx context.Context, principal api4competios.Principal, slug, editionSlug string, command api4competios.AdjudicateContestCommand) (api4competios.OfflineMutationDTO, error) {
	_, competitionID, err := a.resolveOfflineContext(ctx, principal, slug, editionSlug)
	if err != nil {
		return api4competios.OfflineMutationDTO{}, err
	}
	placements := make([]competios.Placement, len(command.Placements))
	for i, p := range command.Placements {
		placements[i] = competios.Placement{EntryID: competios.EntryID(p.EntryID), Rank: p.Rank, Status: competios.PlacementStatus(p.Status)}
	}
	input := competios.AdjudicationInput{
		ID:               command.AdjudicationID,
		ContestID:        competios.ContestID(command.ContestID),
		Action:           competios.AdjudicationAction(command.Action),
		ActorUserID:      principal.Subject,
		Reason:           command.Reason,
		ExpectedRevision: command.ExpectedRevision,
		ForfeitedEntryID: competios.EntryID(command.ForfeitedEntryID),
		Placements:       placements,
	}
	outcome, err := a.competitions.AdjudicateContest(ctx, competitionID, command.IdempotencyKey, input, a.now())
	if err != nil {
		return api4competios.OfflineMutationDTO{}, mapError(err)
	}
	return api4competios.OfflineMutationDTO{Replayed: outcome.Replayed}, nil
}

func (a *Application) resolvePublicSeries(ctx context.Context, slug string) (series.PublicSeriesProjection, error) {
	value, err := a.service.PublicBySlug(ctx, slug)
	if err != nil {
		return series.PublicSeriesProjection{}, mapError(err)
	}
	return value, nil
}

func applicationProfile(platform, rawURL, displayName, region, category string) (series.PublicProfile, error) {
	canonicalPlatform := strings.ToLower(strings.TrimSpace(platform))
	canonicalURL, err := canonicalHTTPSURL(rawURL)
	if err != nil || canonicalPlatform == "" {
		return series.PublicProfile{}, errors.New("invalid primary channel")
	}
	hash := sha256.Sum256([]byte("competios-primary-channel-v1\x00" + canonicalPlatform + "\x00" + canonicalURL))
	return series.PublicProfile{DisplayName: displayName, CoarseRegion: region, Category: category, Primary: series.Channel{ID: "ch_" + hex.EncodeToString(hash[:]), Platform: canonicalPlatform, URL: canonicalURL}}, nil
}

func canonicalHTTPSURL(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", errors.New("invalid https URL")
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if port != "" && port != "443" {
		host = net.JoinHostPort(host, port)
	}
	parsed.Scheme, parsed.Host, parsed.Fragment, parsed.RawFragment = "https", host, "", ""
	parsed.RawPath = ""
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	query := parsed.Query()
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func reviewState(value string) (series.ApplicationState, bool) {
	switch value {
	case string(series.ApplicationUnderReview):
		return series.ApplicationUnderReview, true
	case string(series.ApplicationShortlisted):
		return series.ApplicationShortlisted, true
	case string(series.ApplicationApproved):
		return series.ApplicationApproved, true
	case string(series.ApplicationDeclined):
		return series.ApplicationDeclined, true
	default:
		return "", false
	}
}

func mapMutation(value series.Outcome) api4competios.MutationDTO {
	return api4competios.MutationDTO{SeriesVersion: value.SeriesVersion, CreatorID: string(value.CreatorID), ApplicationState: string(value.State), CommitmentState: string(value.Commitment), Replayed: value.Replayed}
}

func mapSeriesSummary(value series.PublicSeriesProjection, presentation SeriesPresentation) api4competios.PublicSeriesSummaryDTO {
	var current *api4competios.PublicEditionSummaryDTO
	if presentation.CurrentEdition != nil {
		mapped := mapEditionSummary(presentation.CurrentEdition.EditionSummary)
		current = &mapped
	}
	return api4competios.PublicSeriesSummaryDTO{Slug: value.Slug, Title: value.Name, Revision: revision(valueVersion(value)), EditorialRank: editorialRank(value.EditorialRank), Official: value.Official, Description: presentation.Description, CurrentEdition: current}
}

func mapSeries(value series.PublicSeriesProjection, presentation SeriesPresentation, now time.Time) api4competios.PublicSeriesDTO {
	summary := mapSeriesSummary(value, presentation)
	result := api4competios.PublicSeriesDTO{Slug: summary.Slug, Title: summary.Title, Revision: summary.Revision, EditorialRank: summary.EditorialRank, Official: summary.Official, Description: summary.Description, Rules: append([]string(nil), presentation.Rules...), CurrentEdition: nil, History: make([]api4competios.PublicEditionSummaryDTO, 0, len(presentation.History)), Creators: make([]api4competios.PublicCreatorDTO, 0, len(value.Creators)), Actions: make([]api4competios.PublicActionDTO, 0, len(presentation.Actions))}
	if presentation.CurrentEdition != nil {
		mapped := mapEdition(*presentation.CurrentEdition)
		result.CurrentEdition = &mapped
	}
	for _, item := range presentation.History {
		result.History = append(result.History, mapEditionSummary(item))
	}
	for _, creator := range value.Creators {
		result.Creators = append(result.Creators, mapCreator(creator, now))
	}
	result.Momentum = mapMomentum(value.Momentum)
	for _, action := range presentation.Actions {
		if target, ok := mapTarget(action.Target); ok {
			result.Actions = append(result.Actions, api4competios.PublicActionDTO{Label: action.Label, Target: target})
		}
	}
	return result
}

func mapEdition(value EditionPresentation) api4competios.PublicEditionDTO {
	return api4competios.PublicEditionDTO{Slug: value.Slug, CompetitionSlug: value.CompetitionSlug, Title: value.Title, Revision: value.Revision, Status: value.Status, Dates: mapDates(value.Dates), Capacity: mapCapacity(value.Capacity), Champion: value.Champion, Entrants: mapEntrants(value.Entrants), Qualifiers: mapQualifiers(value.Qualifiers), Fixtures: mapFixtures(value.Fixtures)}
}
func mapEditionSummary(value EditionSummary) api4competios.PublicEditionSummaryDTO {
	return api4competios.PublicEditionSummaryDTO{Slug: value.Slug, CompetitionSlug: value.CompetitionSlug, Title: value.Title, Revision: value.Revision, Status: value.Status, Dates: mapDates(value.Dates), Capacity: mapCapacity(value.Capacity), Champion: value.Champion}
}
func mapCompetition(value CompetitionPresentation) api4competios.PublicCompetitionDTO {
	return api4competios.PublicCompetitionDTO{Slug: value.Slug, Title: value.Title, Revision: value.Revision, Status: value.Status, Dates: mapDates(value.Dates), Capacity: mapCapacity(value.Capacity), SeriesSlug: value.SeriesSlug, LegacyAliases: append([]string(nil), value.LegacyAliases...), Entrants: mapEntrants(value.Entrants), Fixtures: mapFixtures(value.Fixtures), Champion: value.Champion, Format: value.Format, Standings: mapStandings(value.Standings)}
}
func mapDates(value Dates) api4competios.PublicDatesDTO {
	if value.NotAnnounced || value.StartsAt.IsZero() {
		return api4competios.PublicDatesDTO{NotAnnounced: true}
	}
	result := api4competios.PublicDatesDTO{StartsAt: value.StartsAt.UTC().Format(time.RFC3339)}
	if !value.EndsAt.IsZero() {
		result.EndsAt = value.EndsAt.UTC().Format(time.RFC3339)
	}
	return result
}
func mapCapacity(value Capacity) api4competios.PublicCapacityDTO {
	return api4competios.PublicCapacityDTO{Minimum: value.Minimum, Target: value.Target, Maximum: value.Maximum, Confirmed: value.Confirmed}
}
func mapEntrants(values []Entrant) []api4competios.PublicEntrantDTO {
	result := make([]api4competios.PublicEntrantDTO, 0, len(values))
	for _, value := range values {
		result = append(result, api4competios.PublicEntrantDTO{DisplayName: value.DisplayName, CreatorDisplayName: value.CreatorDisplayName, CommunityChampionDisplayName: value.CommunityChampionDisplayName})
	}
	return result
}
func mapQualifiers(values []Qualifier) []api4competios.PublicQualifierDTO {
	result := make([]api4competios.PublicQualifierDTO, 0, len(values))
	for _, value := range values {
		result = append(result, api4competios.PublicQualifierDTO{CreatorDisplayName: value.CreatorDisplayName, Status: value.Status, SourceLabel: value.SourceLabel, CompetitionSlug: value.CompetitionSlug, CommunityChampionDisplayName: value.CommunityChampionDisplayName})
	}
	return result
}
func mapFixtures(values []Fixture) []api4competios.PublicFixtureDTO {
	result := make([]api4competios.PublicFixtureDTO, 0, len(values))
	for _, value := range values {
		item := api4competios.PublicFixtureDTO{Label: value.Label, Round: value.Round, Position: value.Position, Status: value.Status, ParticipantDisplayNames: append([]string(nil), value.ParticipantDisplayNames...), WinnerDisplayName: value.WinnerDisplayName, ScheduledAt: value.ScheduledAt}
		if value.BattleTarget != nil {
			if target, ok := mapTarget(*value.BattleTarget); ok {
				item.BattleTarget = &target
			}
		}
		result = append(result, item)
	}
	return result
}

func mapStandings(values []StandingRow) []api4competios.PublicStandingRowDTO {
	if values == nil {
		return nil
	}
	result := make([]api4competios.PublicStandingRowDTO, 0, len(values))
	for _, v := range values {
		result = append(result, api4competios.PublicStandingRowDTO{EntryID: v.EntryID, DisplayName: v.DisplayName, Rank: v.Rank, Points: v.Points, Wins: v.Wins, Draws: v.Draws, Losses: v.Losses, Played: v.Played})
	}
	return result
}
func mapTarget(value NavigationTarget) (api4competios.PublicNavigationTargetDTO, bool) {
	validSlug := navigationSlugPattern.MatchString
	validOpaque := navigationOpaquePattern.MatchString
	valid := false
	switch value.Kind {
	case "series", "series-rules":
		valid = validSlug(value.SeriesSlug)
	case "edition", "creator-application", "player-qualifier":
		valid = validSlug(value.SeriesSlug) && validSlug(value.EditionSlug)
	case "competition":
		valid = validSlug(value.CompetitionSlug)
	case "application-privacy-notice":
		valid = validSlug(value.SeriesSlug) && validOpaque(value.DocumentVersion)
	case "edition-participation-requirements":
		valid = validSlug(value.SeriesSlug) && validSlug(value.EditionSlug) && validOpaque(value.DocumentVersion)
	case "battle":
		valid = validSlug(value.CompetitionSlug) && validOpaque(value.BattleReference)
	}
	if !valid {
		return api4competios.PublicNavigationTargetDTO{}, false
	}
	return api4competios.PublicNavigationTargetDTO{Kind: value.Kind, SeriesSlug: value.SeriesSlug, EditionSlug: value.EditionSlug, CompetitionSlug: value.CompetitionSlug, BattleReference: value.BattleReference, DocumentVersion: value.DocumentVersion}, true
}
func mapCreator(value series.PublicCreatorProjection, now time.Time) api4competios.PublicCreatorDTO {
	result := api4competios.PublicCreatorDTO{DisplayName: value.DisplayName, AvatarURL: value.AvatarURL, CoarseRegion: value.CoarseRegion, Category: value.Category, Primary: api4competios.PublicPrimaryChannelDTO{Platform: value.Primary.Platform, URL: value.Primary.URL}, Status: string(value.Status), Metrics: make([]api4competios.PublicMetricDTO, 0, len(value.Metrics))}
	for _, metric := range value.Metrics {
		if metric.ReportedAt.After(now) {
			continue
		}
		mapped := api4competios.PublicMetricDTO{Type: string(metric.Type), ExactValue: metric.ExactValue, Source: string(metric.Source), VerificationStatus: string(metric.VerificationStatus), ReportedAt: metric.ReportedAt.UTC().Format(time.RFC3339)}
		if !metric.VerifiedAt.IsZero() {
			mapped.VerifiedAt = metric.VerifiedAt.UTC().Format(time.RFC3339)
		}
		result.Metrics = append(result.Metrics, mapped)
	}
	return result
}
func mapMomentum(value series.PublicMomentum) api4competios.PublicMomentumDTO {
	return api4competios.PublicMomentumDTO{AppliedCreators: value.UniqueCreators, ConfirmedCreators: value.ConfirmedCreators, SubscribersFollowers: value.SubscribersFollowers, MonthlyViews: value.MonthlyViews, ByRegion: cloneIntMap(value.ByRegion), ByPlatform: cloneIntMap(value.ByPlatform), Receipt: api4competios.PublicMomentumReceiptDTO{SourceRevision: revision(value.Receipt.SourceVersion), CountingRuleVersion: value.Receipt.CountingRuleVersion}}
}
func cloneIntMap(value map[string]int) map[string]int {
	if len(value) == 0 {
		return nil
	}
	result := make(map[string]int, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}
func revision(value int64) string { return fmt.Sprintf("v%d", value) }
func valueVersion(value series.PublicSeriesProjection) int64 {
	return value.Momentum.Receipt.SourceVersion
}
func editorialRank(rank int) *int {
	if rank == 0 {
		return nil
	}
	value := rank
	return &value
}
func maxRevision(left, right string) string {
	values := []string{left, right}
	sort.Strings(values)
	return values[len(values)-1]
}

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, api4competios.ErrNotFound), errors.Is(err, api4competios.ErrUnauthorized), errors.Is(err, api4competios.ErrForbidden), errors.Is(err, api4competios.ErrConflict), errors.Is(err, api4competios.ErrStale), errors.Is(err, api4competios.ErrInvalid):
		return err
	case errors.Is(err, series.ErrSeriesNotFound), errors.Is(err, series.ErrApplicationNotFound):
		return api4competios.ErrNotFound
	case errors.Is(err, series.ErrUnauthorized):
		return api4competios.ErrUnauthorized
	case errors.Is(err, series.ErrCommandConflict), errors.Is(err, series.ErrApplicationExists), errors.Is(err, series.ErrInvalidTransition), errors.Is(err, series.ErrCapacityReached):
		return api4competios.ErrConflict
	case errors.Is(err, series.ErrStaleVersion):
		return api4competios.ErrStale
	case errors.Is(err, competios.ErrCompetitionStaleVersion):
		return api4competios.ErrStale
	case errors.Is(err, competios.ErrEventStaleVersion):
		return api4competios.ErrStale
	case errors.Is(err, competios.ErrEventNotFound), errors.Is(err, competios.ErrTournamentNotFound), errors.Is(err, competios.ErrCompetitionNotFound), errors.Is(err, contract4competios.ErrNotFound):
		return api4competios.ErrNotFound
	case errors.Is(err, competios.ErrEventMappingConflict):
		return api4competios.ErrConflict
	case errors.Is(err, competios.ErrCommandConflict), errors.Is(err, competios.ErrCompetitionFull), errors.Is(err, competios.ErrCompetitionNotEnrolling), errors.Is(err, competios.ErrEventRosterAlreadyLocked), errors.Is(err, competios.ErrExternalOperationPending):
		return api4competios.ErrConflict
	case errors.Is(err, competios.ErrInvalidCompetition), errors.Is(err, competios.ErrInvalidEventRecord), errors.Is(err, competios.ErrInvalidEventClassification), errors.Is(err, competios.ErrInvalidParticipationOffer), errors.Is(err, competios.ErrInvalidQualification), errors.Is(err, competios.ErrInvalidEventRoster), errors.Is(err, competios.ErrInvalidCommand), errors.Is(err, competios.ErrInvalidSeeding), errors.Is(err, competios.ErrContestNotReady), errors.Is(err, competios.ErrScheduleNotConfirmed), errors.Is(err, competios.ErrInvalidLineup):
		return api4competios.ErrInvalid
	case errors.Is(err, series.ErrInvalidSeries), errors.Is(err, series.ErrInvalidCommand), errors.Is(err, series.ErrPortNotConfigured):
		return api4competios.ErrInvalid
	default:
		return err
	}
}
