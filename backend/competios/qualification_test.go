package competios_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

type qualificationAuthorizer struct {
	err  error
	seen []competios.QualificationAuthorization
	mu   sync.Mutex
}

func (a *qualificationAuthorizer) ReserveQualificationAuthority(_ context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seen = append(a.seen, authorization)
	if a.err != nil {
		return competios.QualificationAuthorityReservation{}, a.err
	}
	return competios.QualificationAuthorityReservation{ID: "reservation-" + authorization.Command.CommandID, CommandID: authorization.Command.CommandID, TargetCompetitionID: authorization.Command.TargetCompetitionID, ActorUserID: authorization.Command.ActorUserID}, nil
}

type qualificationEvidenceVerifier struct {
	err   error
	calls int
	mu    sync.Mutex
}

func (v *qualificationEvidenceVerifier) VerifyQualificationEvidence(_ context.Context, _ competios.QualificationAuthorityReservation, _ competios.QualificationCommand) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.calls++
	return v.err
}

type qualificationMirror struct {
	err       error
	relations []competios.QualificationRelation
	mu        sync.Mutex
}

func (m *qualificationMirror) MirrorQualification(_ context.Context, relation competios.QualificationRelation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.relations = append(m.relations, relation)
	return m.err
}

type targetContests struct {
	started bool
	err     error
}

type corruptQualificationRepository struct {
	state   *competios.QualificationState
	updates int
}

func (r *corruptQualificationRepository) GetQualificationState(context.Context, competios.CompetitionID) (*competios.QualificationState, error) {
	return competios.CloneQualificationState(r.state)
}

func (r *corruptQualificationRepository) UpdateQualificationState(_ context.Context, _ competios.CompetitionID, _ func(*competios.QualificationState) error) (*competios.QualificationState, error) {
	r.updates++
	return nil, errors.New("corrupt repository write hook must not run")
}

func (t *targetContests) HasStartedContest(_ context.Context, _ competios.CompetitionID) (bool, error) {
	return t.started, t.err
}

func qualificationService(t *testing.T) (*competios.QualificationService, *memoryrepo.QualificationRepository, *qualificationAuthorizer, *qualificationEvidenceVerifier, *qualificationMirror, *targetContests) {
	t.Helper()
	repository := memoryrepo.NewQualificationRepository()
	authorizer := &qualificationAuthorizer{}
	evidence := &qualificationEvidenceVerifier{}
	mirror := &qualificationMirror{}
	contests := &targetContests{}
	service, err := competios.NewQualificationService(repository, authorizer, evidence, mirror, contests)
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, authorizer, evidence, mirror, contests
}
func qualificationCommand(id string) competios.QualificationCommand {
	return competiostest.QualificationFixture(id)
}
func qualificationNow() time.Time { return time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC) }

func TestQualificationLedgerConformanceAndNegativeFake(t *testing.T) {
	t.Parallel()
	violations := competiostest.CheckQualificationLedger(func() competiostest.QualificationLedger {
		service, _, _, _, _, _ := qualificationService(t)
		return service
	})
	if len(violations) != 0 {
		t.Fatalf("conformance violations: %v", violations)
	}
	if violations := competiostest.CheckQualificationLedger(func() competiostest.QualificationLedger {
		return permissiveQualificationLedger{}
	}); len(violations) == 0 {
		t.Fatal("conformance suite accepted a permissive fake")
	}
}

type permissiveQualificationLedger struct{}

func (permissiveQualificationLedger) AssignQualifiedChampion(_ context.Context, command competios.QualificationCommand, now time.Time) (competios.QualificationOutcome, error) {
	return competios.QualificationOutcome{Relation: competios.QualificationRelation{ID: command.RelationID, Evidence: command.Evidence, CreatedAt: now}}, nil
}

