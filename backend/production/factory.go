// Package production contains Competios-owned production composition. Hosts
// inject their narrow authority and game ports; this package owns durable
// Competios repositories and cannot silently fall back to memory state.
package production

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// Config contains only the ports whose authority belongs outside Competios and
// immutable public presentation. The factory owns every Competios durable
// repository, so production cannot accidentally split state across adapters.
type Config struct {
	DB dal.DB

	Spaces       series.SpacePort
	SeriesAuth   series.AuthorityPort
	Associations series.AssociationPort
	Editions     series.EditionPort

	Enrollment             competios.EnrollmentAuthorizer
	Teams                  competios.TeamAuthority
	Adjudication           competios.AdjudicationAuthorizer
	Rulesets               competios.RulesetValidator
	Scheduling             competios.SchedulingPort
	ExecutionProvider      competios.ExecutionProvider
	ExecutionEventVerifier contract4competios.OperationGrantVerifier
	ExecutionEventRoute    competios.ExecutionEventRoutePolicy

	QualificationAuth            competios.QualificationAuthorizer
	QualificationEvidence        competios.QualificationEvidenceVerifier
	QualificationMirror          competios.QualificationLinkMirror
	QualificationOutboxAuthority competios.QualificationOutboxAuthority
	QualificationOutboxJob       competios.QualificationOutboxJob
	QualificationOutboxLimits    competios.QualificationOutboxRepairLimits

	OrganiserAuthority api4competiosapp.OrganiserOperationAuthority
	// EventIdentities allocates the opaque Event, Tournament, Competition and
	// participation-offer identities. Nil selects the command-derived allocator,
	// so Event creation needs no host capability at all — in particular no
	// calendar provider, which this Feature makes strictly optional.
	EventIdentities competios.EventIdentityIssuer
	// EventOwnerSpaces is the Core-directory selection boundary used by Event
	// creation. Nil keeps reads and existing operations available while Event
	// creation fails closed; no browser-supplied opaque Space ID is accepted.
	EventOwnerSpaces contract4spaceus.ManagedSpaceDirectory
	// EventSports is the Sportius-backed descriptor lookup when available.
	// Nil exposes only the truthful server-owned Other sport descriptor.
	EventSports competios.SportDescriptorLookup
	// BookOnlineRegistrar is the Bookius capability. Nil is a supported
	// deployment: free direct Tournaments still register, and a paid child
	// fails retryably rather than enrolling somebody who never paid.
	BookOnlineRegistrar competios.BookOnlineRegistrar
	// AttendanceProjector is the Eventius capability. Nil leaves attendance
	// intentions queued and undelivered, which changes no Entry, no money and
	// no result — attendance is a projection, never an authority.
	AttendanceProjector           competios.AttendanceProjector
	BootstrapValidator            dal4competios.ReferenceBootstrapTransactionValidator
	BootstrapCompetitionValidator dal4competios.CompetitionCreationTransactionValidator
	BootstrapAuthority            series.ReferenceBootstrapAuthorizer
	BootstrapSpaces               series.TournamentSeriesSpaceBootstrapPort
	BootstrapAssociation          series.OfficialAssociationBootstrapPort
	BootstrapCompetitionAuthority competios.CompetitionCreationAuthority
	Presentation                  []api4competiosapp.SeriesPresentationConfig
	// PlatformCryptoKey is the 32-byte platform root supplied by the host.
	// Competios derives purpose-specific keys from it; hosts must not reuse an
	// integration credential or provision independent per-purpose values.
	PlatformCryptoKey []byte
	DeploymentScope   string
	// RateLimit is immutable host policy. Competios owns the durable counter
	// implementation and maintenance; hosts must not substitute process-local
	// state for it.
	RateLimit api4competios.RateLimitPolicy
	Now       func() time.Time
	Random    func([]byte) error
}

