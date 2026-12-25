package competios

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"
	"unicode/utf8"
)

// The managed actions intentionally differ from M4a's individual actions.
// Persisted action vocabulary is part of the aggregate schema, and an M4a
// reader must not mistake an invitation or approval receipt for an open
// individual request.
const (
	managedEntryActionInvite   = "managed-invite-entry"
	managedEntryActionRequest  = "managed-request-entry"
	managedEntryActionAccept   = "managed-accept-entry"
	managedEntryActionApprove  = "managed-approve-entry"
	managedEntryActionReject   = "managed-reject-entry"
	managedEntryActionRevoke   = "managed-revoke-invitation"
	managedEntryActionWithdraw = "managed-withdraw-entry"

	maxManagedSelectedMembers         = 64
	maxManagedEntryAttempts           = 512
	maxManagedActiveTransitions       = 16
	maxManagedTransitionsPerAttempt   = 18
	maxManagedMutationReceipts        = maxManagedEntryAttempts * maxManagedTransitionsPerAttempt
	maxManagedDeltaJSONBytes          = 24 * 1024
	maxManagedReceiptBudgetBytes      = 3 * 1024 * 1024
	maxManagedAggregateJSONBytes      = 4 * 1024 * 1024
	maxManagedOpaqueStringBytes       = 128
	maxManagedActorRoleBytes          = 64
	maxManagedAuthorityReservationTTL = 5 * time.Minute
	managedEntryReceiptSchema         = 1
)

type ManagedEntryOrigin string

const (
	ManagedEntryOriginInvitation ManagedEntryOrigin = "invitation"
	ManagedEntryOriginRequest    ManagedEntryOrigin = "request"
)

type ManagedEntryState string

const (
	ManagedEntryStateInvited                   ManagedEntryState = "invited"
	ManagedEntryStateAwaitingTeamAcceptance    ManagedEntryState = "awaiting-team-acceptance"
	ManagedEntryStateAwaitingOrganiserApproval ManagedEntryState = "awaiting-organiser-approval"
	ManagedEntryStateEnrolled                  ManagedEntryState = "enrolled"
	ManagedEntryStateWaitlisted                ManagedEntryState = "waitlisted"
	ManagedEntryStateRejected                  ManagedEntryState = "rejected"
	ManagedEntryStateWithdrawn                 ManagedEntryState = "withdrawn"
)

// ManagedEntryTransition carries the authority snapshot that made a durable
// state change. The application resolves it through the appropriate Space or
// People port; this domain layer only records and binds the trusted snapshot.
type ManagedEntryTransition struct {
	CommandID            string                          `json:"commandID"`
	ActorUserID          string                          `json:"actorUserID"`
	ActorRole            string                          `json:"actorRole"`
	AuthorityEvidenceID  string                          `json:"authorityEvidenceID"`
	AuthorityReservation *EnrollmentAuthorityReservation `json:"authorityReservation,omitempty"`
	FromState            ManagedEntryState               `json:"fromState,omitempty"`
	ToState              ManagedEntryState               `json:"toState"`
	OccurredAt           time.Time                       `json:"occurredAt"`
}

// ManagedEntryMutationOutcome is the complete post-mutation domain outcome.
// Persistence uses a compact immutable delta receipt below; readers rebuild
// this exact outcome from those deltas for historical replay.
type ManagedEntryMutationOutcome struct {
	Replayed         bool                 `json:"replayed"`
	Attempt          ManagedEntryAttempt  `json:"attempt"`
	WaitlistPosition uint16               `json:"waitlistPosition,omitempty"`
	PromotedAttempt  *ManagedEntryAttempt `json:"promotedAttempt,omitempty"`
	PromotedEntry    *Entry               `json:"promotedEntry,omitempty"`
	AggregateVersion int64                `json:"aggregateVersion"`
	ContentRevision  int64                `json:"contentRevision"`
}

type managedEntryAttemptResetReceipt struct {
	Origin              ManagedEntryOrigin `json:"origin"`
	InvitationCommandID string             `json:"invitationCommandID,omitempty"`
	SelectedMembers     []RosterMember     `json:"selectedMembers,omitempty"`
	AcceptedEntry       *Entry             `json:"acceptedEntry,omitempty"`
}

type managedEntryAttemptReceipt struct {
	EntryID       EntryID                          `json:"entryID"`
	ParticipantID ParticipantID                    `json:"participantID"`
	Kind          ParticipantKind                  `json:"kind"`
	State         ManagedEntryState                `json:"state"`
	Transition    ManagedEntryTransition           `json:"transition"`
	Reset         *managedEntryAttemptResetReceipt `json:"reset,omitempty"`
	AcceptedEntry *Entry                           `json:"acceptedEntry,omitempty"`
}

type managedPromotedAttemptReceipt struct {
	EntryID    EntryID                `json:"entryID"`
	Transition ManagedEntryTransition `json:"transition"`
}

// managedEntryMutationReceipt stores one transition, not the complete
// cumulative history. This keeps aggregate growth linear while the immutable
// transition chain still reconstructs exact historical outcomes.
type managedEntryMutationReceipt struct {
	Schema           uint8                          `json:"schema"`
	Replayed         bool                           `json:"replayed"`
	Attempt          managedEntryAttemptReceipt     `json:"attempt"`
	WaitlistPosition uint16                         `json:"waitlistPosition,omitempty"`
	PromotedAttempt  *managedPromotedAttemptReceipt `json:"promotedAttempt,omitempty"`
	PromotedEntry    *Entry                         `json:"promotedEntry,omitempty"`
	AggregateVersion int64                          `json:"aggregateVersion"`
	ContentRevision  int64                          `json:"contentRevision"`
}

// managedEntryCommand is domain-only. Application adapters construct it from
// independently-authorised caller, organiser, and Team Space snapshots. It is
// deliberately complete so a receipt hashes the participant, invitation,
// selected members, accepted roster, and authority that produced it.
type managedEntryCommand struct {
	CommandID                string
	ExpectedAggregateVersion int64
	EntryID                  EntryID
	ParticipantID            ParticipantID
	Kind                     ParticipantKind
	Origin                   ManagedEntryOrigin
	InvitationCommandID      string
	SelectedMembers          []RosterMember
	ActorUserID              string
	ActorRole                string
	AuthorityEvidenceID      string
	AuthorityReservation     *EnrollmentAuthorityReservation
	AcceptedRoster           []RosterMember
	AcceptedAt               time.Time
}

// managedEntryMutationPayload is the canonical persisted request payload. It
// intentionally hashes the aggregate identity and complete post state rather
// than a lossy command subset; validation can therefore reject
// cross-competition, evidence, invitation, roster and history grafts even
// after later transitions have changed the live attempt.
type managedEntryMutationPayload struct {
	CompetitionID            CompetitionID               `json:"competitionID"`
	ExpectedAggregateVersion int64                       `json:"expectedAggregateVersion"`
	Receipt                  managedEntryMutationReceipt `json:"receipt"`
}

// startManagedEntryMutation replays the command, or admits it and returns the
// attempt that it continues. An entry without a managed history has a zero
// attempt, which no valid command matches.
func (c *Competition) startManagedEntryMutation(
	command managedEntryCommand,
	action string,
	now time.Time,
) (previous ManagedEntryAttempt, outcome ManagedEntryMutationOutcome, replayed bool, err error) {
	if err := c.validateManagedCommand(command, action, now); err != nil {
		return previous, outcome, false, err
	}
	if outcome, replayed, err = c.replayManagedEntryMutation(command, action); err != nil || replayed {
		return previous, outcome, replayed, err
	}
	if command.ExpectedAggregateVersion != c.Version {
		return previous, outcome, false, &CompetitionStaleVersionError{CurrentAggregateVersion: c.Version}
	}
	attempts, err := c.managedEntryAttemptsSnapshot()
	if err != nil {
		return previous, outcome, false, err
	}
	if index := managedAttemptIndex(attempts, command.EntryID); index >= 0 {
		previous = attempts[index]
	}
	limit := maxManagedActiveTransitions
	if action == managedEntryActionWithdraw {
		// Two bounded escape slots remain after ordinary lifecycle work:
		// one for automatic promotion and one for final withdrawal.
		limit = maxManagedTransitionsPerAttempt
	}
	if len(previous.History) >= limit {
		return previous, outcome, false, ErrCompetitionFull
	}
	if err := c.checkNoPendingCommand(command.CommandID); err != nil {
		return previous, outcome, false, err
	}
	if action != managedEntryActionWithdraw && c.Status != CompetitionStatusEnrolling {
		return previous, outcome, false, ErrCompetitionNotEnrolling
	}
	if startsManagedAttempt(action) {
		if action == managedEntryActionRequest && c.EnrollmentPolicy == EnrollmentPolicyInviteOnly {
			return previous, outcome, false, ErrEnrollmentInvitationRequired
		}
		err = c.canBeginManagedAttempt(command, previous, attempts)
	}
	return previous, outcome, false, err
}

