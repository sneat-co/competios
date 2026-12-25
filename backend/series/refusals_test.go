package series_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const programmeSpace, programmeCreator = series.SpaceID("space"), series.CreatorID("creator")

var (
	programmeOrganiser = series.CallerContext{SubjectID: "organiser"}
	programmeApplicant = series.CallerContext{SubjectID: string(programmeCreator)}
)

// programme is one creator's path through one edition of one Series.
type programme struct {
	*series.Service
	repository *seriesmemory.Repository
}

type programmeCall func(*programme, series.Command) (series.Outcome, error)

func review(state series.ApplicationState) programmeCall {
	return func(p *programme, c series.Command) (series.Outcome, error) {
		return p.Review(context.Background(), programmeOrganiser, programmeSpace, c, state)
	}
}

func asApplicant(call func(*series.Service, context.Context, series.CallerContext, series.SpaceID, series.Command) (series.Outcome, error)) programmeCall {
	return func(p *programme, c series.Command) (series.Outcome, error) {
		return call(p.Service, context.Background(), programmeApplicant, programmeSpace, c)
	}
}

func asOrganiser(call func(*series.Service, context.Context, series.CallerContext, series.SpaceID, series.Command) (series.Outcome, error)) programmeCall {
	return func(p *programme, c series.Command) (series.Outcome, error) {
		return call(p.Service, context.Background(), programmeOrganiser, programmeSpace, c)
	}
}

func revoke(p *programme, c series.Command) (series.Outcome, error) {
	c.Reason = "reason"
	return p.RevokeOrCorrect(context.Background(), programmeOrganiser, programmeSpace, c, false)
}

// programmePath leads from no application to a confirmed commitment.
var programmePath = []struct {
	state string
	enter programmeCall
}{
	{"draft", asApplicant((*series.Service).CreateDraft)},
	{"submitted", asApplicant((*series.Service).Submit)},
	{"under review", review(series.ApplicationUnderReview)},
	{"approved", review(series.ApplicationApproved)},
	{"invited", asOrganiser((*series.Service).Invite)},
	{"accepted", asApplicant((*series.Service).Accept)},
	{"confirmed", asApplicant((*series.Service).Confirm)},
}

func (p *programme) command(id string) series.Command {
	c := creatorCommand(p.repository, programmeSpace, id, programmeCreator)
	c.EditionID, c.TermsVersion = "edition", "terms-v1"
	return c
}

// programmeAt returns a programme that has reached the named state.
func programmeAt(t *testing.T, state string) *programme {
	t.Helper()
	ctx, service, repository := testService(t, programmeSpace)
	p := &programme{service, repository}
	if _, err := p.Create(ctx, programmeOrganiser, seriestest.CreateCommand(programmeSpace)); err != nil {
		t.Fatal(err)
	}
	last := slices.IndexFunc(programmePath, func(step struct {
		state string
		enter programmeCall
	}) bool {
		return step.state == state
	})
	for _, step := range programmePath[:last+1] {
		if _, err := step.enter(p, p.command("enter "+step.state)); err != nil {
			t.Fatalf("enter %s: %v", step.state, err)
		}
	}
	return p
}

