package competios

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// Competios implements the three published Book Online server-to-server ports.
// Bookius owns holds, checkout and money; Competios owns eligibility, the
// offer, capacity mode, the Entry and the refund-relevant registration lock,
// and it answers those questions itself rather than trusting a browser or a
// stale copy inside Bookius.
var (
	_ contract4competios.BookOnlineEntryValidator             = (*EventRegistrationService)(nil)
	_ contract4competios.BookOnlineEntryConfirmationSink      = (*EventRegistrationService)(nil)
	_ contract4competios.BookOnlineEntryCancellationValidator = (*EventRegistrationService)(nil)
)

// ValidateBookOnlineEntry is called before Bookius allocates capacity or opens
// a checkout. Every trusted field in the answer is resolved here from the
// current Event, Tournament and Competition; the request contributes only the
// proposal it wants validated.
func (s *EventRegistrationService) ValidateBookOnlineEntry(ctx context.Context, request contract4competios.BookOnlineEntryValidationRequest) (contract4competios.BookOnlineEntryValidation, error) {
	if contract4competios.ValidateBookOnlineEntryValidationRequest(request) != nil {
		return contract4competios.BookOnlineEntryValidation{}, ErrInvalidRegistrationCommand
	}
	tournament, competition, err := s.bookOnlineTarget(ctx, request.Tournament)
	if err != nil {
		return contract4competios.BookOnlineEntryValidation{}, err
	}
	if competition.Status != CompetitionStatusEnrolling {
		return contract4competios.BookOnlineEntryValidation{}, ErrCompetitionNotEnrolling
	}
	if request.ParticipantKind != tournament.ParticipantKind {
		return contract4competios.BookOnlineEntryValidation{}, ErrRegistrationSelectionInvalid
	}
	capacity, err := registrationCapacity(competition)
	if err != nil {
		return contract4competios.BookOnlineEntryValidation{}, err
	}
	policy, err := contractEnrolmentPolicy(competition.EnrollmentPolicy)
	if err != nil {
		return contract4competios.BookOnlineEntryValidation{}, err
	}
	payerRole, err := registrationPayerRole(request.ParticipantKind)
	if err != nil {
		return contract4competios.BookOnlineEntryValidation{}, err
	}
	validation := contract4competios.BookOnlineEntryValidation{RequestID: request.RequestID, Tournament: request.Tournament,
		TournamentVersion: uint64(tournament.Version), TargetVersion: contract4competios.BookOnlineTargetVersion(tournament.Version),
		ProposedEntryID: request.ProposedEntryID, ParticipantKind: request.ParticipantKind,
		ParticipantID: request.ParticipantID, EnrolmentPolicy: policy, Capacity: capacity,
		FulfilmentMode: tournament.FulfilmentMode, Price: tournament.Price,
		Payer: contract4competios.EntryPayerAuthority{AccountID: request.ApplicantAccountID, Role: payerRole}}
	if contract4competios.ValidateBookOnlineEntryValidation(validation) != nil {
		return contract4competios.BookOnlineEntryValidation{}, ErrInvalidRegistrationCommand
	}
	return validation, nil
}

