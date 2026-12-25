package competios_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faultports"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type scriptedRegistrar struct {
	competios.BookOnlineRegistrar
	script *faulttest.Script
}

func (r scriptedRegistrar) RequestBookOnlineEntry(ctx context.Context, request competios.BookOnlineEntryRequest) (competios.BookOnlineEntryAcknowledgement, error) {
	acknowledgement, err := r.BookOnlineRegistrar.RequestBookOnlineEntry(ctx, request)
	return acknowledgement, r.script.Result("RequestBookOnlineEntry", err)
}

type scriptedProjector struct {
	competios.AttendanceProjector
	script *faulttest.Script
}

func (p scriptedProjector) EnsureAttendanceInvitation(ctx context.Context, request competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	projection, err := p.AttendanceProjector.EnsureAttendanceInvitation(ctx, request)
	return projection, p.script.Result("EnsureAttendanceInvitation", err)
}

func (p scriptedProjector) RevokeAttendanceInvitation(ctx context.Context, request competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	projection, err := p.AttendanceProjector.RevokeAttendanceInvitation(ctx, request)
	return projection, p.script.Result("RevokeAttendanceInvitation", err)
}

// newScriptedRegistrationDesk is newRegistrationDesk whose ports follow script
// from here on.
func newScriptedRegistrationDesk(t *testing.T, script *faulttest.Script, state competios.ParticipationPaymentState) *registrationDesk {
	t.Helper()
	expires := serviceTestNow.Add(time.Hour)
	registrar := &bookOnlineRegistrar{state: state, expiresAt: &expires}
	projector := &attendanceProjector{status: "invited"}
	desk := newRegistrationDesk(t, registrar, projector)
	desk.connect(t, faultports.Events{EventStore: desk.repository, Script: script},
		faultports.Registrations{EventRegistrationRepository: desk.repository, Script: script},
		faultports.Competitions{Repository: desk.repository, Script: script},
		scriptedRegistrar{registrar, script}, scriptedProjector{projector, script})
	return desk
}

func (d *registrationDesk) identity(tournament competios.Tournament) contract4competios.TournamentIdentity {
	return contract4competios.TournamentIdentity{EventID: contract4competios.EventID(tournament.EventID),
		TournamentID: contract4competios.TournamentID(tournament.ID), CompetitionID: contract4competios.CompetitionID(tournament.CompetitionID)}
}

func (d *registrationDesk) validationRequest() contract4competios.BookOnlineEntryValidationRequest {
	return contract4competios.BookOnlineEntryValidationRequest{RequestID: "req-validate", Tournament: d.identity(d.paid), ProposedEntryID: "ent-proposed",
		ParticipantKind: contract4competios.ParticipantIndividual, ParticipantID: contract4competios.ParticipantID(registrationAccount),
		ApplicantAccountID: contract4competios.AccountID(registrationAccount)}
}

func (d *registrationDesk) cancellationRequest(child competios.RegistrationChildReceipt) contract4competios.BookOnlineEntryCancellationRequest {
	return contract4competios.BookOnlineEntryCancellationRequest{RequestID: "req-cancel", BookingReference: child.Outcome.BookingReference,
		TargetVersion: contract4competios.BookOnlineTargetVersion(child.Plan.TournamentVersion), BookingRevision: 1, Tournament: d.identity(d.paid),
		EntryID: contract4competios.EntryID(child.Plan.ProposedEntryID), Origin: contract4competios.BookOnlineCancellationParticipant,
		ActorAccountID: contract4competios.AccountID(registrationAccount), AuthorityEvidence: "session:1", Reason: "cannot come"}
}