func TestQualificationProvenanceIdempotencyAndNoFakeResult(t *testing.T) {
	t.Parallel()
	service, repository, _, _, mirror, _ := qualificationService(t)
	ctx := context.Background()
	command := qualificationCommand("qualifier-one")
	first, err := service.AssignQualifiedChampion(ctx, command, qualificationNow())
	if err != nil {
		t.Fatal(err)
	}
	if first.Replayed || first.Relation.Evidence.SourceResultID != "result" || first.Relation.Evidence.SourceResultRevision != 1 {
		t.Fatalf("unexpected provenance: %+v", first)
	}
	noResult := qualificationCommand("no-source-result")
	noResult.Evidence.SourceResultID = ""
	if _, err := service.AssignQualifiedChampion(ctx, noResult, qualificationNow()); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("missing result error = %v", err)
	}
	command = qualificationCommand("qualifier-one")
	replay, err := service.AssignQualifiedChampion(ctx, command, qualificationNow().Add(time.Hour))
	if err != nil || !replay.Replayed || replay.Relation != first.Relation {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	conflict := command
	conflict.ChampionUserID = "new-person"
	if _, err := service.AssignQualifiedChampion(ctx, conflict, qualificationNow()); !errors.Is(err, competios.ErrCommandConflict) {
		t.Fatalf("conflict error = %v", err)
	}
	state, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(state.Relations) != 1 || len(mirror.relations) != 1 {
		t.Fatalf("state/mirror = %+v / %d / %v", state, len(mirror.relations), err)
	}
	linked := qualificationCommand("linked-source")
	linked.CreatorProgrammeRecordID = "linked-record"
	linked.CreatorUserID = "linked-creator"
	linked.ChampionUserID = "linked-champion"
	linked.Evidence.Kind = competios.QualificationSourceLinked
	linked.Evidence.SourceResultRevision = 7
	if _, err := service.AssignQualifiedChampion(ctx, linked, qualificationNow()); err != nil {
		t.Fatalf("linked source: %v", err)
	}
}