// ConfirmBookOnlineEntry is the trusted confirmation ingress. It is the only
// path that turns a Book Online request into a Competition Entry, and it is
// deduplicated twice over: by the payment attempt it settles and by the
// child's own deterministic enrolment command.
func (s *EventRegistrationService) ConfirmBookOnlineEntry(ctx context.Context, confirmation contract4competios.BookOnlineEntryConfirmation) (contract4competios.EntryID, error) {
	if contract4competios.ValidateBookOnlineEntryConfirmation(confirmation) != nil {
		return "", ErrInvalidRegistrationCommand
	}
	attempt, err := s.registrations.GetPaidParticipationAttempt(ctx, confirmation.AttemptID)
	if err != nil {
		return "", err
	}
	if attempt.BookingReference != confirmation.BookingReference || attempt.Tournament != confirmation.Tournament ||
		attempt.Price != confirmation.Price {
		return "", ErrRegistrationAttemptNotFound
	}
	receipt, err := s.registrations.GetEventRegistrationReceipt(ctx, string(attempt.RegistrationCommandID))
	if err != nil {
		return "", err
	}
	child, found := receipt.Child(TournamentID(confirmation.Tournament.TournamentID))
	if !found || child.Plan.ProposedEntryID != EntryID(confirmation.ProposedEntryID) ||
		child.Plan.ParticipantKind != confirmation.ParticipantKind || child.Plan.Price != confirmation.Price ||
		child.Plan.Payer != confirmation.Payer {
		return "", ErrRegistrationAttemptNotFound
	}
	// A settlement that arrives after its hold died is a refund obligation,
	// never an Entry. Recording it as one keeps a later duplicate delivery from
	// finding a reopenable attempt.
	if attempt.State == contract4competios.ParticipationPaymentExpired ||
		attempt.State == contract4competios.ParticipationPaymentRefunded {
		if err = s.recordLatePayment(ctx, receipt, child, attempt, confirmation.ConfirmedAt); err != nil {
			return "", err
		}
		return "", ErrRegistrationPaymentExpired
	}
	// A duplicate confirmation returns the one Entry the first one created.
	// Competios runs no second capacity check here: the enrolment below is
	// idempotent under the child's own command ID.
	if child.Outcome.Status == RegistrationChildSucceeded && child.Outcome.EntryID != "" {
		return contract4competios.EntryID(child.Outcome.EntryID), nil
	}
	entry, err := registrationEntry(child.Plan, confirmation.ConfirmedAt.UTC())
	if err != nil {
		return "", err
	}
	enrolled, err := s.competitions.Enroll(ctx, child.Plan.CompetitionID, confirmedEntryCommandID(child.Plan), entry, confirmation.ConfirmedAt.UTC())
	if err != nil {
		return "", err
	}
	settled := attempt
	settled.State = contract4competios.ParticipationPaymentPaid
	settled.ExpiresAt = nil
	if err = ValidatePaidAttemptTransition(attempt, settled); err != nil {
		return "", err
	}
	if _, _, err = s.registrations.PutPaidParticipationAttempt(ctx, settled); err != nil {
		return "", err
	}
	outcome := RegistrationChildOutcome{Status: RegistrationChildSucceeded, Phase: RegistrationPhaseConfirmed,
		EntryID: child.Plan.ProposedEntryID, AttemptID: attempt.AttemptID, BookingReference: attempt.BookingReference,
		UpdatedAt: s.now().UTC()}
	if enrolled.Waitlisted {
		// The Competition remains the capacity authority. A waitlisted paid
		// Entry is not a confirmed place, and saying so is Bookius's cue to
		// run its own refund policy.
		outcome.Status, outcome.Phase, outcome.EntryID = RegistrationChildInProgress, RegistrationPhaseWaitlisted, ""
	}
	updated, err := s.registrations.RecordRegistrationChildOutcome(ctx, receipt.CommandID, child.Plan.TournamentID, outcome)
	if err != nil {
		return "", err
	}
	if settledChild, ok := updated.Child(child.Plan.TournamentID); ok {
		if err = s.ensureAttendanceIntention(ctx, updated, settledChild); err != nil {
			return "", err
		}
	}
	return contract4competios.EntryID(child.Plan.ProposedEntryID), nil
}

// ValidateBookOnlineEntryCancellation answers with the current registration
// lock rather than a copy Bookius took at booking time, which is the whole
// point of asking at cancellation time. Refund policy stays Bookius's to
// apply; Competios only says whether it is authorised.
func (s *EventRegistrationService) ValidateBookOnlineEntryCancellation(ctx context.Context, request contract4competios.BookOnlineEntryCancellationRequest) (contract4competios.BookOnlineEntryCancellationValidation, error) {
	if contract4competios.ValidateBookOnlineEntryCancellationRequest(request) != nil {
		return contract4competios.BookOnlineEntryCancellationValidation{}, ErrInvalidRegistrationCommand
	}
	tournament, competition, err := s.bookOnlineTarget(ctx, request.Tournament)
	if err != nil {
		return contract4competios.BookOnlineEntryCancellationValidation{}, err
	}
	attempt, err := s.registrations.GetPaidParticipationAttemptByBooking(ctx, request.BookingReference)
	if err != nil {
		return contract4competios.BookOnlineEntryCancellationValidation{}, err
	}
	if attempt.Tournament != request.Tournament {
		return contract4competios.BookOnlineEntryCancellationValidation{}, ErrRegistrationAttemptNotFound
	}
	locked := competition.Status != CompetitionStatusEnrolling
	validation := contract4competios.BookOnlineEntryCancellationValidation{RequestID: request.RequestID,
		BookingReference: request.BookingReference, TargetVersion: request.TargetVersion,
		BookingRevision: request.BookingRevision, Tournament: request.Tournament, EntryID: request.EntryID,
		Origin: request.Origin, Authorized: true, CurrentTournamentVersion: uint64(tournament.Version),
		RegistrationLocked: locked, AuthorityEvidence: cancellationAuthorityEvidence(request),
		ValidatedAt: s.now().UTC()}
	switch request.Origin {
	case contract4competios.BookOnlineCancellationOrganiser:
		// The organiser cancelling is always a refund: the participant did
		// nothing wrong, whatever the lock says.
		validation.RefundAuthorized = true
	default:
		validation.RefundAuthorized = !locked
	}
	if contract4competios.ValidateBookOnlineEntryCancellationBinding(request, validation) != nil {
		return contract4competios.BookOnlineEntryCancellationValidation{}, ErrInvalidRegistrationCommand
	}
	return validation, nil
}

