package api4competiosapp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// registrationReceiptFixture is one umbrella registration mid-flight: the free
// Tournament is already enrolled and the paid one is still with Bookius. That
// mixture is the shape the register screen has to render, so it is the shape
// the projection is asserted against.
func registrationReceiptFixture(t *testing.T) competios.EventRegistrationReceipt {
	t.Helper()
	free, freeMode, err := competios.NewParticipationOffer("ofr-social", 1,
		competios.ParticipationOfferInput{Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	paid, paidMode, err := competios.NewParticipationOffer("ofr-main", 1,
		competios.ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	payer := competios.EntryPayerAuthority{AccountID: "acc-alex", Role: contract4competios.EntryPayerApplicant}
	return competios.EventRegistrationReceipt{CommandID: "reg-0001-alpha", EventID: "evt-summer", EventVersion: 2,
		ApplicantAccountID: "acc-alex",
		Children: []competios.RegistrationChildReceipt{
			{Plan: competios.RegistrationChildPlan{TournamentID: "trn-social", CompetitionID: "cmp-social",
				ChildCommandID: "rgc-social", ProposedEntryID: "ent-social", ParticipantID: "acc-alex",
				DisplayName: "Alex", ParticipantKind: contract4competios.ParticipantIndividual,
				Price: free, FulfilmentMode: freeMode, Payer: payer},
				Outcome: competios.RegistrationChildOutcome{Status: competios.RegistrationChildSucceeded,
					Phase: competios.RegistrationPhaseEnrolled, EntryID: "ent-social", UpdatedAt: eventApplicationNow}},
			{Plan: competios.RegistrationChildPlan{TournamentID: "trn-main", CompetitionID: "cmp-main",
				ChildCommandID: "rgc-main", ProposedEntryID: "ent-main", ParticipantID: "acc-alex",
				DisplayName: "Alex", ParticipantKind: contract4competios.ParticipantIndividual,
				Price: paid, FulfilmentMode: paidMode, Payer: payer},
				Outcome: competios.RegistrationChildOutcome{Status: competios.RegistrationChildInProgress,
					Phase: competios.RegistrationPhaseAwaitingCheckout, AttemptID: "att-main",
					BookingReference: "bkg-main", UpdatedAt: eventApplicationNow}},
		}}
}

// TestRegistrationProjectionReportsEachTournamentSeparately proves the browser
// is told the two Tournaments ended differently, and is told it without any of
// the payment, payer or Competition identity Competios holds behind them.
func TestRegistrationProjectionReportsEachTournamentSeparately(t *testing.T) {
	projection := mapEventRegistration(registrationReceiptFixture(t))
	if projection.RegistrationID != "reg-0001-alpha" || projection.Complete || projection.Succeeded ||
		len(projection.Children) != 2 {
		t.Fatalf("registration projection = %+v", projection)
	}
	if got := projection.Children[0]; got.Status != "succeeded" || got.Phase != "enrolled" ||
		got.EntryID != "ent-social" || got.AmountMinor != 0 || got.FulfilmentMode != "direct" {
		t.Fatalf("free child = %+v", got)
	}
	if got := projection.Children[1]; got.Status != "in-progress" || got.Phase != "awaiting_checkout" ||
		got.EntryID != "" || got.BookingReference != "bkg-main" || got.AmountMinor != 2500 ||
		got.FulfilmentMode != "book-online" {
		t.Fatalf("paid child = %+v", got)
	}
	encoded, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	// The booking reference is the participant's own handle on their booking
	// and stays. The attempt, the payer authority, the Competition and the
	// child command are Competios's own bookkeeping and never leave it.
	for _, forbidden := range []string{"att-main", "attemptId", "cmp-main", "competitionId", "rgc-main",
		"payer", "acc-alex", "payloadHash"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("registration projection leaks %q: %s", forbidden, encoded)
		}
	}
}

func TestRegistrationApplicationFailsClosedWithoutCapability(t *testing.T) {
	app := &Application{}
	if _, err := app.PublicRegistrationDraft(t.Context(), "/events/summer-games", []string{"singles"}); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("draft without registrations = %v", err)
	}
	principal := api4competios.Principal{Subject: "acc-alex"}
	if _, err := app.SubmitEventRegistration(t.Context(), principal, api4competios.SubmitRegistrationCommand{}); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("submit without registrations = %v", err)
	}
	if _, err := app.ParticipantRegistration(t.Context(), principal, "reg-1"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("get without registrations = %v", err)
	}
	if _, err := app.ParticipantRegistrations(t.Context(), principal, "evt-1"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("list without registrations = %v", err)
	}
	if _, err := app.OrganiserEventAttendance(t.Context(), principal, "evt-1"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("attendance without projector = %v", err)
	}
}

func TestAcceptedParticipationOfferNormalisesCurrency(t *testing.T) {
	got := acceptedParticipationOffer(api4competios.RegistrationSelectionInput{
		OfferID: "ofr-1", OfferVersion: 2, AmountMinor: 100, Currency: " eur ", ChargeBasis: "fixed",
		OfferChecksum: "deadbeef"})
	if got.Currency != "EUR" || got.OfferID != "ofr-1" || got.OfferVersion != 2 || got.AmountMinor != 100 {
		t.Fatalf("accepted offer = %+v", got)
	}
}

func TestEventApplicationFailsClosedWithoutEventService(t *testing.T) {
	app := &Application{}
	if _, err := app.SportDescriptors(t.Context()); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("SportDescriptors = %v", err)
	}
	if _, err := app.TournamentActivityDescriptors(t.Context()); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("TournamentActivityDescriptors = %v", err)
	}
	if _, err := app.PublicEvents(t.Context()); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("PublicEvents = %v", err)
	}
	if _, err := app.PublicEventRoute(t.Context(), "/events/x"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("PublicEventRoute = %v", err)
	}
	if _, err := app.PublicEvent(t.Context(), "evt"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("PublicEvent = %v", err)
	}
	if _, err := app.PublicTournament(t.Context(), "/events/x/tournaments/y"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("PublicTournament = %v", err)
	}
	if _, err := app.OrganiserEvents(t.Context(), api4competios.Principal{Subject: "x"}, "space"); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("OrganiserEvents = %v", err)
	}
}
