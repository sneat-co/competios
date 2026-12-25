package competiostest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type EventRegistrationRepositoryFactory func() competios.EventRegistrationRepository

// CheckEventRegistrationRepository runs every registration persistence
// invariant against one implementation. Memory and Firestore run the identical
// suite because the rules that matter here — a succeeded child is final, a
// paid attempt cannot be un-paid, a delivered invitation cannot be re-opened —
// are the ones a race or a duplicate delivery attacks, and an implementation
// that enforces them only in memory would fail exactly where it counts.
func CheckEventRegistrationRepository(factory EventRegistrationRepositoryFactory) []error {
	return runChecks(factory, eventRegistrationRepositoryChecks...)
}

var eventRegistrationRepositoryChecks = []func(competios.EventRegistrationRepository) []error{
	checkRegistrationReceiptIdempotency,
	checkRegistrationSelectionConflict,
	checkRegistrationChildIsolation,
	checkRegistrationSucceededChildIsFinal,
	checkRegistrationReceiptScoping,
	checkPaidAttemptMonotonicity,
	checkPaidAttemptBookingIndex,
	checkAttendanceOutboxDrain,
	checkAttendanceDeliveredIsNotReopened,
	checkAttendancePrivacyFence,
	checkRegistrationLookupMisses,
	checkRegistrationReadsDoNotAlias,
	checkRegistrationListOrder,
	checkRegistrationRefusals,
}

// checkRegistrationReceiptIdempotency proves the umbrella receipt is written
// once. The second identical submit is the ordinary case — a participant
// refreshing the page — and it must resume rather than create.
func checkRegistrationReceiptIdempotency(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	receipt := fixture.receipt("reg-idempotent", "evt-registration", "acc-participant", []string{"free", "paid"}, []int64{0, 2500})
	first, created, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil || !created {
		return []error{fmt.Errorf("first ensure = (created=%v, %v)", created, err)}
	}
	var violations []error
	if len(first.Children) != 2 || first.Children[0].Plan.TournamentID > first.Children[1].Plan.TournamentID {
		violations = append(violations, fmt.Errorf("children are not stored in ascending Tournament order: %+v", first.Children))
	}
	second, created, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil || created {
		violations = append(violations, fmt.Errorf("resubmit = (created=%v, %v), want (false, nil)", created, err))
	}
	if !competios.EventRegistrationReceiptsEqual(first, second) {
		violations = append(violations, fmt.Errorf("resubmit returned a different receipt: %+v vs %+v", first, second))
	}
	loaded, err := repository.GetEventRegistrationReceipt(ctx, receipt.CommandID)
	if err != nil || !competios.EventRegistrationReceiptsEqual(first, loaded) {
		violations = append(violations, fmt.Errorf("get after ensure = (%+v, %v)", loaded, err))
	}
	return violations
}

// checkRegistrationSelectionConflict is the AC's fail-closed rule. Reusing one
// umbrella command ID for a different selection must not merge into the stored
// receipt, because the new selection would inherit the old one's succeeded
// children and the participant would be told they registered for something
// they never chose.
func checkRegistrationSelectionConflict(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	original := fixture.receipt("reg-conflict", "evt-registration", "acc-participant", []string{"free"}, []int64{0})
	if _, _, err := repository.EnsureEventRegistrationReceipt(ctx, original); err != nil {
		return []error{fmt.Errorf("seed ensure: %w", err)}
	}
	var violations []error
	changed := fixture.receipt("reg-conflict", "evt-registration", "acc-participant", []string{"other"}, []int64{0})
	if _, _, err := repository.EnsureEventRegistrationReceipt(ctx, changed); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("changed selection under the same command ID = %v, want ErrCommandConflict", err))
	}
	// A different account reusing the ID is the same conflict: the receipt
	// carries the payer authority, so adopting it would move who pays.
	hijacked := competios.CloneEventRegistrationReceipt(original)
	hijacked.ApplicantAccountID = "acc-other"
	if _, _, err := repository.EnsureEventRegistrationReceipt(ctx, hijacked); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("foreign account under the same command ID = %v, want ErrCommandConflict", err))
	}
	stored, err := repository.GetEventRegistrationReceipt(ctx, original.CommandID)
	if err != nil || !competios.EventRegistrationReceiptsEqual(stored, original) {
		violations = append(violations, fmt.Errorf("refused conflicts must leave the stored receipt untouched: (%+v, %v)", stored, err))
	}
	return violations
}