// Application is the fully assembled Competios application and the bounded
// maintenance callbacks a host may schedule. HTTP auth, App Check, and
// trusted client-key resolution stay host-owned API concerns.
type Application struct {
	API                     *api4competiosapp.Application
	Series                  *series.Service
	Competitions            *competios.Service
	Qualifications          *competios.QualificationService
	ExecutionEvents         *competios.ExecutionEventIngress
	Events                  *competios.EventService
	Registrations           *competios.EventRegistrationService
	Attendance              *competios.EventAttendanceService
	EventSeries             *competios.EventSeriesService
	Bootstrapper            *series.ReferenceBootstrapper
	QualificationOutboxCron *api4competiosapp.QualificationOutboxCron
	RateLimiter             api4competios.RateLimiter

	privateData    func(context.Context, series.CallerContext, series.PrivateDataRedactionCursor, int) (series.PrivateDataRedactionSweepOutcome, error)
	compactHandles func(context.Context, time.Time, int) (api4competiosapp.OrganiserOperationCompactionOutcome, error)
	compactRates   func(context.Context, time.Time, int) (dal4competios.RateLimitCompactionOutcome, error)
}

func (a *Application) CompactRateLimits(ctx context.Context, before time.Time, limit int) (dal4competios.RateLimitCompactionOutcome, error) {
	if a == nil || a.compactRates == nil {
		return dal4competios.RateLimitCompactionOutcome{}, errors.New("competios production: rate-limit compaction is unavailable")
	}
	return a.compactRates(ctx, before, limit)
}

func (a *Application) SweepExpiredPrivateData(ctx context.Context, caller series.CallerContext, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionSweepOutcome, error) {
	if a == nil || a.privateData == nil {
		return series.PrivateDataRedactionSweepOutcome{}, errors.New("competios production: private-data sweep is unavailable")
	}
	return a.privateData(ctx, caller, cursor, limit)
}

// ProjectPendingAttendance is the scheduled drain of the attendance outbox. It
// is a maintenance callback rather than a request-time step on purpose: an
// Eventius that is slow, failing or absent must never delay or undo an Entry,
// so the invitation is delivered later instead of never being owed.
func (a *Application) ProjectPendingAttendance(ctx context.Context, limit int) (competios.AttendanceProjectionStats, error) {
	if a == nil || a.Attendance == nil {
		return competios.AttendanceProjectionStats{}, errors.New("competios production: attendance projection is unavailable")
	}
	return a.Attendance.ProjectPendingAttendance(ctx, limit)
}

func (a *Application) CompactOrganiserHandles(ctx context.Context, before time.Time, limit int) (api4competiosapp.OrganiserOperationCompactionOutcome, error) {
	if a == nil || a.compactHandles == nil {
		return api4competiosapp.OrganiserOperationCompactionOutcome{}, errors.New("competios production: organiser compaction is unavailable")
	}
	return a.compactHandles(ctx, before, limit)
}

