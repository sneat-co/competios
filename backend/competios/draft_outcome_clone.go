package competios

// CloneStartOrResumeDraftOutcome returns a response value that shares no
// receipt snapshot pointers with its source.
func CloneStartOrResumeDraftOutcome(outcome StartOrResumeDraftOutcome) StartOrResumeDraftOutcome {
	return StartOrResumeDraftOutcome{
		Replayed:         outcome.Replayed,
		DraftID:          outcome.DraftID,
		AggregateVersion: outcome.AggregateVersion,
		ContentRevision:  outcome.ContentRevision,
		ExpiresAt:        outcome.ExpiresAt,
	}
}

// CloneDraftMutationOutcome returns a response value that shares no draft or
// competition snapshot pointers with its source.
func CloneDraftMutationOutcome(outcome DraftMutationOutcome) DraftMutationOutcome {
	return DraftMutationOutcome{
		Replayed:         outcome.Replayed,
		DraftID:          outcome.DraftID,
		State:            outcome.State,
		CompetitionID:    outcome.CompetitionID,
		AggregateVersion: outcome.AggregateVersion,
		ContentRevision:  outcome.ContentRevision,
		ExpiresAt:        outcome.ExpiresAt,
	}
}

func CloneDraftSubmissionOutcome(outcome DraftSubmissionOutcome) DraftSubmissionOutcome {
	return DraftSubmissionOutcome{
		Replayed:      outcome.Replayed,
		Draft:         CloneDraftMutationOutcome(outcome.Draft),
		CompetitionID: outcome.CompetitionID,
	}
}

func CloneDraftOutcomeSnapshot(snapshot *DraftOutcomeSnapshot) *DraftOutcomeSnapshot {
	if snapshot == nil {
		return nil
	}
	return &DraftOutcomeSnapshot{
		DraftID:          snapshot.DraftID,
		OwnerKind:        snapshot.OwnerKind,
		OwnerSpaceID:     snapshot.OwnerSpaceID,
		OwnerContextRef:  snapshot.OwnerContextRef,
		GameID:           snapshot.GameID,
		RulesetVersion:   snapshot.RulesetVersion,
		Content:          cloneDraftContent(snapshot.Content),
		State:            snapshot.State,
		CompetitionID:    snapshot.CompetitionID,
		AggregateVersion: snapshot.AggregateVersion,
		ContentRevision:  snapshot.ContentRevision,
		CreatedAt:        snapshot.CreatedAt,
		LastMutation:     snapshot.LastMutation,
		ExpiresAt:        snapshot.ExpiresAt,
	}
}

func CloneCompetitionOutcomeSnapshot(snapshot *CompetitionOutcomeSnapshot) *CompetitionOutcomeSnapshot {
	if snapshot == nil {
		return nil
	}
	return &CompetitionOutcomeSnapshot{
		CompetitionID:    snapshot.CompetitionID,
		OwnerSpaceID:     snapshot.OwnerSpaceID,
		AggregateVersion: snapshot.AggregateVersion,
		State:            snapshot.State,
		Title:            snapshot.Title,
		GameID:           snapshot.GameID,
		RulesetVersion:   snapshot.RulesetVersion,
		ParticipantKind:  snapshot.ParticipantKind,
		Visibility:       snapshot.Visibility,
		EnrollmentPolicy: snapshot.EnrollmentPolicy,
		Format: Format{
			Kind:                 snapshot.Format.Kind,
			KnockoutRounds:       snapshot.Format.KnockoutRounds,
			AllowQualifierFanout: snapshot.Format.AllowQualifierFanout,
		},
		EnrolledCount:   snapshot.EnrolledCount,
		WaitlistedCount: snapshot.WaitlistedCount,
	}
}

func cloneDraftContent(content DraftContent) DraftContent {
	return DraftContent{
		Title:            content.Title,
		ParticipantKind:  content.ParticipantKind,
		Visibility:       content.Visibility,
		EnrollmentPolicy: content.EnrollmentPolicy,
		Format: Format{
			Kind:                 content.Format.Kind,
			KnockoutRounds:       content.Format.KnockoutRounds,
			AllowQualifierFanout: content.Format.AllowQualifierFanout,
		},
		RosterPolicy: RosterPolicy{
			MinTeamMembers: content.RosterPolicy.MinTeamMembers,
			MaxTeamMembers: content.RosterPolicy.MaxTeamMembers,
		},
		SeedingPolicy:    content.SeedingPolicy,
		SchedulingPolicy: content.SchedulingPolicy,
		EconomicMode:     content.EconomicMode,
	}
}