// checkRegistrationChildIsolation proves partial success is real. Advancing
// the free child must not disturb the paid one, which is still waiting on a
// checkout that may complete minutes later.
func checkRegistrationChildIsolation(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	receipt := fixture.receipt("reg-partial", "evt-registration", "acc-participant", []string{"free", "paid"}, []int64{0, 2500})
	stored, _, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil {
		return []error{fmt.Errorf("seed ensure: %w", err)}
	}
	free, paid := stored.Children[0], stored.Children[1]
	var violations []error
	updated, err := repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, free.Plan.TournamentID,
		fixture.succeeded(free.Plan.ProposedEntryID, fixture.now.Add(time.Second)))
	if err != nil {
		return []error{fmt.Errorf("record free child: %w", err)}
	}
	settled, found := updated.Child(free.Plan.TournamentID)
	if !found || settled.Outcome.Status != competios.RegistrationChildSucceeded {
		violations = append(violations, fmt.Errorf("free child did not succeed: %+v", settled.Outcome))
	}
	untouched, found := updated.Child(paid.Plan.TournamentID)
	if !found || untouched.Outcome != paid.Outcome || updated.Complete() || updated.Succeeded() {
		violations = append(violations, fmt.Errorf("recording one child disturbed or settled the other: %+v want %+v", untouched.Outcome, paid.Outcome))
	}
	// The paid child then reaches its own answer without re-touching the free
	// one, which is the whole shape of a resumed partial registration.
	final, err := repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, paid.Plan.TournamentID,
		fixture.failed("payment-abandoned", fixture.now.Add(2*time.Second)))
	if err != nil {
		return append(violations, fmt.Errorf("record paid child: %w", err))
	}
	if !final.Complete() || final.Succeeded() {
		violations = append(violations, fmt.Errorf("one succeeded and one failed child = complete but not succeeded, got %+v", final))
	}
	if survivor, ok := final.Child(free.Plan.TournamentID); !ok || survivor.Outcome.Status != competios.RegistrationChildSucceeded {
		violations = append(violations, fmt.Errorf("the succeeded child did not survive its sibling's failure: %+v", survivor.Outcome))
	}
	if _, err = repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, "trn-not-in-this-receipt",
		fixture.failed("nope", fixture.now)); !errors.Is(err, competios.ErrRegistrationNotFound) {
		violations = append(violations, fmt.Errorf("outcome for an unselected Tournament = %v, want ErrRegistrationNotFound", err))
	}
	return violations
}

// checkRegistrationSucceededChildIsFinal is the anti-duplication rule a resume
// depends on. Once a child created an Entry, no later pass — a retry, a late
// webhook, a second worker — may walk it back or re-point it at another Entry.
func checkRegistrationSucceededChildIsFinal(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	receipt := fixture.receipt("reg-final", "evt-registration", "acc-participant", []string{"free"}, []int64{0})
	stored, _, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil {
		return []error{fmt.Errorf("seed ensure: %w", err)}
	}
	child := stored.Children[0]
	success := fixture.succeeded(child.Plan.ProposedEntryID, fixture.now.Add(time.Second))
	if _, err = repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, child.Plan.TournamentID, success); err != nil {
		return []error{fmt.Errorf("record success: %w", err)}
	}
	var violations []error
	for name, attempt := range map[string]competios.RegistrationChildOutcome{
		"failure":     fixture.failed("late-failure", fixture.now.Add(2*time.Second)),
		"in-progress": {Status: competios.RegistrationChildInProgress, Phase: competios.RegistrationPhaseHoldActive, UpdatedAt: fixture.now.Add(2 * time.Second)},
		"other-entry": fixture.succeeded("ent-somebody-else", fixture.now.Add(2*time.Second)),
	} {
		if _, err = repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, child.Plan.TournamentID, attempt); !errors.Is(err, competios.ErrRegistrationOutcomeFinal) {
			violations = append(violations, fmt.Errorf("walking a succeeded child back to %s = %v, want ErrRegistrationOutcomeFinal", name, err))
		}
	}
	// Replaying the identical success is not a walk-back; a duplicate trusted
	// confirmation must converge rather than fail.
	replayed, err := repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, child.Plan.TournamentID, success)
	if err != nil {
		violations = append(violations, fmt.Errorf("replaying the identical success = %v, want nil", err))
	} else if settled, ok := replayed.Child(child.Plan.TournamentID); !ok || settled.Outcome.EntryID != child.Plan.ProposedEntryID {
		violations = append(violations, fmt.Errorf("replay changed the Entry: %+v", settled.Outcome))
	}
	return violations
}

