package competios

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

type commandEnvelope struct {
	Action  string `json:"action"`
	Payload any    `json:"payload"`
}

// commandOutcome is the durable result of a command. A replay returns it marked.
type commandOutcome[T any] interface{ asReplayed() T }

func (o CreateCompetitionOutcome) asReplayed() CreateCompetitionOutcome { o.Replayed = true; return o }
func (o EnrollOutcome) asReplayed() EnrollOutcome                       { o.Replayed = true; return o }
func (o WithdrawalOutcome) asReplayed() WithdrawalOutcome               { o.Replayed = true; return o }
func (o LockEnrollmentOutcome) asReplayed() LockEnrollmentOutcome       { o.Replayed = true; return o }
func (o SchedulingOutcome) asReplayed() SchedulingOutcome               { o.Replayed = true; return o }
func (o LockLineupsOutcome) asReplayed() LockLineupsOutcome             { o.Replayed = true; return o }
func (o EventAcknowledgementOutcome) asReplayed() EventAcknowledgementOutcome {
	o.Replayed = true
	return o
}
func (o LaunchContestOutcome) asReplayed() LaunchContestOutcome     { o.Replayed = true; return o }
func (o AdjudicationOutcome) asReplayed() AdjudicationOutcome       { o.Replayed = true; return o }
func (o OrganiserResultOutcome) asReplayed() OrganiserResultOutcome { o.Replayed = true; return o }

// unfenced is the expected version of a command that accepts any version.
const unfenced int64 = -1

// startCommand returns the outcome of a command that has been processed, or
// the payload hash that the receipt of a new command needs.
func startCommand[T commandOutcome[T]](c *Competition, commandID, action string, payload any) (hash string, outcome T, replayed bool, err error) {
	hash, processed, err := c.checkCommand(commandID, action, payload)
	if err != nil || processed == nil {
		return hash, outcome, false, err
	}
	outcome, err = replayCommand[T](processed)
	return hash, outcome, true, err
}

// startCommandAtVersion is startCommand with a version fence for new commands.
// A replay comes first, so that a retry stays idempotent after later changes
// have advanced the Competition.
func startCommandAtVersion[T commandOutcome[T]](c *Competition, commandID, action string, payload any, expectedVersion int64) (hash string, outcome T, replayed bool, err error) {
	hash, outcome, replayed, err = startCommand[T](c, commandID, action, payload)
	if err == nil && !replayed && !c.allowsVersion(expectedVersion) {
		err = ErrCompetitionStaleVersion
	}
	return hash, outcome, replayed, err
}

// startReservedCommand is startCommand for a command that reserves a contest,
// calls a provider and then binds the answer.
func startReservedCommand[T commandOutcome[T]](c *Competition, commandID, action string, payload any, contestID ContestID) (hash string, outcome T, replayed bool, err error) {
	hash, processed, err := c.checkRecordedCommand(commandID, action, payload)
	if err != nil {
		return "", outcome, false, err
	}
	if processed == nil {
		return hash, outcome, false, c.checkPendingCommand(commandID, action, hash, contestID)
	}
	outcome, err = replayCommand[T](processed)
	return hash, outcome, true, err
}

func replayCommand[T commandOutcome[T]](processed *ProcessedCommand) (T, error) {
	outcome, err := replayOutcome[T](processed)
	if err != nil {
		return outcome, err
	}
	return outcome.asReplayed(), nil
}

func (c *Competition) allowsVersion(expectedVersion int64) bool {
	return expectedVersion == unfenced || expectedVersion > 0 && c.Version == expectedVersion
}

// allowsReservation reports whether nothing has changed since the expected
// version except the reservation itself.
func (c *Competition) allowsReservation(expectedVersion, reservedVersion int64) bool {
	return expectedVersion == unfenced || reservedVersion == expectedVersion+1 && c.Version == reservedVersion
}

func (c *Competition) checkCommand(
	commandID, action string,
	payload any,
) (hash string, processed *ProcessedCommand, err error) {
	hash, processed, err = c.checkRecordedCommand(commandID, action, payload)
	if err != nil || processed != nil {
		return hash, processed, err
	}
	if err := c.checkNoPendingCommand(commandID); err != nil {
		return "", nil, err
	}
	return hash, nil, nil
}

func (c *Competition) checkRecordedCommand(
	commandID, action string,
	payload any,
) (hash string, processed *ProcessedCommand, err error) {
	hash = commandPayloadHash(action, payload)
	if commandID == "" || hash == "" {
		return "", nil, ErrInvalidCommand
	}
	if previous, ok := c.ProcessedCommands[commandID]; ok {
		if previous.Action != action || previous.PayloadHash != hash {
			return "", nil, ErrCommandConflict
		}
		return hash, &previous, nil
	}
	return hash, nil, nil
}

// commandPayloadHash identifies the payload of a command. A payload without a
// JSON form has no hash; neither a command nor a receipt may have an empty one.
func commandPayloadHash(action string, payload any) string {
	encoded, err := json.Marshal(commandEnvelope{Action: action, Payload: payload})
	if err != nil {
		return ""
	}
	return sha256Hex(encoded)
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func (c *Competition) checkNoPendingCommand(commandID string) error {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := c.Stages[stageIndex].Contests[contestIndex]
			if contest.PendingScheduling != nil &&
				contest.PendingScheduling.CommandID == commandID {
				return ErrCommandConflict
			}
			if contest.PendingExecution != nil &&
				contest.PendingExecution.CommandID == commandID {
				return ErrCommandConflict
			}
		}
	}
	return nil
}

func (c *Competition) checkPendingCommand(
	commandID, action, payloadHash string,
	contestID ContestID,
) error {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := c.Stages[stageIndex].Contests[contestIndex]
			if pending := contest.PendingScheduling; pending != nil &&
				pending.CommandID == commandID {
				if action == "request-scheduling" &&
					contest.ID == contestID &&
					pending.PayloadHash == payloadHash {
					return nil
				}
				return ErrCommandConflict
			}
			if pending := contest.PendingExecution; pending != nil &&
				pending.CommandID == commandID {
				if action == "launch-contest" &&
					contest.ID == contestID &&
					pending.PayloadHash == payloadHash {
					return nil
				}
				return ErrCommandConflict
			}
		}
	}
	return nil
}

// recordCommand stores the receipt of a command. An outcome without a JSON
// form leaves the receipt empty, which Validate refuses.
func (c *Competition) recordCommand(
	commandID, action, hash string,
	outcome any,
	now time.Time,
) {
	c.recordReservedCommand(commandID, action, hash, outcome, 0, now)
}

func (c *Competition) recordReservedCommand(
	commandID, action, hash string,
	outcome any,
	reservedAggregateVersion int64,
	now time.Time,
) {
	encodedOutcome, _ := json.Marshal(outcome)
	if c.ProcessedCommands == nil {
		c.ProcessedCommands = make(map[string]ProcessedCommand)
	}
	previousVersion := c.Version
	c.Version++
	c.ProcessedCommands[commandID] = ProcessedCommand{
		Action:                   action,
		PayloadHash:              hash,
		Outcome:                  encodedOutcome,
		PreviousAggregateVersion: previousVersion,
		AggregateVersion:         c.Version,
		ReservedAggregateVersion: reservedAggregateVersion,
		ProcessedAt:              now,
	}
}

func replayOutcome[T any](processed *ProcessedCommand) (T, error) {
	var outcome T
	if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
		var none T
		return none, ErrInvalidCommand
	}
	return outcome, nil
}
