package api4competios

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeApplication struct {
	enrolled     []EnrollOrganiserEntryCommand
	calls        []string
	publicErr    error
	protectedErr error
	submit       SubmitCreatorApplicationCommand
	queuePage    ReviewerQueuePageRequest
	withdraw     WithdrawCreatorApplicationCommand
	profile      CreatorProfileCommand
	consents     CreatorConsentsCommand
	metric       CreatorMetricCommand
	review       ReviewCreatorApplicationCommand
	moderate     ModeratePublicListingCommand
	commitment   CommitmentCommand
	operation    OrganiserOperationCommand
	myEdition    string
}

func (f *fakeApplication) PublicCatalogue(context.Context) (PublicCatalogueDTO, error) {
	f.calls = append(f.calls, "catalogue")
	return PublicCatalogueDTO{Revision: "catalogue-1", Series: []PublicSeriesSummaryDTO{}, Competitions: []PublicCompetitionDTO{}}, f.publicErr
}
func (f *fakeApplication) PublicSeries(_ context.Context, slug string) (PublicSeriesDTO, error) {
	f.calls = append(f.calls, "series:"+slug)
	return PublicSeriesDTO{Slug: slug, Title: "Series", Revision: "series-7", Description: "Public", Momentum: PublicMomentumDTO{Receipt: PublicMomentumReceiptDTO{SourceRevision: "7", CountingRuleVersion: "v1"}}}, f.publicErr
}
func (f *fakeApplication) PublicEdition(_ context.Context, series, edition string) (PublicEditionDTO, error) {
	f.calls = append(f.calls, "edition:"+series+":"+edition)
	return PublicEditionDTO{Slug: edition, CompetitionSlug: "competition", Title: "Edition", Revision: "edition-1", Status: "enrolling", Dates: PublicDatesDTO{NotAnnounced: true}, Capacity: PublicCapacityDTO{}}, f.publicErr
}
func (f *fakeApplication) PublicCompetition(_ context.Context, slug string) (PublicCompetitionDTO, error) {
	f.calls = append(f.calls, "competition:"+slug)
	return PublicCompetitionDTO{Slug: slug, Title: "Competition", Revision: "competition-1", Status: "enrolling", Dates: PublicDatesDTO{NotAnnounced: true}, Capacity: PublicCapacityDTO{}}, f.publicErr
}
func (f *fakeApplication) PublicCompetitionAlias(_ context.Context, alias string) (CompetitionAliasDTO, error) {
	f.calls = append(f.calls, "alias:"+alias)
	return CompetitionAliasDTO{CanonicalSlug: "canonical"}, f.publicErr
}
func (f *fakeApplication) ApplicationPrivacyNotice(_ context.Context, series, version string) (PublicDocumentDTO, error) {
	f.calls = append(f.calls, "notice:"+series+":"+version)
	return PublicDocumentDTO{Version: version, Title: "Application privacy notice", Blocks: []string{"Public profile and consented metrics may be public."}}, f.publicErr
}
func (f *fakeApplication) CurrentApplicationPrivacyNotice(_ context.Context, series string) (PublicDocumentDTO, error) {
	f.calls = append(f.calls, "notice-current:"+series)
	return PublicDocumentDTO{Version: "application-privacy-v1", Title: "Application privacy notice", Blocks: []string{"Public profile and consented metrics may be public."}}, f.publicErr
}
func (f *fakeApplication) ParticipationRequirements(_ context.Context, series, edition, version string) (PublicDocumentDTO, error) {
	f.calls = append(f.calls, "terms:"+series+":"+edition+":"+version)
	return PublicDocumentDTO{Version: version, Title: "Edition participation requirements", Blocks: []string{"Read before accepting."}}, f.publicErr
}
func (f *fakeApplication) SubmitCreatorApplication(_ context.Context, _ Principal, _ string, command SubmitCreatorApplicationCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "submit")
	f.submit = command
	return MutationDTO{SeriesVersion: 2, CreatorID: "creator-1", ApplicationState: "submitted", Replayed: true}, f.protectedErr
}
func (f *fakeApplication) MyCreatorApplication(_ context.Context, _ Principal, _ string, editionSlug string) (CreatorApplicationDTO, error) {
	f.calls = append(f.calls, "me")
	f.myEdition = editionSlug
	return CreatorApplicationDTO{CreatorID: "creator-1", State: "submitted", SeriesVersion: 2}, f.protectedErr
}
func (f *fakeApplication) WithdrawCreatorApplication(_ context.Context, _ Principal, _ string, command WithdrawCreatorApplicationCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "withdraw")
	f.withdraw = command
	return MutationDTO{ApplicationState: "withdrawn"}, f.protectedErr
}
func (f *fakeApplication) UpdateCreatorProfile(_ context.Context, _ Principal, _ string, command CreatorProfileCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "profile")
	f.profile = command
	return MutationDTO{SeriesVersion: command.ExpectedVersion + 1}, f.protectedErr
}
func (f *fakeApplication) UpdateCreatorConsents(_ context.Context, _ Principal, _ string, command CreatorConsentsCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "consents")
	f.consents = command
	return MutationDTO{SeriesVersion: command.ExpectedVersion + 1}, f.protectedErr
}
func (f *fakeApplication) ReportCreatorMetric(_ context.Context, _ Principal, _ string, command CreatorMetricCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "metric")
	f.metric = command
	return MutationDTO{SeriesVersion: command.ExpectedVersion + 1}, f.protectedErr
}
func (f *fakeApplication) CreatorApplicationQueue(_ context.Context, _ Principal, _ string, page ReviewerQueuePageRequest) (CreatorApplicationQueueDTO, error) {
	f.calls = append(f.calls, "queue")
	f.queuePage = page
	return CreatorApplicationQueueDTO{Revision: "queue-1", Applications: []ReviewerApplicationDTO{}, NextCursor: "next_page"}, f.protectedErr
}
func (f *fakeApplication) ReviewCreatorApplication(_ context.Context, _ Principal, _ string, _ string, command ReviewCreatorApplicationCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "review")
	f.review = command
	return MutationDTO{}, f.protectedErr
}
func (f *fakeApplication) ModerateCreatorPublicListing(_ context.Context, _ Principal, _ string, _ string, command ModeratePublicListingCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "moderate-listing")
	f.moderate = command
	return MutationDTO{SeriesVersion: command.ExpectedVersion + 1}, f.protectedErr
}
func (f *fakeApplication) Commitment(_ context.Context, _ Principal, _ string, _ string, _ string, command CommitmentCommand) (MutationDTO, error) {
	f.calls = append(f.calls, "commitment:"+command.Action)
	f.commitment = command
	return MutationDTO{Replayed: command.Action == "accept"}, f.protectedErr
}
func (f *fakeApplication) OrganiserOperation(_ context.Context, _ Principal, _ string, _ string, command OrganiserOperationCommand) (OrganiserOperationDTO, error) {
	f.calls = append(f.calls, "organiser-operation:"+string(command.Action))
	f.operation = command
	return OrganiserOperationDTO{CompetitionVersion: command.ExpectedVersion + 1, Action: string(command.Action), Replayed: true}, f.protectedErr
}
func (f *fakeApplication) OrganiserOperationsWorkspace(_ context.Context, _ Principal, _ string, _ string) (OrganiserOperationsWorkspaceDTO, error) {
	f.calls = append(f.calls, "organiser-operations.workspace")
	return OrganiserOperationsWorkspaceDTO{CompetitionVersion: 8, Options: []OrganiserOperationOptionDTO{{Action: string(OrganiserOperationQualifyChampion), Label: "Assign verified Community Champion", SelectionHandle: "ops1.abcdefghijklmnop"}}}, f.protectedErr
}
func (f *fakeApplication) EnrollOrganiserEntry(_ context.Context, _ Principal, _ string, _ string, command EnrollOrganiserEntryCommand) (OfflineMutationDTO, error) {
	f.calls = append(f.calls, "offline.enroll:"+command.EntryID)
	f.enrolled = append(f.enrolled, command)
	return OfflineMutationDTO{CompetitionVersion: 5}, f.protectedErr
}
func (f *fakeApplication) RequestMatchSchedule(_ context.Context, _ Principal, _ string, _ string, command RequestMatchScheduleCommand) (OfflineMutationDTO, error) {
	f.calls = append(f.calls, "offline.request-schedule:"+command.ContestID)
	return OfflineMutationDTO{CompetitionVersion: 6}, f.protectedErr
}
func (f *fakeApplication) ConfirmMatchSchedule(_ context.Context, _ Principal, _ string, _ string, command ConfirmMatchScheduleCommand) (OfflineMutationDTO, error) {
	f.calls = append(f.calls, "offline.confirm-schedule:"+command.ContestID)
	return OfflineMutationDTO{CompetitionVersion: 7}, f.protectedErr
}
func (f *fakeApplication) RecordOrganiserResult(_ context.Context, _ Principal, _ string, _ string, command RecordOrganiserResultCommand) (OfflineMutationDTO, error) {
	f.calls = append(f.calls, "offline.result:"+command.ContestID)
	return OfflineMutationDTO{CompetitionVersion: 8}, f.protectedErr
}
func (f *fakeApplication) AdjudicateContest(_ context.Context, _ Principal, _ string, _ string, command AdjudicateContestCommand) (OfflineMutationDTO, error) {
	f.calls = append(f.calls, "offline.adjudicate:"+command.ContestID)
	return OfflineMutationDTO{CompetitionVersion: 9}, f.protectedErr
}

