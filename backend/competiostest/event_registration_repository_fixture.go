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

// offer returns a server-authored participation offer and the mode it forces.
// A positive amount is Book Online and a zero amount is direct, which is the
// same derivation the organiser surface uses.
func (f registrationFixture) offer(seed string, amountMinor int64) (competios.ParticipationPrice, competios.RegistrationFulfilmentMode, error) {
	return competios.NewParticipationOffer(contract4competios.ParticipationPriceOfferID("ofr-"+seed), 1,
		competios.ParticipationOfferInput{AmountMinor: amountMinor, Currency: "EUR"})
}

// childPlan assembles one fully resolved child, fingerprint included. The
// fingerprint is computed rather than asserted so a suite scenario that varies
// any plan field automatically varies the digest the repository compares.
func (f registrationFixture) childPlan(commandID, seed string, amountMinor int64) (competios.RegistrationChildPlan, error) {
	price, mode, err := f.offer(seed, amountMinor)
	if err != nil {
		return competios.RegistrationChildPlan{}, err
	}
	plan := competios.RegistrationChildPlan{TournamentID: competios.TournamentID("trn-" + seed),
		CompetitionID: competios.CompetitionID("cmp-" + seed), CompetitionVersion: 1, TournamentVersion: 1,
		ChildCommandID: commandID + ":" + seed, ProposedEntryID: competios.EntryID("ent-" + commandID + "-" + seed),
		ParticipantKind: contract4competios.ParticipantIndividual, ParticipantID: "acc-participant",
		DisplayName: "Alex Participant", Price: price, FulfilmentMode: mode,
		Payer: competios.EntryPayerAuthority{AccountID: "acc-participant", Role: contract4competios.EntryPayerApplicant}}
	if plan.Fingerprint, err = competios.NewRegistrationChildFingerprint(plan); err != nil {
		return competios.RegistrationChildPlan{}, err
	}
	if err = competios.ValidateRegistrationChildPlan(plan); err != nil {
		return competios.RegistrationChildPlan{}, err
	}
	return plan, nil
}

// receipt builds a freshly opened umbrella receipt: every child planned, none
// dispatched. Child seeds are given in ascending order because the stored
// dispatch order is part of what the repository validates.
func (f registrationFixture) receipt(commandID, eventID string, account competios.AccountID, seeds []string, amounts []int64) (competios.EventRegistrationReceipt, error) {
	receipt := competios.EventRegistrationReceipt{CommandID: commandID, PayloadHash: f.payloadHash(commandID),
		EventID: competios.EventID(eventID), EventVersion: 2, ApplicantAccountID: account,
		Children: make([]competios.RegistrationChildReceipt, 0, len(seeds)), CreatedAt: f.now, UpdatedAt: f.now}
	for index, seed := range seeds {
		plan, err := f.childPlan(commandID, seed, amounts[index])
		if err != nil {
			return competios.EventRegistrationReceipt{}, err
		}
		receipt.Children = append(receipt.Children, competios.RegistrationChildReceipt{Plan: plan,
			Outcome: competios.RegistrationChildOutcome{Status: competios.RegistrationChildInProgress,
				Phase: competios.RegistrationPhasePlanned, UpdatedAt: f.now}})
	}
	if err := competios.ValidateEventRegistrationReceipt(receipt); err != nil {
		return competios.EventRegistrationReceipt{}, err
	}
	return receipt, nil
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
) (competios.PaidParticipationAttempt, error) {
	price, _, err := f.offer(seed, 2500)
	if err != nil {
		return competios.PaidParticipationAttempt{}, err
	}
	attempt := competios.PaidParticipationAttempt{
		AttemptID:             contract4competios.ParticipationPaymentAttemptID("att-" + seed),
		RegistrationCommandID: contract4competios.CommandID(commandID),
		Tournament: contract4competios.TournamentIdentity{EventID: "evt-registration",
			TournamentID:  contract4competios.TournamentID("trn-" + seed),
			CompetitionID: contract4competios.CompetitionID("cmp-" + seed)},
		Price: price, BookingReference: contract4competios.BookingReference("bkg-" + seed),
		State: state, ExpiresAt: expiresAt}
	if err = competios.ValidatePaidParticipationAttemptProjection(attempt); err != nil {
		return competios.PaidParticipationAttempt{}, err
	}
	return attempt, nil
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
