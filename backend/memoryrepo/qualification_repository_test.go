package memoryrepo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
)

func TestQualificationRepositoryInitializesValidLedgerAndIsolatesReads(t *testing.T) {
	ctx := context.Background()
	repository := NewQualificationRepository()
	initial, err := repository.GetQualificationState(ctx, "event")
	if err != nil || initial.TargetCompetitionID != "event" || initial.Receipts == nil {
		t.Fatalf("initial ledger = (%+v, %v)", initial, err)
	}
	updated, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		return nil
	})
	if err != nil || len(updated.Receipts) != 0 {
		t.Fatalf("updated ledger = (%+v, %v)", updated, err)
	}
	updated.Receipts["caller-mutation"] = competios.QualificationCommandReceipt{}
	stored, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(stored.Receipts) != 0 {
		t.Fatalf("read isolation = (%+v, %v)", stored, err)
	}
}

func TestQualificationRepositoryRejectsInvalidTargetsAndRollsBackFailedUpdates(t *testing.T) {
	ctx := context.Background()
	repository := NewQualificationRepository()
	if _, err := repository.GetQualificationState(ctx, ""); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("empty target read = %v", err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "", func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("empty target update = %v", err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "event", nil); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("nil callback = %v", err)
	}
	sentinel := errors.New("abort")
	if _, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		state.Receipts["must-not-persist"] = competios.QualificationCommandReceipt{}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("callback rollback = %v", err)
	}
	stored, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(stored.Receipts) != 0 {
		t.Fatalf("failed update persisted = (%+v, %v)", stored, err)
	}
	if _, err := repository.UpdateQualificationState(ctx, "event", func(state *competios.QualificationState) error {
		state.Relations = append(state.Relations, competios.QualificationRelation{})
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("invalid ledger invariant = %v", err)
	}
}

func TestQualificationOutboxListsInStableOrderAndAcknowledgesOnlyValidRelations(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	repository := NewQualificationRepository()
	mirrorOutage := errors.New("mirror unavailable")
	mirror := &qualificationCorruptionMirror{err: mirrorOutage}
	service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, mirror, qualificationCorruptionContests{})
	if err != nil {
		t.Fatal(err)
	}
	commands := []competios.QualificationCommand{
		competiostest.QualificationFixture("outbox-z"),
		competiostest.QualificationFixture("outbox-a"),
	}
	commands[0].TargetCompetitionID = "event-z"
	commands[1].TargetCompetitionID = "event-a"
	for _, command := range commands {
		if _, err = service.AssignQualifiedChampion(ctx, command, now); !errors.Is(err, mirrorOutage) {
			t.Fatalf("seed %q error = %v", command.TargetCompetitionID, err)
		}
	}
	if mirror.calls != len(commands) {
		t.Fatalf("seed mirror calls = %d, want %d", mirror.calls, len(commands))
	}

	if _, err = repository.ListPendingQualificationOutboxTargets(ctx, 0); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("zero limit = %v", err)
	}
	targets, err := repository.ListPendingQualificationOutboxTargets(ctx, 1)
	if err != nil || len(targets) != 1 || targets[0] != (competios.QualificationOutboxTarget{CompetitionID: "event-a", PendingCount: 1}) {
		t.Fatalf("first pending page = %+v, %v", targets, err)
	}
	state, err := repository.GetQualificationState(ctx, "event-a")
	if err != nil || len(state.Outbox) != 1 {
		t.Fatalf("event-a state = %+v, %v", state, err)
	}
	relationID := state.Outbox[0].Relation.ID
	if err = repository.MarkQualificationOutboxDelivered(ctx, "event-a", relationID, now.Add(-time.Second)); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("pre-creation acknowledgement = %v", err)
	}
	if err = repository.MarkQualificationOutboxDelivered(ctx, "event-a", relationID, now.Add(time.Minute)); err != nil {
		t.Fatalf("acknowledgement = %v", err)
	}
	if err = repository.MarkQualificationOutboxDelivered(ctx, "event-a", relationID, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("idempotent acknowledgement = %v", err)
	}
	targets, err = repository.ListPendingQualificationOutboxTargets(ctx, 2)
	if err != nil || len(targets) != 1 || targets[0] != (competios.QualificationOutboxTarget{CompetitionID: "event-z", PendingCount: 1}) {
		t.Fatalf("remaining pending targets = %+v, %v", targets, err)
	}
	if err = repository.BackfillLegacyQualificationOutboxIndexes(ctx, 100); err != nil {
		t.Fatalf("memory backfill = %v", err)
	}

	if _, err = repository.UpdateQualificationStateWithCorrectionFence(ctx, commands[0], func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("unbound correction fence = %v", err)
	}
	bound := commands[0]
	bound.AdjudicationID = "adjudication-proof"
	if _, err = repository.UpdateQualificationStateWithCorrectionFence(ctx, bound, func(*competios.QualificationState) error { return nil }); err != nil {
		t.Fatalf("bound correction fence = %v", err)
	}
}

