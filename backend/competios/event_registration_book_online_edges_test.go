package competios_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// TestConfirmBookOnlineEntryRejectsOfferMismatch is REQ: immutable-offer-
// validation and the exact-once AC's "conflict fails closed" half in
// ConfirmBookOnlineEntry's first guard (attempt.BookingReference/Tournament/
// Price vs confirmation). A confirmation whose accepted-offer fields disagree
// with the attempt Competios itself recorded at hold time must never create an
// Entry: it is refused before the plan-binding check even runs.
func TestConfirmBookOnlineEntryRejectsOfferMismatch(t *testing.T) {
	t.Parallel()
	for _, tamper := range []struct {
		name   string
		slug   string
		mutate func(*contract4competios.BookOnlineEntryConfirmation)
	}{
		{name: "booking reference", slug: "booking-ref", mutate: func(c *contract4competios.BookOnlineEntryConfirmation) {
			c.BookingReference = "bkg-tampered"
		}},
		{name: "price", slug: "price", mutate: func(c *contract4competios.BookOnlineEntryConfirmation) {
			c.Price.AmountMinor += 100
		}},
	} {
		t.Run(tamper.name, func(t *testing.T) {
			expires := serviceTestNow.Add(15 * time.Minute)
			registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
			desk := newRegistrationDesk(t, registrar, nil)
			outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-offer-"+tamper.slug, desk.paid))
			if err != nil {
				t.Fatal(err)
			}
			child, ok := outcome.Receipt.Child(desk.paid.ID)
			if !ok {
				t.Fatalf("paid child not found in receipt: %+v", outcome.Receipt)
			}
			confirmation := desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference, serviceTestNow.Add(time.Minute))
			tamper.mutate(&confirmation)
			entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
			if !errors.Is(err, competios.ErrRegistrationAttemptNotFound) || entryID != "" {
				t.Fatalf("tampered %s confirmation = (%q, %v), want ErrRegistrationAttemptNotFound", tamper.name, entryID, err)
			}
			competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
			if err != nil || len(competition.Entries) != 0 {
				t.Fatalf("a tampered %s confirmation created an Entry: %+v (%v)", tamper.name, competition.Entries, err)
			}
		})
	}
}

// TestConfirmBookOnlineEntryRejectsPlanBindingMismatch is the second half of
// the same guard: a confirmation whose AttemptID/BookingReference/Tournament/
// Price all match the attempt but whose payer disagrees with the receipt's
// stored child plan is still refused. REQ: bookius-confirmation-inbox requires
// Competios to "validate the complete binding" before ever creating or
// returning a mapped Entry, not just the outer attempt identity.
func TestConfirmBookOnlineEntryRejectsPlanBindingMismatch(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-binding", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.paid.ID)
	if !ok {
		t.Fatalf("paid child not found in receipt: %+v", outcome.Receipt)
	}
	confirmation := desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference, serviceTestNow.Add(time.Minute))
	// The attempt-level fields (booking, Tournament, price) still match, so
	// this trips only the plan-binding check, not the earlier attempt guard.
	confirmation.Payer.AccountID = "acc-imposter"
	entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if !errors.Is(err, competios.ErrRegistrationAttemptNotFound) || entryID != "" {
		t.Fatalf("mismatched payer confirmation = (%q, %v), want ErrRegistrationAttemptNotFound", entryID, err)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("a mismatched-payer confirmation created an Entry: %+v (%v)", competition.Entries, err)
	}
}