func TestCommandsAreRefusedOutsideTheirState(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", series.MaxCreatorReviewerNoteBytes+1)
	apply := func(change func(*series.Command)) programmeCall {
		return func(p *programme, c series.Command) (series.Outcome, error) {
			c.ExpectedVersion = 0
			change(&c)
			return p.Apply(context.Background(), programmeApplicant, programmeSpace, c)
		}
	}
	with := func(call programmeCall, change func(*series.Command)) programmeCall {
		return func(p *programme, c series.Command) (series.Outcome, error) {
			change(&c)
			return call(p, c)
		}
	}
	createDraft, updateDraft := asApplicant((*series.Service).CreateDraft), asApplicant((*series.Service).UpdateDraft)
	setProfile, submit := asApplicant((*series.Service).SetPublicProfile), asApplicant((*series.Service).Submit)
	invite, accept := asOrganiser((*series.Service).Invite), asApplicant((*series.Service).Accept)
	confirm, decline := asApplicant((*series.Service).Confirm), asApplicant((*series.Service).DeclineInvite)
	withdraw := asApplicant((*series.Service).Withdraw)
	noEdition := func(c *series.Command) { c.EditionID = "" }
	noVersion := func(c *series.Command) { c.ExpectedVersion = 0 }
	noName := func(c *series.Command) { c.Profile.DisplayName = "" }
	longContact := func(c *series.Command) { c.Private.Contact = long }
	for name, test := range map[string]struct {
		state string
		call  programmeCall
		want  error
	}{
		"second draft":                {"draft", createDraft, series.ErrApplicationExists},
		"draft without a name":        {"", with(createDraft, noName), series.ErrInvalidCommand},
		"draft with a long contact":   {"", with(createDraft, longContact), series.ErrInvalidCommand},
		"update with a long contact":  {"draft", with(updateDraft, longContact), series.ErrInvalidCommand},
		"update of nothing":           {"", updateDraft, series.ErrApplicationNotFound},
		"creator without a version":   {"draft", with(updateDraft, noVersion), series.ErrInvalidCommand},
		"unencodable command":         {"draft", with(updateDraft, func(c *series.Command) { c.Observation.ReportedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) }), errUnencodable},
		"second submission":           {"submitted", submit, series.ErrInvalidTransition},
		"profile without a name":      {"draft", with(setProfile, noName), series.ErrInvalidCommand},
		"long reviewer notes":         {"submitted", with(review(series.ApplicationUnderReview), func(c *series.Command) { c.Private.ReviewerNotes = long }), series.ErrInvalidCommand},
		"long decline reason":         {"submitted", with(review(series.ApplicationDeclined), func(c *series.Command) { c.Reason = long }), series.ErrInvalidCommand},
		"staff without a version":     {"submitted", with(review(series.ApplicationUnderReview), noVersion), series.ErrInvalidCommand},
		"withdrawal of a draft":       {"draft", withdraw, series.ErrInvalidTransition},
		"invite without an edition":   {"approved", with(invite, noEdition), series.ErrInvalidTransition},
		"invite before approval":      {"submitted", invite, series.ErrInvalidTransition},
		"second invite":               {"invited", invite, series.ErrInvalidTransition},
		"accept without an invite":    {"approved", accept, series.ErrInvalidTransition},
		"decline without an invite":   {"approved", decline, series.ErrInvalidTransition},
		"confirm without a version":   {"accepted", with(confirm, noVersion), series.ErrInvalidCommand},
		"confirm without an edition":  {"accepted", with(confirm, noEdition), series.ErrInvalidCommand},
		"confirm before acceptance":   {"invited", confirm, series.ErrInvalidTransition},
		"revoke without a commitment": {"approved", revoke, series.ErrInvalidTransition},
		"application without an ID":   {"", apply(func(c *series.Command) { c.CommandID = "" }), series.ErrInvalidCommand},
		"application for another":     {"", apply(func(c *series.Command) { c.CreatorID = "other" }), series.ErrUnauthorized},
		"application without notice":  {"", apply(func(c *series.Command) { c.ApplicationNoticeVersion = "" }), series.ErrInvalidCommand},
	} {
		p := programmeAt(t, test.state)
		before, err := p.repository.Get(context.Background(), programmeSpace)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := test.call(p, p.command("refused"))
		if test.want == errUnencodable && err != nil {
			err = errUnencodable
		}
		if !errors.Is(err, test.want) || outcome != (series.Outcome{}) {
			t.Errorf("%s: %+v, %v, want %v", name, outcome, err, test.want)
		}
		if after, _ := p.repository.Get(context.Background(), programmeSpace); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: a refused command changed the Series", name)
		}
	}
	p := programmeAt(t, "submitted")
	if _, err := p.Review(context.Background(), series.CallerContext{}, programmeSpace, p.command("anonymous"), series.ApplicationUnderReview); !errors.Is(err, series.ErrUnauthorized) {
		t.Errorf("anonymous reviewer = %v", err)
	}
}

var errUnencodable = errors.New("JSON cannot encode the command")

