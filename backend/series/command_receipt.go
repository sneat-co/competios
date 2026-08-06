package series

// ValidateCommandReceipt validates one authoritative aggregate receipt against
// the exact command binding that should have produced it. The fingerprint is
// owned here with the command algorithm: consumers must not duplicate or
// approximate it. ExpectedVersion, CreatorID and EditionID are therefore
// covered together with CommandID, action and every other command field.
func ValidateCommandReceipt(value *Series, action string, command Command) (Outcome, error) {
	if value == nil || action == "" || validateCommand(command) != nil {
		return Outcome{}, ErrInvalidCommand
	}
	receipt, found := value.Commands[command.CommandID]
	if !found {
		return Outcome{}, ErrInvalidCommand
	}
	fingerprint, err := commandFingerprint(action, command)
	if err != nil {
		return Outcome{}, err
	}
	if receipt.Action != action || receipt.Fingerprint != fingerprint || receipt.Outcome.CreatorID != command.CreatorID {
		return Outcome{}, ErrCommandConflict
	}
	return receipt.Outcome, nil
}
