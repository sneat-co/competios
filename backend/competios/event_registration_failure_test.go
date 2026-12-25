package competios

// This file targets the participant-facing failure-mapping seam in
// event_registration_service.go: failedRegistrationOutcome,
// registrationFailureDetail, resolveRegistrationChild, bookOnlineChildOutcome,
// contractEnrolmentPolicy and (budget permitting) dispatchDirectChild. It is
// an internal `package competios` test file because several of these
// functions and the harness they need (unexported ports, unexported methods)
// are not reachable from the external `competios_test` package. A sibling
// task adds event_registration_book_online_edges_test.go in package
// `competios_test` in the same directory; this file declares no symbol that
// could collide with it, and only reuses `ingressEnrollment`,
// `ingressAdjudication`, `ingressRulesets`, `ingressScheduling` and
// `testExecutionProvider` already declared by other internal test files in
// this package (execution_event_ingress_test.go / test_helpers_test.go).

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ---------------------------------------------------------------------------
// failedRegistrationOutcome
// ---------------------------------------------------------------------------

// TestFailedRegistrationOutcome_MapsErrorAndTimestamp catches a regression
// where a failed registration child stops being uniformly Failed/Retryable,
// or stops carrying the caller-supplied clock reading, or stops delegating
// its Detail to registrationFailureDetail (e.g. someone starts embedding raw
// internal error text on the outcome instead of the bounded code).
func TestFailedRegistrationOutcome_MapsErrorAndTimestamp(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 10, 0, 0, 0, time.UTC)
	outcome := failedRegistrationOutcome(ErrCommandConflict, now)

	if outcome.Status != RegistrationChildFailed {
		t.Fatalf("Status = %v, want %v", outcome.Status, RegistrationChildFailed)
	}
	if outcome.Phase != RegistrationPhaseRetryable {
		t.Fatalf("Phase = %v, want %v", outcome.Phase, RegistrationPhaseRetryable)
	}
	if outcome.Detail != registrationFailureDetail(ErrCommandConflict) {
		t.Fatalf("Detail = %q, want delegation to registrationFailureDetail() = %q",
			outcome.Detail, registrationFailureDetail(ErrCommandConflict))
	}
	if outcome.Detail != "command-conflict" {
		t.Fatalf("Detail = %q, want %q", outcome.Detail, "command-conflict")
	}
	if !outcome.UpdatedAt.Equal(now) {
		t.Fatalf("UpdatedAt = %v, want the exact caller clock reading %v", outcome.UpdatedAt, now)
	}
	if outcome.EntryID != "" || outcome.AttemptID != "" || outcome.BookingReference != "" {
		t.Fatalf("a failed outcome must carry no Entry/Attempt/Booking identity, got %+v", outcome)
	}
}

// ---------------------------------------------------------------------------
// registrationFailureDetail
// ---------------------------------------------------------------------------

