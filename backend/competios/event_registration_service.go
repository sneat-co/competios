package competios

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// EventRegistrationDraftRequest is the signed-out register screen's question:
// for this Event and this exact Tournament selection, what would the server
// charge and how would it be fulfilled? Answering it writes nothing.
type EventRegistrationDraftRequest struct {
	EventID       EventID
	TournamentIDs []TournamentID
}

// RegistrationOffer is one Tournament's registerable state as the server sees
// it. The price is the exact server-authored offer, so a browser that renders
// this and later submits it can be checked against what it was actually shown.
type RegistrationOffer struct {
	TournamentID       TournamentID                       `json:"tournamentId"`
	Slug               string                             `json:"slug"`
	Name               string                             `json:"name"`
	ParticipantKind    contract4competios.ParticipantKind `json:"participantKind"`
	Price              ParticipationPrice                 `json:"price"`
	FulfilmentMode     RegistrationFulfilmentMode         `json:"fulfilmentMode"`
	TournamentVersion  int64                              `json:"tournamentVersion"`
	CompetitionVersion int64                              `json:"competitionVersion"`
	RegistrationOpen   bool                               `json:"registrationOpen"`
}

// EventRegistrationDraft is the complete prevalidated answer for a restored,
// still-unauthenticated draft. It has no receipt, no child, no attempt and no
// identity, which is exactly the AC's requirement that a signed-out submit
// leaves nothing behind and needs no anonymous authentication.
type EventRegistrationDraft struct {
	EventID       EventID             `json:"eventId"`
	EventVersion  int64               `json:"eventVersion"`
	EventSlug     string              `json:"eventSlug"`
	CanonicalPath string              `json:"canonicalPath"`
	Offers        []RegistrationOffer `json:"offers"`
}

type EventRegistrationOutcome struct {
	Receipt  EventRegistrationReceipt
	Replayed bool
}

// EventRegistrationService coordinates one bounded registration across at most
// two Competitions. It claims no cross-Competition transaction: each child
// commits in its own Competition, the umbrella receipt records what happened
// to each, and a resumed command continues from that receipt.
type EventRegistrationService struct {
	events        EventRepository
	registrations EventRegistrationRepository
	competitions  *Service
	registrar     BookOnlineRegistrar
	authorizer    EventOrganiserAuthorizer
	now           func() time.Time
}

// NewEventRegistrationService accepts a nil registrar. A host with no Book
// Online capability still registers free direct children correctly; its paid
// children fail retryably, which is the truth, rather than silently enrolling
// somebody who never paid.
func NewEventRegistrationService(
	events EventRepository,
	registrations EventRegistrationRepository,
	competitions *Service,
	registrar BookOnlineRegistrar,
	authorizer EventOrganiserAuthorizer,
	now func() time.Time,
) (*EventRegistrationService, error) {
	if events == nil || registrations == nil || competitions == nil || authorizer == nil {
		return nil, ErrPortNotConfigured
	}
	if now == nil {
		now = time.Now
	}
	return &EventRegistrationService{events: events, registrations: registrations, competitions: competitions,
		registrar: registrar, authorizer: authorizer, now: now}, nil
}

// PrepareEventRegistration prevalidates a selection for any caller, including
// an anonymous one. Every rejection the AC lists — a third Tournament, zero
// Tournaments, a duplicate, a foreign Tournament or a stale mapping — is
// answered here, before sign-in, and nothing is written either way.
func (s *EventRegistrationService) PrepareEventRegistration(ctx context.Context, request EventRegistrationDraftRequest) (EventRegistrationDraft, error) {
	workspace, err := s.registrationWorkspace(ctx, request.EventID)
	if err != nil {
		return EventRegistrationDraft{}, err
	}
	selected, err := selectedRegistrationTournaments(workspace, request.TournamentIDs)
	if err != nil {
		return EventRegistrationDraft{}, err
	}
	draft := EventRegistrationDraft{EventID: workspace.Event.ID, EventVersion: workspace.Event.Version,
		EventSlug: workspace.Event.Slug, CanonicalPath: workspace.Event.CanonicalPath(),
		Offers: make([]RegistrationOffer, 0, len(selected))}
	for _, tournament := range selected {
		draft.Offers = append(draft.Offers, RegistrationOffer{TournamentID: tournament.Tournament.ID,
			Slug: tournament.Tournament.Slug, Name: tournament.Tournament.Name,
			ParticipantKind: tournament.Tournament.ParticipantKind, Price: tournament.Tournament.Price,
			FulfilmentMode: tournament.Tournament.FulfilmentMode, TournamentVersion: tournament.Tournament.Version,
			CompetitionVersion: tournament.Competition.Version,
			RegistrationOpen:   tournament.Competition.Status == CompetitionStatusEnrolling})
	}
	return draft, nil
}