// Whichever port fails, the participant, Bookius or the organiser hears of it.
func TestRegistrationReportsEveryPortFailure(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		desk := newScriptedRegistrationDesk(t, script, contract4competios.ParticipationPaymentHeld)
		ctx, organiser := t.Context(), eventDeskCaller()
		draft, err := desk.registration.PrepareEventRegistrationAtPath(ctx, desk.event.CanonicalPath(), []string{desk.paid.Slug})
		if err != nil || len(draft.Offers) != 1 {
			return errors.Join(err, errors.New("no draft"))
		}
		if _, err = desk.registration.ValidateBookOnlineEntry(ctx, desk.validationRequest()); err != nil {
			return err
		}
		command := desk.command("reg-both", desk.paid, desk.free)
		outcome, err := desk.registration.SubmitEventRegistration(ctx, participantCaller(), command)
		if err != nil {
			return err
		}
		paid, _ := outcome.Receipt.Child(desk.paid.ID)
		free, _ := outcome.Receipt.Child(desk.free.ID)
		if paid.Outcome.Phase != competios.RegistrationPhaseHoldActive || free.Outcome.Phase != competios.RegistrationPhaseEnrolled {
			return fmt.Errorf("children are %s and %s", paid.Outcome.Phase, free.Outcome.Phase)
		}
		confirmation := desk.confirmation(paid, paid.Outcome.AttemptID, paid.Outcome.BookingReference, serviceTestNow)
		for range 2 {
			if _, err = desk.registration.ConfirmBookOnlineEntry(ctx, confirmation); err != nil {
				return err
			}
		}
		if _, err = desk.registration.SubmitEventRegistration(ctx, participantCaller(), command); err != nil {
			return err
		}
		if _, err = desk.registration.ValidateBookOnlineEntryCancellation(ctx, desk.cancellationRequest(paid)); err != nil {
			return err
		}
		if _, err = desk.registration.ParticipantRegistration(ctx, participantCaller(), command.CommandID); err != nil {
			return err
		}
		if _, err = desk.registration.ParticipantRegistrations(ctx, participantCaller(), desk.event.ID); err != nil {
			return err
		}
		if _, err = desk.attendance.ProjectPendingAttendance(ctx, 1); err != nil {
			return err
		}
		// A limit out of range stands for the largest batch.
		if stats, err := desk.attendance.ProjectPendingAttendance(ctx, 0); err != nil || stats.Delivered != 1 {
			return errors.Join(err, fmt.Errorf("delivered %d of the last invitation", stats.Delivered))
		}
		if _, err = desk.attendance.RequestAttendanceRevocation(ctx, organiser, desk.event.ID, free.Outcome.EntryID); err != nil {
			return err
		}
		if _, err = desk.attendance.RefreshEventAttendance(ctx, organiser, desk.event.ID); err != nil {
			return err
		}
		if stats, err := desk.attendance.ProjectPendingAttendance(ctx, 10); err != nil || stats.Revoked != 1 {
			return errors.Join(err, fmt.Errorf("revoked %d invitations", stats.Revoked))
		}
		_, err = desk.attendance.PublicEventAttendanceCounts(ctx, desk.event.ID)
		return err
	})
	faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		desk := newScriptedRegistrationDesk(t, script, contract4competios.ParticipationPaymentExpired)
		outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-late", desk.paid))
		if err != nil {
			return err
		}
		child, _ := outcome.Receipt.Child(desk.paid.ID)
		if child.Outcome.Phase != competios.RegistrationPhaseExpired {
			return fmt.Errorf("child is %s", child.Outcome.Phase)
		}
		_, err = desk.registration.ConfirmBookOnlineEntry(t.Context(), desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference, serviceTestNow.Add(-time.Minute)))
		if errors.Is(err, competios.ErrRegistrationPaymentExpired) {
			return nil
		}
		return errors.Join(err, errors.New("the late payment is not reported"))
	})
}