func TestReceiptValidationRefusals(t *testing.T) {
	t.Parallel()
	p := programmeAt(t, "draft")
	stored, err := p.repository.Get(context.Background(), programmeSpace)
	if err != nil {
		t.Fatal(err)
	}
	command := creatorCommandAt("enter draft", 1)
	if outcome, err := series.ValidateCommandReceipt(stored, "create-draft", command); err != nil || outcome.State != series.ApplicationDraft {
		t.Fatalf("exact receipt = %+v, %v", outcome, err)
	}
	unknown, unencodable := command, command
	unknown.CommandID = "unknown"
	unencodable.Observation.ReportedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		action  string
		command series.Command
		text    string
	}{
		"no action":       {"", command, series.ErrInvalidCommand.Error()},
		"unknown command": {"create-draft", unknown, series.ErrInvalidCommand.Error()},
		"unencodable":     {"create-draft", unencodable, "year outside of range"},
		"other action":    {"update-draft", command, series.ErrCommandConflict.Error()},
	} {
		if outcome, err := series.ValidateCommandReceipt(stored, test.action, test.command); err == nil || !strings.Contains(err.Error(), test.text) || outcome != (series.Outcome{}) {
			t.Errorf("%s: %+v, %v", name, outcome, err)
		}
	}
}

func creatorCommandAt(id string, version int64) series.Command {
	c := seriestest.CreatorCommand(id, version, programmeCreator)
	c.EditionID, c.TermsVersion = "edition", "terms-v1"
	return c
}

func TestProjectionVisibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := programmeAt(t, "confirmed")
	yes := true
	consent := p.command("consent")
	consent.ListingConsent, consent.MetricsConsent = &yes, &yes
	if _, err := p.SetConsents(ctx, programmeApplicant, programmeSpace, consent); err != nil {
		t.Fatal(err)
	}
	metric := p.command("metric")
	metric.Observation = series.MetricObservation{ChannelID: metric.Profile.Primary.ID, Platform: metric.Profile.Primary.Platform, Type: series.MetricFollowers,
		ExactValue: 7, Source: series.MetricSourceCreatorReported, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationUnverified}
	if _, err := p.ReportMetric(ctx, programmeApplicant, programmeSpace, metric); err != nil {
		t.Fatal(err)
	}
	view, err := p.PublicBySlug(ctx, "community-cup")
	if err != nil || view.Momentum.ConfirmedCreators != 1 || view.Momentum.SubscribersFollowers != 7 {
		t.Errorf("public view = %+v, %v", view.Momentum, err)
	}
	// The creator moves to another channel; the old audience no longer counts.
	profile := p.command("profile")
	profile.Profile.Primary.ID = "new-channel"
	if _, err := p.SetPublicProfile(ctx, programmeApplicant, programmeSpace, profile); err != nil {
		t.Fatal(err)
	}
	if view, err = p.PublicBySlug(ctx, "community-cup"); err != nil || view.Momentum.SubscribersFollowers != 0 || len(view.Creators[0].Metrics) != 0 {
		t.Errorf("view after a channel change = %+v, %v", view, err)
	}

	for index, other := range []series.CreateSeriesCommand{
		{Slug: "unlisted", Name: "Unlisted", Visibility: series.VisibilityUnlisted},
		{Slug: "zebra", Name: "Zebra", Visibility: series.VisibilityPublic, EditorialRank: -1},
		{Slug: "aardvark", Name: "Aardvark", Visibility: series.VisibilityPublic},
		{Slug: "closed", Name: "Closed", Visibility: series.VisibilityPublic},
	} {
		other.CommandID, other.SpaceID, other.ConfirmedCapacity = "create", series.SpaceID(other.Slug), 1
		if _, err := p.Create(ctx, programmeOrganiser, other); err != nil {
			t.Fatal(index, err)
		}
	}
	service, err := series.NewService(p.repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{programmeSpace: true, "unlisted": true, "zebra": true, "aardvark": true}},
		&seriestest.Authority{}, &seriestest.Associations{}, &seriestest.Editions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := service.PublicCatalogue(ctx)
	var names []string
	for _, entry := range catalogue {
		names = append(names, entry.Name)
	}
	if want := []string{"Zebra", "Aardvark", "Community Cup"}; err != nil || !slices.Equal(names, want) {
		t.Errorf("catalogue = %v, %v, want %v", names, err, want)
	}
	for _, slug := range []string{"", "missing", "unlisted", "closed"} {
		if view, err := service.PublicBySlug(ctx, slug); !errors.Is(err, series.ErrSeriesNotFound) || view.Name != "" {
			t.Errorf("slug %q = %+v, %v", slug, view, err)
		}
	}
	if _, err := service.Applicant(ctx, series.CallerContext{SubjectID: "stranger"}, programmeSpace, "stranger"); !errors.Is(err, series.ErrApplicationNotFound) {
		t.Errorf("applicant without an application = %v", err)
	}
	if _, err := service.Reviewer(ctx, programmeOrganiser, programmeSpace, "stranger"); !errors.Is(err, series.ErrApplicationNotFound) {
		t.Errorf("review of no application = %v", err)
	}
}

