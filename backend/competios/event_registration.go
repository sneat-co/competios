package competios

import (
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// MaxEventRegistrationTournaments is the Feature's hard cap on one umbrella
// registration command. Two is deliberate: a bounded coordination receipt over
// two Competitions is resumable and explainable, while an unbounded one would
// be a distributed transaction nobody can honestly claim to roll back.
const MaxEventRegistrationTournaments = 2

type AccountID = contract4competios.AccountID
type BookingReference = contract4competios.BookingReference
type ParticipationPaymentAttemptID = contract4competios.ParticipationPaymentAttemptID
type ParticipationPaymentState = contract4competios.ParticipationPaymentState
type PaidParticipationAttempt = contract4competios.PaidParticipationAttempt
type AttendanceProjection = contract4competios.AttendanceProjection
type EntryPayerAuthority = contract4competios.EntryPayerAuthority

// RegistrationChildStatus is the participant-visible verdict for one
// Tournament inside one Event registration. Children are independent: a
// partial umbrella outcome is a real, final answer for the child that
// succeeded, never an all-or-nothing claim over both Competitions.
type RegistrationChildStatus string

const (
	RegistrationChildSucceeded  RegistrationChildStatus = "succeeded"
	RegistrationChildFailed     RegistrationChildStatus = "failed"
	RegistrationChildInProgress RegistrationChildStatus = "in-progress"
)

// RegistrationChildPhase says why a child is where it is. Phases are named
// after the participant's own experience rather than after an internal state
// machine, because they are rendered directly under Event registration.
type RegistrationChildPhase string

const (
	RegistrationPhasePlanned          RegistrationChildPhase = "planned"
	RegistrationPhaseEnrolled         RegistrationChildPhase = "enrolled"
	RegistrationPhaseConfirmed        RegistrationChildPhase = "confirmed"
	RegistrationPhaseWaitlisted       RegistrationChildPhase = "waitlisted"
	RegistrationPhaseApprovalPending  RegistrationChildPhase = "approval_pending"
	RegistrationPhaseAwaitingCheckout RegistrationChildPhase = "awaiting_checkout"
	RegistrationPhaseHoldActive       RegistrationChildPhase = "hold_active"
	RegistrationPhaseAwaitingConfirm  RegistrationChildPhase = "awaiting_confirmation"
	RegistrationPhaseRetryable        RegistrationChildPhase = "retryable"
	RegistrationPhaseExpired          RegistrationChildPhase = "expired"
	RegistrationPhaseRefunded         RegistrationChildPhase = "refunded"
)

// RegistrationSelection is one untrusted Tournament choice from a restored
// registration draft. The accepted offer travels with it so a stale price the
// participant saw is detected instead of silently repriced; every trusted fact
// (Competition mapping, current offer, capacity, payer authority) is resolved
// by the server.
type RegistrationSelection struct {
	TournamentID      TournamentID
	ParticipantID     ParticipantID
	DisplayName       string
	PublicDisplayName bool
	Roster            []RosterMember
	AcceptedOffer     ParticipationPrice
}

// EventRegistrationCommand is the one durable umbrella command a participant
// submits after sign-in. Its ID is stable across retries: the same ID with the
// same selection resumes, and the same ID with a changed selection fails
// closed rather than dispatching a second child.
type EventRegistrationCommand struct {
	CommandID            string
	EventID              EventID
	ExpectedEventVersion int64
	ApplicantAccountID   AccountID
	Selections           []RegistrationSelection
}

// RegistrationChildPlan is the fully resolved, server-owned description of one
// child before anything is written. It is what the umbrella receipt binds and
// what the child fingerprint digests, so a resumed command can prove it is
// resuming the same work rather than new work under an old name.
type RegistrationChildPlan struct {
	TournamentID       TournamentID                       `json:"tournamentId"`
	CompetitionID      CompetitionID                      `json:"competitionId"`
	CompetitionVersion int64                              `json:"competitionVersion"`
	TournamentVersion  int64                              `json:"tournamentVersion"`
	ChildCommandID     string                             `json:"childCommandID"`
	ProposedEntryID    EntryID                            `json:"proposedEntryId"`
	ParticipantKind    contract4competios.ParticipantKind `json:"participantKind"`
	ParticipantID      ParticipantID                      `json:"participantID"`
	DisplayName        string                             `json:"displayName"`
	PublicDisplayName  bool                               `json:"publicDisplayName,omitempty"`
	Roster             []RosterMember                     `json:"roster,omitempty"`
	Price              ParticipationPrice                 `json:"price"`
	FulfilmentMode     RegistrationFulfilmentMode         `json:"fulfilmentMode"`
	Payer              EntryPayerAuthority                `json:"payer"`
	Fingerprint        string                             `json:"fingerprint"`
}

// EventRegistrationPlan is the prevalidated whole. Building one writes
// nothing, which is what lets an unauthenticated participant fill and restore
// a complete draft without an Event receipt, a Competition attempt or an
// anonymous identity existing anywhere.
type EventRegistrationPlan struct {
	EventID      EventID                 `json:"eventId"`
	EventVersion int64                   `json:"eventVersion"`
	EventSlug    string                  `json:"eventSlug"`
	PayloadHash  string                  `json:"payloadHash"`
	Children     []RegistrationChildPlan `json:"children"`
}

// RegistrationChildOutcome is the durable per-child answer. It holds the
// booking reference and payment attempt identity Competios is allowed to keep
// and deliberately no checkout URL, provider token or payment credential.
type RegistrationChildOutcome struct {
	Status           RegistrationChildStatus       `json:"status"`
	Phase            RegistrationChildPhase        `json:"phase"`
	EntryID          EntryID                       `json:"entryId,omitempty"`
	AttemptID        ParticipationPaymentAttemptID `json:"attemptID,omitempty"`
	BookingReference BookingReference              `json:"bookingReference,omitempty"`
	Detail           string                        `json:"detail,omitempty"`
	UpdatedAt        time.Time                     `json:"updatedAt"`
}

// RegistrationChildReceipt binds one child's immutable plan to its current
// outcome. The plan half never changes after the umbrella receipt is created;
// only the outcome half advances.
type RegistrationChildReceipt struct {
	Plan    RegistrationChildPlan    `json:"plan"`
	Outcome RegistrationChildOutcome `json:"outcome"`
}

// EventRegistrationReceipt is the small umbrella coordination receipt. It
// records the Event version, both exact Tournament IDs in ascending opaque-ID
// byte order, their immutable Competition mappings and versions, the accepted
// offers and modes, and deterministic child IDs and fingerprints. It copies no
// Competition state: the Competitions remain the authority for their Entries.
type EventRegistrationReceipt struct {
	CommandID          string                     `json:"commandID"`
	PayloadHash        string                     `json:"payloadHash"`
	EventID            EventID                    `json:"eventId"`
	EventVersion       int64                      `json:"eventVersion"`
	ApplicantAccountID AccountID                  `json:"applicantAccountID"`
	Children           []RegistrationChildReceipt `json:"children"`
	CreatedAt          time.Time                  `json:"createdAt"`
	UpdatedAt          time.Time                  `json:"updatedAt"`
}

// Complete reports whether every child reached a terminal state. A failed
// child is terminal for this attempt but retryable by the same umbrella
// command, so it does not make the registration successful.
func (r EventRegistrationReceipt) Complete() bool {
	for _, child := range r.Children {
		if child.Outcome.Status == RegistrationChildInProgress {
			return false
		}
	}
	return len(r.Children) > 0
}

func (r EventRegistrationReceipt) Succeeded() bool {
	for _, child := range r.Children {
		if child.Outcome.Status != RegistrationChildSucceeded {
			return false
		}
	}
	return len(r.Children) > 0
}

func (r EventRegistrationReceipt) Child(id TournamentID) (RegistrationChildReceipt, bool) {
	for _, child := range r.Children {
		if child.Plan.TournamentID == id {
			return child, true
		}
	}
	return RegistrationChildReceipt{}, false
}

func CloneEventRegistrationReceipt(value EventRegistrationReceipt) EventRegistrationReceipt {
	children := make([]RegistrationChildReceipt, len(value.Children))
	for index, child := range value.Children {
		child.Plan.Roster = append([]RosterMember(nil), child.Plan.Roster...)
		children[index] = child
	}
	value.Children = children
	return value
}

func EventRegistrationReceiptsEqual(left, right EventRegistrationReceipt) bool {
	leftHash, leftErr := canonicalSHA256(left)
	rightHash, rightErr := canonicalSHA256(right)
	return leftErr == nil && rightErr == nil && leftHash == rightHash
}

// NewRegistrationChildFingerprint is the one place a child's identity-bearing
// digest is computed. The outcome is deliberately excluded: a fingerprint
// describes the work, so it stays stable while the work progresses.
func NewRegistrationChildFingerprint(plan RegistrationChildPlan) (string, error) {
	plan.Fingerprint = ""
	return canonicalSHA256(plan)
}

func ValidateRegistrationChildPlan(value RegistrationChildPlan) error {
	if ValidateTournamentID(value.TournamentID) != nil || ValidateCompetitionID(value.CompetitionID) != nil ||
		value.CompetitionVersion < 1 || value.TournamentVersion < 1 || !validCommandID(value.ChildCommandID) ||
		!validCommandID(string(value.ProposedEntryID)) || !validContractParticipantKind(value.ParticipantKind) ||
		value.ParticipantID == "" || !validEventText(value.DisplayName, 1, 120) ||
		!validCanonicalSHA256(value.Fingerprint) || value.Payer.AccountID == "" {
		return ErrInvalidRegistrationCommand
	}
	if err := ValidateParticipationOffer(value.Price, value.FulfilmentMode); err != nil {
		return err
	}
	if !validRegistrationPayer(value.ParticipantKind, value.Payer.Role) || len(value.Roster) > 256 {
		return ErrInvalidRegistrationCommand
	}
	expected, err := NewRegistrationChildFingerprint(value)
	if err != nil || expected != value.Fingerprint {
		return ErrInvalidRegistrationCommand
	}
	return nil
}

// ValidateRegistrationChildOutcome refuses any status/phase pairing the
// participant-facing vocabulary does not define, so a repository can never
// persist a "succeeded" child that is simultaneously awaiting checkout.
func ValidateRegistrationChildOutcome(value RegistrationChildOutcome) error {
	if value.UpdatedAt.IsZero() || len(value.Detail) > 200 || value.Detail != strings.TrimSpace(value.Detail) {
		return ErrInvalidRegistrationCommand
	}
	switch value.Status {
	case RegistrationChildSucceeded:
		if value.Phase != RegistrationPhaseEnrolled && value.Phase != RegistrationPhaseConfirmed {
			return ErrInvalidRegistrationCommand
		}
		if !validCommandID(string(value.EntryID)) {
			return ErrInvalidRegistrationCommand
		}
	case RegistrationChildInProgress:
		switch value.Phase {
		case RegistrationPhasePlanned, RegistrationPhaseWaitlisted, RegistrationPhaseApprovalPending,
			RegistrationPhaseAwaitingCheckout, RegistrationPhaseHoldActive, RegistrationPhaseAwaitingConfirm:
		default:
			return ErrInvalidRegistrationCommand
		}
	case RegistrationChildFailed:
		switch value.Phase {
		case RegistrationPhaseRetryable, RegistrationPhaseExpired, RegistrationPhaseRefunded:
		default:
			return ErrInvalidRegistrationCommand
		}
		if value.EntryID != "" {
			return ErrInvalidRegistrationCommand
		}
	default:
		return ErrInvalidRegistrationCommand
	}
	if value.BookingReference != "" && !validStableToken(string(value.BookingReference), 128) {
		return ErrInvalidRegistrationCommand
	}
	if value.AttemptID != "" && !validStableToken(string(value.AttemptID), 128) {
		return ErrInvalidRegistrationCommand
	}
	return nil
}

func ValidateEventRegistrationReceipt(value EventRegistrationReceipt) error {
	if !validCommandID(value.CommandID) || !validPayloadHash(value.PayloadHash) ||
		ValidateEventID(value.EventID) != nil || value.EventVersion < 1 || value.ApplicantAccountID == "" ||
		len(value.Children) < 1 || len(value.Children) > MaxEventRegistrationTournaments ||
		value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() || value.UpdatedAt.Before(value.CreatedAt) {
		return ErrInvalidRegistrationCommand
	}
	previous := TournamentID("")
	for index, child := range value.Children {
		if err := ValidateRegistrationChildPlan(child.Plan); err != nil {
			return err
		}
		if err := ValidateRegistrationChildOutcome(child.Outcome); err != nil {
			return err
		}
		// Ascending opaque-ID byte order is the stable dispatch order. It is
		// checked here so no writer can persist a receipt whose children would
		// be resumed in a different order than they were first attempted.
		if index > 0 && child.Plan.TournamentID <= previous {
			return ErrInvalidRegistrationCommand
		}
		previous = child.Plan.TournamentID
	}
	return nil
}

// ValidateRegistrationOutcomeTransition is the monotonicity rule both
// repositories consult. A succeeded child is final: a late duplicate delivery
// may replay it, but nothing may walk it back to pending or failed, and a
// child may never change the Entry it already created.
func ValidateRegistrationOutcomeTransition(current, next RegistrationChildOutcome) error {
	if err := ValidateRegistrationChildOutcome(next); err != nil {
		return err
	}
	if next.UpdatedAt.Before(current.UpdatedAt) {
		return ErrInvalidRegistrationCommand
	}
	if current.Status == RegistrationChildSucceeded {
		if next.Status != RegistrationChildSucceeded || next.Phase != current.Phase || next.EntryID != current.EntryID {
			return ErrRegistrationOutcomeFinal
		}
	}
	if current.EntryID != "" && next.EntryID != "" && current.EntryID != next.EntryID {
		return ErrRegistrationOutcomeFinal
	}
	if current.BookingReference != "" && next.BookingReference != "" && current.BookingReference != next.BookingReference {
		return ErrRegistrationOutcomeFinal
	}
	return nil
}

// ApplyRegistrationChildOutcome advances exactly one child and leaves every
// other byte-identical. Both repositories call it rather than each deciding
// what a legal advance is: the monotonicity rule is the whole reason a resumed
// registration cannot duplicate an Entry, and two copies of it would eventually
// disagree about which late delivery is safe.
func ApplyRegistrationChildOutcome(
	current EventRegistrationReceipt,
	tournamentID TournamentID,
	outcome RegistrationChildOutcome,
) (EventRegistrationReceipt, error) {
	if err := ValidateRegistrationChildOutcome(outcome); err != nil {
		return EventRegistrationReceipt{}, err
	}
	updated := CloneEventRegistrationReceipt(current)
	found := false
	for index, child := range updated.Children {
		if child.Plan.TournamentID != tournamentID {
			continue
		}
		if err := ValidateRegistrationOutcomeTransition(child.Outcome, outcome); err != nil {
			return EventRegistrationReceipt{}, err
		}
		updated.Children[index].Outcome = outcome
		found = true
		break
	}
	if !found {
		return EventRegistrationReceipt{}, ErrRegistrationNotFound
	}
	if outcome.UpdatedAt.After(updated.UpdatedAt) {
		updated.UpdatedAt = outcome.UpdatedAt
	}
	if err := ValidateEventRegistrationReceipt(updated); err != nil {
		return EventRegistrationReceipt{}, err
	}
	return updated, nil
}

// SameRegistrationCommand compares the whole immutable half of a receipt, not
// just the payload hash. The hash covers the participant's own selection; the
// child fingerprints additionally cover what the server resolved it into, so a
// mapping that moved under a resumed command ID is caught here too.
func SameRegistrationCommand(stored, candidate EventRegistrationReceipt) bool {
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

// ValidatePaidParticipationAttemptProjection adds the Competios-side privacy
// rule to the published shape: only an opaque booking reference and the offer
// snapshot may be stored, so no checkout secret can be smuggled through a
// projection field.
func ValidatePaidParticipationAttemptProjection(value PaidParticipationAttempt) error {
	if contract4competios.ValidatePaidParticipationAttempt(value) != nil {
		return ErrInvalidRegistrationCommand
	}
	if !validStableToken(string(value.AttemptID), 128) || !validStableToken(string(value.BookingReference), 128) ||
		!validCommandID(string(value.RegistrationCommandID)) {
		return ErrInvalidRegistrationCommand
	}
	if ValidateTournamentID(TournamentID(value.Tournament.TournamentID)) != nil ||
		ValidateEventID(EventID(value.Tournament.EventID)) != nil ||
		ValidateCompetitionID(CompetitionID(value.Tournament.CompetitionID)) != nil {
		return ErrInvalidRegistrationCommand
	}
	checksum, err := ParticipationOfferChecksum(value.Price)
	if err != nil || checksum != value.Price.OfferChecksum {
		return ErrInvalidParticipationOffer
	}
	return nil
}

// ValidatePaidAttemptTransition keeps a paid attempt from being un-paid and a
// refunded one from being resurrected, which is what makes a duplicate
// settlement delivery safe and a late payment permanently a refund.
func ValidatePaidAttemptTransition(current, next PaidParticipationAttempt) error {
	if err := ValidatePaidParticipationAttemptProjection(next); err != nil {
		return err
	}
	if current.AttemptID != next.AttemptID || current.BookingReference != next.BookingReference ||
		current.Tournament != next.Tournament || current.RegistrationCommandID != next.RegistrationCommandID ||
		current.Price != next.Price {
		return ErrRegistrationOutcomeFinal
	}
	switch current.State {
	case contract4competios.ParticipationPaymentPaid:
		if next.State != contract4competios.ParticipationPaymentPaid && next.State != contract4competios.ParticipationPaymentRefunded {
			return ErrRegistrationOutcomeFinal
		}
	case contract4competios.ParticipationPaymentRefunded:
		if next.State != contract4competios.ParticipationPaymentRefunded {
			return ErrRegistrationOutcomeFinal
		}
	case contract4competios.ParticipationPaymentExpired:
		// An expired hold may only be closed out as a refund. Reopening it
		// would be exactly the late payment that must never create an Entry.
		if next.State != contract4competios.ParticipationPaymentExpired && next.State != contract4competios.ParticipationPaymentRefunded {
			return ErrRegistrationOutcomeFinal
		}
	}
	return nil
}

func validRegistrationPayer(kind contract4competios.ParticipantKind, role contract4competios.EntryPayerRole) bool {
	switch kind {
	case contract4competios.ParticipantIndividual:
		return role == contract4competios.EntryPayerApplicant || role == contract4competios.EntryPayerGuardian
	case contract4competios.ParticipantPair, contract4competios.ParticipantTeam:
		return role == contract4competios.EntryPayerCaptain
	default:
		return false
	}
}

// registrationPayerRole is the Competios rule for who pays for an Entry: an
// individual pays for themselves, and one captain pays once for a pair or a
// team regardless of roster size, because the only charge basis is per_entry.
func registrationPayerRole(kind contract4competios.ParticipantKind) (contract4competios.EntryPayerRole, error) {
	switch kind {
	case contract4competios.ParticipantIndividual:
		return contract4competios.EntryPayerApplicant, nil
	case contract4competios.ParticipantPair, contract4competios.ParticipantTeam:
		return contract4competios.EntryPayerCaptain, nil
	default:
		return "", ErrInvalidRegistrationCommand
	}
}

// sortRegistrationSelections fixes the stable dispatch order before any child
// runs. Ascending opaque-ID byte order is arbitrary but total, which is the
// property a resumed command needs.
func sortRegistrationSelections(values []RegistrationSelection) []RegistrationSelection {
	result := append([]RegistrationSelection(nil), values...)
	sort.SliceStable(result, func(i, j int) bool { return result[i].TournamentID < result[j].TournamentID })
	return result
}

// registrationTournamentIdentity is the published triple every Bookius and
// Eventius interaction is keyed by. Competios always resolves the Competition
// half itself: a caller supplying one would be addressing the engine directly.
func registrationTournamentIdentity(plan RegistrationChildPlan, eventID EventID) contract4competios.TournamentIdentity {
	return contract4competios.TournamentIdentity{EventID: contract4competios.EventID(eventID),
		TournamentID:  contract4competios.TournamentID(plan.TournamentID),
		CompetitionID: contract4competios.CompetitionID(plan.CompetitionID)}
}
