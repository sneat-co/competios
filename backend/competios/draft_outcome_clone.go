package competios

// CloneStartOrResumeDraftOutcome returns a response value that shares no
// receipt snapshot pointers with its source.
func CloneStartOrResumeDraftOutcome(outcome StartOrResumeDraftOutcome) StartOrResumeDraftOutcome {
	return outcome
}

// CloneDraftMutationOutcome returns a response value that shares no draft or
// competition snapshot pointers with its source.
func CloneDraftMutationOutcome(outcome DraftMutationOutcome) DraftMutationOutcome {
	return outcome
}

func CloneDraftSubmissionOutcome(outcome DraftSubmissionOutcome) DraftSubmissionOutcome {
	return outcome
}

func CloneDraftOutcomeSnapshot(snapshot *DraftOutcomeSnapshot) *DraftOutcomeSnapshot {
	return shallowCopy(snapshot)
}

func CloneCompetitionOutcomeSnapshot(snapshot *CompetitionOutcomeSnapshot) *CompetitionOutcomeSnapshot {
	return shallowCopy(snapshot)
}

// shallowCopy copies a value that holds no references of its own.
func shallowCopy[T any](value *T) *T {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}
