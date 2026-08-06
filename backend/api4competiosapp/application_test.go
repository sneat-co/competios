package api4competiosapp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

type editions struct{ ids map[string]series.EditionID }

func (e editions) ResolveEditionSlug(_ context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	value, ok := e.ids[string(spaceID)+":"+slug]
	if !ok {
		return "", series.ErrSeriesNotFound
	}
	return value, nil
}
func (e editions) EditionSlug(_ context.Context, spaceID series.SpaceID, id series.EditionID) (string, error) {
	for key, value := range e.ids {
		if value == id && strings.HasPrefix(key, string(spaceID)+":") {
			return strings.TrimPrefix(key, string(spaceID)+":"), nil
		}
	}
	return "", series.ErrSeriesNotFound
}

type presentation struct{}

func (presentation) SeriesPresentation(context.Context, string) (api4competiosapp.SeriesPresentation, error) {
	return api4competiosapp.SeriesPresentation{
		Description:    "A public series",
		Rules:          []string{"Play fairly"},
		CurrentEdition: &api4competiosapp.EditionPresentation{EditionSummary: api4competiosapp.EditionSummary{Slug: "season-1", CompetitionSlug: "cup", Title: "Season 1", Revision: "edition-v1", Status: "enrolling", Dates: api4competiosapp.Dates{NotAnnounced: true}, Capacity: api4competiosapp.Capacity{Minimum: 2, Target: 8, Maximum: 16}}},
		Actions: []api4competiosapp.Action{
			{Label: "Privacy notice", Target: api4competiosapp.NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "community-cup", DocumentVersion: "application-privacy-v1"}},
			{Label: "Invalid document", Target: api4competiosapp.NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "community-cup", DocumentVersion: "not/a/version"}},
		},
	}, nil
}
func (presentation) EditionPresentation(_ context.Context, _ series.SpaceID, _ series.EditionID, slug string) (api4competiosapp.EditionPresentation, error) {
	return api4competiosapp.EditionPresentation{EditionSummary: api4competiosapp.EditionSummary{Slug: slug, CompetitionSlug: "cup", Title: "Season 1", Revision: "edition-v1", Status: "enrolling", Dates: api4competiosapp.Dates{NotAnnounced: true}, Capacity: api4competiosapp.Capacity{Minimum: 2, Target: 8, Maximum: 16}}}, nil
}
func (presentation) CompetitionPresentation(_ context.Context, slug string) (api4competiosapp.CompetitionPresentation, error) {
	if slug == "missing" {
		return api4competiosapp.CompetitionPresentation{}, series.ErrSeriesNotFound
	}
	return api4competiosapp.CompetitionPresentation{Slug: slug, Title: "Cup", Revision: "competition-v1", Status: "enrolling", Dates: api4competiosapp.Dates{NotAnnounced: true}}, nil
}
func (presentation) CompetitionAlias(_ context.Context, slug string) (string, error) {
	if slug == "old-cup" {
		return "cup", nil
	}
	return "", series.ErrSeriesNotFound
}

type bearer struct{}

func (bearer) VerifyBearer(_ context.Context, token string) (api4competios.Principal, error) {
	if token == "" {
		return api4competios.Principal{}, errors.New("missing")
	}
	return api4competios.Principal{Subject: token}, nil
}

type client struct{}

func (client) ResolveClientKey(context.Context) (api4competios.TrustedClient, error) {
	return api4competios.TrustedClient{ID: "test-client"}, nil
}

type limiter struct{}

func (limiter) Allow(context.Context, api4competios.RateLimitRequest) error { return nil }

type appCheck struct{}

func (appCheck) VerifyAppCheck(context.Context, string) error { return nil }

type fixture struct {
	app        *api4competiosapp.Application
	handler    http.Handler
	service    *series.Service
	repository *seriesmemory.Repository
	authority  *seriestest.Authority
}

func newFixture(t *testing.T) fixture {
	return newFixtureWithOperations(t, nil)
}

