package competios

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func newOpenIndividualCompetition(t *testing.T) *Competition {
	t.Helper()
	competition := newTestCompetition(t, ParticipantKindPerson, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	competition.EnrollmentPolicy = EnrollmentPolicyOpen
	return competition
}

func requestIndividual(
	t *testing.T,
	competition *Competition,
	index int,
	now time.Time,
) IndividualEntryMutationOutcome {
	t.Helper()
	suffix := fmt.Sprintf("%d", index)
	outcome, err := competition.requestIndividualEntry(
		requestIndividualEntryCommand{
			CommandID:                "request-entry-" + suffix,
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  EntryID("entry-" + suffix),
			ParticipantID:            ParticipantID("participant-" + suffix),
			ActorUserID:              "user-" + suffix,
			AuthorityEvidenceID:      "evidence-" + suffix,
		},
		now,
	)
	if err != nil {
		t.Fatalf("request individual %d: %v", index, err)
	}
	return outcome
}

func TestRequestIndividualEntryEnrolsWaitlistsAndReplaysHistoricalOutcome(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	second := requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	if first.Entry.State != EntryLifecycleEnrolled ||
		second.Entry.State != EntryLifecycleEnrolled ||
		third.Entry.State != EntryLifecycleWaitlisted ||
		third.Entry.WaitlistPosition != 1 ||
		len(competition.Entries) != 2 ||
		len(competition.Waitlist) != 1 {
		t.Fatalf("placement outcomes = %#v / %#v / %#v", first, second, third)
	}
	before, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := competition.requestIndividualEntry(
		requestIndividualEntryCommand{
			CommandID:                "request-entry-3",
			ExpectedAggregateVersion: 2,
			EntryID:                  "entry-3",
			ParticipantID:            "participant-3",
			ActorUserID:              "user-3",
			AuthorityEvidenceID:      "rotated-evidence",
		},
		testNow.Add(4*time.Minute),
	)
	if err != nil || !replay.Replayed ||
		replay.Entry.State != EntryLifecycleWaitlisted ||
		replay.AggregateVersion != third.AggregateVersion {
		t.Fatalf("replay = %#v, %v", replay, err)
	}
	replay.Replayed = false
	if !reflect.DeepEqual(replay, third) {
		t.Fatalf("historical replay changed\n got: %#v\nwant: %#v", replay, third)
	}
	if !reflect.DeepEqual(competition, before) {
		t.Fatal("request replay mutated competition")
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("validate after requests: %v", err)
	}
}

func TestWithdrawIndividualEntryPromotesOldestWaitlistedAtomically(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	withdrawn, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-entry-1",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(4*time.Minute),
	)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn.Entry.State != EntryLifecycleWithdrawn ||
		withdrawn.Promoted == nil ||
		withdrawn.Promoted.EntryID != third.Entry.EntryID ||
		withdrawn.Promoted.State != EntryLifecycleEnrolled ||
		len(withdrawn.Promoted.History) != 2 ||
		len(competition.Entries) != 2 ||
		len(competition.Waitlist) != 0 {
		t.Fatalf("withdrawal = %#v, competition = %#v", withdrawn, competition)
	}
	projected, err := competition.EntryLifecycleSnapshot(third.Entry.EntryID)
	if err != nil || !reflect.DeepEqual(projected, *withdrawn.Promoted) {
		t.Fatalf("promoted projection = %#v, %v", projected, err)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("validate after promotion: %v", err)
	}
}

