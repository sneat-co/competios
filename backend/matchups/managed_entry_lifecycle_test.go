package matchups

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func newManagedCompetition(
	t *testing.T,
	kind ParticipantKind,
	policy EnrollmentPolicy,
) *Competition {
	t.Helper()
	competition := newTestCompetition(t, kind, Format{
		Kind:           FormatKindFixedKnockout,
		KnockoutRounds: 1,
	})
	competition.EnrollmentPolicy = policy
	return competition
}

func managedCommand(
	competition *Competition,
	commandID string,
	entryID EntryID,
	participantID ParticipantID,
	kind ParticipantKind,
	origin ManagedEntryOrigin,
	selected []RosterMember,
	actorID, actorRole, evidenceID string,
) managedEntryCommand {
	return managedEntryCommand{
		CommandID:                commandID,
		ExpectedAggregateVersion: competition.Version,
		EntryID:                  entryID,
		ParticipantID:            participantID,
		Kind:                     kind,
		Origin:                   origin,
		SelectedMembers:          cloneRosterMembers(selected),
		ActorUserID:              actorID,
		ActorRole:                actorRole,
		AuthorityEvidenceID:      evidenceID,
	}
}

func managedCommandForAttempt(
	competition *Competition,
	commandID string,
	attempt ManagedEntryAttempt,
	actorID, actorRole, evidenceID string,
) managedEntryCommand {
	command := managedCommand(
		competition,
		commandID,
		attempt.EntryID,
		attempt.ParticipantID,
		attempt.Kind,
		attempt.Origin,
		attempt.SelectedMembers,
		actorID,
		actorRole,
		evidenceID,
	)
	command.InvitationCommandID = attempt.InvitationCommandID
	return command
}

func requestManagedIndividual(
	t *testing.T,
	competition *Competition,
	index int,
	now time.Time,
) ManagedEntryMutationOutcome {
	t.Helper()
	suffix := fmt.Sprintf("%d", index)
	command := managedCommand(
		competition,
		"managed-request-"+suffix,
		EntryID("managed-entry-"+suffix),
		ParticipantID("managed-participant-"+suffix),
		ParticipantKindIndividual,
		ManagedEntryOriginRequest,
		nil,
		"user-"+suffix,
		"self",
		"evidence-"+suffix,
	)
	command.AcceptedAt = now
	outcome, err := competition.requestManagedEntry(command, now)
	if err != nil {
		t.Fatalf("request managed individual %d: %v", index, err)
	}
	return outcome
}