// TestRegistrationFailureDetail_TableDriven is the regression this whole file
// exists for: registrationFailureDetail is the only thing standing between an
// internal error and what a participant is told. A miscoded or missing case
// here either leaks nothing useful (an "already registered" duplicate reads
// as generic "retry-required", so the participant retries something that can
// never succeed) or, if a case is ever mis-ordered/copy-pasted, could report a
// retryable failure (stale version) under a code that does not invite retry.
// Every case is asserted against its exact published string, a wrapped
// variant proves errors.Is-style unwrapping (not disguised `==`) is what is
// actually exercised, and an unrecognized error proves the fail-safe default.
func TestRegistrationFailureDetail_TableDriven(t *testing.T) {
	t.Parallel()
	unrecognized := errors.New("competios: some future internal error nobody mapped yet")

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"competition not enrolling", ErrCompetitionNotEnrolling, "registration-closed"},
		{"duplicate participant", ErrDuplicateParticipant, "already-registered"},
		{"duplicate roster member", ErrDuplicateRosterMember, "already-registered"},
		{"invitation required", ErrEnrollmentInvitationRequired, "invitation-required"},
		{"command conflict", ErrCommandConflict, "command-conflict"},
		{"stale competition version", ErrCompetitionStaleVersion, "version-moved"},
		{"stale event version", ErrEventStaleVersion, "version-moved"},
		{"port not configured", ErrPortNotConfigured, "fulfilment-unavailable"},
		{"invalid entry", ErrInvalidEntry, "invalid-registration"},
		{"invalid command", ErrInvalidCommand, "invalid-registration"},
		{"unrecognized error falls back safely", unrecognized, "retry-required"},
		{
			"wrapped error is still recognized via errors.Is, not a disguised ==",
			fmt.Errorf("wrap: %w", ErrCommandConflict),
			"command-conflict",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := registrationFailureDetail(tc.err); got != tc.want {
				t.Fatalf("registrationFailureDetail(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// contractEnrolmentPolicy
// ---------------------------------------------------------------------------

// TestContractEnrolmentPolicy_TableDriven catches a regression where an
// EnrollmentPolicy value stops translating to the exact contract4competios
// enrolment policy Bookius is told (e.g. Open and ApprovalRequired swapped,
// which would silently let an approval-gated Tournament sell open capacity to
// Bookius), and confirms an unknown/zero-value policy fails closed with
// ErrInvalidCompetition and a zero-value first return rather than an empty
// string being forwarded to a downstream port as if it were meaningful.
func TestContractEnrolmentPolicy_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   EnrollmentPolicy
		want    contract4competios.EnrolmentPolicy
		wantErr error
	}{
		{"open", EnrollmentPolicyOpen, contract4competios.EnrolmentOpen, nil},
		{"approval required", EnrollmentPolicyApprovalRequired, contract4competios.EnrolmentApprovalRequired, nil},
		{"invite only", EnrollmentPolicyInviteOnly, contract4competios.EnrolmentInviteOnly, nil},
		{"unknown value fails closed", EnrollmentPolicy("bogus"), "", ErrInvalidCompetition},
		{"zero value fails closed", EnrollmentPolicy(""), "", ErrInvalidCompetition},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := contractEnrolmentPolicy(tc.value)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("got = %v, want %v", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// bookOnlineChildOutcome
// ---------------------------------------------------------------------------

// TestBookOnlineChildOutcome_TableDriven exercises every
// contract4competios.ParticipationPaymentState branch. The two cases worth
// protecting explicitly: (1) an approval-required Tournament that has not
// opened checkout must show "pending organiser approval" rather than "go pay
// now" — mixing these up would either pressure a payer before the organiser
// has vetted them, or silently skip the approval gate; (2) a Paid attempt
// must NOT be treated as enrolled — the source comment says "Paid is not
// enrolled" because only ConfirmBookOnlineEntry may mint the Entry, so a
// regression here (Paid -> Succeeded) would let money settle without ever
// creating a seat, or double-book if confirmation later also enrolls.
func TestBookOnlineChildOutcome_TableDriven(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 11, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		state      contract4competios.ParticipationPaymentState
		policy     EnrollmentPolicy
		wantStatus RegistrationChildStatus
		wantPhase  RegistrationChildPhase
		wantDetail string
	}{
		{
			"awaiting checkout, open policy -> awaiting checkout",
			contract4competios.ParticipationPaymentAwaitingCheckout, EnrollmentPolicyOpen,
			RegistrationChildInProgress, RegistrationPhaseAwaitingCheckout, "",
		},
		{
			"awaiting checkout, approval-required policy -> approval pending, not checkout",
			contract4competios.ParticipationPaymentAwaitingCheckout, EnrollmentPolicyApprovalRequired,
			RegistrationChildInProgress, RegistrationPhaseApprovalPending, "",
		},
		{
			"held -> hold active",
			contract4competios.ParticipationPaymentHeld, EnrollmentPolicyOpen,
			RegistrationChildInProgress, RegistrationPhaseHoldActive, "",
		},
		{
			"paid -> awaiting confirmation, still in-progress (money settled, no Entry yet)",
			contract4competios.ParticipationPaymentPaid, EnrollmentPolicyOpen,
			RegistrationChildInProgress, RegistrationPhaseAwaitingConfirm, "",
		},
		{
			"expired -> failed/expired",
			contract4competios.ParticipationPaymentExpired, EnrollmentPolicyOpen,
			RegistrationChildFailed, RegistrationPhaseExpired, "",
		},
		{
			"refunded -> failed/refunded",
			contract4competios.ParticipationPaymentRefunded, EnrollmentPolicyOpen,
			RegistrationChildFailed, RegistrationPhaseRefunded, "",
		},
		{
			"unknown state -> failed/retryable default, not a silent success",
			contract4competios.ParticipationPaymentState("zzz-unknown"), EnrollmentPolicyOpen,
			RegistrationChildFailed, RegistrationPhaseRetryable, "retry-required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			attempt := PaidParticipationAttempt{
				AttemptID:        contract4competios.ParticipationPaymentAttemptID("att-1"),
				BookingReference: contract4competios.BookingReference("bkg-1"),
				State:            tc.state,
			}
			outcome := bookOnlineChildOutcome(attempt, tc.policy, now)
			if outcome.Status != tc.wantStatus {
				t.Fatalf("Status = %v, want %v", outcome.Status, tc.wantStatus)
			}
			if outcome.Phase != tc.wantPhase {
				t.Fatalf("Phase = %v, want %v", outcome.Phase, tc.wantPhase)
			}
			if outcome.Detail != tc.wantDetail {
				t.Fatalf("Detail = %q, want %q", outcome.Detail, tc.wantDetail)
			}
			if outcome.AttemptID != attempt.AttemptID || outcome.BookingReference != attempt.BookingReference {
				t.Fatalf("AttemptID/BookingReference were not carried through: got %+v", outcome)
			}
			if !outcome.UpdatedAt.Equal(now) {
				t.Fatalf("UpdatedAt = %v, want %v", outcome.UpdatedAt, now)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// resolveRegistrationChild
// ---------------------------------------------------------------------------

// newFailureRegistrationService builds a real *EventRegistrationService whose
// ports are never touched by resolveRegistrationChild or dispatchDirectChild
// (verified by reading both function bodies: neither reads s.events,
// s.registrations, s.registrar or s.authorizer). The stub types below satisfy
// the full interfaces so NewEventRegistrationService's non-nil-port guard is
// satisfied without ever being called for real.
func newFailureRegistrationService(t *testing.T, competitions *Service, now time.Time) *EventRegistrationService {
	t.Helper()
	if competitions == nil {
		competitions = newUnusedCompetitionsService(t)
	}
	svc, err := NewEventRegistrationService(
		failureEventRepoStub{}, failureRegistrationRepoStub{}, competitions, nil,
		failureOrganiserAuthorizerStub{}, func() time.Time { return now },
	)
	if err != nil {
		t.Fatalf("NewEventRegistrationService() error = %v", err)
	}
	return svc
}

// newUnusedCompetitionsService builds a real, valid *Service that
// resolveRegistrationChild never calls (verified by reading its body: it
// touches no service field), needed only because
// NewEventRegistrationService's constructor guard requires a non-nil
// *Service.
func newUnusedCompetitionsService(t *testing.T) *Service {
	t.Helper()
	competitions, err := NewService(&failureCompetitionRepo{}, ingressEnrollment{}, nil, ingressAdjudication{}, ingressRulesets{}, ingressScheduling{}, testExecutionProvider{})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return competitions
}

// validRegistrationOffer returns a free, direct-fulfilment offer whose
// checksum is self-consistent, suitable as both a Tournament's current price
// and a participant's accepted offer.
func validRegistrationOffer(t *testing.T) ParticipationPrice {
	t.Helper()
	price, mode, err := NewParticipationOffer("ofr-1", 1, ParticipationOfferInput{Currency: "EUR"})
	if err != nil {
		t.Fatalf("NewParticipationOffer() error = %v", err)
	}
	if mode != contract4competios.RegistrationFulfilmentDirect {
		t.Fatalf("expected a free offer to default to direct fulfilment, got %v", mode)
	}
	return price
}

func validIndividualWorkspace(t *testing.T) (TournamentWorkspace, AccountID) {
	t.Helper()
	account := AccountID("acc-participant-1")
	price := validRegistrationOffer(t)
	tournament := Tournament{
		ID: TournamentID("trn-individual-1"), CompetitionID: CompetitionID("cmp-individual-1"),
		ParticipantKind: contract4competios.ParticipantIndividual, Price: price,
		FulfilmentMode: contract4competios.RegistrationFulfilmentDirect, Version: 1,
	}
	competition := &Competition{ID: tournament.CompetitionID, Status: CompetitionStatusEnrolling, Version: 1}
	return TournamentWorkspace{Tournament: tournament, Competition: competition}, account
}

// TestResolveRegistrationChild_CompetitionNotEnrolling catches a regression
// where a locked/completed/cancelled Competition could still accept a new
// registration child — the single most important fail-closed check in this
// function, since it is the only thing preventing registration after
// enrolment has closed.
func TestResolveRegistrationChild_CompetitionNotEnrolling(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())
	workspace, account := validIndividualWorkspace(t)
	workspace.Competition.Status = CompetitionStatus("locked")
	selection := RegistrationSelection{
		TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID(account),
		DisplayName: "Alex P", AcceptedOffer: workspace.Tournament.Price,
	}

	_, err := svc.resolveRegistrationChild("cmd-1", account, selection, workspace)
	if !errors.Is(err, ErrCompetitionNotEnrolling) {
		t.Fatalf("err = %v, want %v", err, ErrCompetitionNotEnrolling)
	}
}

// TestResolveRegistrationChild_AcceptedOfferMismatch catches a regression
// where a browser-supplied accepted offer that differs from the server's
// current Tournament price (a stale amount, currency, version or checksum)
// would be accepted instead of rejected — this is the check that stops a
// participant from being charged something other than what the server
// currently offers.
func TestResolveRegistrationChild_AcceptedOfferMismatch(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())
	workspace, account := validIndividualWorkspace(t)
	staleOffer := workspace.Tournament.Price
	staleOffer.AmountMinor = workspace.Tournament.Price.AmountMinor + 500 // a stale/forged amount
	selection := RegistrationSelection{
		TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID(account),
		DisplayName: "Alex P", AcceptedOffer: staleOffer,
	}

	_, err := svc.resolveRegistrationChild("cmd-1", account, selection, workspace)
	if !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("err = %v, want %v", err, ErrInvalidParticipationOffer)
	}
}

// TestResolveRegistrationChild_InvalidParticipationOfferCombination catches a
// regression where ValidateParticipationOffer's own rule (a positive price
// must be fulfilled through Book Online, never Direct) stops being enforced
// on the resolve path even when the accepted offer matches the Tournament's
// price exactly. Both the Tournament's price and the participant's accepted
// offer are the same, invalid, self-consistent price, so this can only be
// caught by the ValidateParticipationOffer call, not the equality check.
func TestResolveRegistrationChild_InvalidParticipationOfferCombination(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())
	workspace, account := validIndividualWorkspace(t)

	price := ParticipationPrice{
		OfferID: "ofr-paid-direct", OfferVersion: 1, AmountMinor: 5000, Currency: "EUR",
		ChargeBasis: contract4competios.ChargeBasisPerEntry,
	}
	checksum, err := ParticipationOfferChecksum(price)
	if err != nil {
		t.Fatalf("ParticipationOfferChecksum() error = %v", err)
	}
	price.OfferChecksum = checksum
	// A positive price with Direct fulfilment: checksum-valid, but the
	// domain rule (Direct requires free) must reject it.
	workspace.Tournament.Price = price
	workspace.Tournament.FulfilmentMode = contract4competios.RegistrationFulfilmentDirect

	selection := RegistrationSelection{
		TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID(account),
		DisplayName: "Alex P", AcceptedOffer: price,
	}

	_, err = svc.resolveRegistrationChild("cmd-1", account, selection, workspace)
	if !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Fatalf("err = %v, want %v", err, ErrInvalidParticipationOffer)
	}
}

// TestResolveRegistrationChild_ParticipantValidation catches a regression in
// validateRegistrationParticipant's per-kind authority rule: an individual
// must register themselves and carry no roster (never somebody else, never a
// team payload smuggled through an individual Tournament); a pair/team must
// carry both a participant ID and a non-empty roster; and an unrecognized
// kind must be rejected rather than silently falling through as valid.
func TestResolveRegistrationChild_ParticipantValidation(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())

	tests := []struct {
		name   string
		mutate func(workspace *TournamentWorkspace, selection *RegistrationSelection, account AccountID)
	}{
		{
			"individual registering somebody else",
			func(_ *TournamentWorkspace, selection *RegistrationSelection, _ AccountID) {
				selection.ParticipantID = ParticipantID("somebody-else")
			},
		},
		{
			"individual with a non-empty roster",
			func(_ *TournamentWorkspace, selection *RegistrationSelection, _ AccountID) {
				selection.Roster = []RosterMember{{UserID: "extra-1"}}
			},
		},
		{
			"pair with empty participant ID",
			func(workspace *TournamentWorkspace, selection *RegistrationSelection, _ AccountID) {
				workspace.Tournament.ParticipantKind = contract4competios.ParticipantPair
				selection.ParticipantID = ""
				selection.Roster = []RosterMember{{UserID: "member-1"}}
			},
		},
		{
			"team with empty roster",
			func(workspace *TournamentWorkspace, selection *RegistrationSelection, _ AccountID) {
				workspace.Tournament.ParticipantKind = contract4competios.ParticipantTeam
				selection.ParticipantID = ParticipantID("team-space-1")
				selection.Roster = nil
			},
		},
		{
			"unrecognized participant kind",
			func(workspace *TournamentWorkspace, _ *RegistrationSelection, _ AccountID) {
				workspace.Tournament.ParticipantKind = contract4competios.ParticipantKind("bogus-kind")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace, account := validIndividualWorkspace(t)
			selection := RegistrationSelection{
				TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID(account),
				DisplayName: "Alex P", AcceptedOffer: workspace.Tournament.Price,
			}
			tc.mutate(&workspace, &selection, account)
			// The accepted offer must keep matching the (possibly mutated)
			// Tournament price so the earlier offer checks do not mask the
			// participant-validation branch under test.
			selection.AcceptedOffer = workspace.Tournament.Price

			_, err := svc.resolveRegistrationChild("cmd-1", account, selection, workspace)
			if !errors.Is(err, ErrRegistrationSelectionInvalid) {
				t.Fatalf("err = %v, want %v", err, ErrRegistrationSelectionInvalid)
			}
		})
	}
}