func startsManagedAttempt(action string) bool {
	return action == managedEntryActionInvite || action == managedEntryActionRequest
}

// canBeginManagedAttempt refuses a participant that already takes part. A
// participant whose earlier entry has no managed ledger is refused as well,
// because there is no history that the new attempt could continue.
func (c *Competition) canBeginManagedAttempt(
	command managedEntryCommand,
	previous ManagedEntryAttempt,
	attempts []ManagedEntryAttempt,
) error {
	storedID, stored := c.entryIDForParticipant(command.ParticipantID)
	if previous.EntryID != "" {
		if stored && storedID != command.EntryID ||
			previous.ParticipantID != command.ParticipantID ||
			previous.Kind != command.Kind ||
			!managedAttemptHasEnded(previous) {
			return ErrDuplicateParticipant
		}
		return nil
	}
	if stored || slices.ContainsFunc(attempts, func(attempt ManagedEntryAttempt) bool {
		return attempt.ParticipantID == command.ParticipantID
	}) {
		return ErrDuplicateParticipant
	}
	if len(attempts) >= maxManagedEntryAttempts {
		return ErrCompetitionFull
	}
	return nil
}

func managedAttemptHasEnded(attempt ManagedEntryAttempt) bool {
	return attempt.State == ManagedEntryStateRejected || attempt.State == ManagedEntryStateWithdrawn
}

func (c *Competition) inviteManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, managedEntryActionInvite, now)
	if err != nil || replayed {
		return outcome, err
	}
	state := ManagedEntryStateInvited
	if command.Kind == ParticipantKindTeam {
		state = ManagedEntryStateAwaitingTeamAcceptance
	}
	attempt := newManagedAttempt(command, previous)
	attempt.InvitationCommandID = command.CommandID
	return c.commitManagedEntryMutation(
		c.withOwnEntryCollections(),
		command,
		managedEntryActionInvite,
		transitionManagedAttempt(attempt, command, state, now),
		nil,
		nil,
	)
}

func (c *Competition) requestManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, managedEntryActionRequest, now)
	if err != nil || replayed {
		return outcome, err
	}
	attempt := newManagedAttempt(command, previous)
	next := c.withOwnEntryCollections()
	state := ManagedEntryStateAwaitingTeamAcceptance
	if command.Kind == ParticipantKindPerson {
		if command.ActorRole != "self" ||
			!command.AcceptedAt.Equal(now) ||
			len(command.AcceptedRoster) != 0 {
			return outcome, ErrInvalidCommand
		}
		if state, err = next.acceptManagedAttempt(&attempt, command); err != nil {
			return outcome, err
		}
	}
	return c.commitManagedEntryMutation(
		next,
		command,
		managedEntryActionRequest,
		transitionManagedAttempt(attempt, command, state, now),
		nil,
		nil,
	)
}

func (c *Competition) acceptManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, managedEntryActionAccept, now)
	if err != nil || replayed {
		return outcome, err
	}
	if !managedCommandMatchesAttempt(command, previous) {
		return outcome, ErrEntryNotFound
	}
	expected := ManagedEntryStateAwaitingTeamAcceptance
	if command.Kind == ParticipantKindPerson {
		expected = ManagedEntryStateInvited
		if command.ActorRole != "self" || len(command.AcceptedRoster) != 0 {
			return outcome, ErrEntryTransitionNotAllowed
		}
	}
	if previous.State != expected ||
		command.AcceptedAt.Before(previous.History[len(previous.History)-1].OccurredAt) ||
		command.AcceptedAt.After(now) {
		return outcome, ErrEntryTransitionNotAllowed
	}
	next := c.withOwnEntryCollections()
	attempt := cloneManagedEntryAttempt(previous)
	state, err := next.acceptManagedAttempt(&attempt, command)
	if err != nil {
		return outcome, err
	}
	return c.commitManagedEntryMutation(
		next,
		command,
		managedEntryActionAccept,
		transitionManagedAttempt(attempt, command, state, now),
		nil,
		nil,
	)
}

func (c *Competition) approveManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, managedEntryActionApprove, now)
	if err != nil || replayed {
		return outcome, err
	}
	if !managedCommandMatchesAttempt(command, previous) ||
		previous.State != ManagedEntryStateAwaitingOrganiserApproval {
		return outcome, ErrEntryTransitionNotAllowed
	}
	if acceptsManagedEntry(command) {
		return outcome, ErrInvalidCommand
	}
	next := c.withOwnEntryCollections()
	state, err := next.placeManagedEntry(*previous.AcceptedEntry)
	if err != nil {
		return outcome, err
	}
	return c.commitManagedEntryMutation(
		next,
		command,
		managedEntryActionApprove,
		transitionManagedAttempt(previous, command, state, now),
		nil,
		nil,
	)
}

func (c *Competition) rejectManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	return c.endManagedAttempt(command, managedEntryActionReject, now, func(previous ManagedEntryAttempt) bool {
		return previous.Origin == ManagedEntryOriginRequest &&
			previous.State == ManagedEntryStateAwaitingOrganiserApproval
	})
}

func (c *Competition) revokeManagedInvitation(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	return c.endManagedAttempt(command, managedEntryActionRevoke, now, func(previous ManagedEntryAttempt) bool {
		return previous.Origin == ManagedEntryOriginInvitation &&
			(previous.State == ManagedEntryStateInvited ||
				previous.State == ManagedEntryStateAwaitingTeamAcceptance)
	})
}

// endManagedAttempt rejects an attempt that has not been given a place.
func (c *Competition) endManagedAttempt(
	command managedEntryCommand,
	action string,
	now time.Time,
	allowed func(ManagedEntryAttempt) bool,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, action, now)
	if err != nil || replayed {
		return outcome, err
	}
	if !managedCommandMatchesAttempt(command, previous) || !allowed(previous) || acceptsManagedEntry(command) {
		return outcome, ErrEntryTransitionNotAllowed
	}
	return c.commitManagedEntryMutation(
		c.withOwnEntryCollections(),
		command,
		action,
		transitionManagedAttempt(previous, command, ManagedEntryStateRejected, now),
		nil,
		nil,
	)
}

func (c *Competition) withdrawManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	previous, outcome, replayed, err := c.startManagedEntryMutation(command, managedEntryActionWithdraw, now)
	if err != nil || replayed {
		return outcome, err
	}
	if !managedCommandMatchesAttempt(command, previous) ||
		managedAttemptHasEnded(previous) ||
		acceptsManagedEntry(command) {
		return outcome, ErrEntryTransitionNotAllowed
	}
	withdrawn := transitionManagedAttempt(previous, command, ManagedEntryStateWithdrawn, now)
	hasPlace := previous.State == ManagedEntryStateEnrolled || previous.State == ManagedEntryStateWaitlisted
	if c.Status != CompetitionStatusEnrolling {
		if (c.Status != CompetitionStatusLocked && c.Status != CompetitionStatusActive) ||
			previous.State != ManagedEntryStateEnrolled {
			return outcome, ErrEntryTransitionNotAllowed
		}
		before, err := CloneCompetition(c)
		if err != nil {
			return outcome, ErrInvalidCompetition
		}
		if _, err := c.applyPostLockWithdrawal(command.CommandID, command.EntryID, now.UTC()); err != nil {
			return outcome, err
		}
		outcome, err = c.commitManagedEntryMutation(c.withOwnEntryCollections(), command, managedEntryActionWithdraw, withdrawn, nil, nil)
		if err != nil {
			*c = *before
		}
		return outcome, err
	}
	next := c.withOwnEntryCollections()
	if !hasPlace {
		if previous.AcceptedEntry != nil {
			next.Withdrawals = append(next.Withdrawals, WithdrawalRecord{
				CommandID:     command.CommandID,
				EntrySnapshot: cloneEntry(*previous.AcceptedEntry),
				WithdrawnAt:   now.UTC(),
			})
		}
		return c.commitManagedEntryMutation(next, command, managedEntryActionWithdraw, withdrawn, nil, nil)
	}
	withdrawal, err := next.removeEntry(command.CommandID, command.EntryID, now.UTC())
	if err != nil {
		return outcome, ErrInvalidCompetition
	}
	var promotedAttempt *ManagedEntryAttempt
	if promoted, index, _ := c.managedAttemptByEntryID(withdrawal.PromotedEntryID); index >= 0 {
		promoted = transitionManagedAttempt(promoted, command, ManagedEntryStateEnrolled, now)
		promotedAttempt = &promoted
	}
	return c.commitManagedEntryMutation(
		next,
		command,
		managedEntryActionWithdraw,
		withdrawn,
		promotedAttempt,
		next.findEntry(withdrawal.PromotedEntryID),
	)
}