// New fails closed: no service, facade, bootstrapper, or maintenance callback
// is returned until all externally-owned trust ports and local secrets exist.
func New(config Config) (*Application, error) {
	if config.DB == nil || config.Spaces == nil || config.SeriesAuth == nil || config.Associations == nil || config.Editions == nil ||
		config.Enrollment == nil || config.Teams == nil || config.Adjudication == nil || config.Rulesets == nil || config.Scheduling == nil || config.ExecutionProvider == nil || config.ExecutionEventVerifier == nil ||
		config.QualificationAuth == nil || config.QualificationEvidence == nil || config.QualificationMirror == nil || config.QualificationOutboxAuthority == nil || config.OrganiserAuthority == nil || config.BootstrapValidator == nil || config.BootstrapCompetitionValidator == nil ||
		config.BootstrapAuthority == nil || config.BootstrapSpaces == nil || config.BootstrapCompetitionAuthority == nil ||
		config.Now == nil || len(config.PlatformCryptoKey) != 32 || config.DeploymentScope == "" || len(config.Presentation) == 0 {
		return nil, errors.New("competios production: incomplete configuration")
	}
	cursorKey, identityKey, err := deriveKeyMaterial(config.PlatformCryptoKey)
	if err != nil {
		return nil, err
	}
	if config.QualificationOutboxJob.DeploymentID != config.DeploymentScope {
		return nil, errors.New("competios production: qualification outbox job has another deployment")
	}
	if config.Random == nil {
		config.Random = func(bytes []byte) error { _, err := rand.Read(bytes); return err }
	}
	rateLimiter, err := dal4competios.NewRateLimiter(dal4competios.RateLimiterConfig{DB: config.DB, Policy: config.RateLimit, DeploymentScope: config.DeploymentScope, IdentityKey: identityKey, Now: config.Now})
	if err != nil {
		return nil, err
	}

	repository := dal4competios.NewWithTransactionValidators(config.DB, config.BootstrapValidator, config.BootstrapCompetitionValidator)
	seriesRepository := dal4competios.NewSeriesRepository(repository)
	seriesService, err := series.NewService(seriesRepository, config.Spaces, config.SeriesAuth, config.Associations, config.Editions, config.Now)
	if err != nil {
		return nil, err
	}
	rulesets, err := competios.NewTournamentActivityRulesetValidator(config.Rulesets)
	if err != nil {
		return nil, err
	}
	competitionService, err := competios.NewService(repository, config.Enrollment, config.Teams, config.Adjudication, rulesets, config.Scheduling, config.ExecutionProvider)
	if err != nil {
		return nil, err
	}
	creationService, err := competios.NewCompetitionCreationService(competitionService, config.BootstrapCompetitionAuthority, config.Now)
	if err != nil {
		return nil, err
	}
	// The Event desk is always composed. Nothing about creating an Event, its
	// primary Tournament and its Competition depends on a calendar capability,
	// so there is no configuration under which the core create path is absent.
	eventSports := config.EventSports
	if eventSports == nil {
		eventSports = competios.DefaultSportDescriptorLookup()
	}
	eventService, err := competios.NewEventService(repository, competitionService, creationService,
		productionEventOrganiserAuthorizer{authority: config.OrganiserAuthority}, config.EventIdentities, eventSports, config.Now)
	if err != nil {
		return nil, err
	}
	// Registration and attendance are composed unconditionally, but their
	// outbound ports are not. A deployment with no Bookius fails paid children
	// retryably instead of enrolling an unpaid one, and one with no Eventius
	// still enrols participants and simply never delivers an invitation.
	registrationService, err := competios.NewEventRegistrationService(repository, repository, competitionService,
		config.BookOnlineRegistrar, productionEventOrganiserAuthorizer{authority: config.OrganiserAuthority}, config.Now)
	if err != nil {
		return nil, err
	}
	attendanceService, err := competios.NewEventAttendanceService(repository, repository, competitionService,
		config.AttendanceProjector, productionEventOrganiserAuthorizer{authority: config.OrganiserAuthority}, config.Now)
	if err != nil {
		return nil, err
	}
	// Series conversion is always composed. NewEventSeriesService also teaches
	// the Event desk to resolve recurring edition URLs through the Series route
	// index, so a host cannot offer conversion while leaving those paths dark.
	eventSeriesService, err := competios.NewEventSeriesService(eventService, repository, nil, config.Now)
	if err != nil {
		return nil, err
	}
	executionEvents, err := competios.NewExecutionEventIngress(competitionService, config.ExecutionEventVerifier, config.ExecutionEventRoute)
	if err != nil {
		return nil, err
	}
	qualificationService, err := competios.NewQualificationService(repository, config.QualificationAuth, config.QualificationEvidence, config.QualificationMirror, repository)
	if err != nil {
		return nil, err
	}
	qualificationOutboxService, err := competios.NewQualificationOutboxRepairService(repository, config.QualificationOutboxAuthority, config.QualificationMirror, config.Now)
	if err != nil {
		return nil, err
	}
	qualificationOutboxCron, err := api4competiosapp.NewQualificationOutboxCron(api4competiosapp.QualificationOutboxCronConfig{
		Service: qualificationOutboxService,
		Job:     config.QualificationOutboxJob,
		Limits:  config.QualificationOutboxLimits,
	})
	if err != nil {
		return nil, err
	}
	editionResolver, err := api4competiosapp.NewProductionEditionSlugResolver(repository)
	if err != nil {
		return nil, err
	}
	public, err := api4competiosapp.NewRepositoryPublicPresentation(api4competiosapp.RepositoryPublicPresentationConfig{SeriesService: seriesService, Editions: repository, Competitions: repository, Series: config.Presentation})
	if err != nil {
		return nil, err
	}
	plans := dal4competios.NewOrganiserOperationPlanRepository(config.DB)
	handles := dal4competios.NewOrganiserOperationsRepository(config.DB)
	operations, err := api4competiosapp.NewProductionOrganiserOperations(api4competiosapp.ProductionOrganiserOperationsConfig{Authority: config.OrganiserAuthority, Series: seriesRepository, Editions: repository, Plans: plans, Handles: handles, Qualifications: qualificationService, Competitions: competitionService, IdentityKey: identityKey, DeploymentScope: config.DeploymentScope, Now: config.Now, Random: config.Random})
	if err != nil {
		return nil, err
	}
	offline, err := api4competiosapp.NewOfflineTournamentPort(api4competiosapp.OfflineTournamentPortConfig{Authority: config.OrganiserAuthority, Editions: repository})
	if err != nil {
		return nil, err
	}
	var eventOwnerSpaces api4competiosapp.EventOwnerSpaceDirectory
	if config.EventOwnerSpaces != nil {
		eventOwnerSpaces, err = api4competiosapp.NewManagedEventOwnerSpaceDirectory(config.EventOwnerSpaces)
		if err != nil {
			return nil, err
		}
	}
	api, err := api4competiosapp.New(api4competiosapp.Config{Service: seriesService, Competitions: competitionService, Events: eventService, Registrations: registrationService, Attendance: attendanceService, EventSeries: eventSeriesService, EventOwnerSpaces: eventOwnerSpaces, Editions: editionResolver, Public: public, Operations: operations, Offline: offline, Now: config.Now, CursorKey: cursorKey})
	if err != nil {
		return nil, err
	}
	seriesPort, err := series.NewServiceCatalogueBootstrapPort(seriesService)
	if err != nil {
		return nil, err
	}
	competitionPort, err := series.NewServiceTargetCompetitionBootstrapPort(creationService, repository)
	if err != nil {
		return nil, err
	}
	editionService, err := series.NewEditionService(repository, config.Now)
	if err != nil {
		return nil, err
	}
	bootstrapper, err := series.NewReferenceBootstrapper(repository, config.BootstrapAuthority, config.BootstrapSpaces, config.BootstrapAssociation, seriesPort, editionService, competitionPort)
	if err != nil {
		return nil, err
	}
	return &Application{API: api, Series: seriesService, Competitions: competitionService, Events: eventService,
		Registrations: registrationService, Attendance: attendanceService, EventSeries: eventSeriesService,
		Qualifications: qualificationService, ExecutionEvents: executionEvents, RateLimiter: rateLimiter,
		Bootstrapper:            bootstrapper,
		QualificationOutboxCron: qualificationOutboxCron,
		privateData:             seriesService.SweepExpiredPrivateData,
		compactHandles:          handles.CompactOrganiserOperations,
		compactRates:            rateLimiter.CompactRateLimits,
	}, nil
}