func checkRegistrationReceiptScoping(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	mine := fixture.receipt("reg-mine", "evt-registration", "acc-participant", []string{"free"}, []int64{0})
	theirs := fixture.receipt("reg-theirs", "evt-registration", "acc-somebody-else", []string{"paid"}, []int64{2500})
	for _, seed := range []competios.EventRegistrationReceipt{mine, theirs} {
		if _, _, err := repository.EnsureEventRegistrationReceipt(ctx, seed); err != nil {
			return []error{fmt.Errorf("seed ensure: %w", err)}
		}
	}
	var violations []error
	listed, err := repository.ListEventRegistrationReceipts(ctx, "evt-registration", "acc-participant")
	if err != nil {
		return []error{fmt.Errorf("list: %w", err)}
	}
	if len(listed) != 1 || listed[0].CommandID != mine.CommandID {
		violations = append(violations, fmt.Errorf("listing one account returned %d receipts: %+v", len(listed), listed))
	}
	other, err := repository.ListEventRegistrationReceipts(ctx, "evt-other-event", "acc-participant")
	if err != nil || len(other) != 0 {
		violations = append(violations, fmt.Errorf("listing another Event = (%d receipts, %v), want (0, nil)", len(other), err))
	}
	return violations
}

// checkPaidAttemptMonotonicity is the money rule. Bookius owns the payment,
// but Competios stores its projection, and that projection must never be able
// to travel backwards: an un-paid paid attempt or a resurrected refund is how
// a duplicate webhook turns into a second Entry or a lost refund obligation.
func checkPaidAttemptMonotonicity(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	expires := fixture.now.Add(15 * time.Minute)
	held := fixture.attempt("hold", "reg-paid", contract4competios.ParticipationPaymentHeld, &expires)
	stored, created, err := repository.PutPaidParticipationAttempt(ctx, held)
	if err != nil || !created {
		return []error{fmt.Errorf("first put = (created=%v, %v)", created, err)}
	}
	var violations []error
	read, err := repository.GetPaidParticipationAttempt(ctx, held.AttemptID)
	if err != nil || stored.State != contract4competios.ParticipationPaymentHeld || read.State != stored.State {
		violations = append(violations, fmt.Errorf("stored state = %q, read = (%q, %v)", stored.State, read.State, err))
	}
	paid := held
	paid.State, paid.ExpiresAt = contract4competios.ParticipationPaymentPaid, nil
	if _, created, err = repository.PutPaidParticipationAttempt(ctx, paid); err != nil || created {
		violations = append(violations, fmt.Errorf("settling a held attempt = (created=%v, %v)", created, err))
	}
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, held); !errors.Is(err, competios.ErrRegistrationOutcomeFinal) {
		violations = append(violations, fmt.Errorf("un-paying a paid attempt = %v, want ErrRegistrationOutcomeFinal", err))
	}
	refunded := paid
	refunded.State = contract4competios.ParticipationPaymentRefunded
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, refunded); err != nil {
		violations = append(violations, fmt.Errorf("refunding a paid attempt = %v, want nil", err))
	}
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, paid); !errors.Is(err, competios.ErrRegistrationOutcomeFinal) {
		violations = append(violations, fmt.Errorf("re-paying a refunded attempt = %v, want ErrRegistrationOutcomeFinal", err))
	}
	// An expired hold is the late-payment case: it may be closed out as a
	// refund and never reopened as a payment.
	expired := fixture.attempt("expired", "reg-paid", contract4competios.ParticipationPaymentExpired, nil)
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, expired); err != nil {
		return append(violations, fmt.Errorf("seed expired attempt: %w", err))
	}
	reopened := expired
	reopened.State = contract4competios.ParticipationPaymentPaid
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, reopened); !errors.Is(err, competios.ErrRegistrationOutcomeFinal) {
		violations = append(violations, fmt.Errorf("paying an expired hold = %v, want ErrRegistrationOutcomeFinal", err))
	}
	closedOut := expired
	closedOut.State = contract4competios.ParticipationPaymentRefunded
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, closedOut); err != nil {
		violations = append(violations, fmt.Errorf("refunding an expired hold = %v, want nil", err))
	}
	return violations
}

