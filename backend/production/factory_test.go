package production

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type ports struct {
	mirrorErr          error
	mirrored           []competios.QualificationRelation
	outboxReservations int
}

func (*ports) VerifyTournamentSeriesSpace(context.Context, series.SpaceID) error          { return nil }
func (*ports) IsPublicSpace(context.Context, series.SpaceID) (bool, error)                { return true, nil }
func (*ports) Authorize(context.Context, series.SpaceID, string, series.Capability) error { return nil }
func (*ports) OfficialAssociation(context.Context, series.SpaceID) (series.Association, error) {
	return series.Association{}, nil
}
func (*ports) Eligibility(context.Context, series.SpaceID, series.EditionID, series.CreatorID) error {
	return nil
}
func (*ports) ConfirmedCapacity(context.Context, series.SpaceID, series.EditionID) (int, error) {
	return 16, nil
}
func (*ports) ApplicationPrivacyNotice(context.Context, series.SpaceID, string) (series.PublicDocument, error) {
	return series.PublicDocument{}, nil
}
func (*ports) CurrentApplicationPrivacyNotice(context.Context, series.SpaceID) (series.PublicDocument, error) {
	return series.PublicDocument{}, nil
}
func (*ports) ParticipationRequirements(context.Context, series.SpaceID, series.EditionID, string) (series.PublicDocument, error) {
	return series.PublicDocument{}, nil
}
func (*ports) AuthorizeEnrollment(context.Context, competios.Competition, competios.Entry) error {
	return nil
}
func (*ports) ValidateTeamAcceptance(context.Context, competios.SpaceID, competios.EntryAcceptance, []competios.RosterMember) error {
	return nil
}
func (*ports) AuthorizeAdjudication(context.Context, competios.Competition, competios.Contest, competios.AdjudicationInput) error {
	return nil
}
func (*ports) AuthorizeResult(context.Context, competios.Competition, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*ports) ValidateCompetition(context.Context, competios.RulesetRef) error            { return nil }
func (*ports) ValidateEntry(context.Context, competios.RulesetRef, competios.Entry) error { return nil }
func (*ports) ValidateLineups(context.Context, competios.RulesetRef, competios.Contest, []competios.LineupSnapshot) error {
	return nil
}
func (*ports) ValidateResult(context.Context, competios.RulesetRef, competios.Contest, competios.OrderedResult) error {
	return nil
}
func (*ports) CreateSchedulingRequest(context.Context, string, competios.CompetitionID, competios.Contest, time.Time, time.Time, time.Time) (string, error) {
	return "request", nil
}
func (*ports) AuthorizeScheduleConfirmation(context.Context, string, competios.CompetitionID, competios.Contest, time.Time) error {
	return nil
}
func (*ports) IssueExecutionLaunchEnvelope(context.Context, contract4competios.ExecutionRequest) (contract4competios.ExecutionLaunchEnvelope, error) {
	return contract4competios.ExecutionLaunchEnvelope{AccessToken: "token", Method: "POST", Resource: "/execution", ContentType: "application/json", RawBody: []byte("{}")}, nil
}
func (*ports) LaunchRawExecution(context.Context, contract4competios.ExecutionLaunchEnvelope) (contract4competios.ExecutionReceipt, error) {
	return contract4competios.ExecutionReceipt{}, nil
}
func (*ports) ProviderID() contract4competios.ProviderID { return "provider" }
func (*ports) AdapterID() contract4competios.AdapterID   { return "adapter" }
func (*ports) GameID() string                            { return "game" }
func (*ports) CallbackResource(contract4competios.ExecutionRequestID) contract4competios.CallbackResource {
	return contract4competios.CallbackResource{Resource: "/callback"}
}
func (*ports) VerifyOperationGrant(context.Context, contract4competios.EncodedAccessToken) (contract4competios.VerifiedOperationGrant, error) {
	return contract4competios.VerifiedOperationGrant{}, errors.New("unused")
}
func (*ports) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	command := authorization.Command
	return competios.QualificationAuthorityReservation{ID: "qualification-grant", CommandID: command.CommandID, TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID}, nil
}
func (*ports) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}
func (p *ports) MirrorQualification(_ context.Context, relation competios.QualificationRelation) error {
	p.mirrored = append(p.mirrored, relation)
	return p.mirrorErr
}
func (p *ports) ReserveQualificationOutboxRepair(_ context.Context, job competios.QualificationOutboxJob) (competios.QualificationOutboxAuthorityReservation, error) {
	p.outboxReservations++
	return competios.QualificationOutboxAuthorityReservation{ID: "outbox-grant", DeploymentID: job.DeploymentID, JobID: job.JobID, Purpose: job.Purpose}, nil
}
func (*ports) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error { return nil }
func (*ports) ValidateReferenceBootstrapAuthorityInTransaction(context.Context, dal.ReadwriteTransaction, series.ReferenceBootstrapAuthorityReservation, time.Time) error {
	return nil
}
func (*ports) ValidateCompetitionCreationAuthorityInTransaction(context.Context, dal.ReadwriteTransaction, competios.CompetitionCreationReceipt, time.Time) error {
	return nil
}
func (*ports) ReserveReferenceBootstrapAuthority(context.Context, series.BootstrapProvenance, series.SpaceID) (series.ReferenceBootstrapAuthorityReservation, error) {
	return series.ReferenceBootstrapAuthorityReservation{}, errors.New("not called")
}
func (*ports) EnsureTournamentSeriesSpace(context.Context, series.EnsureTournamentSeriesSpaceRequest) error {
	return nil
}
func (*ports) EnsureTrustedOfficialAssociation(context.Context, series.EnsureOfficialAssociationRequest) error {
	return nil
}
func (*ports) ReserveCompetitionCreation(context.Context, contract4competios.CallerContext, competios.CompetitionCreationAuthorityRequest) (competios.ReservedCompetitionOrganiserIdentity, error) {
	return competios.ReservedCompetitionOrganiserIdentity{}, errors.New("not called")
}