type productionReadyApplication struct{ *fakeApplication }

func (productionReadyApplication) OrganiserOperationsConfigured() bool { return true }

type fakeBearer struct {
	calls int
	err   error
}

func (f *fakeBearer) VerifyBearer(context.Context, string) (Principal, error) {
	f.calls++
	if f.err != nil {
		return Principal{}, f.err
	}
	return Principal{Subject: "creator-1"}, nil
}

type fakeAppCheck struct {
	calls int
	err   error
}

func (f *fakeAppCheck) VerifyAppCheck(context.Context, string) error { f.calls++; return f.err }

type fakeClientKey struct {
	calls int
	err   error
}

func (f *fakeClientKey) ResolveClientKey(context.Context) (TrustedClient, error) {
	f.calls++
	if f.err != nil {
		return TrustedClient{}, f.err
	}
	return TrustedClient{ID: "web-proxy"}, nil
}

type fakeLimiter struct {
	calls    int
	err      error
	requests []RateLimitRequest
}

func (f *fakeLimiter) Allow(_ context.Context, request RateLimitRequest) error {
	f.calls++
	f.requests = append(f.requests, request)
	return f.err
}

func fixture() (*fakeApplication, *fakeBearer, *fakeAppCheck, *fakeClientKey, *fakeLimiter, http.Handler) {
	app, bearer, appCheck, client, limiter := &fakeApplication{}, &fakeBearer{}, &fakeAppCheck{}, &fakeClientKey{}, &fakeLimiter{}
	return app, bearer, appCheck, client, limiter, Handler(Config{Application: app, BearerVerifier: bearer, AppCheckMode: AppCheckRequired, AppCheckVerifier: appCheck, ClientKeyResolver: client, RateLimiter: limiter})
}

func protectedRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer firebase-token")
	r.Header.Set("X-Firebase-AppCheck", "app-check")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func validSubmitJSON() string {
	return `{"editionSlug":"season-1","displayName":"Creator","platform":"YouTube","channelURL":"https://youtube.example/channel","contact":"creator@example.test","motivation":"I host community events.","qualifierPlan":"A fair qualifier.","listingConsent":true,"metricsConsent":false,"applicationNoticeAccepted":true,"applicationNoticeVersion":"application-privacy-v1","initialMetrics":[{"type":"subscribers","exactValue":1200},{"type":"monthly-views","exactValue":4500}]}`
}

func TestPublicRoutesAndWebDTOCompatibility(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	for _, path := range []string{"/v1/public/catalogue", "/v1/public/series/crcc", "/v1/public/series/crcc/editions/season-1", "/v1/public/series/crcc/application-privacy-notices/current", "/v1/public/series/crcc/application-privacy-notices/application-privacy-v1", "/v1/public/series/crcc/editions/season-1/participation-requirements/terms-v1", "/v1/public/competitions/open-cup", "/v1/public/competition-aliases/old-cup"} {
		t.Run(path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != publicCache {
				t.Fatalf("public cache headers = %v", w.Header())
			}
			if !strings.Contains(path, "competition-aliases") && w.Header().Get("ETag") == "" {
				t.Fatalf("revisioned public response lacks ETag: %v", w.Header())
			}
			var value map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
				t.Fatal(err)
			}
			if _, found := value["spaceID"]; found {
				t.Fatal("public DTO leaked spaceID")
			}
		})
	}
	if len(app.calls) != 8 {
		t.Fatalf("calls=%v", app.calls)
	}
}

func TestPublicETagHeadAndNotFoundRedaction(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/series/crcc", nil))
	tag := w.Header().Get("ETag")
	r := httptest.NewRequest(http.MethodGet, "/v1/public/series/crcc", nil)
	r.Header.Set("If-None-Match", tag)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("conditional response=%d %q", w.Code, w.Body.String())
	}
	app.publicErr = ErrForbidden
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/series/crcc", nil))
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "forbidden") {
		t.Fatalf("redaction=%d %s", w.Code, w.Body.String())
	}
}

func TestProtectedAuthenticationPrecedesApplicationLookupAndReplay(t *testing.T) {
	app, bearer, _, _, _, handler := fixture()
	bearer.err = errors.New("bad token")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", ""))
	if w.Code != http.StatusUnauthorized || len(app.calls) != 0 {
		t.Fatalf("status=%d calls=%v", w.Code, app.calls)
	}
	if strings.Contains(w.Body.String(), "bad token") {
		t.Fatalf("leaked verifier detail: %s", w.Body.String())
	}
}

func TestClientIdentityIgnoresSpoofedCallerHeader(t *testing.T) {
	app, _, _, client, _, handler := fixture()
	r := protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", "")
	r.Header.Set("X-Competios-Client-Key", "attacker-controlled")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || client.calls != 1 || len(app.calls) != 1 {
		t.Fatalf("status=%d client calls=%d app calls=%v", w.Code, client.calls, app.calls)
	}
}

func TestAppCheckModesAndRateLimit(t *testing.T) {
	_, _, check, _, _, handler := fixture()
	check.err = errors.New("bad app check")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("required app check=%d", w.Code)
	}
	app, bearer, optionalCheck, client, limiter, _ := fixture()
	optional := Handler(Config{Application: app, BearerVerifier: bearer, AppCheckMode: AppCheckOptional, AppCheckVerifier: optionalCheck, ClientKeyResolver: client, RateLimiter: limiter})
	r := protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", "")
	r.Header.Del("X-Firebase-AppCheck")
	w = httptest.NewRecorder()
	optional.ServeHTTP(w, r)
	if w.Code != http.StatusOK || optionalCheck.calls != 0 {
		t.Fatalf("optional status=%d checks=%d", w.Code, optionalCheck.calls)
	}
	limiter.err = ErrRateLimited
	w = httptest.NewRecorder()
	optional.ServeHTTP(w, r)
	if w.Code != http.StatusTooManyRequests || len(app.calls) != 1 {
		t.Fatalf("rate status=%d calls=%v", w.Code, app.calls)
	}
}