// acceptsManagedEntry reports whether a command carries an acceptance.
func acceptsManagedEntry(command managedEntryCommand) bool {
	return len(command.AcceptedRoster) != 0 || !command.AcceptedAt.IsZero()
}

func (c *Competition) validateManagedCommand(
	command managedEntryCommand,
	action string,
	now time.Time,
) error {
	expectedOrigin := map[string]ManagedEntryOrigin{
		managedEntryActionInvite:  ManagedEntryOriginInvitation,
		managedEntryActionRequest: ManagedEntryOriginRequest,
	}
	if !validManagedOpaqueString(command.CommandID, true) ||
		!validManagedOpaqueString(string(command.EntryID), true) ||
		!validManagedOpaqueString(string(command.ParticipantID), true) ||
		!validManagedOpaqueString(command.ActorUserID, true) ||
		!validManagedActorRole(command.ActorRole) ||
		!validManagedOpaqueString(command.AuthorityEvidenceID, true) ||
		!validManagedOpaqueString(command.InvitationCommandID, false) ||
		command.ExpectedAggregateVersion < 0 || now.IsZero() ||
		now.Before(c.CreatedAt) ||
		(command.Kind != ParticipantKindPerson && command.Kind != ParticipantKindTeam) ||
		command.Kind != c.ParticipantKind ||
		len(command.SelectedMembers) > maxManagedSelectedMembers ||
		(command.Kind == ParticipantKindTeam &&
			len(command.SelectedMembers) > c.RosterPolicy.MaxTeamMembers) ||
		!validCanonicalRosterMembers(command.SelectedMembers) ||
		(command.Kind == ParticipantKindPerson && len(command.SelectedMembers) != 0) ||
		!c.validManagedAuthorityReservation(command, action, now) ||
		(startsManagedAttempt(action) &&
			(command.Origin != expectedOrigin[action] || command.InvitationCommandID != "")) {
		return ErrInvalidCommand
	}
	return nil
}

func (c *Competition) validManagedAuthorityReservation(
	command managedEntryCommand,
	action string,
	now time.Time,
) bool {
	reservation := command.AuthorityReservation
	if reservation == nil {
		return false
	}
	expectedDecision, expectedScope := managedAuthorityDecisionAndScope(
		action,
		command.Kind,
		command.ParticipantID,
		c.OwnerSpaceID,
	)
	return validEnrollmentAuthorityReservation(
		*reservation,
		command.CommandID,
		command.ActorUserID,
		command.ActorRole,
		command.AuthorityEvidenceID,
		expectedDecision,
		expectedScope,
		now,
		c.CreatedAt,
	)
}

// managedAuthorityDecisionAndScope returns which authority admits a managed
// action, and the space or person for which it decides.
func managedAuthorityDecisionAndScope(
	action string,
	kind ParticipantKind,
	participantID ParticipantID,
	ownerSpaceID SpaceID,
) (EnrollmentAuthorityDecision, string) {
	switch {
	case action == managedEntryActionInvite,
		action == managedEntryActionApprove,
		action == managedEntryActionReject,
		action == managedEntryActionRevoke:
		return EnrollmentAuthorityOrganiser, string(ownerSpaceID)
	case kind == ParticipantKindPerson:
		return EnrollmentAuthorityIndividualSelf, string(participantID)
	case action == managedEntryActionRequest:
		return EnrollmentAuthorityTeamProposal, string(participantID)
	case action == managedEntryActionAccept:
		return EnrollmentAuthorityTeamAcceptance, string(participantID)
	default:
		return EnrollmentAuthorityTeamManager, string(participantID)
	}
}

func validEnrollmentAuthorityReservation(
	reservation EnrollmentAuthorityReservation,
	commandID, actorUserID, actorRole, evidenceID string,
	decision EnrollmentAuthorityDecision,
	scopeID string,
	occurredAt, competitionCreatedAt time.Time,
) bool {
	return validManagedOpaqueString(reservation.ProviderID, true) &&
		validManagedOpaqueString(reservation.ReservationID, true) &&
		validManagedOpaqueString(reservation.CommandID, true) &&
		validManagedOpaqueString(reservation.SubjectUserID, true) &&
		validManagedActorRole(reservation.ActorRole) &&
		validManagedOpaqueString(reservation.ScopeID, true) &&
		validManagedOpaqueString(reservation.Revision, true) &&
		validManagedOpaqueString(reservation.EvidenceID, true) &&
		reservation.CommandID == commandID &&
		reservation.SubjectUserID == actorUserID &&
		reservation.ActorRole == actorRole &&
		reservation.ScopeID == scopeID &&
		reservation.Decision == decision &&
		reservation.Revision != "" &&
		reservation.EvidenceID == evidenceID &&
		!reservation.ReservedAt.IsZero() &&
		!reservation.ExpiresAt.IsZero() &&
		!reservation.ReservedAt.Before(competitionCreatedAt) &&
		!occurredAt.Before(reservation.ReservedAt) &&
		occurredAt.Before(reservation.ExpiresAt) &&
		reservation.ExpiresAt.Sub(reservation.ReservedAt) > 0 &&
		reservation.ExpiresAt.Sub(reservation.ReservedAt) <=
			maxManagedAuthorityReservationTTL
}

// newManagedAttempt starts an attempt that continues the history of an ended
// one.
func newManagedAttempt(command managedEntryCommand, previous ManagedEntryAttempt) ManagedEntryAttempt {
	return ManagedEntryAttempt{
		EntryID:         command.EntryID,
		ParticipantID:   command.ParticipantID,
		Kind:            command.Kind,
		Origin:          command.Origin,
		SelectedMembers: cloneRosterMembers(command.SelectedMembers),
		State:           previous.State,
		History:         previous.History,
	}
}

func transitionManagedAttempt(
	previous ManagedEntryAttempt,
	command managedEntryCommand,
	state ManagedEntryState,
	now time.Time,
) ManagedEntryAttempt {
	next := cloneManagedEntryAttempt(previous)
	next.State = state
	next.History = append(next.History, ManagedEntryTransition{
		CommandID:           command.CommandID,
		ActorUserID:         command.ActorUserID,
		ActorRole:           command.ActorRole,
		AuthorityEvidenceID: command.AuthorityEvidenceID,
		AuthorityReservation: cloneEnrollmentAuthorityReservation(
			command.AuthorityReservation,
		),
		FromState:  previous.State,
		ToState:    state,
		OccurredAt: now.UTC(),
	})
	return next
}

