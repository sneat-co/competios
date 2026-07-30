package matchups

import (
	"encoding/json"
	"slices"
	"sort"
	"time"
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
	CommandID           string            `json:"commandID"`
	ActorUserID         string            `json:"actorUserID"`
	ActorRole           string            `json:"actorRole"`
	AuthorityEvidenceID string            `json:"authorityEvidenceID"`
	FromState           ManagedEntryState `json:"fromState,omitempty"`
	ToState             ManagedEntryState `json:"toState"`
	OccurredAt          time.Time         `json:"occurredAt"`
}

// ManagedEntryMutationOutcome is intentionally a complete, durable post
// mutation receipt. Including the exact post-attempt snapshots lets a reader
// prove both idempotent replay and every transition without asking a mutable
// membership provider to reconstruct history.
type ManagedEntryMutationOutcome struct {
	Replayed         bool                 `json:"replayed"`
	Attempt          ManagedEntryAttempt  `json:"attempt"`
	WaitlistPosition uint16               `json:"waitlistPosition,omitempty"`
	PromotedAttempt  *ManagedEntryAttempt `json:"promotedAttempt,omitempty"`
	PromotedEntry    *Entry               `json:"promotedEntry,omitempty"`
	AggregateVersion int64                `json:"aggregateVersion"`
	ContentRevision  int64                `json:"contentRevision"`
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
	AcceptedRoster           []RosterMember
	AcceptedAt               time.Time
}

// managedEntryMutationPayload is the canonical persisted request payload. It
// intentionally hashes the complete post state rather than a lossy command
// subset; validation can therefore reject evidence, invitation, roster and
// history grafts even after later transitions have changed the live attempt.
type managedEntryMutationPayload struct {
	ExpectedAggregateVersion int64                `json:"expectedAggregateVersion"`
	Attempt                  ManagedEntryAttempt  `json:"attempt"`
	WaitlistPosition         uint16               `json:"waitlistPosition,omitempty"`
	PromotedAttempt          *ManagedEntryAttempt `json:"promotedAttempt,omitempty"`
	PromotedEntry            *Entry               `json:"promotedEntry,omitempty"`
}