func TestProtectedSubmitValidationAndReplayMetadata(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications", validSubmitJSON())
	r.Header.Set("Idempotency-Key", "submit-key-123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted || app.submit.IdempotencyKey != "submit-key-123" || !app.submit.ApplicationNoticeAccepted || len(app.submit.InitialMetrics) != 2 || app.submit.InitialMetrics[0] != (InitialMetricInput{Type: "subscribers", ExactValue: 1200}) || app.submit.InitialMetrics[1] != (InitialMetricInput{Type: "monthly-views", ExactValue: 4500}) {
		t.Fatalf("status=%d command=%+v", w.Code, app.submit)
	}
	if w.Header().Get("Idempotency-Replayed") != "true" || w.Header().Get("Cache-Control") != privateCache {
		t.Fatalf("headers=%v", w.Header())
	}
	for _, body := range []string{
		strings.Replace(validSubmitJSON(), `"subscribers","exactValue":1200`, `"subscribers","exactValue":1200},{"type":"subscribers","exactValue":9`, 1),
		strings.Replace(validSubmitJSON(), `"subscribers"`, `"unknown"`, 1),
		strings.Replace(validSubmitJSON(), `"exactValue":1200`, `"exactValue":-1`, 1),
		strings.Replace(validSubmitJSON(), `"exactValue":1200`, `"exactValue":1.5`, 1),
		strings.Replace(validSubmitJSON(), `"exactValue":1200`, `"exactValue":9007199254740992`, 1),
		strings.Replace(validSubmitJSON(), `"exactValue":1200`, `"exactValue":9223372036854775808`, 1),
	} {
		badMetrics := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications", body)
		badMetrics.Header.Set("Idempotency-Key", "submit-key-124")
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, badMetrics)
		if w.Code != http.StatusBadRequest || len(app.calls) != 1 {
			t.Fatalf("invalid initial metrics status=%d calls=%v", w.Code, app.calls)
		}
	}
	bad := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications", `{"editionSlug":"season-1","unknown":true}`)
	bad.Header.Set("Idempotency-Key", "submit-key-123")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, bad)
	if w.Code != http.StatusBadRequest || len(app.calls) != 1 {
		t.Fatalf("unknown field=%d calls=%v", w.Code, app.calls)
	}
}

func TestCommitmentRoutesAreExplicitEditionScoped(t *testing.T) {
	app, _, _, _, limiter, handler := fixture()
	for _, action := range []string{"invite", "accept", "decline", "confirm", "revoke", "correct"} {
		body := `{"expectedVersion":2}`
		if action == "invite" {
			body = `{"expectedVersion":2,"termsVersion":"terms-1"}`
		}
		if action == "revoke" || action == "correct" {
			body = `{"expectedVersion":2,"reason":"corrected by organiser"}`
		}
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/creator-1/commitments/season-1/"+action, body)
		r.Header.Set("Idempotency-Key", "command-key-"+action)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", action, w.Code, w.Body.String())
		}
	}
	if got := strings.Join(app.calls, ","); !strings.Contains(got, "commitment:confirm") {
		t.Fatalf("calls=%s", got)
	}
	for _, request := range limiter.requests {
		if strings.Contains(request.Route, "crcc") || strings.Contains(request.Route, "creator-1") || strings.Contains(request.Route, "season-1") {
			t.Fatalf("rate-limit route leaked caller path data: %q", request.Route)
		}
	}
}

func TestRateLimitUsesClosedRouteTemplateAfterClassification(t *testing.T) {
	app, _, _, _, limiter, handler := fixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications/me", ""))
	if w.Code != http.StatusOK || len(limiter.requests) != 1 || limiter.requests[0].Route != "creator-applications.me" {
		t.Fatalf("status=%d limiter=%+v", w.Code, limiter.requests)
	}
	before := limiter.calls
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/private/attacker-controlled", ""))
	if w.Code != http.StatusNotFound || limiter.calls != before || len(app.calls) != 1 {
		t.Fatalf("invalid route status=%d limiter=%d app=%v", w.Code, limiter.calls, app.calls)
	}
}

func TestReviewerQueuePagingIsBoundedAndOpaque(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	r := protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications?cursor=opaque_page-2&limit=100&edition=season-2", "")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || app.queuePage.Cursor != "opaque_page-2" || app.queuePage.Limit != 100 || app.queuePage.EditionSlug != "season-2" || !strings.Contains(w.Body.String(), `"nextCursor":"next_page"`) {
		t.Fatalf("status=%d page=%+v body=%s", w.Code, app.queuePage, w.Body.String())
	}

	for _, query := range []string{"?limit=101", "?limit=01", "?limit=10&limit=20", "?cursor=", "?cursor=not%2Fopaque", "?edition=not_a_slug", "?unknown=1"} {
		before := len(app.calls)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/series/crcc/creator-applications"+query, ""))
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("query=%q status=%d calls=%v", query, w.Code, app.calls)
		}
	}

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/catalogue?limit=1", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("public query status=%d", w.Code)
	}
}