func TestQualificationServiceRejectsPersistedCorruptionBeforeWriteOrMirror(t *testing.T) {
	t.Parallel()
	baseService, baseRepository, _, _, _, _ := qualificationService(t)
	ctx := context.Background()
	initial := qualificationCommand("persisted-corruption-base")
	if _, err := baseService.AssignQualifiedChampion(ctx, initial, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	base, err := baseRepository.GetQualificationState(ctx, initial.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	duplicateService, duplicateRepository, _, _, _, _ := qualificationService(t)
	duplicateCommand := initial
	duplicateCommand.CommandID = "duplicate-receipt-coverage"
	if _, err := duplicateService.AssignQualifiedChampion(ctx, duplicateCommand, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	duplicateState, err := duplicateRepository.GetQualificationState(ctx, duplicateCommand.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	orphanService, orphanRepository, _, _, _, _ := qualificationService(t)
	orphanCommand := qualificationCommand("orphan-receipt-coverage")
	if _, err := orphanService.AssignQualifiedChampion(ctx, orphanCommand, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	orphanState, err := orphanRepository.GetQualificationState(ctx, orphanCommand.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	correctedService, correctedRepository, _, _, _, _ := qualificationService(t)
	correctedOriginal := qualificationCommand("stale-roster-original")
	if _, err := correctedService.AssignQualifiedChampion(ctx, correctedOriginal, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	correctedCommand := qualificationCommand("stale-roster-correction")
	correctedCommand.RelationID = "stale-roster-replacement-relation"
	correctedCommand.ChampionUserID = "replacement-champion"
	correctedCommand.SupersedesID = correctedOriginal.RelationID
	correctedCommand.CorrectionReason = "verified correction"
	correctedCommand.AdjudicationID = "adjudication"
	if _, err := correctedService.AssignQualifiedChampion(ctx, correctedCommand, qualificationNow().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	correctedState, err := correctedRepository.GetQualificationState(ctx, correctedOriginal.TargetCompetitionID)
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]func(*competios.QualificationState){
		"missing-receipt": func(state *competios.QualificationState) {
			delete(state.Receipts, initial.CommandID)
		},
		"missing-outbox": func(state *competios.QualificationState) {
			state.Outbox = nil
		},
		"duplicate-receipt-coverage": func(state *competios.QualificationState) {
			state.Receipts[duplicateCommand.CommandID] = duplicateState.Receipts[duplicateCommand.CommandID]
		},
		"orphan-receipt": func(state *competios.QualificationState) {
			state.Receipts[orphanCommand.CommandID] = orphanState.Receipts[orphanCommand.CommandID]
		},
		"duplicate-outbox": func(state *competios.QualificationState) {
			state.Outbox = append(state.Outbox, state.Outbox[0])
		},
		"orphan-outbox": func(state *competios.QualificationState) {
			state.Outbox = append(state.Outbox, orphanState.Outbox[0])
		},
		"unknown-receipt-action": func(state *competios.QualificationState) {
			state.Receipts["unknown"] = competios.QualificationCommandReceipt{Action: "unknown", Payload: []byte(`{}`), PayloadHash: "hash", Outcome: []byte(`{}`)}
		},
		"noncanonical-receipt-payload": func(state *competios.QualificationState) {
			receipt := state.Receipts[initial.CommandID]
			receipt.Payload = append(receipt.Payload, ' ')
			state.Receipts[initial.CommandID] = receipt
		},
		"invalid-receipt-hash": func(state *competios.QualificationState) {
			receipt := state.Receipts[initial.CommandID]
			receipt.PayloadHash = "not-the-command-hash"
			state.Receipts[initial.CommandID] = receipt
		},
		"noncanonical-receipt-outcome": func(state *competios.QualificationState) {
			receipt := state.Receipts[initial.CommandID]
			receipt.Outcome = append(receipt.Outcome, ' ')
			state.Receipts[initial.CommandID] = receipt
		},
		"detached-receipt-outcome": func(state *competios.QualificationState) {
			receipt := state.Receipts[initial.CommandID]
			var outcome competios.QualificationOutcome
			if unmarshalErr := json.Unmarshal(receipt.Outcome, &outcome); unmarshalErr != nil {
				t.Fatal(unmarshalErr)
			}
			outcome.Relation.ChampionUserID = "detached-champion"
			var marshalErr error
			receipt.Outcome, marshalErr = json.Marshal(outcome)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			state.Receipts[initial.CommandID] = receipt
		},
		"detached-outbox-relation": func(state *competios.QualificationState) {
			state.Outbox[0].Relation.ChampionUserID = "detached-champion"
		},
		"duplicate-relation-id": func(state *competios.QualificationState) {
			state.Relations = append(state.Relations, state.Relations[0])
		},
		"unknown-roster-relation": func(state *competios.QualificationState) {
			roster, rosterErr := competios.NewEventRosterSnapshot("corrupt-roster", initial.TargetCompetitionID, "corrupt-party", "corrupt-slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "qualifier", ExactCount: 1}}}, []competios.EventRosterMember{{UserID: initial.CreatorUserID, Role: "creator", CreatorProgrammeRecordID: initial.CreatorProgrammeRecordID}, {UserID: initial.ChampionUserID, Role: "qualifier", QualificationRelationID: "unknown-relation"}}, qualificationNow())
			if rosterErr != nil {
				t.Fatal(rosterErr)
			}
			state.EventRosters.Snapshots = append(state.EventRosters.Snapshots, roster)
		},
		"effective-roster-superseded-relation": func(state *competios.QualificationState) {
			clone, cloneErr := competios.CloneQualificationState(correctedState)
			if cloneErr != nil {
				t.Fatal(cloneErr)
			}
			*state = *clone
			roster, rosterErr := competios.NewEventRosterSnapshot("stale-effective-roster", correctedOriginal.TargetCompetitionID, "stale-party", "stale-slot", competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "qualifier", ExactCount: 1}}}, []competios.EventRosterMember{{UserID: correctedOriginal.CreatorUserID, Role: "creator", CreatorProgrammeRecordID: correctedOriginal.CreatorProgrammeRecordID}, {UserID: correctedOriginal.ChampionUserID, Role: "qualifier", QualificationRelationID: correctedOriginal.RelationID}}, qualificationNow())
			if rosterErr != nil {
				t.Fatal(rosterErr)
			}
			state.EventRosters.Snapshots = append(state.EventRosters.Snapshots, roster)
		},
	}
	for name, corrupt := range tests {
		t.Run(name, func(t *testing.T) {
			state, cloneErr := competios.CloneQualificationState(base)
			if cloneErr != nil {
				t.Fatal(cloneErr)
			}
			corrupt(state)
			if validationErr := state.Validate(); !errors.Is(validationErr, competios.ErrInvalidQualification) {
				t.Fatalf("corrupt state validation error = %v", validationErr)
			}
			repository := &corruptQualificationRepository{state: state}
			mirror := &qualificationMirror{}
			service, serviceErr := competios.NewQualificationService(repository, &qualificationAuthorizer{}, &qualificationEvidenceVerifier{}, mirror, &targetContests{})
			if serviceErr != nil {
				t.Fatal(serviceErr)
			}
			command := qualificationCommand("must-not-write-" + name)
			if _, assignErr := service.AssignQualifiedChampion(ctx, command, qualificationNow().Add(time.Minute)); !errors.Is(assignErr, competios.ErrInvalidQualification) {
				t.Fatalf("corrupt state error = %v", assignErr)
			}
			if repository.updates != 0 || len(mirror.relations) != 0 {
				t.Fatalf("corrupt state escaped: updates=%d mirrors=%d", repository.updates, len(mirror.relations))
			}
		})
	}
}

func TestQualificationManualEvidenceAndAuthorityBeforeReceipt(t *testing.T) {
	t.Parallel()
	service, _, authorizer, evidence, _, _ := qualificationService(t)
	ctx := context.Background()
	command := qualificationCommand("manual-evidence")
	command.Evidence = competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "signed-winner-attestation", ManualReason: "external qualifier"}
	if _, err := service.AssignQualifiedChampion(ctx, command, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	if evidence.calls != 1 {
		t.Fatalf("evidence calls = %d", evidence.calls)
	}
	authorizer.err = errors.New("authority revoked")
	if _, err := service.AssignQualifiedChampion(ctx, command, qualificationNow()); !errors.Is(err, authorizer.err) {
		t.Fatalf("replay after revocation error = %v", err)
	}
	if len(authorizer.seen) != 2 {
		t.Fatalf("authorizer calls = %d", len(authorizer.seen))
	}
	bad := qualificationCommand("unsafe-manual")
	bad.Evidence = competios.QualificationEvidence{Kind: competios.QualificationSourceExternalManual, ExternalEvidenceID: "evidence"}
	authorizer.err = nil
	if _, err := service.AssignQualifiedChampion(ctx, bad, qualificationNow()); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("manual without reason error = %v", err)
	}
}

func TestQualificationCorrectionsRemainAppendOnlyAndNeedAdjudicationAfterStart(t *testing.T) {
	t.Parallel()
	service, repository, authorizer, _, _, contests := qualificationService(t)
	ctx := context.Background()
	original := qualificationCommand("original")
	if _, err := service.AssignQualifiedChampion(ctx, original, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	contests.started = true
	correction := qualificationCommand("correction")
	correction.RelationID = "relation-correction"
	correction.ChampionUserID = "replacement"
	correction.SupersedesID = original.RelationID
	correction.CorrectionReason = "verified correction"
	if _, err := service.AssignQualifiedChampion(ctx, correction, qualificationNow().Add(time.Minute)); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("unsafe correction error = %v", err)
	}
	correction.AdjudicationID = "adjudication-17"
	outcome, err := service.AssignQualifiedChampion(ctx, correction, qualificationNow().Add(time.Minute))
	if err != nil || outcome.Relation.SupersedesID != original.RelationID {
		t.Fatalf("correction = %+v, %v", outcome, err)
	}
	state, err := repository.GetQualificationState(ctx, "event")
	if err != nil || len(state.Relations) != 2 || state.Relations[0].ChampionUserID != "champion" || state.Relations[1].ChampionUserID != "replacement" {
		t.Fatalf("history = %+v, %v", state, err)
	}
	if got := authorizer.seen[len(authorizer.seen)-1]; got.Command.CommandID != correction.CommandID {
		t.Fatalf("correction reservation = %+v", got)
	}
}

func TestQualificationStateRejectsCrossCreatorSupersessionCorruption(t *testing.T) {
	t.Parallel()
	now := qualificationNow()
	first := qualificationCommand("first-corrupt")
	first.RelationID = "first-relation"
	second := qualificationCommand("second-corrupt")
	second.RelationID = "second-relation"
	second.CreatorProgrammeRecordID = "other-record"
	second.CreatorUserID = "other-creator"
	second.ChampionUserID = "other-champion"
	second.SupersedesID = first.RelationID
	second.CorrectionReason = "must not cross programme boundary"
	state := &competios.QualificationState{TargetCompetitionID: first.TargetCompetitionID, Receipts: map[string]competios.QualificationCommandReceipt{}, Relations: []competios.QualificationRelation{
		{ID: first.RelationID, TargetCompetitionID: first.TargetCompetitionID, CreatorProgrammeRecordID: first.CreatorProgrammeRecordID, CreatorUserID: first.CreatorUserID, ChampionUserID: first.ChampionUserID, Evidence: first.Evidence, RuleVersion: first.RuleVersion, ActorUserID: first.ActorUserID, AuthorityEvidenceID: first.AuthorityEvidenceID, CreatedAt: now},
		{ID: second.RelationID, TargetCompetitionID: second.TargetCompetitionID, CreatorProgrammeRecordID: second.CreatorProgrammeRecordID, CreatorUserID: second.CreatorUserID, ChampionUserID: second.ChampionUserID, Evidence: second.Evidence, RuleVersion: second.RuleVersion, ActorUserID: second.ActorUserID, AuthorityEvidenceID: second.AuthorityEvidenceID, SupersedesID: second.SupersedesID, CorrectionReason: second.CorrectionReason, CreatedAt: now.Add(time.Minute)},
	}}
	if !errors.Is(state.Validate(), competios.ErrInvalidQualification) {
		t.Fatalf("cross-programme supersession = %v", state.Validate())
	}
}

func TestQualificationDuplicateChampionRequiresExplicitResolution(t *testing.T) {
	t.Parallel()
	service, _, authorizer, _, _, _ := qualificationService(t)
	ctx := context.Background()
	first := qualificationCommand("first")
	if _, err := service.AssignQualifiedChampion(ctx, first, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	second := qualificationCommand("second")
	second.CreatorProgrammeRecordID = "creator-record-2"
	second.CreatorUserID = "creator-2"
	if _, err := service.AssignQualifiedChampion(ctx, second, qualificationNow()); !errors.Is(err, competios.ErrDuplicateChampion) {
		t.Fatalf("duplicate error = %v", err)
	}
	second.DuplicateChampionResolutionID = "resolution-1"
	if _, err := service.AssignQualifiedChampion(ctx, second, qualificationNow()); err != nil {
		t.Fatal(err)
	}
	if authorizer.seen[len(authorizer.seen)-1].Command.DuplicateChampionResolutionID == "" {
		t.Fatal("resolution was not bound to the authorised command")
	}
}

func TestQualificationConcurrentCommandIsOneAppendOnlyFact(t *testing.T) {
	t.Parallel()
	service, repository, _, _, _, _ := qualificationService(t)
	command := qualificationCommand("concurrent")
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.AssignQualifiedChampion(context.Background(), command, qualificationNow())
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err := repository.GetQualificationState(context.Background(), "event")
	if err != nil || len(state.Relations) != 1 || len(state.Receipts) != 1 {
		t.Fatalf("concurrent state = %+v, %v", state, err)
	}
}

func TestQualificationStatePersistenceEnvelopeLeavesFirestoreHeadroom(t *testing.T) {
	t.Parallel()
	service, repository, _, _, _, _ := qualificationService(t)
	ctx := context.Background()
	now := qualificationNow()
	for i := 0; i < competios.MaxQualificationRelations; i++ {
		id := fmt.Sprintf("relation-%03d", i)
		command := qualificationCommand("receipt-" + id)
		command.RelationID = competios.QualificationRelationID(id)
		command.CreatorProgrammeRecordID = competios.CreatorProgrammeRecordID("creator-record-" + id)
		command.CreatorUserID = "creator-" + id
		command.ChampionUserID = "champion-" + id
		command.AuthorityEvidenceID = "proof-" + id
		command.Evidence.SourceCompetitionID = competios.CompetitionID("qualifier-" + id)
		command.Evidence.SourceResultID = competios.ResultID("result-" + id)
		command.Evidence.ConsentEvidenceID = fmt.Sprintf("consent-%03d-%0200d", i, i)
		if _, err := service.AssignQualifiedChampion(ctx, command, now); err != nil {
			t.Fatal(err)
		}
	}
	state, err := repository.GetQualificationState(ctx, "event")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < competios.MaxQualificationEventRosters; i++ {
		roster, err := competios.NewEventRosterSnapshot(competios.EventRosterID(fmt.Sprintf("roster-%03d", i)), "event", competios.ParticipantID(fmt.Sprintf("party-%03d", i)), fmt.Sprintf("slot-%03d", i), competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "member-a", ExactCount: 1}, {Role: "member-b", ExactCount: 1}}}, []competios.EventRosterMember{{UserID: fmt.Sprintf("roster-a-%03d", i), Role: "member-a"}, {UserID: fmt.Sprintf("roster-b-%03d", i), Role: "member-b"}}, now)
		if err != nil {
			t.Fatal(err)
		}
		state.EventRosters.Snapshots = append(state.EventRosters.Snapshots, roster)
	}
	if err := state.Validate(); err != nil {
		t.Fatalf("near-limit high-entropy state rejected: %v", err)
	}
	state.Receipts["over-limit"] = competios.QualificationCommandReceipt{Action: "assign-qualified-champion", PayloadHash: "over", Outcome: []byte("over")}
	if err := state.Validate(); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("over-limit receipt state = %v", err)
	}
}

func TestQualificationMirrorFailureLeavesRepairableOutbox(t *testing.T) {
	t.Parallel()
	service, repository, _, _, mirror, _ := qualificationService(t)
	ctx := context.Background()
	command := qualificationCommand("mirror-repair")
	mirror.err = errors.New("linkage unavailable")
	outcome, err := service.AssignQualifiedChampion(ctx, command, qualificationNow())
	if !errors.Is(err, mirror.err) || outcome.Relation.ID == "" {
		t.Fatalf("initial delivery = %+v, %v", outcome, err)
	}
	state, err := repository.GetQualificationState(ctx, command.TargetCompetitionID)
	if err != nil || len(state.Outbox) != 1 || !state.Outbox[0].DeliveredAt.IsZero() {
		t.Fatalf("durable pending outbox = %+v, %v", state, err)
	}
}

func TestEventRosterPolicySnapshotAndSingleParticipantSlot(t *testing.T) {
	t.Parallel()
	policy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "community-champion", ExactCount: 1}}}
	members := []competios.EventRosterMember{{UserID: "creator", Role: "creator", CreatorProgrammeRecordID: "record"}, {UserID: "champion", Role: "community-champion", QualificationRelationID: "relation"}}
	snapshot, err := competios.NewEventRosterSnapshot("roster", "event", "party", "slot-1", policy, members, qualificationNow())
	if err != nil {
		t.Fatal(err)
	}
	members[0].UserID = "mutated"
	policy.Roles[0].ExactCount = 9
	if snapshot.Members[0].UserID == "mutated" || snapshot.Policy.Roles[0].ExactCount != 1 {
		t.Fatalf("snapshot was mutable: %+v", snapshot)
	}
	book := &competios.EventRosterBook{}
	if err := book.Lock(snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Members[0].UserID = "mutated-after-lock"
	if book.Snapshots[0].Members[0].UserID == "mutated-after-lock" {
		t.Fatalf("stored history was mutable: %+v", book.Snapshots[0])
	}
	validPolicy := competios.EventRosterPolicy{Roles: []competios.EventRosterRolePolicy{{Role: "creator", ExactCount: 1}, {Role: "community-champion", ExactCount: 1}}}
	duplicateSlot, _ := competios.NewEventRosterSnapshot("roster-2", "event", "party-2", "slot-1", validPolicy, []competios.EventRosterMember{{UserID: "c2", Role: "creator"}, {UserID: "h2", Role: "community-champion"}}, qualificationNow())
	if err := book.Lock(duplicateSlot); !errors.Is(err, competios.ErrEventRosterAlreadyLocked) {
		t.Fatalf("duplicate slot error = %v", err)
	}
	duplicatePerson, err := competios.NewEventRosterSnapshot("roster-duplicate-person", "event", "party-duplicate-person", "slot-duplicate-person", validPolicy, []competios.EventRosterMember{{UserID: "creator", Role: "creator"}, {UserID: "different-champion", Role: "community-champion"}}, qualificationNow())
	if err != nil || !errors.Is(book.Lock(duplicatePerson), competios.ErrEventRosterAlreadyLocked) {
		t.Fatalf("duplicate person across event entries should be rejected: %v", err)
	}
	if _, err := competios.NewEventRosterSnapshot("bad", "event", "party-3", "slot-3", validPolicy, []competios.EventRosterMember{{UserID: "same", Role: "creator"}, {UserID: "same", Role: "community-champion"}}, qualificationNow()); !errors.Is(err, competios.ErrInvalidEventRoster) {
		t.Fatalf("duplicate person error = %v", err)
	}
	if _, err := competios.NewEventRosterSnapshot("missing", "event", "party-3", "slot-3", validPolicy, []competios.EventRosterMember{{UserID: "only-creator", Role: "creator"}}, qualificationNow()); !errors.Is(err, competios.ErrInvalidEventRoster) {
		t.Fatalf("missing role cardinality error = %v", err)
	}
	otherEvent, err := competios.NewEventRosterSnapshot("roster-other-event", "event-2", "party", "slot-1", validPolicy, []competios.EventRosterMember{{UserID: "creator-2", Role: "creator"}, {UserID: "champion-2", Role: "community-champion"}}, qualificationNow())
	if err != nil || book.Lock(otherEvent) != nil {
		t.Fatalf("target-local participant/slot should be reusable: %v", err)
	}
}