// TestResolveRegistrationChild_HappyPathIndividual catches a regression in
// the plan the server actually builds and durably binds: a wrong
// TournamentID/CompetitionID would misfile the child, a non-deterministic or
// unstable ChildCommandID would break retry idempotency (the umbrella
// receipt and Bookius request both key off it), and a wrong Payer.Role would
// let the wrong actor be billed.
func TestResolveRegistrationChild_HappyPathIndividual(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())
	workspace, account := validIndividualWorkspace(t)
	selection := RegistrationSelection{
		TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID(account),
		DisplayName: "Alex P", AcceptedOffer: workspace.Tournament.Price,
	}

	plan, err := svc.resolveRegistrationChild("cmd-individual-1", account, selection, workspace)
	if err != nil {
		t.Fatalf("resolveRegistrationChild() error = %v", err)
	}
	if plan.TournamentID != workspace.Tournament.ID {
		t.Fatalf("TournamentID = %v, want %v", plan.TournamentID, workspace.Tournament.ID)
	}
	if plan.CompetitionID != workspace.Tournament.CompetitionID {
		t.Fatalf("CompetitionID = %v, want %v", plan.CompetitionID, workspace.Tournament.CompetitionID)
	}
	if plan.ChildCommandID == "" {
		t.Fatal("ChildCommandID must not be empty")
	}
	if plan.ProposedEntryID == "" {
		t.Fatal("ProposedEntryID must not be empty")
	}
	if plan.ParticipantKind != contract4competios.ParticipantIndividual {
		t.Fatalf("ParticipantKind = %v, want %v", plan.ParticipantKind, contract4competios.ParticipantIndividual)
	}
	if plan.Payer.Role != contract4competios.EntryPayerApplicant {
		t.Fatalf("Payer.Role = %v, want %v (individual pays for themselves)", plan.Payer.Role, contract4competios.EntryPayerApplicant)
	}
	if plan.Fingerprint == "" {
		t.Fatal("Fingerprint must not be empty")
	}

	// Determinism: the same command ID against the same Tournament must
	// resolve to the same ChildCommandID, or a retry would dispatch a second,
	// unrelated child instead of resuming the first.
	again, err := svc.resolveRegistrationChild("cmd-individual-1", account, selection, workspace)
	if err != nil {
		t.Fatalf("second resolveRegistrationChild() error = %v", err)
	}
	if again.ChildCommandID != plan.ChildCommandID {
		t.Fatalf("ChildCommandID is not stable across calls: %q vs %q", again.ChildCommandID, plan.ChildCommandID)
	}
	if again.ProposedEntryID != plan.ProposedEntryID {
		t.Fatalf("ProposedEntryID is not stable across calls: %q vs %q", again.ProposedEntryID, plan.ProposedEntryID)
	}
}

