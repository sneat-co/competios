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

func (c *Competition) checkReservedCommand(
	commandID, action string,
	payload any,
) (hash string, processed *ProcessedCommand, err error) {
	return c.checkRecordedCommand(commandID, action, payload)
}

func (c *Competition) checkRecordedCommand(
	commandID, action string,
	payload any,
) (hash string, processed *ProcessedCommand, err error) {
	if commandID == "" {
		return "", nil, ErrInvalidCommand
	}
	hash, err = commandPayloadHash(action, payload)
	if err != nil {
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

func commandPayloadHash(action string, payload any) (string, error) {
	encoded, err := json.Marshal(commandEnvelope{Action: action, Payload: payload})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func (c *Competition) checkNoPendingCommand(commandID string) error {
	for stageIndex := range c.Stages {
		for contestIndex := range c.Stages[stageIndex].Contests {
			contest := c.Stages[stageIndex].Contests[contestIndex]
			if contest.PendingScheduling != nil &&
				contest.PendingScheduling.CommandID == commandID {
				return ErrCommandConflict
			}
			if contest.PendingGameLaunch != nil &&
				contest.PendingGameLaunch.CommandID == commandID {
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
			if pending := contest.PendingGameLaunch; pending != nil &&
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

func (c *Competition) recordCommand(
	commandID, action, hash string,
	outcome any,
	now time.Time,
) error {
	encodedOutcome, err := json.Marshal(outcome)
	if err != nil {
		return ErrInvalidCommand
	}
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
		ProcessedAt:              now,
	}
	return nil
}

func (c *Competition) recordReservedCommand(
	commandID, action, hash string,
	outcome any,
	reservedAggregateVersion int64,
	now time.Time,
) error {
	if reservedAggregateVersion < 1 || reservedAggregateVersion > c.Version {
		return ErrInvalidCommand
	}
	if err := c.recordCommand(commandID, action, hash, outcome, now); err != nil {
		return err
	}
	processed := c.ProcessedCommands[commandID]
	processed.ReservedAggregateVersion = reservedAggregateVersion
	c.ProcessedCommands[commandID] = processed
	return nil
}

func replayOutcome[T any](processed *ProcessedCommand) (T, error) {
	var outcome T
	if processed == nil || len(processed.Outcome) == 0 {
		return outcome, ErrInvalidCommand
	}
	if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
		return outcome, ErrInvalidCommand
	}
	return outcome, nil
}
