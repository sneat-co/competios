package memoryrepo

import (
	"context"
	"sort"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// registrationState holds the umbrella receipts, the paid attempt projections
// and the attendance outbox. The booking index is what makes a cancellation
// arriving with only a booking reference resolvable, and keeping it beside the
// attempts rather than deriving it on read is what keeps two attempts from
// quietly claiming one booking.
type registrationState struct {
	receipts          map[string]competios.EventRegistrationReceipt
	attempts          map[competios.ParticipationPaymentAttemptID]competios.PaidParticipationAttempt
	attemptsByBooking map[competios.BookingReference]competios.ParticipationPaymentAttemptID
	attendance        map[competios.EntryID]competios.AttendanceProjectionRecord
}

func newRegistrationState() registrationState {
	return registrationState{
		receipts:          make(map[string]competios.EventRegistrationReceipt),
		attempts:          make(map[competios.ParticipationPaymentAttemptID]competios.PaidParticipationAttempt),
		attemptsByBooking: make(map[competios.BookingReference]competios.ParticipationPaymentAttemptID),
		attendance:        make(map[competios.EntryID]competios.AttendanceProjectionRecord),
	}
}

var _ competios.EventRegistrationRepository = (*Repository)(nil)

// EnsureEventRegistrationReceipt writes the umbrella receipt once. A resumed
// submit finds the stored one and is told it created nothing; a reused command
// ID carrying a different selection is refused rather than merged, because the
// second selection would otherwise inherit the first one's succeeded children.
func (r *Repository) EnsureEventRegistrationReceipt(
	_ context.Context,
	receipt competios.EventRegistrationReceipt,
) (competios.EventRegistrationReceipt, bool, error) {
	if err := competios.ValidateEventRegistrationReceipt(receipt); err != nil {
		return competios.EventRegistrationReceipt{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if stored, exists := r.registrations.receipts[receipt.CommandID]; exists {
		if !sameRegistrationCommand(stored, receipt) {
			return competios.EventRegistrationReceipt{}, false, competios.ErrCommandConflict
		}
		return competios.CloneEventRegistrationReceipt(stored), false, nil
	}
	r.registrations.receipts[receipt.CommandID] = competios.CloneEventRegistrationReceipt(receipt)
	return competios.CloneEventRegistrationReceipt(receipt), true, nil
}

func (r *Repository) GetEventRegistrationReceipt(_ context.Context, commandID string) (competios.EventRegistrationReceipt, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.registrations.receipts[commandID]
	if !exists {
		return competios.EventRegistrationReceipt{}, competios.ErrRegistrationNotFound
	}
	return competios.CloneEventRegistrationReceipt(stored), nil
}

// ListEventRegistrationReceipts answers for exactly one account. Scoping here
// rather than in the caller means no reader can accidentally list another
// participant's registrations for an Event they can both see.
func (r *Repository) ListEventRegistrationReceipts(
	_ context.Context,
	eventID competios.EventID,
	account competios.AccountID,
) ([]competios.EventRegistrationReceipt, error) {
	if competios.ValidateEventID(eventID) != nil || account == "" {
		return nil, competios.ErrInvalidRegistrationCommand
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]competios.EventRegistrationReceipt, 0, len(r.registrations.receipts))
	for _, stored := range r.registrations.receipts {
		if stored.EventID != eventID || stored.ApplicantAccountID != account {
			continue
		}
		result = append(result, competios.CloneEventRegistrationReceipt(stored))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CommandID < result[j].CommandID })
	return result, nil
}

// RecordRegistrationChildOutcome advances exactly one child. Every other child
// is left byte-identical, which is what lets a paid child keep progressing
// long after its free sibling reached a final answer.
func (r *Repository) RecordRegistrationChildOutcome(
	_ context.Context,
	commandID string,
	tournamentID competios.TournamentID,
	outcome competios.RegistrationChildOutcome,
) (competios.EventRegistrationReceipt, error) {
	if err := competios.ValidateRegistrationChildOutcome(outcome); err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.registrations.receipts[commandID]
	if !exists {
		return competios.EventRegistrationReceipt{}, competios.ErrRegistrationNotFound
	}
	updated := competios.CloneEventRegistrationReceipt(stored)
	found := false
	for index, child := range updated.Children {
		if child.Plan.TournamentID != tournamentID {
			continue
		}
		if err := competios.ValidateRegistrationOutcomeTransition(child.Outcome, outcome); err != nil {
			return competios.EventRegistrationReceipt{}, err
		}
		updated.Children[index].Outcome = outcome
		found = true
		break
	}
	if !found {
		return competios.EventRegistrationReceipt{}, competios.ErrRegistrationNotFound
	}
	if outcome.UpdatedAt.After(updated.UpdatedAt) {
		updated.UpdatedAt = outcome.UpdatedAt
	}
	if err := competios.ValidateEventRegistrationReceipt(updated); err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	r.registrations.receipts[commandID] = competios.CloneEventRegistrationReceipt(updated)
	return competios.CloneEventRegistrationReceipt(updated), nil
}

// PutPaidParticipationAttempt stores the safe projection of one Bookius
// attempt. The transition rule refuses to un-pay a paid attempt or reopen a
// refunded one, so a duplicate or out-of-order settlement delivery cannot
// resurrect a hold that already died.
func (r *Repository) PutPaidParticipationAttempt(
	_ context.Context,
	attempt competios.PaidParticipationAttempt,
) (competios.PaidParticipationAttempt, bool, error) {
	if err := competios.ValidatePaidParticipationAttemptProjection(attempt); err != nil {
		return competios.PaidParticipationAttempt{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if owner, taken := r.registrations.attemptsByBooking[attempt.BookingReference]; taken && owner != attempt.AttemptID {
		return competios.PaidParticipationAttempt{}, false, competios.ErrCommandConflict
	}
	if stored, exists := r.registrations.attempts[attempt.AttemptID]; exists {
		if err := competios.ValidatePaidAttemptTransition(stored, attempt); err != nil {
			return competios.PaidParticipationAttempt{}, false, err
		}
		r.registrations.attempts[attempt.AttemptID] = attempt
		return attempt, false, nil
	}
	r.registrations.attempts[attempt.AttemptID] = attempt
	r.registrations.attemptsByBooking[attempt.BookingReference] = attempt.AttemptID
	return attempt, true, nil
}

func (r *Repository) GetPaidParticipationAttempt(
	_ context.Context,
	id competios.ParticipationPaymentAttemptID,
) (competios.PaidParticipationAttempt, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.registrations.attempts[id]
	if !exists {
		return competios.PaidParticipationAttempt{}, competios.ErrRegistrationAttemptNotFound
	}
	return stored, nil
}

func (r *Repository) GetPaidParticipationAttemptByBooking(
	_ context.Context,
	reference competios.BookingReference,
) (competios.PaidParticipationAttempt, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, exists := r.registrations.attemptsByBooking[reference]
	if !exists {
		return competios.PaidParticipationAttempt{}, competios.ErrRegistrationAttemptNotFound
	}
	stored, exists := r.registrations.attempts[id]
	if !exists {
		return competios.PaidParticipationAttempt{}, competios.ErrRegistrationAttemptNotFound
	}
	return stored, nil
}

// EnqueueAttendanceProjection is the idempotent outbox write. A row that
// already exists is returned untouched whatever state it reached, so a
// registration retry repairs a lost enqueue without re-opening an invitation
// that was already delivered or revoked.
func (r *Repository) EnqueueAttendanceProjection(
	_ context.Context,
	record competios.AttendanceProjectionRecord,
) (competios.AttendanceProjectionRecord, bool, error) {
	if err := competios.ValidateAttendanceProjectionRecord(record); err != nil {
		return competios.AttendanceProjectionRecord{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if stored, exists := r.registrations.attendance[record.EntryID]; exists {
		if stored.EventID != record.EventID || stored.TournamentID != record.TournamentID ||
			stored.CompetitionID != record.CompetitionID || stored.RegistrationCommandID != record.RegistrationCommandID {
			return competios.AttendanceProjectionRecord{}, false, competios.ErrCommandConflict
		}
		return competios.CloneAttendanceProjectionRecord(stored), false, nil
	}
	r.registrations.attendance[record.EntryID] = competios.CloneAttendanceProjectionRecord(record)
	return competios.CloneAttendanceProjectionRecord(record), true, nil
}

// ListPendingAttendanceProjections returns the outbox work in enqueue order so
// a bounded worker pass cannot starve the oldest intention.
func (r *Repository) ListPendingAttendanceProjections(_ context.Context, limit int) ([]competios.AttendanceProjectionRecord, error) {
	if limit < 1 {
		limit = competios.MaxAttendanceProjectionBatch
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]competios.AttendanceProjectionRecord, 0, limit)
	for _, stored := range r.registrations.attendance {
		if stored.State != competios.AttendanceProjectionPending && stored.State != competios.AttendanceProjectionRevokePending {
			continue
		}
		result = append(result, competios.CloneAttendanceProjectionRecord(stored))
	}
	sortAttendanceRecords(result)
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *Repository) SettleAttendanceProjection(
	_ context.Context,
	entryID competios.EntryID,
	state competios.AttendanceProjectionState,
	projection competios.AttendanceProjection,
	at time.Time,
) (competios.AttendanceProjectionRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, exists := r.registrations.attendance[entryID]
	if !exists {
		return competios.AttendanceProjectionRecord{}, competios.ErrAttendanceProjectionMissing
	}
	next := competios.CloneAttendanceProjectionRecord(stored)
	next.State, next.Projection = state, projection
	next.UpdatedAt = at.UTC()
	if next.UpdatedAt.Before(stored.UpdatedAt) {
		next.UpdatedAt = stored.UpdatedAt
	}
	if err := competios.ValidateAttendanceProjectionTransition(stored, next); err != nil {
		return competios.AttendanceProjectionRecord{}, err
	}
	r.registrations.attendance[entryID] = competios.CloneAttendanceProjectionRecord(next)
	return competios.CloneAttendanceProjectionRecord(next), nil
}

func (r *Repository) GetAttendanceProjection(_ context.Context, entryID competios.EntryID) (competios.AttendanceProjectionRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stored, exists := r.registrations.attendance[entryID]
	if !exists {
		return competios.AttendanceProjectionRecord{}, competios.ErrAttendanceProjectionMissing
	}
	return competios.CloneAttendanceProjectionRecord(stored), nil
}

func (r *Repository) ListEventAttendanceProjections(_ context.Context, eventID competios.EventID) ([]competios.AttendanceProjectionRecord, error) {
	if competios.ValidateEventID(eventID) != nil {
		return nil, competios.ErrInvalidAttendanceProjection
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]competios.AttendanceProjectionRecord, 0, len(r.registrations.attendance))
	for _, stored := range r.registrations.attendance {
		if stored.EventID != eventID {
			continue
		}
		result = append(result, competios.CloneAttendanceProjectionRecord(stored))
	}
	sortAttendanceRecords(result)
	return result, nil
}

func sortAttendanceRecords(values []competios.AttendanceProjectionRecord) {
	sort.Slice(values, func(i, j int) bool {
		if !values[i].EnqueuedAt.Equal(values[j].EnqueuedAt) {
			return values[i].EnqueuedAt.Before(values[j].EnqueuedAt)
		}
		return values[i].EntryID < values[j].EntryID
	})
}

// sameRegistrationCommand compares the whole immutable half of the receipt,
// not just the payload hash. The hash covers the participant's own selection;
// the child plans additionally cover what the server resolved it into, so a
// mapping that moved under a resumed command is caught here too.
func sameRegistrationCommand(stored, candidate competios.EventRegistrationReceipt) bool {
	if stored.PayloadHash != candidate.PayloadHash || stored.EventID != candidate.EventID ||
		stored.ApplicantAccountID != candidate.ApplicantAccountID || len(stored.Children) != len(candidate.Children) {
		return false
	}
	for index, child := range stored.Children {
		if child.Plan.Fingerprint != candidate.Children[index].Plan.Fingerprint {
			return false
		}
	}
	return true
}