func TestRegistrationServicesNeedTheirPorts(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, nil, nil)
	if _, err := competios.NewEventRegistrationService(desk.repository, nil, desk.competitions, nil, desk.authorizer, nil); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("registration without a store: %v", err)
	}
	if _, err := competios.NewEventAttendanceService(nil, desk.repository, desk.competitions, nil, desk.authorizer, nil); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("attendance without a store: %v", err)
	}
	if _, err := desk.attendance.ProjectPendingAttendance(t.Context(), 1); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Errorf("delivery without a projector: %v", err)
	}

	// Without a clock the services use the time of the system.
	before := time.Now()
	registration, err := competios.NewEventRegistrationService(desk.repository, desk.repository, desk.competitions, nil, desk.authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-clock", desk.free))
	if err != nil || outcome.Receipt.CreatedAt.Before(before) {
		t.Fatalf("receipt of %v, %v", outcome.Receipt.CreatedAt, err)
	}
	attendance, err := competios.NewEventAttendanceService(desk.repository, desk.repository, desk.competitions, nil, desk.authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	view, err := attendance.RequestAttendanceRevocation(t.Context(), eventDeskCaller(), desk.event.ID, outcome.Receipt.Children[0].Outcome.EntryID)
	if err != nil || view.UpdatedAt.Before(before) {
		t.Fatalf("revocation of %v, %v", view.UpdatedAt, err)
	}
	// A host without Eventius still answers with what it has.
	if views, err := attendance.RefreshEventAttendance(t.Context(), eventDeskCaller(), desk.event.ID); err != nil || !slices.Equal(views, []competios.AttendanceStatusView{view}) {
		t.Fatalf("refresh without a projector = %+v, %v", views, err)
	}
}

func TestRegistrationSubmissionsAreRefused(t *testing.T) {
	t.Parallel()
	desk := newRegistrationDesk(t, nil, nil)
	if _, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-taken", desk.free)); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		change func(*competios.EventRegistrationCommand)
		want   error
	}{
		"no command ID":      {func(c *competios.EventRegistrationCommand) { c.CommandID = "" }, competios.ErrInvalidRegistrationCommand},
		"no selection":       {func(c *competios.EventRegistrationCommand) { c.Selections = nil }, competios.ErrRegistrationSelectionInvalid},
		"no participant":     {func(c *competios.EventRegistrationCommand) { c.Selections[0].ParticipantID = "" }, competios.ErrRegistrationSelectionInvalid},
		"somebody else":      {func(c *competios.EventRegistrationCommand) { c.Selections[0].ParticipantID = "acc-2" }, competios.ErrRegistrationSelectionInvalid},
		"foreign Tournament": {func(c *competios.EventRegistrationCommand) { c.Selections[0].TournamentID = "trn-foreign" }, competios.ErrRegistrationSelectionInvalid},
		"stale Event":        {func(c *competios.EventRegistrationCommand) { c.ExpectedEventVersion-- }, competios.ErrEventStaleVersion},
		"unknown Event":      {func(c *competios.EventRegistrationCommand) { c.EventID = "evt-unknown" }, competios.ErrEventNotFound},
		"changed under a retry": {func(c *competios.EventRegistrationCommand) {
			c.CommandID = "reg-taken"
			c.Selections[0].DisplayName = "B"
		}, competios.ErrCommandConflict},
	} {
		command := desk.command("reg-new", desk.free)
		test.change(&command)
		if outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command); !errors.Is(err, test.want) || outcome.Receipt.CommandID != "" {
			t.Errorf("%s: %+v, %v, want %v", name, outcome, err, test.want)
		}
	}
	signedOut := contract4competios.CallerContext{}
	stranger := contract4competios.CallerContext{Principal: contract4competios.NewAuthenticatedPrincipal("acc-2")}
	if _, err := desk.registration.ParticipantRegistration(t.Context(), signedOut, "reg-taken"); err == nil {
		t.Error("a signed-out caller reads a registration")
	}
	if _, err := desk.registration.ParticipantRegistrations(t.Context(), signedOut, desk.event.ID); err == nil {
		t.Error("a signed-out caller lists registrations")
	}
	if _, err := desk.registration.ParticipantRegistration(t.Context(), stranger, "reg-taken"); !errors.Is(err, competios.ErrRegistrationNotFound) {
		t.Errorf("a stranger's read = %v, want %v", err, competios.ErrRegistrationNotFound)
	}
	for name, test := range map[string]struct {
		event competios.EventID
		slugs []string
		want  error
	}{
		"no Event":          {"", nil, competios.ErrEventNotFound},
		"nothing selected":  {desk.event.ID, nil, competios.ErrRegistrationSelectionInvalid},
		"selected thrice":   {desk.event.ID, []string{"a", "b", "c"}, competios.ErrRegistrationSelectionInvalid},
		"selected in twice": {desk.event.ID, []string{desk.free.Slug, desk.free.Slug}, competios.ErrRegistrationSelectionInvalid},
	} {
		ids := make([]competios.TournamentID, len(test.slugs))
		for index := range ids {
			ids[index] = desk.free.ID
		}
		if _, err := desk.registration.PrepareEventRegistration(t.Context(), competios.EventRegistrationDraftRequest{EventID: test.event, TournamentIDs: ids}); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
		if _, err := desk.registration.PrepareEventRegistrationAtPath(t.Context(), desk.event.CanonicalPath(), test.slugs); !errors.Is(err, competios.ErrRegistrationSelectionInvalid) {
			t.Errorf("%s by path: %v", name, err)
		}
	}
}

