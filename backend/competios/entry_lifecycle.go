package competios

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"time"
)

const (
	entryActionRequestIndividual  = "request-individual-entry"
	entryActionWithdrawIndividual = "withdraw-individual-entry"
)

type EntryLifecycleState string

const (
	EntryLifecycleEnrolled   EntryLifecycleState = "enrolled"
	EntryLifecycleWaitlisted EntryLifecycleState = "waitlisted"
	EntryLifecycleWithdrawn  EntryLifecycleState = "withdrawn"
)

type EntryTransition struct {
	CommandID           string              `json:"commandID"`
	ActorUserID         string              `json:"actorUserID,omitempty"`
	AuthorityEvidenceID string              `json:"authorityEvidenceID,omitempty"`
	FromState           EntryLifecycleState `json:"fromState,omitempty"`
	ToState             EntryLifecycleState `json:"toState"`
	OccurredAt          time.Time           `json:"occurredAt"`
}

type EntryLifecycleSnapshot struct {
	EntryID          EntryID             `json:"entryID"`
	ParticipantID    ParticipantID       `json:"participantID"`
	Kind             ParticipantKind     `json:"kind"`
	State            EntryLifecycleState `json:"state"`
	WaitlistPosition uint16              `json:"waitlistPosition,omitempty"`
	History          []EntryTransition   `json:"history"`
}

type IndividualEntryMutationOutcome struct {
	Replayed         bool                    `json:"replayed"`
	Entry            EntryLifecycleSnapshot  `json:"entry"`
	Promoted         *EntryLifecycleSnapshot `json:"promoted,omitempty"`
	AggregateVersion int64                   `json:"aggregateVersion"`
	ContentRevision  int64                   `json:"contentRevision"`
}

type requestIndividualEntryCommand struct {
	CommandID                string
	ExpectedAggregateVersion int64
	EntryID                  EntryID
	ParticipantID            ParticipantID
	ActorUserID              string
	AuthorityEvidenceID      string
}

type withdrawIndividualEntryCommand struct {
	CommandID                string
	ExpectedAggregateVersion int64
	EntryID                  EntryID
	ParticipantID            ParticipantID
	ActorUserID              string
	AuthorityEvidenceID      string
}

type individualEntryCommandPayload struct {
	ExpectedAggregateVersion int64         `json:"expectedAggregateVersion"`
	EntryID                  EntryID       `json:"entryID"`
	ParticipantID            ParticipantID `json:"participantID"`
	ActorUserID              string        `json:"actorUserID"`
	AuthorityEvidenceID      string        `json:"authorityEvidenceID"`
}

type CompetitionStaleVersionError struct {
	CurrentAggregateVersion int64
}

func (e *CompetitionStaleVersionError) Error() string {
	return ErrCompetitionStaleVersion.Error()
}

func (e *CompetitionStaleVersionError) Unwrap() error {
	return ErrCompetitionStaleVersion
}