// PrepareEventRegistrationAtPath is the same prevalidation addressed the way a
// cold public link addresses everything else: by canonical Event path and
// Tournament slugs. It exists so the signed-out register screen never has to
// hold an opaque Tournament ID before the participant has chosen anything.
func (s *EventRegistrationService) PrepareEventRegistrationAtPath(ctx context.Context, eventPath string, tournamentSlugs []string) (EventRegistrationDraft, error) {
	if len(tournamentSlugs) < 1 || len(tournamentSlugs) > MaxEventRegistrationTournaments {
		return EventRegistrationDraft{}, ErrRegistrationSelectionInvalid
	}
	record, err := s.events.GetEventBySlug(ctx, strings.TrimPrefix(eventPath, "/events/"))
	if err != nil || record.Event == nil {
		return EventRegistrationDraft{}, ErrEventNotFound
	}
	workspace, err := s.registrationWorkspace(ctx, record.Event.ID)
	if err != nil {
		return EventRegistrationDraft{}, err
	}
	ids := make([]TournamentID, 0, len(tournamentSlugs))
	for _, slug := range tournamentSlugs {
		found := false
		for _, tournament := range workspace.Tournaments {
			if tournament.Tournament.Slug != slug {
				continue
			}
			ids, found = append(ids, tournament.Tournament.ID), true
			break
		}
		if !found {
			return EventRegistrationDraft{}, ErrRegistrationSelectionInvalid
		}
	}
	return s.PrepareEventRegistration(ctx, EventRegistrationDraftRequest{EventID: record.Event.ID, TournamentIDs: ids})
}

// SubmitEventRegistration is both the first submit and the retry. A first
// submit prevalidates the whole selection, writes one umbrella receipt and
// dispatches each child in ascending Tournament order. A retry resolves the
// stored receipt instead, so a succeeded child is never dispatched twice and
// the paid child keeps its original deterministic command ID and its original
// accepted price.
func (s *EventRegistrationService) SubmitEventRegistration(ctx context.Context, caller contract4competios.CallerContext, command EventRegistrationCommand) (EventRegistrationOutcome, error) {
	actor, err := authenticatedActor(caller)
	if err != nil {
		return EventRegistrationOutcome{}, err
	}
	account := AccountID(actor)
	if !validCommandID(command.CommandID) || ValidateEventID(command.EventID) != nil || command.ExpectedEventVersion < 1 {
		return EventRegistrationOutcome{}, ErrInvalidRegistrationCommand
	}
	selections, err := canonicalRegistrationSelections(command.Selections, account)
	if err != nil {
		return EventRegistrationOutcome{}, err
	}
	payloadHash, err := registrationPayloadHash(command, account, selections)
	if err != nil {
		return EventRegistrationOutcome{}, ErrInvalidRegistrationCommand
	}
	stored, replayed, err := s.openRegistration(ctx, command, account, selections, payloadHash)
	if err != nil {
		return EventRegistrationOutcome{}, err
	}
	stored, err = s.dispatchRegistration(ctx, stored)
	if err != nil {
		return EventRegistrationOutcome{}, err
	}
	return EventRegistrationOutcome{Receipt: stored, Replayed: replayed}, nil
}