func TestManagedEntryTransitionsForInvitationApprovalAndTeamAcceptance(t *testing.T) {
	t.Run("individual invitation accepts directly even when approval is required", func(t *testing.T) {
		competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyApprovalRequired)
		invite := managedCommand(
			competition, "invite-individual", "entry-a", "player-a",
			ParticipantKindIndividual, ManagedEntryOriginInvitation, nil,
			"organiser", "organiser", "organiser-evidence",
		)
		invited, err := competition.inviteManagedEntry(invite, testNow.Add(time.Minute))
		if err != nil || invited.Attempt.State != ManagedEntryStateInvited ||
			invited.Attempt.InvitationCommandID != invite.CommandID {
			t.Fatalf("invite = %#v, %v", invited, err)
		}
		accept := managedCommandForAttempt(
			competition, "accept-individual", invited.Attempt,
			"player-a", "self", "self-evidence",
		)
		accept.AcceptedAt = testNow.Add(2 * time.Minute)
		accepted, err := competition.acceptManagedEntry(accept, testNow.Add(2*time.Minute))
		if err != nil || accepted.Attempt.State != ManagedEntryStateEnrolled ||
			accepted.Attempt.AcceptedEntry == nil || len(competition.Entries) != 1 {
			t.Fatalf("accept = %#v, %v", accepted, err)
		}
		assertCompetitionValid(t, competition)
	})

	t.Run("approval required individual self-accepts before organiser decision", func(t *testing.T) {
		competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyApprovalRequired)
		request := managedCommand(
			competition, "request-approval", "entry-b", "player-b",
			ParticipantKindIndividual, ManagedEntryOriginRequest, nil,
			"player-b", "self", "self-evidence",
		)
		request.AcceptedAt = testNow.Add(time.Minute)
		awaiting, err := competition.requestManagedEntry(request, testNow.Add(time.Minute))
		if err != nil || awaiting.Attempt.State != ManagedEntryStateAwaitingOrganiserApproval ||
			awaiting.Attempt.AcceptedEntry == nil || len(competition.Entries) != 0 {
			t.Fatalf("request = %#v, %v", awaiting, err)
		}
		approve := managedCommandForAttempt(
			competition, "approve-individual", awaiting.Attempt,
			"organiser", "organiser", "organiser-evidence",
		)
		approved, err := competition.approveManagedEntry(approve, testNow.Add(2*time.Minute))
		if err != nil || approved.Attempt.State != ManagedEntryStateEnrolled || len(competition.Entries) != 1 {
			t.Fatalf("approve = %#v, %v", approved, err)
		}
		assertCompetitionValid(t, competition)
	})

	t.Run("team request requires authoritative acceptance and permits team of one", func(t *testing.T) {
		competition := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyApprovalRequired)
		selected := []RosterMember{{UserID: "captain-a"}}
		request := managedCommand(
			competition, "request-team", "entry-team", "team-space-a",
			ParticipantKindTeam, ManagedEntryOriginRequest, selected,
			"requester", "requester", "request-evidence",
		)
		awaitingTeam, err := competition.requestManagedEntry(request, testNow.Add(time.Minute))
		if err != nil || awaitingTeam.Attempt.State != ManagedEntryStateAwaitingTeamAcceptance {
			t.Fatalf("team request = %#v, %v", awaitingTeam, err)
		}
		accept := managedCommandForAttempt(
			competition, "accept-team", awaitingTeam.Attempt,
			"captain-a", "captain", "team-evidence",
		)
		accept.AcceptedAt = testNow.Add(2 * time.Minute)
		accept.AcceptedRoster = []RosterMember{{UserID: "captain-a"}}
		awaitingApproval, err := competition.acceptManagedEntry(accept, testNow.Add(2*time.Minute))
		if err != nil || awaitingApproval.Attempt.State != ManagedEntryStateAwaitingOrganiserApproval ||
			awaitingApproval.Attempt.AcceptedEntry == nil {
			t.Fatalf("team acceptance = %#v, %v", awaitingApproval, err)
		}
		approve := managedCommandForAttempt(
			competition, "approve-team", awaitingApproval.Attempt,
			"organiser", "organiser", "organiser-evidence",
		)
		approved, err := competition.approveManagedEntry(approve, testNow.Add(3*time.Minute))
		if err != nil || approved.Attempt.State != ManagedEntryStateEnrolled ||
			len(competition.Entries) != 1 || len(competition.Entries[0].Roster) != 1 {
			t.Fatalf("team approval = %#v, %v", approved, err)
		}
		assertCompetitionValid(t, competition)
	})

	t.Run("invite-only team invitation accepts directly", func(t *testing.T) {
		competition := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyInviteOnly)
		invite := managedCommand(
			competition, "invite-only-team", "entry-invite-only-team", "team-space-invite-only",
			ParticipantKindTeam, ManagedEntryOriginInvitation,
			[]RosterMember{{UserID: "captain"}},
			"organiser", "organiser", "organiser-evidence",
		)
		invited, err := competition.inviteManagedEntry(invite, testNow.Add(time.Minute))
		if err != nil || invited.Attempt.State != ManagedEntryStateAwaitingTeamAcceptance {
			t.Fatalf("invite team = %#v, %v", invited, err)
		}
		accept := managedCommandForAttempt(
			competition, "accept-invite-only-team", invited.Attempt,
			"captain", "captain", "team-evidence",
		)
		accept.AcceptedAt = testNow.Add(2 * time.Minute)
		accept.AcceptedRoster = []RosterMember{{UserID: "captain"}}
		accepted, err := competition.acceptManagedEntry(accept, accept.AcceptedAt)
		if err != nil || accepted.Attempt.State != ManagedEntryStateEnrolled || len(competition.Entries) != 1 {
			t.Fatalf("accept team = %#v, %v", accepted, err)
		}
		assertCompetitionValid(t, competition)
	})
}

