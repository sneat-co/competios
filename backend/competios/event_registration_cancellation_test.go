package competios_test

import (
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestValidateBookOnlineEntryCancellationBeforeLock(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(15 * time.Minute)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentAwaitingCheckout, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(),
		desk.command("reg-cancel", desk.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, ok := outcome.Receipt.Child(desk.paid.ID)
	if !ok || child.Outcome.BookingReference == "" {
		t.Fatalf("paid child = %+v", child)
	}
	request := contract4competios.BookOnlineEntryCancellationRequest{
		RequestID: "cancel-1", BookingReference: child.Outcome.BookingReference,
		TargetVersion: contract4competios.BookOnlineTargetVersion(desk.paid.Version), BookingRevision: 1,
		Tournament: contract4competios.TournamentIdentity{EventID: contract4competios.EventID(desk.event.ID),
			TournamentID:  contract4competios.TournamentID(desk.paid.ID),
			CompetitionID: contract4competios.CompetitionID(desk.paid.CompetitionID)},
		EntryID:        contract4competios.EntryID(child.Plan.ProposedEntryID),
		Origin:         contract4competios.BookOnlineCancellationParticipant,
		ActorAccountID: contract4competios.AccountID(registrationAccount), AuthorityEvidence: "session-proof",
		Reason: "cannot attend",
	}
	validation, err := desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), request)
	if err != nil || !validation.Authorized || validation.RegistrationLocked || !validation.RefundAuthorized {
		t.Fatalf("open draw cancel = (%+v, %v)", validation, err)
	}
	organiser := request
	organiser.RequestID = "cancel-org"
	organiser.Origin = contract4competios.BookOnlineCancellationOrganiser
	organiser.ActorAccountID = "organiser"
	validation, err = desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), organiser)
	if err != nil || !validation.RefundAuthorized {
		t.Fatalf("organiser cancel = (%+v, %v)", validation, err)
	}
}