func newFixtureWithOperations(t *testing.T, operations api4competiosapp.OrganiserOperations) fixture {
	t.Helper()
	repository := seriesmemory.NewRepository()
	authority := &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}
	service, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, authority, &seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}}, &seriestest.Editions{Capacity: 2, TermsVersions: map[series.EditionID]string{"edition-1": "terms-v1", "edition-2": "terms-v2"}}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Create(context.Background(), series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	app, err := api4competiosapp.New(api4competiosapp.Config{Service: service, Editions: editions{ids: map[string]series.EditionID{"space:season-1": "edition-1", "space:season-2": "edition-2"}}, Public: presentation{}, Operations: operations, Now: func() time.Time { return seriestest.Now }, CursorKey: []byte("test-only-cursor-key")})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{app: app, handler: api4competios.Handler(api4competios.Config{Application: app, BearerVerifier: bearer{}, ClientKeyResolver: client{}, RateLimiter: limiter{}}), service: service, repository: repository, authority: authority}
}

type operationsPort struct {
	workspace api4competios.OrganiserOperationsWorkspaceDTO
	context   api4competiosapp.OrganiserOperationContext
}

func (p *operationsPort) ReadOrganiserOperations(_ context.Context, operationContext api4competiosapp.OrganiserOperationContext) (api4competios.OrganiserOperationsWorkspaceDTO, error) {
	p.context = operationContext
	return p.workspace, nil
}
func (*operationsPort) ExecuteOrganiserOperation(context.Context, api4competiosapp.OrganiserOperationContext, api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error) {
	return api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: "lock-bracket"}, nil
}

func TestProductionHandlerRejectsApplicationWithoutOrganiserOperationsAdapter(t *testing.T) {
	f := newFixture(t)
	if _, err := api4competios.ProductionHandler(api4competios.Config{Application: f.app, BearerVerifier: bearer{}, AppCheckMode: api4competios.AppCheckRequired, AppCheckVerifier: appCheck{}, ClientKeyResolver: client{}, RateLimiter: limiter{}}); err == nil {
		t.Fatal("production handler accepted an application without the organiser operations adapter")
	}
}

