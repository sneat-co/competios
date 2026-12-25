package competios

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	command := managedEntryCommand{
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
	decision := EnrollmentAuthorityTeamProposal
	scopeID := string(participantID)
	switch {
	case actorRole == "organiser":
		decision = EnrollmentAuthorityOrganiser
		scopeID = string(competition.OwnerSpaceID)
	case kind == ParticipantKindPerson:
		decision = EnrollmentAuthorityIndividualSelf
	case strings.Contains(commandID, "accept"):
		decision = EnrollmentAuthorityTeamAcceptance
	case strings.Contains(commandID, "withdraw"):
		decision = EnrollmentAuthorityTeamManager
	}
	reservedAt := competition.CreatedAt.Add(
		time.Duration(competition.Version) * time.Minute,
	)
	command.AuthorityReservation = &EnrollmentAuthorityReservation{
		ProviderID:    "domain-test-authority",
		ReservationID: "reservation-" + commandID,
		CommandID:     commandID,
		SubjectUserID: actorID,
		ActorRole:     actorRole,
		ScopeID:       scopeID,
		Decision:      decision,
		Revision:      "revision-1",
		EvidenceID:    evidenceID,
		ReservedAt:    reservedAt,
		ExpiresAt:     reservedAt.Add(5 * time.Minute),
	}
	return command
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
		ParticipantKindPerson,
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
	t.Parallel()
	t.Run("individual invitation accepts directly even when approval is required", func(t *testing.T) {
		competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyApprovalRequired)
		invite := managedCommand(
			competition, "invite-individual", "entry-a", "player-a",
			ParticipantKindPerson, ManagedEntryOriginInvitation, nil,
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
		competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyApprovalRequired)
		request := managedCommand(
			competition, "request-approval", "entry-b", "player-b",
			ParticipantKindPerson, ManagedEntryOriginRequest, nil,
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

func TestManagedAuthorityReservationFailsClosed(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*managedEntryCommand){
		"missing": func(command *managedEntryCommand) {
			command.AuthorityReservation = nil
		},
		"wrong command": func(command *managedEntryCommand) {
			command.AuthorityReservation.CommandID = "other-command"
		},
		"wrong scope": func(command *managedEntryCommand) {
			command.AuthorityReservation.ScopeID = "other-space"
		},
		"wrong decision": func(command *managedEntryCommand) {
			command.AuthorityReservation.Decision =
				EnrollmentAuthorityTeamProposal
		},
		"missing revision": func(command *managedEntryCommand) {
			command.AuthorityReservation.Revision = ""
		},
		"expired": func(command *managedEntryCommand) {
			command.AuthorityReservation.ExpiresAt =
				testNow.Add(90 * time.Second)
		},
		"overlong": func(command *managedEntryCommand) {
			command.AuthorityReservation.ExpiresAt =
				command.AuthorityReservation.ReservedAt.Add(
					maxManagedAuthorityReservationTTL + time.Second,
				)
		},
	} {
		t.Run(name, func(t *testing.T) {
			competition := newManagedCompetition(
				t,
				ParticipantKindPerson,
				EnrollmentPolicyInviteOnly,
			)
			command := managedCommand(
				competition,
				"invite-reservation",
				"entry-reservation",
				"participant-reservation",
				ParticipantKindPerson,
				ManagedEntryOriginInvitation,
				nil,
				"organiser",
				"organiser",
				"organiser-evidence",
			)
			version := competition.Version
			mutate(&command)
			if _, err := competition.inviteManagedEntry(
				command,
				testNow.Add(2*time.Minute),
			); !errors.Is(err, ErrInvalidCommand) {
				t.Fatalf("reservation error = %v, want invalid command", err)
			}
			attempts, snapshotErr :=
				competition.ManagedEntryAttemptsSnapshot()
			if competition.Version != version ||
				snapshotErr != nil || len(attempts) != 0 {
				t.Fatalf(
					"invalid reservation mutated competition = %#v",
					attempts,
				)
			}
		})
	}
}

func TestManagedEntryRejectRevokeAndInviteOnlyFailClosed(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyApprovalRequired)
	request := managedCommand(
		competition, "request-reject", "entry-reject", "player-reject",
		ParticipantKindPerson, ManagedEntryOriginRequest, nil,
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
		ParticipantKindPerson, ManagedEntryOriginInvitation, nil,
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

	inviteOnly := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyInviteOnly)
	direct := managedCommand(
		inviteOnly, "direct-invite-only", "entry-direct", "player-direct",
		ParticipantKindPerson, ManagedEntryOriginRequest, nil,
		"player-direct", "self", "self-evidence",
	)
	direct.AcceptedAt = testNow.Add(time.Minute)
	if _, err := inviteOnly.requestManagedEntry(direct, testNow.Add(time.Minute)); !errors.Is(err, ErrEnrollmentInvitationRequired) {
		t.Fatalf("invite-only direct request = %v", err)
	}
}

func TestManagedEntryWaitlistPromotionReapplicationAndReplay(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyOpen)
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
	conflict.AuthorityReservation.ScopeID = string(conflict.ParticipantID)
	if _, err := competition.withdrawManagedEntry(conflict, testNow.Add(6*time.Minute)); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting replay = %v", err)
	}
	stale := managedCommand(
		competition, "stale", "entry-stale", "player-stale", ParticipantKindPerson,
		ManagedEntryOriginRequest, nil, "player-stale", "self", "evidence",
	)
	stale.ExpectedAggregateVersion = 0
	stale.AcceptedAt = testNow.Add(6 * time.Minute)
	if _, err := competition.requestManagedEntry(stale, stale.AcceptedAt); !errors.Is(err, ErrCompetitionStaleVersion) {
		t.Fatalf("stale request = %v", err)
	}

	reapply := managedCommand(
		competition, "reapply-first", first.Attempt.EntryID, first.Attempt.ParticipantID,
		ParticipantKindPerson, ManagedEntryOriginRequest, nil,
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

func TestManagedLedgerRemainsValidAfterLegacyPostLockWithdrawal(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyOpen,
	)
	requestManagedIndividual(t, competition, 1, testNow.Add(time.Minute))
	legacyEntry := testEntry(2, ParticipantKindPerson)
	if _, err := competition.enroll(
		"enroll-legacy",
		legacyEntry,
		testNow.Add(2*time.Minute),
	); err != nil {
		t.Fatalf("legacy enroll: %v", err)
	}
	lockWithAdminOrder(t, competition)

	outcome, err := competition.withdraw(
		"withdraw-legacy-after-lock",
		legacyEntry.ID,
		testNow.Add(2*time.Hour),
	)
	if err != nil {
		t.Fatalf("legacy post-lock withdraw: %v", err)
	}
	if !outcome.PostLock {
		t.Fatalf("withdraw outcome = %#v, want post-lock", outcome)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedPostLockWithdrawalUsesSharedForfeitLifecycle(t *testing.T) {
	t.Parallel()
	for _, kind := range []ParticipantKind{
		ParticipantKindPerson,
		ParticipantKindTeam,
	} {
		t.Run(string(kind), func(t *testing.T) {
			competition := newManagedCompetition(
				t,
				kind,
				EnrollmentPolicyOpen,
			)
			accepted := make([]ManagedEntryMutationOutcome, 0, 2)
			for index := 1; index <= 2; index++ {
				if kind == ParticipantKindPerson {
					accepted = append(
						accepted,
						requestManagedIndividual(
							t,
							competition,
							index,
							testNow.Add(
								time.Duration(index)*time.Minute,
							),
						),
					)
					continue
				}
				suffix := fmt.Sprintf("%d", index)
				selected := []RosterMember{{
					UserID: "captain-" + suffix,
				}}
				request := managedCommand(
					competition,
					"request-team-"+suffix,
					EntryID("team-entry-"+suffix),
					ParticipantID("team-space-"+suffix),
					ParticipantKindTeam,
					ManagedEntryOriginRequest,
					selected,
					"proposer-"+suffix,
					"delegate",
					"proposal-evidence-"+suffix,
				)
				requested, err := competition.requestManagedEntry(
					request,
					request.AuthorityReservation.ReservedAt.Add(
						time.Minute,
					),
				)
				if err != nil {
					t.Fatal(err)
				}
				accept := managedCommandForAttempt(
					competition,
					"accept-team-"+suffix,
					requested.Attempt,
					"captain-"+suffix,
					"captain",
					"acceptance-evidence-"+suffix,
				)
				accept.AcceptedRoster = selected
				accept.AcceptedAt =
					accept.AuthorityReservation.ReservedAt.Add(
						time.Minute,
					)
				outcome, err := competition.acceptManagedEntry(
					accept,
					accept.AcceptedAt,
				)
				if err != nil {
					t.Fatal(err)
				}
				accepted = append(accepted, outcome)
			}
			lockWithAdminOrder(t, competition)
			contest := &competition.Stages[0].Contests[0]
			withdraw := managedCommandForAttempt(
				competition,
				"withdraw-managed-after-lock",
				accepted[0].Attempt,
				"withdrawer",
				"manager",
				"withdraw-evidence",
			)
			reservedAt := competition.LockedAt.Add(time.Minute)
			withdraw.AuthorityReservation.ReservedAt = reservedAt
			withdraw.AuthorityReservation.ExpiresAt =
				reservedAt.Add(5 * time.Minute)
			withdrawalAt := reservedAt.Add(time.Minute)
			contest.PendingScheduling = &PendingSchedulingRequest{
				CommandID: "pending-scheduling",
			}
			if _, err := competition.withdrawManagedEntry(
				withdraw,
				withdrawalAt,
			); !errors.Is(err, ErrExternalOperationPending) {
				t.Fatalf(
					"managed withdrawal during scheduling = %v, want pending",
					err,
				)
			}
			if competition.Version != withdraw.ExpectedAggregateVersion ||
				len(competition.Withdrawals) != 0 ||
				!competition.Entries[0].WithdrawnAt.IsZero() {
				t.Fatal("pending managed withdrawal partially mutated competition")
			}
			contest.PendingScheduling = nil
			version := competition.Version
			outcome, err := competition.withdrawManagedEntry(
				withdraw,
				withdrawalAt,
			)
			if err != nil {
				t.Fatal(err)
			}
			entryIndex := entryIndex(
				competition.Entries,
				accepted[0].Attempt.EntryID,
			)
			processed := competition.ProcessedCommands[withdraw.CommandID]
			if outcome.Attempt.State != ManagedEntryStateWithdrawn ||
				outcome.PromotedAttempt != nil ||
				outcome.PromotedEntry != nil ||
				competition.Version != version+1 ||
				entryIndex < 0 ||
				competition.Entries[entryIndex].WithdrawnAt !=
					withdrawalAt ||
				contest.Status != ContestStatusAwaitingAdjudication ||
				processed.Action != managedEntryActionWithdraw ||
				len(competition.Withdrawals) != 1 ||
				!competition.Withdrawals[0].PostLock {
				t.Fatalf(
					"post-lock managed withdrawal = %#v / %#v",
					outcome,
					competition,
				)
			}
			if kind == ParticipantKindPerson {
				snapshot, snapshotErr := competition.
					EntryLifecycleSnapshot(
						accepted[0].Attempt.EntryID,
					)
				if snapshotErr != nil ||
					snapshot.State != EntryLifecycleWithdrawn {
					t.Fatalf(
						"shared lifecycle snapshot = %#v, %v",
						snapshot,
						snapshotErr,
					)
				}
			}
			assertCompetitionValid(t, competition)

			beforeReplay, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := competition.withdrawManagedEntry(
				withdraw,
				withdrawalAt,
			)
			if err != nil || !replayed.Replayed ||
				replayed.AggregateVersion != outcome.AggregateVersion {
				t.Fatalf("withdraw replay = %#v, %v", replayed, err)
			}
			got, _ := json.Marshal(competition)
			want, _ := json.Marshal(beforeReplay)
			if !bytes.Equal(got, want) {
				t.Fatal("post-lock managed replay mutated competition")
			}
			adjudicated, err := competition.adjudicate(
				"forfeit-managed-withdrawal",
				AdjudicationInput{
					ID:               "managed-withdrawal-forfeit",
					ContestID:        contest.ID,
					Action:           AdjudicationActionForfeit,
					ActorUserID:      "organiser",
					Reason:           "managed entrant withdrew after lock",
					ExpectedRevision: contest.Revision,
					ForfeitedEntryID: accepted[0].Attempt.EntryID,
				},
				withdrawalAt.Add(time.Minute),
			)
			if err != nil || !adjudicated.CompetitionEnded {
				t.Fatalf(
					"managed withdrawal adjudication = %#v, %v",
					adjudicated,
					err,
				)
			}
			assertCompetitionValid(t, competition)
		})
	}
}

func TestManagedPostLockExceptionIsLimitedToWithdrawal(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name   string
		action string
		run    func(
			*Competition,
			managedEntryCommand,
		) (ManagedEntryMutationOutcome, error)
	}{
		{
			name:   "accept",
			action: managedEntryActionAccept,
			run: func(
				competition *Competition,
				command managedEntryCommand,
			) (ManagedEntryMutationOutcome, error) {
				return competition.acceptManagedEntry(
					command,
					testNow.Add(time.Minute),
				)
			},
		},
		{
			name:   "approve",
			action: managedEntryActionApprove,
			run: func(
				competition *Competition,
				command managedEntryCommand,
			) (ManagedEntryMutationOutcome, error) {
				return competition.approveManagedEntry(
					command,
					testNow.Add(time.Minute),
				)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			competition := newManagedCompetition(
				t,
				ParticipantKindPerson,
				EnrollmentPolicyApprovalRequired,
			)
			competition.Status = CompetitionStatusLocked
			command := managedCommand(
				competition,
				"post-lock-"+testCase.name,
				"entry",
				"participant",
				ParticipantKindPerson,
				ManagedEntryOriginInvitation,
				nil,
				"organiser",
				"organiser",
				"evidence",
			)
			if testCase.action == managedEntryActionAccept {
				command.ActorUserID = "participant"
				command.ActorRole = "self"
				command.AuthorityReservation.SubjectUserID =
					"participant"
				command.AuthorityReservation.ActorRole = "self"
				command.AuthorityReservation.ScopeID =
					"participant"
				command.AuthorityReservation.Decision =
					EnrollmentAuthorityIndividualSelf
			}
			if _, err := testCase.run(
				competition,
				command,
			); !errors.Is(err, ErrCompetitionNotEnrolling) {
				t.Fatalf(
					"%s after lock = %v, want not enrolling",
					testCase.action,
					err,
				)
			}
		})
	}
}

func TestManagedActiveCompetitionWithdrawalUsesSharedForfeitLifecycle(
	t *testing.T,
) {
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyOpen,
	)
	first := requestManagedIndividual(
		t,
		competition,
		1,
		testNow.Add(time.Minute),
	)
	requestManagedIndividual(
		t,
		competition,
		2,
		testNow.Add(2*time.Minute),
	)
	lockWithAdminOrder(t, competition)
	contest := &competition.Stages[0].Contests[0]
	prepareContestForPlay(t, competition, contest)
	if competition.Status != CompetitionStatusActive {
		t.Fatalf("competition status = %q, want active", competition.Status)
	}

	withdraw := managedCommandForAttempt(
		competition,
		"withdraw-managed-active",
		first.Attempt,
		"player-1",
		"self",
		"withdraw-active-evidence",
	)
	reservedAt := competition.LockedAt.Add(2 * time.Hour)
	withdraw.AuthorityReservation.ReservedAt = reservedAt
	withdraw.AuthorityReservation.ExpiresAt =
		reservedAt.Add(5 * time.Minute)
	withdrawalAt := reservedAt.Add(time.Minute)
	outcome, err := competition.withdrawManagedEntry(
		withdraw,
		withdrawalAt,
	)
	if err != nil ||
		outcome.Attempt.State != ManagedEntryStateWithdrawn ||
		contest.Status != ContestStatusAwaitingAdjudication {
		t.Fatalf("active managed withdrawal = %#v, %v", outcome, err)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedWithdrawalPromotesLegacyTeamWaitlistEntry(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(
		t,
		ParticipantKindTeam,
		EnrollmentPolicyOpen,
	)
	request := managedCommand(
		competition,
		"request-managed-team",
		"managed-team-entry",
		"managed-team-space",
		ParticipantKindTeam,
		ManagedEntryOriginRequest,
		[]RosterMember{{UserID: "captain"}},
		"delegate",
		"delegate",
		"proposal-evidence",
	)
	requested, err := competition.requestManagedEntry(
		request,
		testNow.Add(time.Minute),
	)
	if err != nil {
		t.Fatal(err)
	}
	accept := managedCommandForAttempt(
		competition,
		"accept-managed-team",
		requested.Attempt,
		"captain",
		"captain",
		"acceptance-evidence",
	)
	accept.AcceptedAt = testNow.Add(2 * time.Minute)
	accept.AcceptedRoster = []RosterMember{{UserID: "captain"}}
	accepted, err := competition.acceptManagedEntry(
		accept,
		accept.AcceptedAt,
	)
	if err != nil || accepted.Attempt.State != ManagedEntryStateEnrolled {
		t.Fatalf("managed Team acceptance = %#v, %v", accepted, err)
	}
	second := testEntry(2, ParticipantKindTeam)
	if _, err := competition.enroll(
		"legacy-team-two",
		second,
		testNow.Add(3*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	waitlisted := testEntry(3, ParticipantKindTeam)
	if outcome, err := competition.enroll(
		"legacy-team-three",
		waitlisted,
		testNow.Add(4*time.Minute),
	); err != nil || !outcome.Waitlisted {
		t.Fatalf("legacy Team waitlist = %#v, %v", outcome, err)
	}
	withdraw := managedCommandForAttempt(
		competition,
		"withdraw-managed-team",
		accepted.Attempt,
		"captain",
		"captain",
		"manager-evidence",
	)
	outcome, err := competition.withdrawManagedEntry(
		withdraw,
		testNow.Add(5*time.Minute),
	)
	if err != nil ||
		outcome.PromotedAttempt != nil ||
		outcome.PromotedEntry == nil ||
		outcome.PromotedEntry.ID != waitlisted.ID ||
		entryIndex(competition.Entries, waitlisted.ID) < 0 ||
		len(competition.Waitlist) != 0 {
		t.Fatalf("mixed Team promotion = %#v, %v", outcome, err)
	}
	assertCompetitionValid(t, competition)
}

func TestM4aWithdrawalPromotesManagedIndividualWaitlistEntry(t *testing.T) {
	t.Parallel()
	competition := newOpenIndividualCompetition(t)
	first := requestIndividual(t, competition, 1, testNow.Add(time.Minute))
	requestIndividual(t, competition, 2, testNow.Add(2*time.Minute))
	managed := requestManagedIndividual(
		t,
		competition,
		3,
		testNow.Add(3*time.Minute),
	)
	if managed.Attempt.State != ManagedEntryStateWaitlisted {
		t.Fatalf("managed waitlist entry = %#v", managed)
	}
	outcome, err := competition.withdrawIndividualEntry(
		withdrawIndividualEntryCommand{
			CommandID:                "withdraw-m4a-first",
			ExpectedAggregateVersion: competition.Version,
			EntryID:                  first.Entry.EntryID,
			ParticipantID:            first.Entry.ParticipantID,
			ActorUserID:              "user-1",
			AuthorityEvidenceID:      "withdraw-evidence",
		},
		testNow.Add(4*time.Minute),
	)
	promoted, index, lookupErr := competition.managedAttemptByEntryID(
		managed.Attempt.EntryID,
	)
	if err != nil || lookupErr != nil ||
		outcome.Promoted == nil ||
		outcome.Promoted.EntryID != managed.Attempt.EntryID ||
		index < 0 ||
		promoted.State != ManagedEntryStateEnrolled ||
		promoted.History[len(promoted.History)-1].CommandID !=
			"withdraw-m4a-first" ||
		promoted.History[len(promoted.History)-1].
			AuthorityReservation != nil {
		t.Fatalf(
			"M4a-to-managed promotion = %#v / %#v / %d, %v",
			outcome,
			promoted,
			index,
			err,
		)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryPendingAcceptedWithdrawalPreservesAcceptanceSnapshot(
	t *testing.T,
) {
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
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
	reapply := managedCommand(
		competition,
		"reapply-after-pending-withdrawal",
		requested.Attempt.EntryID,
		requested.Attempt.ParticipantID,
		ParticipantKindPerson,
		ManagedEntryOriginRequest,
		nil,
		"user-1",
		"self",
		"reapply-evidence",
	)
	reapply.AcceptedAt = testNow.Add(3 * time.Minute)
	reapplied, err := competition.requestManagedEntry(
		reapply,
		reapply.AcceptedAt,
	)
	if err != nil ||
		reapplied.Attempt.State !=
			ManagedEntryStateAwaitingOrganiserApproval ||
		len(reapplied.Attempt.History) != 3 {
		t.Fatalf(
			"reapplication after pending withdrawal = %#v, %v",
			reapplied,
			err,
		)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryReplayPreservesOriginalWaitlistPositionAndTrustedSnapshot(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyOpen)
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
	t.Parallel()
	competition := newManagedCompetition(t, ParticipantKindPerson, EnrollmentPolicyApprovalRequired)
	request := managedCommand(
		competition, "request-one", "entry-one", "player-one", ParticipantKindPerson,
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
		competition, "request-two", "entry-one", "player-one", ParticipantKindPerson,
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
	t.Parallel()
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
		"outcome invitation graft": func(candidate *Competition) {
			var receipt managedEntryMutationReceipt
			if err := json.Unmarshal(
				candidate.ProcessedCommands["invite-team"].Outcome,
				&receipt,
			); err != nil {
				panic(err)
			}
			receipt.Attempt.Reset.InvitationCommandID = "other-invitation"
			encoded, err := json.Marshal(receipt)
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

	t.Run("accepted authority snapshot graft with recomputed receipts", func(t *testing.T) {
		candidate, err := CloneCompetition(competition)
		if err != nil {
			t.Fatal(err)
		}
		for commandID, processed := range candidate.ProcessedCommands {
			if !isManagedEntryAction(processed.Action) {
				continue
			}
			var receipt managedEntryMutationReceipt
			if json.Unmarshal(processed.Outcome, &receipt) != nil ||
				receipt.Attempt.EntryID != "entry-team" ||
				receipt.Attempt.AcceptedEntry == nil {
				continue
			}
			receipt.Attempt.AcceptedEntry.Acceptance.EvidenceID =
				"grafted-acceptance-evidence"
			encoded, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}
			processed.Outcome = encoded
			hash := commandPayloadHash(
				processed.Action,
				managedMutationPayloadForReceipt(
					candidate.ID,
					processed.PreviousAggregateVersion,
					receipt,
				),
			)
			processed.PayloadHash = hash
			candidate.ProcessedCommands[commandID] = processed
		}
		if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
			t.Fatalf("Validate() = %v, want invalid competition", err)
		}
	})
}

func TestManagedEntryPendingLedgerRejectsLegacyIdentityGraft(t *testing.T) {
	t.Parallel()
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

	for name, mutate := range map[string]func(*managedEntryMutationReceipt){
		"participant": func(receipt *managedEntryMutationReceipt) {
			receipt.Attempt.ParticipantID = legacy.ParticipantID
		},
		"entry": func(receipt *managedEntryMutationReceipt) {
			receipt.Attempt.EntryID = legacy.ID
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := CloneCompetition(competition)
			if err != nil {
				t.Fatal(err)
			}
			processed := candidate.ProcessedCommands["invite-pending"]
			var receipt managedEntryMutationReceipt
			if err := json.Unmarshal(processed.Outcome, &receipt); err != nil {
				t.Fatal(err)
			}
			mutate(&receipt)
			encoded, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}
			processed.Outcome = encoded
			hash := commandPayloadHash(
				processed.Action,
				managedMutationPayloadForReceipt(
					candidate.ID,
					processed.PreviousAggregateVersion,
					receipt,
				),
			)
			processed.PayloadHash = hash
			candidate.ProcessedCommands["invite-pending"] = processed
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidCompetition) {
				t.Fatalf("Validate() = %v, want invalid competition", err)
			}
		})
	}
}

func TestManagedLedgerRejectsCrossCompetitionReceiptGraft(t *testing.T) {
	t.Parallel()
	source := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyInviteOnly,
	)
	invite := managedCommand(
		source,
		"invite-source",
		"source-entry",
		"source-player",
		ParticipantKindPerson,
		ManagedEntryOriginInvitation,
		nil,
		"organiser",
		"organiser",
		"organiser-evidence",
	)
	if _, err := source.inviteManagedEntry(
		invite,
		testNow.Add(time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	assertCompetitionValid(t, source)

	target := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyInviteOnly,
	)
	target.ID = "cup-2"
	target.Version = source.Version
	for commandID, processed := range source.ProcessedCommands {
		processed.Outcome = append(json.RawMessage(nil), processed.Outcome...)
		target.ProcessedCommands[commandID] = processed
	}
	if err := target.Validate(); !errors.Is(err, ErrInvalidCompetition) {
		t.Fatalf(
			"cross-competition graft Validate() = %v, want invalid competition",
			err,
		)
	}
}

func TestManagedDelayedReplayUsesHistoricalAttemptForEveryMutation(t *testing.T) {
	t.Parallel()
	assertReplay := func(
		t *testing.T,
		competition *Competition,
		command managedEntryCommand,
		action string,
		original ManagedEntryMutationOutcome,
	) {
		t.Helper()
		replayed, found, err := competition.replayManagedEntryMutation(
			command,
			action,
		)
		if err != nil || !found || !replayed.Replayed ||
			replayed.AggregateVersion != original.AggregateVersion ||
			replayed.Attempt.EntryID != original.Attempt.EntryID ||
			replayed.Attempt.State != original.Attempt.State {
			t.Fatalf(
				"historical %s replay = %#v, %v, found=%v",
				action,
				replayed,
				err,
				found,
			)
		}
	}
	requestIndividual := func(
		t *testing.T,
		competition *Competition,
		commandID string,
	) ManagedEntryMutationOutcome {
		t.Helper()
		command := managedCommand(
			competition,
			commandID,
			"historical-entry",
			"historical-user",
			ParticipantKindPerson,
			ManagedEntryOriginRequest,
			nil,
			"historical-user",
			"self",
			"self-evidence",
		)
		now := command.AuthorityReservation.ReservedAt.Add(time.Minute)
		command.AcceptedAt = now
		outcome, err := competition.requestManagedEntry(command, now)
		if err != nil {
			t.Fatal(err)
		}
		return outcome
	}

	t.Run("approve", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyApprovalRequired,
		)
		requested := requestIndividual(t, competition, "request-approve-a")
		approve := managedCommandForAttempt(
			competition,
			"approve-historical",
			requested.Attempt,
			"organiser",
			"organiser",
			"approve-evidence",
		)
		approved, err := competition.approveManagedEntry(
			approve,
			approve.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		withdraw := managedCommandForAttempt(
			competition,
			"withdraw-after-approve",
			approved.Attempt,
			"historical-user",
			"self",
			"withdraw-evidence",
		)
		if _, err := competition.withdrawManagedEntry(
			withdraw,
			withdraw.AuthorityReservation.ReservedAt.Add(time.Minute),
		); err != nil {
			t.Fatal(err)
		}
		requestIndividual(t, competition, "request-approve-b")
		assertReplay(
			t,
			competition,
			approve,
			managedEntryActionApprove,
			approved,
		)
	})

	t.Run("reject", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyApprovalRequired,
		)
		requested := requestIndividual(t, competition, "request-reject-a")
		reject := managedCommandForAttempt(
			competition,
			"reject-historical",
			requested.Attempt,
			"organiser",
			"organiser",
			"reject-evidence",
		)
		rejected, err := competition.rejectManagedEntry(
			reject,
			reject.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		requestIndividual(t, competition, "request-reject-b")
		assertReplay(
			t,
			competition,
			reject,
			managedEntryActionReject,
			rejected,
		)
	})

	t.Run("revoke", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyInviteOnly,
		)
		invite := managedCommand(
			competition,
			"invite-revoke-a",
			"historical-entry",
			"historical-user",
			ParticipantKindPerson,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"invite-evidence",
		)
		invited, err := competition.inviteManagedEntry(
			invite,
			invite.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		revoke := managedCommandForAttempt(
			competition,
			"revoke-historical",
			invited.Attempt,
			"organiser",
			"organiser",
			"revoke-evidence",
		)
		revoked, err := competition.revokeManagedInvitation(
			revoke,
			revoke.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		reinvite := managedCommand(
			competition,
			"invite-revoke-b",
			revoked.Attempt.EntryID,
			revoked.Attempt.ParticipantID,
			revoked.Attempt.Kind,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"invite-evidence-b",
		)
		if _, err := competition.inviteManagedEntry(
			reinvite,
			reinvite.AuthorityReservation.ReservedAt.Add(time.Minute),
		); err != nil {
			t.Fatal(err)
		}
		assertReplay(
			t,
			competition,
			revoke,
			managedEntryActionRevoke,
			revoked,
		)
	})

	t.Run("withdraw", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyInviteOnly,
		)
		invite := managedCommand(
			competition,
			"invite-withdraw-a",
			"historical-entry",
			"historical-user",
			ParticipantKindPerson,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"invite-evidence",
		)
		invited, err := competition.inviteManagedEntry(
			invite,
			invite.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		withdraw := managedCommandForAttempt(
			competition,
			"withdraw-historical",
			invited.Attempt,
			"historical-user",
			"self",
			"withdraw-evidence",
		)
		withdrawn, err := competition.withdrawManagedEntry(
			withdraw,
			withdraw.AuthorityReservation.ReservedAt.Add(time.Minute),
		)
		if err != nil {
			t.Fatal(err)
		}
		reinvite := managedCommand(
			competition,
			"invite-withdraw-b",
			withdrawn.Attempt.EntryID,
			withdrawn.Attempt.ParticipantID,
			withdrawn.Attempt.Kind,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"invite-evidence-b",
		)
		if _, err := competition.inviteManagedEntry(
			reinvite,
			reinvite.AuthorityReservation.ReservedAt.Add(time.Minute),
		); err != nil {
			t.Fatal(err)
		}
		assertReplay(
			t,
			competition,
			withdraw,
			managedEntryActionWithdraw,
			withdrawn,
		)
	})
}

func TestManagedWaitlistPromotionPreservesWithdrawalHeadroom(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(
		t,
		ParticipantKindTeam,
		EnrollmentPolicyApprovalRequired,
	)
	for index := 1; index <= 2; index++ {
		if _, err := competition.enroll(
			fmt.Sprintf("legacy-enrol-%d", index),
			testEntry(index, ParticipantKindTeam),
			competition.CreatedAt.Add(time.Duration(index)*time.Minute),
		); err != nil {
			t.Fatal(err)
		}
	}

	var latest ManagedEntryAttempt
	for cycle := range 4 {
		request := managedCommand(
			competition,
			fmt.Sprintf("headroom-request-%d", cycle),
			"headroom-entry",
			"headroom-team",
			ParticipantKindTeam,
			ManagedEntryOriginRequest,
			[]RosterMember{{UserID: "captain"}},
			"captain",
			"captain",
			"proposal-evidence",
		)
		requestedAt := request.AuthorityReservation.ReservedAt.Add(time.Minute)
		requested, err := competition.requestManagedEntry(request, requestedAt)
		if err != nil {
			t.Fatal(err)
		}
		accept := managedCommandForAttempt(
			competition,
			fmt.Sprintf("headroom-accept-%d", cycle),
			requested.Attempt,
			"captain",
			"captain",
			"acceptance-evidence",
		)
		acceptedAt := accept.AuthorityReservation.ReservedAt.Add(time.Minute)
		accept.AcceptedAt = acceptedAt
		accept.AcceptedRoster = []RosterMember{{UserID: "captain"}}
		accepted, err := competition.acceptManagedEntry(accept, acceptedAt)
		if err != nil {
			t.Fatal(err)
		}
		approve := managedCommandForAttempt(
			competition,
			fmt.Sprintf("headroom-approve-%d", cycle),
			accepted.Attempt,
			"organiser",
			"organiser",
			"organiser-evidence",
		)
		approvedAt := approve.AuthorityReservation.ReservedAt.Add(time.Minute)
		approved, err := competition.approveManagedEntry(approve, approvedAt)
		if err != nil {
			t.Fatal(err)
		}
		latest = approved.Attempt
		if cycle == 3 {
			break
		}
		withdraw := managedCommandForAttempt(
			competition,
			fmt.Sprintf("headroom-withdraw-%d", cycle),
			latest,
			"captain",
			"captain",
			"manager-evidence",
		)
		withdrawnAt :=
			withdraw.AuthorityReservation.ReservedAt.Add(time.Minute)
		withdrawn, err := competition.withdrawManagedEntry(
			withdraw,
			withdrawnAt,
		)
		if err != nil {
			t.Fatal(err)
		}
		latest = withdrawn.Attempt
	}
	if latest.State != ManagedEntryStateWaitlisted ||
		len(latest.History) != 15 {
		t.Fatalf("pre-promotion attempt = %#v", latest)
	}

	if _, err := competition.withdraw(
		"legacy-withdraw-promote-managed",
		testEntry(1, ParticipantKindTeam).ID,
		competition.CreatedAt.Add(
			time.Duration(competition.Version+1)*time.Minute,
		),
	); err != nil {
		t.Fatal(err)
	}
	promoted, index, lookupErr :=
		competition.managedAttemptByEntryID(latest.EntryID)
	if lookupErr != nil || index < 0 ||
		promoted.State != ManagedEntryStateEnrolled ||
		len(promoted.History) != 16 ||
		promoted.History[15].ActorRole != "waitlist-promotion" {
		t.Fatalf("promoted attempt = %#v", promoted)
	}
	withdraw := managedCommandForAttempt(
		competition,
		"headroom-final-withdraw",
		promoted,
		"captain",
		"captain",
		"manager-evidence",
	)
	withdrawnAt := withdraw.AuthorityReservation.ReservedAt.Add(time.Minute)
	withdrawn, err := competition.withdrawManagedEntry(withdraw, withdrawnAt)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn.Attempt.State != ManagedEntryStateWithdrawn ||
		len(withdrawn.Attempt.History) != 17 {
		t.Fatalf("withdrawn promoted attempt = %#v", withdrawn.Attempt)
	}
	assertCompetitionValid(t, competition)
}

func TestManagedEntryBoundsFailBeforeAggregateGrowth(t *testing.T) {
	t.Parallel()
	t.Run("selected members", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindTeam,
			EnrollmentPolicyOpen,
		)
		selected := make([]RosterMember, maxManagedSelectedMembers+1)
		for index := range selected {
			selected[index].UserID = fmt.Sprintf("member-%03d", index)
		}
		command := managedCommand(
			competition,
			"oversized-selected",
			"oversized-entry",
			"oversized-team",
			ParticipantKindTeam,
			ManagedEntryOriginRequest,
			selected,
			"captain",
			"captain",
			"evidence",
		)
		if _, err := competition.requestManagedEntry(
			command,
			testNow.Add(time.Minute),
		); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("oversized selected members error = %v", err)
		}
	})

	t.Run("opaque strings", func(t *testing.T) {
		for name, mutate := range map[string]func(*managedEntryCommand){
			"command ID": func(command *managedEntryCommand) {
				command.CommandID = strings.Repeat(
					"x",
					maxManagedOpaqueStringBytes+1,
				)
			},
			"selected user ID": func(command *managedEntryCommand) {
				command.SelectedMembers = []RosterMember{{
					UserID: strings.Repeat(
						"x",
						maxManagedOpaqueStringBytes+1,
					),
				}}
			},
			"actor role": func(command *managedEntryCommand) {
				command.ActorRole = strings.Repeat(
					"x",
					maxManagedActorRoleBytes+1,
				)
			},
			"invalid UTF-8 evidence": func(command *managedEntryCommand) {
				command.AuthorityEvidenceID = string([]byte{0xff})
			},
			"authority provider": func(command *managedEntryCommand) {
				command.AuthorityReservation.ProviderID = strings.Repeat(
					"x",
					maxManagedOpaqueStringBytes+1,
				)
			},
		} {
			t.Run(name, func(t *testing.T) {
				competition := newManagedCompetition(
					t,
					ParticipantKindTeam,
					EnrollmentPolicyInviteOnly,
				)
				command := managedCommand(
					competition,
					"bounded-command",
					"bounded-entry",
					"bounded-team",
					ParticipantKindTeam,
					ManagedEntryOriginInvitation,
					[]RosterMember{{UserID: "captain"}},
					"organiser",
					"organiser",
					"evidence",
				)
				mutate(&command)
				version := competition.Version
				if _, err := competition.inviteManagedEntry(
					command,
					testNow.Add(time.Minute),
				); !errors.Is(err, ErrInvalidCommand) {
					t.Fatalf("oversized command error = %v", err)
				}
				if competition.Version != version {
					t.Fatalf(
						"invalid command changed version to %d",
						competition.Version,
					)
				}
			})
		}
	})

	t.Run("attempt count", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyApprovalRequired,
		)
		for index := range maxManagedEntryAttempts {
			commandID := fmt.Sprintf("bounded-attempt-%03d", index)
			version := int64(index + 1)
			processedAt := competition.CreatedAt.Add(
				time.Duration(index+1) * time.Second,
			)
			reservedAt := processedAt.Add(-time.Second)
			receipt := managedEntryMutationReceipt{
				Schema: managedEntryReceiptSchema,
				Attempt: managedEntryAttemptReceipt{
					EntryID:       EntryID(fmt.Sprintf("entry-%03d", index)),
					ParticipantID: ParticipantID(fmt.Sprintf("participant-%03d", index)),
					Kind:          ParticipantKindPerson,
					State:         ManagedEntryStateInvited,
					Transition: ManagedEntryTransition{
						CommandID:           commandID,
						ActorUserID:         "organiser",
						ActorRole:           "organiser",
						AuthorityEvidenceID: "evidence",
						AuthorityReservation: &EnrollmentAuthorityReservation{
							ProviderID:    "domain-test-authority",
							ReservationID: "reservation-" + commandID,
							CommandID:     commandID,
							SubjectUserID: "organiser",
							ActorRole:     "organiser",
							ScopeID: string(
								competition.OwnerSpaceID,
							),
							Decision:   EnrollmentAuthorityOrganiser,
							Revision:   "revision-1",
							EvidenceID: "evidence",
							ReservedAt: reservedAt,
							ExpiresAt: reservedAt.Add(
								5 * time.Minute,
							),
						},
						ToState:    ManagedEntryStateInvited,
						OccurredAt: processedAt,
					},
					Reset: &managedEntryAttemptResetReceipt{
						Origin:              ManagedEntryOriginInvitation,
						InvitationCommandID: commandID,
					},
				},
				AggregateVersion: version,
				ContentRevision:  version,
			}
			encoded, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}
			hash := commandPayloadHash(
				managedEntryActionInvite,
				managedMutationPayloadForReceipt(
					competition.ID,
					version-1,
					receipt,
				),
			)
			competition.ProcessedCommands[commandID] = ProcessedCommand{
				Action:                   managedEntryActionInvite,
				PayloadHash:              hash,
				Outcome:                  encoded,
				PreviousAggregateVersion: version - 1,
				AggregateVersion:         version,
				ProcessedAt:              processedAt,
			}
		}
		competition.Version = maxManagedEntryAttempts
		attempts, snapshotErr := competition.managedEntryAttemptsSnapshot()
		if snapshotErr != nil || len(attempts) != maxManagedEntryAttempts {
			t.Fatalf(
				"maximum attempt snapshot = %d, %v",
				len(attempts),
				snapshotErr,
			)
		}
		commands := competition.commandsInOrder()
		timelines, timelineErr := competition.entryTimelines()
		if timelineErr != nil || !competition.validateProcessedCommands(commands, timelines) {
			t.Fatal("maximum attempt processed commands invalid")
		}
		if !competition.validateManagedEntryAttempts(attempts) {
			t.Fatal("maximum attempt ledger invalid")
		}
		if err := competition.Validate(); err != nil {
			t.Fatalf("maximum attempt fixture invalid: %v", err)
		}
		command := managedCommand(
			competition,
			"attempt-overflow",
			"overflow-entry",
			"overflow-participant",
			ParticipantKindPerson,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"evidence",
		)
		if _, err := competition.inviteManagedEntry(
			command,
			competition.CreatedAt.Add(
				time.Duration(competition.Version+1)*time.Minute,
			),
		); !errors.Is(err, ErrCompetitionFull) {
			t.Fatalf("attempt overflow error = %v", err)
		}
	})

	t.Run("history", func(t *testing.T) {
		competition := newManagedCompetition(
			t,
			ParticipantKindPerson,
			EnrollmentPolicyInviteOnly,
		)
		var latest ManagedEntryAttempt
		for cycle := range maxManagedActiveTransitions / 2 {
			invite := managedCommand(
				competition,
				fmt.Sprintf("invite-%02d", cycle),
				"bounded-entry",
				"bounded-participant",
				ParticipantKindPerson,
				ManagedEntryOriginInvitation,
				nil,
				"organiser",
				"organiser",
				"evidence",
			)
			invited, err := competition.inviteManagedEntry(
				invite,
				testNow.Add(time.Duration(cycle*2+1)*time.Minute),
			)
			if err != nil {
				t.Fatal(err)
			}
			revoke := managedCommandForAttempt(
				competition,
				fmt.Sprintf("revoke-%02d", cycle),
				invited.Attempt,
				"organiser",
				"organiser",
				"evidence",
			)
			revoked, err := competition.revokeManagedInvitation(
				revoke,
				testNow.Add(time.Duration(cycle*2+2)*time.Minute),
			)
			if err != nil {
				t.Fatal(err)
			}
			latest = revoked.Attempt
		}
		if len(latest.History) != maxManagedActiveTransitions {
			t.Fatalf("bounded history length = %d", len(latest.History))
		}
		overflow := managedCommand(
			competition,
			"invite-overflow",
			latest.EntryID,
			latest.ParticipantID,
			latest.Kind,
			ManagedEntryOriginInvitation,
			nil,
			"organiser",
			"organiser",
			"evidence",
		)
		if _, err := competition.inviteManagedEntry(
			overflow,
			testNow.Add(17*time.Minute),
		); !errors.Is(err, ErrCompetitionFull) {
			t.Fatalf("history overflow error = %v", err)
		}
	})
}