// acceptManagedAttempt records the participant's own acceptance and gives the
// entry a place, unless the organiser has to approve it first. An invited
// person has the organiser's consent already.
func (c *Competition) acceptManagedAttempt(attempt *ManagedEntryAttempt, command managedEntryCommand) (ManagedEntryState, error) {
	entry := Entry{
		ID:            command.EntryID,
		ParticipantID: command.ParticipantID,
		Kind:          command.Kind,
		Roster:        cloneRosterMembers(command.AcceptedRoster),
		Acceptance: EntryAcceptance{
			ActorUserID: command.ActorUserID,
			ActorRole:   command.ActorRole,
			EvidenceID:  command.AuthorityEvidenceID,
			AcceptedAt:  command.AcceptedAt.UTC(),
		},
	}
	if len(entry.Roster) > maxManagedSelectedMembers ||
		!validCanonicalRosterMembers(entry.Roster) ||
		!rosterContainsAll(entry.Roster, attempt.SelectedMembers) {
		return "", ErrInvalidEntry
	}
	attempt.AcceptedEntry = &entry
	invitedPerson := attempt.Kind == ParticipantKindPerson && attempt.Origin == ManagedEntryOriginInvitation
	if c.EnrollmentPolicy != EnrollmentPolicyOpen && !invitedPerson &&
		(attempt.Kind == ParticipantKindPerson || c.EnrollmentPolicy == EnrollmentPolicyApprovalRequired) {
		return ManagedEntryStateAwaitingOrganiserApproval, c.validateEntry(entry)
	}
	return c.placeManagedEntry(entry)
}

func (c *Competition) placeManagedEntry(entry Entry) (ManagedEntryState, error) {
	position, err := c.placeEntry(entry)
	if err != nil {
		return "", err
	}
	if position > 0 {
		return ManagedEntryStateWaitlisted, nil
	}
	return ManagedEntryStateEnrolled, nil
}

// ManagedEntryAttemptsSnapshot reconstructs the M4b attempt projection from
// immutable command receipts. Keeping the ledger in the existing
// ProcessedCommands field preserves the released Competition struct shape and
// avoids a second mutable copy that can drift from its receipts.
func (c *Competition) ManagedEntryAttemptsSnapshot() (
	[]ManagedEntryAttempt,
	error,
) {
	// The public projection never trusts receipts in isolation. Validate the
	// complete aggregate first; validation itself uses the private
	// reconstruction path to avoid recursion.
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c.managedEntryAttemptsSnapshot()
}

func (c *Competition) managedEntryAttemptsSnapshot() (
	[]ManagedEntryAttempt,
	error,
) {
	ledger, err := c.managedEntryLedger(c.commandsInOrder())
	return ledger.attempts, err
}

// managedEntryLedger is what the managed receipts of a Competition prove.
type managedEntryLedger struct {
	// attempts holds the current attempt of every entry, oldest entry first.
	attempts []ManagedEntryAttempt
	// outcomes holds the outcome of every managed command.
	outcomes map[string]ManagedEntryMutationOutcome
}

// managedEntryLedger replays the managed receipts, and the promotions that
// released and individual withdrawals caused, in the order of the commands.
func (c *Competition) managedEntryLedger(commands []recordedCommand) (managedEntryLedger, error) {
	var ledger managedEntryLedger
	if !slices.ContainsFunc(commands, func(command recordedCommand) bool { return isManagedEntryAction(command.Action) }) {
		return ledger, nil
	}
	waitlistPositions, ok := c.managedWaitlistPositions(commands)
	if !ok {
		return ledger, ErrInvalidCompetition
	}
	ledger.outcomes = make(map[string]ManagedEntryMutationOutcome)
	receiptBytes := 0
	for _, command := range commands {
		if !isManagedEntryAction(command.Action) {
			if !ledger.promoteByRelease(c, command) {
				return managedEntryLedger{}, ErrInvalidCompetition
			}
			continue
		}
		receiptBytes += len(command.Outcome)
		outcome, ok := ledger.apply(c, command)
		if !ok ||
			len(ledger.outcomes) >= maxManagedMutationReceipts ||
			receiptBytes > maxManagedReceiptBudgetBytes ||
			outcome.WaitlistPosition != waitlistPositions[command.id] ||
			!validManagedEntryAttemptShape(c, outcome.Attempt) ||
			(outcome.PromotedAttempt != nil && !validManagedEntryAttemptShape(c, *outcome.PromotedAttempt)) ||
			!c.validManagedAttemptAction(command, outcome) ||
			!c.validManagedPromotionOutcome(outcome) {
			return managedEntryLedger{}, ErrInvalidCompetition
		}
		ledger.outcomes[command.id] = cloneManagedEntryMutationOutcome(outcome)
	}
	return ledger, nil
}

// promoteByRelease applies a promotion that a released or an individual
// withdrawal gave to a managed attempt.
func (ledger *managedEntryLedger) promoteByRelease(c *Competition, command recordedCommand) bool {
	transition := ManagedEntryTransition{
		CommandID:  command.id,
		FromState:  ManagedEntryStateWaitlisted,
		ToState:    ManagedEntryStateEnrolled,
		OccurredAt: command.ProcessedAt,
	}
	var promotedID EntryID
	switch command.Action {
	case entryActionWithdrawIndividual:
		outcome, _ := replayOutcome[IndividualEntryMutationOutcome](&command.ProcessedCommand)
		if outcome.Promoted != nil {
			promotedID = outcome.Promoted.EntryID
			last := lastEntryTransition(*outcome.Promoted)
			transition.ActorUserID = last.ActorUserID
			transition.ActorRole = "self"
			transition.AuthorityEvidenceID = last.AuthorityEvidenceID
		}
	case "withdraw":
		if withdrawal := withdrawalForCommand(c.Withdrawals, command.id); withdrawal != nil {
			promotedID = withdrawal.PromotedEntryID
			transition.ActorUserID = "competios-system"
			transition.ActorRole = "waitlist-promotion"
			transition.AuthorityEvidenceID = "legacy-withdrawal:" + command.id
		}
	}
	index := managedAttemptIndex(ledger.attempts, promotedID)
	return index < 0 || ledger.promote(index, transition)
}

func (ledger *managedEntryLedger) promote(index int, transition ManagedEntryTransition) bool {
	promoted := &ledger.attempts[index]
	if promoted.State != ManagedEntryStateWaitlisted {
		return false
	}
	promoted.State = transition.ToState
	promoted.History = append(promoted.History, transition)
	return true
}

// apply replays one managed receipt. It reports false for a receipt that does
// not continue the ledger.
func (ledger *managedEntryLedger) apply(c *Competition, command recordedCommand) (ManagedEntryMutationOutcome, bool) {
	var outcome ManagedEntryMutationOutcome
	receipt, ok := decodeManagedReceipt(command)
	if !ok || command.PayloadHash != commandPayloadHash(
		command.Action,
		managedMutationPayloadForReceipt(c.ID, command.PreviousAggregateVersion, receipt),
	) {
		return outcome, false
	}
	index := managedAttemptIndex(ledger.attempts, receipt.Attempt.EntryID)
	var attempt ManagedEntryAttempt
	if index >= 0 {
		attempt = ledger.attempts[index]
	}
	if reset := receipt.Attempt.Reset; reset != nil {
		if index >= 0 && !managedAttemptHasEnded(attempt) ||
			index < 0 && len(ledger.attempts) >= maxManagedEntryAttempts {
			return outcome, false
		}
		attempt = ManagedEntryAttempt{
			EntryID:             receipt.Attempt.EntryID,
			ParticipantID:       receipt.Attempt.ParticipantID,
			Kind:                receipt.Attempt.Kind,
			Origin:              reset.Origin,
			InvitationCommandID: reset.InvitationCommandID,
			SelectedMembers:     reset.SelectedMembers,
			AcceptedEntry:       reset.AcceptedEntry,
			State:               attempt.State,
			History:             attempt.History,
		}
		if index < 0 {
			index = len(ledger.attempts)
			ledger.attempts = append(ledger.attempts, attempt)
		}
	}
	if accepted := receipt.Attempt.AcceptedEntry; accepted != nil && attempt.AcceptedEntry == nil {
		attempt.AcceptedEntry = accepted
	}
	limit := maxManagedActiveTransitions
	if command.Action == managedEntryActionWithdraw {
		limit = maxManagedTransitionsPerAttempt
	}
	transition := receipt.Attempt.Transition
	if index < 0 ||
		attempt.ParticipantID != receipt.Attempt.ParticipantID ||
		attempt.Kind != receipt.Attempt.Kind ||
		transition.FromState != attempt.State ||
		!transition.OccurredAt.Equal(command.ProcessedAt) ||
		len(attempt.History) >= limit {
		return outcome, false
	}
	attempt.State = receipt.Attempt.State
	attempt.History = append(attempt.History, transition)
	ledger.attempts[index] = attempt
	outcome = ManagedEntryMutationOutcome{
		Attempt:          attempt,
		WaitlistPosition: receipt.WaitlistPosition,
		PromotedEntry:    receipt.PromotedEntry,
		AggregateVersion: receipt.AggregateVersion,
		ContentRevision:  receipt.ContentRevision,
	}
	if promotion := receipt.PromotedAttempt; promotion != nil {
		promotedIndex := managedAttemptIndex(ledger.attempts, promotion.EntryID)
		if promotedIndex < 0 ||
			promotion.Transition.CommandID != command.id ||
			promotion.Transition.FromState != ManagedEntryStateWaitlisted ||
			promotion.Transition.ToState != ManagedEntryStateEnrolled ||
			!promotion.Transition.OccurredAt.Equal(command.ProcessedAt) ||
			!ledger.promote(promotedIndex, promotion.Transition) {
			return outcome, false
		}
		outcome.PromotedAttempt = &ledger.attempts[promotedIndex]
	}
	return outcome, true
}