// openRegistration resolves the umbrella receipt this command works under. An
// existing receipt wins over a fresh resolution: that is what lets a retry
// survive an offer the organiser has since replaced, while a changed selection
// under the same command ID still fails closed.
func (s *EventRegistrationService) openRegistration(
	ctx context.Context,
	command EventRegistrationCommand,
	account AccountID,
	selections []RegistrationSelection,
	payloadHash string,
) (EventRegistrationReceipt, bool, error) {
	existing, err := s.registrations.GetEventRegistrationReceipt(ctx, command.CommandID)
	switch {
	case err == nil:
		if existing.ApplicantAccountID != account || existing.EventID != command.EventID ||
			existing.PayloadHash != payloadHash {
			return EventRegistrationReceipt{}, false, ErrCommandConflict
		}
		return existing, true, nil
	case !errors.Is(err, ErrRegistrationNotFound):
		return EventRegistrationReceipt{}, false, err
	}
	plan, err := s.resolveRegistrationPlan(ctx, command, account, selections, payloadHash)
	if err != nil {
		return EventRegistrationReceipt{}, false, err
	}
	now := s.now().UTC()
	receipt := EventRegistrationReceipt{CommandID: command.CommandID, PayloadHash: plan.PayloadHash,
		EventID: plan.EventID, EventVersion: plan.EventVersion, ApplicantAccountID: account,
		Children: make([]RegistrationChildReceipt, 0, len(plan.Children)), CreatedAt: now, UpdatedAt: now}
	for _, child := range plan.Children {
		receipt.Children = append(receipt.Children, RegistrationChildReceipt{Plan: child,
			Outcome: RegistrationChildOutcome{Status: RegistrationChildInProgress, Phase: RegistrationPhasePlanned, UpdatedAt: now}})
	}
	if err = ValidateEventRegistrationReceipt(receipt); err != nil {
		return EventRegistrationReceipt{}, false, err
	}
	stored, created, err := s.registrations.EnsureEventRegistrationReceipt(ctx, receipt)
	if err != nil {
		return EventRegistrationReceipt{}, false, err
	}
	return stored, !created, nil
}

// resolveRegistrationPlan performs every prevalidation the AC requires before
// any write: the Event and its version, membership of each exact Tournament,
// the immutable Competition mapping, the current offer against the accepted
// one, and the participant authority for each kind.
func (s *EventRegistrationService) resolveRegistrationPlan(
	ctx context.Context,
	command EventRegistrationCommand,
	account AccountID,
	selections []RegistrationSelection,
	payloadHash string,
) (EventRegistrationPlan, error) {
	workspace, err := s.registrationWorkspace(ctx, command.EventID)
	if err != nil {
		return EventRegistrationPlan{}, err
	}
	if workspace.Event.Version != command.ExpectedEventVersion {
		return EventRegistrationPlan{}, ErrEventStaleVersion
	}
	ids := make([]TournamentID, len(selections))
	for index, selection := range selections {
		ids[index] = selection.TournamentID
	}
	selected, err := selectedRegistrationTournaments(workspace, ids)
	if err != nil {
		return EventRegistrationPlan{}, err
	}
	plan := EventRegistrationPlan{EventID: workspace.Event.ID, EventVersion: workspace.Event.Version,
		EventSlug: workspace.Event.Slug, PayloadHash: payloadHash, Children: make([]RegistrationChildPlan, 0, len(selected))}
	for index, tournament := range selected {
		child, childErr := s.resolveRegistrationChild(command.CommandID, account, selections[index], tournament)
		if childErr != nil {
			return EventRegistrationPlan{}, childErr
		}
		plan.Children = append(plan.Children, child)
	}
	return plan, nil
}