// TestResolveRegistrationChild_HappyPathTeam catches a regression where a
// team/pair registration stops being billed to its captain (registrationPayerRole)
// even though the plan resolves successfully — a silent payer mixup is far
// worse than an outright rejection because nothing downstream would fail.
func TestResolveRegistrationChild_HappyPathTeam(t *testing.T) {
	t.Parallel()
	svc := newFailureRegistrationService(t, nil, time.Now())
	workspace, account := validIndividualWorkspace(t)
	workspace.Tournament.ParticipantKind = contract4competios.ParticipantTeam
	selection := RegistrationSelection{
		TournamentID: workspace.Tournament.ID, ParticipantID: ParticipantID("team-space-1"),
		DisplayName: "Club Raiders", AcceptedOffer: workspace.Tournament.Price,
		Roster: []RosterMember{{UserID: "member-1"}, {UserID: "member-2"}},
	}

	plan, err := svc.resolveRegistrationChild("cmd-team-1", account, selection, workspace)
	if err != nil {
		t.Fatalf("resolveRegistrationChild() error = %v", err)
	}
	if plan.ParticipantKind != contract4competios.ParticipantTeam {
		t.Fatalf("ParticipantKind = %v, want %v", plan.ParticipantKind, contract4competios.ParticipantTeam)
	}
	if plan.Payer.Role != contract4competios.EntryPayerCaptain {
		t.Fatalf("Payer.Role = %v, want %v (one captain pays once for the whole roster)", plan.Payer.Role, contract4competios.EntryPayerCaptain)
	}
	if len(plan.Roster) != 2 {
		t.Fatalf("Roster length = %d, want 2", len(plan.Roster))
	}
}