func TestReviewerQueuePages(t *testing.T) {
	t.Parallel()
	ctx, service, repository := testService(t, programmeSpace)
	if _, err := service.Create(ctx, programmeOrganiser, seriestest.CreateCommand(programmeSpace)); err != nil {
		t.Fatal(err)
	}
	for _, creator := range []series.CreatorID{"c", "a", "b"} {
		if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, programmeSpace, creatorCommand(repository, programmeSpace, "draft-"+string(creator), creator)); err != nil {
			t.Fatal(err)
		}
	}
	var pages [][]series.CreatorID
	for after := ""; len(pages) == 0 || after != ""; {
		applications, next, version, err := service.ReviewerQueue(ctx, programmeOrganiser, programmeSpace, after, 2)
		if err != nil || version != 4 {
			t.Fatalf("page after %q: version %d, %v", after, version, err)
		}
		var page []series.CreatorID
		for _, application := range applications {
			page = append(page, application.CreatorID)
		}
		pages, after = append(pages, page), next
	}
	if want := [][]series.CreatorID{{"a", "b"}, {"c"}}; !reflect.DeepEqual(pages, want) {
		t.Errorf("pages = %v, want %v", pages, want)
	}
}

// sweepRepository serves a fixed scan over a real repository.
type sweepRepository struct {
	*seriesmemory.Repository
	target series.PrivateDataRedactionTarget
	stale  bool // Get serves the aggregate as it was before the redaction
	before *series.Series
}

func (r *sweepRepository) ScanPrivateDataRedactionDue(context.Context, time.Time, series.PrivateDataRedactionCursor, int) (series.PrivateDataRedactionScan, error) {
	return series.PrivateDataRedactionScan{Targets: []series.PrivateDataRedactionTarget{r.target}, ScannedAggregates: 1}, nil
}
func (r *sweepRepository) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	if r.stale {
		return series.Clone(r.before)
	}
	return r.Repository.Get(ctx, id)
}

func TestSweepCountsTargetsAlreadyHandled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := programmeAt(t, "submitted")
	if _, err := p.Withdraw(ctx, programmeApplicant, programmeSpace, p.command("withdraw")); err != nil {
		t.Fatal(err)
	}
	withdrawn, err := p.repository.Get(ctx, programmeSpace)
	if err != nil {
		t.Fatal(err)
	}
	repository := &sweepRepository{Repository: p.repository, before: withdrawn,
		target: series.PrivateDataRedactionTarget{SpaceID: programmeSpace, CreatorID: programmeCreator, ExpectedVersion: withdrawn.Version}}
	service, err := series.NewService(repository, &seriestest.Spaces{}, &seriestest.Authority{}, &seriestest.Associations{}, &seriestest.Editions{},
		func() time.Time { return seriestest.Now.Add(series.TerminalPrivateRetention) })
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		stale bool
		want  series.PrivateDataRedactionSweepOutcome
	}{
		{false, series.PrivateDataRedactionSweepOutcome{Scanned: 1, ScannedAggregates: 1, Redacted: 1}},
		{false, series.PrivateDataRedactionSweepOutcome{Scanned: 1, ScannedAggregates: 1, Stale: 1}},
		{true, series.PrivateDataRedactionSweepOutcome{Scanned: 1, ScannedAggregates: 1, Replayed: 1}},
	} {
		repository.stale = test.stale
		if got, err := service.SweepExpiredPrivateData(ctx, programmeOrganiser, "", 1); err != nil || got != test.want {
			t.Errorf("sweep (stale read %t) = %+v, %v, want %+v", test.stale, got, err, test.want)
		}
	}
}

// plainRepository hides the bootstrap capability.
type plainRepository struct{ series.Repository }