func (s *EventRegistrationService) resolveRegistrationChild(
	commandID string,
	account AccountID,
	selection RegistrationSelection,
	tournament TournamentWorkspace,
) (RegistrationChildPlan, error) {
	if tournament.Competition.Status != CompetitionStatusEnrolling {
		return RegistrationChildPlan{}, ErrCompetitionNotEnrolling
	}
	// The accepted offer must be exactly the current server-owned one. A
	// browser-supplied amount, currency, version or checksum therefore cannot
	// change what is charged: it can only fail to match.
	if selection.AcceptedOffer != tournament.Tournament.Price {
		return RegistrationChildPlan{}, ErrInvalidParticipationOffer
	}
	if err := ValidateParticipationOffer(tournament.Tournament.Price, tournament.Tournament.FulfilmentMode); err != nil {
		return RegistrationChildPlan{}, err
	}
	kind := tournament.Tournament.ParticipantKind
	if err := validateRegistrationParticipant(kind, selection, account); err != nil {
		return RegistrationChildPlan{}, err
	}
	payerRole, err := registrationPayerRole(kind)
	if err != nil {
		return RegistrationChildPlan{}, err
	}
	childCommandID, err := derivedIdentity(registrationChildIdentityDomain, "rgc", commandID, string(tournament.Tournament.ID))
	if err != nil {
		return RegistrationChildPlan{}, ErrInvalidRegistrationCommand
	}
	proposedEntryID, err := derivedIdentity(registrationEntryIdentityDomain, "ent", commandID, string(tournament.Tournament.ID))
	if err != nil {
		return RegistrationChildPlan{}, ErrInvalidRegistrationCommand
	}
	plan := RegistrationChildPlan{TournamentID: tournament.Tournament.ID, CompetitionID: tournament.Tournament.CompetitionID,
		CompetitionVersion: tournament.Competition.Version, TournamentVersion: tournament.Tournament.Version,
		ChildCommandID: childCommandID, ProposedEntryID: EntryID(proposedEntryID), ParticipantKind: kind,
		ParticipantID: selection.ParticipantID, DisplayName: selection.DisplayName,
		PublicDisplayName: selection.PublicDisplayName, Roster: append([]RosterMember(nil), selection.Roster...),
		Price: tournament.Tournament.Price, FulfilmentMode: tournament.Tournament.FulfilmentMode,
		Payer: EntryPayerAuthority{AccountID: account, Role: payerRole}}
	if plan.Fingerprint, err = NewRegistrationChildFingerprint(plan); err != nil {
		return RegistrationChildPlan{}, err
	}
	if err = ValidateRegistrationChildPlan(plan); err != nil {
		return RegistrationChildPlan{}, err
	}
	return plan, nil
}

// dispatchRegistration walks the children in their stored ascending order. A
// child that already succeeded is skipped rather than re-enrolled, and a child
// that fails does not stop the next one: no cross-Competition rollback is
// claimed, so a partial outcome is the honest answer.
func (s *EventRegistrationService) dispatchRegistration(ctx context.Context, receipt EventRegistrationReceipt) (EventRegistrationReceipt, error) {
	current := receipt
	for _, child := range receipt.Children {
		if child.Outcome.Status == RegistrationChildSucceeded {
			// A succeeded child still re-ensures its attendance intention:
			// enqueueing is idempotent, so a retry repairs an outbox row that
			// a crash between Entry and enqueue would otherwise have lost.
			if err := s.ensureAttendanceIntention(ctx, current, child); err != nil {
				return EventRegistrationReceipt{}, err
			}
			continue
		}
		outcome := s.dispatchChild(ctx, current, child.Plan)
		updated, err := s.registrations.RecordRegistrationChildOutcome(ctx, current.CommandID, child.Plan.TournamentID, outcome)
		if err != nil {
			return EventRegistrationReceipt{}, err
		}
		current = updated
		if next, found := current.Child(child.Plan.TournamentID); found && next.Outcome.Status == RegistrationChildSucceeded {
			if err = s.ensureAttendanceIntention(ctx, current, next); err != nil {
				return EventRegistrationReceipt{}, err
			}
		}
	}
	return current, nil
}

func (s *EventRegistrationService) dispatchChild(ctx context.Context, receipt EventRegistrationReceipt, plan RegistrationChildPlan) RegistrationChildOutcome {
	now := s.now().UTC()
	if plan.FulfilmentMode == contract4competios.RegistrationFulfilmentDirect {
		return s.dispatchDirectChild(ctx, plan, now)
	}
	return s.dispatchBookOnlineChild(ctx, receipt, plan, now)
}