// listedTournaments is an Event store that lists Tournaments wrongly.
type listedTournaments struct {
	competios.EventRepository
	change func([]competios.TournamentRecord) []competios.TournamentRecord
}

func (l listedTournaments) ListEventTournaments(ctx context.Context, id competios.EventID) ([]competios.TournamentRecord, error) {
	tournaments, err := l.EventRepository.ListEventTournaments(ctx, id)
	return l.change(tournaments), err
}

func TestRegistrationRefusesAnInconsistentEvent(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func([]competios.TournamentRecord) []competios.TournamentRecord{
		"Tournament missing": func(records []competios.TournamentRecord) []competios.TournamentRecord { return records[1:] },
		"Tournament of another Event": func(records []competios.TournamentRecord) []competios.TournamentRecord {
			records[0].Tournament.EventID = "evt-other"
			return records
		},
	} {
		desk := newRegistrationDesk(t, nil, nil)
		desk.connect(t, listedTournaments{desk.repository, change}, desk.repository, desk.repository, nil, nil)
		if _, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), desk.command("reg-1", desk.free)); !errors.Is(err, competios.ErrEventMappingConflict) {
			t.Errorf("%s: %v, want %v", name, err, competios.ErrEventMappingConflict)
		}
	}
}

func TestBookOnlineMessagesAreRefused(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(time.Hour)
	registrar := &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}
	desk := newRegistrationDesk(t, registrar, nil)
	store := &staleReadRepository{Repository: desk.repository}
	desk.connect(t, desk.repository, desk.repository, store, registrar, nil)
	for name, test := range map[string]struct {
		change func(*contract4competios.BookOnlineEntryValidationRequest)
		read   func(*competios.Competition)
		want   error
	}{
		"no request ID": {change: func(r *contract4competios.BookOnlineEntryValidationRequest) { r.RequestID = "" }, want: competios.ErrInvalidRegistrationCommand},
		"team for a single": {change: func(r *contract4competios.BookOnlineEntryValidationRequest) {
			r.ParticipantKind = contract4competios.ParticipantTeam
		}, want: competios.ErrRegistrationSelectionInvalid},
		"other Competition": {change: func(r *contract4competios.BookOnlineEntryValidationRequest) { r.Tournament.CompetitionID = "cmp-other" }, want: competios.ErrEventMappingConflict},
		"blank participant": {change: func(r *contract4competios.BookOnlineEntryValidationRequest) { r.ParticipantID = "" }, want: competios.ErrInvalidRegistrationCommand},
		"locked": {read: func(c *competios.Competition) { c.Status = competios.CompetitionStatusLocked },
			want: competios.ErrCompetitionNotEnrolling},
		"unknown policy": {read: func(c *competios.Competition) { c.EnrollmentPolicy = "lottery" }, want: competios.ErrInvalidCompetition},
	} {
		request := desk.validationRequest()
		if test.change != nil {
			test.change(&request)
		}
		store.read = test.read
		if validation, err := desk.registration.ValidateBookOnlineEntry(t.Context(), request); !errors.Is(err, test.want) || validation.RequestID != "" {
			t.Errorf("%s: %+v, %v, want %v", name, validation, err, test.want)
		}
	}
	if _, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), contract4competios.BookOnlineEntryConfirmation{}); !errors.Is(err, competios.ErrInvalidRegistrationCommand) {
		t.Errorf("empty confirmation: %v", err)
	}
	if _, err := desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), contract4competios.BookOnlineEntryCancellationRequest{}); !errors.Is(err, competios.ErrInvalidRegistrationCommand) {
		t.Errorf("empty cancellation: %v", err)
	}

	// Bookius is not asked about a Competition whose policy is unknown, and an
	// acknowledgement without a booking is not recorded.
	store.read = func(c *competios.Competition) { c.EnrollmentPolicy = "lottery" }
	child := desk.submitPaid(t, "reg-lottery")
	if child.Outcome.Phase != competios.RegistrationPhaseRetryable || len(registrar.requests) != 0 {
		t.Errorf("child of an unknown policy = %+v after %d requests", child.Outcome, len(registrar.requests))
	}
	store.read, registrar.expiresAt = nil, nil
	if child = desk.submitPaid(t, "reg-timeless"); child.Outcome.Phase != competios.RegistrationPhaseRetryable || child.Outcome.AttemptID != "" {
		t.Errorf("child of a hold without an expiry = %+v", child.Outcome)
	}
}

