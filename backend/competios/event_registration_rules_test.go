package competios

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func paidPlan(t *testing.T, tournamentID TournamentID) RegistrationChildPlan {
	t.Helper()
	price, mode, err := NewParticipationOffer("offer-1", 1, ParticipationOfferInput{AmountMinor: 2500, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	plan := directPlan("cmp-1", "child-"+string(tournamentID), "ent-"+string(tournamentID), "acc-1")
	plan.TournamentID, plan.Price, plan.FulfilmentMode = tournamentID, price, mode
	return fingerprinted(t, plan)
}

func fingerprinted(t *testing.T, plan RegistrationChildPlan) RegistrationChildPlan {
	t.Helper()
	fingerprint, err := NewRegistrationChildFingerprint(plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.Fingerprint = fingerprint
	return plan
}

func childOutcome(status RegistrationChildStatus, phase RegistrationChildPhase) RegistrationChildOutcome {
	outcome := RegistrationChildOutcome{Status: status, Phase: phase, AttemptID: "att-1", BookingReference: "bkg-1", UpdatedAt: testNow}
	if status == RegistrationChildSucceeded {
		outcome.EntryID = "ent-1"
	}
	return outcome
}

func registrationReceipt(t *testing.T) *EventRegistrationReceipt {
	t.Helper()
	receipt := EventRegistrationReceipt{CommandID: "register-1", PayloadHash: strings.Repeat("a", 64), EventID: "evt-1", EventVersion: 1,
		ApplicantAccountID: "acc-1", CreatedAt: testNow, UpdatedAt: testNow}
	for _, id := range []TournamentID{"trn-1", "trn-2"} {
		receipt.Children = append(receipt.Children, RegistrationChildReceipt{Plan: paidPlan(t, id),
			Outcome: RegistrationChildOutcome{Status: RegistrationChildInProgress, Phase: RegistrationPhasePlanned, UpdatedAt: testNow}})
	}
	return &receipt
}

func TestRegistrationPlansAreRefused(t *testing.T) {
	t.Parallel()
	fixture := func() *RegistrationChildPlan { plan := paidPlan(t, "trn-1"); return &plan }
	validate := func(plan *RegistrationChildPlan) error { return ValidateRegistrationChildPlan(*plan) }
	checkRefusedChanges(t, fixture, validate, ErrInvalidRegistrationCommand, map[string]func(*RegistrationChildPlan){
		"no Tournament": func(plan *RegistrationChildPlan) { plan.TournamentID = "" },
		"captain of an individual": func(plan *RegistrationChildPlan) {
			plan.Payer.Role = contract4competios.EntryPayerCaptain
			*plan = fingerprinted(t, *plan)
		},
		"applicant of a team": func(plan *RegistrationChildPlan) {
			plan.ParticipantKind = contract4competios.ParticipantTeam
			*plan = fingerprinted(t, *plan)
		},
		"endless roster": func(plan *RegistrationChildPlan) {
			plan.Roster = make([]RosterMember, 257)
			*plan = fingerprinted(t, *plan)
		},
		"changed after its fingerprint": func(plan *RegistrationChildPlan) { plan.DisplayName = "Somebody Else" },
	})
	checkRefusedChanges(t, fixture, validate, ErrInvalidParticipationOffer, map[string]func(*RegistrationChildPlan){
		"changed price": func(plan *RegistrationChildPlan) { plan.Price.AmountMinor-- },
	})
	guardian := fixture()
	guardian.Payer.Role = contract4competios.EntryPayerGuardian
	*guardian = fingerprinted(t, *guardian)
	if err := validate(guardian); err != nil {
		t.Errorf("a guardian cannot pay for an individual: %v", err)
	}
	if role, err := registrationPayerRole("robot"); role != "" || !errors.Is(err, ErrInvalidRegistrationCommand) {
		t.Errorf("an unknown kind has the payer %q, %v", role, err)
	}
}

func TestRegistrationOutcomesAreRefused(t *testing.T) {
	t.Parallel()
	validate := func(outcome *RegistrationChildOutcome) error { return ValidateRegistrationChildOutcome(*outcome) }
	for status, changes := range map[RegistrationChildStatus]map[string]func(*RegistrationChildOutcome){
		RegistrationChildSucceeded: {
			"no Entry":     func(outcome *RegistrationChildOutcome) { outcome.EntryID = "" },
			"failed phase": func(outcome *RegistrationChildOutcome) { outcome.Phase = RegistrationPhaseExpired },
		},
		RegistrationChildInProgress: {
			"final phase":            func(outcome *RegistrationChildOutcome) { outcome.Phase = RegistrationPhaseConfirmed },
			"no time":                func(outcome *RegistrationChildOutcome) { outcome.UpdatedAt = time.Time{} },
			"padded detail":          func(outcome *RegistrationChildOutcome) { outcome.Detail = " full" },
			"endless detail":         func(outcome *RegistrationChildOutcome) { outcome.Detail = strings.Repeat("x", 201) },
			"booking with a space":   func(outcome *RegistrationChildOutcome) { outcome.BookingReference = "bkg 1" },
			"attempt with a newline": func(outcome *RegistrationChildOutcome) { outcome.AttemptID = "att\n1" },
			"unknown status":         func(outcome *RegistrationChildOutcome) { outcome.Status = "lost" },
			"unknown status and phase": func(outcome *RegistrationChildOutcome) {
				outcome.Status, outcome.Phase = "", ""
			},
		},
		RegistrationChildFailed: {
			"an Entry":     func(outcome *RegistrationChildOutcome) { outcome.EntryID = "ent-1" },
			"active phase": func(outcome *RegistrationChildOutcome) { outcome.Phase = RegistrationPhaseHoldActive },
		},
	} {
		for _, phase := range registrationPhases[status] {
			checkRefusedChanges(t, func() *RegistrationChildOutcome {
				outcome := childOutcome(status, phase)
				return &outcome
			}, validate, ErrInvalidRegistrationCommand, changes)
		}
	}
}

func TestRegistrationReceiptsAreRefused(t *testing.T) {
	t.Parallel()
	checkRefusedChanges(t, func() *EventRegistrationReceipt { return registrationReceipt(t) },
		func(receipt *EventRegistrationReceipt) error { return ValidateEventRegistrationReceipt(*receipt) },
		ErrInvalidRegistrationCommand, map[string]func(*EventRegistrationReceipt){
			"no children":        func(receipt *EventRegistrationReceipt) { receipt.Children = nil },
			"updated too early":  func(receipt *EventRegistrationReceipt) { receipt.UpdatedAt = testNow.Add(-time.Second) },
			"children reordered": func(receipt *EventRegistrationReceipt) { slices.Reverse(receipt.Children) },
			"damaged plan":       func(receipt *EventRegistrationReceipt) { receipt.Children[1].Plan.DisplayName = "" },
			"damaged outcome":    func(receipt *EventRegistrationReceipt) { receipt.Children[1].Outcome.Status = "" },
		})
}

func TestRegistrationOutcomeTransitions(t *testing.T) {
	t.Parallel()
	enrolled := childOutcome(RegistrationChildSucceeded, RegistrationPhaseEnrolled)
	held := childOutcome(RegistrationChildInProgress, RegistrationPhaseHoldActive)
	expired := childOutcome(RegistrationChildFailed, RegistrationPhaseExpired)
	with := func(outcome RegistrationChildOutcome, change func(*RegistrationChildOutcome)) RegistrationChildOutcome {
		change(&outcome)
		return outcome
	}
	rebooked := func(outcome *RegistrationChildOutcome) { outcome.BookingReference = "bkg-2" }
	otherEntry := func(outcome *RegistrationChildOutcome) { outcome.EntryID = "ent-2" }
	for name, test := range map[string]struct {
		current, next RegistrationChildOutcome
		want          error
	}{
		"payment confirmed":     {current: held, next: enrolled},
		"hold expired":          {current: held, next: expired},
		"retry after expiry":    {current: expired, next: held},
		"repeated success":      {current: enrolled, next: enrolled},
		"success undone":        {current: enrolled, next: held, want: ErrRegistrationOutcomeFinal},
		"another Entry":         {current: enrolled, next: with(enrolled, otherEntry), want: ErrRegistrationOutcomeFinal},
		"another pending Entry": {current: with(held, otherEntry), next: enrolled, want: ErrRegistrationOutcomeFinal},
		"another booking":       {current: held, next: with(held, rebooked), want: ErrRegistrationOutcomeFinal},
		"back in time": {current: held, next: with(held, func(outcome *RegistrationChildOutcome) { outcome.UpdatedAt = testNow.Add(-1) }),
			want: ErrInvalidRegistrationCommand},
		"invalid": {current: held, want: ErrInvalidRegistrationCommand},
	} {
		if err := ValidateRegistrationOutcomeTransition(test.current, test.next); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
}

func TestApplyRegistrationChildOutcome(t *testing.T) {
	t.Parallel()
	receipt := *registrationReceipt(t)
	later := childOutcome(RegistrationChildSucceeded, RegistrationPhaseConfirmed)
	later.UpdatedAt = testNow.Add(time.Minute)
	if receipt.Complete() || receipt.Succeeded() || (EventRegistrationReceipt{}).Complete() || (EventRegistrationReceipt{}).Succeeded() {
		t.Error("a registration is complete before its children are")
	}
	updated, err := ApplyRegistrationChildOutcome(receipt, "trn-2", later)
	if err != nil || updated.Complete() || updated.Children[1].Outcome != later || updated.Children[0].Outcome != receipt.Children[0].Outcome ||
		!updated.UpdatedAt.Equal(later.UpdatedAt) || receipt.Children[1].Outcome == later {
		t.Fatalf("apply = %+v, %v", updated, err)
	}
	failed, err := ApplyRegistrationChildOutcome(updated, "trn-1", childOutcome(RegistrationChildFailed, RegistrationPhaseExpired))
	if err != nil || !failed.Complete() || failed.Succeeded() || !failed.UpdatedAt.Equal(later.UpdatedAt) {
		t.Fatalf("partial outcome = %+v, %v", failed, err)
	}
	undone := childOutcome(RegistrationChildFailed, RegistrationPhaseExpired)
	undone.UpdatedAt = later.UpdatedAt
	damaged := CloneEventRegistrationReceipt(receipt)
	damaged.EventVersion = 0
	for name, test := range map[string]struct {
		receipt EventRegistrationReceipt
		id      TournamentID
		outcome RegistrationChildOutcome
		want    error
	}{
		"foreign Tournament": {receipt, "trn-3", later, ErrRegistrationNotFound},
		"final child":        {updated, "trn-2", undone, ErrRegistrationOutcomeFinal},
		"damaged receipt":    {damaged, "trn-1", later, ErrInvalidRegistrationCommand},
	} {
		if result, err := ApplyRegistrationChildOutcome(test.receipt, test.id, test.outcome); !errors.Is(err, test.want) || result.CommandID != "" {
			t.Errorf("%s: %+v, %v, want %v", name, result, err, test.want)
		}
	}
	other := CloneEventRegistrationReceipt(receipt)
	other.Children[0].Plan.Fingerprint = strings.Repeat("b", 64)
	if SameRegistrationCommand(receipt, other) || !SameRegistrationCommand(receipt, updated) {
		t.Error("commands are not compared by the plans of their children")
	}
}

func TestPaidAttempts(t *testing.T) {
	t.Parallel()
	expires := testNow.Add(time.Hour)
	fixture := func() *PaidParticipationAttempt {
		return &PaidParticipationAttempt{AttemptID: "att-1", RegistrationCommandID: "register-1", BookingReference: "bkg-1",
			Tournament: contract4competios.TournamentIdentity{EventID: "evt-1", TournamentID: "trn-1", CompetitionID: "cmp-1"},
			Price:      paidPlan(t, "trn-1").Price, State: contract4competios.ParticipationPaymentHeld, ExpiresAt: &expires}
	}
	validate := func(attempt *PaidParticipationAttempt) error {
		return ValidatePaidAttemptTransition(*fixture(), *attempt)
	}
	checkRefusedChanges(t, fixture, validate, ErrInvalidRegistrationCommand, map[string]func(*PaidParticipationAttempt){
		"hold without expiry":  func(attempt *PaidParticipationAttempt) { attempt.ExpiresAt = nil },
		"attempt with a space": func(attempt *PaidParticipationAttempt) { attempt.AttemptID = "att 1" },
		"event with a space":   func(attempt *PaidParticipationAttempt) { attempt.Tournament.EventID = "evt 1" },
	})
	checkRefusedChanges(t, fixture, validate, ErrInvalidParticipationOffer, map[string]func(*PaidParticipationAttempt){
		"changed price": func(attempt *PaidParticipationAttempt) { attempt.Price.AmountMinor-- },
	})
	checkRefusedChanges(t, fixture, validate, ErrRegistrationOutcomeFinal, map[string]func(*PaidParticipationAttempt){
		"another booking": func(attempt *PaidParticipationAttempt) { attempt.BookingReference = "bkg-2" },
	})

	states := []contract4competios.ParticipationPaymentState{contract4competios.ParticipationPaymentAwaitingCheckout,
		contract4competios.ParticipationPaymentHeld, contract4competios.ParticipationPaymentPaid, contract4competios.ParticipationPaymentFailed,
		contract4competios.ParticipationPaymentExpired, contract4competios.ParticipationPaymentRefunded}
	for from, allowed := range map[contract4competios.ParticipationPaymentState][]contract4competios.ParticipationPaymentState{
		contract4competios.ParticipationPaymentHeld:     states,
		contract4competios.ParticipationPaymentPaid:     {contract4competios.ParticipationPaymentPaid, contract4competios.ParticipationPaymentRefunded},
		contract4competios.ParticipationPaymentExpired:  {contract4competios.ParticipationPaymentExpired, contract4competios.ParticipationPaymentRefunded},
		contract4competios.ParticipationPaymentRefunded: {contract4competios.ParticipationPaymentRefunded},
	} {
		for _, to := range states {
			current, next := *fixture(), *fixture()
			current.State, next.State = from, to
			err := ValidatePaidAttemptTransition(current, next)
			if want := slices.Contains(allowed, to); want != (err == nil) || !want && !errors.Is(err, ErrRegistrationOutcomeFinal) {
				t.Errorf("%s to %s: %v", from, to, err)
			}
		}
	}
}

func attendanceRow(state AttendanceProjectionState) *AttendanceProjectionRecord {
	record := AttendanceProjectionRecord{EntryID: "ent-1", EventID: "evt-1", TournamentID: "trn-1", CompetitionID: "cmp-1",
		RegistrationCommandID: "register-1", State: state, EnqueuedAt: testNow, UpdatedAt: testNow}
	if state != AttendanceProjectionPending {
		record.Projection = AttendanceProjection{EventReference: "evn-1", InvitationReference: "inv-1", Status: "invited"}
	}
	return &record
}

func TestAttendanceProjectionsAreRefused(t *testing.T) {
	t.Parallel()
	checkRefusedChanges(t, func() *AttendanceProjectionRecord { return attendanceRow(AttendanceProjectionDelivered) },
		func(record *AttendanceProjectionRecord) error {
			return ValidateAttendanceProjectionTransition(*attendanceRow(AttendanceProjectionDelivered), *record)
		}, ErrInvalidAttendanceProjection, map[string]func(*AttendanceProjectionRecord){
			"no Entry":                  func(record *AttendanceProjectionRecord) { record.EntryID = "" },
			"another Entry":             func(record *AttendanceProjectionRecord) { record.EntryID = "ent-2" },
			"unknown state":             func(record *AttendanceProjectionRecord) { record.State = "lost" },
			"no answer":                 func(record *AttendanceProjectionRecord) { record.Projection = AttendanceProjection{} },
			"shouted status":            func(record *AttendanceProjectionRecord) { record.Projection.Status = "INVITED" },
			"endless invitation":        func(record *AttendanceProjectionRecord) { record.Projection.InvitationReference = longReference },
			"invitation by link":        func(record *AttendanceProjectionRecord) { record.Projection.InvitationReference = "https://rsvp" },
			"another invitation":        func(record *AttendanceProjectionRecord) { record.Projection.InvitationReference = "inv-2" },
			"another attendance event":  func(record *AttendanceProjectionRecord) { record.Projection.EventReference = "evn-2" },
			"pending with an answer":    func(record *AttendanceProjectionRecord) { record.State = AttendanceProjectionPending },
			"delivered before enqueued": func(record *AttendanceProjectionRecord) { record.UpdatedAt = testNow.Add(-1) },
		})
	if validOpaqueReference("") {
		t.Error("an empty reference is accepted")
	}
}

var longReference = contract4competios.AttendanceInvitationReference(strings.Repeat("i", 129))

func TestAttendanceProjectionTransitions(t *testing.T) {
	t.Parallel()
	states := []AttendanceProjectionState{AttendanceProjectionPending, AttendanceProjectionDelivered, AttendanceProjectionRevokePending, AttendanceProjectionRevoked}
	for from, allowed := range map[AttendanceProjectionState][]AttendanceProjectionState{
		AttendanceProjectionPending:       states,
		AttendanceProjectionDelivered:     states[1:],
		AttendanceProjectionRevokePending: states[2:],
		AttendanceProjectionRevoked:       states[3:],
	} {
		for _, to := range states {
			current := *attendanceRow(from)
			current.Projection = AttendanceProjection{} // so that only the states decide
			err := ValidateAttendanceProjectionTransition(current, *attendanceRow(to))
			if want := slices.Contains(allowed, to); want != (err == nil) || !want && !errors.Is(err, ErrInvalidAttendanceProjection) {
				t.Errorf("%s to %s: %v", from, to, err)
			}
		}
	}
}

func TestBookOnlineAdmission(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		competition Competition
		capacity    uint16
		err         error
	}{
		"knockout":       {Competition{Format: knockout, EnrollmentPolicy: EnrollmentPolicyOpen}, 2, nil},
		"no ceiling":     {Competition{Format: Format{Kind: FormatKindRoundRobin}, EnrollmentPolicy: EnrollmentPolicyInviteOnly}, 1<<16 - 1, nil},
		"unknown format": {Competition{EnrollmentPolicy: EnrollmentPolicyOpen}, 0, ErrInvalidFormat},
		"unknown policy": {Competition{Format: knockout}, 2, ErrInvalidCompetition},
	} {
		capacity, policy, err := bookOnlineAdmission(&test.competition)
		if capacity != test.capacity || !errors.Is(err, test.err) || (policy == "") != (err != nil) {
			t.Errorf("%s: %d, %q, %v", name, capacity, policy, err)
		}
	}
}

func TestRegistrationEntryNamesWhoAccepted(t *testing.T) {
	t.Parallel()
	for kind, want := range map[contract4competios.ParticipantKind]string{
		contract4competios.ParticipantIndividual: "self", contract4competios.ParticipantPair: "captain", contract4competios.ParticipantTeam: "captain",
	} {
		plan := directPlan("cmp-1", "child-1", "ent-1", "acc-1")
		plan.ParticipantKind = kind
		entry, err := registrationEntry(plan, testNow)
		if err != nil || entry.Acceptance != (EntryAcceptance{ActorUserID: "acc-1", ActorRole: want,
			EvidenceID: RegistrationEnrollmentEvidencePrefix + "child-1", AcceptedAt: testNow}) {
			t.Errorf("%s: %+v, %v", kind, entry.Acceptance, err)
		}
	}
	if child, found := registrationReceipt(t).Child("trn-3"); found || child.Plan.TournamentID != "" {
		t.Errorf("a receipt has a child for a Tournament it does not name: %+v", child)
	}
}