// dispatchDirectChild creates the Entry in its own Competition transaction.
// The Competition remains the capacity authority: a full Competition
// waitlists, which is an in-progress outcome and not a failure.
func (s *EventRegistrationService) dispatchDirectChild(ctx context.Context, plan RegistrationChildPlan, now time.Time) RegistrationChildOutcome {
	entry, err := registrationEntry(plan, now)
	if err != nil {
		return failedRegistrationOutcome(err, now)
	}
	outcome, err := s.competitions.Enroll(ctx, plan.CompetitionID, plan.ChildCommandID, entry, now)
	if err != nil {
		return failedRegistrationOutcome(err, now)
	}
	if outcome.Waitlisted {
		return RegistrationChildOutcome{Status: RegistrationChildInProgress, Phase: RegistrationPhaseWaitlisted, UpdatedAt: now}
	}
	return RegistrationChildOutcome{Status: RegistrationChildSucceeded, Phase: RegistrationPhaseEnrolled,
		EntryID: plan.ProposedEntryID, UpdatedAt: now}
}

// dispatchBookOnlineChild opens or resumes the Bookius request. No Entry and
// no charge exist at this point: the Entry is created only when a trusted
// confirmation arrives at ConfirmBookOnlineEntry.
func (s *EventRegistrationService) dispatchBookOnlineChild(ctx context.Context, receipt EventRegistrationReceipt, plan RegistrationChildPlan, now time.Time) RegistrationChildOutcome {
	if s.registrar == nil {
		return RegistrationChildOutcome{Status: RegistrationChildFailed, Phase: RegistrationPhaseRetryable,
			Detail: "fulfilment-unavailable", UpdatedAt: now}
	}
	tournament, err := s.events.GetTournament(ctx, plan.TournamentID)
	if err != nil {
		return failedRegistrationOutcome(err, now)
	}
	competition, err := s.competitions.GetCompetition(ctx, plan.CompetitionID)
	if err != nil || competition == nil || tournament.Tournament == nil ||
		tournament.Tournament.CompetitionID != plan.CompetitionID {
		return failedRegistrationOutcome(ErrEventMappingConflict, now)
	}
	request, err := bookOnlineRequest(plan, receipt.EventID, tournament.Tournament, competition)
	if err != nil {
		return failedRegistrationOutcome(err, now)
	}
	acknowledgement, err := s.registrar.RequestBookOnlineEntry(ctx, request)
	if err != nil {
		return failedRegistrationOutcome(err, now)
	}
	attempt := PaidParticipationAttempt{AttemptID: acknowledgement.AttemptID,
		RegistrationCommandID: contract4competios.CommandID(receipt.CommandID),
		Tournament:            request.Tournament, Price: plan.Price, BookingReference: acknowledgement.BookingReference,
		State: acknowledgement.State, ExpiresAt: acknowledgement.ExpiresAt}
	if err = ValidatePaidParticipationAttemptProjection(attempt); err != nil {
		return failedRegistrationOutcome(err, now)
	}
	if _, _, err = s.registrations.PutPaidParticipationAttempt(ctx, attempt); err != nil {
		return failedRegistrationOutcome(err, now)
	}
	return bookOnlineChildOutcome(attempt, competition.EnrollmentPolicy, now)
}

// bookOnlineChildOutcome translates the payment projection into the phase the
// participant is shown. An approval-required Tournament that has not opened a
// checkout yet is waiting for the organiser, not for the payer.
func bookOnlineChildOutcome(attempt PaidParticipationAttempt, policy EnrollmentPolicy, now time.Time) RegistrationChildOutcome {
	outcome := RegistrationChildOutcome{Status: RegistrationChildInProgress, AttemptID: attempt.AttemptID,
		BookingReference: attempt.BookingReference, UpdatedAt: now}
	switch attempt.State {
	case contract4competios.ParticipationPaymentAwaitingCheckout:
		outcome.Phase = RegistrationPhaseAwaitingCheckout
		if policy == EnrollmentPolicyApprovalRequired {
			outcome.Phase = RegistrationPhaseApprovalPending
		}
	case contract4competios.ParticipationPaymentHeld:
		outcome.Phase = RegistrationPhaseHoldActive
	case contract4competios.ParticipationPaymentPaid:
		// Paid is not enrolled. The Entry is created by the confirmation
		// ingress, so the child waits here rather than claiming a place.
		outcome.Phase = RegistrationPhaseAwaitingConfirm
	case contract4competios.ParticipationPaymentExpired:
		outcome.Status, outcome.Phase = RegistrationChildFailed, RegistrationPhaseExpired
	case contract4competios.ParticipationPaymentRefunded:
		outcome.Status, outcome.Phase = RegistrationChildFailed, RegistrationPhaseRefunded
	default:
		outcome.Status, outcome.Phase, outcome.Detail = RegistrationChildFailed, RegistrationPhaseRetryable, "retry-required"
	}
	return outcome
}