func (d *registrationDesk) submitPaid(t *testing.T, commandID string) competios.RegistrationChildReceipt {
	t.Helper()
	outcome, err := d.registration.SubmitEventRegistration(t.Context(), participantCaller(), d.command(commandID, d.paid))
	if err != nil {
		t.Fatal(err)
	}
	child, _ := outcome.Receipt.Child(d.paid.ID)
	return child
}

// A crash can lose the attendance intention of a confirmed Entry. Bookius then
// delivers its confirmation again, which must repair it.
func TestRepeatedConfirmationRestoresTheAttendanceIntention(t *testing.T) {
	t.Parallel()
	desk := newScriptedRegistrationDesk(t, &faulttest.Script{}, contract4competios.ParticipationPaymentHeld)
	child := desk.submitPaid(t, "reg-paid")
	confirmation := desk.confirmation(child, child.Outcome.AttemptID, child.Outcome.BookingReference, serviceTestNow)
	lost := &lostIntentions{EventRegistrationRepository: desk.repository, lose: true}
	desk.connect(t, desk.repository, lost, desk.repository, desk.registrar, desk.projector)
	if _, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation); !errors.Is(err, faulttest.ErrInjected) {
		t.Fatalf("confirmation without an outbox: %v", err)
	}
	lost.lose = false
	entryID, err := desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation)
	if err != nil || entryID != contract4competios.EntryID(child.Plan.ProposedEntryID) {
		t.Fatalf("repeated confirmation = %q, %v", entryID, err)
	}
	row, err := desk.repository.GetAttendanceProjection(t.Context(), child.Plan.ProposedEntryID)
	if err != nil || row.State != competios.AttendanceProjectionPending {
		t.Fatalf("attendance intention = %+v, %v", row, err)
	}

	// A refund after the Entry was confirmed leaves both as they are.
	attempt, err := desk.repository.GetPaidParticipationAttempt(t.Context(), confirmation.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	attempt.State = contract4competios.ParticipationPaymentRefunded
	if _, _, err = desk.repository.PutPaidParticipationAttempt(t.Context(), attempt); err != nil {
		t.Fatal(err)
	}
	if _, err = desk.registration.ConfirmBookOnlineEntry(t.Context(), confirmation); !errors.Is(err, competios.ErrRegistrationPaymentExpired) {
		t.Fatalf("confirmation after a refund: %v", err)
	}
	receipt, err := desk.registration.ParticipantRegistration(t.Context(), participantCaller(), "reg-paid")
	if err != nil || !receipt.Succeeded() {
		t.Fatalf("registration after a refund = %+v, %v", receipt, err)
	}
}