func TestBootstrapCatalogueRefusals(t *testing.T) {
	t.Parallel()
	now := seriestest.Now
	memory := seriesmemory.NewRepositoryWithClock(func() time.Time { return now })
	for name, test := range map[string]struct {
		repository series.Repository
		later      time.Duration // clock advance after the first check
		change     func(*series.EnsureSeriesCatalogueRequest)
		want       error
	}{
		"no capacity":          {memory, 0, func(r *series.EnsureSeriesCatalogueRequest) { r.Spec.ConfirmedCapacity = 0 }, series.ErrInvalidSeries},
		"other stage":          {memory, 0, func(r *series.EnsureSeriesCatalogueRequest) { r.Provenance.Stage = series.BootstrapStageEdition }, series.ErrInvalidSeries},
		"expired on the way":   {memory, time.Hour, func(*series.EnsureSeriesCatalogueRequest) {}, series.ErrInvalidSeries},
		"incapable repository": {plainRepository{memory}, 0, func(*series.EnsureSeriesCatalogueRequest) {}, series.ErrPortNotConfigured},
	} {
		reads := 0
		service, err := series.NewService(test.repository, &seriestest.Spaces{}, &seriestest.Authority{}, &seriestest.Associations{}, &seriestest.Editions{}, func() time.Time {
			reads++
			return now.Add(time.Duration(min(reads, 2)-1) * test.later)
		})
		if err != nil {
			t.Fatal(err)
		}
		request := catalogueBootstrapRequest("root", now)
		test.change(&request)
		if err := service.EnsureBootstrapCatalogue(context.Background(), request); !errors.Is(err, test.want) {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
	if _, err := memory.Get(context.Background(), "space"); !errors.Is(err, series.ErrSeriesNotFound) {
		t.Errorf("a refused bootstrap was stored: %v", err)
	}
	request := catalogueBootstrapRequest("root", now)
	receipt := series.SeriesCatalogueBootstrapReceipt{Provenance: request.Provenance, Authority: request.AuthorityReservation}
	invalid := &series.Series{SpaceID: "space", Version: 1, Commands: map[series.CommandID]series.CommandReceipt{"command": {}}}
	if series.ValidSeriesCatalogueBootstrapCandidateAt(invalid, receipt, now) {
		t.Error("a genesis candidate without a slug is valid")
	}
}

func TestReferenceBootstrapperConfiguration(t *testing.T) {
	t.Parallel()
	fixture := newBootstrapFixture()
	ledger := seriesmemory.NewReferenceBootstrapLedger()
	bootstrapper, err := series.NewReferenceBootstrapper(ledger, fixture, fixture, fixture, fixture, fixture, fixture)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture reserves authority in 2026, which the wall clock has passed.
	if err := bootstrapper.Bootstrap(context.Background(), bootstrapConfig("command")); !errors.Is(err, series.ErrReferenceBootstrapAuthority) {
		t.Errorf("bootstrap on the wall clock = %v", err)
	}
	if _, err := series.NewReferenceBootstrapper(nil, fixture, fixture, fixture, fixture, fixture, fixture); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Errorf("bootstrapper without a ledger = %v", err)
	}
	for name, change := range map[string]func(*series.ReferenceBootstrapConfig){
		"invalid competition": func(c *series.ReferenceBootstrapConfig) { c.Competition.Input.Name = "" },
		"unencodable competition": func(c *series.ReferenceBootstrapConfig) {
			c.Competition.Input.CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		},
	} {
		config := bootstrapConfig("refused")
		change(&config)
		if err := newBootstrapper(t, fixture).Bootstrap(context.Background(), config); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if fixture.createdCount() != 0 {
		t.Error("a refused bootstrap created a resource")
	}
	if _, err := series.NewServiceCatalogueBootstrapPort(nil); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Errorf("catalogue port without a service = %v", err)
	}
	if _, err := series.NewServiceTargetCompetitionBootstrapPort(nil, nil); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Errorf("competition port without a service = %v", err)
	}
}

// competitionHost answers the ports a protected creation asks.
type competitionHost struct {
	competios.EnrollmentAuthorizer
	competios.AdjudicationAuthorizer
	competios.SchedulingPort
	now time.Time
}

type anyRuleset struct{ competios.RulesetValidator }

func (anyRuleset) ValidateCompetition(context.Context, competios.RulesetRef) error { return nil }

type idleProvider struct{ competios.ExecutionProvider }

func (idleProvider) ProviderID() contract4competios.ProviderID { return "provider" }
func (idleProvider) AdapterID() contract4competios.AdapterID   { return "adapter" }
func (idleProvider) GameID() string                            { return "game" }