func TestManagedEntryRejectRevokeAndInviteOnlyFailClosed(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyApprovalRequired)
	request := managedCommand(
		competition, "request-reject", "entry-reject", "player-reject",
		ParticipantKindIndividual, ManagedEntryOriginRequest, nil,
		"player-reject", "self", "self-evidence",
	)
	request.AcceptedAt = testNow.Add(time.Minute)
	awaiting, err := competition.requestManagedEntry(request, testNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	reject := managedCommandForAttempt(
		competition, "reject-request", awaiting.Attempt,
		"organiser", "organiser", "organiser-evidence",
	)
	rejected, err := competition.rejectManagedEntry(reject, testNow.Add(2*time.Minute))
	if err != nil || rejected.Attempt.State != ManagedEntryStateRejected {
		t.Fatalf("reject = %#v, %v", rejected, err)
	}
	if _, err := competition.revokeManagedInvitation(
		managedCommandForAttempt(competition, "wrong-revoke", rejected.Attempt, "organiser", "organiser", "evidence"),
		testNow.Add(3*time.Minute),
	); !errors.Is(err, ErrEntryTransitionNotAllowed) {
		t.Fatalf("revoke request-origin = %v", err)
	}

	invitation := managedCommand(
		competition, "invite-revoke", "entry-invite", "player-invite",
		ParticipantKindIndividual, ManagedEntryOriginInvitation, nil,
		"organiser", "organiser", "organiser-evidence",
	)
	invited, err := competition.inviteManagedEntry(invitation, testNow.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	revoke := managedCommandForAttempt(
		competition, "revoke-invite", invited.Attempt,
		"organiser", "organiser", "organiser-evidence-2",
	)
	revoked, err := competition.revokeManagedInvitation(revoke, testNow.Add(5*time.Minute))
	if err != nil || revoked.Attempt.State != ManagedEntryStateRejected {
		t.Fatalf("revoke = %#v, %v", revoked, err)
	}
	if _, err := competition.rejectManagedEntry(
		managedCommandForAttempt(competition, "wrong-reject", revoked.Attempt, "organiser", "organiser", "evidence"),
		testNow.Add(6*time.Minute),
	); !errors.Is(err, ErrEntryTransitionNotAllowed) {
		t.Fatalf("reject invitation-origin = %v", err)
	}
	assertCompetitionValid(t, competition)

	inviteOnly := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyInviteOnly)
	direct := managedCommand(
		inviteOnly, "direct-invite-only", "entry-direct", "player-direct",
		ParticipantKindIndividual, ManagedEntryOriginRequest, nil,
		"player-direct", "self", "self-evidence",
	)
	direct.AcceptedAt = testNow.Add(time.Minute)
	if _, err := inviteOnly.requestManagedEntry(direct, testNow.Add(time.Minute)); !errors.Is(err, ErrEnrollmentInvitationRequired) {
		t.Fatalf("invite-only direct request = %v", err)
	}
}