func TestAtomicQualificationRepositoryCommitsQualificationRosterAndCorrectionTogether(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	competitions := New()
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID: "atomic-qualified-party", Name: "Atomic Qualified Party", OwnerSpaceID: "owner-space",
		GameID: "game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindTeam,
		Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format:       competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1},
		RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4}, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = competitions.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	repository := NewAtomicQualificationRepository(competitions)
	mirror := &qualificationCorruptionMirror{}
	service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, mirror, repository)
	if err != nil {
		t.Fatal(err)
	}
	original := competiostest.QualificationFixture("atomic-original")
	original.TargetCompetitionID = competition.ID
	original.RelationID = "atomic-original-relation"
	original.ExpectedCompetitionVersion = competition.Version
	if _, err = service.AssignQualifiedChampion(ctx, original, now); err != nil {
		t.Fatalf("initial qualification = %v", err)
	}
	if _, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, competition.ID, competition.Version+1, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrCompetitionStaleVersion) {
		t.Fatalf("stale qualification version fence = %v", err)
	}

	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{
		{Role: competios.EventRosterRoleCreator, ExactCount: 1},
		{Role: competios.EventRosterRoleCommunityChampion, ExactCount: 1},
	}}
	oldRoster, err := competios.NewEventRosterSnapshot(
		"atomic-roster-old", competition.ID, "party", "bracket-slot", policy,
		[]competios.EventRosterMember{
			{UserID: original.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: original.CreatorProgrammeRecordID},
			{UserID: original.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: original.RelationID},
		}, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	entry := competios.Entry{
		ID: "atomic-entry", ParticipantID: oldRoster.ParticipantID, Kind: competios.ParticipantKindTeam,
		Roster:     []competios.RosterMember{{UserID: original.CreatorUserID}, {UserID: original.ChampionUserID}},
		Acceptance: competios.EntryAcceptance{ActorUserID: "organiser", ActorRole: "organiser", EvidenceID: "acceptance", AcceptedAt: now},
	}
	if outcome, lockErr := service.LockQualifiedEventRoster(ctx, competios.EventRosterLockCommand{CommandID: "atomic-roster-lock", Roster: oldRoster, Entry: entry}, "organiser"); lockErr != nil || outcome.Replayed {
		t.Fatalf("qualified roster lock = (%+v, %v)", outcome, lockErr)
	}
	current, err := competitions.Get(ctx, competition.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, competition.ID, current.Version, func(*competios.QualificationState) error { return nil }); err != nil {
		t.Fatalf("current qualification version fence = %v", err)
	}
	correction := competiostest.QualificationFixture("atomic-correction")
	correction.TargetCompetitionID = competition.ID
	correction.RelationID = "atomic-replacement-relation"
	correction.ChampionUserID = "replacement-champion"
	correction.SupersedesID = original.RelationID
	correction.CorrectionReason = "source result corrected"
	correction.AdjudicationID = "adjudication-proof"
	replacement, err := competios.NewEventRosterSnapshot(
		"atomic-roster-replacement", competition.ID, oldRoster.ParticipantID, oldRoster.SlotID, policy,
		[]competios.EventRosterMember{
			{UserID: correction.CreatorUserID, Role: competios.EventRosterRoleCreator, CreatorProgrammeRecordID: correction.CreatorProgrammeRecordID},
			{UserID: correction.ChampionUserID, Role: competios.EventRosterRoleCommunityChampion, QualificationRelationID: correction.RelationID},
		}, oldRoster.LockedAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	replacement.EntryID = entry.ID
	command := competios.QualifiedEventRosterCorrectionCommand{
		CommandID: correction.CommandID, ExpectedCompetitionVersion: current.Version, Qualification: correction,
		SupersededRosterID: oldRoster.ID, ReplacementRoster: replacement, EntryID: entry.ID,
	}
	outcome, err := service.CorrectQualifiedEventRoster(ctx, command, now.Add(time.Minute))
	if err != nil || outcome.Replayed || outcome.Relation.ID != correction.RelationID || outcome.Roster.ID != replacement.ID {
		t.Fatalf("qualified roster correction = (%+v, %v)", outcome, err)
	}
	replay, err := service.CorrectQualifiedEventRoster(ctx, command, now.Add(2*time.Minute))
	if err != nil || !replay.Replayed || replay.Relation != outcome.Relation {
		t.Fatalf("qualified roster correction replay = (%+v, %v)", replay, err)
	}
	state, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil || len(state.Relations) != 2 || len(state.EventRosters.Snapshots) != 2 || len(state.Outbox) != 2 || state.EventRosters.EffectiveSnapshot(replacement.ID) == nil {
		t.Fatalf("atomic qualification state = %+v, %v", state, err)
	}
	updated, err := competitions.Get(ctx, competition.ID)
	if err != nil || updated == nil {
		t.Fatalf("read corrected competition = (%+v, %v)", updated, err)
	}
	replacementPresent := false
	if len(updated.Entries) == 1 {
		for _, member := range updated.Entries[0].Roster {
			replacementPresent = replacementPresent || member.UserID == correction.ChampionUserID
		}
	}
	if len(updated.Entries) != 1 || !replacementPresent {
		t.Fatalf("atomic competition effective roster = %+v", updated.Entries)
	}
	started, err := repository.HasStartedContest(ctx, competition.ID)
	if err != nil || started {
		t.Fatalf("unstarted contest state = (%t, %v)", started, err)
	}
	if _, err = repository.HasStartedContest(ctx, "missing"); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing competition contest state = %v", err)
	}
}