func TestManagedReceiptBudgetBoundaries(t *testing.T) {
	t.Parallel()
	t.Run("bytes", func(t *testing.T) {
		competition := &Competition{
			ProcessedCommands: map[string]ProcessedCommand{
				"existing": {
					Action: managedEntryActionInvite,
					Outcome: make(
						json.RawMessage,
						maxManagedReceiptBudgetBytes-1,
					),
				},
			},
		}
		if !competition.managedReceiptFitsBudget(1) {
			t.Fatal("exact managed receipt budget should fit")
		}
		if competition.managedReceiptFitsBudget(2) {
			t.Fatal("managed receipt budget overflow should fail")
		}
	})

	t.Run("count", func(t *testing.T) {
		competition := &Competition{
			ProcessedCommands: make(
				map[string]ProcessedCommand,
				maxManagedMutationReceipts,
			),
		}
		for index := range maxManagedMutationReceipts {
			competition.ProcessedCommands[fmt.Sprintf("receipt-%04d", index)] =
				ProcessedCommand{
					Action:  managedEntryActionInvite,
					Outcome: json.RawMessage(`{}`),
				}
		}
		if competition.managedReceiptFitsBudget(1) {
			t.Fatal("managed receipt count overflow should fail")
		}
	})
}

func TestManagedAggregateBudgetFailureRollsBackEntryCollections(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyOpen,
	)
	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	const remainingHeadroom = 128
	competition.Name = strings.Repeat(
		"x",
		maxManagedAggregateJSONBytes-len(raw)+
			len(competition.Name)-remainingHeadroom,
	)
	before, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	command := managedCommand(
		competition,
		"aggregate-overflow",
		"aggregate-entry",
		"aggregate-participant",
		ParticipantKindPerson,
		ManagedEntryOriginRequest,
		nil,
		"aggregate-user",
		"self",
		"aggregate-evidence",
	)
	command.AcceptedAt = testNow.Add(time.Minute)
	if _, err := competition.requestManagedEntry(
		command,
		command.AcceptedAt,
	); !errors.Is(err, ErrCompetitionFull) {
		t.Fatalf("aggregate overflow error = %v, want ErrCompetitionFull", err)
	}
	after, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatal("aggregate budget failure partially mutated competition")
	}
}

