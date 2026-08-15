package competiostest

import (
	"context"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// RegistrationRepositoryDefect names one invariant a deliberately broken store
// violates. Each defect is a real failure mode of this exact design rather
// than an arbitrary mutation: a suite that passes them proves nothing about
// the races it claims to cover.
type RegistrationRepositoryDefect string

const (
	// RegistrationDefectMergesChangedSelection adopts a reused umbrella
	// command ID instead of refusing it, so a second selection silently
	// inherits the first one's succeeded children.
	RegistrationDefectMergesChangedSelection RegistrationRepositoryDefect = "merges-changed-selection"
	// RegistrationDefectWalksSucceededChildBack lets a late delivery
	// overwrite a child that already created an Entry.
	RegistrationDefectWalksSucceededChildBack RegistrationRepositoryDefect = "walks-succeeded-child-back"
	// RegistrationDefectUnpaysAttempt lets a stale webhook move a paid
	// attempt back to a hold, which is how one payment becomes two.
	RegistrationDefectUnpaysAttempt RegistrationRepositoryDefect = "unpays-attempt"
	// RegistrationDefectReopensDeliveredInvitation resets a delivered
	// attendance row to pending on re-enqueue, inviting the same Entry twice.
	RegistrationDefectReopensDeliveredInvitation RegistrationRepositoryDefect = "reopens-delivered-invitation"
	// RegistrationDefectStoresUnsafeProjection skips the privacy fence, so an
	// RSVP token reaching the adapter is persisted and later readable.
	RegistrationDefectStoresUnsafeProjection RegistrationRepositoryDefect = "stores-unsafe-projection"
)

func WithRegistrationRepositoryDefect(
	repository competios.EventRegistrationRepository,
	defect RegistrationRepositoryDefect,
) competios.EventRegistrationRepository {
	return &defectiveRegistrationRepository{EventRegistrationRepository: repository, defect: defect,
		receipts:   make(map[string]competios.EventRegistrationReceipt),
		attempts:   make(map[competios.ParticipationPaymentAttemptID]competios.PaidParticipationAttempt),
		attendance: make(map[competios.EntryID]competios.AttendanceProjectionRecord)}
}

// defectiveRegistrationRepository keeps its own shadow store for the paths it
// breaks, because the correct store underneath would refuse the very writes
// the defect is meant to perform.
type defectiveRegistrationRepository struct {
	competios.EventRegistrationRepository
	defect     RegistrationRepositoryDefect
	receipts   map[string]competios.EventRegistrationReceipt
	attempts   map[competios.ParticipationPaymentAttemptID]competios.PaidParticipationAttempt
	attendance map[competios.EntryID]competios.AttendanceProjectionRecord
}

func (r *defectiveRegistrationRepository) EnsureEventRegistrationReceipt(
	ctx context.Context,
	receipt competios.EventRegistrationReceipt,
) (competios.EventRegistrationReceipt, bool, error) {
	if r.defect == RegistrationDefectMergesChangedSelection {
		if _, exists := r.receipts[receipt.CommandID]; exists {
			r.receipts[receipt.CommandID] = competios.CloneEventRegistrationReceipt(receipt)
			return competios.CloneEventRegistrationReceipt(receipt), false, nil
		}
	}
	stored, created, err := r.EventRegistrationRepository.EnsureEventRegistrationReceipt(ctx, receipt)
	if err == nil {
		r.receipts[receipt.CommandID] = competios.CloneEventRegistrationReceipt(stored)
	}
	return stored, created, err
}

func (r *defectiveRegistrationRepository) RecordRegistrationChildOutcome(
	ctx context.Context,
	commandID string,
	tournamentID competios.TournamentID,
	outcome competios.RegistrationChildOutcome,
) (competios.EventRegistrationReceipt, error) {
	if r.defect != RegistrationDefectWalksSucceededChildBack {
		return r.EventRegistrationRepository.RecordRegistrationChildOutcome(ctx, commandID, tournamentID, outcome)
	}
	stored, exists := r.receipts[commandID]
	if !exists {
		return r.EventRegistrationRepository.RecordRegistrationChildOutcome(ctx, commandID, tournamentID, outcome)
	}
	updated := competios.CloneEventRegistrationReceipt(stored)
	for index, child := range updated.Children {
		if child.Plan.TournamentID == tournamentID {
			updated.Children[index].Outcome = outcome
		}
	}
	r.receipts[commandID] = competios.CloneEventRegistrationReceipt(updated)
	return competios.CloneEventRegistrationReceipt(updated), nil
}

func (r *defectiveRegistrationRepository) GetEventRegistrationReceipt(
	ctx context.Context,
	commandID string,
) (competios.EventRegistrationReceipt, error) {
	switch r.defect {
	case RegistrationDefectMergesChangedSelection, RegistrationDefectWalksSucceededChildBack:
		if stored, exists := r.receipts[commandID]; exists {
			return competios.CloneEventRegistrationReceipt(stored), nil
		}
	}
	return r.EventRegistrationRepository.GetEventRegistrationReceipt(ctx, commandID)
}

func (r *defectiveRegistrationRepository) PutPaidParticipationAttempt(
	ctx context.Context,
	attempt competios.PaidParticipationAttempt,
) (competios.PaidParticipationAttempt, bool, error) {
	if r.defect != RegistrationDefectUnpaysAttempt {
		return r.EventRegistrationRepository.PutPaidParticipationAttempt(ctx, attempt)
	}
	_, existed := r.attempts[attempt.AttemptID]
	r.attempts[attempt.AttemptID] = attempt
	return attempt, !existed, nil
}

func (r *defectiveRegistrationRepository) EnqueueAttendanceProjection(
	ctx context.Context,
	record competios.AttendanceProjectionRecord,
) (competios.AttendanceProjectionRecord, bool, error) {
	if r.defect != RegistrationDefectReopensDeliveredInvitation {
		return r.EventRegistrationRepository.EnqueueAttendanceProjection(ctx, record)
	}
	_, existed := r.attendance[record.EntryID]
	r.attendance[record.EntryID] = competios.CloneAttendanceProjectionRecord(record)
	// The stored row is reset to pending, which is exactly the shape that
	// re-invites an Entry whose invitation already went out.
	_, _, _ = r.EventRegistrationRepository.EnqueueAttendanceProjection(ctx, record)
	return competios.CloneAttendanceProjectionRecord(record), !existed, nil
}

func (r *defectiveRegistrationRepository) SettleAttendanceProjection(
	ctx context.Context,
	entryID competios.EntryID,
	state competios.AttendanceProjectionState,
	projection competios.AttendanceProjection,
	at time.Time,
) (competios.AttendanceProjectionRecord, error) {
	if r.defect != RegistrationDefectStoresUnsafeProjection {
		return r.EventRegistrationRepository.SettleAttendanceProjection(ctx, entryID, state, projection, at)
	}
	stored, err := r.EventRegistrationRepository.GetAttendanceProjection(ctx, entryID)
	if err != nil {
		return competios.AttendanceProjectionRecord{}, err
	}
	stored.State, stored.Projection, stored.UpdatedAt = state, projection, at.UTC()
	r.attendance[entryID] = competios.CloneAttendanceProjectionRecord(stored)
	return competios.CloneAttendanceProjectionRecord(stored), nil
}

func (r *defectiveRegistrationRepository) GetAttendanceProjection(
	ctx context.Context,
	entryID competios.EntryID,
) (competios.AttendanceProjectionRecord, error) {
	switch r.defect {
	case RegistrationDefectReopensDeliveredInvitation, RegistrationDefectStoresUnsafeProjection:
		if stored, exists := r.attendance[entryID]; exists {
			return competios.CloneAttendanceProjectionRecord(stored), nil
		}
	}
	return r.EventRegistrationRepository.GetAttendanceProjection(ctx, entryID)
}