// recordLatePayment closes out the attempt as refunded and marks the child
// failed. No Entry is created and none is removed: the Entry never existed.
func (s *EventRegistrationService) recordLatePayment(
	ctx context.Context,
	receipt EventRegistrationReceipt,
	child RegistrationChildReceipt,
	attempt PaidParticipationAttempt,
	confirmedAt time.Time,
) error {
	if child.Outcome.Status == RegistrationChildSucceeded {
		// A confirmed Entry already exists for this child, so this delivery is
		// not late — it is a duplicate, and the caller handles it above.
		return nil
	}
	refunded := attempt
	refunded.State = contract4competios.ParticipationPaymentRefunded
	refunded.ExpiresAt = nil
	if err := ValidatePaidAttemptTransition(attempt, refunded); err != nil {
		return err
	}
	if _, _, err := s.registrations.PutPaidParticipationAttempt(ctx, refunded); err != nil {
		return err
	}
	outcome := RegistrationChildOutcome{Status: RegistrationChildFailed, Phase: RegistrationPhaseRefunded,
		AttemptID: attempt.AttemptID, BookingReference: attempt.BookingReference, Detail: "payment-after-hold-expired",
		UpdatedAt: latestRegistrationTime(confirmedAt, s.now().UTC())}
	_, err := s.registrations.RecordRegistrationChildOutcome(ctx, receipt.CommandID, child.Plan.TournamentID, outcome)
	return err
}

// bookOnlineTarget resolves the exact published Tournament and its mapped
// Competition from a request's identity triple, refusing a triple whose three
// parts do not agree.
func (s *EventRegistrationService) bookOnlineTarget(ctx context.Context, identity contract4competios.TournamentIdentity) (*Tournament, *Competition, error) {
	if contract4competios.ValidateTournamentIdentity(identity) != nil {
		return nil, nil, ErrRegistrationSelectionInvalid
	}
	record, err := s.events.GetTournament(ctx, TournamentID(identity.TournamentID))
	if err != nil {
		return nil, nil, err
	}
	tournament := record.Tournament
	if tournament == nil || tournament.EventID != EventID(identity.EventID) ||
		tournament.CompetitionID != CompetitionID(identity.CompetitionID) {
		return nil, nil, ErrEventMappingConflict
	}
	if tournament.Lifecycle != EventLifecyclePublished ||
		tournament.FulfilmentMode != contract4competios.RegistrationFulfilmentBookOnline {
		return nil, nil, ErrRegistrationSelectionInvalid
	}
	competition, err := s.competitions.GetCompetition(ctx, tournament.CompetitionID)
	if err != nil {
		return nil, nil, err
	}
	if competition == nil || competition.ID != tournament.CompetitionID {
		return nil, nil, ErrEventMappingConflict
	}
	return tournament, competition, nil
}

// confirmedEntryCommandID keeps the Entry-creating command distinct from the
// booking-request command while staying derived from it, so a duplicate
// confirmation replays instead of enrolling twice.
func confirmedEntryCommandID(plan RegistrationChildPlan) string {
	return plan.ChildCommandID + ":entry"
}

func cancellationAuthorityEvidence(request contract4competios.BookOnlineEntryCancellationRequest) string {
	return RegistrationEnrollmentEvidencePrefix + "cancellation:" + string(request.RequestID)
}

func latestRegistrationTime(left, right time.Time) time.Time {
	if left.After(right) {
		return left.UTC()
	}
	return right.UTC()
}