// checkPaidAttemptBookingIndex proves the reverse lookup a cancellation needs.
// Bookius cancels with a booking reference and nothing else, so that reference
// must resolve to exactly one attempt and must never be claimable by a second.
func checkPaidAttemptBookingIndex(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	expires := fixture.now.Add(15 * time.Minute)
	attempt := fixture.attempt("booking", "reg-booking", contract4competios.ParticipationPaymentHeld, &expires)
	if _, _, err := repository.PutPaidParticipationAttempt(ctx, attempt); err != nil {
		return []error{fmt.Errorf("seed attempt: %w", err)}
	}
	var violations []error
	byBooking, err := repository.GetPaidParticipationAttemptByBooking(ctx, attempt.BookingReference)
	if err != nil || byBooking.AttemptID != attempt.AttemptID {
		violations = append(violations, fmt.Errorf("lookup by booking = (%+v, %v)", byBooking, err))
	}
	imposter := attempt
	imposter.AttemptID = "att-imposter"
	if _, _, err = repository.PutPaidParticipationAttempt(ctx, imposter); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("a second attempt claiming one booking = %v, want ErrCommandConflict", err))
	}
	return violations
}

// checkAttendanceOutboxDrain walks one row through the whole outbox lifecycle,
// which is the only place a Competios row and an Eventius invitation meet.
func checkAttendanceOutboxDrain(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	record := fixture.attendance("drain", "reg-attendance", fixture.now)
	enqueued, created, err := repository.EnqueueAttendanceProjection(ctx, record)
	if err != nil || !created {
		return []error{fmt.Errorf("first enqueue = (created=%v, %v)", created, err)}
	}
	var violations []error
	if enqueued.State != competios.AttendanceProjectionPending {
		violations = append(violations, fmt.Errorf("enqueued state = %q", enqueued.State))
	}
	// A registration retry re-enqueues the same intention. It repairs a lost
	// row and must not duplicate or reset a present one.
	if _, created, err = repository.EnqueueAttendanceProjection(ctx, record); err != nil || created {
		violations = append(violations, fmt.Errorf("re-enqueue = (created=%v, %v), want (false, nil)", created, err))
	}
	pending, err := repository.ListPendingAttendanceProjections(ctx, 10)
	if err != nil || len(pending) != 1 || pending[0].EntryID != record.EntryID {
		violations = append(violations, fmt.Errorf("pending list = (%+v, %v)", pending, err))
	}
	delivered, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionDelivered,
		fixture.projection("drain", "invited"), fixture.now.Add(time.Second))
	if err != nil || delivered.State != competios.AttendanceProjectionDelivered || delivered.Projection.Status != "invited" {
		violations = append(violations, fmt.Errorf("settle delivered = (%+v, %v)", delivered, err))
	}
	drained, err := repository.ListPendingAttendanceProjections(ctx, 10)
	if err != nil || len(drained) != 0 {
		violations = append(violations, fmt.Errorf("a delivered row is still pending work: (%+v, %v)", drained, err))
	}
	// Eventius owns the RSVP answer, so a delivered row's status keeps moving
	// for as long as the participant keeps changing their mind.
	answered, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionDelivered,
		fixture.projection("drain", "accepted"), fixture.now.Add(2*time.Second))
	if err != nil || answered.Projection.Status != "accepted" {
		violations = append(violations, fmt.Errorf("rSVP answer update = (%+v, %v)", answered, err))
	}
	revoking, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionRevokePending,
		answered.Projection, fixture.now.Add(3*time.Second))
	if err != nil || revoking.State != competios.AttendanceProjectionRevokePending {
		violations = append(violations, fmt.Errorf("settle revoke-pending = (%+v, %v)", revoking, err))
	}
	requeued, err := repository.ListPendingAttendanceProjections(ctx, 10)
	if err != nil || len(requeued) != 1 || requeued[0].State != competios.AttendanceProjectionRevokePending {
		violations = append(violations, fmt.Errorf("revoke-pending is not drainable work: (%+v, %v)", requeued, err))
	}
	revoked, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionRevoked,
		answered.Projection, fixture.now.Add(4*time.Second))
	if err != nil || revoked.State != competios.AttendanceProjectionRevoked {
		violations = append(violations, fmt.Errorf("settle revoked = (%+v, %v)", revoked, err))
	}
	listed, err := repository.ListEventAttendanceProjections(ctx, record.EventID)
	if err != nil || len(listed) != 1 {
		violations = append(violations, fmt.Errorf("list by Event = (%+v, %v)", listed, err))
	}
	return violations
}

