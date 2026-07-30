package matchups

import (
	"encoding/json"
	"slices"
	"sort"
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
	maxManagedReceiptBudgetBytes      = 12 * 1024 * 1024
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
// intentionally hashes the complete post state rather than a lossy command
// subset; validation can therefore reject evidence, invitation, roster and
// history grafts even after later transitions have changed the live attempt.
type managedEntryMutationPayload struct {
	ExpectedAggregateVersion int64                       `json:"expectedAggregateVersion"`
	Receipt                  managedEntryMutationReceipt `json:"receipt"`
}

func (c *Competition) inviteManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionInvite,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if command.Origin != ManagedEntryOriginInvitation ||
		command.InvitationCommandID != "" {
		return ManagedEntryMutationOutcome{}, ErrInvalidCommand
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionInvite,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionInvite,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, history, err := c.beginManagedAttempt(command)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	state := ManagedEntryStateInvited
	if command.Kind == ParticipantKindTeam {
		state = ManagedEntryStateAwaitingTeamAcceptance
	}
	attempt := ManagedEntryAttempt{
		EntryID:             command.EntryID,
		ParticipantID:       command.ParticipantID,
		Kind:                command.Kind,
		Origin:              ManagedEntryOriginInvitation,
		InvitationCommandID: command.CommandID,
		SelectedMembers:     cloneRosterMembers(command.SelectedMembers),
		State:               state,
		History: appendManagedEntryTransition(history, ManagedEntryTransition{
			CommandID:           command.CommandID,
			ActorUserID:         command.ActorUserID,
			ActorRole:           command.ActorRole,
			AuthorityEvidenceID: command.AuthorityEvidenceID,
			AuthorityReservation: cloneEnrollmentAuthorityReservation(
				command.AuthorityReservation,
			),
			FromState:  managedPreviousState(previous),
			ToState:    state,
			OccurredAt: now.UTC(),
		}),
	}
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionInvite,
		attempt,
		nil,
		nil,
	)
}

func (c *Competition) requestManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionRequest,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if command.Origin != ManagedEntryOriginRequest ||
		command.InvitationCommandID != "" {
		return ManagedEntryMutationOutcome{}, ErrInvalidCommand
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionRequest,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionRequest,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	if c.EnrollmentPolicy == EnrollmentPolicyInviteOnly {
		return ManagedEntryMutationOutcome{}, ErrEnrollmentInvitationRequired
	}
	previous, history, err := c.beginManagedAttempt(command)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	attempt := ManagedEntryAttempt{
		EntryID:         command.EntryID,
		ParticipantID:   command.ParticipantID,
		Kind:            command.Kind,
		Origin:          ManagedEntryOriginRequest,
		SelectedMembers: cloneRosterMembers(command.SelectedMembers),
	}
	state := ManagedEntryStateAwaitingTeamAcceptance
	if command.Kind == ParticipantKindIndividual {
		if command.ActorRole != "self" || command.AcceptedAt.IsZero() ||
			!command.AcceptedAt.Equal(now) ||
			len(command.AcceptedRoster) != 0 {
			return ManagedEntryMutationOutcome{}, ErrInvalidCommand
		}
		entry := Entry{
			ID:            command.EntryID,
			ParticipantID: command.ParticipantID,
			Kind:          ParticipantKindIndividual,
			Acceptance: EntryAcceptance{
				ActorUserID: command.ActorUserID,
				ActorRole:   command.ActorRole,
				EvidenceID:  command.AuthorityEvidenceID,
				AcceptedAt:  command.AcceptedAt.UTC(),
			},
		}
		if err := c.validateManagedAcceptedEntry(attempt, entry); err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
		attempt.AcceptedEntry = &entry
		if c.EnrollmentPolicy == EnrollmentPolicyOpen {
			state, err = c.managedPlacementState(entry)
			if err != nil {
				return ManagedEntryMutationOutcome{}, err
			}
		} else {
			state = ManagedEntryStateAwaitingOrganiserApproval
		}
	}
	attempt.State = state
	attempt.History = appendManagedEntryTransition(history, ManagedEntryTransition{
		CommandID:           command.CommandID,
		ActorUserID:         command.ActorUserID,
		ActorRole:           command.ActorRole,
		AuthorityEvidenceID: command.AuthorityEvidenceID,
		AuthorityReservation: cloneEnrollmentAuthorityReservation(
			command.AuthorityReservation,
		),
		FromState:  managedPreviousState(previous),
		ToState:    state,
		OccurredAt: now.UTC(),
	})
	if state == ManagedEntryStateEnrolled || state == ManagedEntryStateWaitlisted {
		if err := c.addManagedAcceptedEntry(*attempt.AcceptedEntry, state); err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
	}
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionRequest,
		attempt,
		nil,
		nil,
	)
}