// ---------------------------------------------------------------------------
// dispatchDirectChild
// ---------------------------------------------------------------------------
//
// dispatchDirectChild is exercised through a real *Service backed by a small
// in-memory Repository fake, because it is the seam that ties this file's
// pure functions to the Competition capacity authority for real: a
// successful enrol, a full-capacity waitlist, and an error from
// registrationEntry() itself routed through failedRegistrationOutcome /
// registrationFailureDetail (items 1 and 2 above). dispatchBookOnlineChild
// was left untouched at its existing coverage: wiring it needs
// s.events.GetTournament and a working BookOnlineRegistrar/attempt-projection
// round trip on top of everything dispatchDirectChild already needs, and
// items 1-5 plus this dispatchDirectChild harness already deliver the
// highest-value coverage per statement for the time budgeted to this task.

// failureCompetitionRepo is a minimal in-memory Repository fake local to this
// file: Create/Get/Update backed by a mutex-guarded map, matching
// backend/competios/repository.go's Repository interface exactly.
type failureCompetitionRepo struct {
	mu           sync.Mutex
	competitions map[CompetitionID]*Competition
}

func (r *failureCompetitionRepo) Create(_ context.Context, competition *Competition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.competitions == nil {
		r.competitions = make(map[CompetitionID]*Competition)
	}
	clone, err := CloneCompetition(competition)
	if err != nil {
		return err
	}
	r.competitions[competition.ID] = clone
	return nil
}