// TestConfirmBookOnlineEntryRejectsUnknownAttempt covers a confirmation for an
// AttemptID Competios never issued a hold for. This is the "conflicting
// booking reuses its settlement" half of AC: exact-booking-confirmation-
// creates-one-entry: the lookup itself must fail closed with no Entry, rather
// than falling through to any later check.
func TestConfirmBookOnlineEntryRejectsUnknownAttempt(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-unknown-attempt", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.paid.ID)
	if !ok {
		t.Fatalf("paid child not found in receipt: %+v", outcome.Receipt)
	}
	confirmation := desk.confirmation(child, "att-never-issued", child.Outcome.BookingReference, serviceTestNow.Add(time.Minute))
	entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if !errors.Is(err, competios.ErrRegistrationAttemptNotFound) || entryID != "" {
		t.Fatalf("unknown attempt confirmation = (%q, %v), want ErrRegistrationAttemptNotFound", entryID, err)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 0 {
		t.Fatalf("an unknown attempt confirmation created an Entry: %+v (%v)", competition.Entries, err)
	}
}

// TestConfirmBookOnlineEntryWaitlistsWithoutEnrolling proves REQ: bookius-
// confirmation-inbox's "Competios MUST NOT repeat Bookius's last-place
// decision": Competios remains its own capacity authority, so a trusted paid
// confirmation arriving after the Competition filled up does not silently
// become an enrolled Entry. It is recorded as waitlisted, with no EntryID, so
// the confirmation-cannot-produce-an-Entry sentence in REQ: bookius-
// confirmation-inbox ("becomes visible Bookius operator action/refund state;
// it MUST NOT create an RSVP invitation") is what governs the outcome, not a
// second Competios capacity recheck it never runs.
func TestConfirmBookOnlineEntryWaitlistsWithoutEnrolling(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-waitlist", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.paid.ID)
	if !ok {
		t.Fatalf("paid child not found in receipt: %+v", outcome.Receipt)
	}
	if child.Outcome.Phase != competios.RegistrationPhaseHoldActive {
		t.Fatalf("held child = %+v", child.Outcome)
	}
	// Fill desk.paid's own Competition to its 8-slot capacity with direct
	// organiser entries, all before the paid child's own confirmation lands.
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	version := competition.Version
	for i := 0; i < 8; i++ {
		filled, enrollErr := desk.events.EnrollTournament(t.Context(), eventDeskCaller(), competios.EnrollTournamentCommand{
			TournamentDeskRef: competios.NewTournamentDeskRef(fmt.Sprintf("fill-paid-%d", i), desk.event.ID, desk.paid.ID, version),
			EntryID:           competios.EntryID(fmt.Sprintf("filler-%d", i)),
			ParticipantID:     competios.ParticipantID(fmt.Sprintf("filler-participant-%d", i)),
			DisplayName:       fmt.Sprintf("Filler %d", i), PublicDisplayName: true,
		})
		if enrollErr != nil {
			t.Fatalf("fill entry %d: %v", i, enrollErr)
		}
		version = filled.Workspace.Competition.Version
	}
	competition, err = desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 8 {
		t.Fatalf("filler entries = %+v (%v)", competition.Entries, err)
	}
	confirmation := desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference, serviceTestNow.Add(time.Minute))
	if _, err = desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation); err != nil {
		t.Fatalf("waitlisted confirmation returned an error: %v", err)
	}
	// The Competition itself is the proof: the paid child's Entry never joined
	// the enrolled list, only the waitlist, and capacity stayed at 8.
	competition, err = desk.competitions.GetCompetition(t.Context(), desk.paid.CompetitionID)
	if err != nil || len(competition.Entries) != 8 {
		t.Fatalf("a waitlisted confirmation enrolled a 9th Entry: %+v (%v)", competition.Entries, err)
	}
	foundOnWaitlist := false
	for _, waiting := range competition.Waitlist {
		if waiting.ID == child.Plan.ProposedEntryID {
			foundOnWaitlist = true
		}
	}
	if !foundOnWaitlist {
		t.Fatalf("the paid child's Entry is neither enrolled nor waitlisted: %+v", competition.Waitlist)
	}
	// The receipt itself must say waitlisted-in-progress with no EntryID, per
	// event_registration_book_online.go's own comment on this branch: "The
	// Competition remains the capacity authority. A waitlisted paid Entry is
	// not a confirmed place."
	settled, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), "reg-waitlist")
	if err != nil {
		t.Fatal(err)
	}
	waitlistedChild, _ := settled.Child(desk.paid.ID)
	if waitlistedChild.Outcome.Status != competios.RegistrationChildInProgress ||
		waitlistedChild.Outcome.Phase != competios.RegistrationPhaseWaitlisted || waitlistedChild.Outcome.EntryID != "" {
		t.Fatalf("waitlisted child outcome = %+v, want InProgress/Waitlisted with no EntryID", waitlistedChild.Outcome)
	}
}