func TestAtomicQualificationRepositoryRejectsFailedMutationsWithoutDetachedLedgerWrites(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 13, 0, 0, 0, time.UTC)
	var nilRepository *AtomicQualificationRepository
	if _, err := nilRepository.HasStartedContest(ctx, "event"); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("nil contest-state port = %v", err)
	}
	if _, err := nilRepository.UpdateQualificationStateWithCompetitionVersionFence(ctx, "event", 1, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("nil version fence = %v", err)
	}
	if _, err := nilRepository.LockQualifiedEventRoster(ctx, competios.EventRosterLockCommand{}, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("nil roster lock = %v", err)
	}
	if _, err := nilRepository.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{}, now); !errors.Is(err, competios.ErrPortNotConfigured) {
		t.Fatalf("nil roster correction = %v", err)
	}

	competitions := New()
	competition, err := competios.NewCompetitionGenesisCandidate(competios.NewCompetitionInput{
		ID: "atomic-failure-cup", Name: "Atomic Failure Cup", OwnerSpaceID: "owner-space", GameID: "game", RulesetVersion: "v1",
		ParticipantKind: competios.ParticipantKindTeam, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyInviteOnly,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, RosterPolicy: competios.RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 4}, CreatedAt: now,
	}, "atomic-failure-create")
	if err != nil {
		t.Fatal(err)
	}
	if err = competitions.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	repository := NewAtomicQualificationRepository(competitions)
	if _, err = repository.HasStartedContest(ctx, "missing"); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing contest state = %v", err)
	}
	if _, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, "missing", 1, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing version-fence competition = %v", err)
	}

	sentinel := errors.New("reject durable mutation")
	if _, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, competition.ID, competition.Version, func(*competios.QualificationState) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("version-fence callback rejection = %v", err)
	}
	if _, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, competition.ID, competition.Version, func(state *competios.QualificationState) error {
		state.Relations = append(state.Relations, competios.QualificationRelation{})
		return nil
	}); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("invalid version-fence candidate = %v", err)
	}
	if _, err = repository.LockQualifiedEventRoster(ctx, competios.EventRosterLockCommand{Roster: competios.EventRosterSnapshot{TargetCompetitionID: competition.ID}}, func(*competios.QualificationState) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("roster-lock callback rejection = %v", err)
	}
	if _, err = repository.LockQualifiedEventRoster(ctx, competios.EventRosterLockCommand{Roster: competios.EventRosterSnapshot{TargetCompetitionID: "missing"}}, func(*competios.QualificationState) error { return nil }); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing roster-lock competition = %v", err)
	}
	if _, err = repository.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{Qualification: competios.QualificationCommand{TargetCompetitionID: competition.ID}}, now); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("invalid correction candidate = %v", err)
	}
	if _, err = repository.CorrectQualifiedEventRoster(ctx, competios.QualifiedEventRosterCorrectionCommand{Qualification: competios.QualificationCommand{TargetCompetitionID: "missing"}}, now); !errors.Is(err, competios.ErrCompetitionNotFound) {
		t.Fatalf("missing correction competition = %v", err)
	}
	state, err := repository.GetQualificationState(ctx, competition.ID)
	if err != nil || len(state.Relations) != 0 || len(state.Receipts) != 0 || len(state.EventRosters.Snapshots) != 0 {
		t.Fatalf("rejected mutations persisted qualification state = %+v, %v", state, err)
	}
	stored, err := competitions.Get(ctx, competition.ID)
	if err != nil || stored.Version != competition.Version || len(stored.Entries) != 0 || len(stored.ProcessedCommands) != 1 {
		t.Fatalf("rejected mutations persisted competition state = %+v, %v", stored, err)
	}
}