func (c *Competition) inviteManagedEntry(
	command managedEntryCommand,
	now time.Time,
) (ManagedEntryMutationOutcome, error) {
	if err := c.validateManagedCommand(command, now); err != nil {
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
	if err := c.checkManagedMutationPreconditions(command); err != nil {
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
			FromState:           managedPreviousState(previous),
			ToState:             state,
			OccurredAt:          now.UTC(),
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
	if err := c.validateManagedCommand(command, now); err != nil {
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
	if err := c.checkManagedMutationPreconditions(command); err != nil {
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
		FromState:           managedPreviousState(previous),
		ToState:             state,
		OccurredAt:          now.UTC(),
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
	if err := c.validateManagedCommand(command, now); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionAccept,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(command); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index := c.managedAttemptByEntryID(command.EntryID)
	if index < 0 || !managedCommandMatchesAttempt(command, previous) {
		return ManagedEntryMutationOutcome{}, ErrEntryNotFound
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
		FromState:           previous.State,
		ToState:             state,
		OccurredAt:          now.UTC(),
	})
	if state == ManagedEntryStateEnrolled || state == ManagedEntryStateWaitlisted {
		if err := c.addManagedAcceptedEntry(entry, state); err != nil {
			return ManagedEntryMutationOutcome{}, err
		}
	}
	c.ManagedEntryAttempts[index] = next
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
	if err := c.validateManagedCommand(command, now); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionApprove,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(command); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index := c.managedAttemptByEntryID(command.EntryID)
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
		FromState:           previous.State,
		ToState:             state,
		OccurredAt:          now.UTC(),
	})
	if err := c.addManagedAcceptedEntry(*next.AcceptedEntry, state); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	c.ManagedEntryAttempts[index] = next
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
	if err := c.validateManagedCommand(command, now); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionReject,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(command); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index := c.managedAttemptByEntryID(command.EntryID)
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
	c.ManagedEntryAttempts[index] = next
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
	if err := c.validateManagedCommand(command, now); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionRevoke,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(command); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index := c.managedAttemptByEntryID(command.EntryID)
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
	c.ManagedEntryAttempts[index] = next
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
	if err := c.validateManagedCommand(command, now); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if replayed, found, err := c.replayManagedEntryMutation(
		command,
		managedEntryActionWithdraw,
	); err != nil || found {
		return replayed, err
	}
	if err := c.checkManagedMutationPreconditions(command); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if c.Status != CompetitionStatusEnrolling {
		return ManagedEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, index := c.managedAttemptByEntryID(command.EntryID)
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
	c.ManagedEntryAttempts[index] = next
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
	now time.Time,
) error {
	if c == nil || command.CommandID == "" || command.EntryID == "" ||
		command.ParticipantID == "" || command.ActorUserID == "" ||
		command.ActorRole == "" || command.AuthorityEvidenceID == "" ||
		command.ExpectedAggregateVersion < 0 || now.IsZero() ||
		(command.Kind != ParticipantKindIndividual && command.Kind != ParticipantKindTeam) ||
		command.Kind != c.ParticipantKind ||
		!validCanonicalRosterMembers(command.SelectedMembers) {
		return ErrInvalidCommand
	}
	if command.Kind == ParticipantKindIndividual && len(command.SelectedMembers) != 0 {
		return ErrInvalidCommand
	}
	return nil
}

func (c *Competition) checkManagedMutationPreconditions(
	command managedEntryCommand,
) error {
	if command.ExpectedAggregateVersion != c.Version {
		return &CompetitionStaleVersionError{CurrentAggregateVersion: c.Version}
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
	previous, index := c.managedAttemptByEntryID(command.EntryID)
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
	for _, attempt := range c.ManagedEntryAttempts {
		if attempt.ParticipantID == command.ParticipantID || attempt.EntryID == command.EntryID {
			return nil, nil, ErrDuplicateParticipant
		}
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
		FromState:           previous.State,
		ToState:             state,
		OccurredAt:          now.UTC(),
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
	promotedAttempt, index := c.managedAttemptByEntryID(promoted.ID)
	if index < 0 {
		return nil, &promotedEntry, withdrawal, nil
	}
	if promotedAttempt.State != ManagedEntryStateWaitlisted ||
		promotedAttempt.AcceptedEntry == nil ||
		!entriesEqual(*promotedAttempt.AcceptedEntry, promoted) {
		return nil, nil, nil, ErrInvalidCompetition
	}
	next := c.transitionManagedAttempt(
		promotedAttempt,
		command,
		ManagedEntryStateEnrolled,
		now,
	)
	c.ManagedEntryAttempts[index] = next
	return &next, &promotedEntry, withdrawal, nil
}

func (c *Competition) validateManagedAcceptedEntry(
	attempt ManagedEntryAttempt,
	entry Entry,
) error {
	if entry.ID != attempt.EntryID || entry.ParticipantID != attempt.ParticipantID ||
		entry.Kind != attempt.Kind || !validCanonicalRosterMembers(entry.Roster) {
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

func (c *Competition) managedAttemptByEntryID(
	entryID EntryID,
) (ManagedEntryAttempt, int) {
	for index := range c.ManagedEntryAttempts {
		if c.ManagedEntryAttempts[index].EntryID == entryID {
			return cloneManagedEntryAttempt(c.ManagedEntryAttempts[index]), index
		}
	}
	return ManagedEntryAttempt{}, -1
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
	outcome, err := replayOutcome[ManagedEntryMutationOutcome](&processed)
	if err != nil || !managedCommandMatchesOutcome(command, action, outcome) {
		return ManagedEntryMutationOutcome{}, false, ErrCommandConflict
	}
	payload := managedMutationPayloadForOutcome(command.ExpectedAggregateVersion, outcome)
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
	payload := managedMutationPayloadForOutcome(command.ExpectedAggregateVersion, outcome)
	hash, err := commandPayloadHash(action, payload)
	if err != nil {
		return ManagedEntryMutationOutcome{}, ErrInvalidCommand
	}
	if err := c.recordCommand(command.CommandID, action, hash, outcome,
		outcome.Attempt.History[len(outcome.Attempt.History)-1].OccurredAt); err != nil {
		return ManagedEntryMutationOutcome{}, err
	}
	if _, index := c.managedAttemptByEntryID(attempt.EntryID); index >= 0 {
		c.ManagedEntryAttempts[index] = cloneManagedEntryAttempt(attempt)
	} else {
		c.ManagedEntryAttempts = append(c.ManagedEntryAttempts, cloneManagedEntryAttempt(attempt))
	}
	return cloneManagedEntryMutationOutcome(outcome), nil
}

func managedMutationPayloadForOutcome(
	expectedVersion int64,
	outcome ManagedEntryMutationOutcome,
) managedEntryMutationPayload {
	return managedEntryMutationPayload{
		ExpectedAggregateVersion: expectedVersion,
		Attempt:                  cloneManagedEntryAttempt(outcome.Attempt),
		WaitlistPosition:         outcome.WaitlistPosition,
		PromotedAttempt:          cloneOptionalManagedEntryAttempt(outcome.PromotedAttempt),
		PromotedEntry:            cloneOptionalEntry(outcome.PromotedEntry),
	}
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
		if member.UserID == "" || (index > 0 && members[index-1].UserID >= member.UserID) {
			return false
		}
	}
	return true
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

func cloneManagedEntryTransitions(values []ManagedEntryTransition) []ManagedEntryTransition {
	return append([]ManagedEntryTransition(nil), values...)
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
	entryIDs := make(map[EntryID]struct{}, len(c.ManagedEntryAttempts))
	participants := make(map[ParticipantID]struct{}, len(c.ManagedEntryAttempts))
	for _, attempt := range c.ManagedEntryAttempts {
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
	if attempt.EntryID == "" || attempt.ParticipantID == "" ||
		attempt.Kind != c.ParticipantKind || len(attempt.History) == 0 ||
		!validCanonicalRosterMembers(attempt.SelectedMembers) ||
		(attempt.Kind == ParticipantKindIndividual && len(attempt.SelectedMembers) != 0) {
		return false
	}
	if attempt.Origin == ManagedEntryOriginInvitation {
		if attempt.InvitationCommandID == "" {
			return false
		}
	} else if attempt.Origin != ManagedEntryOriginRequest || attempt.InvitationCommandID != "" {
		return false
	}
	if attempt.AcceptedEntry != nil {
		entry := *attempt.AcceptedEntry
		if entry.ID != attempt.EntryID || entry.ParticipantID != attempt.ParticipantID ||
			entry.Kind != attempt.Kind || !validCanonicalRosterMembers(entry.Roster) ||
			!c.validateStoredEntry(entry) ||
			(entry.Kind == ParticipantKindTeam &&
				!rosterContainsAll(entry.Roster, attempt.SelectedMembers)) {
			return false
		}
	}
	state := ManagedEntryState("")
	for index, transition := range attempt.History {
		if transition.CommandID == "" || transition.ActorUserID == "" ||
			transition.ActorRole == "" || transition.AuthorityEvidenceID == "" ||
			transition.OccurredAt.IsZero() || transition.FromState != state ||
			!validManagedEntryState(transition.ToState) ||
			(index == 0 && !validManagedInitialState(transition.ToState)) ||
			(index > 0 && !validManagedStateChange(state, transition.ToState)) {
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
	var outcome ManagedEntryMutationOutcome
	if json.Unmarshal(raw, &outcome) != nil || outcome.Replayed ||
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
	payload := managedMutationPayloadForOutcome(
		processed.PreviousAggregateVersion,
		outcome,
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
		return false
	}
	return c.validLatestManagedAttemptBinding(
		outcome.Attempt,
		processed.AggregateVersion,
	) && (outcome.PromotedAttempt == nil || c.validLatestManagedAttemptBinding(
		*outcome.PromotedAttempt,
		processed.AggregateVersion,
	))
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
		if processed.AggregateVersion > throughVersion || !isManagedEntryAction(processed.Action) {
			continue
		}
		var outcome ManagedEntryMutationOutcome
		if json.Unmarshal(processed.Outcome, &outcome) != nil {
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
				ToState:             last.ToState,
				OccurredAt:          processed.ProcessedAt,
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
	return state == attempt.State && slices.Equal(expected, attempt.History)
}

func (c *Competition) validLatestManagedAttemptBinding(
	attempt ManagedEntryAttempt,
	commandVersion int64,
) bool {
	for _, processed := range c.ProcessedCommands {
		if processed.AggregateVersion <= commandVersion || !isManagedEntryAction(processed.Action) {
			continue
		}
		var outcome ManagedEntryMutationOutcome
		if json.Unmarshal(processed.Outcome, &outcome) != nil {
			return false
		}
		if outcome.Attempt.EntryID == attempt.EntryID ||
			(outcome.PromotedAttempt != nil && outcome.PromotedAttempt.EntryID == attempt.EntryID) {
			return true
		}
	}
	current, index := c.managedAttemptByEntryID(attempt.EntryID)
	if index < 0 || !managedAttemptsEqual(current, attempt) {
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
	entries := make([]Entry, 0, len(c.Entries)+len(c.Waitlist)+len(c.Withdrawals))
	entries = append(entries, c.Entries...)
	entries = append(entries, c.Waitlist...)
	for _, withdrawal := range c.Withdrawals {
		entries = append(entries, withdrawal.EntrySnapshot)
	}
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
	return true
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
			var outcome ManagedEntryMutationOutcome
			if json.Unmarshal(command.Outcome, &outcome) != nil {
				return 0, false
			}
			if outcome.Attempt.State == ManagedEntryStateWaitlisted {
				queue = append(queue, outcome.Attempt.EntryID)
			}
		case managedEntryActionWithdraw:
			var outcome ManagedEntryMutationOutcome
			if json.Unmarshal(command.Outcome, &outcome) != nil || len(outcome.Attempt.History) == 0 {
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
		!slices.Equal(left.History, right.History) {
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