func TestMyApplicationAcceptsOnlyAnOptionalEditionSelector(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	for path, want := range map[string]string{
		"/v1/series/crcc/creator-applications/me":                  "",
		"/v1/series/crcc/creator-applications/me?edition=season-2": "season-2",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, protectedRequest(http.MethodGet, path, ""))
		if w.Code != http.StatusOK || app.myEdition != want {
			t.Fatalf("path=%q status=%d edition=%q", path, w.Code, app.myEdition)
		}
	}
	for _, path := range []string{
		"/v1/series/crcc/creator-applications/me?edition=not_a_slug",
		"/v1/series/crcc/creator-applications/me?edition=season-1&extra=1",
		"/v1/series/crcc/creator-applications/me?edition=season-1&edition=season-2",
	} {
		before := len(app.calls)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, protectedRequest(http.MethodGet, path, ""))
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("path=%q status=%d calls=%v", path, w.Code, app.calls)
		}
	}
}

func TestExpectedVersionSourcesMustBeCanonicalAndAgree(t *testing.T) {
	app, _, _, _, _, handler := fixture()
	request := func(body, ifMatch string) *httptest.ResponseRecorder {
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/creator-1/review", body)
		r.Header.Set("Idempotency-Key", "review-key-123")
		if ifMatch != "" {
			r.Header.Set("If-Match", ifMatch)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	if w := request(`{"expectedVersion":7,"state":"approved"}`, `"v7"`); w.Code != http.StatusOK || app.review.ExpectedVersion != 7 {
		t.Fatalf("agreement status=%d command=%+v", w.Code, app.review)
	}
	if w := request(`{"state":"approved"}`, `"v8"`); w.Code != http.StatusOK || app.review.ExpectedVersion != 8 {
		t.Fatalf("header-only status=%d command=%+v", w.Code, app.review)
	}
	for _, test := range []struct{ body, header string }{
		{`{"expectedVersion":7,"state":"approved"}`, `"v8"`},
		{`{"state":"approved"}`, `v8`},
		{`{"state":"approved"}`, `"v08"`},
		{`{"state":"approved"}`, `W/"v8"`},
		{`{"state":"approved"}`, `*`},
		{`{"state":"approved"}`, ""},
	} {
		before := len(app.calls)
		if w := request(test.body, test.header); w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("body=%s header=%q status=%d calls=%v", test.body, test.header, w.Code, app.calls)
		}
	}
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/creator-1/review", `{"state":"approved"}`)
	r.Header.Set("Idempotency-Key", "review-key-124")
	r.Header.Add("If-Match", `"v8"`)
	r.Header.Add("If-Match", `"v9"`)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate If-Match status=%d", w.Code)
	}
}

func TestCreatorSelfServiceRoutesAreBoundedAndDoNotAcceptDerivedFields(t *testing.T) {
	app, _, _, _, limiter, handler := fixture()
	tests := []struct {
		name, path, body, call string
	}{
		{"profile", "/v1/series/crcc/creator-applications/me/profile", `{"expectedVersion":7,"displayName":"Creator","platform":"YouTube","channelURL":"https://example.test/channel","coarseRegion":"IE","category":"Chess"}`, "profile"},
		{"consents", "/v1/series/crcc/creator-applications/me/consents", `{"expectedVersion":7,"listingConsent":true,"metricsConsent":false}`, "consents"},
		{"metric", "/v1/series/crcc/creator-applications/me/metrics", `{"expectedVersion":7,"type":"followers","exactValue":1200}`, "metric"},
		{"moderation", "/v1/series/crcc/creator-applications/creator-1/public-listing", `{"expectedVersion":7,"hidden":true}`, "moderate-listing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := protectedRequest(http.MethodPost, test.path, test.body)
			r.Header.Set("Idempotency-Key", "self-service-key-"+test.name)
			r.Header.Set("If-Match", `"v7"`)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK || app.calls[len(app.calls)-1] != test.call || w.Header().Get("Cache-Control") != privateCache {
				t.Fatalf("status=%d calls=%v headers=%v", w.Code, app.calls, w.Header())
			}
		})
	}
	if app.profile.ChannelURL != "https://example.test/channel" || !app.consents.ListingConsent || app.consents.MetricsConsent || app.metric.Type != "followers" || app.metric.ExactValue != 1200 || !app.moderate.Hidden {
		t.Fatalf("commands profile=%+v consents=%+v metric=%+v moderate=%+v", app.profile, app.consents, app.metric, app.moderate)
	}
	for _, request := range limiter.requests {
		if strings.Contains(request.Route, "creator-1") || strings.Contains(request.Route, "crcc") {
			t.Fatalf("rate route leaked subject data: %q", request.Route)
		}
	}
	for _, body := range []string{
		`{"expectedVersion":7,"type":"followers","exactValue":1200,"source":"platform-api"}`,
		`{"expectedVersion":7,"type":"followers","exactValue":1200,"recordedAt":"2026-01-01T00:00:00Z"}`,
		`{"expectedVersion":7,"type":"followers","exactValue":1200,"provenance":{"recordedBy":"attacker"}}`,
		`{"expectedVersion":7,"type":"followers","exactValue":9007199254740992}`,
	} {
		before := len(app.calls)
		r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/metrics", body)
		r.Header.Set("Idempotency-Key", "self-service-bad")
		r.Header.Set("If-Match", `"v7"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("body=%s status=%d calls=%v", body, w.Code, app.calls)
		}
	}
	for _, test := range []struct{ path, body string }{
		{"/v1/series/crcc/creator-applications/me/consents", `{"expectedVersion":7,"listingConsent":true}`},
		{"/v1/series/crcc/creator-applications/creator-1/public-listing", `{"expectedVersion":7}`},
	} {
		before := len(app.calls)
		r := protectedRequest(http.MethodPost, test.path, test.body)
		r.Header.Set("Idempotency-Key", "self-service-missing")
		r.Header.Set("If-Match", `"v7"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("path=%s status=%d calls=%v", test.path, w.Code, app.calls)
		}
	}
}