func TestOrganiserOperationsWorkspaceUsesResolvedRouteAndRejectsUnsafeLabels(t *testing.T) {
	port := &operationsPort{workspace: api4competios.OrganiserOperationsWorkspaceDTO{CompetitionVersion: 7, Options: []api4competios.OrganiserOperationOptionDTO{{Action: "lock-bracket", Label: "Lock bye-capable bracket", SelectionHandle: "ops1.abcdefghijklmnop"}}}}
	f := newFixtureWithOperations(t, port)
	workspace, err := f.app.OrganiserOperationsWorkspace(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1")
	if err != nil || workspace.CompetitionVersion != 7 || port.context.ActorSubject != "organiser" || port.context.SeriesSpace != "space" || port.context.EditionID != "edition-1" {
		t.Fatalf("workspace=%+v context=%+v err=%v", workspace, port.context, err)
	}
	port.workspace.Options[0].Label = "Authority Evidence ID: secret"
	if _, err := f.app.OrganiserOperationsWorkspace(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("unsafe label error=%v", err)
	}
}

func (f fixture) request(t *testing.T, method, path, token, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

const applicationJSON = `{"editionSlug":"season-1","displayName":"Creator One","platform":"YouTube","channelURL":"https://EXAMPLE.test/channel?b=2&a=1","coarseRegion":"IE","category":"Chess","contact":"creator@example.test","motivation":"I will host a qualifier.","qualifierPlan":"A transparent public bracket.","listingConsent":true,"metricsConsent":false,"applicationNoticeAccepted":true,"applicationNoticeVersion":"application-privacy-v1","initialMetrics":[{"type":"subscribers","exactValue":1200},{"type":"monthly-views","exactValue":4500}]}`

func TestHandlerSubmitReplayConflictAndNoPrematureTerms(t *testing.T) {
	f := newFixture(t)
	first := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON)
	if first.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d: %s", first.Code, first.Body.String())
	}
	replay := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON)
	if replay.Code != http.StatusAccepted || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d, %q", replay.Code, replay.Header().Get("Idempotency-Replayed"))
	}
	conflict := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", strings.Replace(applicationJSON, "Creator One", "Other", 1))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflicting idempotency key = %d: %s", conflict.Code, conflict.Body.String())
	}
	stored, err := f.repository.Get(context.Background(), "space")
	if err != nil {
		t.Fatal(err)
	}
	application := stored.Applications["creator-1"]
	if !application.ApplicationNoticeAccepted || application.ApplicationNoticeVersion != "application-privacy-v1" || application.Commitments["edition-1"].TermsVersion != "" {
		t.Fatalf("application notice/terms = %+v", application)
	}
	if application.Profile.Primary.Platform != "youtube" || application.Profile.Primary.URL != "https://example.test/channel?a=1&b=2" || application.Profile.Primary.ID != "ch_c90aaf09638b335b3748e55982cade88d86b5e2c18eeb972206a75a60c813424" {
		t.Fatalf("channel was not canonically derived: %+v", application.Profile.Primary)
	}
	if len(application.Observations) != 2 || application.Observations[0].ChannelID != application.Profile.Primary.ID || application.Observations[0].Platform != application.Profile.Primary.Platform || application.Observations[0].Source != series.MetricSourceCreatorReported || application.Observations[0].VerificationStatus != series.VerificationUnverified || application.Observations[0].ReportedAt != seriestest.Now || application.Observations[0].Provenance.RecordedBy != "creator-1" {
		t.Fatalf("initial metric observation was not derived from trusted context: %+v", application.Observations)
	}
	badEdition := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-2", "submit-0002", strings.Replace(applicationJSON, "season-1", "foreign-season", 1))
	if badEdition.Code != http.StatusNotFound {
		t.Fatalf("foreign edition = %d", badEdition.Code)
	}
}

func TestPublicVersionedCreatorDocumentsResolveWithoutPrivateData(t *testing.T) {
	f := newFixture(t)
	notice := f.request(t, http.MethodGet, "/v1/public/series/community-cup/application-privacy-notices/application-privacy-v1", "", "", "")
	if notice.Code != http.StatusOK || !strings.Contains(notice.Body.String(), `"version":"application-privacy-v1"`) || strings.Contains(notice.Body.String(), "creator@example.test") {
		t.Fatalf("application privacy notice = %d: %s", notice.Code, notice.Body.String())
	}
	terms := f.request(t, http.MethodGet, "/v1/public/series/community-cup/editions/season-1/participation-requirements/terms-v1", "", "", "")
	if terms.Code != http.StatusOK || !strings.Contains(terms.Body.String(), `"version":"terms-v1"`) || strings.Contains(terms.Body.String(), "space") {
		t.Fatalf("participation requirements = %d: %s", terms.Code, terms.Body.String())
	}
	unknown := f.request(t, http.MethodGet, "/v1/public/series/community-cup/application-privacy-notices/application-privacy-v2", "", "", "")
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown immutable notice = %d", unknown.Code)
	}
}