func TestIndividualEntryLifecycleRejectsStaleWrongOwnerAndUnsupportedPolicyWithoutMutation(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	for name, mutate := range map[string]func(*Competition, *requestIndividualEntryCommand){
		"stale": func(_ *Competition, command *requestIndividualEntryCommand) {
			command.ExpectedAggregateVersion--
		},
		"approval-required": func(candidate *Competition, _ *requestIndividualEntryCommand) {
			candidate.EnrollmentPolicy = EnrollmentPolicyApprovalRequired
		},
		"team-kind": func(candidate *Competition, _ *requestIndividualEntryCommand) {
			candidate.ParticipantKind = ParticipantKindTeam
			candidate.RosterPolicy = RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 8}
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			command := requestIndividualEntryCommand{
				CommandID:                "request-blocked-" + name,
				ExpectedAggregateVersion: candidate.Version,
				EntryID:                  "entry-blocked-" + EntryID(name),
				ParticipantID:            "participant-blocked-" + ParticipantID(name),
				ActorUserID:              "user-blocked",
				AuthorityEvidenceID:      "evidence-blocked",
			}
			mutate(candidate, &command)
			before, err := CloneCompetition(candidate)
			if err != nil {
				t.Fatal(err)
			}
			_, requestErr := candidate.requestIndividualEntry(command, testNow.Add(2*time.Minute))
			if name == "stale" {
				if !errors.Is(requestErr, ErrCompetitionStaleVersion) {
					t.Fatalf("error = %v, want stale version", requestErr)
				}
			} else if !errors.Is(requestErr, ErrCompetitionNotEnrolling) {
				t.Fatalf("error = %v, want not enrolling", requestErr)
			}
			if !reflect.DeepEqual(candidate, before) {
				t.Fatal("rejected request mutated competition")
			}
		})
	}

	before, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	_, err = competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-wrong-participant",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            "different-participant",
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(2*time.Minute),
	)
	if !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("wrong participant withdrawal = %v", err)
	}
	if !reflect.DeepEqual(competition, before) {
		t.Fatal("wrong participant withdrawal mutated competition")
	}
}

func TestIndividualEntryCanReapplyAfterWithdrawalWithOneAuditedHistory(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	if _, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-entry-1",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(2*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	beforeReplacement, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	_, err = competition.requestIndividualEntry(
		requestIndividualEntryCommand{
			CommandID:                "reapply-with-new-entry-id",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  "replacement-entry-1",
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "evidence-reapplied",
		},
		testNow.Add(3*time.Minute),
	)
	if !errors.Is(err, ErrDuplicateParticipant) {
		t.Fatalf("reapply with another entry ID = %v, want duplicate participant", err)
	}
	afterReplacement, cloneErr := CloneCompetition(competition)
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	if !reflect.DeepEqual(afterReplacement, beforeReplacement) {
		t.Fatal("rejected replacement entry ID mutated competition")
	}
	reapplied, err := competition.requestIndividualEntry(
		requestIndividualEntryCommand{
			CommandID:                "reapply-entry-1",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "evidence-reapplied",
		},
		testNow.Add(4*time.Minute),
	)
	if err != nil {
		t.Fatal(err)
	}
	if reapplied.Entry.State != EntryLifecycleEnrolled ||
		len(reapplied.Entry.History) != 3 ||
		reapplied.Entry.History[1].ToState != EntryLifecycleWithdrawn ||
		reapplied.Entry.History[2].FromState != EntryLifecycleWithdrawn {
		t.Fatalf("reapplication = %#v", reapplied)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("validate after reapplication: %v", err)
	}

}

func TestEntryLifecycleSnapshotTracksCurrentWaitlistPosition(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	fourth := requestIndividual(t, competition, 4, testNow.Add(4*time.Minute))
	if fourth.Entry.WaitlistPosition != 2 {
		t.Fatalf("initial fourth waitlist position = %d, want 2", fourth.Entry.WaitlistPosition)
	}
	if _, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-waitlisted-third",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  third.Entry.EntryID,
			ParticipantID:            third.Entry.ParticipantID,
			ActorUserID:              "user-3",
			AuthorityEvidenceID:      "withdraw-evidence-3",
		},
		testNow.Add(5*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	current, err := competition.EntryLifecycleSnapshot(fourth.Entry.EntryID)
	if err != nil || current.State != EntryLifecycleWaitlisted ||
		current.WaitlistPosition != 1 {
		t.Fatalf("current fourth snapshot = %#v, %v; want waitlist position 1", current, err)
	}
}