func targetCompetitionPort(t *testing.T, editions series.EditionTargetCompetitionRepository, now time.Time) *series.ServiceTargetCompetitionBootstrapPort {
	t.Helper()
	host := competitionHost{now: now}
	base, err := competios.NewService(memoryrepo.New(), host, nil, host, anyRuleset{}, host, idleProvider{})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := competios.NewCompetitionCreationService(base, host, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	port, err := series.NewServiceTargetCompetitionBootstrapPort(creation, editions)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func (h competitionHost) ReserveCompetitionCreation(_ context.Context, _ contract4competios.CallerContext, request competios.CompetitionCreationAuthorityRequest) (competios.ReservedCompetitionOrganiserIdentity, error) {
	_, _, receipt := editionTargetCreation("target-root", request.CompetitionID, h.now)
	receipt.Authority.CommandID = request.CommandID
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: competios.CompetitionOrganiserIdentity{UserID: receipt.Authority.SubjectUserID, SpaceID: request.OwnerSpaceID, Role: receipt.Authority.ActorRole, EvidenceID: receipt.Authority.EvidenceID},
		Reservation:                  receipt.Authority,
	}, nil
}

func TestTargetCompetitionPortBindsTheEdition(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), seriestest.Now
	clock := func() time.Time { return now }
	editions := seriesmemory.NewEditionRepository(clock)
	service, err := series.NewEditionService(editions, clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.EnsureEdition(ctx, editionRequest("edition-root", now)); err != nil {
		t.Fatal(err)
	}
	port := targetCompetitionPort(t, editions, now)
	request := editionTargetRequest("target-root", "competition", now)
	request.Spec.Input = bootstrapConfig("unused").Competition.Input
	request.Spec.Input.ID = "competition"
	for range 2 { // the second call is a null action
		if err := port.EnsureTargetCompetition(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	reference, err := service.GetCompetitionSeriesReference(ctx, "competition")
	if err != nil || reference.SeriesSpaceID != "series-space" || reference.EditionID != "edition-2026" {
		t.Errorf("reference = %+v, %v", reference, err)
	}
	if summary, err := service.GetEditionBySlug(ctx, "series-space", "edition-2026"); err != nil || summary.Name != "Edition 2026" {
		t.Errorf("summary = %+v, %v", summary, err)
	}
	if page, err := service.ListEditionSummaries(ctx, "series-space", "", 1); err != nil || len(page.Editions) != 1 || page.Editions[0].Slug != "edition-2026" {
		t.Errorf("page = %+v, %v", page, err)
	}
	request.Spec.Input.Name = "Other"
	if err := port.EnsureTargetCompetition(ctx, request); err == nil {
		t.Error("another competition took the edition's target")
	}

	edition, err := service.GetEdition(ctx, "series-space", "edition-2026")
	if err != nil {
		t.Fatal(err)
	}
	edition.Target.Authority.EvidenceID = ""
	if err := series.ValidatePersistedEdition(edition); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("target without evidence = %v", err)
	}
	if summary, err := series.EditionSummaryFromEdition(edition); summary != (series.EditionSummary{}) || !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("summary of a malformed edition = %+v, %v", summary, err)
	}
	invalid := editionRequest("edition-root", now)
	invalid.Spec.Slug = "Not A Slug"
	if err := service.EnsureEdition(ctx, invalid); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("edition without a slug = %v", err)
	}
	if projection, err := service.ProjectCompetition(ctx, nil); projection.Competition != nil || err == nil {
		t.Errorf("projection of no competition = %+v, %v", projection, err)
	}
	outage := errors.New("outage")
	broken, err := series.NewEditionService(brokenReferences{EditionRepository: editions, err: outage}, clock)
	if err != nil {
		t.Fatal(err)
	}
	_, competition, _ := editionTargetCreation("target-root", "competition", now)
	if projection, err := broken.ProjectCompetition(ctx, competition); projection.Competition != nil || !errors.Is(err, outage) {
		t.Errorf("projection during an outage = %+v, %v", projection, err)
	}
}

type brokenReferences struct {
	series.EditionRepository
	err error
}

func (r brokenReferences) GetCompetitionSeriesReference(context.Context, competios.CompetitionID) (series.CompetitionSeriesReference, error) {
	return series.CompetitionSeriesReference{}, r.err
}