type qualificationCorruptionAuthorizer struct{}

func (qualificationCorruptionAuthorizer) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	return competios.QualificationAuthorityReservation{
		ID:                  "reservation-" + authorization.Command.CommandID,
		CommandID:           authorization.Command.CommandID,
		TargetCompetitionID: authorization.Command.TargetCompetitionID,
		ActorUserID:         authorization.Command.ActorUserID,
	}, nil
}

type qualificationCorruptionEvidence struct{}

func (qualificationCorruptionEvidence) VerifyQualificationEvidence(context.Context, competios.QualificationAuthorityReservation, competios.QualificationCommand) error {
	return nil
}

type qualificationCorruptionMirror struct {
	calls int
	err   error
}

func (m *qualificationCorruptionMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	m.calls++
	return m.err
}

type qualificationCorruptionContests struct{}

func (qualificationCorruptionContests) HasStartedContest(context.Context, competios.CompetitionID) (bool, error) {
	return false, nil
}

type qualificationWriteCounter struct {
	*QualificationRepository
	updates int
}

func (r *qualificationWriteCounter) UpdateQualificationState(ctx context.Context, target competios.CompetitionID, update func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.updates++
	return r.QualificationRepository.UpdateQualificationState(ctx, target, update)
}

// canonicalQualificationLedgerEntry uses the ordinary command path to make a
// receipt/outbox relation that is internally valid before a test transplants it
// into a different persisted ledger.
func canonicalQualificationLedgerEntry(t *testing.T, command competios.QualificationCommand, now time.Time) (competios.QualificationCommandReceipt, competios.QualificationRelation) {
	t.Helper()
	repository := NewQualificationRepository()
	service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, &qualificationCorruptionMirror{}, qualificationCorruptionContests{})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := service.AssignQualifiedChampion(context.Background(), command, now)
	if err != nil {
		t.Fatal(err)
	}
	state, err := repository.GetQualificationState(context.Background(), command.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	return state.Receipts[command.CommandID], outcome.Relation
}