// checkAttendanceDeliveredIsNotReopened protects the one thing Competios must
// never do to Eventius: invite the same Entry twice because a registration was
// retried after the invitation already went out.
func checkAttendanceDeliveredIsNotReopened(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	record := fixture.attendance("settled", "reg-attendance", fixture.now)
	if _, _, err := repository.EnqueueAttendanceProjection(ctx, record); err != nil {
		return []error{fmt.Errorf("seed enqueue: %w", err)}
	}
	if _, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionDelivered,
		fixture.projection("settled", "invited"), fixture.now.Add(time.Second)); err != nil {
		return []error{fmt.Errorf("seed delivery: %w", err)}
	}
	var violations []error
	reopened, created, err := repository.EnqueueAttendanceProjection(ctx, record)
	if err != nil || created {
		violations = append(violations, fmt.Errorf("re-enqueue after delivery = (created=%v, %v), want (false, nil)", created, err))
	}
	if reopened.State != competios.AttendanceProjectionDelivered {
		violations = append(violations, fmt.Errorf("re-enqueue reopened a delivered invitation: state = %q", reopened.State))
	}
	if _, err = repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionPending,
		competios.AttendanceProjection{}, fixture.now.Add(2*time.Second)); !errors.Is(err, competios.ErrInvalidAttendanceProjection) {
		violations = append(violations, fmt.Errorf("settling a delivered row back to pending = %v, want ErrInvalidAttendanceProjection", err))
	}
	// A row keyed to one Entry may not be re-pointed at another registration:
	// that would reassign an invitation nobody revoked.
	moved := record
	moved.RegistrationCommandID = "reg-somebody-else"
	if _, _, err = repository.EnqueueAttendanceProjection(ctx, moved); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("re-keying an attendance row = %v, want ErrCommandConflict", err))
	}
	return violations
}

// checkAttendancePrivacyFence proves Competios structurally cannot store RSVP
// authority. A URL, a signed token or an email address is refused by the
// repository, so no adapter bug can turn a Competios read into a way to answer
// somebody else's invitation.
func checkAttendancePrivacyFence(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	record := fixture.attendance("privacy", "reg-attendance", fixture.now)
	if _, _, err := repository.EnqueueAttendanceProjection(ctx, record); err != nil {
		return []error{fmt.Errorf("seed enqueue: %w", err)}
	}
	var violations []error
	// A pending row has no answer yet, so carrying a projection is already a
	// sign somebody wrote through the outbox rather than through delivery.
	premature := fixture.attendance("premature", "reg-attendance", fixture.now)
	premature.Projection = fixture.projection("premature", "invited")
	if _, _, err := repository.EnqueueAttendanceProjection(ctx, premature); !errors.Is(err, competios.ErrInvalidAttendanceProjection) {
		violations = append(violations, fmt.Errorf("enqueueing a pending row with an answer = %v, want ErrInvalidAttendanceProjection", err))
	}
	for name, unsafe := range map[string]competios.AttendanceProjection{
		"rsvp url":      {EventReference: "https://eventius.example/rsvp?token=abc123", Status: "invited"},
		"signed token":  {EventReference: "evn-privacy", InvitationReference: "eyJhbGciOiJIUzI1NiJ9.payload.signature", Status: "invited"},
		"email address": {EventReference: "evn-privacy", InvitationReference: "participant@example.com", Status: "invited"},
		"status phrase": {EventReference: "evn-privacy", Status: "invited, reply to participant@example.com"},
		"upper status":  {EventReference: "evn-privacy", Status: "Accepted"},
		"absent answer": {EventReference: "evn-privacy", Status: ""},
		"absent invite": {EventReference: "", Status: "invited"},
	} {
		if _, err := repository.SettleAttendanceProjection(ctx, record.EntryID, competios.AttendanceProjectionDelivered,
			unsafe, fixture.now.Add(time.Second)); !errors.Is(err, competios.ErrInvalidAttendanceProjection) {
			violations = append(violations, fmt.Errorf("storing a projection carrying a %s = %v, want ErrInvalidAttendanceProjection", name, err))
		}
	}
	stored, err := repository.GetAttendanceProjection(ctx, record.EntryID)
	if err != nil || stored.State != competios.AttendanceProjectionPending || stored.Projection.EventReference != "" {
		violations = append(violations, fmt.Errorf("refused projections must leave the row pending and empty: (%+v, %v)", stored, err))
	}
	return violations
}