func TestIndividualEntryLifecycleValidationRejectsReceiptStateDivergence(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	second := requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	if _, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-entry-1",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(4*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("baseline aggregate = %v", err)
	}

	for name, corrupt := range map[string]func(*Competition){
		"request-payload": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["request-entry-2"]
			processed.PayloadHash = fmt.Sprintf("%064d", 0)
			candidate.ProcessedCommands["request-entry-2"] = processed
		},
		"promotion-record": func(candidate *Competition) {
			candidate.Withdrawals[len(candidate.Withdrawals)-1].PromotedEntryID =
				second.Entry.EntryID
		},
		"promoted-participant": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["withdraw-entry-1"]
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			outcome.Promoted.ParticipantID = second.Entry.ParticipantID
			processed.Outcome, _ = json.Marshal(outcome)
			candidate.ProcessedCommands["withdraw-entry-1"] = processed
		},
		"acceptance-evidence": func(candidate *Competition) {
			index := entryIndex(candidate.Entries, second.Entry.EntryID)
			candidate.Entries[index].Acceptance.EvidenceID = "tampered-evidence"
		},
		"withdrawal-evidence": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["withdraw-entry-1"]
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			outcome.Entry.History[len(outcome.Entry.History)-1].
				AuthorityEvidenceID = "substituted-withdrawal-evidence"
			processed.Outcome, _ = json.Marshal(outcome)
			candidate.ProcessedCommands["withdraw-entry-1"] = processed
		},
		"borrowed-entry-history": func(candidate *Competition) {
			secondProcessed := candidate.ProcessedCommands["request-entry-2"]
			thirdProcessed := candidate.ProcessedCommands["request-entry-3"]
			var secondOutcome IndividualEntryMutationOutcome
			var thirdOutcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(secondProcessed.Outcome, &secondOutcome); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(thirdProcessed.Outcome, &thirdOutcome); err != nil {
				t.Fatal(err)
			}
			secondOutcome.Entry.History = cloneEntryTransitions(
				thirdOutcome.Entry.History,
			)
			secondProcessed.Outcome, _ = json.Marshal(secondOutcome)
			candidate.ProcessedCommands["request-entry-2"] = secondProcessed
		},
		"latest-state": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["request-entry-2"]
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			outcome.Entry.State = EntryLifecycleWaitlisted
			outcome.Entry.WaitlistPosition = 1
			outcome.Entry.History[len(outcome.Entry.History)-1].ToState =
				EntryLifecycleWaitlisted
			processed.Outcome, _ = json.Marshal(outcome)
			candidate.ProcessedCommands["request-entry-2"] = processed
		},
		"withdraw-without-request": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["withdraw-entry-1"]
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			outcome.Entry.History = []EntryTransition{{
				CommandID:  "withdraw-entry-1",
				ToState:    EntryLifecycleWithdrawn,
				OccurredAt: processed.ProcessedAt,
			}}
			processed.Outcome, _ = json.Marshal(outcome)
			candidate.ProcessedCommands["withdraw-entry-1"] = processed
		},
		"unrelated-history-command": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["request-entry-2"]
			var outcome IndividualEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			outcome.Entry.History[0].CommandID = "withdraw-entry-1"
			outcome.Entry.History[0].OccurredAt =
				candidate.ProcessedCommands["withdraw-entry-1"].ProcessedAt
			processed.Outcome, _ = json.Marshal(outcome)
			candidate.ProcessedCommands["request-entry-2"] = processed
		},
		"promoted-entry-missing": func(candidate *Competition) {
			index := entryIndex(candidate.Entries, third.Entry.EntryID)
			candidate.Entries = append(
				candidate.Entries[:index],
				candidate.Entries[index+1:]...,
			)
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			corrupt(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want invalid competition", err)
			}
		})
	}
}

func TestIndividualEntryLifecycleValidationRejectsReorderedWaitlist(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	requestIndividual(t, competition, 4, testNow.Add(4*time.Minute))
	if err := competition.Validate(); err != nil {
		t.Fatalf("baseline aggregate = %v", err)
	}
	competition.Waitlist[0], competition.Waitlist[1] =
		competition.Waitlist[1], competition.Waitlist[0]
	if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("reordered waitlist Validate() = %v, want invalid competition", err)
	}
}