type lostIntentions struct {
	competios.EventRegistrationRepository
	lose bool
}

func (l *lostIntentions) EnqueueAttendanceProjection(ctx context.Context, record competios.AttendanceProjectionRecord) (competios.AttendanceProjectionRecord, bool, error) {
	if l.lose {
		return competios.AttendanceProjectionRecord{}, false, faulttest.ErrInjected
	}
	return l.EventRegistrationRepository.EnqueueAttendanceProjection(ctx, record)
}

func TestAttendanceFollowsTheEntry(t *testing.T) {
	t.Parallel()
	projector := &attendanceProjector{status: "invited"}
	desk := newRegistrationDesk(t, nil, projector)
	command := desk.command("reg-free", desk.free)
	outcome, err := desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command)
	if err != nil {
		t.Fatal(err)
	}
	entryID, organiser := outcome.Receipt.Children[0].Outcome.EntryID, eventDeskCaller()
	if _, err = desk.competitions.Withdraw(t.Context(), desk.free.CompetitionID, "withdraw-1", entryID, desk.now); err != nil {
		t.Fatal(err)
	}
	// The Entry left before its invitation was sent: revoke, do not invite.
	stats, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10)
	if err != nil || stats != (competios.AttendanceProjectionStats{Scanned: 1}) || len(projector.ensured) != 0 {
		t.Fatalf("delivery after a withdrawal = %+v, %v, asked %+v", stats, err, projector.ensured)
	}
	row, err := desk.repository.GetAttendanceProjection(t.Context(), entryID)
	if err != nil || row.State != competios.AttendanceProjectionRevokePending {
		t.Fatalf("row after a withdrawal = %+v, %v", row, err)
	}
	// A repeated submission does not queue the Entry again.
	if _, err = desk.registration.SubmitEventRegistration(t.Context(), participantCaller(), command); err != nil {
		t.Fatal(err)
	}
	view, err := desk.attendance.RequestAttendanceRevocation(t.Context(), organiser, desk.event.ID, entryID)
	if err != nil || view.State != competios.AttendanceProjectionRevokePending || view.EntryID != entryID {
		t.Fatalf("repeated revocation = %+v, %v", view, err)
	}
	if _, err = desk.attendance.RequestAttendanceRevocation(t.Context(), organiser, desk.event.ID, "ent-unknown"); !errors.Is(err, competios.ErrAttendanceProjectionMissing) {
		t.Fatalf("revocation of an unknown Entry: %v", err)
	}
	if _, err = desk.attendance.PublicEventAttendanceCounts(t.Context(), "evt-unknown"); !errors.Is(err, competios.ErrEventNotFound) {
		t.Fatalf("counts of an unknown Event: %v", err)
	}
	desk.authorizer.denied = true
	if _, err = desk.attendance.OrganiserEventAttendance(t.Context(), organiser, desk.event.ID); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("attendance for a stranger: %v", err)
	}
	if _, err = desk.attendance.RequestAttendanceRevocation(t.Context(), organiser, desk.event.ID, entryID); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Fatalf("revocation by a stranger: %v", err)
	}
}