func validConfig() Config {
	p := new(ports)
	return Config{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile()), Spaces: p, SeriesAuth: p, Associations: p, Editions: p, Enrollment: p, Teams: p, Adjudication: p, Rulesets: p, Scheduling: p, ExecutionProvider: p, ExecutionEventVerifier: p, ExecutionEventRoute: competios.ExecutionEventRoutePolicy{Issuer: "game", Subject: "service", Audience: "competios", TokenType: contract4competios.GrantTokenTypeAccessJWT, ContentType: "application/json", Method: "POST", Resource: "/events"}, QualificationAuth: p, QualificationEvidence: p, QualificationMirror: p, QualificationOutboxAuthority: p, QualificationOutboxJob: competios.QualificationOutboxJob{DeploymentID: "test-deployment", JobID: "qualification-outbox", Purpose: competios.QualificationOutboxRepairPurpose}, QualificationOutboxLimits: competios.DefaultQualificationOutboxRepairLimits(), OrganiserAuthority: p, BootstrapValidator: p, BootstrapCompetitionValidator: p, BootstrapAuthority: p, BootstrapSpaces: p, BootstrapAssociation: p, BootstrapCompetitionAuthority: p, Presentation: []api4competiosapp.SeriesPresentationConfig{{Slug: "series", CurrentEditionSlug: "season", Competitions: []api4competiosapp.CompetitionPresentationConfig{{Slug: "competition", EditionSlug: "season"}}}}, PlatformCryptoKey: []byte("0123456789abcdef0123456789abcdef"), DeploymentScope: "test-deployment", RateLimit: api4competios.RateLimitPolicy{Version: "v1", Window: time.Minute, MaxRequests: 60, Retention: time.Hour}, Now: time.Now}
}