// ParticipantRegistration returns one registration to the account that owns
// it. Another account's receipt is absent rather than forbidden.
func (s *EventRegistrationService) ParticipantRegistration(ctx context.Context, caller contract4competios.CallerContext, commandID string) (EventRegistrationReceipt, error) {
	actor, err := authenticatedActor(caller)
	if err != nil {
		return EventRegistrationReceipt{}, err
	}
	receipt, err := s.registrations.GetEventRegistrationReceipt(ctx, commandID)
	if err != nil {
		return EventRegistrationReceipt{}, err
	}
	if receipt.ApplicantAccountID != AccountID(actor) {
		return EventRegistrationReceipt{}, ErrRegistrationNotFound
	}
	return receipt, nil
}

func (s *EventRegistrationService) ParticipantRegistrations(ctx context.Context, caller contract4competios.CallerContext, eventID EventID) ([]EventRegistrationReceipt, error) {
	actor, err := authenticatedActor(caller)
	if err != nil {
		return nil, err
	}
	return s.registrations.ListEventRegistrationReceipts(ctx, eventID, AccountID(actor))
}

// registrationWorkspace loads the published Event and every Tournament under
// it with its mapped Competition. An unpublished or missing Event is one
// answer, so a participant cannot probe for drafts.
func (s *EventRegistrationService) registrationWorkspace(ctx context.Context, eventID EventID) (EventWorkspace, error) {
	if ValidateEventID(eventID) != nil {
		return EventWorkspace{}, ErrEventNotFound
	}
	record, err := s.events.GetEvent(ctx, eventID)
	if err != nil || record.Event == nil || record.Event.Lifecycle != EventLifecyclePublished ||
		record.Event.Visibility != VisibilityPublic {
		return EventWorkspace{}, ErrEventNotFound
	}
	tournaments, err := s.events.ListEventTournaments(ctx, record.Event.ID)
	if err != nil {
		return EventWorkspace{}, err
	}
	if len(tournaments) != len(record.Event.TournamentIDs) {
		return EventWorkspace{}, ErrEventMappingConflict
	}
	workspace := EventWorkspace{Event: *record.Event, Tournaments: make([]TournamentWorkspace, 0, len(tournaments))}
	for _, tournament := range tournaments {
		if tournament.Tournament == nil || tournament.Tournament.EventID != record.Event.ID ||
			!record.Event.HasTournament(tournament.Tournament.ID) {
			return EventWorkspace{}, ErrEventMappingConflict
		}
		competition, getErr := s.competitions.GetCompetition(ctx, tournament.Tournament.CompetitionID)
		if getErr != nil || competition == nil || competition.ID != tournament.Tournament.CompetitionID ||
			competition.OwnerSpaceID != record.Event.OwnerSpaceID {
			return EventWorkspace{}, ErrEventMappingConflict
		}
		workspace.Tournaments = append(workspace.Tournaments, TournamentWorkspace{Tournament: *tournament.Tournament,
			EventCanonicalPath: record.Event.CanonicalPath(), Competition: competition})
	}
	return workspace, nil
}