func TestLegacyEnrollmentCannotReassignWithdrawnM4aEntryID(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	if _, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-entry-1",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(2*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	before, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	_, err = competition.enroll(
		"legacy-reassign-entry-1",
		Entry{
			ID:            first.Entry.EntryID,
			ParticipantID: "different-participant",
			Kind:          ParticipantKindPerson,
			Acceptance: EntryAcceptance{
				ActorUserID: "different-user",
				ActorRole:   "self",
				EvidenceID:  "different-evidence",
				AcceptedAt:  testNow.Add(3 * time.Minute),
			},
		},
		testNow.Add(3*time.Minute),
	)
	if !errors.Is(err, ErrDuplicateParticipant) {
		t.Fatalf("legacy entry-ID reassignment = %v, want duplicate participant", err)
	}
	after, cloneErr := CloneCompetition(competition)
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatal("rejected legacy entry-ID reassignment mutated competition")
	}
}

func TestM4aHistoryRejectsLegacyCommandGraftedFromAnotherEntry(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	legacyEntry := func(id, participant, user string, at time.Time) Entry {
		return Entry{
			ID:            EntryID(id),
			ParticipantID: ParticipantID(participant),
			Kind:          ParticipantKindPerson,
			Acceptance: EntryAcceptance{
				ActorUserID: user,
				ActorRole:   "self",
				EvidenceID:  "evidence-" + user,
				AcceptedAt:  at,
			},
		}
	}
	other := legacyEntry(
		"legacy-other",
		"legacy-other-participant",
		"legacy-other-user",
		testNow.Add(time.Minute),
	)
	if _, err := competition.enroll(
		"legacy-enroll-other",
		other,
		testNow.Add(time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw(
		"legacy-withdraw-other",
		other.ID,
		testNow.Add(2*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	target := legacyEntry(
		"legacy-target",
		"legacy-target-participant",
		"legacy-target-user",
		testNow.Add(3*time.Minute),
	)
	if _, err := competition.enroll(
		"legacy-enroll-target",
		target,
		testNow.Add(3*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := competition.withdraw(
		"legacy-withdraw-target",
		target.ID,
		testNow.Add(4*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	otherSnapshot, err := competition.EntryLifecycleSnapshot(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := competition.requestIndividualEntry(
		requestIndividualEntryCommand{
			CommandID:                "m4-reapply-target",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  target.ID,
			ParticipantID:            target.ParticipantID,
			ActorUserID:              target.Acceptance.ActorUserID,
			AuthorityEvidenceID:      "m4-target-evidence",
		},
		testNow.Add(5*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("baseline mixed aggregate = %v", err)
	}
	processed := competition.ProcessedCommands["m4-reapply-target"]
	var outcome IndividualEntryMutationOutcome
	if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
		t.Fatal(err)
	}
	outcome.Entry.History[0] = otherSnapshot.History[0]
	processed.Outcome, _ = json.Marshal(outcome)
	competition.ProcessedCommands["m4-reapply-target"] = processed
	if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("legacy graft Validate() = %v, want invalid competition", err)
	}
}

func TestM4aHistoryRejectsMissingAuthenticReapplicationCycle(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	withdraw := func(commandID string, at time.Time) {
		t.Helper()
		if _, err := competition.withdrawIndividualEntry(
			withdrawIndividualEntryCommand{
				CommandID:                commandID,
				ExpectedAggregateVersion: competition.Version,
				EntryID:                  first.Entry.EntryID,
				ParticipantID:            first.Entry.ParticipantID,
				ActorUserID:              "user-1",
				AuthorityEvidenceID:      "evidence-" + commandID,
			},
			at,
		); err != nil {
			t.Fatal(err)
		}
	}
	reapply := func(commandID string, at time.Time) {
		t.Helper()
		if _, err := competition.requestIndividualEntry(
			requestIndividualEntryCommand{
				CommandID:                commandID,
				ExpectedAggregateVersion: competition.Version,
				EntryID:                  first.Entry.EntryID,
				ParticipantID:            first.Entry.ParticipantID,
				ActorUserID:              "user-1",
				AuthorityEvidenceID:      "evidence-" + commandID,
			},
			at,
		); err != nil {
			t.Fatal(err)
		}
	}
	withdraw("withdraw-cycle-1", testNow.Add(2*time.Minute))
	reapply("reapply-cycle-1", testNow.Add(3*time.Minute))
	withdraw("withdraw-cycle-2", testNow.Add(4*time.Minute))
	reapply("reapply-cycle-2", testNow.Add(5*time.Minute))
	if err := competition.Validate(); err != nil {
		t.Fatalf("baseline repeated lifecycle = %v", err)
	}
	processed := competition.ProcessedCommands["reapply-cycle-2"]
	var outcome IndividualEntryMutationOutcome
	if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
		t.Fatal(err)
	}
	outcome.Entry.History = append(
		cloneEntryTransitions(outcome.Entry.History[:1]),
		outcome.Entry.History[3:]...,
	)
	processed.Outcome, _ = json.Marshal(outcome)
	competition.ProcessedCommands["reapply-cycle-2"] = processed
	if err := competition.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("truncated canonical history Validate() = %v, want invalid competition", err)
	}
}

func TestWithdrawIndividualEntryDoesNotPartiallyMutateOnInvalidPromotionHistory(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	processed := competition.ProcessedCommands["request-entry-3"]
	processed.Outcome = json.RawMessage(`{"invalid":true}`)
	competition.ProcessedCommands["request-entry-3"] = processed
	before, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	_, err = competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-with-invalid-promotion",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence-1",
		},
		testNow.Add(4*time.Minute),
	)
	if !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf("withdrawal error = %v, want invalid competition", err)
	}
	if !reflect.DeepEqual(competition, before) {
		t.Fatal("failed promotion validation partially mutated competition")
	}
}

func TestEntryLifecycleSnapshotReconcilesLegacyTransitionsAfterM4a(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	if _, err := competition.withdraw(
		"legacy-withdraw-first",
		first.Entry.EntryID,
		testNow.Add(4*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	withdrawn, err := competition.EntryLifecycleSnapshot(first.Entry.EntryID)
	if err != nil || withdrawn.State != EntryLifecycleWithdrawn ||
		len(withdrawn.History) != 2 {
		t.Fatalf("legacy-withdrawn snapshot = %#v, %v", withdrawn, err)
	}
	promoted, err := competition.EntryLifecycleSnapshot(third.Entry.EntryID)
	if err != nil || promoted.State != EntryLifecycleEnrolled ||
		len(promoted.History) != 2 {
		t.Fatalf("legacy-promoted snapshot = %#v, %v", promoted, err)
	}
	if _, err := competition.enroll(
		"legacy-reapply-first",
		Entry{
			ID:            first.Entry.EntryID,
			ParticipantID: first.Entry.ParticipantID,
			Kind:          ParticipantKindPerson,
			Acceptance: EntryAcceptance{
				ActorUserID: "user-1",
				ActorRole:   "self",
				EvidenceID:  "legacy-reapply-evidence",
				AcceptedAt:  testNow.Add(5 * time.Minute),
			},
		},
		testNow.Add(5*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	reapplied, err := competition.EntryLifecycleSnapshot(first.Entry.EntryID)
	if err != nil || reapplied.State != EntryLifecycleWaitlisted ||
		reapplied.WaitlistPosition != 1 || len(reapplied.History) != 3 ||
		reapplied.History[2].FromState != EntryLifecycleWithdrawn {
		t.Fatalf("legacy-reapplied snapshot = %#v, %v", reapplied, err)
	}
	if err := competition.Validate(); err != nil {
		t.Fatalf("mixed lifecycle aggregate = %v", err)
	}
}
