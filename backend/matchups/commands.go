package matchups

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
	if commandID == "" {
		return "", nil, ErrInvalidCommand
	}
	encoded, err := json.Marshal(commandEnvelope{Action: action, Payload: payload})
	if err != nil {
		return "", nil, ErrInvalidCommand
	}
	sum := sha256.Sum256(encoded)
	hash = hex.EncodeToString(sum[:])
	if previous, ok := c.ProcessedCommands[commandID]; ok {
		if previous.Action != action || previous.PayloadHash != hash {
			return "", nil, ErrCommandConflict
		}
		return hash, &previous, nil
	}
	return hash, nil, nil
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
	c.Version++
	c.ProcessedCommands[commandID] = ProcessedCommand{
		Action:           action,
		PayloadHash:      hash,
		Outcome:          encodedOutcome,
		AggregateVersion: c.Version,
		ProcessedAt:      now,
	}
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