func checkRegistrationLookupMisses(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	var violations []error
	if _, err := repository.GetEventRegistrationReceipt(ctx, "reg-never-written"); !errors.Is(err, competios.ErrRegistrationNotFound) {
		violations = append(violations, fmt.Errorf("missing receipt = %v, want ErrRegistrationNotFound", err))
	}
	if _, err := repository.RecordRegistrationChildOutcome(ctx, "reg-never-written", "trn-free",
		newRegistrationFixture().failed("nope", newRegistrationFixture().now)); !errors.Is(err, competios.ErrRegistrationNotFound) {
		violations = append(violations, fmt.Errorf("outcome on a missing receipt = %v, want ErrRegistrationNotFound", err))
	}
	if _, err := repository.GetPaidParticipationAttempt(ctx, "att-never-written"); !errors.Is(err, competios.ErrRegistrationAttemptNotFound) {
		violations = append(violations, fmt.Errorf("missing attempt = %v, want ErrRegistrationAttemptNotFound", err))
	}
	if _, err := repository.GetPaidParticipationAttemptByBooking(ctx, "bkg-never-written"); !errors.Is(err, competios.ErrRegistrationAttemptNotFound) {
		violations = append(violations, fmt.Errorf("missing booking = %v, want ErrRegistrationAttemptNotFound", err))
	}
	if _, err := repository.GetAttendanceProjection(ctx, "ent-never-written"); !errors.Is(err, competios.ErrAttendanceProjectionMissing) {
		violations = append(violations, fmt.Errorf("missing attendance row = %v, want ErrAttendanceProjectionMissing", err))
	}
	if _, err := repository.SettleAttendanceProjection(ctx, "ent-never-written", competios.AttendanceProjectionDelivered,
		newRegistrationFixture().projection("ghost", "invited"), newRegistrationFixture().now); !errors.Is(err, competios.ErrAttendanceProjectionMissing) {
		violations = append(violations, fmt.Errorf("settling a missing row = %v, want ErrAttendanceProjectionMissing", err))
	}
	return violations
}

// checkRegistrationReadsDoNotAlias proves a returned receipt is a copy. A
// caller editing what it was handed must not be able to reach into storage and
// change an outcome nobody re-validated.
func checkRegistrationReadsDoNotAlias(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	receipt := fixture.receipt("reg-alias", "evt-registration", "acc-participant", []string{"free"}, []int64{0})
	stored, _, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil {
		return []error{fmt.Errorf("seed ensure: %w", err)}
	}
	stored.Children[0].Outcome.Status = competios.RegistrationChildSucceeded
	stored.Children[0].Plan.DisplayName = "caller-mutation"
	reloaded, err := repository.GetEventRegistrationReceipt(ctx, receipt.CommandID)
	if err != nil {
		return []error{fmt.Errorf("reload: %w", err)}
	}
	var violations []error
	if reloaded.Children[0].Outcome.Status != competios.RegistrationChildInProgress ||
		reloaded.Children[0].Plan.DisplayName == "caller-mutation" {
		violations = append(violations, fmt.Errorf("a returned receipt aliases storage: %+v", reloaded.Children[0]))
	}
	return violations
}