func TestAttendanceAnswersAreCheckedAndSorted(t *testing.T) {
	t.Parallel()
	projector := &attendanceProjector{status: "https://rsvp.example/token"}
	desk := newRegistrationDesk(t, nil, projector)
	var entries []competios.EntryID
	for _, commandID := range []string{"reg-1", "reg-2"} {
		command := desk.command(commandID, desk.free)
		account := competios.AccountID("acc-" + commandID)
		command.ApplicantAccountID, command.Selections[0].ParticipantID = account, competios.ParticipantID(account)
		outcome, err := desk.registration.SubmitEventRegistration(t.Context(), contract4competios.CallerContext{
			Principal: contract4competios.NewAuthenticatedPrincipal(contract4competios.ActorID(account))}, command)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, outcome.Receipt.Children[0].Outcome.EntryID)
	}
	if stats, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10); !errors.Is(err, competios.ErrInvalidAttendanceProjection) || stats.Delivered != 0 {
		t.Fatalf("an answer with a link = %+v, %v", stats, err)
	}
	projector.status = "invited"
	if stats, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10); err != nil || stats.Delivered != 2 {
		t.Fatalf("delivery = %+v, %v", stats, err)
	}
	// A Competition that lost the Entry has nobody to invite.
	store := &staleReadRepository{Repository: desk.repository}
	desk.connect(t, desk.repository, reversedRows{desk.repository}, store, nil, projector)
	views, err := desk.attendance.OrganiserEventAttendance(t.Context(), eventDeskCaller(), desk.event.ID)
	if err != nil || len(views) != 2 || views[0].EntryID >= views[1].EntryID ||
		!slices.Contains(entries, views[0].EntryID) {
		t.Fatalf("attendance = %+v, %v", views, err)
	}
	store.read = func(competition *competios.Competition) { competition.Entries = nil }
	if _, err = desk.attendance.RequestAttendanceRevocation(t.Context(), eventDeskCaller(), desk.event.ID, entries[0]); err != nil {
		t.Fatal(err)
	}
	if stats, err := desk.attendance.ProjectPendingAttendance(t.Context(), 10); err != nil || stats.Revoked != 1 ||
		projector.revoked[0].EntryID != entries[0] || projector.revoked[0].ParticipantID != "" {
		t.Fatalf("revocation of a lost Entry = %+v, %v, asked %+v", stats, err, projector.revoked)
	}
}

// reversedRows lists attendance rows last to first.
type reversedRows struct {
	competios.EventRegistrationRepository
}

func (r reversedRows) ListEventAttendanceProjections(ctx context.Context, id competios.EventID) ([]competios.AttendanceProjectionRecord, error) {
	rows, err := r.EventRegistrationRepository.ListEventAttendanceProjections(ctx, id)
	slices.Reverse(rows)
	return rows, err
}

// unversionedTournaments loses the version of the Tournaments it returns.
type unversionedTournaments struct {
	competios.EventRepository
}

func (u unversionedTournaments) GetTournament(ctx context.Context, id competios.TournamentID) (competios.TournamentRecord, error) {
	record, err := u.EventRepository.GetTournament(ctx, id)
	record.Tournament.Version = 0
	return record, err
}

func TestBookOnlineAnswersNameTheTournamentVersion(t *testing.T) {
	t.Parallel()
	expires := serviceTestNow.Add(time.Hour)
	desk := newRegistrationDesk(t, &bookOnlineRegistrar{state: contract4competios.ParticipationPaymentHeld, expiresAt: &expires}, nil)
	child := desk.submitPaid(t, "reg-paid")
	desk.connect(t, unversionedTournaments{desk.repository}, desk.repository, desk.repository, nil, nil)
	if _, err := desk.registration.ValidateBookOnlineEntry(t.Context(), desk.validationRequest()); !errors.Is(err, competios.ErrInvalidRegistrationCommand) {
		t.Errorf("validation without a version: %v", err)
	}
	if _, err := desk.registration.ValidateBookOnlineEntryCancellation(t.Context(), desk.cancellationRequest(child)); !errors.Is(err, competios.ErrInvalidRegistrationCommand) {
		t.Errorf("cancellation without a version: %v", err)
	}
}