func TestManagedPostLockBudgetFailureRollsBackWholeMutation(t *testing.T) {
	t.Parallel()
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyOpen,
	)
	first := requestManagedIndividual(
		t,
		competition,
		1,
		testNow.Add(time.Minute),
	)
	requestManagedIndividual(
		t,
		competition,
		2,
		testNow.Add(2*time.Minute),
	)
	lockWithAdminOrder(t, competition)
	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	const remainingHeadroom = 128
	competition.Name = strings.Repeat(
		"x",
		maxManagedAggregateJSONBytes-len(raw)+
			len(competition.Name)-remainingHeadroom,
	)
	before, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	withdraw := managedCommandForAttempt(
		competition,
		"post-lock-aggregate-overflow",
		first.Attempt,
		"player-1",
		"self",
		"withdraw-evidence",
	)
	reservedAt := competition.LockedAt.Add(time.Minute)
	withdraw.AuthorityReservation.ReservedAt = reservedAt
	withdraw.AuthorityReservation.ExpiresAt =
		reservedAt.Add(5 * time.Minute)
	if _, err := competition.withdrawManagedEntry(
		withdraw,
		reservedAt.Add(time.Minute),
	); !errors.Is(err, ErrCompetitionFull) {
		t.Fatalf("post-lock aggregate overflow = %v, want full", err)
	}
	after, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatal("post-lock aggregate failure partially mutated competition")
	}
}