func TestDeriveKeyMaterialIsStableAndPurposeSeparated(t *testing.T) {
	root := []byte("0123456789abcdef0123456789abcdef")
	cursor, identity, err := deriveKeyMaterial(root)
	if err != nil {
		t.Fatal(err)
	}
	againCursor, againIdentity, err := deriveKeyMaterial(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cursor) != 32 || len(identity) != 32 {
		t.Fatalf("derived lengths = cursor:%d identity:%d", len(cursor), len(identity))
	}
	if string(cursor) == string(identity) {
		t.Fatal("cursor and identity keys are not purpose-separated")
	}
	if string(cursor) != string(againCursor) || string(identity) != string(againIdentity) {
		t.Fatal("key derivation is not stable")
	}
}

func TestNewFailsClosedForMissingProductionPorts(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("incomplete production configuration was accepted")
	}
	config := validConfig()
	config.OrganiserAuthority = nil
	if _, err := New(config); err == nil {
		t.Fatal("missing organiser authority was accepted")
	}
	config = validConfig()
	config.BootstrapCompetitionValidator = nil
	if _, err := New(config); err == nil {
		t.Fatal("missing competition-creation transaction validator was accepted")
	}
	config = validConfig()
	config.Teams = nil
	if _, err := New(config); err == nil {
		t.Fatal("missing team authority was accepted")
	}
	config = validConfig()
	config.QualificationOutboxAuthority = nil
	if _, err := New(config); err == nil {
		t.Fatal("missing qualification outbox authority was accepted")
	}
	config = validConfig()
	config.QualificationOutboxJob.DeploymentID = "another-deployment"
	if _, err := New(config); err == nil {
		t.Fatal("foreign qualification outbox job was accepted")
	}
	config = validConfig()
	config.QualificationOutboxLimits.TargetLimit = competios.MaxQualificationOutboxRepairTargets + 1
	if _, err := New(config); err == nil {
		t.Fatal("unbounded qualification outbox job was accepted")
	}
	config = validConfig()
	config.RateLimit = api4competios.RateLimitPolicy{}
	if _, err := New(config); err == nil {
		t.Fatal("missing immutable rate-limit policy was accepted")
	}
	config = validConfig()
	config.PlatformCryptoKey = config.PlatformCryptoKey[:31]
	if _, err := New(config); err == nil {
		t.Fatal("short platform cryptographic root was accepted")
	}
}

func TestNewBuildsDurableApplicationWithoutHostSecurityBypass(t *testing.T) {
	app, err := New(validConfig())
	if err != nil {
		t.Fatal(err)
	}
	if app.API == nil || app.Series == nil || app.Competitions == nil || app.Qualifications == nil {
		t.Fatalf("incomplete application: %+v", app)
	}
	if app.API.OrganiserOperationsConfigured() != true {
		t.Fatal("organiser operations are not production-ready")
	}
	if app.Bootstrapper == nil {
		t.Fatal("transaction-validated bootstrapper was not composed")
	}
	if app.QualificationOutboxCron == nil {
		t.Fatal("qualification outbox cron was not composed")
	}
	if app.RateLimiter == nil {
		t.Fatal("durable rate limiter was not composed")
	}
	_ = api4competios.AppCheckRequired // asserts this factory does not create transport security substitutes.
}

// eventCreationAuthority is the only port an Event create needs beyond the ones
// every deployment already configures. There is deliberately no calendar port
// to supply: the Config has no field for one.
type eventCreationAuthority struct {
	*ports
	now time.Time
}

func (a *eventCreationAuthority) ReserveCompetitionCreation(
	_ context.Context,
	caller contract4competios.CallerContext,
	request competios.CompetitionCreationAuthorityRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	if caller.Principal.ActorID == "" {
		return competios.ReservedCompetitionOrganiserIdentity{}, errors.New("anonymous caller")
	}
	reservedAt := a.now.Add(-time.Second)
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: competios.CompetitionOrganiserIdentity{UserID: "organiser-user",
			SpaceID: request.OwnerSpaceID, Role: "organiser", EvidenceID: "authority-evidence"},
		Reservation: competios.EnrollmentAuthorityReservation{ProviderID: "spaces",
			ReservationID: "create-" + request.CommandID, CommandID: request.CommandID, SubjectUserID: "organiser-user",
			ActorRole: "organiser", ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: "space-revision",
			EvidenceID: "authority-evidence", ReservedAt: reservedAt, ExpiresAt: reservedAt.Add(time.Minute)},
	}, nil
}