func TestQualificationServiceRejectsCorruptPersistedMemoryStateWithoutWriteOrMirror(t *testing.T) {
	corruptions := map[string]func(*testing.T, *competios.QualificationState, competios.QualificationCommand, time.Time){
		"missing-receipt": func(_ *testing.T, state *competios.QualificationState, command competios.QualificationCommand, _ time.Time) {
			commandID := command.CommandID
			delete(state.Receipts, commandID)
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"missing-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox = nil
		},
		"duplicate-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			duplicate := command
			duplicate.CommandID = "duplicate-receipt-" + command.CommandID
			receipt, _ := canonicalQualificationLedgerEntry(t, duplicate, now)
			state.Receipts[duplicate.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"orphan-receipt": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-receipt-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			receipt, _ := canonicalQualificationLedgerEntry(t, orphan, now)
			state.Receipts[orphan.CommandID] = receipt
			state.Outbox[0].DeliveredAt = time.Time{}
		},
		"duplicate-outbox": func(_ *testing.T, state *competios.QualificationState, _ competios.QualificationCommand, _ time.Time) {
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, state.Outbox[0])
		},
		"orphan-outbox": func(t *testing.T, state *competios.QualificationState, command competios.QualificationCommand, now time.Time) {
			orphan := command
			orphan.CommandID = "orphan-outbox-" + command.CommandID
			orphan.RelationID = competios.QualificationRelationID("orphan-relation-" + command.CommandID)
			_, relation := canonicalQualificationLedgerEntry(t, orphan, now)
			state.Outbox[0].DeliveredAt = time.Time{}
			state.Outbox = append(state.Outbox, competios.QualificationOutboxItem{Relation: relation})
		},
	}
	for name, corrupt := range corruptions {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
			repository := NewQualificationRepository()
			initialMirror := &qualificationCorruptionMirror{}
			service, err := competios.NewQualificationService(repository, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, initialMirror, qualificationCorruptionContests{})
			if err != nil {
				t.Fatal(err)
			}
			initial := competiostest.QualificationFixture("persist-memory-" + name)
			if _, err := service.AssignQualifiedChampion(ctx, initial, now); err != nil {
				t.Fatal(err)
			}

			repository.mu.Lock()
			corrupt(t, repository.states[initial.TargetCompetitionID], initial, now)
			before, err := json.Marshal(repository.states[initial.TargetCompetitionID])
			repository.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}

			counted := &qualificationWriteCounter{QualificationRepository: repository}
			mirror := &qualificationCorruptionMirror{}
			service, err = competios.NewQualificationService(counted, qualificationCorruptionAuthorizer{}, qualificationCorruptionEvidence{}, mirror, qualificationCorruptionContests{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.AssignQualifiedChampion(ctx, initial, now.Add(time.Minute)); !errors.Is(err, competios.ErrInvalidQualification) {
				t.Fatalf("corrupt persisted state error = %v", err)
			}

			repository.mu.RLock()
			after, err := json.Marshal(repository.states[initial.TargetCompetitionID])
			repository.mu.RUnlock()
			if err != nil {
				t.Fatal(err)
			}
			if counted.updates != 0 || mirror.calls != 0 || !bytes.Equal(before, after) {
				t.Fatalf("corrupt state escaped: updates=%d mirrors=%d changed=%t", counted.updates, mirror.calls, !bytes.Equal(before, after))
			}
		})
	}
}

func TestQualificationOutboxRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewQualificationRepository()
	at := time.Date(2026, time.August, 5, 12, 0, 0, 0, time.UTC)
	if err := repository.MarkQualificationOutboxDelivered(ctx, "cup", "", at); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Errorf("delivery of no relation = %v", err)
	}
	if err := repository.MarkQualificationOutboxDelivered(ctx, "cup", "unknown", at); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Errorf("delivery of an unknown relation = %v", err)
	}
	repository.states["cup"] = &competios.QualificationState{}
	if targets, err := repository.ListPendingQualificationOutboxTargets(ctx, 1); !errors.Is(err, competios.ErrInvalidQualification) || targets != nil {
		t.Errorf("pending targets of a corrupt state = (%+v, %v)", targets, err)
	}
}

// A ledger that cannot be stored must not leave the Competition revision that
// was prepared with it behind.
func TestRosterRevisionsCommitTogetherOrNotAtAll(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	competitions, competition, _ := protectedCompetition(t)
	if err := competitions.Create(ctx, competition); err != nil {
		t.Fatal(err)
	}
	repository := NewAtomicQualificationRepository(competitions)
	for name, spoil := range map[string]func(*competios.QualificationState){
		"invalid ledger": func(state *competios.QualificationState) { state.TargetCompetitionID = "" },
		"unencodable ledger": func(state *competios.QualificationState) {
			state.Outbox = []competios.QualificationOutboxItem{{DeliveredAt: unencodable}}
		},
	} {
		if _, err := reviseTarget(repository, competition.ID, func(candidate *competios.Competition, state *competios.QualificationState) (struct{}, error) {
			candidate.Name = "Changed"
			spoil(state)
			return struct{}{}, nil
		}); err == nil {
			t.Errorf("%s was committed", name)
		}
		if stored, err := competitions.Get(ctx, competition.ID); err != nil || stored.Name != competition.Name {
			t.Errorf("%s: Competition = (%+v, %v)", name, stored, err)
		}
		if len(repository.states) != 0 {
			t.Errorf("%s: ledger = %+v", name, repository.states)
		}
	}
}