// Not parallel: it limits the elapsed time of a validation.
func TestMaximumValidMixedEntryLedgerStaysLiveAndPersistable(t *testing.T) {
	competition := newManagedCompetition(
		t,
		ParticipantKindPerson,
		EnrollmentPolicyOpen,
	)
	m4a := requestIndividual(
		t,
		competition,
		900,
		competition.CreatedAt.Add(time.Second),
	)
	type recordedReceipt struct {
		commandID string
		bytes     int
	}
	recorded := make([]recordedReceipt, 0, maxManagedMutationReceipts)
	receiptBytes := 0
	version := competition.Version
	full := false
	for attemptIndex := range maxManagedEntryAttempts {
		entryID := EntryID(fmt.Sprintf("entry-%03d", attemptIndex))
		participantID := ParticipantID(
			fmt.Sprintf("participant-%03d", attemptIndex),
		)
		for transitionIndex := range maxManagedActiveTransitions {
			commandID := fmt.Sprintf(
				"bound-%03d-%02d",
				attemptIndex,
				transitionIndex,
			)
			action := managedEntryActionInvite
			fromState := ManagedEntryStateWithdrawn
			toState := ManagedEntryStateInvited
			actorUserID := "organiser"
			actorRole := "organiser"
			scopeID := string(competition.OwnerSpaceID)
			decision := EnrollmentAuthorityOrganiser
			var reset *managedEntryAttemptResetReceipt
			if transitionIndex%2 == 0 {
				if transitionIndex == 0 {
					fromState = ""
				}
				reset = &managedEntryAttemptResetReceipt{
					Origin:              ManagedEntryOriginInvitation,
					InvitationCommandID: commandID,
				}
			} else {
				action = managedEntryActionWithdraw
				fromState = ManagedEntryStateInvited
				toState = ManagedEntryStateWithdrawn
				actorUserID = string(participantID)
				actorRole = "self"
				scopeID = string(participantID)
				decision = EnrollmentAuthorityIndividualSelf
			}
			version++
			processedAt := competition.CreatedAt.Add(
				time.Duration(version) * time.Second,
			)
			reservedAt := processedAt.Add(-time.Second)
			receipt := managedEntryMutationReceipt{
				Schema: managedEntryReceiptSchema,
				Attempt: managedEntryAttemptReceipt{
					EntryID:       entryID,
					ParticipantID: participantID,
					Kind:          ParticipantKindPerson,
					State:         toState,
					Transition: ManagedEntryTransition{
						CommandID:           commandID,
						ActorUserID:         actorUserID,
						ActorRole:           actorRole,
						AuthorityEvidenceID: "evidence",
						AuthorityReservation: &EnrollmentAuthorityReservation{
							ProviderID:    "authority",
							ReservationID: "reservation-" + commandID,
							CommandID:     commandID,
							SubjectUserID: actorUserID,
							ActorRole:     actorRole,
							ScopeID:       scopeID,
							Decision:      decision,
							Revision:      "revision",
							EvidenceID:    "evidence",
							ReservedAt:    reservedAt,
							ExpiresAt: reservedAt.Add(
								5 * time.Minute,
							),
						},
						FromState:  fromState,
						ToState:    toState,
						OccurredAt: processedAt,
					},
					Reset: reset,
				},
				AggregateVersion: version,
				ContentRevision:  version,
			}
			encoded, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}
			if receiptBytes+len(encoded) >
				maxManagedReceiptBudgetBytes {
				version--
				full = true
				break
			}
			hash := commandPayloadHash(
				action,
				managedMutationPayloadForReceipt(
					competition.ID,
					version-1,
					receipt,
				),
			)
			competition.ProcessedCommands[commandID] = ProcessedCommand{
				Action:                   action,
				PayloadHash:              hash,
				Outcome:                  encoded,
				PreviousAggregateVersion: version - 1,
				AggregateVersion:         version,
				ProcessedAt:              processedAt,
			}
			recorded = append(recorded, recordedReceipt{
				commandID: commandID,
				bytes:     len(encoded),
			})
			receiptBytes += len(encoded)
		}
		if full {
			break
		}
	}
	competition.Version = version

	raw, err := json.Marshal(competition)
	if err != nil {
		t.Fatal(err)
	}
	for len(raw) > maxManagedAggregateJSONBytes {
		last := recorded[len(recorded)-1]
		recorded = recorded[:len(recorded)-1]
		delete(competition.ProcessedCommands, last.commandID)
		receiptBytes -= last.bytes
		competition.Version--
		raw, err = json.Marshal(competition)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(recorded) <= 4_000 ||
		len(raw) < maxManagedAggregateJSONBytes-256*1024 {
		t.Fatalf(
			"near-bound fixture = %d receipts, %d receipt bytes, %d aggregate bytes",
			len(recorded),
			receiptBytes,
			len(raw),
		)
	}

	started := time.Now()
	if err := competition.Validate(); err != nil {
		t.Fatalf("near-bound mixed ledger invalid: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("near-bound validation took %v", elapsed)
	}
	m4aSnapshot, err := competition.EntryLifecycleSnapshot(
		m4a.Entry.EntryID,
	)
	if err != nil ||
		m4aSnapshot.State != EntryLifecycleEnrolled ||
		m4aSnapshot.ParticipantID != m4a.Entry.ParticipantID {
		t.Fatalf("near-bound M4a projection = %#v, %v", m4aSnapshot, err)
	}
	managedAttempts, err := competition.ManagedEntryAttemptsSnapshot()
	if err != nil || len(managedAttempts) == 0 {
		t.Fatalf(
			"near-bound managed projection = %d attempts, %v",
			len(managedAttempts),
			err,
		)
	}

	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	const effectiveDALCapacity = 32 * 256 * 1024
	if compressed.Len() >= effectiveDALCapacity {
		t.Fatalf(
			"near-bound compressed aggregate = %d bytes, capacity %d",
			compressed.Len(),
			effectiveDALCapacity,
		)
	}
	t.Logf(
		"near-bound mixed ledger: %d managed receipts, %d JSON bytes, %d gzip bytes",
		len(recorded),
		len(raw),
		compressed.Len(),
	)
}