func TestManagedEntryWaitlistPromotionReapplicationAndReplay(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyOpen)
	first := requestManagedIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestManagedIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestManagedIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	if first.Attempt.State != ManagedEntryStateEnrolled ||
		third.Attempt.State != ManagedEntryStateWaitlisted || len(competition.Waitlist) != 1 {
		t.Fatalf("initial placement = %#v / %#v", first, third)
	}
	withdraw := managedCommandForAttempt(
		competition, "withdraw-first", first.Attempt,
		"user-1", "self", "withdraw-evidence",
	)
	withdrawn, err := competition.withdrawManagedEntry(withdraw, testNow.Add(4*time.Minute))
	if err != nil || withdrawn.Attempt.State != ManagedEntryStateWithdrawn ||
		withdrawn.PromotedAttempt == nil || withdrawn.PromotedAttempt.EntryID != third.Attempt.EntryID ||
		withdrawn.PromotedAttempt.State != ManagedEntryStateEnrolled || len(competition.Waitlist) != 0 {
		t.Fatalf("withdraw = %#v, %v", withdrawn, err)
	}
	before, err := CloneCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	replayCommand := managedCommandForAttempt(
		competition, "withdraw-first", first.Attempt,
		"user-1", "self", "rotated-evidence",
	)
	replayCommand.ExpectedAggregateVersion = 3
	replay, err := competition.withdrawManagedEntry(replayCommand, testNow.Add(5*time.Minute))
	if err != nil || !replay.Replayed || replay.AggregateVersion != withdrawn.AggregateVersion {
		t.Fatalf("replay = %#v, %v", replay, err)
	}
	got, _ := json.Marshal(competition)
	want, _ := json.Marshal(before)
	if !bytes.Equal(got, want) {
		t.Fatalf("replay mutated competition\n got: %s\nwant: %s", got, want)
	}
	conflict := replayCommand
	conflict.ParticipantID = "different-player"
	if _, err := competition.withdrawManagedEntry(conflict, testNow.Add(6*time.Minute)); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting replay = %v", err)
	}
	stale := managedCommand(
		competition, "stale", "entry-stale", "player-stale", ParticipantKindIndividual,
		ManagedEntryOriginRequest, nil, "player-stale", "self", "evidence",
	)
	stale.ExpectedAggregateVersion = 0
	stale.AcceptedAt = testNow.Add(6 * time.Minute)
	if _, err := competition.requestManagedEntry(stale, stale.AcceptedAt); !errors.Is(err, ErrCompetitionStaleVersion) {
		t.Fatalf("stale request = %v", err)
	}

	reapply := managedCommand(
		competition, "reapply-first", first.Attempt.EntryID, first.Attempt.ParticipantID,
		ParticipantKindIndividual, ManagedEntryOriginRequest, nil,
		"user-1", "self", "reapply-evidence",
	)
	reapply.AcceptedAt = testNow.Add(7 * time.Minute)
	reapplied, err := competition.requestManagedEntry(reapply, reapply.AcceptedAt)
	if err != nil || (reapplied.Attempt.State != ManagedEntryStateEnrolled &&
		reapplied.Attempt.State != ManagedEntryStateWaitlisted) ||
		len(reapplied.Attempt.History) != 3 {
		t.Fatalf("reapply = %#v, %v", reapplied, err)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryPendingAcceptedWithdrawalPreservesAcceptanceSnapshot(
	t *testing.T,
) {
	competition := newManagedCompetition(
		t,
		ParticipantKindIndividual,
		EnrollmentPolicyApprovalRequired,
	)
	requested := requestManagedIndividual(
		t,
		competition,
		1,
		testNow.Add(time.Minute),
	)
	if requested.Attempt.State != ManagedEntryStateAwaitingOrganiserApproval ||
		requested.Attempt.AcceptedEntry == nil {
		t.Fatalf("pending accepted request = %#v", requested)
	}
	withdraw := managedCommandForAttempt(
		competition,
		"withdraw-pending",
		requested.Attempt,
		"user-1",
		"self",
		"withdraw-evidence",
	)
	outcome, err := competition.withdrawManagedEntry(
		withdraw,
		testNow.Add(2*time.Minute),
	)
	if err != nil ||
		outcome.Attempt.State != ManagedEntryStateWithdrawn ||
		len(competition.Withdrawals) != 1 ||
		!entriesEqual(
			competition.Withdrawals[0].EntrySnapshot,
			*outcome.Attempt.AcceptedEntry,
		) {
		t.Fatalf("pending withdrawal = %#v, %v", outcome, err)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryReplayPreservesOriginalWaitlistPositionAndTrustedSnapshot(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyOpen)
	requestManagedIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestManagedIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	third := requestManagedIndividual(t, competition, 3, testNow.Add(3*time.Minute))
	fourth := requestManagedIndividual(t, competition, 4, testNow.Add(4*time.Minute))
	if third.WaitlistPosition != 1 || fourth.WaitlistPosition != 2 {
		t.Fatalf("initial waitlist positions = %d, %d", third.WaitlistPosition, fourth.WaitlistPosition)
	}
	withdraw := managedCommandForAttempt(
		competition, "withdraw-third", third.Attempt,
		"user-3", "self", "withdraw-evidence",
	)
	if _, err := competition.withdrawManagedEntry(withdraw, testNow.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(competition.Waitlist) != 1 || competition.Waitlist[0].ID != fourth.Attempt.EntryID {
		t.Fatalf("live waitlist = %#v", competition.Waitlist)
	}
	// The current authority may resolve a changed role, timestamp, roster, and
	// evidence. Those are trusted snapshots, not replay identity. The durable
	// receipt must still return its original second-in-line position.
	replay := managedCommandForAttempt(
		competition, "managed-request-4", fourth.Attempt,
		"user-4", "rotated-role", "rotated-evidence",
	)
	replay.ExpectedAggregateVersion = 3
	replay.AcceptedAt = testNow.Add(6 * time.Minute)
	replay.AcceptedRoster = []RosterMember{{UserID: "ignored-on-replay"}}
	replayed, err := competition.requestManagedEntry(replay, replay.AcceptedAt)
	if err != nil || !replayed.Replayed || replayed.WaitlistPosition != 2 ||
		replayed.Attempt.AcceptedEntry == nil ||
		replayed.Attempt.AcceptedEntry.Acceptance.ActorRole != "self" ||
		!replayed.Attempt.AcceptedEntry.Acceptance.AcceptedAt.Equal(testNow.Add(4*time.Minute)) {
		t.Fatalf("replay = %#v, %v", replayed, err)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryRejectReapplicationAndTeamRosterValidation(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindIndividual, EnrollmentPolicyApprovalRequired)
	request := managedCommand(
		competition, "request-one", "entry-one", "player-one", ParticipantKindIndividual,
		ManagedEntryOriginRequest, nil, "player-one", "self", "evidence-one",
	)
	request.AcceptedAt = testNow.Add(time.Minute)
	first, err := competition.requestManagedEntry(request, request.AcceptedAt)
	if err != nil {
		t.Fatal(err)
	}
	_, err = competition.rejectManagedEntry(
		managedCommandForAttempt(competition, "reject-one", first.Attempt, "organiser", "organiser", "organiser-evidence"),
		testNow.Add(2*time.Minute),
	)
	if err != nil {
		t.Fatal(err)
	}
	reapply := managedCommand(
		competition, "request-two", "entry-one", "player-one", ParticipantKindIndividual,
		ManagedEntryOriginRequest, nil, "player-one", "self", "evidence-two",
	)
	reapply.AcceptedAt = testNow.Add(3 * time.Minute)
	if outcome, err := competition.requestManagedEntry(reapply, reapply.AcceptedAt); err != nil ||
		outcome.Attempt.State != ManagedEntryStateAwaitingOrganiserApproval || len(outcome.Attempt.History) != 3 {
		t.Fatalf("reapply rejected = %#v, %v", outcome, err)
	}
	assertCompetitionValid(t, competition)

	team := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyOpen)
	unsorted := managedCommand(
		team, "team-unsorted", "entry-team", "team-space", ParticipantKindTeam,
		ManagedEntryOriginRequest, []RosterMember{{UserID: "z"}, {UserID: "a"}},
		"requester", "requester", "evidence",
	)
	if _, err := team.requestManagedEntry(unsorted, testNow.Add(time.Minute)); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("unsorted selected members = %v", err)
	}
	requestTeam := managedCommand(
		team, "team-request", "entry-team", "team-space", ParticipantKindTeam,
		ManagedEntryOriginRequest, []RosterMember{{UserID: "captain"}},
		"requester", "requester", "request-evidence",
	)
	awaiting, err := team.requestManagedEntry(requestTeam, testNow.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for name, roster := range map[string][]RosterMember{
		"below min":           {},
		"not selected subset": {{UserID: "other"}},
		"duplicate":           {{UserID: "captain"}, {UserID: "captain"}},
	} {
		t.Run(name, func(t *testing.T) {
			command := managedCommandForAttempt(team, "accept-"+name, awaiting.Attempt, "captain", "captain", "team-evidence")
			command.AcceptedAt = testNow.Add(3 * time.Minute)
			command.AcceptedRoster = roster
			if _, err := team.acceptManagedEntry(command, command.AcceptedAt); !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("accept %s = %v", name, err)
			}
		})
	}
}

func TestManagedEntryPersistedCorruptionFailsClosed(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyApprovalRequired)
	invite := managedCommand(
		competition, "invite-team", "entry-team", "team-space", ParticipantKindTeam,
		ManagedEntryOriginInvitation, []RosterMember{{UserID: "captain"}},
		"organiser", "organiser", "organiser-evidence",
	)
	invited, err := competition.inviteManagedEntry(invite, testNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	accept := managedCommandForAttempt(competition, "accept-team", invited.Attempt, "captain", "captain", "team-evidence")
	accept.AcceptedAt = testNow.Add(2 * time.Minute)
	accept.AcceptedRoster = []RosterMember{{UserID: "captain"}}
	accepted, err := competition.acceptManagedEntry(accept, accept.AcceptedAt)
	if err != nil {
		t.Fatal(err)
	}
	approve := managedCommandForAttempt(competition, "approve-team", accepted.Attempt, "organiser", "organiser", "organiser-evidence-2")
	if _, err := competition.approveManagedEntry(approve, testNow.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	for name, mutate := range map[string]func(*Competition){
		"ledger invitation graft": func(candidate *Competition) {
			candidate.ManagedEntryAttempts[0].InvitationCommandID = "other-invitation"
		},
		"ledger history evidence graft": func(candidate *Competition) {
			candidate.ManagedEntryAttempts[0].History[0].AuthorityEvidenceID = "other-evidence"
		},
		"ledger accepted roster graft": func(candidate *Competition) {
			candidate.ManagedEntryAttempts[0].AcceptedEntry.Roster[0].UserID = "other-member"
		},
		"outcome invitation graft": func(candidate *Competition) {
			var outcome ManagedEntryMutationOutcome
			if err := json.Unmarshal(candidate.ProcessedCommands["invite-team"].Outcome, &outcome); err != nil {
				panic(err)
			}
			outcome.Attempt.InvitationCommandID = "other-invitation"
			encoded, err := json.Marshal(outcome)
			if err != nil {
				panic(err)
			}
			processed := candidate.ProcessedCommands["invite-team"]
			processed.Outcome = encoded
			candidate.ProcessedCommands["invite-team"] = processed
		},
		"action graft": func(candidate *Competition) {
			processed := candidate.ProcessedCommands["accept-team"]
			processed.Action = managedEntryActionApprove
			candidate.ProcessedCommands["accept-team"] = processed
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			mutate(candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want invalid competition", err)
			}
		})
	}
}

func TestManagedEntryPendingLedgerRejectsLegacyIdentityGraft(t *testing.T) {
	competition := newManagedCompetition(t, ParticipantKindTeam, EnrollmentPolicyOpen)
	legacy := testEntry(1, ParticipantKindTeam)
	if _, err := competition.enroll("legacy-enrol", legacy, testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	invite := managedCommand(
		competition, "invite-pending", "managed-entry", "managed-team", ParticipantKindTeam,
		ManagedEntryOriginInvitation, []RosterMember{{UserID: "captain"}},
		"organiser", "organiser", "organiser-evidence",
	)
	if _, err := competition.inviteManagedEntry(invite, testNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, competition)

	for name, mutate := range map[string]func(*ManagedEntryAttempt, *ManagedEntryMutationOutcome){
		"participant": func(attempt *ManagedEntryAttempt, outcome *ManagedEntryMutationOutcome) {
			attempt.ParticipantID = legacy.ParticipantID
			outcome.Attempt.ParticipantID = legacy.ParticipantID
		},
		"entry": func(attempt *ManagedEntryAttempt, outcome *ManagedEntryMutationOutcome) {
			attempt.EntryID = legacy.ID
			outcome.Attempt.EntryID = legacy.ID
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			processed := candidate.ProcessedCommands["invite-pending"]
			var outcome ManagedEntryMutationOutcome
			if err := json.Unmarshal(processed.Outcome, &outcome); err != nil {
				t.Fatal(err)
			}
			mutate(&candidate.ManagedEntryAttempts[0], &outcome)
			encoded, err := json.Marshal(outcome)
			if err != nil {
				t.Fatal(err)
			}
			processed.Outcome = encoded
			hash, err := commandPayloadHash(
				processed.Action,
				managedMutationPayloadForOutcome(processed.PreviousAggregateVersion, outcome),
			)
			if err != nil {
				t.Fatal(err)
			}
			processed.PayloadHash = hash
			candidate.ProcessedCommands["invite-pending"] = processed
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want invalid competition", err)
			}
		})
	}
}