func decodeManagedReceipt(command recordedCommand) (managedEntryMutationReceipt, bool) {
	var receipt managedEntryMutationReceipt
	return receipt, len(command.Outcome) <= maxManagedDeltaJSONBytes &&
		json.Unmarshal(command.Outcome, &receipt) == nil &&
		receipt.Schema == managedEntryReceiptSchema &&
		!receipt.Replayed &&
		receipt.AggregateVersion == command.AggregateVersion &&
		receipt.ContentRevision == command.AggregateVersion &&
		validManagedMutationReceiptShape(command.id, command.Action, receipt)
}

func validManagedMutationReceiptShape(
	commandID, action string,
	receipt managedEntryMutationReceipt,
) bool {
	attempt := receipt.Attempt
	if !validManagedOpaqueString(commandID, true) ||
		!validManagedOpaqueString(string(attempt.EntryID), true) ||
		!validManagedOpaqueString(string(attempt.ParticipantID), true) ||
		attempt.Transition.CommandID != commandID ||
		attempt.Transition.ToState != attempt.State ||
		(receipt.PromotedAttempt != nil &&
			action != managedEntryActionWithdraw) ||
		(receipt.PromotedEntry != nil &&
			action != managedEntryActionWithdraw) {
		return false
	}
	switch action {
	case managedEntryActionInvite:
		return attempt.Reset != nil &&
			attempt.AcceptedEntry == nil &&
			attempt.Reset.Origin == ManagedEntryOriginInvitation &&
			attempt.Reset.InvitationCommandID == commandID &&
			attempt.Reset.AcceptedEntry == nil
	case managedEntryActionRequest:
		return attempt.Reset != nil &&
			attempt.AcceptedEntry == nil &&
			attempt.Reset.Origin == ManagedEntryOriginRequest &&
			attempt.Reset.InvitationCommandID == ""
	case managedEntryActionAccept:
		return attempt.Reset == nil && attempt.AcceptedEntry != nil
	default:
		return attempt.Reset == nil && attempt.AcceptedEntry == nil
	}
}

func managedAttemptIndex(attempts []ManagedEntryAttempt, entryID EntryID) int {
	return slices.IndexFunc(attempts, func(attempt ManagedEntryAttempt) bool { return attempt.EntryID == entryID })
}

func (c *Competition) managedAttemptByEntryID(
	entryID EntryID,
) (ManagedEntryAttempt, int, error) {
	attempts, err := c.managedEntryAttemptsSnapshot()
	index := managedAttemptIndex(attempts, entryID)
	if index < 0 {
		return ManagedEntryAttempt{}, -1, err
	}
	return attempts[index], index, nil
}

// managedAttemptForCommand returns the attempt that a command changed or, for
// a new command, the attempt that it would change. The current attempt comes
// with ErrCommandConflict when the command ID belongs to something else.
func (c *Competition) managedAttemptForCommand(
	entryID EntryID,
	commandID, action string,
) (attempt ManagedEntryAttempt, found bool, err error) {
	ledger, err := c.managedEntryLedger(c.commandsInOrder())
	if err != nil {
		return attempt, false, err
	}
	if index := managedAttemptIndex(ledger.attempts, entryID); index >= 0 {
		attempt, found = ledger.attempts[index], true
	}
	if processed, exists := c.ProcessedCommands[commandID]; exists {
		outcome := ledger.outcomes[commandID]
		if processed.Action != action || outcome.Attempt.EntryID != entryID {
			return attempt, found, ErrCommandConflict
		}
		attempt = outcome.Attempt
	}
	return attempt, found, nil
}