// selectedRegistrationTournaments is the whole selection prevalidation rule in
// one place: one or two Tournaments, no duplicates, no foreign or unknown
// Tournament, each published with a live immutable mapping. It returns them in
// ascending opaque-ID byte order, which fixes the dispatch order for good.
func selectedRegistrationTournaments(workspace EventWorkspace, ids []TournamentID) ([]TournamentWorkspace, error) {
	if len(ids) < 1 || len(ids) > MaxEventRegistrationTournaments {
		return nil, ErrRegistrationSelectionInvalid
	}
	byID := make(map[TournamentID]TournamentWorkspace, len(workspace.Tournaments))
	for _, tournament := range workspace.Tournaments {
		byID[tournament.Tournament.ID] = tournament
	}
	seen := make(map[TournamentID]struct{}, len(ids))
	result := make([]TournamentWorkspace, 0, len(ids))
	for _, id := range ids {
		if ValidateTournamentID(id) != nil {
			return nil, ErrRegistrationSelectionInvalid
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, ErrRegistrationSelectionInvalid
		}
		tournament, member := byID[id]
		if !member || !workspace.Event.HasTournament(id) {
			return nil, ErrRegistrationSelectionInvalid
		}
		if tournament.Tournament.Lifecycle != EventLifecyclePublished || tournament.Competition == nil ||
			tournament.Competition.ID != tournament.Tournament.CompetitionID {
			return nil, ErrRegistrationSelectionInvalid
		}
		seen[id] = struct{}{}
		result = append(result, tournament)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Tournament.ID < result[j].Tournament.ID })
	return result, nil
}

// canonicalRegistrationSelections normalises the untrusted selection into the
// exact shape the payload fingerprint digests, so two submissions that differ
// only in ordering or surrounding whitespace resume rather than conflict.
func canonicalRegistrationSelections(values []RegistrationSelection, account AccountID) ([]RegistrationSelection, error) {
	if len(values) < 1 || len(values) > MaxEventRegistrationTournaments || account == "" {
		return nil, ErrRegistrationSelectionInvalid
	}
	result := make([]RegistrationSelection, len(values))
	for index, value := range values {
		value.DisplayName = strings.TrimSpace(value.DisplayName)
		value.Roster = append([]RosterMember(nil), value.Roster...)
		if ValidateTournamentID(value.TournamentID) != nil || value.ParticipantID == "" ||
			!validEventText(value.DisplayName, 1, 120) || len(value.Roster) > 256 {
			return nil, ErrRegistrationSelectionInvalid
		}
		result[index] = value
	}
	return sortRegistrationSelections(result), nil
}

// registrationPayloadHash digests the participant's own selection and nothing
// volatile. Competition versions move whenever anybody else registers, so
// binding them here would make an honest retry look like a changed command.
func registrationPayloadHash(command EventRegistrationCommand, account AccountID, selections []RegistrationSelection) (string, error) {
	return commandPayloadHash("event-registration", struct {
		EventID              EventID                 `json:"eventId"`
		ExpectedEventVersion int64                   `json:"expectedEventVersion"`
		Account              AccountID               `json:"account"`
		Selections           []RegistrationSelection `json:"selections"`
	}{command.EventID, command.ExpectedEventVersion, account, selections})
}

func validateRegistrationParticipant(kind contract4competios.ParticipantKind, selection RegistrationSelection, account AccountID) error {
	switch kind {
	case contract4competios.ParticipantIndividual:
		// An individual registers themselves. Registering somebody else would
		// be an organiser desk enrolment, which is a different authority.
		if selection.ParticipantID != ParticipantID(account) || len(selection.Roster) != 0 {
			return ErrRegistrationSelectionInvalid
		}
	case contract4competios.ParticipantPair, contract4competios.ParticipantTeam:
		// The roster is an actor-authorised payload; the Competition's own team
		// authority validates it when the Entry is created.
		if selection.ParticipantID == "" || len(selection.Roster) == 0 {
			return ErrRegistrationSelectionInvalid
		}
	default:
		return ErrRegistrationSelectionInvalid
	}
	return nil
}

// registrationEntry mints the Entry a registration child creates. Its
// acceptance evidence names the registration so the enrolment replay rule can
// restore the server clock on a retry instead of failing the command hash.
func registrationEntry(plan RegistrationChildPlan, acceptedAt time.Time) (Entry, error) {
	kind, err := participantKindFromContract(plan.ParticipantKind)
	if err != nil {
		return Entry{}, err
	}
	role := "self"
	if kind != ParticipantKindPerson {
		role = "captain"
	}
	return Entry{ID: plan.ProposedEntryID, ParticipantID: plan.ParticipantID, Kind: kind,
		Roster: append([]RosterMember(nil), plan.Roster...), DisplayName: plan.DisplayName,
		PublicDisplayName: plan.PublicDisplayName,
		Acceptance: EntryAcceptance{ActorUserID: string(plan.Payer.AccountID), ActorRole: role,
			EvidenceID: RegistrationEnrollmentEvidencePrefix + plan.ChildCommandID, AcceptedAt: acceptedAt}}, nil
}