func (c *Competition) replayIndividualEntryMutation(
	commandID, action string,
	payload individualEntryCommandPayload,
) (IndividualEntryMutationOutcome, bool, error) {
	processed, exists := c.ProcessedCommands[commandID]
	if !exists {
		return IndividualEntryMutationOutcome{}, false, nil
	}
	if processed.Action != action {
		return IndividualEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome, err := replayOutcome[IndividualEntryMutationOutcome](&processed)
	if err != nil {
		return IndividualEntryMutationOutcome{}, false, err
	}
	if len(outcome.Entry.History) == 0 {
		return IndividualEntryMutationOutcome{}, false, ErrInvalidCompetition
	}
	payload.AuthorityEvidenceID =
		outcome.Entry.History[len(outcome.Entry.History)-1].
			AuthorityEvidenceID
	hash, err := commandPayloadHash(action, payload)
	if err != nil || processed.PayloadHash != hash {
		return IndividualEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome.Replayed = true
	return cloneIndividualEntryMutationOutcome(outcome), true, nil
}

func (c *Competition) requestIndividualEntry(
	command requestIndividualEntryCommand,
	now time.Time,
) (IndividualEntryMutationOutcome, error) {
	if c == nil ||
		command.EntryID == "" ||
		command.ParticipantID == "" ||
		command.ActorUserID == "" ||
		command.AuthorityEvidenceID == "" ||
		command.ExpectedAggregateVersion < 0 ||
		now.IsZero() {
		return IndividualEntryMutationOutcome{}, ErrInvalidCommand
	}
	payload := individualEntryCommandPayload{
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		EntryID:                  command.EntryID,
		ParticipantID:            command.ParticipantID,
		ActorUserID:              command.ActorUserID,
		AuthorityEvidenceID:      command.AuthorityEvidenceID,
	}
	if replayed, found, err := c.replayIndividualEntryMutation(
		command.CommandID,
		entryActionRequestIndividual,
		payload,
	); err != nil {
		return IndividualEntryMutationOutcome{}, err
	} else if found {
		return replayed, nil
	}
	hash, _, err := c.checkCommand(
		command.CommandID,
		entryActionRequestIndividual,
		payload,
	)
	if err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	if command.ExpectedAggregateVersion != c.Version {
		return IndividualEntryMutationOutcome{}, &CompetitionStaleVersionError{
			CurrentAggregateVersion: c.Version,
		}
	}
	if c.Status != CompetitionStatusEnrolling ||
		c.ParticipantKind != ParticipantKindIndividual ||
		c.EnrollmentPolicy != EnrollmentPolicyOpen {
		return IndividualEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	if existingEntryID, exists := c.entryIDForParticipant(command.ParticipantID); exists &&
		existingEntryID != command.EntryID {
		return IndividualEntryMutationOutcome{}, ErrDuplicateParticipant
	}
	history := make([]EntryTransition, 0, 2)
	if previous, previousErr := c.EntryLifecycleSnapshot(command.EntryID); previousErr == nil {
		if previous.ParticipantID != command.ParticipantID ||
			previous.State != EntryLifecycleWithdrawn {
			return IndividualEntryMutationOutcome{}, ErrDuplicateParticipant
		}
		history = append(history, cloneEntryTransitions(previous.History)...)
	} else if !errors.Is(previousErr, ErrEntryNotFound) {
		return IndividualEntryMutationOutcome{}, previousErr
	}
	entry := Entry{
		ID:            command.EntryID,
		ParticipantID: command.ParticipantID,
		Kind:          ParticipantKindIndividual,
		Acceptance: EntryAcceptance{
			ActorUserID: command.ActorUserID,
			ActorRole:   "self",
			EvidenceID:  command.AuthorityEvidenceID,
			AcceptedAt:  now.UTC(),
		},
	}
	if err := c.validateEntry(entry); err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	required, err := c.Format.RequiredEntries()
	if err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	state := EntryLifecycleEnrolled
	position := uint16(0)
	if len(c.Entries) >= required {
		state = EntryLifecycleWaitlisted
		if len(c.Waitlist) >= int(^uint16(0)) {
			return IndividualEntryMutationOutcome{}, ErrCompetitionFull
		}
		c.Waitlist = append(c.Waitlist, cloneEntry(entry))
		position = uint16(len(c.Waitlist))
	} else {
		c.Entries = append(c.Entries, cloneEntry(entry))
	}
	fromState := EntryLifecycleState("")
	if len(history) > 0 {
		fromState = history[len(history)-1].ToState
	}
	history = append(history, EntryTransition{
		CommandID:           command.CommandID,
		ActorUserID:         command.ActorUserID,
		AuthorityEvidenceID: command.AuthorityEvidenceID,
		FromState:           fromState,
		ToState:             state,
		OccurredAt:          now.UTC(),
	})
	outcome := IndividualEntryMutationOutcome{
		Entry: EntryLifecycleSnapshot{
			EntryID:          entry.ID,
			ParticipantID:    entry.ParticipantID,
			Kind:             entry.Kind,
			State:            state,
			WaitlistPosition: position,
			History:          history,
		},
		AggregateVersion: c.Version + 1,
		ContentRevision:  c.Version + 1,
	}
	if err := c.recordCommand(command.CommandID, entryActionRequestIndividual, hash, outcome, now.UTC()); err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	return cloneIndividualEntryMutationOutcome(outcome), nil
}

func (c *Competition) withdrawIndividualEntry(
	command withdrawIndividualEntryCommand,
	now time.Time,
) (IndividualEntryMutationOutcome, error) {
	if c == nil ||
		command.EntryID == "" ||
		command.ParticipantID == "" ||
		command.ActorUserID == "" ||
		command.AuthorityEvidenceID == "" ||
		command.ExpectedAggregateVersion < 0 ||
		now.IsZero() {
		return IndividualEntryMutationOutcome{}, ErrInvalidCommand
	}
	payload := individualEntryCommandPayload{
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		EntryID:                  command.EntryID,
		ParticipantID:            command.ParticipantID,
		ActorUserID:              command.ActorUserID,
		AuthorityEvidenceID:      command.AuthorityEvidenceID,
	}
	if replayed, found, err := c.replayIndividualEntryMutation(
		command.CommandID,
		entryActionWithdrawIndividual,
		payload,
	); err != nil {
		return IndividualEntryMutationOutcome{}, err
	} else if found {
		return replayed, nil
	}
	hash, _, err := c.checkCommand(
		command.CommandID,
		entryActionWithdrawIndividual,
		payload,
	)
	if err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	if command.ExpectedAggregateVersion != c.Version {
		return IndividualEntryMutationOutcome{}, &CompetitionStaleVersionError{
			CurrentAggregateVersion: c.Version,
		}
	}
	if c.Status != CompetitionStatusEnrolling {
		return IndividualEntryMutationOutcome{}, ErrCompetitionNotEnrolling
	}
	previous, err := c.EntryLifecycleSnapshot(command.EntryID)
	if err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	if previous.ParticipantID != command.ParticipantID ||
		previous.State != EntryLifecycleEnrolled && previous.State != EntryLifecycleWaitlisted {
		return IndividualEntryMutationOutcome{}, ErrEntryNotFound
	}
	var withdrawn Entry
	var promoted *EntryLifecycleSnapshot
	if index := entryIndex(c.Entries, command.EntryID); index >= 0 {
		withdrawn = cloneEntry(c.Entries[index])
		var promotedEntry Entry
		var promotedPrevious EntryLifecycleSnapshot
		if len(c.Waitlist) > 0 {
			promotedEntry = cloneEntry(c.Waitlist[0])
			var promotedErr error
			promotedPrevious, promotedErr = c.EntryLifecycleSnapshot(promotedEntry.ID)
			if promotedErr != nil {
				return IndividualEntryMutationOutcome{}, promotedErr
			}
			promotedManaged, promotedManagedIndex, managedErr :=
				c.managedAttemptByEntryID(promotedEntry.ID)
			if managedErr != nil {
				return IndividualEntryMutationOutcome{}, managedErr
			}
			if promotedManagedIndex >= 0 &&
				(promotedManaged.State != ManagedEntryStateWaitlisted ||
					promotedManaged.AcceptedEntry == nil ||
					!entriesEqual(
						*promotedManaged.AcceptedEntry,
						promotedEntry,
					) ||
					len(promotedManaged.History) >=
						maxManagedTransitionsPerAttempt-1) {
				return IndividualEntryMutationOutcome{},
					ErrInvalidCompetition
			}
		}
		c.Entries = append(c.Entries[:index], c.Entries[index+1:]...)
		if promotedEntry.ID != "" {
			c.Waitlist = c.Waitlist[1:]
			c.Entries = append(c.Entries, promotedEntry)
			promotedHistory := append(
				cloneEntryTransitions(promotedPrevious.History),
				EntryTransition{
					CommandID:           command.CommandID,
					ActorUserID:         command.ActorUserID,
					AuthorityEvidenceID: command.AuthorityEvidenceID,
					FromState:           EntryLifecycleWaitlisted,
					ToState:             EntryLifecycleEnrolled,
					OccurredAt:          now.UTC(),
				},
			)
			promoted = &EntryLifecycleSnapshot{
				EntryID:       promotedEntry.ID,
				ParticipantID: promotedEntry.ParticipantID,
				Kind:          promotedEntry.Kind,
				State:         EntryLifecycleEnrolled,
				History:       promotedHistory,
			}
		}
	} else if index := entryIndex(c.Waitlist, command.EntryID); index >= 0 {
		withdrawn = cloneEntry(c.Waitlist[index])
		c.Waitlist = append(c.Waitlist[:index], c.Waitlist[index+1:]...)
	} else {
		return IndividualEntryMutationOutcome{}, ErrEntryNotFound
	}
	withdrawnHistory := append(
		cloneEntryTransitions(previous.History),
		EntryTransition{
			CommandID:           command.CommandID,
			ActorUserID:         command.ActorUserID,
			AuthorityEvidenceID: command.AuthorityEvidenceID,
			FromState:           previous.State,
			ToState:             EntryLifecycleWithdrawn,
			OccurredAt:          now.UTC(),
		},
	)
	outcome := IndividualEntryMutationOutcome{
		Entry: EntryLifecycleSnapshot{
			EntryID:       withdrawn.ID,
			ParticipantID: withdrawn.ParticipantID,
			Kind:          withdrawn.Kind,
			State:         EntryLifecycleWithdrawn,
			History:       withdrawnHistory,
		},
		Promoted:         promoted,
		AggregateVersion: c.Version + 1,
		ContentRevision:  c.Version + 1,
	}
	withdrawal := WithdrawalRecord{
		CommandID:     command.CommandID,
		EntrySnapshot: withdrawn,
		WithdrawnAt:   now.UTC(),
	}
	if previous.State == EntryLifecycleWaitlisted {
		withdrawal.WasWaitlisted = true
	}
	if promoted != nil {
		withdrawal.PromotedEntryID = promoted.EntryID
	}
	c.Withdrawals = append(c.Withdrawals, withdrawal)
	if err := c.recordCommand(command.CommandID, entryActionWithdrawIndividual, hash, outcome, now.UTC()); err != nil {
		return IndividualEntryMutationOutcome{}, err
	}
	return cloneIndividualEntryMutationOutcome(outcome), nil
}

func (c *Competition) EntryLifecycleSnapshot(entryID EntryID) (EntryLifecycleSnapshot, error) {
	if c == nil || entryID == "" {
		return EntryLifecycleSnapshot{}, ErrEntryNotFound
	}
	managed, err := c.managedEntryValidationProjection()
	if err != nil {
		return EntryLifecycleSnapshot{}, ErrInvalidCompetition
	}
	type identifiedCommand struct {
		id      string
		command ProcessedCommand
	}
	processed := make([]identifiedCommand, 0, len(c.ProcessedCommands))
	for commandID, command := range c.ProcessedCommands {
		processed = append(processed, identifiedCommand{
			id:      commandID,
			command: command,
		})
	}
	sort.Slice(processed, func(i, j int) bool {
		return processed[i].command.AggregateVersion <
			processed[j].command.AggregateVersion
	})
	var latest EntryLifecycleSnapshot
	var latestVersion int64
	for _, identified := range processed {
		command := identified.command
		switch command.Action {
		case entryActionRequestIndividual, entryActionWithdrawIndividual:
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(command.Outcome, &outcome); err != nil {
				return EntryLifecycleSnapshot{}, ErrInvalidCompetition
			}
			for _, candidate := range []*EntryLifecycleSnapshot{
				&outcome.Entry,
				outcome.Promoted,
			} {
				if candidate != nil &&
					candidate.EntryID == entryID &&
					outcome.AggregateVersion > latestVersion {
					latest = cloneEntryLifecycleSnapshot(*candidate)
					latestVersion = outcome.AggregateVersion
				}
			}
		case managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
			event, found, eventErr := managed.lifecycle.event(
				identified.id,
				entryID,
			)
			if eventErr != nil {
				return EntryLifecycleSnapshot{}, ErrInvalidCompetition
			}
			if !found {
				continue
			}
			if latestVersion == 0 {
				latest = EntryLifecycleSnapshot{
					EntryID:       event.entry.ID,
					ParticipantID: event.entry.ParticipantID,
					Kind:          event.entry.Kind,
				}
			}
			if latest.EntryID != event.entry.ID ||
				latest.ParticipantID != event.entry.ParticipantID ||
				latest.Kind != event.entry.Kind {
				return EntryLifecycleSnapshot{}, ErrInvalidCompetition
			}
			event.transition.FromState = latest.State
			latest.State = event.transition.ToState
			latest.History = append(latest.History, event.transition)
			latestVersion = command.AggregateVersion
		case "withdraw":
			if latestVersion == 0 {
				continue
			}
			withdrawal := withdrawalForCommand(c.Withdrawals, identified.id)
			if withdrawal == nil {
				continue
			}
			switch {
			case withdrawal.EntrySnapshot.ID == entryID:
				latest.State = EntryLifecycleWithdrawn
				latest.WaitlistPosition = 0
				latest.History = append(latest.History, EntryTransition{
					CommandID:  identified.id,
					FromState:  latest.History[len(latest.History)-1].ToState,
					ToState:    EntryLifecycleWithdrawn,
					OccurredAt: command.ProcessedAt,
				})
				latestVersion = command.AggregateVersion
			case withdrawal.PromotedEntryID == entryID:
				latest.State = EntryLifecycleEnrolled
				latest.WaitlistPosition = 0
				latest.History = append(latest.History, EntryTransition{
					CommandID:  identified.id,
					FromState:  EntryLifecycleWaitlisted,
					ToState:    EntryLifecycleEnrolled,
					OccurredAt: command.ProcessedAt,
				})
				latestVersion = command.AggregateVersion
			}
		case "enroll":
			if latestVersion == 0 {
				continue
			}
			entry := c.storedEntryByID(entryID)
			if entry == nil {
				continue
			}
			hash, err := commandPayloadHash("enroll", *entry)
			if err != nil || command.PayloadHash != hash {
				continue
			}
			var outcome EnrollOutcome
			if json.Unmarshal(command.Outcome, &outcome) != nil {
				return EntryLifecycleSnapshot{}, ErrInvalidCompetition
			}
			state := EntryLifecycleEnrolled
			if outcome.Waitlisted {
				state = EntryLifecycleWaitlisted
			}
			latest.ParticipantID = entry.ParticipantID
			latest.Kind = entry.Kind
			latest.State = state
			latest.History = append(latest.History, EntryTransition{
				CommandID:           identified.id,
				ActorUserID:         entry.Acceptance.ActorUserID,
				AuthorityEvidenceID: entry.Acceptance.EvidenceID,
				FromState:           latest.History[len(latest.History)-1].ToState,
				ToState:             state,
				OccurredAt:          command.ProcessedAt,
			})
			latestVersion = command.AggregateVersion
		}
	}
	if latestVersion > 0 {
		return c.withCurrentEntryPosition(latest)
	}
	return c.legacyEntryLifecycleSnapshot(entryID, managed.lifecycle)
}

type managedLifecycleEvent struct {
	entry      Entry
	transition EntryTransition
}

type managedLifecycleEventIndex map[string]map[EntryID]managedLifecycleEvent

type managedEntryValidationProjection struct {
	attempts  []ManagedEntryAttempt
	lifecycle managedLifecycleEventIndex
}

func (index managedLifecycleEventIndex) event(
	commandID string,
	entryID EntryID,
) (managedLifecycleEvent, bool, error) {
	byEntry := index[commandID]
	if byEntry == nil {
		return managedLifecycleEvent{}, false, nil
	}
	event, found := byEntry[entryID]
	return event, found, nil
}

func (c *Competition) managedEntryValidationProjection() (
	managedEntryValidationProjection,
	error,
) {
	attempts, err := c.managedEntryAttemptsSnapshot()
	if err != nil {
		return managedEntryValidationProjection{}, err
	}
	lifecycle, err := c.buildManagedLifecycleEventIndex()
	if err != nil {
		return managedEntryValidationProjection{}, err
	}
	return managedEntryValidationProjection{
		attempts:  attempts,
		lifecycle: lifecycle,
	}, nil
}

func (c *Competition) buildManagedLifecycleEventIndex() (
	managedLifecycleEventIndex,
	error,
) {
	type identifiedCommand struct {
		id        string
		processed ProcessedCommand
	}
	commands := make([]identifiedCommand, 0)
	for commandID, processed := range c.ProcessedCommands {
		if isManagedEntryAction(processed.Action) {
			commands = append(commands, identifiedCommand{
				id:        commandID,
				processed: processed,
			})
		}
	}
	sort.Slice(commands, func(left, right int) bool {
		return commands[left].processed.AggregateVersion <
			commands[right].processed.AggregateVersion
	})
	index := make(managedLifecycleEventIndex, len(commands))
	acceptedByEntry := make(map[EntryID]Entry)
	add := func(
		command identifiedCommand,
		entry Entry,
		audit ManagedEntryTransition,
		state ManagedEntryState,
		overrideWithAcceptance bool,
	) error {
		if entry.Kind != ParticipantKindIndividual {
			return nil
		}
		event, found, err := managedLifecycleEventFromReceipt(
			command.id,
			command.processed,
			entry,
			audit,
			state,
			overrideWithAcceptance,
		)
		if err != nil || !found {
			return err
		}
		if index[command.id] == nil {
			index[command.id] =
				make(map[EntryID]managedLifecycleEvent, 2)
		}
		if _, duplicate := index[command.id][entry.ID]; duplicate {
			return ErrInvalidCompetition
		}
		index[command.id][entry.ID] = event
		return nil
	}
	for _, command := range commands {
		var receipt managedEntryMutationReceipt
		if json.Unmarshal(command.processed.Outcome, &receipt) != nil ||
			receipt.Schema != managedEntryReceiptSchema {
			return nil, ErrInvalidCompetition
		}
		attempt := receipt.Attempt
		if attempt.Reset != nil {
			if attempt.Reset.AcceptedEntry == nil {
				delete(acceptedByEntry, attempt.EntryID)
			} else {
				acceptedByEntry[attempt.EntryID] =
					cloneEntry(*attempt.Reset.AcceptedEntry)
			}
		}
		if attempt.AcceptedEntry != nil {
			acceptedByEntry[attempt.EntryID] =
				cloneEntry(*attempt.AcceptedEntry)
		}
		if accepted, exists := acceptedByEntry[attempt.EntryID]; exists {
			if err := add(
				command,
				accepted,
				attempt.Transition,
				attempt.State,
				command.processed.Action !=
					managedEntryActionWithdraw,
			); err != nil {
				return nil, err
			}
		}
		if receipt.PromotedAttempt != nil {
			promotion := receipt.PromotedAttempt
			accepted, exists := acceptedByEntry[promotion.EntryID]
			if !exists {
				return nil, ErrInvalidCompetition
			}
			if err := add(
				command,
				accepted,
				promotion.Transition,
				ManagedEntryStateEnrolled,
				false,
			); err != nil {
				return nil, err
			}
		}
		if receipt.PromotedEntry != nil &&
			(receipt.PromotedAttempt == nil ||
				receipt.PromotedAttempt.EntryID !=
					receipt.PromotedEntry.ID) {
			if err := add(
				command,
				*receipt.PromotedEntry,
				attempt.Transition,
				ManagedEntryStateEnrolled,
				false,
			); err != nil {
				return nil, err
			}
		}
	}
	return index, nil
}

func managedLifecycleEventFromReceipt(
	commandID string,
	processed ProcessedCommand,
	entry Entry,
	audit ManagedEntryTransition,
	state ManagedEntryState,
	overrideWithAcceptance bool,
) (managedLifecycleEvent, bool, error) {
	event := managedLifecycleEvent{}
	event.entry = cloneEntry(entry)
	switch state {
	case ManagedEntryStateEnrolled:
		event.transition.ToState = EntryLifecycleEnrolled
	case ManagedEntryStateWaitlisted:
		event.transition.ToState = EntryLifecycleWaitlisted
	case ManagedEntryStateWithdrawn:
		event.transition.ToState = EntryLifecycleWithdrawn
	default:
		return managedLifecycleEvent{}, false, nil
	}
	if overrideWithAcceptance {
		audit.ActorUserID = event.entry.Acceptance.ActorUserID
		audit.AuthorityEvidenceID =
			event.entry.Acceptance.EvidenceID
	}
	if event.entry.Kind != ParticipantKindIndividual ||
		audit.ActorUserID == "" ||
		audit.AuthorityEvidenceID == "" {
		return managedLifecycleEvent{}, false, ErrInvalidCompetition
	}
	event.transition.CommandID = commandID
	event.transition.ActorUserID = audit.ActorUserID
	event.transition.AuthorityEvidenceID = audit.AuthorityEvidenceID
	event.transition.OccurredAt = processed.ProcessedAt
	return event, true, nil
}

func (c *Competition) withCurrentEntryPosition(
	snapshot EntryLifecycleSnapshot,
) (EntryLifecycleSnapshot, error) {
	switch snapshot.State {
	case EntryLifecycleEnrolled:
		if entryIndex(c.Entries, snapshot.EntryID) < 0 {
			return EntryLifecycleSnapshot{}, ErrInvalidCompetition
		}
		snapshot.WaitlistPosition = 0
	case EntryLifecycleWaitlisted:
		index := entryIndex(c.Waitlist, snapshot.EntryID)
		if index < 0 || index >= int(^uint16(0)) {
			return EntryLifecycleSnapshot{}, ErrInvalidCompetition
		}
		snapshot.WaitlistPosition = uint16(index + 1)
	case EntryLifecycleWithdrawn:
		if entryIndex(c.Waitlist, snapshot.EntryID) >= 0 ||
			len(snapshot.History) == 0 {
			return EntryLifecycleSnapshot{}, ErrInvalidCompetition
		}
		if index := entryIndex(c.Entries, snapshot.EntryID); index >= 0 {
			last := snapshot.History[len(snapshot.History)-1]
			withdrawal := withdrawalForCommand(
				c.Withdrawals,
				last.CommandID,
			)
			if withdrawal == nil || !withdrawal.PostLock ||
				!entriesEqual(
					c.Entries[index],
					withdrawal.EntrySnapshot,
				) {
				return EntryLifecycleSnapshot{},
					ErrInvalidCompetition
			}
		}
		snapshot.WaitlistPosition = 0
	default:
		return EntryLifecycleSnapshot{}, ErrInvalidCompetition
	}
	return snapshot, nil
}

func (c *Competition) entryIDForParticipant(
	participantID ParticipantID,
) (EntryID, bool) {
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, entry := range entries {
			if entry.ParticipantID == participantID {
				return entry.ID, true
			}
		}
	}
	for index := len(c.Withdrawals) - 1; index >= 0; index-- {
		entry := c.Withdrawals[index].EntrySnapshot
		if entry.ParticipantID == participantID {
			return entry.ID, true
		}
	}
	return "", false
}

func (c *Competition) legacyEntryLifecycleSnapshot(
	entryID EntryID,
	managed managedLifecycleEventIndex,
) (EntryLifecycleSnapshot, error) {
	var entry *Entry
	state := EntryLifecycleEnrolled
	position := uint16(0)
	if index := entryIndex(c.Entries, entryID); index >= 0 {
		candidate := cloneEntry(c.Entries[index])
		entry = &candidate
	} else if index := entryIndex(c.Waitlist, entryID); index >= 0 {
		candidate := cloneEntry(c.Waitlist[index])
		entry = &candidate
		state = EntryLifecycleWaitlisted
		position = uint16(index + 1)
	} else {
		for index := len(c.Withdrawals) - 1; index >= 0; index-- {
			if c.Withdrawals[index].EntrySnapshot.ID == entryID {
				candidate := cloneEntry(c.Withdrawals[index].EntrySnapshot)
				entry = &candidate
				state = EntryLifecycleWithdrawn
				break
			}
		}
	}
	if entry == nil {
		return EntryLifecycleSnapshot{}, ErrEntryNotFound
	}
	history := make([]EntryTransition, 0, 3)
	type versionedTransition struct {
		version    int64
		transition EntryTransition
	}
	var transitions []versionedTransition
	for commandID, processed := range c.ProcessedCommands {
		switch processed.Action {
		case "enroll":
			hash, err := commandPayloadHash("enroll", *entry)
			if err == nil && processed.PayloadHash == hash {
				var outcome EnrollOutcome
				if json.Unmarshal(processed.Outcome, &outcome) == nil {
					toState := EntryLifecycleEnrolled
					if outcome.Waitlisted {
						toState = EntryLifecycleWaitlisted
					}
					transitions = append(transitions, versionedTransition{
						version: processed.AggregateVersion,
						transition: EntryTransition{
							CommandID:           commandID,
							ActorUserID:         entry.Acceptance.ActorUserID,
							AuthorityEvidenceID: entry.Acceptance.EvidenceID,
							ToState:             toState,
							OccurredAt:          processed.ProcessedAt,
						},
					})
				}
			}
		case "withdraw":
			withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
			if withdrawal != nil && withdrawal.EntrySnapshot.ID == entryID {
				fromState := EntryLifecycleEnrolled
				if withdrawal.WasWaitlisted {
					fromState = EntryLifecycleWaitlisted
				}
				transitions = append(transitions, versionedTransition{
					version: processed.AggregateVersion,
					transition: EntryTransition{
						CommandID:  commandID,
						FromState:  fromState,
						ToState:    EntryLifecycleWithdrawn,
						OccurredAt: processed.ProcessedAt,
					},
				})
			}
			if withdrawal != nil && withdrawal.PromotedEntryID == entryID {
				transitions = append(transitions, versionedTransition{
					version: processed.AggregateVersion,
					transition: EntryTransition{
						CommandID:  commandID,
						FromState:  EntryLifecycleWaitlisted,
						ToState:    EntryLifecycleEnrolled,
						OccurredAt: processed.ProcessedAt,
					},
				})
			}
		case managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
			event, found, eventErr := managed.event(
				commandID,
				entryID,
			)
			if eventErr != nil {
				return EntryLifecycleSnapshot{}, ErrInvalidCompetition
			}
			if found &&
				event.entry.ParticipantID == entry.ParticipantID {
				transitions = append(transitions, versionedTransition{
					version:    processed.AggregateVersion,
					transition: event.transition,
				})
			}
		}
	}
	sort.Slice(transitions, func(i, j int) bool {
		return transitions[i].version < transitions[j].version
	})
	for _, transition := range transitions {
		history = append(history, transition.transition)
	}
	if len(history) == 0 {
		return EntryLifecycleSnapshot{}, ErrInvalidCompetition
	}
	return EntryLifecycleSnapshot{
		EntryID:          entry.ID,
		ParticipantID:    entry.ParticipantID,
		Kind:             entry.Kind,
		State:            state,
		WaitlistPosition: position,
		History:          history,
	}, nil
}

func (c *Competition) validateIndividualEntryMutationOutcome(
	commandID, action string,
	processed ProcessedCommand,
	raw json.RawMessage,
	managed managedLifecycleEventIndex,
) bool {
	var outcome IndividualEntryMutationOutcome
	if err := json.Unmarshal(raw, &outcome); err != nil ||
		outcome.Replayed ||
		outcome.AggregateVersion != processed.AggregateVersion ||
		outcome.ContentRevision != processed.AggregateVersion ||
		!validEntryLifecycleSnapshot(outcome.Entry) {
		return false
	}
	payloadHash, err := commandPayloadHash(
		action,
		individualEntryCommandPayload{
			ExpectedAggregateVersion: processed.PreviousAggregateVersion,
			EntryID:                  outcome.Entry.EntryID,
			ParticipantID:            outcome.Entry.ParticipantID,
			ActorUserID:              outcome.Entry.History[len(outcome.Entry.History)-1].ActorUserID,
			AuthorityEvidenceID: outcome.Entry.History[len(outcome.Entry.History)-1].
				AuthorityEvidenceID,
		},
	)
	if err != nil || processed.PayloadHash != payloadHash ||
		!c.validEntryLifecycleHistory(outcome.Entry, managed) ||
		!c.validCanonicalEntryLifecycleHistory(
			outcome.Entry,
			processed.AggregateVersion,
			managed,
		) {
		return false
	}
	last := outcome.Entry.History[len(outcome.Entry.History)-1]
	if last.CommandID != commandID ||
		!last.OccurredAt.Equal(processed.ProcessedAt) {
		return false
	}
	switch action {
	case entryActionRequestIndividual:
		return outcome.Promoted == nil &&
			(outcome.Entry.State == EntryLifecycleEnrolled ||
				outcome.Entry.State == EntryLifecycleWaitlisted) &&
			c.hasStoredEntryIdentity(
				outcome.Entry.EntryID,
				outcome.Entry.ParticipantID,
			) &&
			c.validLatestEntryLifecycleBinding(
				outcome.Entry,
				processed.AggregateVersion,
				managed,
			)
	case entryActionWithdrawIndividual:
		if outcome.Entry.State != EntryLifecycleWithdrawn ||
			len(outcome.Entry.History) < 2 ||
			(last.FromState != EntryLifecycleEnrolled &&
				last.FromState != EntryLifecycleWaitlisted) {
			return false
		}
		withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
		if withdrawal == nil ||
			withdrawal.EntrySnapshot.ID != outcome.Entry.EntryID ||
			withdrawal.EntrySnapshot.ParticipantID != outcome.Entry.ParticipantID ||
			withdrawal.WasWaitlisted !=
				(last.FromState == EntryLifecycleWaitlisted) ||
			!withdrawal.WithdrawnAt.Equal(processed.ProcessedAt) {
			return false
		}
		if outcome.Promoted == nil {
			return withdrawal.PromotedEntryID == "" &&
				c.validLatestEntryLifecycleBinding(
					outcome.Entry,
					processed.AggregateVersion,
					managed,
				)
		}
		if !validEntryLifecycleSnapshot(*outcome.Promoted) ||
			!c.validEntryLifecycleHistory(*outcome.Promoted, managed) ||
			!c.validCanonicalEntryLifecycleHistory(
				*outcome.Promoted,
				processed.AggregateVersion,
				managed,
			) ||
			outcome.Promoted.State != EntryLifecycleEnrolled ||
			!c.hasStoredEntryIdentity(
				outcome.Promoted.EntryID,
				outcome.Promoted.ParticipantID,
			) ||
			withdrawal.PromotedEntryID != outcome.Promoted.EntryID {
			return false
		}
		promotedLast := outcome.Promoted.History[len(outcome.Promoted.History)-1]
		return promotedLast.CommandID == commandID &&
			promotedLast.ActorUserID == last.ActorUserID &&
			promotedLast.AuthorityEvidenceID == last.AuthorityEvidenceID &&
			promotedLast.FromState == EntryLifecycleWaitlisted &&
			promotedLast.ToState == EntryLifecycleEnrolled &&
			promotedLast.OccurredAt.Equal(processed.ProcessedAt) &&
			c.validLatestEntryLifecycleBinding(
				outcome.Entry,
				processed.AggregateVersion,
				managed,
			) &&
			c.validLatestEntryLifecycleBinding(
				*outcome.Promoted,
				processed.AggregateVersion,
				managed,
			)
	default:
		return false
	}
}

func (c *Competition) validCanonicalEntryLifecycleHistory(
	snapshot EntryLifecycleSnapshot,
	throughVersion int64,
	managed managedLifecycleEventIndex,
) bool {
	type versionedTransition struct {
		version    int64
		transition EntryTransition
	}
	events := make([]versionedTransition, 0, len(snapshot.History))
	for commandID, processed := range c.ProcessedCommands {
		if processed.AggregateVersion > throughVersion {
			continue
		}
		switch processed.Action {
		case entryActionRequestIndividual, entryActionWithdrawIndividual:
			var outcome IndividualEntryMutationOutcome
			if json.Unmarshal(processed.Outcome, &outcome) != nil {
				return false
			}
			for _, candidate := range []*EntryLifecycleSnapshot{
				&outcome.Entry,
				outcome.Promoted,
			} {
				if candidate == nil ||
					candidate.EntryID != snapshot.EntryID ||
					candidate.ParticipantID != snapshot.ParticipantID ||
					len(candidate.History) == 0 {
					continue
				}
				last := candidate.History[len(candidate.History)-1]
				toState := candidate.State
				events = append(events, versionedTransition{
					version: processed.AggregateVersion,
					transition: EntryTransition{
						CommandID:           commandID,
						ActorUserID:         last.ActorUserID,
						AuthorityEvidenceID: last.AuthorityEvidenceID,
						ToState:             toState,
						OccurredAt:          processed.ProcessedAt,
					},
				})
			}
		case managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
			event, found, eventErr := managed.event(
				commandID,
				snapshot.EntryID,
			)
			if eventErr != nil {
				return false
			}
			if found &&
				event.entry.ParticipantID == snapshot.ParticipantID {
				events = append(events, versionedTransition{
					version:    processed.AggregateVersion,
					transition: event.transition,
				})
			}
		case "enroll":
			entry := c.entryForLegacyEnrollment(snapshot, processed)
			if entry == nil {
				continue
			}
			var outcome EnrollOutcome
			if json.Unmarshal(processed.Outcome, &outcome) != nil {
				return false
			}
			toState := EntryLifecycleEnrolled
			if outcome.Waitlisted {
				toState = EntryLifecycleWaitlisted
			}
			events = append(events, versionedTransition{
				version: processed.AggregateVersion,
				transition: EntryTransition{
					CommandID:           commandID,
					ActorUserID:         entry.Acceptance.ActorUserID,
					AuthorityEvidenceID: entry.Acceptance.EvidenceID,
					ToState:             toState,
					OccurredAt:          processed.ProcessedAt,
				},
			})
		case "withdraw":
			withdrawal := withdrawalForCommand(c.Withdrawals, commandID)
			if withdrawal == nil {
				continue
			}
			toState := EntryLifecycleState("")
			switch {
			case withdrawal.EntrySnapshot.ID == snapshot.EntryID &&
				withdrawal.EntrySnapshot.ParticipantID ==
					snapshot.ParticipantID:
				toState = EntryLifecycleWithdrawn
			case withdrawal.PromotedEntryID == snapshot.EntryID:
				toState = EntryLifecycleEnrolled
			}
			if toState != "" {
				events = append(events, versionedTransition{
					version: processed.AggregateVersion,
					transition: EntryTransition{
						CommandID:  commandID,
						ToState:    toState,
						OccurredAt: processed.ProcessedAt,
					},
				})
			}
		}
	}
	sort.Slice(events, func(i, j int) bool {
		return events[i].version < events[j].version
	})
	expected := make([]EntryTransition, len(events))
	state := EntryLifecycleState("")
	for index, event := range events {
		transition := event.transition
		transition.FromState = state
		expected[index] = transition
		state = transition.ToState
	}
	return state == snapshot.State &&
		slices.Equal(expected, snapshot.History)
}

func (c *Competition) entryForLegacyEnrollment(
	snapshot EntryLifecycleSnapshot,
	processed ProcessedCommand,
) *Entry {
	matches := func(entry Entry) *Entry {
		if entry.ID != snapshot.EntryID ||
			entry.ParticipantID != snapshot.ParticipantID {
			return nil
		}
		hash, err := commandPayloadHash("enroll", entry)
		if err != nil || processed.PayloadHash != hash {
			return nil
		}
		candidate := cloneEntry(entry)
		return &candidate
	}
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, entry := range entries {
			if candidate := matches(entry); candidate != nil {
				return candidate
			}
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if candidate := matches(withdrawal.EntrySnapshot); candidate != nil {
			return candidate
		}
	}
	return nil
}

func (c *Competition) validEntryLifecycleHistory(
	snapshot EntryLifecycleSnapshot,
	managed managedLifecycleEventIndex,
) bool {
	var previousVersion int64
	for _, transition := range snapshot.History {
		processed, exists := c.ProcessedCommands[transition.CommandID]
		if !exists ||
			!processed.ProcessedAt.Equal(transition.OccurredAt) ||
			processed.AggregateVersion <= previousVersion {
			return false
		}
		switch processed.Action {
		case "enroll", "withdraw",
			entryActionRequestIndividual, entryActionWithdrawIndividual,
			managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
		default:
			return false
		}
		switch processed.Action {
		case entryActionRequestIndividual:
			if transition.ActorUserID == "" ||
				transition.AuthorityEvidenceID == "" {
				return false
			}
			payloadHash, err := commandPayloadHash(
				entryActionRequestIndividual,
				individualEntryCommandPayload{
					ExpectedAggregateVersion: processed.PreviousAggregateVersion,
					EntryID:                  snapshot.EntryID,
					ParticipantID:            snapshot.ParticipantID,
					ActorUserID:              transition.ActorUserID,
					AuthorityEvidenceID:      transition.AuthorityEvidenceID,
				},
			)
			if err != nil || processed.PayloadHash != payloadHash ||
				!c.hasAcceptanceForTransition(snapshot, transition) {
				return false
			}
		case entryActionWithdrawIndividual:
			if transition.ActorUserID == "" ||
				transition.AuthorityEvidenceID == "" {
				return false
			}
			withdrawal := withdrawalForCommand(
				c.Withdrawals,
				transition.CommandID,
			)
			if withdrawal == nil {
				return false
			}
			entryID := snapshot.EntryID
			participantID := snapshot.ParticipantID
			if transition.FromState == EntryLifecycleWaitlisted &&
				transition.ToState == EntryLifecycleEnrolled {
				entryID = withdrawal.EntrySnapshot.ID
				participantID = withdrawal.EntrySnapshot.ParticipantID
			}
			payloadHash, err := commandPayloadHash(
				entryActionWithdrawIndividual,
				individualEntryCommandPayload{
					ExpectedAggregateVersion: processed.PreviousAggregateVersion,
					EntryID:                  entryID,
					ParticipantID:            participantID,
					ActorUserID:              transition.ActorUserID,
					AuthorityEvidenceID:      transition.AuthorityEvidenceID,
				},
			)
			if err != nil || processed.PayloadHash != payloadHash {
				return false
			}
		case managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
			event, found, eventErr := managed.event(
				transition.CommandID,
				snapshot.EntryID,
			)
			if eventErr != nil || !found ||
				event.entry.ParticipantID != snapshot.ParticipantID ||
				event.transition.ToState != transition.ToState ||
				event.transition.ActorUserID != transition.ActorUserID ||
				event.transition.AuthorityEvidenceID !=
					transition.AuthorityEvidenceID {
				return false
			}
			var receipt managedEntryMutationReceipt
			if json.Unmarshal(processed.Outcome, &receipt) != nil ||
				receipt.Schema != managedEntryReceiptSchema {
				return false
			}
			payloadHash, err := commandPayloadHash(
				processed.Action,
				managedMutationPayloadForReceipt(
					c.ID,
					processed.PreviousAggregateVersion,
					receipt,
				),
			)
			if err != nil || processed.PayloadHash != payloadHash {
				return false
			}
		case "enroll":
			entry := c.acceptanceEntryForTransition(snapshot, transition)
			if entry == nil {
				return false
			}
			payloadHash, err := commandPayloadHash("enroll", *entry)
			if err != nil || processed.PayloadHash != payloadHash {
				return false
			}
		case "withdraw":
			withdrawal := withdrawalForCommand(
				c.Withdrawals,
				transition.CommandID,
			)
			if withdrawal == nil {
				return false
			}
			switch {
			case transition.ToState == EntryLifecycleWithdrawn:
				if withdrawal.EntrySnapshot.ID != snapshot.EntryID ||
					withdrawal.EntrySnapshot.ParticipantID !=
						snapshot.ParticipantID {
					return false
				}
			case transition.FromState == EntryLifecycleWaitlisted &&
				transition.ToState == EntryLifecycleEnrolled:
				if withdrawal.PromotedEntryID != snapshot.EntryID {
					return false
				}
			default:
				return false
			}
			payloadHash, err := commandPayloadHash(
				"withdraw",
				withdrawal.EntrySnapshot.ID,
			)
			if err != nil || processed.PayloadHash != payloadHash {
				return false
			}
		}
		switch {
		case transition.ToState == EntryLifecycleWithdrawn:
			if processed.Action != "withdraw" &&
				processed.Action != entryActionWithdrawIndividual &&
				processed.Action != managedEntryActionWithdraw {
				return false
			}
		case transition.FromState == EntryLifecycleWaitlisted &&
			transition.ToState == EntryLifecycleEnrolled:
			if processed.Action != "withdraw" &&
				processed.Action != entryActionWithdrawIndividual &&
				processed.Action != managedEntryActionWithdraw {
				return false
			}
		default:
			if processed.Action != "enroll" &&
				processed.Action != entryActionRequestIndividual &&
				processed.Action != managedEntryActionRequest &&
				processed.Action != managedEntryActionAccept &&
				processed.Action != managedEntryActionApprove {
				return false
			}
		}
		previousVersion = processed.AggregateVersion
	}
	return true
}

func (c *Competition) hasAcceptanceForTransition(
	snapshot EntryLifecycleSnapshot,
	transition EntryTransition,
) bool {
	return c.acceptanceEntryForTransition(snapshot, transition) != nil
}

func (c *Competition) acceptanceEntryForTransition(
	snapshot EntryLifecycleSnapshot,
	transition EntryTransition,
) *Entry {
	matches := func(entry Entry) bool {
		return entry.ID == snapshot.EntryID &&
			entry.ParticipantID == snapshot.ParticipantID &&
			entry.Acceptance.ActorUserID == transition.ActorUserID &&
			entry.Acceptance.ActorRole == "self" &&
			entry.Acceptance.EvidenceID == transition.AuthorityEvidenceID &&
			entry.Acceptance.AcceptedAt.Equal(transition.OccurredAt)
	}
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, entry := range entries {
			if matches(entry) {
				candidate := cloneEntry(entry)
				return &candidate
			}
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if matches(withdrawal.EntrySnapshot) {
			candidate := cloneEntry(withdrawal.EntrySnapshot)
			return &candidate
		}
	}
	return nil
}

func (c *Competition) hasStoredEntryIdentity(
	entryID EntryID,
	participantID ParticipantID,
) bool {
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for _, entry := range entries {
			if entry.ID == entryID && entry.ParticipantID == participantID {
				return true
			}
		}
	}
	for _, withdrawal := range c.Withdrawals {
		if withdrawal.EntrySnapshot.ID == entryID &&
			withdrawal.EntrySnapshot.ParticipantID == participantID {
			return true
		}
	}
	return false
}

func (c *Competition) validLatestEntryLifecycleBinding(
	snapshot EntryLifecycleSnapshot,
	commandVersion int64,
	managed managedLifecycleEventIndex,
) bool {
	latestVersion := commandVersion
	for commandID, processed := range c.ProcessedCommands {
		if processed.AggregateVersion <= latestVersion {
			continue
		}
		switch processed.Action {
		case entryActionRequestIndividual, entryActionWithdrawIndividual:
			var outcome IndividualEntryMutationOutcome
			if json.Unmarshal(processed.Outcome, &outcome) != nil {
				return false
			}
			if outcome.Entry.EntryID == snapshot.EntryID ||
				outcome.Promoted != nil &&
					outcome.Promoted.EntryID == snapshot.EntryID {
				latestVersion = processed.AggregateVersion
			}
		case managedEntryActionRequest, managedEntryActionAccept,
			managedEntryActionApprove, managedEntryActionWithdraw:
			event, found, eventErr := managed.event(
				commandID,
				snapshot.EntryID,
			)
			if eventErr != nil {
				return false
			}
			if found &&
				event.entry.ParticipantID == snapshot.ParticipantID {
				latestVersion = processed.AggregateVersion
			}
		case "withdraw":
			withdrawal := withdrawalForCommand(
				c.Withdrawals,
				commandID,
			)
			if withdrawal != nil &&
				(withdrawal.EntrySnapshot.ID == snapshot.EntryID ||
					withdrawal.PromotedEntryID == snapshot.EntryID) {
				latestVersion = processed.AggregateVersion
			}
		case "enroll":
			if entry := c.storedEntryByID(snapshot.EntryID); entry != nil {
				hash, err := commandPayloadHash("enroll", *entry)
				if err == nil && processed.PayloadHash == hash {
					latestVersion = processed.AggregateVersion
				}
			}
		}
	}
	if latestVersion != commandVersion {
		return true
	}
	switch snapshot.State {
	case EntryLifecycleEnrolled:
		index := entryIndex(c.Entries, snapshot.EntryID)
		return index >= 0 &&
			c.Entries[index].ParticipantID == snapshot.ParticipantID
	case EntryLifecycleWaitlisted:
		index := entryIndex(c.Waitlist, snapshot.EntryID)
		return index >= 0 &&
			c.Waitlist[index].ParticipantID == snapshot.ParticipantID
	case EntryLifecycleWithdrawn:
		return entryIndex(c.Entries, snapshot.EntryID) < 0 &&
			entryIndex(c.Waitlist, snapshot.EntryID) < 0 &&
			c.hasStoredEntryIdentity(snapshot.EntryID, snapshot.ParticipantID)
	default:
		return false
	}
}

func (c *Competition) storedEntryByID(entryID EntryID) *Entry {
	for _, entries := range [][]Entry{c.Entries, c.Waitlist} {
		for index := range entries {
			if entries[index].ID == entryID {
				entry := cloneEntry(entries[index])
				return &entry
			}
		}
	}
	for index := len(c.Withdrawals) - 1; index >= 0; index-- {
		if c.Withdrawals[index].EntrySnapshot.ID == entryID {
			entry := cloneEntry(c.Withdrawals[index].EntrySnapshot)
			return &entry
		}
	}
	return nil
}

func validEntryLifecycleSnapshot(snapshot EntryLifecycleSnapshot) bool {
	if snapshot.EntryID == "" ||
		snapshot.ParticipantID == "" ||
		snapshot.Kind != ParticipantKindIndividual ||
		len(snapshot.History) == 0 {
		return false
	}
	switch snapshot.State {
	case EntryLifecycleEnrolled, EntryLifecycleWithdrawn:
		if snapshot.WaitlistPosition != 0 {
			return false
		}
	case EntryLifecycleWaitlisted:
		if snapshot.WaitlistPosition == 0 {
			return false
		}
	default:
		return false
	}
	expectedFrom := EntryLifecycleState("")
	for index, transition := range snapshot.History {
		if transition.CommandID == "" ||
			transition.OccurredAt.IsZero() ||
			transition.FromState != expectedFrom {
			return false
		}
		switch transition.ToState {
		case EntryLifecycleEnrolled, EntryLifecycleWaitlisted, EntryLifecycleWithdrawn:
		default:
			return false
		}
		if index == 0 {
			if transition.ToState != EntryLifecycleEnrolled &&
				transition.ToState != EntryLifecycleWaitlisted {
				return false
			}
		} else {
			switch {
			case transition.FromState == EntryLifecycleWithdrawn &&
				(transition.ToState == EntryLifecycleEnrolled ||
					transition.ToState == EntryLifecycleWaitlisted):
			case transition.FromState == EntryLifecycleWaitlisted &&
				(transition.ToState == EntryLifecycleEnrolled ||
					transition.ToState == EntryLifecycleWithdrawn):
			case transition.FromState == EntryLifecycleEnrolled &&
				transition.ToState == EntryLifecycleWithdrawn:
			default:
				return false
			}
		}
		expectedFrom = transition.ToState
	}
	return expectedFrom == snapshot.State
}

func cloneEntryTransitions(values []EntryTransition) []EntryTransition {
	return append([]EntryTransition(nil), values...)
}

func cloneEntryLifecycleSnapshot(snapshot EntryLifecycleSnapshot) EntryLifecycleSnapshot {
	snapshot.History = cloneEntryTransitions(snapshot.History)
	return snapshot
}

func cloneIndividualEntryMutationOutcome(
	outcome IndividualEntryMutationOutcome,
) IndividualEntryMutationOutcome {
	outcome.Entry = cloneEntryLifecycleSnapshot(outcome.Entry)
	if outcome.Promoted != nil {
		promoted := cloneEntryLifecycleSnapshot(*outcome.Promoted)
		outcome.Promoted = &promoted
	}
	return outcome
}