func TestHandlerApplicantIsolationQueueAndLifecycle(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-2", "submit-0002", strings.Replace(applicationJSON, "Creator One", "Creator Two", 1)).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	other := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-3", "", "")
	if other.Code != http.StatusNotFound {
		t.Fatalf("other applicant status = %d", other.Code)
	}
	me := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-1", "", "")
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"submittedEditionSlug":"season-1"`) || !strings.Contains(me.Body.String(), `"commitment":{"editionSlug":"season-1","state":"none"}`) || strings.Contains(me.Body.String(), "creator@example.test") {
		t.Fatalf("my application = %d: %s", me.Code, me.Body.String())
	}
	f.authority.Denied["former-reviewer"] = map[series.Capability]error{series.CapabilityReview: series.ErrUnauthorized}
	denied := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications?limit=1", "former-reviewer", "", "")
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("queue authorization = %d", denied.Code)
	}
	queue := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications?limit=1", "organiser", "", "")
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), "creator@example.test") || !strings.Contains(queue.Body.String(), `"submittedEditionSlug":"season-1"`) {
		t.Fatalf("review queue = %d: %s", queue.Code, queue.Body.String())
	}
	var page api4competios.CreatorApplicationQueueDTO
	if err := json.Unmarshal(queue.Body.Bytes(), &page); err != nil || page.NextCursor == "" || strings.Contains(page.NextCursor, "creator-1") {
		t.Fatalf("opaque first page = %+v, %v", page, err)
	}
	second := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications?limit=1&cursor="+page.NextCursor, "organiser", "", "")
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "Creator Two") {
		t.Fatalf("second page = %d: %s", second.Code, second.Body.String())
	}
	// The domain enforces transition and role preconditions through the same
	// handler actions used by the web app.
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-1/invite", "organiser", "invite-0001", `{"expectedVersion":3,"termsVersion":"terms-v1"}`).Code; status != http.StatusConflict {
		t.Fatalf("premature invite = %d", status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/review", "organiser", "review-0001", `{"expectedVersion":3,"state":"under-review","reviewerNotes":"Format checked"}`).Code; status != http.StatusOK {
		t.Fatalf("under review = %d", status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/review", "organiser", "review-0002", `{"expectedVersion":4,"state":"approved"}`).Code; status != http.StatusOK {
		t.Fatalf("approve = %d", status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-1/invite", "organiser", "invite-0002", `{"expectedVersion":5,"termsVersion":"terms-v1"}`).Code; status != http.StatusOK {
		t.Fatalf("invite = %d", status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-1/accept", "creator-1", "accept-0001", `{"expectedVersion":6}`).Code; status != http.StatusOK {
		t.Fatalf("accept = %d", status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-1/confirm", "creator-1", "confirm-0001", `{"expectedVersion":7}`).Code; status != http.StatusOK {
		t.Fatalf("confirm = %d", status)
	}
	status := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-1", "", "")
	if !strings.Contains(status.Body.String(), `"commitment":{"editionSlug":"season-1","state":"confirmed","termsVersion":"terms-v1","termsDocumentTarget":{"kind":"edition-participation-requirements","seriesSlug":"community-cup","editionSlug":"season-1","documentVersion":"terms-v1"}}`) || strings.Contains(status.Body.String(), "Format checked") {
		t.Fatalf("confirmed applicant status = %s", status.Body.String())
	}
}

func TestSelectedEditionCommitmentAndReviewerOnlyPrivateFields(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/review", "organiser", "review-0001", `{"expectedVersion":2,"state":"under-review","reviewerNotes":"Ready for the organiser"}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/review", "organiser", "review-0002", `{"expectedVersion":3,"state":"approved"}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-2/invite", "organiser", "invite-0001", `{"expectedVersion":4,"termsVersion":"terms-v2"}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-2/accept", "creator-1", "accept-0001", `{"expectedVersion":5}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/commitments/season-2/confirm", "creator-1", "confirm-0001", `{"expectedVersion":6}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}

	defaultView := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-1", "", "")
	if defaultView.Code != http.StatusOK || !strings.Contains(defaultView.Body.String(), `"submittedEditionSlug":"season-1"`) || !strings.Contains(defaultView.Body.String(), `"commitment":{"editionSlug":"season-1","state":"none"}`) || strings.Contains(defaultView.Body.String(), "Ready for the organiser") {
		t.Fatalf("default application view = %d: %s", defaultView.Code, defaultView.Body.String())
	}
	selectedView := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me?edition=season-2", "creator-1", "", "")
	if selectedView.Code != http.StatusOK || !strings.Contains(selectedView.Body.String(), `"submittedEditionSlug":"season-1"`) || !strings.Contains(selectedView.Body.String(), `"commitment":{"editionSlug":"season-2","state":"confirmed","termsVersion":"terms-v2","termsDocumentTarget":{"kind":"edition-participation-requirements","seriesSlug":"community-cup","editionSlug":"season-2","documentVersion":"terms-v2"}}`) || strings.Contains(selectedView.Body.String(), "Ready for the organiser") {
		t.Fatalf("selected application view = %d: %s", selectedView.Code, selectedView.Body.String())
	}
	queue := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications?edition=season-2", "organiser", "", "")
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), `"commitment":{"editionSlug":"season-2","state":"confirmed","termsVersion":"terms-v2","termsDocumentTarget":{"kind":"edition-participation-requirements","seriesSlug":"community-cup","editionSlug":"season-2","documentVersion":"terms-v2"}}`) || !strings.Contains(queue.Body.String(), `"reviewerNotes":"Ready for the organiser"`) {
		t.Fatalf("reviewer selected queue = %d: %s", queue.Code, queue.Body.String())
	}
}