func (c *Competition) acceptManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionAccept,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionAccept,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionAccept,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if index < 0 || !managedCommandMatchesAttempt(command, previous) {
		return ManagedEntryMutationOutcome{}, ErrEntryNotFound
	}
	if len(previous.History) == 0 ||
		command.AcceptedAt.Before(
			previous.History[len(previous.History)-1].OccurredAt,
		) ||
		command.AcceptedAt.After(now) {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	if command.Kind == ParticipantKindIndividual {
		if previous.Origin != ManagedEntryOriginInvitation ||
			previous.State != ManagedEntryStateInvited ||
			command.ActorRole != "self" || len(command.AcceptedRoster) != 0 ||
			command.AcceptedAt.IsZero() {
			return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
		}
	} else if previous.State != ManagedEntryStateAwaitingTeamAcceptance ||
		command.AcceptedAt.IsZero() || command.ActorRole == "" {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	next := cloneManagedEntryAttempt(previous)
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
	if err := c.validateManagedAcceptedEntry(next, entry); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	next.AcceptedEntry = &entry
	var state ManagedEntryState
	if command.Kind == ParticipantKindTeam &&
		c.EnrollmentPolicy == EnrollmentPolicyApprovalRequired {
		state = ManagedEntryStateAwaitingOrganiserApproval
	} else {
		var err error
		state, err = c.managedPlacementState(entry)
		if err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
	}
	next.State = state
	next.History = appendManagedEntryTransition(next.History, ManagedEntryTransition{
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
	if state == ManagedEntryStateEnrolled || state == ManagedEntryStateWaitlisted {
		if err := c.addManagedAcceptedEntry(entry, state); err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
	}
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionAccept,
		next,
		nil,
		nil,
	)
}

func (c *Competition) approveManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionApprove,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionApprove,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionApprove,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if index < 0 || !managedCommandMatchesAttempt(command, previous) ||
		previous.State != ManagedEntryStateAwaitingOrganiserApproval ||
		previous.AcceptedEntry == nil {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	if len(command.AcceptedRoster) != 0 || !command.AcceptedAt.IsZero() {
		return ManagedEntryMutationOutcome{}, ErrInvalidCommand
	}
	next := cloneManagedEntryAttempt(previous)
	state, err := c.managedPlacementState(*next.AcceptedEntry)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	next.State = state
	next.History = appendManagedEntryTransition(next.History, ManagedEntryTransition{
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
	if err := c.addManagedAcceptedEntry(*next.AcceptedEntry, state); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionApprove,
		next,
		nil,
		nil,
	)
}

func (c *Competition) rejectManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionReject,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionReject,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionReject,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if index < 0 || !managedCommandMatchesAttempt(command, previous) ||
		previous.Origin != ManagedEntryOriginRequest ||
		previous.State != ManagedEntryStateAwaitingOrganiserApproval ||
		len(command.AcceptedRoster) != 0 || !command.AcceptedAt.IsZero() {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	next := c.transitionManagedAttempt(
		previous,
		command,
		ManagedEntryStateRejected,
		now,
	)
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionReject,
		next,
		nil,
		nil,
	)
}

func (c *Competition) revokeManagedInvitation(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionRevoke,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionRevoke,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionRevoke,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if index < 0 || !managedCommandMatchesAttempt(command, previous) ||
		previous.Origin != ManagedEntryOriginInvitation ||
		(previous.State != ManagedEntryStateInvited &&
			previous.State != ManagedEntryStateAwaitingTeamAcceptance) ||
		len(command.AcceptedRoster) != 0 || !command.AcceptedAt.IsZero() {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	next := c.transitionManagedAttempt(
		previous,
		command,
		ManagedEntryStateRejected,
		now,
	)
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionRevoke,
		next,
		nil,
		nil,
	)
}

func (c *Competition) withdrawManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(
		command,
		managedEntryActionWithdraw,
		now,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionWithdraw,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(
		command,
		managedEntryActionWithdraw,
	); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if index < 0 || !managedCommandMatchesAttempt(command, previous) ||
		!managedStateCanWithdraw(previous.State) ||
		len(command.AcceptedRoster) != 0 || !command.AcceptedAt.IsZero() {
		return ManagedEntryMutationOutcome{}, ErrEntryTransitionNotAllowed
	}
	var promotedAttempt *ManagedEntryAttempt
	var promotedEntry *Entry
	var withdrawal *WithdrawalRecord
	if previous.State == ManagedEntryStateEnrolled ||
		previous.State == ManagedEntryStateWaitlisted {
		if previous.AcceptedEntry == nil {
			return ManagedEntryMutationOutcome{}, ErrInvalidCompetition
		}
		entry := cloneEntry(*previous.AcceptedEntry)
		var err error
		promotedAttempt, promotedEntry, withdrawal, err = c.removeManagedAcceptedEntry(
			command,
			entry,
			previous.State,
			now,
		)
		if err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
	} else if previous.AcceptedEntry != nil {
		withdrawal = &WithdrawalRecord{
			CommandID:     command.CommandID,
			EntrySnapshot: cloneEntry(*previous.AcceptedEntry),
			WithdrawnAt:   now.UTC(),
		}
	}
	next := c.transitionManagedAttempt(
		previous,
		command,
		ManagedEntryStateWithdrawn,
		now,
	)
	if withdrawal != nil {
		c.Withdrawals = append(c.Withdrawals, *withdrawal)
	}
	return c.commitManagedEntryMutation(
		command,
		managedEntryActionWithdraw,
		next,
		promotedAttempt,
		promotedEntry,
	)
}

func (c *Competition) validateManagedCommand(
	command managedEntryCommand,
	action string,
	now time.Time,
) error {
	if c == nil ||
		!validManagedOpaqueString(command.CommandID, true) ||
		!validManagedOpaqueString(string(command.EntryID), true) ||
		!validManagedOpaqueString(string(command.ParticipantID), true) ||
		!validManagedOpaqueString(command.ActorUserID, true) ||
		!validManagedActorRole(command.ActorRole) ||
		!validManagedOpaqueString(command.AuthorityEvidenceID, true) ||
		!validManagedOpaqueString(command.InvitationCommandID, false) ||
		command.ExpectedAggregateVersion < 0 || now.IsZero() ||
		now.Before(c.CreatedAt) ||
		(command.Kind != ParticipantKindIndividual && command.Kind != ParticipantKindTeam) ||
		command.Kind != c.ParticipantKind ||
		len(command.SelectedMembers) > maxManagedSelectedMembers ||
		(command.Kind == ParticipantKindTeam &&
			len(command.SelectedMembers) > c.RosterPolicy.MaxTeamMembers) ||
		!validCanonicalRosterMembers(command.SelectedMembers) {
		return ErrInvalidCommand
	}
	if !c.validManagedAuthorityReservation(
		command,
		action,
		now,
	) {
		return ErrInvalidCommand
	}
	if command.Kind == ParticipantKindIndividual && len(command.SelectedMembers) != 0 {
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
	expectedDecision, expectedScope, ok := managedAuthorityDecisionAndScope(
		action,
		command.Kind,
		command.ParticipantID,
		c.OwnerSpaceID,
	)
	return ok &&
		validEnrollmentAuthorityReservation(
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

func managedAuthorityDecisionAndScope(
	action string,
	kind ParticipantKind,
	participantID ParticipantID,
	ownerSpaceID SpaceID,
) (EnrollmentAuthorityDecision, string, bool) {
	switch action {
	case managedEntryActionInvite,
		managedEntryActionApprove,
		managedEntryActionReject,
		managedEntryActionRevoke:
		return EnrollmentAuthorityOrganiser, string(ownerSpaceID), ownerSpaceID != ""
	case managedEntryActionRequest:
		if kind == ParticipantKindIndividual {
			return EnrollmentAuthorityIndividualSelf, string(participantID), participantID != ""
		}
		return EnrollmentAuthorityTeamProposal, string(participantID), participantID != ""
	case managedEntryActionAccept:
		if kind == ParticipantKindIndividual {
			return EnrollmentAuthorityIndividualSelf, string(participantID), participantID != ""
		}
		return EnrollmentAuthorityTeamAcceptance, string(participantID), participantID != ""
	case managedEntryActionWithdraw:
		if kind == ParticipantKindIndividual {
			return EnrollmentAuthorityIndividualSelf, string(participantID), participantID != ""
		}
		return EnrollmentAuthorityTeamManager, string(participantID), participantID != ""
	default:
		return "", "", false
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

func (c *Competition) checkManagedMutationPreconditions(
	command managedEntryCommand,
	action string,
) error {
	if command.ExpectedAggregateVersion != c.Version {
		return &CompetitionStaleVersionError{CurrentAggregateVersion: c.Version}
	}
	attempt, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return err
	}
	if index >= 0 {
		limit := maxManagedActiveTransitions
		if action == managedEntryActionWithdraw {
			// Two bounded escape slots remain after ordinary lifecycle work:
			// one for automatic promotion and one for final withdrawal.
			limit = maxManagedTransitionsPerAttempt
		}
		if len(attempt.History) >= limit {
			return ErrCompetitionFull
		}
	}
	return c.checkNoPendingCommand(command.CommandID)
}

func (c *Competition) beginManagedAttempt(
	command managedEntryCommand,
) (*ManagedEntryAttempt, []ManagedEntryTransition, error) {
	if existingID, exists := c.entryIDForParticipant(command.ParticipantID); exists &&
		existingID != command.EntryID {
		return nil, nil, ErrDuplicateParticipant
	}
	previous, index, err := c.managedAttemptByEntryID(command.EntryID)
	if err != nil {
		return nil, nil, err
	}
	if index >= 0 {
		if previous.ParticipantID != command.ParticipantID ||
			previous.Kind != command.Kind ||
			(previous.State != ManagedEntryStateRejected &&
				previous.State != ManagedEntryStateWithdrawn) {
			return nil, nil, ErrDuplicateParticipant
		}
		return &previous, cloneManagedEntryTransitions(previous.History), nil
	}
	if _, exists := c.entryIDForParticipant(command.ParticipantID); exists {
		// A pre-M4b accepted/withdrawn participant has no managed ledger to
		// bind this new history. Fail closed instead of fabricating it.
		return nil, nil, ErrDuplicateParticipant
	}
	attempts, err := c.managedEntryAttemptsSnapshot()
	if err != nil {
		return nil, nil, err
	}
	for _, attempt := range attempts {
		if attempt.ParticipantID == command.ParticipantID || attempt.EntryID == command.EntryID {
			return nil, nil, ErrDuplicateParticipant
		}
	}
	if len(attempts) >= maxManagedEntryAttempts {
		return nil, nil, ErrCompetitionFull
	}
	return nil, nil, nil
}

func managedPreviousState(previous *ManagedEntryAttempt) ManagedEntryState {
	if previous == nil {
		return ""
	}
	return previous.State
}

func (c *Competition) transitionManagedAttempt(
	previous ManagedEntryAttempt,
	command managedEntryCommand,
	state ManagedEntryState,
	now time.Time,
) ManagedEntryAttempt {
	next := cloneManagedEntryAttempt(previous)
	next.State = state
	next.History = appendManagedEntryTransition(next.History, ManagedEntryTransition{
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

func (c *Competition) managedPlacementState(entry Entry) (ManagedEntryState, error) {
	if err := c.validateEntry(entry); err != nil {
		return "", err
	}
	required, err := c.Format.RequiredEntries()
	if err != nil {
		return "", err
	}
	if len(c.Entries) >= required {
		if len(c.Waitlist) >= int(^uint16(0)) {
			return "", ErrCompetitionFull
		}
		return ManagedEntryStateWaitlisted, nil
	}
	return ManagedEntryStateEnrolled, nil
}

func (c *Competition) addManagedAcceptedEntry(entry Entry, state ManagedEntryState) error {
	if err := c.validateEntry(entry); err != nil {
		return err
	}
	switch state {
	case ManagedEntryStateEnrolled:
		c.Entries = append(c.Entries, cloneEntry(entry))
	case ManagedEntryStateWaitlisted:
		c.Waitlist = append(c.Waitlist, cloneEntry(entry))
	default:
		return ErrInvalidCompetition
	}
	return nil
}

func (c *Competition) removeManagedAcceptedEntry(
	command managedEntryCommand,
	entry Entry,
	state ManagedEntryState,
	now time.Time,
) (*ManagedEntryAttempt, *Entry, *WithdrawalRecord, error) {
	withdrawal := &WithdrawalRecord{
		CommandID:     command.CommandID,
		EntrySnapshot: entry,
		WithdrawnAt:   now.UTC(),
	}
	if state == ManagedEntryStateWaitlisted {
		index := entryIndex(c.Waitlist, entry.ID)
		if index < 0 {
			return nil, nil, nil, ErrInvalidCompetition
		}
		withdrawal.WasWaitlisted = true
		c.Waitlist = append(c.Waitlist[:index], c.Waitlist[index+1:]...)
		return nil, nil, withdrawal, nil
	}
	index := entryIndex(c.Entries, entry.ID)
	if index < 0 {
		return nil, nil, nil, ErrInvalidCompetition
	}
	c.Entries = append(c.Entries[:index], c.Entries[index+1:]...)
	if len(c.Waitlist) == 0 {
		return nil, nil, withdrawal, nil
	}
	promoted := cloneEntry(c.Waitlist[0])
	c.Waitlist = c.Waitlist[1:]
	c.Entries = append(c.Entries, promoted)
	withdrawal.PromotedEntryID = promoted.ID
	promotedEntry := cloneEntry(promoted)
	promotedAttempt, index, err := c.managedAttemptByEntryID(promoted.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if index < 0 {
		return nil, &promotedEntry, withdrawal, nil
	}
	if promotedAttempt.State != ManagedEntryStateWaitlisted ||
		promotedAttempt.AcceptedEntry == nil ||
		!entriesEqual(*promotedAttempt.AcceptedEntry, promoted) {
		return nil, nil, nil, ErrInvalidCompetition
	}
	if len(promotedAttempt.History) >=
		maxManagedTransitionsPerAttempt-1 {
		return nil, nil, nil, ErrCompetitionFull
	}
	next := c.transitionManagedAttempt(
		promotedAttempt,
		command,
		ManagedEntryStateEnrolled,
		now,
	)
	return &next, &promotedEntry, withdrawal, nil
}

func (c *Competition) validateManagedAcceptedEntry(
	attempt ManagedEntryAttempt,
	entry Entry,
) error {
	if entry.ID != attempt.EntryID || entry.ParticipantID != attempt.ParticipantID ||
		entry.Kind != attempt.Kind ||
		len(entry.Roster) > maxManagedSelectedMembers ||
		!validCanonicalRosterMembers(entry.Roster) {
		return ErrInvalidEntry
	}
	if entry.Kind == ParticipantKindIndividual {
		if len(entry.Roster) != 0 {
			return ErrInvalidEntry
		}
	} else if !rosterContainsAll(entry.Roster, attempt.SelectedMembers) {
		return ErrInvalidEntry
	}
	return c.validateEntry(entry)
}

// ManagedEntryAttemptsSnapshot reconstructs the M4b attempt projection from
// immutable command receipts. Keeping the ledger in the existing
// ProcessedCommands field preserves the released Competition struct shape and
// avoids a second mutable copy that can drift from its receipts.
func (c *Competition) ManagedEntryAttemptsSnapshot() (
	[]ManagedEntryAttempt,
	error,
) {
	if c == nil {
		return nil, ErrInvalidCompetition
	}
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
	attempts, _, err := c.reconstructManagedEntryAttempts("")
	return attempts, err
}

func (c *Competition) managedEntryMutationOutcomeForCommand(
	commandID string,
) (ManagedEntryMutationOutcome, error) {
	_, outcome, err := c.reconstructManagedEntryAttempts(commandID)
	if err != nil || outcome == nil {
		if err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
		return ManagedEntryMutationOutcome{}, ErrInvalidCompetition
	}
	return cloneManagedEntryMutationOutcome(*outcome), nil
}

func (c *Competition) reconstructManagedEntryAttempts(
	targetCommandID string,
) ([]ManagedEntryAttempt, *ManagedEntryMutationOutcome, error) {
	if c == nil {
		return nil, nil, ErrInvalidCompetition
	}
	type receipt struct {
		commandID string
		processed ProcessedCommand
	}
	receipts := make([]receipt, 0, len(c.ProcessedCommands))
	for commandID, processed := range c.ProcessedCommands {
		if isManagedEntryAction(processed.Action) ||
			processed.Action == entryActionWithdrawIndividual ||
			processed.Action == "withdraw" {
			receipts = append(receipts, receipt{
				commandID: commandID,
				processed: processed,
			})
		}
	}
	sort.Slice(receipts, func(left, right int) bool {
		if receipts[left].processed.AggregateVersion !=
			receipts[right].processed.AggregateVersion {
			return receipts[left].processed.AggregateVersion <
				receipts[right].processed.AggregateVersion
		}
		return receipts[left].commandID < receipts[right].commandID
	})
	attempts := make(map[EntryID]ManagedEntryAttempt)
	order := make([]EntryID, 0)
	store := func(attempt ManagedEntryAttempt, isReset bool) error {
		if attempt.EntryID == "" || attempt.ParticipantID == "" {
			return ErrInvalidCompetition
		}
		if _, exists := attempts[attempt.EntryID]; !exists {
			if !isReset {
				return ErrInvalidCompetition
			}
			if len(order) >= maxManagedEntryAttempts {
				return ErrInvalidCompetition
			}
			order = append(order, attempt.EntryID)
		}
		attempts[attempt.EntryID] = cloneManagedEntryAttempt(attempt)
		return nil
	}
	var target *ManagedEntryMutationOutcome
	managedReceiptCount := 0
	managedReceiptBytes := 0
	var previousReceiptVersion int64
	for _, receipt := range receipts {
		processed := receipt.processed
		if processed.AggregateVersion <= previousReceiptVersion {
			return nil, nil, ErrInvalidCompetition
		}
		previousReceiptVersion = processed.AggregateVersion
		if isManagedEntryAction(processed.Action) {
			managedReceiptCount++
			managedReceiptBytes += len(processed.Outcome)
			if managedReceiptCount > maxManagedMutationReceipts ||
				managedReceiptBytes > maxManagedReceiptBudgetBytes ||
				len(processed.Outcome) == 0 ||
				len(processed.Outcome) > maxManagedDeltaJSONBytes {
				return nil, nil, ErrInvalidCompetition
			}
			var compact managedEntryMutationReceipt
			if json.Unmarshal(processed.Outcome, &compact) != nil ||
				compact.Schema != managedEntryReceiptSchema ||
				compact.Replayed ||
				compact.AggregateVersion != processed.AggregateVersion ||
				compact.ContentRevision != processed.AggregateVersion ||
				!validManagedMutationReceiptShape(
					receipt.commandID,
					processed.Action,
					compact,
				) {
				return nil, nil, ErrInvalidCompetition
			}
			attemptReceipt := compact.Attempt
			previous, exists := attempts[attemptReceipt.EntryID]
			var attempt ManagedEntryAttempt
			isReset := attemptReceipt.Reset != nil
			if isReset {
				if exists &&
					previous.State != ManagedEntryStateRejected &&
					previous.State != ManagedEntryStateWithdrawn {
					return nil, nil, ErrInvalidCompetition
				}
				history := []ManagedEntryTransition(nil)
				if exists {
					history = cloneManagedEntryTransitions(previous.History)
				}
				reset := attemptReceipt.Reset
				attempt = ManagedEntryAttempt{
					EntryID:             attemptReceipt.EntryID,
					ParticipantID:       attemptReceipt.ParticipantID,
					Kind:                attemptReceipt.Kind,
					Origin:              reset.Origin,
					InvitationCommandID: reset.InvitationCommandID,
					SelectedMembers: cloneRosterMembers(
						reset.SelectedMembers,
					),
					AcceptedEntry: cloneOptionalEntry(reset.AcceptedEntry),
					History:       history,
				}
			} else {
				if !exists ||
					previous.ParticipantID != attemptReceipt.ParticipantID ||
					previous.Kind != attemptReceipt.Kind {
					return nil, nil, ErrInvalidCompetition
				}
				attempt = cloneManagedEntryAttempt(previous)
				if attemptReceipt.AcceptedEntry != nil {
					if attempt.AcceptedEntry != nil {
						return nil, nil, ErrInvalidCompetition
					}
					attempt.AcceptedEntry = cloneOptionalEntry(
						attemptReceipt.AcceptedEntry,
					)
				}
			}
			expectedFrom := ManagedEntryState("")
			if len(attempt.History) > 0 {
				expectedFrom = attempt.History[len(attempt.History)-1].
					ToState
			}
			transition := attemptReceipt.Transition
			if transition.CommandID != receipt.commandID ||
				transition.FromState != expectedFrom ||
				transition.ToState != attemptReceipt.State ||
				!transition.OccurredAt.Equal(processed.ProcessedAt) {
				return nil, nil, ErrInvalidCompetition
			}
			limit := maxManagedActiveTransitions
			if processed.Action == managedEntryActionWithdraw {
				limit = maxManagedTransitionsPerAttempt
			}
			if len(attempt.History) >= limit {
				return nil, nil, ErrInvalidCompetition
			}
			attempt.State = attemptReceipt.State
			attempt.History = appendManagedEntryTransition(
				attempt.History,
				transition,
			)
			if err := store(attempt, isReset); err != nil {
				return nil, nil, err
			}
			outcome := ManagedEntryMutationOutcome{
				Attempt:          cloneManagedEntryAttempt(attempt),
				WaitlistPosition: compact.WaitlistPosition,
				PromotedEntry:    cloneOptionalEntry(compact.PromotedEntry),
				AggregateVersion: compact.AggregateVersion,
				ContentRevision:  compact.ContentRevision,
			}
			if compact.PromotedAttempt != nil {
				promotion := compact.PromotedAttempt
				promoted, promotedExists := attempts[promotion.EntryID]
				if !promotedExists ||
					promoted.State != ManagedEntryStateWaitlisted ||
					len(promoted.History) >=
						maxManagedTransitionsPerAttempt-1 ||
					promotion.Transition.CommandID != receipt.commandID ||
					promotion.Transition.FromState !=
						ManagedEntryStateWaitlisted ||
					promotion.Transition.ToState !=
						ManagedEntryStateEnrolled ||
					!promotion.Transition.OccurredAt.Equal(
						processed.ProcessedAt,
					) {
					return nil, nil, ErrInvalidCompetition
				}
				promoted.State = ManagedEntryStateEnrolled
				promoted.History = appendManagedEntryTransition(
					promoted.History,
					promotion.Transition,
				)
				if err := store(promoted, false); err != nil {
					return nil, nil, err
				}
				outcome.PromotedAttempt =
					cloneOptionalManagedEntryAttempt(&promoted)
			}
			if receipt.commandID == targetCommandID {
				cloned := cloneManagedEntryMutationOutcome(outcome)
				target = &cloned
			}
			continue
		}
		promotedEntryID, transition, found, err :=
			managedPromotionFromLegacyReceipt(
				c,
				receipt.commandID,
				processed,
			)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			continue
		}
		attempt, exists := attempts[promotedEntryID]
		if !exists {
			continue
		}
		if attempt.State != ManagedEntryStateWaitlisted ||
			transition.FromState != ManagedEntryStateWaitlisted ||
			transition.ToState != ManagedEntryStateEnrolled {
			return nil, nil, ErrInvalidCompetition
		}
		attempt.State = ManagedEntryStateEnrolled
		attempt.History = appendManagedEntryTransition(
			attempt.History,
			transition,
		)
		attempts[promotedEntryID] = attempt
	}
	result := make([]ManagedEntryAttempt, len(order))
	for index, entryID := range order {
		result[index] = cloneManagedEntryAttempt(attempts[entryID])
	}
	return result, target, nil
}

func validManagedMutationReceiptShape(
	commandID, action string,
	receipt managedEntryMutationReceipt,
) bool {
	attempt := receipt.Attempt
	if !validManagedOpaqueString(commandID, true) ||
		!validManagedOpaqueString(string(attempt.EntryID), true) ||
		!validManagedOpaqueString(string(attempt.ParticipantID), true) ||
		(attempt.Kind != ParticipantKindIndividual &&
			attempt.Kind != ParticipantKindTeam) ||
		!validManagedEntryState(attempt.State) ||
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
	case managedEntryActionApprove, managedEntryActionReject,
		managedEntryActionRevoke:
		return attempt.Reset == nil && attempt.AcceptedEntry == nil &&
			receipt.PromotedAttempt == nil &&
			receipt.PromotedEntry == nil
	case managedEntryActionWithdraw:
		return attempt.Reset == nil && attempt.AcceptedEntry == nil
	default:
		return false
	}
}

func managedPromotionFromLegacyReceipt(
	c *Competition,
	commandID string,
	processed ProcessedCommand,
) (EntryID, ManagedEntryTransition, bool, error) {
	transition := ManagedEntryTransition{
		CommandID:  commandID,
		FromState:  ManagedEntryStateWaitlisted,
		ToState:    ManagedEntryStateEnrolled,
		OccurredAt: processed.ProcessedAt,
	}
	switch processed.Action {
	case entryActionWithdrawIndividual:
		var outcome IndividualEntryMutationOutcome
		if c == nil ||
			json.Unmarshal(processed.Outcome, &outcome) != nil ||
			outcome.Replayed ||
			outcome.AggregateVersion != processed.AggregateVersion ||
			outcome.ContentRevision != processed.AggregateVersion ||
			outcome.Entry.State != EntryLifecycleWithdrawn ||
			len(outcome.Entry.History) < 2 {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		lastWithdrawn :=
			outcome.Entry.History[len(outcome.Entry.History)-1]
		withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
		payloadHash, hashErr := commandPayloadHash(
			processed.Action,
			individualEntryCommandPayload{
				ExpectedAggregateVersion: processed.PreviousAggregateVersion,
				EntryID:                  outcome.Entry.EntryID,
				ParticipantID:            outcome.Entry.ParticipantID,
				ActorUserID:              lastWithdrawn.ActorUserID,
				AuthorityEvidenceID: lastWithdrawn.
					AuthorityEvidenceID,
			},
		)
		if hashErr != nil ||
			processed.PayloadHash != payloadHash ||
			lastWithdrawn.CommandID != commandID ||
			!lastWithdrawn.OccurredAt.Equal(processed.ProcessedAt) ||
			(lastWithdrawn.FromState != EntryLifecycleEnrolled &&
				lastWithdrawn.FromState != EntryLifecycleWaitlisted) ||
			withdrawal == nil ||
			withdrawal.EntrySnapshot.ID != outcome.Entry.EntryID ||
			withdrawal.EntrySnapshot.ParticipantID !=
				outcome.Entry.ParticipantID ||
			withdrawal.WasWaitlisted !=
				(lastWithdrawn.FromState == EntryLifecycleWaitlisted) ||
			!withdrawal.WithdrawnAt.Equal(processed.ProcessedAt) {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		if outcome.Promoted == nil {
			if withdrawal.PromotedEntryID != "" {
				return "", ManagedEntryTransition{}, false,
					ErrInvalidCompetition
			}
			return "", ManagedEntryTransition{}, false, nil
		}
		if len(outcome.Promoted.History) == 0 ||
			withdrawal.PromotedEntryID != outcome.Promoted.EntryID {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		last := outcome.Promoted.History[len(outcome.Promoted.History)-1]
		if last.CommandID != commandID ||
			last.FromState != EntryLifecycleWaitlisted ||
			last.ToState != EntryLifecycleEnrolled ||
			last.ActorUserID != lastWithdrawn.ActorUserID ||
			last.AuthorityEvidenceID !=
				lastWithdrawn.AuthorityEvidenceID ||
			!last.OccurredAt.Equal(processed.ProcessedAt) {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		transition.ActorUserID = last.ActorUserID
		transition.ActorRole = "self"
		transition.AuthorityEvidenceID = last.AuthorityEvidenceID
		return outcome.Promoted.EntryID, transition, true, nil
	case "withdraw":
		var outcome WithdrawalOutcome
		if c == nil ||
			json.Unmarshal(processed.Outcome, &outcome) != nil ||
			outcome.Replayed {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
		if withdrawal == nil {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		hash, err := commandPayloadHash(
			processed.Action,
			withdrawal.EntrySnapshot.ID,
		)
		if err != nil || processed.PayloadHash != hash ||
			!withdrawal.WithdrawnAt.Equal(processed.ProcessedAt) ||
			withdrawal.WasWaitlisted != outcome.WasWaitlisted ||
			withdrawal.PostLock != outcome.PostLock ||
			withdrawal.PromotedEntryID != outcome.PromotedEntryID ||
			!slices.Equal(
				withdrawal.AwaitingAdjudicationContestIDs,
				outcome.AwaitingAdjudicationContestIDs,
			) {
			return "", ManagedEntryTransition{}, false,
				ErrInvalidCompetition
		}
		if outcome.PromotedEntryID == "" {
			return "", ManagedEntryTransition{}, false, nil
		}
		transition.ActorUserID = "matchups-system"
		transition.ActorRole = "waitlist-promotion"
		transition.AuthorityEvidenceID = "legacy-withdrawal:" + commandID
		return outcome.PromotedEntryID, transition, true, nil
	default:
		return "", ManagedEntryTransition{}, false, nil
	}
}

func (c *Competition) managedAttemptByEntryID(
	entryID EntryID,
) (ManagedEntryAttempt, int, error) {
	attempts, err := c.managedEntryAttemptsSnapshot()
	if err != nil {
		return ManagedEntryAttempt{}, -1, err
	}
	for index := range attempts {
		if attempts[index].EntryID == entryID {
			return cloneManagedEntryAttempt(attempts[index]), index, nil
		}
	}
	return ManagedEntryAttempt{}, -1, nil
}

func (c *Competition) managedAttemptForCommand(
	entryID EntryID,
	commandID, action string,
) (ManagedEntryAttempt, int, error) {
	processed, exists := c.ProcessedCommands[commandID]
	if !exists {
		return c.managedAttemptByEntryID(entryID)
	}
	if processed.Action != action {
		return ManagedEntryAttempt{}, -1, ErrCommandConflict
	}
	outcome, err := c.managedEntryMutationOutcomeForCommand(commandID)
	if err != nil ||
		outcome.Attempt.EntryID != entryID {
		return ManagedEntryAttempt{}, -1, ErrCommandConflict
	}
	return cloneManagedEntryAttempt(outcome.Attempt), 0, nil
}

func (c *Competition) replayManagedEntryMutation(
	command managedEntryCommand,
	action string,
) (ManagedEntryMutationOutcome, bool, error) {
	processed, exists := c.ProcessedCommands[command.CommandID]
	if !exists {
		return ManagedEntryMutationOutcome{}, false, nil
	}
	if processed.Action != action {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome, err := c.managedEntryMutationOutcomeForCommand(command.CommandID)
	if err != nil || !managedCommandMatchesOutcome(command, action, outcome) {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	var receipt managedEntryMutationReceipt
	if json.Unmarshal(processed.Outcome, &receipt) != nil {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	payload := managedMutationPayloadForReceipt(
		command.ExpectedAggregateVersion,
		receipt,
	)
	hash, err := commandPayloadHash(action, payload)
	if err != nil || processed.PayloadHash != hash {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome.Replayed = true
	return cloneManagedEntryMutationOutcome(outcome), true, nil
}

func (c *Competition) commitManagedEntryMutation(
	command managedEntryCommand,
	action string,
	attempt ManagedEntryAttempt,
	promotedAttempt *ManagedEntryAttempt,
	promotedEntry *Entry,
) (ManagedEntryMutationOutcome, error) {
	if c.Version < 0 {
		return ManagedEntryMutationOutcome{}, ErrInvalidCompetition
	}
	outcome := ManagedEntryMutationOutcome{
		Attempt:          cloneManagedEntryAttempt(attempt),
		PromotedAttempt:  cloneOptionalManagedEntryAttempt(promotedAttempt),
		PromotedEntry:    cloneOptionalEntry(promotedEntry),
		AggregateVersion: c.Version + 1,
		ContentRevision:  c.Version + 1,
	}
	if attempt.State == ManagedEntryStateWaitlisted {
		index := entryIndex(c.Waitlist, attempt.EntryID)
		if index < 0 || index >= int(^uint16(0)) {
			return ManagedEntryMutationOutcome{}, ErrInvalidCompetition
		}
		outcome.WaitlistPosition = uint16(index + 1)
	}
	receipt, err := managedMutationReceiptForOutcome(action, outcome)
	if err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	encoded, err := json.Marshal(receipt)
	if err != nil || len(encoded) > maxManagedDeltaJSONBytes ||
		!c.managedReceiptFitsBudget(len(encoded)) {
		return ManagedEntryMutationOutcome{}, ErrCompetitionFull
	}
	payload := managedMutationPayloadForReceipt(
		command.ExpectedAggregateVersion,
		receipt,
	)
	hash, err := commandPayloadHash(action, payload)
	if err != nil {
		return ManagedEntryMutationOutcome{}, ErrInvalidCommand
	}
	if err := c.recordCommand(command.CommandID, action, hash, receipt,
		outcome.Attempt.History[len(outcome.Attempt.History)-1].OccurredAt); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	return cloneManagedEntryMutationOutcome(outcome), nil
}

func managedMutationPayloadForReceipt(
	expectedVersion int64,
	receipt managedEntryMutationReceipt,
) managedEntryMutationPayload {
	return managedEntryMutationPayload{
		ExpectedAggregateVersion: expectedVersion,
		Receipt:                  receipt,
	}
}

func managedMutationReceiptForOutcome(
	action string,
	outcome ManagedEntryMutationOutcome,
) (managedEntryMutationReceipt, error) {
	if len(outcome.Attempt.History) == 0 {
		return managedEntryMutationReceipt{}, ErrInvalidCompetition
	}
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
		if len(outcome.PromotedAttempt.History) == 0 {
			return managedEntryMutationReceipt{}, ErrInvalidCompetition
		}
		receipt.PromotedAttempt = &managedPromotedAttemptReceipt{
			EntryID: outcome.PromotedAttempt.EntryID,
			Transition: cloneManagedEntryTransition(
				outcome.PromotedAttempt.History[len(outcome.PromotedAttempt.History)-1],
			),
		}
	}
	return receipt, nil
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
	if !managedCommandMatchesAttempt(command, attempt) || len(attempt.History) == 0 {
		return false
	}
	last := attempt.History[len(attempt.History)-1]
	if last.CommandID != command.CommandID || last.ActorUserID != command.ActorUserID ||
		command.AuthorityEvidenceID == "" {
		return false
	}
	if command.ExpectedAggregateVersion < 0 {
		return false
	}
	switch action {
	case managedEntryActionInvite:
		return command.Origin == ManagedEntryOriginInvitation &&
			command.InvitationCommandID == "" &&
			attempt.Origin == ManagedEntryOriginInvitation &&
			attempt.InvitationCommandID == command.CommandID &&
			attempt.AcceptedEntry == nil &&
			((attempt.Kind == ParticipantKindIndividual &&
				attempt.State == ManagedEntryStateInvited) ||
				(attempt.Kind == ParticipantKindTeam &&
					attempt.State == ManagedEntryStateAwaitingTeamAcceptance))
	case managedEntryActionRequest:
		return command.Origin == ManagedEntryOriginRequest &&
			command.InvitationCommandID == "" &&
			attempt.Origin == ManagedEntryOriginRequest &&
			((attempt.Kind == ParticipantKindIndividual &&
				attempt.AcceptedEntry != nil) ||
				(attempt.Kind == ParticipantKindTeam && attempt.AcceptedEntry == nil))
	case managedEntryActionAccept:
		return attempt.AcceptedEntry != nil
	case managedEntryActionApprove, managedEntryActionReject,
		managedEntryActionRevoke, managedEntryActionWithdraw:
		return len(command.AcceptedRoster) == 0 && command.AcceptedAt.IsZero()
	default:
		return false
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

func managedStateCanWithdraw(state ManagedEntryState) bool {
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
	for _, selectedMember := range selected {
		index, found := slices.BinarySearchFunc(roster, selectedMember, func(
			left, right RosterMember,
		) int {
			if left.UserID < right.UserID {
				return -1
			}
			if left.UserID > right.UserID {
				return 1
			}
			return 0
		})
		if !found || index < 0 {
			return false
		}
	}
	return true
}

func appendManagedEntryTransition(
	history []ManagedEntryTransition,
	transition ManagedEntryTransition,
) []ManagedEntryTransition {
	return append(cloneManagedEntryTransitions(history), transition)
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

func managedEntryTransitionsEqual(
	left, right []ManagedEntryTransition,
) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		leftTransition := left[index]
		rightTransition := right[index]
		leftReservation := leftTransition.AuthorityReservation
		rightReservation := rightTransition.AuthorityReservation
		leftTransition.AuthorityReservation = nil
		rightTransition.AuthorityReservation = nil
		if leftTransition != rightTransition ||
			(leftReservation == nil) != (rightReservation == nil) ||
			(leftReservation != nil && *leftReservation != *rightReservation) {
			return false
		}
	}
	return true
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
		left.WithdrawnAt.Equal(right.WithdrawnAt) &&
		left.Acceptance == right.Acceptance &&
		slices.Equal(left.Roster, right.Roster)
}

func (c *Competition) validateManagedEntryAttempts() bool {
	attempts, err := c.managedEntryAttemptsSnapshot()
	if err != nil || len(attempts) > maxManagedEntryAttempts {
		return false
	}
	entryIDs := make(map[EntryID]struct{}, len(attempts))
	participants := make(map[ParticipantID]struct{}, len(attempts))
	for _, attempt := range attempts {
		if !validManagedEntryAttemptShape(c, attempt) {
			return false
		}
		if _, duplicate := entryIDs[attempt.EntryID]; duplicate {
			return false
		}
		if _, duplicate := participants[attempt.ParticipantID]; duplicate {
			return false
		}
		entryIDs[attempt.EntryID] = struct{}{}
		participants[attempt.ParticipantID] = struct{}{}
		if !c.validCanonicalManagedEntryHistory(attempt, c.Version) ||
			!c.validManagedAttemptCurrentBinding(attempt) {
			return false
		}
	}
	return true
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
		(attempt.Kind == ParticipantKindIndividual && len(attempt.SelectedMembers) != 0) {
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
	for index, transition := range attempt.History {
		processed, exists := c.ProcessedCommands[transition.CommandID]
		if !validManagedOpaqueString(transition.CommandID, true) ||
			!validManagedOpaqueString(transition.ActorUserID, true) ||
			!validManagedActorRole(transition.ActorRole) ||
			!validManagedOpaqueString(transition.AuthorityEvidenceID, true) ||
			!exists ||
			transition.OccurredAt.IsZero() || transition.FromState != state ||
			(index == 0 && transition.OccurredAt.Before(c.CreatedAt)) ||
			(index > 0 && transition.OccurredAt.Before(
				attempt.History[index-1].OccurredAt,
			)) ||
			!validManagedEntryState(transition.ToState) ||
			(index == 0 && !validManagedInitialState(transition.ToState)) ||
			(index > 0 && !validManagedStateChange(state, transition.ToState)) {
			return false
		}
		if isManagedEntryAction(processed.Action) {
			decision, scopeID, ok := managedStoredAuthorityExpectation(
				c,
				attempt,
				transition.CommandID,
				processed,
			)
			if !ok || transition.AuthorityReservation == nil ||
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
	}
	if state != attempt.State ||
		((attempt.State == ManagedEntryStateEnrolled ||
			attempt.State == ManagedEntryStateWaitlisted ||
			attempt.State == ManagedEntryStateAwaitingOrganiserApproval) &&
			attempt.AcceptedEntry == nil) {
		return false
	}
	return true
}

func managedStoredAuthorityExpectation(
	c *Competition,
	attempt ManagedEntryAttempt,
	commandID string,
	processed ProcessedCommand,
) (EnrollmentAuthorityDecision, string, bool) {
	kind := attempt.Kind
	participantID := attempt.ParticipantID
	if processed.Action == managedEntryActionWithdraw {
		outcome, err := c.managedEntryMutationOutcomeForCommand(commandID)
		if err != nil {
			return "", "", false
		}
		if outcome.Attempt.EntryID != attempt.EntryID {
			if outcome.PromotedAttempt == nil ||
				outcome.PromotedAttempt.EntryID != attempt.EntryID {
				return "", "", false
			}
			kind = outcome.Attempt.Kind
			participantID = outcome.Attempt.ParticipantID
		}
	}
	return managedAuthorityDecisionAndScope(
		processed.Action,
		kind,
		participantID,
		c.OwnerSpaceID,
	)
}

func (c *Competition) validManagedAcceptanceBinding(
	attempt ManagedEntryAttempt,
) bool {
	if attempt.AcceptedEntry == nil {
		return true
	}
	acceptance := attempt.AcceptedEntry.Acceptance
	for index := len(attempt.History) - 1; index >= 0; index-- {
		transition := attempt.History[index]
		processed, exists := c.ProcessedCommands[transition.CommandID]
		if !exists ||
			(processed.Action != managedEntryActionAccept &&
				(processed.Action != managedEntryActionRequest ||
					attempt.Kind != ParticipantKindIndividual)) {
			continue
		}
		notBefore := c.CreatedAt
		if index > 0 {
			notBefore = attempt.History[index-1].OccurredAt
		}
		return acceptance.ActorUserID == transition.ActorUserID &&
			acceptance.ActorRole == transition.ActorRole &&
			acceptance.EvidenceID == transition.AuthorityEvidenceID &&
			!acceptance.AcceptedAt.Before(notBefore) &&
			!acceptance.AcceptedAt.After(transition.OccurredAt)
	}
	return false
}

func validManagedEntryState(state ManagedEntryState) bool {
	switch state {
	case ManagedEntryStateInvited,
		ManagedEntryStateAwaitingTeamAcceptance,
		ManagedEntryStateAwaitingOrganiserApproval,
		ManagedEntryStateEnrolled,
		ManagedEntryStateWaitlisted,
		ManagedEntryStateRejected,
		ManagedEntryStateWithdrawn:
		return true
	default:
		return false
	}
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
	case ManagedEntryStateEnrolled:
		return to == ManagedEntryStateWithdrawn
	case ManagedEntryStateWaitlisted:
		return to == ManagedEntryStateEnrolled || to == ManagedEntryStateWithdrawn
	case ManagedEntryStateRejected, ManagedEntryStateWithdrawn:
		return validManagedInitialState(to)
	default:
		return false
	}
}

func (c *Competition) validateManagedEntryMutationOutcome(
	commandID, action string,
	processed ProcessedCommand,
	raw json.RawMessage,
) bool {
	var receipt managedEntryMutationReceipt
	outcome, outcomeErr := c.managedEntryMutationOutcomeForCommand(commandID)
	if len(raw) == 0 || len(raw) > maxManagedDeltaJSONBytes ||
		json.Unmarshal(raw, &receipt) != nil ||
		receipt.Schema != managedEntryReceiptSchema ||
		receipt.Replayed ||
		outcomeErr != nil ||
		outcome.Replayed ||
		outcome.AggregateVersion != processed.AggregateVersion ||
		outcome.ContentRevision != processed.AggregateVersion ||
		!validManagedEntryAttemptShape(c, outcome.Attempt) ||
		(outcome.PromotedAttempt != nil &&
			!validManagedEntryAttemptShape(c, *outcome.PromotedAttempt)) {
		return false
	}
	position, positionOK := c.managedWaitlistPositionAtVersion(
		outcome.Attempt.EntryID,
		outcome.Attempt.State,
		processed.AggregateVersion,
	)
	if !positionOK || outcome.WaitlistPosition != position {
		return false
	}
	payload := managedMutationPayloadForReceipt(
		processed.PreviousAggregateVersion,
		receipt,
	)
	hash, err := commandPayloadHash(action, payload)
	if err != nil || processed.PayloadHash != hash ||
		!c.validCanonicalManagedEntryHistory(
			outcome.Attempt,
			processed.AggregateVersion,
		) ||
		!c.validManagedAttemptAction(
			commandID,
			action,
			processed,
			outcome,
		) {
		return false
	}
	if outcome.PromotedAttempt != nil {
		if outcome.PromotedEntry == nil || outcome.PromotedAttempt.AcceptedEntry == nil ||
			!entriesEqual(*outcome.PromotedEntry, *outcome.PromotedAttempt.AcceptedEntry) ||
			!c.validCanonicalManagedEntryHistory(
				*outcome.PromotedAttempt,
				processed.AggregateVersion,
			) {
			return false
		}
	} else if outcome.PromotedEntry != nil {
		if !c.hasStoredEntrySnapshot(*outcome.PromotedEntry) {
			return false
		}
		if outcome.PromotedEntry.Kind == ParticipantKindIndividual {
			snapshot, snapshotErr := c.EntryLifecycleSnapshot(
				outcome.PromotedEntry.ID,
			)
			if snapshotErr != nil ||
				snapshot.ParticipantID !=
					outcome.PromotedEntry.ParticipantID ||
				!validEntryLifecycleSnapshot(snapshot) ||
				!c.validEntryLifecycleHistory(snapshot) ||
				!c.validCanonicalEntryLifecycleHistory(
					snapshot,
					c.Version,
				) {
				return false
			}
		}
	}
	return c.validLatestManagedAttemptBinding(
		outcome.Attempt,
		processed.AggregateVersion,
	) && (outcome.PromotedAttempt == nil || c.validLatestManagedAttemptBinding(
		*outcome.PromotedAttempt,
		processed.AggregateVersion,
	))
}

func (c *Competition) hasStoredEntrySnapshot(entry Entry) bool {
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, candidate := range entries {
			if entriesEqual(candidate, entry) {
				return true
			}
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if entriesEqual(withdrawal.EntrySnapshot, entry) {
			return true
		}
	}
	return false
}

func (c *Competition) validManagedAttemptAction(
	commandID, action string,
	processed ProcessedCommand,
	outcome ManagedEntryMutationOutcome,
) bool {
	attempt := outcome.Attempt
	if len(attempt.History) == 0 {
		return false
	}
	last := attempt.History[len(attempt.History)-1]
	if last.CommandID != commandID || !last.OccurredAt.Equal(processed.ProcessedAt) {
		return false
	}
	switch action {
	case managedEntryActionInvite:
		return attempt.Origin == ManagedEntryOriginInvitation &&
			attempt.InvitationCommandID == commandID && attempt.AcceptedEntry == nil &&
			(last.FromState == "" || last.FromState == ManagedEntryStateRejected ||
				last.FromState == ManagedEntryStateWithdrawn) &&
			((attempt.Kind == ParticipantKindIndividual && last.ToState == ManagedEntryStateInvited) ||
				(attempt.Kind == ParticipantKindTeam && last.ToState == ManagedEntryStateAwaitingTeamAcceptance)) &&
			outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	case managedEntryActionRequest:
		if attempt.Origin != ManagedEntryOriginRequest || attempt.InvitationCommandID != "" ||
			(last.FromState != "" && last.FromState != ManagedEntryStateRejected &&
				last.FromState != ManagedEntryStateWithdrawn) ||
			outcome.PromotedAttempt != nil || outcome.PromotedEntry != nil {
			return false
		}
		if attempt.Kind == ParticipantKindTeam {
			return attempt.AcceptedEntry == nil && last.ToState == ManagedEntryStateAwaitingTeamAcceptance
		}
		return attempt.AcceptedEntry != nil && last.ActorRole == "self" &&
			(last.ToState == ManagedEntryStateAwaitingOrganiserApproval ||
				last.ToState == ManagedEntryStateEnrolled || last.ToState == ManagedEntryStateWaitlisted)
	case managedEntryActionAccept:
		if attempt.AcceptedEntry == nil || outcome.PromotedAttempt != nil || outcome.PromotedEntry != nil {
			return false
		}
		if attempt.Kind == ParticipantKindIndividual {
			return attempt.Origin == ManagedEntryOriginInvitation &&
				last.FromState == ManagedEntryStateInvited && last.ActorRole == "self" &&
				(last.ToState == ManagedEntryStateEnrolled || last.ToState == ManagedEntryStateWaitlisted)
		}
		return last.FromState == ManagedEntryStateAwaitingTeamAcceptance &&
			(last.ToState == ManagedEntryStateAwaitingOrganiserApproval ||
				last.ToState == ManagedEntryStateEnrolled || last.ToState == ManagedEntryStateWaitlisted)
	case managedEntryActionApprove:
		return attempt.AcceptedEntry != nil &&
			last.FromState == ManagedEntryStateAwaitingOrganiserApproval &&
			(last.ToState == ManagedEntryStateEnrolled || last.ToState == ManagedEntryStateWaitlisted) &&
			outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	case managedEntryActionReject:
		return attempt.Origin == ManagedEntryOriginRequest &&
			last.FromState == ManagedEntryStateAwaitingOrganiserApproval &&
			last.ToState == ManagedEntryStateRejected &&
			outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	case managedEntryActionRevoke:
		return attempt.Origin == ManagedEntryOriginInvitation && attempt.AcceptedEntry == nil &&
			(last.FromState == ManagedEntryStateInvited ||
				last.FromState == ManagedEntryStateAwaitingTeamAcceptance) &&
			last.ToState == ManagedEntryStateRejected &&
			outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	case managedEntryActionWithdraw:
		if !managedStateCanWithdraw(last.FromState) || last.ToState != ManagedEntryStateWithdrawn {
			return false
		}
		if last.FromState == ManagedEntryStateEnrolled || last.FromState == ManagedEntryStateWaitlisted {
			withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
			if withdrawal == nil || attempt.AcceptedEntry == nil ||
				!entriesEqual(withdrawal.EntrySnapshot, *attempt.AcceptedEntry) ||
				withdrawal.WasWaitlisted != (last.FromState == ManagedEntryStateWaitlisted) ||
				!withdrawal.WithdrawnAt.Equal(processed.ProcessedAt) {
				return false
			}
			if outcome.PromotedEntry == nil {
				return withdrawal.PromotedEntryID == "" && outcome.PromotedAttempt == nil
			}
			if withdrawal.PromotedEntryID != outcome.PromotedEntry.ID {
				return false
			}
			if outcome.PromotedAttempt == nil {
				return true
			}
			promotedLast := outcome.PromotedAttempt.History[len(outcome.PromotedAttempt.History)-1]
			return outcome.PromotedAttempt.State == ManagedEntryStateEnrolled &&
				promotedLast.CommandID == commandID &&
				promotedLast.FromState == ManagedEntryStateWaitlisted &&
				promotedLast.ToState == ManagedEntryStateEnrolled &&
				promotedLast.ActorUserID == last.ActorUserID &&
				promotedLast.ActorRole == last.ActorRole &&
				promotedLast.AuthorityEvidenceID == last.AuthorityEvidenceID &&
				promotedLast.OccurredAt.Equal(processed.ProcessedAt)
		}
		return outcome.PromotedAttempt == nil && outcome.PromotedEntry == nil
	default:
		return false
	}
}

func (c *Competition) validCanonicalManagedEntryHistory(
	attempt ManagedEntryAttempt,
	throughVersion int64,
) bool {
	type event struct {
		version    int64
		transition ManagedEntryTransition
	}
	events := make([]event, 0, len(attempt.History))
	for commandID, processed := range c.ProcessedCommands {
		if processed.AggregateVersion > throughVersion {
			continue
		}
		if processed.Action == entryActionWithdrawIndividual ||
			processed.Action == "withdraw" {
			entryID, transition, found, err :=
				managedPromotionFromLegacyReceipt(
					c,
					commandID,
					processed,
				)
			if err != nil {
				return false
			}
			if !found || entryID != attempt.EntryID {
				continue
			}
			events = append(events, event{
				version:    processed.AggregateVersion,
				transition: transition,
			})
			continue
		}
		if !isManagedEntryAction(processed.Action) {
			continue
		}
		outcome, err := c.managedEntryMutationOutcomeForCommand(commandID)
		if err != nil {
			return false
		}
		for _, candidate := range []*ManagedEntryAttempt{&outcome.Attempt, outcome.PromotedAttempt} {
			if candidate == nil || candidate.EntryID != attempt.EntryID ||
				candidate.ParticipantID != attempt.ParticipantID || len(candidate.History) == 0 {
				continue
			}
			last := candidate.History[len(candidate.History)-1]
			if last.CommandID != commandID || !last.OccurredAt.Equal(processed.ProcessedAt) {
				return false
			}
			events = append(events, event{version: processed.AggregateVersion, transition: ManagedEntryTransition{
				CommandID:           commandID,
				ActorUserID:         last.ActorUserID,
				ActorRole:           last.ActorRole,
				AuthorityEvidenceID: last.AuthorityEvidenceID,
				AuthorityReservation: cloneEnrollmentAuthorityReservation(
					last.AuthorityReservation,
				),
				ToState:    last.ToState,
				OccurredAt: processed.ProcessedAt,
			}})
		}
	}
	sort.Slice(events, func(left, right int) bool { return events[left].version < events[right].version })
	expected := make([]ManagedEntryTransition, len(events))
	state := ManagedEntryState("")
	for index, event := range events {
		transition := event.transition
		transition.FromState = state
		expected[index] = transition
		state = transition.ToState
	}
	return state == attempt.State &&
		managedEntryTransitionsEqual(expected, attempt.History)
}

func (c *Competition) validLatestManagedAttemptBinding(
	attempt ManagedEntryAttempt,
	commandVersion int64,
) bool {
	for commandID, processed := range c.ProcessedCommands {
		if processed.AggregateVersion <= commandVersion {
			continue
		}
		if processed.Action == entryActionWithdrawIndividual ||
			processed.Action == "withdraw" {
			entryID, _, found, err := managedPromotionFromLegacyReceipt(
				c,
				commandID,
				processed,
			)
			if err != nil {
				return false
			}
			if found && entryID == attempt.EntryID {
				return true
			}
			continue
		}
		if !isManagedEntryAction(processed.Action) {
			continue
		}
		outcome, err := c.managedEntryMutationOutcomeForCommand(commandID)
		if err != nil {
			return false
		}
		if outcome.Attempt.EntryID == attempt.EntryID ||
			(outcome.PromotedAttempt != nil && outcome.PromotedAttempt.EntryID == attempt.EntryID) {
			return true
		}
	}
	current, index, err := c.managedAttemptByEntryID(attempt.EntryID)
	if err != nil || index < 0 || !managedAttemptsEqual(current, attempt) {
		return false
	}
	return c.validManagedAttemptCurrentBinding(current)
}

func (c *Competition) validManagedAttemptCurrentBinding(attempt ManagedEntryAttempt) bool {
	if !c.validManagedCrossLedgerIdentity(attempt) {
		return false
	}
	entryMatches := func(entries []Entry) bool {
		index := entryIndex(entries, attempt.EntryID)
		return index >= 0 && attempt.AcceptedEntry != nil &&
			entriesEqual(entries[index], *attempt.AcceptedEntry)
	}
	switch attempt.State {
	case ManagedEntryStateEnrolled:
		return entryMatches(c.Entries) && entryIndex(c.Waitlist, attempt.EntryID) < 0
	case ManagedEntryStateWaitlisted:
		return entryMatches(c.Waitlist) && entryIndex(c.Entries, attempt.EntryID) < 0
	case ManagedEntryStateWithdrawn:
		if entryIndex(c.Entries, attempt.EntryID) >= 0 || entryIndex(c.Waitlist, attempt.EntryID) >= 0 {
			return false
		}
		if attempt.AcceptedEntry == nil {
			return true
		}
		last := attempt.History[len(attempt.History)-1]
		withdrawal := withdrawalForCommand(c.Withdrawals, last.CommandID)
		return withdrawal != nil && entriesEqual(withdrawal.EntrySnapshot, *attempt.AcceptedEntry)
	case ManagedEntryStateInvited, ManagedEntryStateAwaitingTeamAcceptance,
		ManagedEntryStateAwaitingOrganiserApproval, ManagedEntryStateRejected:
		return entryIndex(c.Entries, attempt.EntryID) < 0 && entryIndex(c.Waitlist, attempt.EntryID) < 0
	default:
		return false
	}
}

// validManagedCrossLedgerIdentity prevents a pending/rejected record from
// being grafted onto an unrelated historic competitor. Accepted entries are
// intentionally represented in both ledgers; every other overlap is invalid.
func (c *Competition) validManagedCrossLedgerIdentity(attempt ManagedEntryAttempt) bool {
	entries := make([]Entry, 0, len(c.Entries)+len(c.Waitlist))
	entries = append(entries, c.Entries...)
	entries = append(entries, c.Waitlist...)
	for _, entry := range entries {
		if entry.ID == attempt.EntryID && entry.ParticipantID != attempt.ParticipantID {
			return false
		}
		if entry.ParticipantID == attempt.ParticipantID && entry.ID != attempt.EntryID {
			return false
		}
		if (attempt.State == ManagedEntryStateInvited ||
			attempt.State == ManagedEntryStateAwaitingTeamAcceptance ||
			attempt.State == ManagedEntryStateAwaitingOrganiserApproval ||
			attempt.State == ManagedEntryStateRejected) &&
			(entry.ID == attempt.EntryID || entry.ParticipantID == attempt.ParticipantID) {
			return false
		}
	}
	for _, withdrawal := range c.Withdrawals {
		entry := withdrawal.EntrySnapshot
		if entry.ID == attempt.EntryID &&
			entry.ParticipantID != attempt.ParticipantID {
			return false
		}
		if entry.ParticipantID == attempt.ParticipantID &&
			entry.ID != attempt.EntryID {
			return false
		}
		if (attempt.State == ManagedEntryStateInvited ||
			attempt.State == ManagedEntryStateAwaitingTeamAcceptance ||
			attempt.State == ManagedEntryStateAwaitingOrganiserApproval ||
			attempt.State == ManagedEntryStateRejected) &&
			entry.ID == attempt.EntryID &&
			!managedAttemptContinuesAfterWithdrawal(attempt, withdrawal) {
			return false
		}
	}
	return true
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

// managedWaitlistPositionAtVersion replays only waitlist membership from the
// durable aggregate receipts. It intentionally includes legacy and M4a
// actions so an M4b receipt remains self-consistent when a competition was
// already accepting entries before the managed ledger was introduced.
func (c *Competition) managedWaitlistPositionAtVersion(
	entryID EntryID,
	state ManagedEntryState,
	throughVersion int64,
) (uint16, bool) {
	if state != ManagedEntryStateWaitlisted {
		return 0, true
	}
	type identifiedCommand struct {
		id      string
		command ProcessedCommand
	}
	commands := make([]identifiedCommand, 0, len(c.ProcessedCommands))
	for commandID, command := range c.ProcessedCommands {
		if command.AggregateVersion <= throughVersion {
			commands = append(commands, identifiedCommand{id: commandID, command: command})
		}
	}
	sort.Slice(commands, func(left, right int) bool {
		return commands[left].command.AggregateVersion < commands[right].command.AggregateVersion
	})
	legacyEntryByHash := make(map[string]EntryID, len(c.Entries)+len(c.Waitlist)+len(c.Withdrawals))
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, entry := range entries {
			if hash, err := commandPayloadHash("enroll", entry); err == nil {
				legacyEntryByHash[hash] = entry.ID
			}
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if hash, err := commandPayloadHash("enroll", withdrawal.EntrySnapshot); err == nil {
			legacyEntryByHash[hash] = withdrawal.EntrySnapshot.ID
		}
	}
	queue := make([]EntryID, 0, len(c.Waitlist))
	remove := func(id EntryID) bool {
		index := slices.Index(queue, id)
		if index < 0 {
			return false
		}
		queue = append(queue[:index], queue[index+1:]...)
		return true
	}
	for _, identified := range commands {
		command := identified.command
		switch command.Action {
		case "enroll":
			var outcome EnrollOutcome
			entryID, found := legacyEntryByHash[command.PayloadHash]
			if json.Unmarshal(command.Outcome, &outcome) != nil || !found {
				return 0, false
			}
			if outcome.Waitlisted {
				queue = append(queue, entryID)
			}
		case entryActionRequestIndividual:
			var outcome IndividualEntryMutationOutcome
			if json.Unmarshal(command.Outcome, &outcome) != nil {
				return 0, false
			}
			if outcome.Entry.State == EntryLifecycleWaitlisted {
				queue = append(queue, outcome.Entry.EntryID)
			}
		case entryActionWithdrawIndividual:
			var outcome IndividualEntryMutationOutcome
			if json.Unmarshal(command.Outcome, &outcome) != nil || len(outcome.Entry.History) == 0 {
				return 0, false
			}
			last := outcome.Entry.History[len(outcome.Entry.History)-1]
			if last.FromState == EntryLifecycleWaitlisted {
				if !remove(outcome.Entry.EntryID) {
					return 0, false
				}
			} else if outcome.Promoted != nil && !remove(outcome.Promoted.EntryID) {
				return 0, false
			}
		case "withdraw":
			withdrawal := withdrawalForCommand(c.Withdrawals, identified.id)
			if withdrawal == nil {
				return 0, false
			}
			if withdrawal.WasWaitlisted {
				if !remove(withdrawal.EntrySnapshot.ID) {
					return 0, false
				}
			} else if withdrawal.PromotedEntryID != "" && !remove(withdrawal.PromotedEntryID) {
				return 0, false
			}
		case managedEntryActionRequest, managedEntryActionAccept, managedEntryActionApprove:
			outcome, err :=
				c.managedEntryMutationOutcomeForCommand(identified.id)
			if err != nil {
				return 0, false
			}
			if outcome.Attempt.State == ManagedEntryStateWaitlisted {
				queue = append(queue, outcome.Attempt.EntryID)
			}
		case managedEntryActionWithdraw:
			outcome, err :=
				c.managedEntryMutationOutcomeForCommand(identified.id)
			if err != nil || len(outcome.Attempt.History) == 0 {
				return 0, false
			}
			last := outcome.Attempt.History[len(outcome.Attempt.History)-1]
			if last.FromState == ManagedEntryStateWaitlisted {
				if !remove(outcome.Attempt.EntryID) {
					return 0, false
				}
			} else if outcome.PromotedEntry != nil && !remove(outcome.PromotedEntry.ID) {
				return 0, false
			}
		}
	}
	index := slices.Index(queue, entryID)
	if index < 0 || index >= int(^uint16(0)) {
		return 0, false
	}
	return uint16(index + 1), true
}

func managedAttemptsEqual(left, right ManagedEntryAttempt) bool {
	if left.EntryID != right.EntryID || left.ParticipantID != right.ParticipantID ||
		left.Kind != right.Kind || left.Origin != right.Origin ||
		left.InvitationCommandID != right.InvitationCommandID || left.State != right.State ||
		!slices.Equal(left.SelectedMembers, right.SelectedMembers) ||
		!managedEntryTransitionsEqual(left.History, right.History) {
		return false
	}
	if left.AcceptedEntry == nil || right.AcceptedEntry == nil {
		return left.AcceptedEntry == nil && right.AcceptedEntry == nil
	}
	return entriesEqual(*left.AcceptedEntry, *right.AcceptedEntry)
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