func (r *failureCompetitionRepo) Get(_ context.Context, competitionID CompetitionID) (*Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.competitions[competitionID]
	if !ok {
		return nil, ErrCompetitionNotFound
	}
	return CloneCompetition(stored)
}

func (r *failureCompetitionRepo) Update(
	_ context.Context,
	competitionID CompetitionID,
	update func(*Competition) error,
) (*Competition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.competitions[competitionID]
	if !ok {
		return nil, ErrCompetitionNotFound
	}
	clone, err := CloneCompetition(stored)
	if err != nil {
		return nil, err
	}
	if err := update(clone); err != nil {
		return nil, err
	}
	r.competitions[competitionID] = clone
	return CloneCompetition(clone)
}

// failureEventRepoStub satisfies EventRepository. dispatchDirectChild and
// resolveRegistrationChild never call s.events (verified by reading both
// bodies), so every method here is unreachable dead weight required only to
// pass NewEventRegistrationService's non-nil-port guard.
type failureEventRepoStub struct{}

func (failureEventRepoStub) CreateEvent(context.Context, EventCreation, *Competition, CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error) {
	return EventRecord{}, TournamentRecord{}, nil, false, nil
}
func (failureEventRepoStub) AddTournament(context.Context, TournamentAddition, *Competition, CompetitionCreationReceipt) (EventRecord, TournamentRecord, *Competition, bool, error) {
	return EventRecord{}, TournamentRecord{}, nil, false, nil
}
func (failureEventRepoStub) PublishEvent(context.Context, EventPublication) (EventRecord, []TournamentRecord, bool, error) {
	return EventRecord{}, nil, false, nil
}
func (failureEventRepoStub) EnsureLegacyCompetitionWrapper(context.Context, LegacyCompetitionWrapper) (EventRecord, TournamentRecord, *Competition, LegacyCompetitionWrapperReceipt, bool, error) {
	return EventRecord{}, TournamentRecord{}, nil, LegacyCompetitionWrapperReceipt{}, false, nil
}
func (failureEventRepoStub) GetLegacyCompetitionWrapper(context.Context, CompetitionID) (LegacyCompetitionWrapperReceipt, error) {
	return LegacyCompetitionWrapperReceipt{}, ErrEventNotFound
}
func (failureEventRepoStub) GetEvent(context.Context, EventID) (EventRecord, error) {
	return EventRecord{}, ErrEventNotFound
}
func (failureEventRepoStub) GetEventBySlug(context.Context, string) (EventRecord, error) {
	return EventRecord{}, ErrEventNotFound
}
func (failureEventRepoStub) GetTournament(context.Context, TournamentID) (TournamentRecord, error) {
	return TournamentRecord{}, ErrEventNotFound
}
func (failureEventRepoStub) GetTournamentByCompetition(context.Context, CompetitionID) (TournamentRecord, error) {
	return TournamentRecord{}, ErrEventNotFound
}
func (failureEventRepoStub) ListEventTournaments(context.Context, EventID) ([]TournamentRecord, error) {
	return nil, nil
}
func (failureEventRepoStub) ListEventsByOwner(context.Context, SpaceID) ([]EventRecord, error) {
	return nil, nil
}
func (failureEventRepoStub) ListPublishedEvents(context.Context) ([]EventRecord, error) {
	return nil, nil
}

// failureRegistrationRepoStub satisfies EventRegistrationRepository, unused
// by dispatchDirectChild/resolveRegistrationChild for the same reason as
// failureEventRepoStub above.
type failureRegistrationRepoStub struct{}

