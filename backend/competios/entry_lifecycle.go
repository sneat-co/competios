package competios

import (
	"cmp"
	"errors"
	"slices"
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

// individualEntryCommand is what a person asks for their own entry.
type individualEntryCommand struct {
	CommandID                string
	ExpectedAggregateVersion int64
	EntryID                  EntryID
	ParticipantID            ParticipantID
	ActorUserID              string
	AuthorityEvidenceID      string
}

type (
	requestIndividualEntryCommand  individualEntryCommand
	withdrawIndividualEntryCommand individualEntryCommand
)

type individualEntryCommandPayload struct {
	ExpectedAggregateVersion int64         `json:"expectedAggregateVersion"`
	EntryID                  EntryID       `json:"entryID"`
	ParticipantID            ParticipantID `json:"participantID"`
	ActorUserID              string        `json:"actorUserID"`
	AuthorityEvidenceID      string        `json:"authorityEvidenceID"`
}

func (command individualEntryCommand) payload() individualEntryCommandPayload {
	return individualEntryCommandPayload{
		ExpectedAggregateVersion: command.ExpectedAggregateVersion,
		EntryID:                  command.EntryID,
		ParticipantID:            command.ParticipantID,
		ActorUserID:              command.ActorUserID,
		AuthorityEvidenceID:      command.AuthorityEvidenceID,
	}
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

// replayIndividualEntryMutation restores the authority evidence of the first
// attempt, because the authority issues new evidence for every retry.
func (c *Competition) replayIndividualEntryMutation(
	commandID, action string,
	payload individualEntryCommandPayload,
) (IndividualEntryMutationOutcome, bool, error) {
	processed, exists := c.ProcessedCommands[commandID]
	if !exists {
		return IndividualEntryMutationOutcome{}, false, nil
	}
	outcome, _ := replayOutcome[IndividualEntryMutationOutcome](&processed)
	payload.AuthorityEvidenceID = lastEntryTransition(outcome.Entry).AuthorityEvidenceID
	if processed.Action != action || processed.PayloadHash != commandPayloadHash(action, payload) {
		return IndividualEntryMutationOutcome{}, false, ErrCommandConflict
	}
	outcome.Replayed = true
	return outcome, true, nil
}

// startIndividualEntryMutation replays the command, or admits it and returns
// the payload hash that its receipt needs.
func (c *Competition) startIndividualEntryMutation(command individualEntryCommand, action string, now time.Time) (hash string, outcome IndividualEntryMutationOutcome, replayed bool, err error) {
	if command.EntryID == "" ||
		command.ParticipantID == "" ||
		command.ActorUserID == "" ||
		command.AuthorityEvidenceID == "" ||
		command.ExpectedAggregateVersion < 0 ||
		now.IsZero() {
		return "", outcome, false, ErrInvalidCommand
	}
	if outcome, replayed, err = c.replayIndividualEntryMutation(command.CommandID, action, command.payload()); err != nil || replayed {
		return "", outcome, replayed, err
	}
	if hash, _, err = c.checkCommand(command.CommandID, action, command.payload()); err != nil {
		return "", outcome, false, err
	}
	if command.ExpectedAggregateVersion != c.Version {
		return "", outcome, false, &CompetitionStaleVersionError{CurrentAggregateVersion: c.Version}
	}
	if c.Status != CompetitionStatusEnrolling {
		return "", outcome, false, ErrCompetitionNotEnrolling
	}
	return hash, outcome, false, nil
}

func (c *Competition) recordIndividualEntryMutation(command individualEntryCommand, action, hash string, entry EntryLifecycleSnapshot, promoted *EntryLifecycleSnapshot, now time.Time) IndividualEntryMutationOutcome {
	outcome := IndividualEntryMutationOutcome{
		Entry:            entry,
		Promoted:         promoted,
		AggregateVersion: c.Version + 1,
		ContentRevision:  c.Version + 1,
	}
	c.recordCommand(command.CommandID, action, hash, outcome, now)
	return outcome
}

func (c *Competition) requestIndividualEntry(
	request requestIndividualEntryCommand,
	now time.Time,
) (IndividualEntryMutationOutcome, error) {
	command := individualEntryCommand(request)
	hash, outcome, replayed, err := c.startIndividualEntryMutation(command, entryActionRequestIndividual, now)
	if err != nil || replayed {
		return outcome, err
	}
	if c.ParticipantKind != ParticipantKindPerson ||
		c.EnrollmentPolicy != EnrollmentPolicyOpen {
		return outcome, ErrCompetitionNotEnrolling
	}
	if existingEntryID, exists := c.entryIDForParticipant(command.ParticipantID); exists &&
		existingEntryID != command.EntryID {
		return outcome, ErrDuplicateParticipant
	}
	snapshot, err := c.EntryLifecycleSnapshot(command.EntryID)
	switch {
	case errors.Is(err, ErrEntryNotFound):
		snapshot = EntryLifecycleSnapshot{EntryID: command.EntryID, ParticipantID: command.ParticipantID, Kind: ParticipantKindPerson}
	case err != nil:
		return outcome, err
	case snapshot.ParticipantID != command.ParticipantID || snapshot.State != EntryLifecycleWithdrawn:
		return outcome, ErrDuplicateParticipant
	}
	position, err := c.placeEntry(Entry{
		ID:            command.EntryID,
		ParticipantID: command.ParticipantID,
		Kind:          ParticipantKindPerson,
		Acceptance: EntryAcceptance{
			ActorUserID: command.ActorUserID,
			ActorRole:   "self",
			EvidenceID:  command.AuthorityEvidenceID,
			AcceptedAt:  now.UTC(),
		},
	})
	if err != nil {
		return outcome, err
	}
	state := EntryLifecycleEnrolled
	if position > 0 {
		state = EntryLifecycleWaitlisted
	}
	snapshot = snapshot.moved(command, state, now.UTC())
	snapshot.WaitlistPosition = position
	return c.recordIndividualEntryMutation(command, entryActionRequestIndividual, hash, snapshot, nil, now.UTC()), nil
}

func (c *Competition) withdrawIndividualEntry(
	request withdrawIndividualEntryCommand,
	now time.Time,
) (IndividualEntryMutationOutcome, error) {
	command := individualEntryCommand(request)
	hash, outcome, replayed, err := c.startIndividualEntryMutation(command, entryActionWithdrawIndividual, now)
	if err != nil || replayed {
		return outcome, err
	}
	timelines, err := c.entryTimelines()
	if err != nil {
		return outcome, err
	}
	snapshot, err := c.entrySnapshot(timelines, command.EntryID)
	if err != nil {
		return outcome, err
	}
	if snapshot.ParticipantID != command.ParticipantID {
		return outcome, ErrEntryNotFound
	}
	next := c.withOwnEntryCollections()
	withdrawal, err := next.removeEntry(command.CommandID, command.EntryID, now.UTC())
	if err != nil {
		return outcome, err
	}
	var promoted *EntryLifecycleSnapshot
	if withdrawal.PromotedEntryID != "" {
		waiting, err := c.entrySnapshot(timelines, withdrawal.PromotedEntryID)
		if err != nil {
			return outcome, err
		}
		waiting = waiting.moved(command, EntryLifecycleEnrolled, now.UTC())
		promoted = &waiting
	}
	*c = *next
	return c.recordIndividualEntryMutation(
		command, entryActionWithdrawIndividual, hash,
		snapshot.moved(command, EntryLifecycleWithdrawn, now.UTC()), promoted, now.UTC(),
	), nil
}

// moved returns the snapshot after one more transition out of the waitlist or
// into a place.
func (snapshot EntryLifecycleSnapshot) moved(command individualEntryCommand, state EntryLifecycleState, at time.Time) EntryLifecycleSnapshot {
	snapshot.History = append(cloneEntryTransitions(snapshot.History), EntryTransition{
		CommandID:           command.CommandID,
		ActorUserID:         command.ActorUserID,
		AuthorityEvidenceID: command.AuthorityEvidenceID,
		FromState:           snapshot.State,
		ToState:             state,
		OccurredAt:          at,
	})
	snapshot.State = state
	snapshot.WaitlistPosition = 0
	return snapshot
}

func lastEntryTransition(snapshot EntryLifecycleSnapshot) EntryTransition {
	if len(snapshot.History) == 0 {
		return EntryTransition{}
	}
	return snapshot.History[len(snapshot.History)-1]
}

// EntryLifecycleSnapshot returns the state and the history of an entry as the
// command ledger proves them.
func (c *Competition) EntryLifecycleSnapshot(entryID EntryID) (EntryLifecycleSnapshot, error) {
	timelines, err := c.entryTimelines()
	if err != nil {
		return EntryLifecycleSnapshot{}, err
	}
	return c.entrySnapshot(timelines, entryID)
}

func (c *Competition) entrySnapshot(timelines entryTimelines, entryID EntryID) (EntryLifecycleSnapshot, error) {
	entry := c.storedEntryByID(entryID)
	if entry == nil {
		return EntryLifecycleSnapshot{}, ErrEntryNotFound
	}
	snapshot := EntryLifecycleSnapshot{
		EntryID:       entry.ID,
		ParticipantID: entry.ParticipantID,
		Kind:          entry.Kind,
		History:       timelines.history(entryIdentity{entry.ID, entry.ParticipantID}, c.Version),
	}
	if len(snapshot.History) == 0 {
		return EntryLifecycleSnapshot{}, ErrInvalidCompetition
	}
	snapshot.State = lastEntryTransition(snapshot).ToState
	if snapshot.State == EntryLifecycleWaitlisted {
		snapshot.WaitlistPosition = uint16(entryIndex(c.Waitlist, entryID) + 1)
	}
	return snapshot, nil
}

// recordedCommand is a processed command with its ID.
type recordedCommand struct {
	id string
	ProcessedCommand
}

// commandsInOrder returns the command ledger in the order of its versions.
func (c *Competition) commandsInOrder() []recordedCommand {
	commands := make([]recordedCommand, 0, len(c.ProcessedCommands))
	for commandID, processed := range c.ProcessedCommands {
		commands = append(commands, recordedCommand{commandID, processed})
	}
	slices.SortFunc(commands, func(left, right recordedCommand) int {
		return cmp.Or(cmp.Compare(left.AggregateVersion, right.AggregateVersion), cmp.Compare(left.id, right.id))
	})
	return commands
}

type entryIdentity struct {
	entryID       EntryID
	participantID ParticipantID
}

type entryEvent struct {
	version    int64
	transition EntryTransition
}

// entryTimelines holds the lifecycle events of every entry, whichever of the
// released, individual and managed commands caused them. It is the only place
// that derives entry history, so a snapshot can never disagree with Validate.
type entryTimelines map[entryIdentity][]entryEvent

func (timelines entryTimelines) add(identity entryIdentity, command recordedCommand, actorUserID, evidenceID string, state EntryLifecycleState) {
	events := timelines[identity]
	transition := EntryTransition{
		CommandID:           command.id,
		ActorUserID:         actorUserID,
		AuthorityEvidenceID: evidenceID,
		ToState:             state,
		OccurredAt:          command.ProcessedAt,
	}
	if len(events) > 0 {
		transition.FromState = events[len(events)-1].transition.ToState
	}
	timelines[identity] = append(events, entryEvent{command.AggregateVersion, transition})
}

// history returns the transitions of an entry up to a version.
func (timelines entryTimelines) history(identity entryIdentity, through int64) []EntryTransition {
	var history []EntryTransition
	for _, event := range timelines[identity] {
		if event.version <= through {
			history = append(history, event.transition)
		}
	}
	return history
}

func (timelines entryTimelines) changedAfter(identity entryIdentity, version int64) bool {
	events := timelines[identity]
	return len(events) > 0 && events[len(events)-1].version > version
}

func (c *Competition) entryTimelines() (entryTimelines, error) {
	commands := c.commandsInOrder()
	managed, err := c.managedEntryLedger(commands)
	if err != nil {
		return nil, err
	}
	return c.entryTimelinesOf(commands, managed), nil
}

// entryTimelinesOf reads the outcomes of a ledger. An outcome that does not
// decode has no events; Validate refuses its command.
func (c *Competition) entryTimelinesOf(commands []recordedCommand, managed managedEntryLedger) entryTimelines {
	timelines := make(entryTimelines)
	enrolled := c.enrolledEntries()
	for _, command := range commands {
		switch command.Action {
		case "enroll":
			// A corrected roster no longer matches the payload of its enrolment.
			if entry, known := enrolled[command.PayloadHash]; known {
				outcome, _ := replayOutcome[EnrollOutcome](&command.ProcessedCommand)
				state := EntryLifecycleEnrolled
				if outcome.Waitlisted {
					state = EntryLifecycleWaitlisted
				}
				timelines.add(entryIdentity{entry.ID, entry.ParticipantID}, command, entry.Acceptance.ActorUserID, entry.Acceptance.EvidenceID, state)
			}
		case "withdraw":
			if withdrawal := withdrawalForCommand(c.Withdrawals, command.id); withdrawal != nil {
				entry := withdrawal.EntrySnapshot
				timelines.add(entryIdentity{entry.ID, entry.ParticipantID}, command, "", "", EntryLifecycleWithdrawn)
				if promoted := c.storedEntryByID(withdrawal.PromotedEntryID); promoted != nil {
					timelines.add(entryIdentity{promoted.ID, promoted.ParticipantID}, command, "", "", EntryLifecycleEnrolled)
				}
			}
		case entryActionRequestIndividual, entryActionWithdrawIndividual:
			outcome, _ := replayOutcome[IndividualEntryMutationOutcome](&command.ProcessedCommand)
			snapshots := []EntryLifecycleSnapshot{outcome.Entry}
			if outcome.Promoted != nil {
				snapshots = append(snapshots, *outcome.Promoted)
			}
			for _, snapshot := range snapshots {
				last := lastEntryTransition(snapshot)
				timelines.add(entryIdentity{snapshot.EntryID, snapshot.ParticipantID}, command, last.ActorUserID, last.AuthorityEvidenceID, snapshot.State)
			}
		default:
			if outcome, isManaged := managed.outcomes[command.id]; isManaged {
				timelines.addManaged(command, outcome)
			}
		}
	}
	return timelines
}

// addManaged adds what a managed command did to accepted personal entries. A
// place, unlike a withdrawal, is attributed to the person who accepted it.
func (timelines entryTimelines) addManaged(command recordedCommand, outcome ManagedEntryMutationOutcome) {
	states := map[ManagedEntryState]EntryLifecycleState{
		ManagedEntryStateEnrolled:   EntryLifecycleEnrolled,
		ManagedEntryStateWaitlisted: EntryLifecycleWaitlisted,
		ManagedEntryStateWithdrawn:  EntryLifecycleWithdrawn,
	}
	last := outcome.Attempt.History[len(outcome.Attempt.History)-1]
	entry := outcome.Attempt.AcceptedEntry
	if state, visible := states[outcome.Attempt.State]; visible && entry != nil && entry.Kind == ParticipantKindPerson {
		actorUserID, evidenceID := last.ActorUserID, last.AuthorityEvidenceID
		if command.Action != managedEntryActionWithdraw {
			actorUserID, evidenceID = entry.Acceptance.ActorUserID, entry.Acceptance.EvidenceID
		}
		timelines.add(entryIdentity{entry.ID, entry.ParticipantID}, command, actorUserID, evidenceID, state)
	}
	if promoted := outcome.PromotedEntry; promoted != nil && promoted.Kind == ParticipantKindPerson {
		timelines.add(entryIdentity{promoted.ID, promoted.ParticipantID}, command, last.ActorUserID, last.AuthorityEvidenceID, EntryLifecycleEnrolled)
	}
}

// storedEntries returns every entry that the Competition remembers: current
// ones first, then the withdrawn ones, latest first.
func (c *Competition) storedEntries() []Entry {
	entries := slices.Concat(c.Entries, c.Waitlist)
	for _, withdrawal := range slices.Backward(c.Withdrawals) {
		entries = append(entries, withdrawal.EntrySnapshot)
	}
	return entries
}

func (c *Competition) findStoredEntry(matches func(Entry) bool) *Entry {
	entries := c.storedEntries()
	index := slices.IndexFunc(entries, matches)
	if index < 0 {
		return nil
	}
	entry := cloneEntry(entries[index])
	return &entry
}

func (c *Competition) storedEntryByID(entryID EntryID) *Entry {
	return c.findStoredEntry(func(entry Entry) bool { return entry.ID == entryID })
}

func (c *Competition) entryIDForParticipant(
	participantID ParticipantID,
) (EntryID, bool) {
	entry := c.findStoredEntry(func(entry Entry) bool { return entry.ParticipantID == participantID })
	if entry == nil {
		return "", false
	}
	return entry.ID, true
}

// enrolledEntries maps the payload hash of a released enrolment to its entry.
// A post-lock withdrawal marks the stored entry after its enrolment was
// recorded, so the entry counts without that mark too.
func (c *Competition) enrolledEntries() map[string]Entry {
	enrolled := make(map[string]Entry)
	for _, entry := range c.storedEntries() {
		entry.WithdrawnAt = time.Time{}
		enrolled[commandPayloadHash("enroll", entry)] = entry
	}
	return enrolled
}

func (c *Competition) validateIndividualEntryMutationOutcome(
	command recordedCommand,
	timelines entryTimelines,
) bool {
	outcome, err := replayOutcome[IndividualEntryMutationOutcome](&command.ProcessedCommand)
	last := lastEntryTransition(outcome.Entry)
	if err != nil ||
		outcome.Replayed ||
		outcome.AggregateVersion != command.AggregateVersion ||
		outcome.ContentRevision != command.AggregateVersion ||
		last.ActorUserID == "" ||
		last.AuthorityEvidenceID == "" ||
		!c.validIndividualEntrySnapshot(outcome.Entry, command, timelines) ||
		command.PayloadHash != commandPayloadHash(command.Action, individualEntryCommandPayload{
			ExpectedAggregateVersion: command.PreviousAggregateVersion,
			EntryID:                  outcome.Entry.EntryID,
			ParticipantID:            outcome.Entry.ParticipantID,
			ActorUserID:              last.ActorUserID,
			AuthorityEvidenceID:      last.AuthorityEvidenceID,
		}) {
		return false
	}
	if command.Action == entryActionRequestIndividual {
		return outcome.Promoted == nil && outcome.Entry.State != EntryLifecycleWithdrawn
	}
	withdrawal := withdrawalForCommand(c.Withdrawals, command.id)
	if withdrawal == nil ||
		outcome.Entry.State != EntryLifecycleWithdrawn ||
		withdrawal.EntrySnapshot.ID != outcome.Entry.EntryID ||
		withdrawal.EntrySnapshot.ParticipantID != outcome.Entry.ParticipantID ||
		withdrawal.WasWaitlisted != (last.FromState == EntryLifecycleWaitlisted) ||
		!withdrawal.WithdrawnAt.Equal(command.ProcessedAt) {
		return false
	}
	if outcome.Promoted == nil {
		return withdrawal.PromotedEntryID == ""
	}
	promoted := lastEntryTransition(*outcome.Promoted)
	return withdrawal.PromotedEntryID == outcome.Promoted.EntryID &&
		c.validIndividualEntrySnapshot(*outcome.Promoted, command, timelines) &&
		promoted.FromState == EntryLifecycleWaitlisted &&
		promoted.ToState == EntryLifecycleEnrolled &&
		promoted.ActorUserID == last.ActorUserID &&
		promoted.AuthorityEvidenceID == last.AuthorityEvidenceID
}

// validIndividualEntrySnapshot checks a recorded snapshot against the ledger.
// Until the entry changes again, its state must also be the live one.
func (c *Competition) validIndividualEntrySnapshot(
	snapshot EntryLifecycleSnapshot,
	command recordedCommand,
	timelines entryTimelines,
) bool {
	identity := entryIdentity{snapshot.EntryID, snapshot.ParticipantID}
	return snapshot.EntryID != "" &&
		snapshot.ParticipantID != "" &&
		snapshot.Kind == ParticipantKindPerson &&
		snapshot.State == lastEntryTransition(snapshot).ToState &&
		(snapshot.WaitlistPosition != 0) == (snapshot.State == EntryLifecycleWaitlisted) &&
		slices.EqualFunc(snapshot.History, timelines.history(identity, command.AggregateVersion), func(recorded, proved EntryTransition) bool {
			sameInstant := recorded.OccurredAt.Equal(proved.OccurredAt)
			recorded.OccurredAt = proved.OccurredAt
			return sameInstant && recorded == proved &&
				validEntryTransition(recorded.FromState, recorded.ToState) &&
				c.acceptedForTransition(snapshot, recorded)
		}) &&
		(timelines.changedAfter(identity, command.AggregateVersion) || c.entryIsNow(identity, snapshot.State))
}

func validEntryTransition(from, to EntryLifecycleState) bool {
	switch from {
	case "", EntryLifecycleWithdrawn:
		return to == EntryLifecycleEnrolled || to == EntryLifecycleWaitlisted
	case EntryLifecycleWaitlisted:
		return to == EntryLifecycleEnrolled || to == EntryLifecycleWithdrawn
	default:
		return to == EntryLifecycleWithdrawn
	}
}

// acceptedForTransition requires that a person's own acceptance stands behind
// every request and enrolment in an individual history.
func (c *Competition) acceptedForTransition(
	snapshot EntryLifecycleSnapshot,
	transition EntryTransition,
) bool {
	action := c.ProcessedCommands[transition.CommandID].Action
	return action != entryActionRequestIndividual && action != "enroll" ||
		c.findStoredEntry(func(entry Entry) bool {
			return entry.ID == snapshot.EntryID &&
				entry.ParticipantID == snapshot.ParticipantID &&
				entry.Acceptance.ActorUserID == transition.ActorUserID &&
				entry.Acceptance.ActorRole == "self" &&
				entry.Acceptance.EvidenceID == transition.AuthorityEvidenceID &&
				entry.Acceptance.AcceptedAt.Equal(transition.OccurredAt)
		}) != nil
}

func (c *Competition) entryIsNow(identity entryIdentity, state EntryLifecycleState) bool {
	isIn := func(entries []Entry) bool {
		index := entryIndex(entries, identity.entryID)
		return index >= 0 && entries[index].ParticipantID == identity.participantID
	}
	enrolled, waitlisted := isIn(c.Entries), isIn(c.Waitlist)
	return enrolled == (state == EntryLifecycleEnrolled) && waitlisted == (state == EntryLifecycleWaitlisted)
}

func cloneEntryTransitions(values []EntryTransition) []EntryTransition {
	return append([]EntryTransition(nil), values...)
}