func bookOnlineRequest(plan RegistrationChildPlan, eventID EventID, tournament *Tournament, competition *Competition) (BookOnlineEntryRequest, error) {
	capacity, err := registrationCapacity(competition)
	if err != nil {
		return BookOnlineEntryRequest{}, err
	}
	policy, err := contractEnrolmentPolicy(competition.EnrollmentPolicy)
	if err != nil {
		return BookOnlineEntryRequest{}, err
	}
	if tournament.Version < 1 {
		return BookOnlineEntryRequest{}, ErrEventStaleVersion
	}
	return BookOnlineEntryRequest{RequestID: plan.ChildCommandID,
		Tournament:        registrationTournamentIdentity(plan, eventID),
		TournamentVersion: uint64(tournament.Version),
		TargetVersion:     contract4competios.BookOnlineTargetVersion(tournament.Version),
		ProposedEntryID:   plan.ProposedEntryID, ParticipantKind: plan.ParticipantKind, ParticipantID: plan.ParticipantID,
		ApplicantAccountID: plan.Payer.AccountID, Payer: plan.Payer, Price: plan.Price,
		EnrolmentPolicy: policy, Capacity: capacity}, nil
}

// registrationCapacity reports the Competition's own bounded capacity as the
// published uint16. A format with no ceiling reports the maximum rather than
// zero, because zero means "no capacity" in the published validation.
func registrationCapacity(competition *Competition) (uint16, error) {
	capacity, err := competition.Format.RequiredEntries()
	if err != nil || capacity < 1 {
		return 0, ErrInvalidFormat
	}
	const maxPublishedCapacity = 1<<16 - 1
	if capacity > maxPublishedCapacity {
		capacity = maxPublishedCapacity
	}
	return uint16(capacity), nil
}

func contractEnrolmentPolicy(value EnrollmentPolicy) (contract4competios.EnrolmentPolicy, error) {
	switch value {
	case EnrollmentPolicyOpen:
		return contract4competios.EnrolmentOpen, nil
	case EnrollmentPolicyApprovalRequired:
		return contract4competios.EnrolmentApprovalRequired, nil
	case EnrollmentPolicyInviteOnly:
		return contract4competios.EnrolmentInviteOnly, nil
	default:
		return "", ErrInvalidCompetition
	}
}

// failedRegistrationOutcome keeps a bounded, non-leaking reason on the child.
// A participant needs to know whether to retry; they do not need, and must not
// receive, the internal error text of another system.
func failedRegistrationOutcome(err error, now time.Time) RegistrationChildOutcome {
	return RegistrationChildOutcome{Status: RegistrationChildFailed, Phase: RegistrationPhaseRetryable,
		Detail: registrationFailureDetail(err), UpdatedAt: now}
}

func registrationFailureDetail(err error) string {
	switch {
	case errors.Is(err, ErrCompetitionNotEnrolling):
		return "registration-closed"
	case errors.Is(err, ErrDuplicateParticipant), errors.Is(err, ErrDuplicateRosterMember):
		return "already-registered"
	case errors.Is(err, ErrEnrollmentInvitationRequired):
		return "invitation-required"
	case errors.Is(err, ErrCommandConflict):
		return "command-conflict"
	case errors.Is(err, ErrCompetitionStaleVersion), errors.Is(err, ErrEventStaleVersion):
		return "version-moved"
	case errors.Is(err, ErrPortNotConfigured):
		return "fulfilment-unavailable"
	case errors.Is(err, ErrInvalidEntry), errors.Is(err, ErrInvalidCommand):
		return "invalid-registration"
	default:
		return "retry-required"
	}
}

const (
	registrationChildIdentityDomain = "competios:registration-child:v1"
	registrationEntryIdentityDomain = "competios:registration-entry:v1"
	attendanceRequestIdentityDomain = "competios:attendance-request:v1"
)