func TestCreatorSelfServiceRoutesFailClosedBeforeApplication(t *testing.T) {
	app, bearer, _, _, _, handler := fixture()
	bearer.err = errors.New("invalid token")
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications/me/metrics", `{"expectedVersion":7,"type":"followers","exactValue":1200}`)
	r.Header.Set("Idempotency-Key", "self-service-key")
	r.Header.Set("If-Match", `"v7"`)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || len(app.calls) != 0 {
		t.Fatalf("status=%d calls=%v", w.Code, app.calls)
	}
}

func TestOrganiserOperationsAreProtectedVersionedAndProvenanceFree(t *testing.T) {
	app, bearer, _, _, limiter, handler := fixture()
	path := "/v1/series/crcc/editions/season-1/organiser-operations/qualify-champion"
	body := `{"expectedVersion":7,"selectionHandle":"ops1.abcdefghijklmnop"}`
	r := protectedRequest(http.MethodPost, path, body)
	r.Header.Set("Idempotency-Key", "operations-key-123")
	r.Header.Set("If-Match", `"v7"`)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || app.operation.Action != OrganiserOperationQualifyChampion || app.operation.ExpectedVersion != 7 || app.operation.SelectionHandle != "ops1.abcdefghijklmnop" || w.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("status=%d command=%+v headers=%v", w.Code, app.operation, w.Header())
	}
	if got := limiter.requests[len(limiter.requests)-1].Route; got != "organiser-operations.qualify-champion" {
		t.Fatalf("rate route=%q", got)
	}
	for _, bad := range []string{
		`{"expectedVersion":7,"selectionHandle":"ops1.abcdefghijklmnop","authorityEvidenceID":"forged"}`,
		`{"expectedVersion":7,"selectionHandle":"ops1.abcdefghijklmnop","sourceResultID":"forged"}`,
		`{"expectedVersion":7,"creatorID":"creator-1","championUserID":"champion-1"}`,
		`{"expectedVersion":7,"selectionHandle":"creator-1"}`,
		`{"expectedVersion":7,"selectionHandle":"https://attacker.example/selection"}`,
	} {
		before := len(app.calls)
		r := protectedRequest(http.MethodPost, path, bad)
		r.Header.Set("Idempotency-Key", "operations-key-124")
		r.Header.Set("If-Match", `"v7"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("bad=%s status=%d calls=%v", bad, w.Code, app.calls)
		}
	}
	bearer.err = errors.New("invalid")
	r = protectedRequest(http.MethodPost, path, body)
	r.Header.Set("Idempotency-Key", "operations-key-125")
	r.Header.Set("If-Match", `"v7"`)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || app.operation.IdempotencyKey != "operations-key-123" {
		t.Fatalf("unauthorised status=%d operation=%+v", w.Code, app.operation)
	}
}

func TestOrganiserOperationsWorkspaceIsProtectedAndBounded(t *testing.T) {
	app, bearer, _, _, limiter, handler := fixture()
	path := "/v1/series/crcc/editions/season-1/organiser-operations"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, path, ""))
	if w.Code != http.StatusOK || app.calls[len(app.calls)-1] != "organiser-operations.workspace" || !strings.Contains(w.Body.String(), "ops1.abcdefghijklmnop") || w.Header().Get("Cache-Control") != privateCache {
		t.Fatalf("status=%d calls=%v response=%s headers=%v", w.Code, app.calls, w.Body.String(), w.Header())
	}
	if got := limiter.requests[len(limiter.requests)-1].Route; got != "organiser-operations.workspace" {
		t.Fatalf("rate route=%q", got)
	}
	bearer.err = errors.New("invalid")
	before := len(app.calls)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, path, ""))
	if w.Code != http.StatusUnauthorized || len(app.calls) != before {
		t.Fatalf("unauthorised status=%d calls=%v", w.Code, app.calls)
	}
}

func TestBoundsRoutingAndProductionConfiguration(t *testing.T) {
	app, bearer, check, client, limiter, handler := fixture()
	if _, err := ProductionHandler(Config{Application: app}); err == nil {
		t.Fatal("production accepted incomplete configuration")
	}
	if _, err := ProductionHandler(Config{Application: app, BearerVerifier: bearer, AppCheckMode: AppCheckRequired, AppCheckVerifier: check, ClientKeyResolver: client, RateLimiter: limiter}); err == nil {
		t.Fatal("production accepted an application without organiser-operation readiness")
	}
	ready := productionReadyApplication{app}
	if _, err := ProductionHandler(Config{Application: ready, BearerVerifier: bearer, AppCheckMode: AppCheckRequired, AppCheckVerifier: check, ClientKeyResolver: client, RateLimiter: limiter}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []AppCheckMode{AppCheckDisabled, AppCheckOptional} {
		if _, err := ProductionHandler(Config{Application: ready, BearerVerifier: bearer, AppCheckMode: mode, AppCheckVerifier: check, ClientAppCheckConfigured: true, ClientKeyResolver: client, RateLimiter: limiter}); err == nil {
			t.Fatalf("production accepted published App Check config with %q mode", mode)
		}
	}
	if _, err := ProductionHandler(Config{Application: ready, BearerVerifier: bearer, AppCheckMode: AppCheckRequired, AppCheckVerifier: check, ClientAppCheckConfigured: true, ClientKeyResolver: client, RateLimiter: limiter}); err != nil {
		t.Fatalf("required App Check with published client config: %v", err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/series/INVALID", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("slug status=%d", w.Code)
	}
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/creator-applications", strings.Repeat("x", maxBodyBytes+1))
	r.Header.Set("Idempotency-Key", "submit-key-123")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bounded body status=%d", w.Code)
	}
	if len(app.calls) != 0 {
		t.Fatalf("invalid input reached app: %v", app.calls)
	}
}

func TestOfflineOrganiserRoutesAreProtectedAndBounded(t *testing.T) {
	app, _, _, _, limiter, handler := fixture()
	contestID := "contest-abc1"

	// --- EnrollOrganiserEntry happy path ---
	enrollBody := `{"expectedVersion":0,"entryID":"entry-abc1","displayName":"Alice"}`
	r := protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/entries", enrollBody)
	r.Header.Set("Idempotency-Key", "offline-key-12345678")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatalf("enroll status=%d body=%s", w.Code, w.Body.String())
	}
	if got := limiter.requests[len(limiter.requests)-1].Route; got != "offline.enroll" {
		t.Fatalf("enroll rate route=%q", got)
	}
	r = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/entries", `{"entryID":"entry-abc2","displayName":"Bob","publicDisplayName":true}`)
	r.Header.Set("Idempotency-Key", "offline-key-12345679")
	handler.ServeHTTP(httptest.NewRecorder(), r)
	if len(app.enrolled) != 2 || app.enrolled[0].PublicDisplayName || !app.enrolled[1].PublicDisplayName {
		t.Fatalf("a name is public only if the request says so: %+v", app.enrolled)
	}

	// EnrollOrganiserEntry bad inputs: missing Idempotency-Key, invalid entryID, empty displayName
	for _, bad := range []struct{ body, key string }{
		{`{"expectedVersion":0,"entryID":"entry-abc1","displayName":"Alice"}`, ""},
		{`{"expectedVersion":0,"entryID":"","displayName":"Alice"}`, "offline-key-12345678"},
		{`{"expectedVersion":0,"entryID":"entry-abc1","displayName":""}`, "offline-key-12345678"},
	} {
		before := len(app.calls)
		r2 := protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/entries", bad.body)
		if bad.key != "" {
			r2.Header.Set("Idempotency-Key", bad.key)
		}
		w2 := httptest.NewRecorder()
		handler.ServeHTTP(w2, r2)
		if w2.Code != http.StatusBadRequest || len(app.calls) != before {
			t.Fatalf("enroll bad: body=%s key=%q status=%d calls=%v", bad.body, bad.key, w2.Code, app.calls)
		}
	}

	// --- RequestMatchSchedule happy path ---
	reqSched := `{"contestID":"` + contestID + `","windowStartsAt":"2026-09-01T09:00:00Z","windowEndsAt":"2026-09-01T11:00:00Z","deadlineAt":"2026-09-01T10:00:00Z","expectedVersion":0}`
	r = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/request-schedule", reqSched)
	r.Header.Set("Idempotency-Key", "offline-key-12345678")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatalf("request-schedule status=%d body=%s", w.Code, w.Body.String())
	}

	// RequestMatchSchedule bad: contest ID mismatch
	badSched := `{"contestID":"wrong-id1","windowStartsAt":"2026-09-01T09:00:00Z","windowEndsAt":"2026-09-01T11:00:00Z","deadlineAt":"2026-09-01T10:00:00Z","expectedVersion":0}`
	before := len(app.calls)
	r2 := protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/request-schedule", badSched)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("request-schedule mismatch: status=%d calls=%v", w2.Code, app.calls)
	}

	// --- ConfirmMatchSchedule happy path ---
	confSched := `{"contestID":"` + contestID + `","startsAt":"2026-09-01T10:00:00Z","expectedVersion":0}`
	r = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/confirm-schedule", confSched)
	r.Header.Set("Idempotency-Key", "offline-key-12345678")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatalf("confirm-schedule status=%d body=%s", w.Code, w.Body.String())
	}

	// ConfirmMatchSchedule bad: missing startsAt
	before = len(app.calls)
	badConf := `{"contestID":"` + contestID + `","startsAt":"","expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/confirm-schedule", badConf)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("confirm-schedule bad startsAt: status=%d calls=%v", w2.Code, app.calls)
	}

	// --- RecordOrganiserResult happy path ---
	resultBody := `{"contestID":"` + contestID + `","resultID":"result-abc1","placements":[{"entryID":"entry-abc1","rank":1,"status":"winner"},{"entryID":"entry-abc2","rank":2,"status":"loser"}],"expectedVersion":0}`
	r = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/result", resultBody)
	r.Header.Set("Idempotency-Key", "offline-key-12345678")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatalf("record-result status=%d body=%s", w.Code, w.Body.String())
	}

	// RecordOrganiserResult bad: empty resultID
	before = len(app.calls)
	badResult := `{"contestID":"` + contestID + `","resultID":"","placements":[{"entryID":"entry-abc1","rank":1,"status":"winner"}],"expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/result", badResult)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("record-result bad resultID: status=%d calls=%v", w2.Code, app.calls)
	}

	// RecordOrganiserResult bad: no placements
	before = len(app.calls)
	noPlace := `{"contestID":"` + contestID + `","resultID":"result-abc1","placements":[],"expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/result", noPlace)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("record-result empty placements: status=%d calls=%v", w2.Code, app.calls)
	}

	// --- AdjudicateContest: test validAdjudicationAction with void/replay/forfeit ---
	for _, action := range []string{"void", "replay", "forfeit"} {
		adjBody := `{"contestID":"` + contestID + `","adjudicationID":"adj-abc1","action":"` + action + `","reason":"test reason","expectedRevision":1,"expectedVersion":0}`
		r = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/adjudication", adjBody)
		r.Header.Set("Idempotency-Key", "offline-key-12345678")
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusAccepted {
			t.Fatalf("adjudicate action=%s status=%d body=%s", action, w.Code, w.Body.String())
		}
		if got := limiter.requests[len(limiter.requests)-1].Route; got != "offline.adjudicate" {
			t.Fatalf("adjudicate rate route=%q", got)
		}
	}

	// AdjudicateContest bad: invalid action (exercises false branch of validAdjudicationAction)
	before = len(app.calls)
	badAdj := `{"contestID":"` + contestID + `","adjudicationID":"adj-abc1","action":"delete","reason":"test reason","expectedRevision":1,"expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/adjudication", badAdj)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("adjudicate bad action: status=%d calls=%v", w2.Code, app.calls)
	}

	// AdjudicateContest bad: missing reason
	before = len(app.calls)
	noReason := `{"contestID":"` + contestID + `","adjudicationID":"adj-abc1","action":"void","reason":"","expectedRevision":1,"expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/adjudication", noReason)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("adjudicate missing reason: status=%d calls=%v", w2.Code, app.calls)
	}

	// AdjudicateContest bad: zero expectedRevision
	before = len(app.calls)
	zeroRev := `{"contestID":"` + contestID + `","adjudicationID":"adj-abc1","action":"void","reason":"test reason","expectedRevision":0,"expectedVersion":0}`
	r2 = protectedRequest(http.MethodPost, "/v1/series/crcc/editions/season-1/offline/contests/"+contestID+"/adjudication", zeroRev)
	r2.Header.Set("Idempotency-Key", "offline-key-12345678")
	w2 = httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusBadRequest || len(app.calls) != before {
		t.Fatalf("adjudicate zero revision: status=%d calls=%v", w2.Code, app.calls)
	}
}