func (failureRegistrationRepoStub) EnsureEventRegistrationReceipt(context.Context, EventRegistrationReceipt) (EventRegistrationReceipt, bool, error) {
	return EventRegistrationReceipt{}, false, nil
}
func (failureRegistrationRepoStub) GetEventRegistrationReceipt(context.Context, string) (EventRegistrationReceipt, error) {
	return EventRegistrationReceipt{}, ErrRegistrationNotFound
}
func (failureRegistrationRepoStub) ListEventRegistrationReceipts(context.Context, EventID, AccountID) ([]EventRegistrationReceipt, error) {
	return nil, nil
}
func (failureRegistrationRepoStub) RecordRegistrationChildOutcome(context.Context, string, TournamentID, RegistrationChildOutcome) (EventRegistrationReceipt, error) {
	return EventRegistrationReceipt{}, nil
}
func (failureRegistrationRepoStub) PutPaidParticipationAttempt(context.Context, PaidParticipationAttempt) (PaidParticipationAttempt, bool, error) {
	return PaidParticipationAttempt{}, false, nil
}
func (failureRegistrationRepoStub) GetPaidParticipationAttempt(context.Context, ParticipationPaymentAttemptID) (PaidParticipationAttempt, error) {
	return PaidParticipationAttempt{}, nil
}
func (failureRegistrationRepoStub) GetPaidParticipationAttemptByBooking(context.Context, BookingReference) (PaidParticipationAttempt, error) {
	return PaidParticipationAttempt{}, nil
}
func (failureRegistrationRepoStub) EnqueueAttendanceProjection(context.Context, AttendanceProjectionRecord) (AttendanceProjectionRecord, bool, error) {
	return AttendanceProjectionRecord{}, false, nil
}
func (failureRegistrationRepoStub) ListPendingAttendanceProjections(context.Context, int) ([]AttendanceProjectionRecord, error) {
	return nil, nil
}
func (failureRegistrationRepoStub) SettleAttendanceProjection(context.Context, EntryID, AttendanceProjectionState, AttendanceProjection, time.Time) (AttendanceProjectionRecord, error) {
	return AttendanceProjectionRecord{}, nil
}
func (failureRegistrationRepoStub) GetAttendanceProjection(context.Context, EntryID) (AttendanceProjectionRecord, error) {
	return AttendanceProjectionRecord{}, nil
}
func (failureRegistrationRepoStub) ListEventAttendanceProjections(context.Context, EventID) ([]AttendanceProjectionRecord, error) {
	return nil, nil
}

// failureOrganiserAuthorizerStub satisfies EventOrganiserAuthorizer, unused
// by dispatchDirectChild/resolveRegistrationChild.
type failureOrganiserAuthorizerStub struct{}

func (failureOrganiserAuthorizerStub) AuthorizeEventOrganiser(context.Context, contract4competios.CallerContext, SpaceID) error {
	return nil
}

// newDirectDispatchService builds a real *Service (repository + the shared
// internal-package ingress stubs for enrolment/adjudication/rulesets/
// scheduling/execution, so no new port stub types are declared here that
// might collide with another file in this package) plus a real
// *EventRegistrationService wrapping it, and a fresh two-capacity,
// individual-kind Competition already Create()'d into the repository.
func newDirectDispatchService(t *testing.T, now time.Time) (*EventRegistrationService, CompetitionID) {
	t.Helper()
	repo := &failureCompetitionRepo{}
	competitions, err := NewService(repo, ingressEnrollment{}, nil, ingressAdjudication{}, ingressRulesets{}, ingressScheduling{}, testExecutionProvider{})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	competition, err := NewCompetition(NewCompetitionInput{
		ID: CompetitionID("cmp-direct-1"), Name: "Direct Dispatch Cup", OwnerSpaceID: "space-1",
		GameID: "chess-raiders", RulesetVersion: "standard-v1", ParticipantKind: ParticipantKindPerson,
		Visibility: VisibilityPublic, EnrollmentPolicy: EnrollmentPolicyOpen,
		Format:    Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 1}, // capacity 2
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("NewCompetition() error = %v", err)
	}
	if err := repo.Create(t.Context(), competition); err != nil {
		t.Fatalf("repo.Create() error = %v", err)
	}
	svc := newFailureRegistrationService(t, competitions, now)
	return svc, competition.ID
}

func directPlan(competitionID CompetitionID, childCommandID, entryID, participantID string) RegistrationChildPlan {
	return RegistrationChildPlan{
		TournamentID: TournamentID("trn-direct-1"), CompetitionID: competitionID,
		CompetitionVersion: 1, TournamentVersion: 1, ChildCommandID: childCommandID,
		ProposedEntryID: EntryID(entryID), ParticipantKind: contract4competios.ParticipantIndividual,
		ParticipantID: ParticipantID(participantID), DisplayName: "Direct Dispatch Participant",
		FulfilmentMode: contract4competios.RegistrationFulfilmentDirect,
		Payer:          EntryPayerAuthority{AccountID: AccountID(participantID), Role: contract4competios.EntryPayerApplicant},
	}
}