func TestReviewerDeclineReasonStaysOutOfApplicantView(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/review", "organiser", "decline-0001", `{"expectedVersion":2,"state":"declined","reason":"No remaining places","reviewerNotes":"Follow up next edition"}`).Code; status != http.StatusOK {
		t.Fatal(status)
	}
	applicant := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-1", "", "")
	if applicant.Code != http.StatusOK || strings.Contains(applicant.Body.String(), "No remaining places") || strings.Contains(applicant.Body.String(), "Follow up next edition") {
		t.Fatalf("applicant private leakage = %d: %s", applicant.Code, applicant.Body.String())
	}
	queue := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications", "organiser", "", "")
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), `"declineReason":"No remaining places"`) || !strings.Contains(queue.Body.String(), `"reviewerNotes":"Follow up next edition"`) {
		t.Fatalf("reviewer decline fields = %d: %s", queue.Code, queue.Body.String())
	}
}

func TestPublicProjectionIsRedactedAndHidden(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	public := f.request(t, http.MethodGet, "/v1/public/series/community-cup", "", "", "")
	if public.Code != http.StatusOK || strings.Contains(public.Body.String(), "creator@example.test") || strings.Contains(public.Body.String(), `"spaceID"`) || strings.Contains(public.Body.String(), `"seriesSpaceID"`) {
		t.Fatalf("public response leaked: %s", public.Body.String())
	}
	if !strings.Contains(public.Body.String(), `"target":{"kind":"application-privacy-notice","seriesSlug":"community-cup","documentVersion":"application-privacy-v1"}`) || strings.Contains(public.Body.String(), "Invalid document") {
		t.Fatalf("versioned document action was not mapped safely: %s", public.Body.String())
	}
	if _, err := f.service.HidePublicListing(context.Background(), series.CallerContext{SubjectID: "organiser"}, "space", series.Command{CommandID: "hide-0001", ExpectedVersion: 2, CreatorID: "creator-1"}, true); err != nil {
		t.Fatal(err)
	}
	public = f.request(t, http.MethodGet, "/v1/public/series/community-cup", "", "", "")
	if strings.Contains(public.Body.String(), "Creator One") {
		t.Fatalf("hidden creator in public projection: %s", public.Body.String())
	}
}