// checkRegistrationListOrder proves that lists answer in a stable order, scoped
// to the Event, and that a bounded outbox pass starts with the oldest intention.
func checkRegistrationListOrder(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	for _, commandID := range []string{"reg-c", "reg-a", "reg-b"} {
		receipt := fixture.receipt(commandID, "evt-registration", "acc-participant", []string{"free"}, []int64{0})
		if _, _, err := repository.EnsureEventRegistrationReceipt(ctx, receipt); err != nil {
			return []error{fmt.Errorf("order seed %s: %w", commandID, err)}
		}
	}
	elsewhere := fixture.attendance("elsewhere", "reg-order", fixture.now)
	elsewhere.EventID = "evt-elsewhere"
	for _, record := range []competios.AttendanceProjectionRecord{
		fixture.attendance("newest", "reg-order", fixture.now.Add(time.Minute)),
		fixture.attendance("oldest-b", "reg-order", fixture.now.Add(-time.Minute)),
		fixture.attendance("oldest-a", "reg-order", fixture.now.Add(-time.Minute)),
		elsewhere,
	} {
		if _, _, err := repository.EnqueueAttendanceProjection(ctx, record); err != nil {
			return []error{fmt.Errorf("order seed %s: %w", record.EntryID, err)}
		}
	}
	entries := func(records []competios.AttendanceProjectionRecord, err error) string {
		names := make([]string, 0, len(records))
		for _, record := range records {
			names = append(names, string(record.EntryID))
		}
		return fmt.Sprint(names, err)
	}
	receipts, err := repository.ListEventRegistrationReceipts(ctx, "evt-registration", "acc-participant")
	commands := make([]string, 0, len(receipts))
	for _, receipt := range receipts {
		commands = append(commands, receipt.CommandID)
	}
	var violations []error
	for _, list := range []struct{ name, got, want string }{
		{"receipts", fmt.Sprint(commands, err), "[reg-a reg-b reg-c] <nil>"},
		{"bounded outbox pass", entries(repository.ListPendingAttendanceProjections(ctx, 2)), "[ent-oldest-a ent-oldest-b] <nil>"},
		{"unbounded outbox pass", entries(repository.ListPendingAttendanceProjections(ctx, 0)), "[ent-oldest-a ent-oldest-b ent-elsewhere ent-newest] <nil>"},
		{"attendance of the Event", entries(repository.ListEventAttendanceProjections(ctx, "evt-registration")), "[ent-newest ent-oldest-a ent-oldest-b] <nil>"},
	} {
		if list.got != list.want {
			violations = append(violations, fmt.Errorf("%s = %s, want %s", list.name, list.got, list.want))
		}
	}
	return violations
}

// checkRegistrationRefusals proves that malformed records and lookups are
// refused before they reach storage.
func checkRegistrationRefusals(repository competios.EventRegistrationRepository) []error {
	ctx := context.Background()
	fixture := newRegistrationFixture()
	receipt := fixture.receipt("reg-refused", "evt-registration", "acc-participant", []string{"free"}, []int64{0})
	return checkRefusals([]refusal{
		{"receipt without children", competios.ErrInvalidRegistrationCommand, func() error {
			receipt.Children = nil
			_, _, err := repository.EnsureEventRegistrationReceipt(ctx, receipt)
			return err
		}},
		{"unknown outcome", competios.ErrInvalidRegistrationCommand, func() error {
			_, err := repository.RecordRegistrationChildOutcome(ctx, receipt.CommandID, "trn-free", competios.RegistrationChildOutcome{Status: "unknown"})
			return err
		}},
		{"receipts of no account", competios.ErrInvalidRegistrationCommand, func() error {
			_, err := repository.ListEventRegistrationReceipts(ctx, "evt-registration", "")
			return err
		}},
		{"receipts of no Event", competios.ErrInvalidRegistrationCommand, func() error {
			_, err := repository.ListEventRegistrationReceipts(ctx, "", "acc-participant")
			return err
		}},
		{"attempt without a price", competios.ErrInvalidRegistrationCommand, func() error {
			attempt := fixture.attempt("refused", "reg-refused", contract4competios.ParticipationPaymentPaid, nil)
			attempt.Price = competios.ParticipationPrice{}
			_, _, err := repository.PutPaidParticipationAttempt(ctx, attempt)
			return err
		}},
		{"attendance of no Event", competios.ErrInvalidAttendanceProjection, func() error {
			_, err := repository.ListEventAttendanceProjections(ctx, "")
			return err
		}},
		{"receipt after refused commands", competios.ErrRegistrationNotFound, func() error {
			_, err := repository.GetEventRegistrationReceipt(ctx, receipt.CommandID)
			return err
		}},
		{"attempt after refused commands", competios.ErrRegistrationAttemptNotFound, func() error {
			_, err := repository.GetPaidParticipationAttempt(ctx, "att-refused")
			return err
		}},
	})
}