// TestDispatchDirectChild_EnrollsWhenCapacityAvailable catches a regression
// where a successful enrol into a Competition with free capacity stops
// reporting Succeeded/Enrolled with the plan's own ProposedEntryID as the
// created Entry's ID — the umbrella receipt binds this exact ID, so a mismatch
// here would desynchronize the receipt from the real Entry.
func TestDispatchDirectChild_EnrollsWhenCapacityAvailable(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	svc, competitionID := newDirectDispatchService(t, now)
	plan := directPlan(competitionID, "cmd-enroll-1", "entry-enroll-1", "participant-enroll-1")

	outcome := svc.dispatchDirectChild(t.Context(), plan, now)
	if outcome.Status != RegistrationChildSucceeded {
		t.Fatalf("Status = %v, want %v (outcome=%+v)", outcome.Status, RegistrationChildSucceeded, outcome)
	}
	if outcome.Phase != RegistrationPhaseEnrolled {
		t.Fatalf("Phase = %v, want %v", outcome.Phase, RegistrationPhaseEnrolled)
	}
	if outcome.EntryID != plan.ProposedEntryID {
		t.Fatalf("EntryID = %v, want the plan's ProposedEntryID %v", outcome.EntryID, plan.ProposedEntryID)
	}
	if !outcome.UpdatedAt.Equal(now) {
		t.Fatalf("UpdatedAt = %v, want %v", outcome.UpdatedAt, now)
	}
}

// TestDispatchDirectChild_WaitlistsWhenFull catches a regression where a full
// Competition either rejects the child as a failure (which would be reported
// to the participant as "retry", when a retry can never help) or, worse,
// silently over-enrols past the Format's declared capacity.
func TestDispatchDirectChild_WaitlistsWhenFull(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 12, 30, 0, 0, time.UTC)
	svc, competitionID := newDirectDispatchService(t, now)

	// Fill the two-capacity Competition first.
	first := directPlan(competitionID, "cmd-fill-1", "entry-fill-1", "participant-fill-1")
	if outcome := svc.dispatchDirectChild(t.Context(), first, now); outcome.Status != RegistrationChildSucceeded {
		t.Fatalf("setup: first enrol Status = %v, want %v", outcome.Status, RegistrationChildSucceeded)
	}
	second := directPlan(competitionID, "cmd-fill-2", "entry-fill-2", "participant-fill-2")
	if outcome := svc.dispatchDirectChild(t.Context(), second, now); outcome.Status != RegistrationChildSucceeded {
		t.Fatalf("setup: second enrol Status = %v, want %v", outcome.Status, RegistrationChildSucceeded)
	}

	third := directPlan(competitionID, "cmd-fill-3", "entry-fill-3", "participant-fill-3")
	outcome := svc.dispatchDirectChild(t.Context(), third, now)
	if outcome.Status != RegistrationChildInProgress {
		t.Fatalf("Status = %v, want %v (a full Competition waitlists, it does not fail)", outcome.Status, RegistrationChildInProgress)
	}
	if outcome.Phase != RegistrationPhaseWaitlisted {
		t.Fatalf("Phase = %v, want %v", outcome.Phase, RegistrationPhaseWaitlisted)
	}
	if outcome.EntryID != "" {
		t.Fatalf("a waitlisted child must not report an EntryID yet, got %v", outcome.EntryID)
	}
}

// TestDispatchDirectChild_RegistrationEntryErrorRoutesThroughFailureMapping
// ties dispatchDirectChild to failedRegistrationOutcome/
// registrationFailureDetail for real: an invalid ParticipantKind on the plan
// makes registrationEntry() (called before the Competition is ever touched)
// return an error, which must come back as Failed/Retryable with the exact
// Detail registrationFailureDetail would produce for that error — not a raw
// error string, and not silently swallowed into a generic failure.
func TestDispatchDirectChild_RegistrationEntryErrorRoutesThroughFailureMapping(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 13, 0, 0, 0, time.UTC)
	svc, competitionID := newDirectDispatchService(t, now)
	plan := directPlan(competitionID, "cmd-bad-kind-1", "entry-bad-kind-1", "participant-bad-kind-1")
	plan.ParticipantKind = contract4competios.ParticipantKind("not-a-real-kind")

	outcome := svc.dispatchDirectChild(t.Context(), plan, now)
	if outcome.Status != RegistrationChildFailed {
		t.Fatalf("Status = %v, want %v", outcome.Status, RegistrationChildFailed)
	}
	if outcome.Phase != RegistrationPhaseRetryable {
		t.Fatalf("Phase = %v, want %v", outcome.Phase, RegistrationPhaseRetryable)
	}
	if outcome.Detail != registrationFailureDetail(ErrInvalidEventRecord) {
		t.Fatalf("Detail = %q, want registrationFailureDetail(ErrInvalidEventRecord) = %q",
			outcome.Detail, registrationFailureDetail(ErrInvalidEventRecord))
	}
	if outcome.Detail != "retry-required" {
		t.Fatalf("Detail = %q, want %q (an unmapped internal error must stay bounded)", outcome.Detail, "retry-required")
	}
}