func TestCreatorSelfServiceProfileConsentsMetricsAndModeration(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	profile := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/me/profile", "creator-1", "profile-0001", `{"expectedVersion":2,"displayName":"Creator Renamed","platform":"Twitch","channelURL":"https://TWITCH.example/creator?b=2&a=1","coarseRegion":"GB","category":"Strategy"}`)
	if profile.Code != http.StatusOK {
		t.Fatalf("profile update = %d: %s", profile.Code, profile.Body.String())
	}
	metric := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/me/metrics", "creator-1", "metric-0001", `{"expectedVersion":3,"type":"followers","exactValue":81}`)
	if metric.Code != http.StatusOK {
		t.Fatalf("metric report = %d: %s", metric.Code, metric.Body.String())
	}
	consents := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/me/consents", "creator-1", "consents-0001", `{"expectedVersion":4,"listingConsent":false,"metricsConsent":true}`)
	if consents.Code != http.StatusOK {
		t.Fatalf("consent update = %d: %s", consents.Code, consents.Body.String())
	}
	me := f.request(t, http.MethodGet, "/v1/series/community-cup/creator-applications/me", "creator-1", "", "")
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"displayName":"Creator Renamed"`) || !strings.Contains(me.Body.String(), `"platform":"twitch"`) || !strings.Contains(me.Body.String(), `"url":"https://twitch.example/creator?a=1\u0026b=2"`) || !strings.Contains(me.Body.String(), `"listingConsent":false`) || !strings.Contains(me.Body.String(), `"metricsConsent":true`) || strings.Contains(me.Body.String(), "creator@example.test") || strings.Contains(me.Body.String(), "recordedBy") {
		t.Fatalf("self-service view = %d: %s", me.Code, me.Body.String())
	}
	stored, err := f.repository.Get(context.Background(), "space")
	if err != nil {
		t.Fatal(err)
	}
	application := stored.Applications["creator-1"]
	if application.Profile.Primary.Platform != "twitch" || application.Profile.Primary.URL != "https://twitch.example/creator?a=1&b=2" || len(application.Observations) != 3 {
		t.Fatalf("stored self-service values = %+v", application)
	}
	last := application.Observations[len(application.Observations)-1]
	if last.Type != series.MetricFollowers || last.ExactValue != 81 || last.ChannelID != application.Profile.Primary.ID || last.Platform != application.Profile.Primary.Platform || last.Source != series.MetricSourceCreatorReported || last.VerificationStatus != series.VerificationUnverified || last.ReportedAt != seriestest.Now || last.Provenance.RecordedBy != "creator-1" {
		t.Fatalf("metric was not derived from trusted context: %+v", last)
	}

	f.authority.Denied["reviewer"] = map[series.Capability]error{series.CapabilityModerate: series.ErrUnauthorized}
	denied := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/public-listing", "reviewer", "hide-0001", `{"expectedVersion":5,"hidden":true}`)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("moderation denial = %d: %s", denied.Code, denied.Body.String())
	}
	hide := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/public-listing", "organiser", "hide-0002", `{"expectedVersion":5,"hidden":true}`)
	if hide.Code != http.StatusOK {
		t.Fatalf("moderation = %d: %s", hide.Code, hide.Body.String())
	}
	conflictingReplay := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/creator-1/public-listing", "organiser", "hide-0002", `{"expectedVersion":5,"hidden":false}`)
	if conflictingReplay.Code != http.StatusConflict {
		t.Fatalf("visibility replay conflict = %d: %s", conflictingReplay.Code, conflictingReplay.Body.String())
	}
	public := f.request(t, http.MethodGet, "/v1/public/series/community-cup", "", "", "")
	if public.Code != http.StatusOK || strings.Contains(public.Body.String(), "Creator Renamed") || strings.Contains(public.Body.String(), "creator@example.test") {
		t.Fatalf("hidden public projection = %d: %s", public.Code, public.Body.String())
	}
}

func TestWithdrawIsVersionedAndIdempotent(t *testing.T) {
	f := newFixture(t)
	if status := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications", "creator-1", "submit-0001", applicationJSON).Code; status != http.StatusAccepted {
		t.Fatal(status)
	}
	first := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/me/withdraw", "creator-1", "withdraw-0001", `{"expectedVersion":2,"reason":"Schedule changed"}`)
	if first.Code != http.StatusOK {
		t.Fatalf("withdraw = %d: %s", first.Code, first.Body.String())
	}
	replay := f.request(t, http.MethodPost, "/v1/series/community-cup/creator-applications/me/withdraw", "creator-1", "withdraw-0001", `{"expectedVersion":2,"reason":"Schedule changed"}`)
	if replay.Code != http.StatusOK || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("withdraw replay = %d", replay.Code)
	}
}