func (c *Competition) replayManagedEntryMutation(
	command managedEntryCommand,
	action string,
) (ManagedEntryMutationOutcome, bool, error) {
	processed, exists := c.ProcessedCommands[command.CommandID]
	if !exists {
		return ManagedEntryMutationOutcome{}, false, nil
	}
	ledger, _ := c.managedEntryLedger(c.commandsInOrder())
	outcome := ledger.outcomes[command.CommandID]
	if processed.Action != action ||
		processed.PreviousAggregateVersion != command.ExpectedAggregateVersion ||
		!managedCommandMatchesOutcome(command, action, outcome) {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome.Replayed = true
	return outcome, true, nil
}

// withOwnEntryCollections returns a copy whose entries can change without
// changing the original.
func (c *Competition) withOwnEntryCollections() *Competition {
	next := *c
	next.Entries = slices.Clone(c.Entries)
	next.Waitlist = slices.Clone(c.Waitlist)
	next.Withdrawals = slices.Clone(c.Withdrawals)
	return &next
}

// commitManagedEntryMutation records the receipt on the changed copy and then
// makes that copy the Competition, unless it would outgrow its storage.
func (c *Competition) commitManagedEntryMutation(
	next *Competition,
	command managedEntryCommand,
	action string,
	attempt ManagedEntryAttempt,
	promotedAttempt *ManagedEntryAttempt,
	promotedEntry *Entry,
) (ManagedEntryMutationOutcome, error) {
	outcome := cloneManagedEntryMutationOutcome(ManagedEntryMutationOutcome{
		Attempt:          attempt,
		WaitlistPosition: uint16(entryIndex(next.Waitlist, attempt.EntryID) + 1),
		PromotedAttempt:  promotedAttempt,
		PromotedEntry:    promotedEntry,
		AggregateVersion: c.Version + 1,
		ContentRevision:  c.Version + 1,
	})
	receipt := managedMutationReceiptForOutcome(action, outcome)
	next.ProcessedCommands = maps.Clone(c.ProcessedCommands)
	next.recordCommand(
		command.CommandID,
		action,
		commandPayloadHash(action, managedMutationPayloadForReceipt(c.ID, command.ExpectedAggregateVersion, receipt)),
		receipt,
		receipt.Attempt.Transition.OccurredAt,
	)
	receiptBytes := len(next.ProcessedCommands[command.CommandID].Outcome)
	if receiptBytes > maxManagedDeltaJSONBytes ||
		!c.managedReceiptFitsBudget(receiptBytes) ||
		!next.fitsManagedAggregateBudget() {
		return ManagedEntryMutationOutcome{}, ErrCompetitionFull
	}
	*c = *next
	return outcome, nil
}

func (c *Competition) fitsManagedAggregateBudget() bool {
	encoded, err := json.Marshal(c)
	return err == nil && len(encoded) <= maxManagedAggregateJSONBytes
}

func managedMutationPayloadForReceipt(
	competitionID CompetitionID,
	expectedVersion int64,
	receipt managedEntryMutationReceipt,
) managedEntryMutationPayload {
	return managedEntryMutationPayload{
		CompetitionID:            competitionID,
		ExpectedAggregateVersion: expectedVersion,
		Receipt:                  receipt,
	}
}

func managedMutationReceiptForOutcome(
	action string,
	outcome ManagedEntryMutationOutcome,
) managedEntryMutationReceipt {
	receipt := managedEntryMutationReceipt{
		Schema: managedEntryReceiptSchema,
		Attempt: managedEntryAttemptReceipt{
			EntryID:       outcome.Attempt.EntryID,
			ParticipantID: outcome.Attempt.ParticipantID,
			Kind:          outcome.Attempt.Kind,
			State:         outcome.Attempt.State,
			Transition: cloneManagedEntryTransition(
				outcome.Attempt.History[len(outcome.Attempt.History)-1],
			),
		},
		WaitlistPosition: outcome.WaitlistPosition,
		PromotedEntry:    cloneOptionalEntry(outcome.PromotedEntry),
		AggregateVersion: outcome.AggregateVersion,
		ContentRevision:  outcome.ContentRevision,
	}
	switch action {
	case managedEntryActionInvite, managedEntryActionRequest:
		receipt.Attempt.Reset = &managedEntryAttemptResetReceipt{
			Origin:              outcome.Attempt.Origin,
			InvitationCommandID: outcome.Attempt.InvitationCommandID,
			SelectedMembers: cloneRosterMembers(
				outcome.Attempt.SelectedMembers,
			),
			AcceptedEntry: cloneOptionalEntry(outcome.Attempt.AcceptedEntry),
		}
	case managedEntryActionAccept:
		receipt.Attempt.AcceptedEntry =
			cloneOptionalEntry(outcome.Attempt.AcceptedEntry)
	}
	if outcome.PromotedAttempt != nil {
		receipt.PromotedAttempt = &managedPromotedAttemptReceipt{
			EntryID: outcome.PromotedAttempt.EntryID,
			Transition: cloneManagedEntryTransition(
				outcome.PromotedAttempt.History[len(outcome.PromotedAttempt.History)-1],
			),
		}
	}
	return receipt
}

func (c *Competition) managedReceiptFitsBudget(nextBytes int) bool {
	count := 0
	total := nextBytes
	for _, processed := range c.ProcessedCommands {
		if !isManagedEntryAction(processed.Action) {
			continue
		}
		count++
		total += len(processed.Outcome)
	}
	return count < maxManagedMutationReceipts &&
		total <= maxManagedReceiptBudgetBytes
}

func managedCommandMatchesOutcome(
	command managedEntryCommand,
	action string,
	outcome ManagedEntryMutationOutcome,
) bool {
	attempt := outcome.Attempt
	if startsManagedAttempt(action) {
		// The invitation of an attempt is the command itself.
		attempt.InvitationCommandID = ""
	}
	if !managedCommandMatchesAttempt(command, attempt) ||
		attempt.History[len(attempt.History)-1].ActorUserID != command.ActorUserID ||
		command.AuthorityEvidenceID == "" {
		return false
	}
	switch action {
	case managedEntryActionInvite, managedEntryActionRequest:
		return command.Origin == attempt.Origin && command.InvitationCommandID == ""
	case managedEntryActionAccept:
		return true
	default:
		return !acceptsManagedEntry(command)
	}
}

func managedCommandMatchesAttempt(command managedEntryCommand, attempt ManagedEntryAttempt) bool {
	return command.EntryID == attempt.EntryID &&
		command.ParticipantID == attempt.ParticipantID &&
		command.Kind == attempt.Kind &&
		slices.Equal(command.SelectedMembers, attempt.SelectedMembers) &&
		(command.Origin == attempt.Origin || command.Origin == "") &&
		(command.InvitationCommandID == attempt.InvitationCommandID ||
			command.InvitationCommandID == "")
}

func validCanonicalRosterMembers(members []RosterMember) bool {
	for index, member := range members {
		if !validManagedOpaqueString(member.UserID, true) ||
			(index > 0 && members[index-1].UserID >= member.UserID) {
			return false
		}
	}
	return true
}

func validManagedOpaqueString(value string, required bool) bool {
	if value == "" {
		return !required
	}
	return utf8.ValidString(value) &&
		len(value) <= maxManagedOpaqueStringBytes
}

func validManagedActorRole(value string) bool {
	return value != "" &&
		utf8.ValidString(value) &&
		len(value) <= maxManagedActorRoleBytes
}

func rosterContainsAll(roster, selected []RosterMember) bool {
	return !slices.ContainsFunc(selected, func(member RosterMember) bool {
		return !slices.Contains(roster, member)
	})
}

func cloneRosterMembers(values []RosterMember) []RosterMember {
	return append([]RosterMember(nil), values...)
}

func cloneOptionalEntry(entry *Entry) *Entry {
	if entry == nil {
		return nil
	}
	value := cloneEntry(*entry)
	return &value
}

func cloneEnrollmentAuthorityReservation(
	reservation *EnrollmentAuthorityReservation,
) *EnrollmentAuthorityReservation {
	if reservation == nil {
		return nil
	}
	value := *reservation
	return &value
}

func cloneManagedEntryTransitions(values []ManagedEntryTransition) []ManagedEntryTransition {
	result := append([]ManagedEntryTransition(nil), values...)
	for index := range result {
		result[index] = cloneManagedEntryTransition(result[index])
	}
	return result
}

func cloneManagedEntryTransition(
	value ManagedEntryTransition,
) ManagedEntryTransition {
	value.AuthorityReservation =
		cloneEnrollmentAuthorityReservation(value.AuthorityReservation)
	return value
}

func cloneManagedEntryAttempt(attempt ManagedEntryAttempt) ManagedEntryAttempt {
	attempt.SelectedMembers = cloneRosterMembers(attempt.SelectedMembers)
	attempt.AcceptedEntry = cloneOptionalEntry(attempt.AcceptedEntry)
	attempt.History = cloneManagedEntryTransitions(attempt.History)
	return attempt
}

func cloneOptionalManagedEntryAttempt(
	attempt *ManagedEntryAttempt,
) *ManagedEntryAttempt {
	if attempt == nil {
		return nil
	}
	value := cloneManagedEntryAttempt(*attempt)
	return &value
}

func cloneManagedEntryMutationOutcome(
	outcome ManagedEntryMutationOutcome,
) ManagedEntryMutationOutcome {
	outcome.Attempt = cloneManagedEntryAttempt(outcome.Attempt)
	outcome.PromotedAttempt = cloneOptionalManagedEntryAttempt(outcome.PromotedAttempt)
	outcome.PromotedEntry = cloneOptionalEntry(outcome.PromotedEntry)
	return outcome
}

func entriesEqual(left, right Entry) bool {
	return left.ID == right.ID &&
		left.ParticipantID == right.ParticipantID &&
		left.Kind == right.Kind &&
		left.SeedRank == right.SeedRank &&
		left.PublicDisplayName == right.PublicDisplayName &&
		left.WithdrawnAt.Equal(right.WithdrawnAt) &&
		left.Acceptance == right.Acceptance &&
		slices.Equal(left.Roster, right.Roster)
}

func entriesMatchAcceptedPostLockSnapshot(
	accepted, withdrawn Entry,
) bool {
	if !accepted.WithdrawnAt.IsZero() || withdrawn.WithdrawnAt.IsZero() {
		return false
	}
	withdrawn.WithdrawnAt = time.Time{}
	return entriesEqual(accepted, withdrawn)
}

func (c *Competition) validateManagedEntryAttempts(
	attempts []ManagedEntryAttempt,
) bool {
	if len(attempts) > 0 && !c.fitsManagedAggregateBudget() {
		return false
	}
	participants := make(map[ParticipantID]struct{}, len(attempts))
	for _, attempt := range attempts {
		participants[attempt.ParticipantID] = struct{}{}
		if !validManagedEntryAttemptShape(c, attempt) || !c.validManagedAttemptCurrentBinding(attempt) {
			return false
		}
	}
	return len(participants) == len(attempts)
}

func validManagedEntryAttemptShape(c *Competition, attempt ManagedEntryAttempt) bool {
	if !validManagedOpaqueString(string(attempt.EntryID), true) ||
		!validManagedOpaqueString(string(attempt.ParticipantID), true) ||
		attempt.Kind != c.ParticipantKind || len(attempt.History) == 0 ||
		len(attempt.History) > maxManagedTransitionsPerAttempt ||
		len(attempt.SelectedMembers) > maxManagedSelectedMembers ||
		(attempt.Kind == ParticipantKindTeam &&
			len(attempt.SelectedMembers) > c.RosterPolicy.MaxTeamMembers) ||
		!validCanonicalRosterMembers(attempt.SelectedMembers) ||
		(attempt.Kind == ParticipantKindPerson && len(attempt.SelectedMembers) != 0) {
		return false
	}
	if attempt.Origin == ManagedEntryOriginInvitation {
		if !validManagedOpaqueString(attempt.InvitationCommandID, true) {
			return false
		}
	} else if attempt.Origin != ManagedEntryOriginRequest || attempt.InvitationCommandID != "" {
		return false
	}
	if attempt.AcceptedEntry != nil {
		entry := *attempt.AcceptedEntry
		if !validManagedOpaqueString(string(entry.ID), true) ||
			!validManagedOpaqueString(string(entry.ParticipantID), true) ||
			!validManagedOpaqueString(entry.Acceptance.ActorUserID, true) ||
			!validManagedActorRole(entry.Acceptance.ActorRole) ||
			!validManagedOpaqueString(entry.Acceptance.EvidenceID, true) ||
			entry.ID != attempt.EntryID || entry.ParticipantID != attempt.ParticipantID ||
			entry.Kind != attempt.Kind ||
			len(entry.Roster) > maxManagedSelectedMembers ||
			!validCanonicalRosterMembers(entry.Roster) ||
			!c.validateStoredEntry(entry) ||
			!c.validManagedAcceptanceBinding(attempt) ||
			(entry.Kind == ParticipantKindTeam &&
				!rosterContainsAll(entry.Roster, attempt.SelectedMembers)) {
			return false
		}
	}
	state := ManagedEntryState("")
	notBefore := c.CreatedAt
	for _, transition := range attempt.History {
		processed := c.ProcessedCommands[transition.CommandID]
		if !validManagedOpaqueString(transition.CommandID, true) ||
			!validManagedOpaqueString(transition.ActorUserID, true) ||
			!validManagedActorRole(transition.ActorRole) ||
			!validManagedOpaqueString(transition.AuthorityEvidenceID, true) ||
			transition.FromState != state ||
			transition.OccurredAt.Before(notBefore) ||
			!validManagedStateChange(state, transition.ToState) {
			return false
		}
		if isManagedEntryAction(processed.Action) {
			decision, scopeID := managedStoredAuthorityExpectation(c, attempt, processed)
			if transition.AuthorityReservation == nil ||
				!validEnrollmentAuthorityReservation(
					*transition.AuthorityReservation,
					transition.CommandID,
					transition.ActorUserID,
					transition.ActorRole,
					transition.AuthorityEvidenceID,
					decision,
					scopeID,
					transition.OccurredAt,
					c.CreatedAt,
				) {
				return false
			}
		} else if (processed.Action != entryActionWithdrawIndividual &&
			processed.Action != "withdraw") ||
			transition.AuthorityReservation != nil {
			return false
		}
		state = transition.ToState
		notBefore = transition.OccurredAt
	}
	return state == attempt.State &&
		(attempt.AcceptedEntry != nil ||
			attempt.State != ManagedEntryStateEnrolled &&
				attempt.State != ManagedEntryStateWaitlisted &&
				attempt.State != ManagedEntryStateAwaitingOrganiserApproval)
}

// managedStoredAuthorityExpectation returns the authority behind a recorded
// command. A withdrawal acts for the entry that left, which is another one for
// the attempt that it promoted.
func managedStoredAuthorityExpectation(
	c *Competition,
	attempt ManagedEntryAttempt,
	processed ProcessedCommand,
) (EnrollmentAuthorityDecision, string) {
	kind := attempt.Kind
	participantID := attempt.ParticipantID
	if processed.Action == managedEntryActionWithdraw {
		receipt, _ := replayOutcome[managedEntryMutationReceipt](&processed)
		kind = receipt.Attempt.Kind
		participantID = receipt.Attempt.ParticipantID
	}
	return managedAuthorityDecisionAndScope(processed.Action, kind, participantID, c.OwnerSpaceID)
}

// validManagedAcceptanceBinding requires that the accepted entry is what the
// latest acceptance in the history accepted.
func (c *Competition) validManagedAcceptanceBinding(
	attempt ManagedEntryAttempt,
) bool {
	notBefore := c.CreatedAt
	valid := false
	acceptance := attempt.AcceptedEntry.Acceptance
	for _, transition := range attempt.History {
		action := c.ProcessedCommands[transition.CommandID].Action
		if action == managedEntryActionAccept ||
			action == managedEntryActionRequest && attempt.Kind == ParticipantKindPerson {
			valid = acceptance.ActorUserID == transition.ActorUserID &&
				acceptance.ActorRole == transition.ActorRole &&
				acceptance.EvidenceID == transition.AuthorityEvidenceID &&
				!acceptance.AcceptedAt.Before(notBefore) &&
				!acceptance.AcceptedAt.After(transition.OccurredAt)
		}
		notBefore = transition.OccurredAt
	}
	return valid
}

func validManagedInitialState(state ManagedEntryState) bool {
	switch state {
	case ManagedEntryStateInvited,
		ManagedEntryStateAwaitingTeamAcceptance,
		ManagedEntryStateAwaitingOrganiserApproval,
		ManagedEntryStateEnrolled,
		ManagedEntryStateWaitlisted:
		return true
	default:
		return false
	}
}

func validManagedStateChange(from, to ManagedEntryState) bool {
	switch from {
	case "", ManagedEntryStateRejected, ManagedEntryStateWithdrawn:
		return validManagedInitialState(to)
	case ManagedEntryStateInvited:
		return to == ManagedEntryStateEnrolled || to == ManagedEntryStateWaitlisted ||
			to == ManagedEntryStateWithdrawn || to == ManagedEntryStateRejected
	case ManagedEntryStateAwaitingTeamAcceptance:
		return to == ManagedEntryStateAwaitingOrganiserApproval ||
			to == ManagedEntryStateEnrolled || to == ManagedEntryStateWaitlisted ||
			to == ManagedEntryStateRejected || to == ManagedEntryStateWithdrawn
	case ManagedEntryStateAwaitingOrganiserApproval:
		return to == ManagedEntryStateEnrolled || to == ManagedEntryStateWaitlisted ||
			to == ManagedEntryStateRejected || to == ManagedEntryStateWithdrawn
	case ManagedEntryStateWaitlisted:
		return to == ManagedEntryStateEnrolled || to == ManagedEntryStateWithdrawn
	default:
		return to == ManagedEntryStateWithdrawn
	}
}

func (c *Competition) validManagedPromotionOutcome(
	outcome ManagedEntryMutationOutcome,
) bool {
	if outcome.PromotedAttempt != nil {
		return outcome.PromotedEntry != nil &&
			outcome.PromotedAttempt.AcceptedEntry != nil &&
			entriesEqual(
				*outcome.PromotedEntry,
				*outcome.PromotedAttempt.AcceptedEntry,
			)
	}
	return outcome.PromotedEntry == nil ||
		c.findStoredEntry(func(entry Entry) bool { return entriesEqual(entry, *outcome.PromotedEntry) }) != nil
}

// validManagedAttemptAction checks what each action may do to an attempt. The
// shape of the receipt and of the attempt has been checked already.
func (c *Competition) validManagedAttemptAction(
	command recordedCommand,
	outcome ManagedEntryMutationOutcome,
) bool {
	attempt := outcome.Attempt
	last := attempt.History[len(attempt.History)-1]
	person := attempt.Kind == ParticipantKindPerson
	placed := last.ToState == ManagedEntryStateEnrolled || last.ToState == ManagedEntryStateWaitlisted
	placedOrAwaiting := placed || last.ToState == ManagedEntryStateAwaitingOrganiserApproval
	switch command.Action {
	case managedEntryActionInvite:
		return person && last.ToState == ManagedEntryStateInvited ||
			!person && last.ToState == ManagedEntryStateAwaitingTeamAcceptance
	case managedEntryActionRequest:
		if !person {
			return attempt.AcceptedEntry == nil && last.ToState == ManagedEntryStateAwaitingTeamAcceptance
		}
		return attempt.AcceptedEntry != nil && last.ActorRole == "self" && placedOrAwaiting
	case managedEntryActionAccept:
		if !person {
			return last.FromState == ManagedEntryStateAwaitingTeamAcceptance && placedOrAwaiting
		}
		return last.FromState == ManagedEntryStateInvited && last.ActorRole == "self" && placed
	case managedEntryActionApprove:
		return last.FromState == ManagedEntryStateAwaitingOrganiserApproval && placed
	case managedEntryActionReject:
		return attempt.Origin == ManagedEntryOriginRequest &&
			last.FromState == ManagedEntryStateAwaitingOrganiserApproval &&
			last.ToState == ManagedEntryStateRejected
	case managedEntryActionRevoke:
		return attempt.Origin == ManagedEntryOriginInvitation &&
			last.FromState != ManagedEntryStateAwaitingOrganiserApproval &&
			last.ToState == ManagedEntryStateRejected
	default:
		return last.ToState == ManagedEntryStateWithdrawn && c.validManagedWithdrawal(command, outcome, last)
	}
}

func (c *Competition) validManagedWithdrawal(
	command recordedCommand,
	outcome ManagedEntryMutationOutcome,
	last ManagedEntryTransition,
) bool {
	if last.FromState != ManagedEntryStateEnrolled && last.FromState != ManagedEntryStateWaitlisted {
		return outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	}
	var promotedEntryID EntryID
	if outcome.PromotedEntry != nil {
		promotedEntryID = outcome.PromotedEntry.ID
	}
	accepted := outcome.Attempt.AcceptedEntry
	withdrawal := withdrawalForCommand(c.Withdrawals, command.id)
	if withdrawal == nil || accepted == nil ||
		!withdrawal.WithdrawnAt.Equal(command.ProcessedAt) ||
		withdrawal.WasWaitlisted != (last.FromState == ManagedEntryStateWaitlisted) ||
		withdrawal.PromotedEntryID != promotedEntryID {
		return false
	}
	if withdrawal.PostLock {
		storedIndex := entryIndex(c.Entries, accepted.ID)
		return outcome.PromotedEntry == nil &&
			len(withdrawal.AwaitingAdjudicationContestIDs) > 0 &&
			storedIndex >= 0 &&
			entriesEqual(c.Entries[storedIndex], withdrawal.EntrySnapshot) &&
			entriesMatchAcceptedPostLockSnapshot(*accepted, withdrawal.EntrySnapshot)
	}
	if !entriesEqual(withdrawal.EntrySnapshot, *accepted) {
		return false
	}
	if outcome.PromotedAttempt == nil {
		return true
	}
	promoted := outcome.PromotedAttempt.History[len(outcome.PromotedAttempt.History)-1]
	return promoted.ActorUserID == last.ActorUserID &&
		promoted.ActorRole == last.ActorRole &&
		promoted.AuthorityEvidenceID == last.AuthorityEvidenceID
}

// validManagedAttemptCurrentBinding compares the current attempt with the
// stored entries. It also prevents a pending or rejected record from being
// grafted onto an unrelated historic competitor. Accepted entries are
// intentionally represented in both ledgers; every other overlap is invalid.
func (c *Competition) validManagedAttemptCurrentBinding(attempt ManagedEntryAttempt) bool {
	if c.findStoredEntry(func(entry Entry) bool {
		return (entry.ID == attempt.EntryID) != (entry.ParticipantID == attempt.ParticipantID)
	}) != nil {
		return false
	}
	enrolled := entryIndex(c.Entries, attempt.EntryID)
	waitlisted := entryIndex(c.Waitlist, attempt.EntryID)
	switch attempt.State {
	case ManagedEntryStateEnrolled:
		return enrolled >= 0 && waitlisted < 0 && entriesEqual(c.Entries[enrolled], *attempt.AcceptedEntry)
	case ManagedEntryStateWaitlisted:
		return enrolled < 0 && waitlisted >= 0 && entriesEqual(c.Waitlist[waitlisted], *attempt.AcceptedEntry)
	case ManagedEntryStateWithdrawn:
		if attempt.AcceptedEntry == nil {
			return enrolled < 0 && waitlisted < 0
		}
		withdrawal := withdrawalForCommand(c.Withdrawals, attempt.History[len(attempt.History)-1].CommandID)
		if withdrawal != nil && withdrawal.PostLock {
			return enrolled >= 0 && waitlisted < 0 &&
				entriesEqual(c.Entries[enrolled], withdrawal.EntrySnapshot) &&
				entriesMatchAcceptedPostLockSnapshot(*attempt.AcceptedEntry, withdrawal.EntrySnapshot)
		}
		return withdrawal != nil && enrolled < 0 && waitlisted < 0 &&
			entriesEqual(withdrawal.EntrySnapshot, *attempt.AcceptedEntry)
	default:
		return enrolled < 0 && waitlisted < 0 &&
			!slices.ContainsFunc(c.Withdrawals, func(withdrawal WithdrawalRecord) bool {
				return withdrawal.EntrySnapshot.ID == attempt.EntryID &&
					!managedAttemptContinuesAfterWithdrawal(attempt, withdrawal)
			})
	}
}

func managedAttemptContinuesAfterWithdrawal(
	attempt ManagedEntryAttempt,
	withdrawal WithdrawalRecord,
) bool {
	for index, transition := range attempt.History {
		if transition.CommandID == withdrawal.CommandID &&
			transition.ToState == ManagedEntryStateWithdrawn {
			return index < len(attempt.History)-1
		}
	}
	return false
}

// managedWaitlistPositions replays waitlist membership once for the complete
// immutable command ledger. It includes legacy, M4a and M4b actions so compact
// managed receipts can be checked without recursively rebuilding the ledger
// for every command. It reports false for a ledger that contradicts itself.
func (c *Competition) managedWaitlistPositions(commands []recordedCommand) (map[string]uint16, bool) {
	enrolled := c.enrolledEntries()
	var queue []EntryID
	positions := make(map[string]uint16)
	valid := true
	join := func(entryID EntryID) uint16 {
		valid = valid && !slices.Contains(queue, entryID) && len(queue) < math.MaxUint16
		queue = append(queue, entryID)
		return uint16(len(queue))
	}
	leave := func(entryID EntryID) {
		index := slices.Index(queue, entryID)
		valid = valid && index >= 0
		if valid {
			queue = slices.Delete(queue, index, index+1)
		}
	}
	for _, command := range commands {
		switch {
		case command.Action == "enroll":
			outcome, err := replayOutcome[EnrollOutcome](&command.ProcessedCommand)
			entry, known := enrolled[command.PayloadHash]
			valid = valid && err == nil && known
			if outcome.Waitlisted {
				join(entry.ID)
			}
		case command.Action == entryActionRequestIndividual:
			outcome, _ := replayOutcome[IndividualEntryMutationOutcome](&command.ProcessedCommand)
			if outcome.Entry.State == EntryLifecycleWaitlisted {
				join(outcome.Entry.EntryID)
			}
		case command.Action == entryActionWithdrawIndividual, command.Action == "withdraw":
			withdrawal := withdrawalForCommand(c.Withdrawals, command.id)
			if withdrawal == nil {
				return nil, false
			}
			if withdrawal.WasWaitlisted {
				leave(withdrawal.EntrySnapshot.ID)
			} else if withdrawal.PromotedEntryID != "" {
				leave(withdrawal.PromotedEntryID)
			}
		case isManagedEntryAction(command.Action):
			receipt, _ := replayOutcome[managedEntryMutationReceipt](&command.ProcessedCommand)
			switch {
			case receipt.Attempt.State == ManagedEntryStateWaitlisted:
				positions[command.id] = join(receipt.Attempt.EntryID)
			case receipt.Attempt.Transition.FromState == ManagedEntryStateWaitlisted:
				leave(receipt.Attempt.EntryID)
			case receipt.PromotedEntry != nil:
				leave(receipt.PromotedEntry.ID)
			}
		}
	}
	return positions, valid
}

func isManagedEntryAction(action string) bool {
	switch action {
	case managedEntryActionInvite, managedEntryActionRequest,
		managedEntryActionAccept, managedEntryActionApprove,
		managedEntryActionReject, managedEntryActionRevoke,
		managedEntryActionWithdraw:
		return true
	default:
		return false
	}
}