func TestHTTPSURLValidationRejectsCredentialsAndMalformedValues(t *testing.T) {
	for _, value := range []string{"https://channel.example/path", "https://channel.example:443/path?q=1#about"} {
		if !validHTTPSURL(value, 500) {
			t.Fatalf("valid HTTPS URL rejected: %q", value)
		}
	}
	for _, value := range []string{"http://channel.example", "https://user@channel.example", "https://user:password@channel.example", "https://", " https://channel.example", "https://channel.example\n.evil"} {
		if validHTTPSURL(value, 500) {
			t.Fatalf("unsafe HTTPS URL accepted: %q", value)
		}
	}
}

// A public response is cacheable by a shared cache (publicCache carries
// s-maxage), and the host mount in front of this handler answers per-Origin
// with an Access-Control-Allow-Origin of that exact Origin. Overwriting the
// Vary header the host already set would let one origin's ACAO be replayed
// from cache to another origin, so writePublicJSON must add to Vary, never
// replace it.
func TestPublicResponsePreservesVaryHeaderSetByTheHostMount(t *testing.T) {
	_, _, _, _, _, handler := fixture()
	for _, path := range []string{"/v1/public/catalogue", "/v1/public/series/crcc"} {
		w := httptest.NewRecorder()
		w.Header().Set("Vary", "Origin")
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d", path, w.Code)
		}
		vary := w.Header().Values("Vary")
		joined := strings.Join(vary, ", ")
		if !strings.Contains(joined, "Origin") {
			t.Fatalf("%s dropped the host Vary: got %q", path, joined)
		}
		if !strings.Contains(joined, "Accept") {
			t.Fatalf("%s dropped its own Vary: got %q", path, joined)
		}
	}
}