type productionEventOrganiserAuthorizer struct {
	authority api4competiosapp.OrganiserOperationAuthority
}

func (a productionEventOrganiserAuthorizer) AuthorizeEventOrganiser(ctx context.Context, caller contract4competios.CallerContext, spaceID competios.SpaceID) error {
	if a.authority == nil || caller.Principal.Kind != contract4competios.PrincipalAuthenticated || caller.Principal.ActorID == "" || spaceID == "" {
		return contract4competios.ErrNotFound
	}
	if err := a.authority.AuthorizeOrganiserOperation(ctx, series.SpaceID(spaceID), string(caller.Principal.ActorID)); err != nil {
		return contract4competios.ErrNotFound
	}
	return nil
}

func deriveKeyMaterial(platformRoot []byte) (cursorKey, identityKey []byte, err error) {
	if len(platformRoot) != 32 {
		return nil, nil, errors.New("competios production: platform cryptographic root must be 32 bytes")
	}
	cursorKey, err = hkdf.Key(sha256.New, platformRoot, nil, "sneat-co/competios/cursor/v1", 32)
	if err != nil {
		return nil, nil, err
	}
	identityKey, err = hkdf.Key(sha256.New, platformRoot, nil, "sneat-co/competios/identity/v1", 32)
	if err != nil {
		return nil, nil, err
	}
	return cursorKey, identityKey, nil
}