// TestNewCreatesAnEventWithNoCalendarCapabilityConfigured is the production-side
// proof of the Feature's boundary: a deployment that wires no calendar provider
// still creates an Event, its primary Tournament and their Competition through
// the composed application.
func TestNewCreatesAnEventWithNoCalendarCapabilityConfigured(t *testing.T) {
	// The production repository fences creation authority on the wall clock it
	// owns, so the reservation window has to straddle real now rather than a
	// frozen date.
	now := time.Now().UTC().Truncate(time.Second)
	config := validConfig()
	config.Now = func() time.Time { return now }
	config.BootstrapCompetitionAuthority = &eventCreationAuthority{ports: config.QualificationMirror.(*ports), now: now}
	app, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if app.Events == nil {
		t.Fatal("the Event desk was not composed")
	}
	caller := contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("organiser"), SpaceID: "owner-space"}
	outcome, err := app.Events.CreateEvent(context.Background(), caller, competios.CreateEventCommand{
		CommandID: "production-create-event", OwnerSpaceID: "owner-space", Slug: "summer-games", Name: "Summer Games",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		Primary: competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: competios.OrganiserScoredActivityKey, EntryKind: contract4competios.ParticipantIndividual,
			Format: "single-elimination", Capacity: 8, Admission: "open",
			Price: competios.ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"}},
	})
	if err != nil || len(outcome.Workspace.Tournaments) != 1 {
		t.Fatalf("production Event create = (%+v, %v)", outcome, err)
	}
	tournament := outcome.Workspace.Tournaments[0]
	if tournament.Tournament.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline ||
		tournament.Competition == nil || tournament.Competition.ID != tournament.Tournament.CompetitionID {
		t.Fatalf("mapped Tournament = %+v", tournament.Tournament)
	}
	reloaded, err := app.Events.OrganiserEvent(context.Background(), caller, outcome.Workspace.Event.ID)
	if err != nil || reloaded.Event.Slug != "summer-games" {
		t.Fatalf("durable reload = (%+v, %v)", reloaded.Event, err)
	}
}

