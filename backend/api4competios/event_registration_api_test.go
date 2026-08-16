package api4competios

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// registrationTransportApplication records what the transport handed the
// application. The point of the assertions below is that the transport passes
// the participant's own words through unchanged and adds no authority of its
// own — no Space, no Competition, no payer claim.
type registrationTransportApplication struct {
	*eventTransportApplication
	draftPath       string
	draftSlugs      []string
	submitted       SubmitRegistrationCommand
	registrationID  string
	listedEventID   string
	attendanceEvent string
}

func (a *registrationTransportApplication) PublicRegistrationDraft(_ context.Context, eventPath string, slugs []string) (RegistrationDraftDTO, error) {
	a.draftPath, a.draftSlugs = eventPath, slugs
	return RegistrationDraftDTO{EventID: "evt-summer", EventVersion: 2, CanonicalPath: "/events/summer-games",
		Offers: []RegistrationOfferDTO{{TournamentID: "trn-main", Slug: "main", Name: "Main",
			ParticipantKind: "individual", FulfilmentMode: "book-online", AmountMinor: 2500, Currency: "EUR",
			OfferID: "offer-1", OfferVersion: 1, OfferChecksum: "sha256:abc", TournamentVersion: 2,
			RegistrationOpen: true}}}, nil
}

func (a *registrationTransportApplication) SubmitEventRegistration(_ context.Context, _ Principal, command SubmitRegistrationCommand) (EventRegistrationDTO, error) {
	a.submitted = command
	return registrationTransportReceipt(), nil
}

func (a *registrationTransportApplication) ParticipantRegistration(_ context.Context, _ Principal, registrationID string) (EventRegistrationDTO, error) {
	a.registrationID = registrationID
	return registrationTransportReceipt(), nil
}

func (a *registrationTransportApplication) ParticipantRegistrations(_ context.Context, _ Principal, eventID string) ([]EventRegistrationDTO, error) {
	a.listedEventID = eventID
	return []EventRegistrationDTO{registrationTransportReceipt()}, nil
}

func (a *registrationTransportApplication) OrganiserEventAttendance(_ context.Context, _ Principal, eventID string) ([]AttendanceStatusDTO, error) {
	a.attendanceEvent = eventID
	return []AttendanceStatusDTO{{EntryID: "ent-1", TournamentID: "trn-main", State: "delivered", Status: "accepted"}}, nil
}

func registrationTransportReceipt() EventRegistrationDTO {
	return EventRegistrationDTO{RegistrationID: "reg-0001-alpha", EventID: "evt-summer", EventVersion: 2,
		Children: []RegistrationChildDTO{
			{TournamentID: "trn-free", Status: "succeeded", Phase: "enrolled", EntryID: "ent-1",
				AmountMinor: 0, Currency: "EUR", FulfilmentMode: "direct"},
			{TournamentID: "trn-main", Status: "in-progress", Phase: "awaiting_checkout",
				BookingReference: "bkg-1", AmountMinor: 2500, Currency: "EUR", FulfilmentMode: "book-online"}}}
}

func registrationTransportFixture() (*registrationTransportApplication, http.Handler) {
	application := &registrationTransportApplication{
		eventTransportApplication: &eventTransportApplication{fakeApplication: &fakeApplication{}}}
	handler := Handler(Config{Application: application, BearerVerifier: &fakeBearer{}, AppCheckMode: AppCheckRequired,
		AppCheckVerifier: &fakeAppCheck{}, ClientKeyResolver: &fakeClientKey{}, RateLimiter: &fakeLimiter{}})
	return application, handler
}

// TestRegistrationDraftIsAnonymousAndBounded proves the fill-before-auth route
// needs no credential and cannot be used to ask about more Tournaments than
// one umbrella registration may ever carry.
func TestRegistrationDraftIsAnonymousAndBounded(t *testing.T) {
	application, handler := registrationTransportFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/events/summer-games/registration-draft/main/doubles", nil))
	if w.Code != http.StatusOK || application.draftPath != "/events/summer-games" ||
		strings.Join(application.draftSlugs, ",") != "main,doubles" {
		t.Fatalf("draft = %d %s path=%q slugs=%v", w.Code, w.Body.String(), application.draftPath, application.draftSlugs)
	}
	// The signed-out answer carries the offer the browser must echo back and
	// no opaque authority beyond the Event and Tournament it is about.
	body := w.Body.String()
	if !strings.Contains(body, `"offerChecksum":"sha256:abc"`) || strings.Contains(body, "competitionID") ||
		strings.Contains(body, "spaceID") || strings.Contains(body, "attemptID") {
		t.Fatalf("draft body = %s", body)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/events/summer-games/registration-draft/a/b/c", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("a three-Tournament draft = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/public/events/summer-games/registration-draft", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("a draft with no Tournament = %d %s", w.Code, w.Body.String())
	}
	// The draft writes nothing, so a POST to it is simply not a route.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/public/events/summer-games/registration-draft/main", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to the public draft = %d %s", w.Code, w.Body.String())
	}
}