// TestValidateBookOnlineEntryCancellationAfterLock is REQ: cancellation-and-
// refund-separation's post-lock rule: "after lock, participant refund requires
// a reasoned organizer override" but "Organizer cancellation ... require[s] a
// full refund" regardless. Club Teams is round-robin (MinimumEntriesToLock is
// zero for round-robin), so the Competition can be locked directly through the
// organiser desk with no entries at all, isolating the lock-state branch from
// capacity concerns.
func TestValidateBookOnlineEntryCancellationAfterLock(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(30 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	command := competios.EventRegistrationCommand{CommandID: "reg-lock-team", EventID: desk.event.ID,
		ExpectedEventVersion: desk.event.Version, ApplicantAccountID: registrationAccount,
		Selections: []competios.RegistrationSelection{{TournamentID: desk.team.ID,
			ParticipantID: "team-northside", DisplayName: "Northside", AcceptedOffer: desk.team.Price,
			Roster: []competios.RosterMember{{UserID: string(registrationAccount)}, {UserID: "acc-teammate"}}}}}
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command)
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.team.ID)
	if !ok || child.Outcome.BookingReference == "" {
		t.Fatalf("paid team child = %+v", child)
	}
	competition, err := desk.competitions.GetCompetition(t.Context(), desk.team.CompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := desk.events.LockTournamentEnrollment(t.Context(), eventDeskCaller(), competios.LockTournamentEnrollmentCommand{
		TournamentDeskRef: competios.NewTournamentDeskRef("lock-team-cancel", desk.event.ID, desk.team.ID, competition.Version),
		Policy:            competios.SeedPolicyRandom,
	})
	if err != nil || locked.Workspace.Competition.Status != competios.CompetitionStatusLocked {
		t.Fatalf("locking the team Competition = (%+v, %v)", locked.Workspace.Competition, err)
	}
	baseRequest := contract4competios.BookOnlineEntryCancellationRequest{
		RequestID: "cancel-locked", BookingReference: child.Outcome.BookingReference,
		TargetVersion: contract4competios.BookOnlineTargetVersion(desk.team.Version), BookingRevision: 1,
		Tournament: contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
			TournamentID:  contract4competios.TournamentID(desk.team.ID),
			CompetitionID: contract4competios.CompetitionID(desk.team.CompetitionID)},
		EntryID: contract4competios.EntryID(child.Plan.ProposedEntryID), ActorAccountID: contract4competios.AccountID(registrationAccount),
		AuthorityEvidence: "session-proof", Reason: "cannot attend"}
	participant := baseRequest
	participant.Origin = contract4competios.BookOnlineCancellationParticipant
	validation, err := desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), participant)
	if err != nil || !validation.RegistrationLocked || validation.RefundAuthorized {
		t.Fatalf("locked participant cancel = (%+v, %v), want RegistrationLocked and no auto-refund", validation, err)
	}
	organiser := baseRequest
	organiser.RequestID = "cancel-locked-org"
	organiser.Origin = contract4competios.BookOnlineCancellationOrganiser
	organiser.ActorAccountID = "organiser"
	validation, err = desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), organiser)
	if err != nil || !validation.RegistrationLocked || !validation.RefundAuthorized {
		t.Fatalf("locked organiser cancel = (%+v, %v), want RegistrationLocked and RefundAuthorized", validation, err)
	}
}

// TestValidateBookOnlineEntryCancellationRefusesUnmatchedBooking covers the
// two ways a cancellation request can point at a booking Competios cannot
// bind to the named Tournament: a reference that belongs to a different
// Tournament entirely, and a reference Competios never issued. Both must
// refuse cleanly with no panic and, per REQ: bookius-confirmation-inbox's
// fail-closed posture, no successful validation that a caller could use to
// authorise a refund for the wrong booking.
func TestValidateBookOnlineEntryCancellationRefusesUnmatchedBooking(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-mismatch", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.paid.ID)
	if !ok || child.Outcome.BookingReference == "" {
		t.Fatalf("paid child = %+v", child)
	}
	paidIdentity := contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
		TournamentID:  contract4competios.TournamentID(desk.paid.ID),
		CompetitionID: contract4competios.CompetitionID(desk.paid.CompetitionID)}
	teamIdentity := contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
		TournamentID:  contract4competios.TournamentID(desk.team.ID),
		CompetitionID: contract4competios.CompetitionID(desk.team.CompetitionID)}
	base := contract4competios.BookOnlineEntryCancellationRequest{
		RequestID: "cancel-mismatch", BookingReference: child.Outcome.BookingReference,
		TargetVersion: contract4competios.BookOnlineTargetVersion(desk.team.Version), BookingRevision: 1,
		Tournament: teamIdentity, EntryID: contract4competios.EntryID(child.Plan.ProposedEntryID),
		Origin: contract4competios.BookOnlineCancellationParticipant, ActorAccountID: contract4competios.AccountID(registrationAccount),
		AuthorityEvidence: "session-proof", Reason: "cannot attend"}
	// The booking exists, but it was issued for desk.paid, not the Book Online
	// Tournament named in this request.
	if _, err = desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), base); !errors.Is(err, competios.ErrRegistrationAttemptNotFound) {
		t.Fatalf("cross-Tournament booking reference = %v, want ErrRegistrationAttemptNotFound", err)
	}
	// A booking reference nobody ever issued fails the same way, whatever
	// Tournament it claims to belong to.
	unknown := base
	unknown.RequestID = "cancel-unknown"
	unknown.BookingReference = "bkg-never-issued"
	unknown.Tournament = paidIdentity
	unknown.TargetVersion = contract4competios.BookOnlineTargetVersion(desk.paid.Version)
	if _, err = desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), unknown); !errors.Is(err, competios.ErrRegistrationAttemptNotFound) {
		t.Fatalf("unknown booking reference = %v, want ErrRegistrationAttemptNotFound", err)
	}
}