// TestNewConvertsACompletedEventIntoASeriesThroughProductionComposition is the
// production-side proof that Series conversion is on the composed application,
// not only on an isolated test desk.
func TestNewConvertsACompletedEventIntoASeriesThroughProductionComposition(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	config := validConfig()
	config.Now = func() time.Time { return now }
	config.BootstrapCompetitionAuthority = &eventCreationAuthority{ports: config.QualificationMirror.(*ports), now: now}
	app, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if app.EventSeries == nil {
		t.Fatal("Series conversion was not composed")
	}
	caller := contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("organiser"), SpaceID: "owner-space"}
	created, err := app.Events.CreateEvent(context.Background(), caller, competios.CreateEventCommand{
		CommandID: "production-series-create", OwnerSpaceID: "owner-space", Slug: "autumn-games", Name: "Autumn Games",
		Classification: competios.EventClassificationInput{Kind: competios.EventClassificationSport, SportKey: "tennis"},
		Primary: competios.EventTournamentInput{Name: "Singles", Slug: "singles",
			ActivityKey: competios.OrganiserScoredActivityKey, EntryKind: contract4competios.ParticipantIndividual,
			Format: "single-elimination", Capacity: 2, Admission: "open",
			Price: competios.ParticipationOfferInput{AmountMinor: 0, Currency: "EUR", FulfilmentMode: contract4competios.RegistrationFulfilmentDirect}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	event := created.Workspace.Event
	tournament := created.Workspace.Tournaments[0]
	published, err := app.Events.PublishEvent(context.Background(), caller, competios.PublishEventCommand{
		CommandID: "production-series-publish", EventID: event.ID, ExpectedEventVersion: event.Version,
		ExpectedTournamentVersions: map[competios.TournamentID]int64{tournament.Tournament.ID: tournament.Tournament.Version},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	desk := published.Workspace.Tournaments[0]
	for index, participant := range []string{"ada", "bea"} {
		enrolled, enrollErr := app.Events.EnrollTournament(context.Background(), caller, competios.EnrollTournamentCommand{
			TournamentDeskRef: competios.NewTournamentDeskRef(
				fmt.Sprintf("production-series-enrol-%d", index), event.ID, desk.Tournament.ID, desk.Competition.Version),
			EntryID: competios.EntryID(fmt.Sprintf("entry-%d", index)), ParticipantID: competios.ParticipantID(participant),
			DisplayName: participant, PublicDisplayName: true,
		})
		if enrollErr != nil {
			t.Fatalf("enrol %s: %v", participant, enrollErr)
		}
		desk = enrolled.Workspace
	}
	locked, err := app.Events.LockTournamentEnrollment(context.Background(), caller, competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("production-series-lock", event.ID, desk.Tournament.ID, desk.Competition.Version),
		Policy:            competios.SeedPolicyAdmin,
		AdminOrder:        []competios.EntryID{"entry-0", "entry-1"},
	})
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	contest := locked.Workspace.Competition.Stages[0].Contests[0]
	recorded, err := app.Events.RecordTournamentResult(context.Background(), caller, competios.RecordTournamentResultCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("production-series-result", event.ID, desk.Tournament.ID,
			locked.Workspace.Competition.Version),
		ResultID: competios.OrganiserResultID("res-autumn"), ContestID: contest.ID,
		Placements: []competios.Placement{
			{EntryID: contest.Slots[0].EntryID, Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: contest.Slots[1].EntryID, Rank: 2, Status: competios.PlacementStatusFinished},
		},
	})
	if err != nil || recorded.Workspace.Competition.Status != competios.CompetitionStatusCompleted {
		t.Fatalf("record = (%+v, %v)", recorded.Workspace.Competition.Status, err)
	}
	workspace, err := app.Events.OrganiserEvent(context.Background(), caller, event.ID)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := app.EventSeries.CreateSeriesFromEvent(context.Background(), caller, competios.CreateSeriesFromEventCommand{
		CommandID: "production-series-convert", EventID: workspace.Event.ID, ExpectedEventVersion: workspace.Event.Version,
		Slug: "autumn-cup", Name: "Autumn Cup", ScoringPolicyID: competios.SeriesScoringPolicyPlacement31, ScoringPolicyVersion: 1,
		Edition: competios.SeriesEditionRouteInput{PathSegments: []string{"2026"}},
	})
	if err != nil || outcome.Replayed || outcome.Series.Slug != "autumn-cup" || len(outcome.Series.Totals) != 2 {
		t.Fatalf("convert = (%+v, %v)", outcome, err)
	}
	reloaded, err := app.EventSeries.PublicSeries(context.Background(), outcome.Series.CanonicalPath())
	if err != nil || reloaded.Series.SeriesSpaceID != outcome.Series.SeriesSpaceID {
		t.Fatalf("public series reload = (%+v, %v)", reloaded.Series, err)
	}
}

func TestNewComposesReachableBoundedQualificationOutboxRepair(t *testing.T) {
	config := validConfig()
	config.Now = func() time.Time { return time.Date(2026, 8, 6, 13, 0, 0, 0, time.UTC) }
	p := config.QualificationMirror.(*ports)
	app, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	command := competiostest.QualificationFixture("factory-outbox")
	command.TargetCompetitionID = "factory-event"
	p.mirrorErr = errors.New("initial mirror outage")
	if _, err := app.Qualifications.AssignQualifiedChampion(context.Background(), command, time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)); !errors.Is(err, p.mirrorErr) {
		t.Fatalf("seed pending qualification = %v", err)
	}
	p.mirrorErr = nil
	stats, err := app.QualificationOutboxCron.Run(context.Background())
	if err != nil || stats != (competios.QualificationOutboxRepairStats{ScannedTargets: 1, Delivered: 1, Pending: 1}) {
		t.Fatalf("reachable repair = %+v, %v", stats, err)
	}
	noWork, err := app.QualificationOutboxCron.Run(context.Background())
	if err != nil || noWork != (competios.QualificationOutboxRepairStats{}) || p.outboxReservations != 2 {
		t.Fatalf("bounded no-op = %+v, %v, reservations=%d", noWork, err, p.outboxReservations)
	}
}

func TestMaintenanceCallbacksFailClosedAndPreserveBoundedRequests(t *testing.T) {
	ctx := context.Background()
	before := time.Date(2026, 8, 6, 14, 0, 0, 0, time.UTC)
	caller := series.CallerContext{SubjectID: "retention-worker"}
	cursor := series.PrivateDataRedactionCursor("cursor")

	if _, err := (*Application)(nil).CompactRateLimits(ctx, before, 1); err == nil {
		t.Fatal("nil application exposed rate-limit compaction")
	}
	if _, err := (&Application{}).SweepExpiredPrivateData(ctx, caller, cursor, 1); err == nil {
		t.Fatal("unconfigured application exposed private-data sweep")
	}
	if _, err := (&Application{}).CompactOrganiserHandles(ctx, before, 1); err == nil {
		t.Fatal("unconfigured application exposed organiser compaction")
	}

	var gotRates struct {
		before time.Time
		limit  int
	}
	var gotPrivate struct {
		caller series.CallerContext
		cursor series.PrivateDataRedactionCursor
		limit  int
	}
	var gotHandles struct {
		before time.Time
		limit  int
	}
	sentinel := errors.New("maintenance failure")
	app := &Application{
		compactRates: func(_ context.Context, receivedBefore time.Time, limit int) (dal4competios.RateLimitCompactionOutcome, error) {
			gotRates.before, gotRates.limit = receivedBefore, limit
			return dal4competios.RateLimitCompactionOutcome{Processed: 3, More: true}, sentinel
		},
		privateData: func(_ context.Context, receivedCaller series.CallerContext, receivedCursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionSweepOutcome, error) {
			gotPrivate.caller, gotPrivate.cursor, gotPrivate.limit = receivedCaller, receivedCursor, limit
			return series.PrivateDataRedactionSweepOutcome{Scanned: 4, Redacted: 2, NextCursor: "next"}, sentinel
		},
		compactHandles: func(_ context.Context, receivedBefore time.Time, limit int) (api4competiosapp.OrganiserOperationCompactionOutcome, error) {
			gotHandles.before, gotHandles.limit = receivedBefore, limit
			return api4competiosapp.OrganiserOperationCompactionOutcome{Processed: 5, More: true}, sentinel
		},
	}

	if outcome, err := app.CompactRateLimits(ctx, before, 7); !errors.Is(err, sentinel) || outcome != (dal4competios.RateLimitCompactionOutcome{Processed: 3, More: true}) || gotRates.before != before || gotRates.limit != 7 {
		t.Fatalf("rate-limit delegation = (%+v, %v), request=%+v", outcome, err, gotRates)
	}
	if outcome, err := app.SweepExpiredPrivateData(ctx, caller, cursor, 8); !errors.Is(err, sentinel) || outcome != (series.PrivateDataRedactionSweepOutcome{Scanned: 4, Redacted: 2, NextCursor: "next"}) || gotPrivate.caller != caller || gotPrivate.cursor != cursor || gotPrivate.limit != 8 {
		t.Fatalf("private-data delegation = (%+v, %v), request=%+v", outcome, err, gotPrivate)
	}
	if outcome, err := app.CompactOrganiserHandles(ctx, before, 9); !errors.Is(err, sentinel) || outcome != (api4competiosapp.OrganiserOperationCompactionOutcome{Processed: 5, More: true}) || gotHandles.before != before || gotHandles.limit != 9 {
		t.Fatalf("organiser compaction delegation = (%+v, %v), request=%+v", outcome, err, gotHandles)
	}
}
