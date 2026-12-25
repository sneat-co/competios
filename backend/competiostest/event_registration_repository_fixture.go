package competiostest

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// registrationFixture authors valid registration aggregates for the shared
// suite. It builds them through the domain's own constructors and validators,
// so the suite can never certify a shape the service would refuse to write.
type registrationFixture struct {
	now time.Time
}

func newRegistrationFixture() registrationFixture {
	return registrationFixture{now: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
}

func (f registrationFixture) payloadHash(seed string) string {
	sum := sha256.Sum256([]byte("registration-conformance:" + seed))
	return hex.EncodeToString(sum[:])
}

// childPlan assembles one fully resolved child, fingerprint included. The
// fingerprint is computed rather than asserted so a suite scenario that varies
// any plan field automatically varies the digest the repository compares.
func (f registrationFixture) childPlan(commandID, seed string, amountMinor int64) competios.RegistrationChildPlan {
	price, mode := newOffer(seed, amountMinor)
	plan := competios.RegistrationChildPlan{TournamentID: competios.TournamentID("trn-" + seed),
		CompetitionID: competios.CompetitionID("cmp-" + seed), CompetitionVersion: 1, TournamentVersion: 1,
		ChildCommandID: commandID + ":" + seed, ProposedEntryID: competios.EntryID("ent-" + commandID + "-" + seed),
		ParticipantKind: contract4competios.ParticipantIndividual, ParticipantID: "acc-participant",
		DisplayName: "Alex Participant", Price: price, FulfilmentMode: mode,
		Payer: competios.EntryPayerAuthority{AccountID: "acc-participant", Role: contract4competios.EntryPayerApplicant}}
	plan.Fingerprint = must(competios.NewRegistrationChildFingerprint(plan))
	return must(plan, competios.ValidateRegistrationChildPlan(plan))
}

// receipt builds a freshly opened umbrella receipt: every child planned, none
// dispatched. Child seeds are given in ascending order because the stored
// dispatch order is part of what the repository validates.
func (f registrationFixture) receipt(commandID, eventID string, account competios.AccountID, seeds []string, amounts []int64) competios.EventRegistrationReceipt {
	receipt := competios.EventRegistrationReceipt{CommandID: commandID, PayloadHash: f.payloadHash(commandID),
		EventID: competios.EventID(eventID), EventVersion: 2, ApplicantAccountID: account,
		Children: make([]competios.RegistrationChildReceipt, 0, len(seeds)), CreatedAt: f.now, UpdatedAt: f.now}
	for index, seed := range seeds {
		plan := f.childPlan(commandID, seed, amounts[index])
		receipt.Children = append(receipt.Children, competios.RegistrationChildReceipt{Plan: plan,
			Outcome: competios.RegistrationChildOutcome{Status: competios.RegistrationChildInProgress,
				Phase: competios.RegistrationPhasePlanned, UpdatedAt: f.now}})
	}
	return must(receipt, competios.ValidateEventRegistrationReceipt(receipt))
}

func (f registrationFixture) succeeded(entryID competios.EntryID, at time.Time) competios.RegistrationChildOutcome {
	return competios.RegistrationChildOutcome{Status: competios.RegistrationChildSucceeded,
		Phase: competios.RegistrationPhaseEnrolled, EntryID: entryID, UpdatedAt: at}
}

func (f registrationFixture) failed(detail string, at time.Time) competios.RegistrationChildOutcome {
	return competios.RegistrationChildOutcome{Status: competios.RegistrationChildFailed,
		Phase: competios.RegistrationPhaseRetryable, Detail: detail, UpdatedAt: at}
}

// attempt builds a paid attempt projection whose offer checksum is derived,
// not supplied, because a hand-written checksum is exactly the drift the
// projection validator exists to catch.
func (f registrationFixture) attempt(
	seed, commandID string,
	state competios.ParticipationPaymentState,
	expiresAt *time.Time,
) competios.PaidParticipationAttempt {
	price, _ := newOffer(seed, 2500)
	attempt := competios.PaidParticipationAttempt{
		AttemptID:             contract4competios.ParticipationPaymentAttemptID("att-" + seed),
		RegistrationCommandID: contract4competios.CommandID(commandID),
		Tournament: contract4competios.TournamentIdentity{EventID: "evt-registration",
			TournamentID:  contract4competios.TournamentID("trn-" + seed),
			CompetitionID: contract4competios.CompetitionID("cmp-" + seed)},
		Price: price, BookingReference: contract4competios.BookingReference("bkg-" + seed),
		State: state, ExpiresAt: expiresAt}
	return must(attempt, competios.ValidatePaidParticipationAttemptProjection(attempt))
}

func (f registrationFixture) attendance(seed, commandID string, at time.Time) competios.AttendanceProjectionRecord {
	return competios.AttendanceProjectionRecord{EntryID: competios.EntryID("ent-" + seed),
		EventID: "evt-registration", TournamentID: competios.TournamentID("trn-" + seed),
		CompetitionID: competios.CompetitionID("cmp-" + seed), RegistrationCommandID: commandID,
		State: competios.AttendanceProjectionPending, EnqueuedAt: at, UpdatedAt: at}
}

// projection is a safe Eventius answer: two opaque references and a lowercase
// status, and deliberately nothing that could be dereferenced.
func (f registrationFixture) projection(seed, status string) competios.AttendanceProjection {
	return competios.AttendanceProjection{
		EventReference:      contract4competios.AttendanceEventReference("evn-" + seed),
		InvitationReference: contract4competios.AttendanceInvitationReference("inv-" + seed),
		Status:              status}
}