// TestParticipantRegistrationRoutesAreAuthenticatedAndResumable proves the
// submit is keyed by an idempotency header, that reading one back uses the
// same key, and that nothing on the participant surface is anonymous.
func TestParticipantRegistrationRoutesAreAuthenticatedAndResumable(t *testing.T) {
	application, handler := registrationTransportFixture()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/participant/registrations", strings.NewReader("{}")))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous submit = %d %s", w.Code, w.Body.String())
	}
	body := `{"eventId":"evt-summer","expectedEventVersion":2,"selections":[{"tournamentId":"trn-main",` +
		`"participantId":"acc-1","displayName":"Alex","amountMinor":2500,"currency":"EUR","offerId":"offer-1",` +
		`"offerVersion":1,"offerChecksum":"sha256:abc","chargeBasis":"per_entry"}]}`
	request := protectedRequest(http.MethodPost, "/v1/participant/registrations", body)
	request.Header.Set("Idempotency-Key", "reg-0001-alpha")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != http.StatusOK || application.submitted.IdempotencyKey != "reg-0001-alpha" ||
		application.submitted.EventID != "evt-summer" || application.submitted.ExpectedEventVersion != 2 ||
		len(application.submitted.Selections) != 1 || application.submitted.Selections[0].OfferChecksum != "sha256:abc" {
		t.Fatalf("submit = %d %s command=%+v", w.Code, w.Body.String(), application.submitted)
	}
	// Per-child outcomes reach the browser, and no payment attempt identity or
	// checkout secret does — Competios holds none to send.
	answer := w.Body.String()
	if !strings.Contains(answer, `"status":"succeeded"`) || !strings.Contains(answer, `"phase":"awaiting_checkout"`) ||
		w.Header().Get("Cache-Control") != privateCache {
		t.Fatalf("submit body = %s", answer)
	}
	for _, secret := range []string{"attemptId", "checkoutUrl", "clientSecret", "paymentIntent", "http"} {
		if strings.Contains(answer, secret) {
			t.Fatalf("submit body carries %q: %s", secret, answer)
		}
	}
	// A submit without the umbrella key is refused: without it there is no
	// durable name for the registration and a retry could not resume.
	unkeyed := protectedRequest(http.MethodPost, "/v1/participant/registrations", body)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, unkeyed)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("submit without an idempotency key = %d %s", w.Code, w.Body.String())
	}
	segment := base64.RawURLEncoding.EncodeToString([]byte("reg-0001-alpha"))
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/participant/registrations/"+segment, ""))
	if w.Code != http.StatusOK || application.registrationID != "reg-0001-alpha" {
		t.Fatalf("resume read = %d %s id=%q", w.Code, w.Body.String(), application.registrationID)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, "/v1/participant/registrations?eventID=evt-summer", ""))
	if w.Code != http.StatusOK || application.listedEventID != "evt-summer" {
		t.Fatalf("list = %d %s eventID=%q", w.Code, w.Body.String(), application.listedEventID)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodDelete, "/v1/participant/registrations/"+segment, ""))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("deleting a registration = %d %s", w.Code, w.Body.String())
	}
}

// TestOrganiserAttendanceIsReadOnly proves the RSVP surface can be read and
// not written. There is no route that replies to an invitation, so nothing in
// Eventius can reach a Competios Entry through this API.
func TestOrganiserAttendanceIsReadOnly(t *testing.T) {
	application, handler := registrationTransportFixture()
	path := "/v1/organiser/events/" + base64.RawURLEncoding.EncodeToString([]byte("evt-summer")) + "/attendance"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous attendance read = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodGet, path, ""))
	if w.Code != http.StatusOK || application.attendanceEvent != "evt-summer" {
		t.Fatalf("attendance read = %d %s eventID=%q", w.Code, w.Body.String(), application.attendanceEvent)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"status":"accepted"`) || strings.Contains(body, "token") ||
		strings.Contains(body, "invitationReference") || strings.Contains(body, "http") {
		t.Fatalf("attendance body carries RSVP authority: %s", body)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, protectedRequest(http.MethodPost, path, `{"status":"accepted"}`))
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed && w.Code != http.StatusBadRequest {
		t.Fatalf("writing an RSVP through Competios = %d %s", w.Code, w.Body.String())
	}
}
