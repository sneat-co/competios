package competios_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

type outboxAuthority struct {
	err   error
	calls int
}

func (a *outboxAuthority) ReserveQualificationOutboxRepair(_ context.Context, job competios.QualificationOutboxJob) (competios.QualificationOutboxAuthorityReservation, error) {
	a.calls++
	if a.err != nil {
		return competios.QualificationOutboxAuthorityReservation{}, a.err
	}
	return competios.QualificationOutboxAuthorityReservation{ID: "job-grant", DeploymentID: job.DeploymentID, JobID: job.JobID, Purpose: job.Purpose}, nil
}

type outboxRepository struct {
	*memoryrepo.QualificationRepository
	ackErr    error
	scans     int
	afterScan func()
}

func (r *outboxRepository) ListPendingQualificationOutboxTargets(ctx context.Context, limit int) ([]competios.QualificationOutboxTarget, error) {
	r.scans++
	targets, err := r.QualificationRepository.ListPendingQualificationOutboxTargets(ctx, limit)
	if r.afterScan != nil {
		r.afterScan()
		r.afterScan = nil
	}
	return targets, err
}

func (r *outboxRepository) MarkQualificationOutboxDelivered(ctx context.Context, target competios.CompetitionID, relationID competios.QualificationRelationID, deliveredAt time.Time) error {
	if r.ackErr != nil {
		err := r.ackErr
		r.ackErr = nil
		return err
	}
	return r.QualificationRepository.MarkQualificationOutboxDelivered(ctx, target, relationID, deliveredAt)
}

func newOutboxWorker(t *testing.T, repository competios.QualificationOutboxRepairRepository, authority *outboxAuthority, mirror competios.QualificationLinkMirror) *competios.QualificationOutboxRepairService {
	t.Helper()
	worker, err := competios.NewQualificationOutboxRepairService(repository, authority, mirror, qualificationNow)
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func outboxJob() competios.QualificationOutboxJob {
	return competios.QualificationOutboxJob{DeploymentID: "competios-prod", JobID: "cron-qualification-outbox", Purpose: competios.QualificationOutboxRepairPurpose}
}

func onePendingOutbox(t *testing.T, repository *memoryrepo.QualificationRepository, mirror *qualificationMirror, id, target string) {
	t.Helper()
	service, err := competios.NewQualificationService(repository, &qualificationAuthorizer{}, &qualificationEvidenceVerifier{}, mirror, &targetContests{})
	if err != nil {
		t.Fatal(err)
	}
	command := qualificationCommand(id)
	command.TargetCompetitionID = competios.CompetitionID(target)
	command.CreatorProgrammeRecordID = competios.CreatorProgrammeRecordID("creator-record-" + id)
	command.CreatorUserID = "creator-" + id
	command.ChampionUserID = "champion-" + id
	mirror.err = errors.New("initial linkage outage")
	if _, err := service.AssignQualifiedChampion(context.Background(), command, qualificationNow()); err == nil {
		t.Fatal("assignment unexpectedly mirrored")
	}
	mirror.err = nil
}

func TestQualificationOutboxRepairToleratesPendingCountInterleavings(t *testing.T) {
	t.Parallel()
	t.Run("acknowledged after scan", func(t *testing.T) {
		repository := &outboxRepository{QualificationRepository: memoryrepo.NewQualificationRepository()}
		mirror := &qualificationMirror{}
		onePendingOutbox(t, repository.QualificationRepository, mirror, "decrease-a", "event-decrease")
		onePendingOutbox(t, repository.QualificationRepository, mirror, "decrease-b", "event-decrease")
		repository.afterScan = func() {
			state, _ := repository.GetQualificationState(context.Background(), "event-decrease")
			_ = repository.QualificationRepository.MarkQualificationOutboxDelivered(context.Background(), "event-decrease", state.Outbox[0].Relation.ID, qualificationNow())
		}
		worker := newOutboxWorker(t, repository, &outboxAuthority{}, mirror)
		stats, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits())
		if err != nil || stats.Delivered != 1 || stats.Pending != 1 {
			t.Fatalf("decreased pending count = %+v, %v", stats, err)
		}
	})
	t.Run("new relation after scan", func(t *testing.T) {
		repository := &outboxRepository{QualificationRepository: memoryrepo.NewQualificationRepository()}
		mirror := &qualificationMirror{}
		onePendingOutbox(t, repository.QualificationRepository, mirror, "increase-a", "event-increase")
		repository.afterScan = func() {
			onePendingOutbox(t, repository.QualificationRepository, mirror, "increase-b", "event-increase")
		}
		worker := newOutboxWorker(t, repository, &outboxAuthority{}, mirror)
		stats, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits())
		if err != nil || stats.Delivered != 2 || stats.Pending != 2 {
			t.Fatalf("increased pending count = %+v, %v", stats, err)
		}
	})
}

func TestQualificationOutboxRepairRejectsEmptyJobBeforeAuthorityOrScan(t *testing.T) {
	t.Parallel()
	repository := &outboxRepository{QualificationRepository: memoryrepo.NewQualificationRepository()}
	authority := &outboxAuthority{}
	worker := newOutboxWorker(t, repository, authority, &qualificationMirror{})
	if _, err := worker.RepairQualificationOutbox(context.Background(), competios.QualificationOutboxJob{}, competios.DefaultQualificationOutboxRepairLimits()); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("empty job = %v", err)
	}
	if authority.calls != 0 || repository.scans != 0 {
		t.Fatalf("empty job reached protected ports: authority=%d scans=%d", authority.calls, repository.scans)
	}
}

func TestQualificationOutboxRepairDeliversCommittedPendingItem(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.NewQualificationRepository()
	mirror := &qualificationMirror{}
	onePendingOutbox(t, repository, mirror, "one", "event-one")
	authority := &outboxAuthority{}
	worker := newOutboxWorker(t, repository, authority, mirror)
	stats, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits())
	if err != nil || stats != (competios.QualificationOutboxRepairStats{ScannedTargets: 1, Delivered: 1, Pending: 1}) {
		t.Fatalf("repair = %+v, %v", stats, err)
	}
	state, err := repository.GetQualificationState(context.Background(), "event-one")
	if err != nil || state.Outbox[0].DeliveredAt.IsZero() {
		t.Fatalf("delivered state = %+v, %v", state, err)
	}
	if err := repository.MarkQualificationOutboxDelivered(context.Background(), "event-one", state.Outbox[0].Relation.ID, state.Outbox[0].Relation.CreatedAt.Add(-time.Nanosecond)); !errors.Is(err, competios.ErrInvalidQualification) {
		t.Fatalf("pre-relation acknowledgement = %v", err)
	}
}

func TestQualificationOutboxRepairRetriesMirrorFailureAndCrashBeforeAcknowledgement(t *testing.T) {
	t.Parallel()
	repository := &outboxRepository{QualificationRepository: memoryrepo.NewQualificationRepository()}
	mirror := &qualificationMirror{}
	onePendingOutbox(t, repository.QualificationRepository, mirror, "retry", "event-retry")
	authority := &outboxAuthority{}
	worker := newOutboxWorker(t, repository, authority, mirror)
	mirror.err = errors.New("linkage still unavailable")
	if _, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits()); !errors.Is(err, mirror.err) {
		t.Fatalf("mirror failure = %v", err)
	}
	mirror.err = nil
	ackErr := errors.New("simulated crash after mirror")
	repository.ackErr = ackErr
	if _, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits()); !errors.Is(err, ackErr) {
		t.Fatalf("ack failure = %v", err)
	}
	state, _ := repository.GetQualificationState(context.Background(), "event-retry")
	if !state.Outbox[0].DeliveredAt.IsZero() {
		t.Fatal("failed acknowledgement lost repairable item")
	}
	if _, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), competios.DefaultQualificationOutboxRepairLimits()); err != nil {
		t.Fatalf("retry after crash = %v", err)
	}
	state, _ = repository.GetQualificationState(context.Background(), "event-retry")
	if state.Outbox[0].DeliveredAt.IsZero() || len(mirror.relations) != 4 {
		t.Fatalf("at-least-once repair = %+v mirrors=%d", state, len(mirror.relations))
	}
}

type barrierMirror struct {
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
}

func (m *barrierMirror) MirrorQualification(context.Context, competios.QualificationRelation) error {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	m.started <- struct{}{}
	<-m.release
	return nil
}

func TestQualificationOutboxRepairConcurrentWorkersMayDuplicateButNeverLose(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.NewQualificationRepository()
	seedMirror := &qualificationMirror{}
	onePendingOutbox(t, repository, seedMirror, "concurrent", "event-concurrent")
	mirror := &barrierMirror{started: make(chan struct{}, 2), release: make(chan struct{})}
	limits := competios.DefaultQualificationOutboxRepairLimits()
	errs := make(chan error, 2)
	for range 2 {
		worker := newOutboxWorker(t, repository, &outboxAuthority{}, mirror)
		go func() {
			_, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), limits)
			errs <- err
		}()
	}
	<-mirror.started
	<-mirror.started
	close(mirror.release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent repair = %v", err)
		}
	}
	state, err := repository.GetQualificationState(context.Background(), "event-concurrent")
	if err != nil || state.Outbox[0].DeliveredAt.IsZero() || mirror.calls != 2 {
		t.Fatalf("concurrent repair state=%+v calls=%d err=%v", state, mirror.calls, err)
	}
}

func TestQualificationOutboxRepairIsBoundedAndPendingIndexDoesNotStarve(t *testing.T) {
	t.Parallel()
	repository := memoryrepo.NewQualificationRepository()
	mirror := &qualificationMirror{}
	for i := 0; i < 3; i++ {
		onePendingOutbox(t, repository, mirror, fmt.Sprintf("bounded-%d", i), fmt.Sprintf("event-%d", i))
	}
	worker := newOutboxWorker(t, repository, &outboxAuthority{}, mirror)
	limits := competios.QualificationOutboxRepairLimits{TargetLimit: 2, DeliveryLimit: 2, MaxRuntime: time.Second}
	first, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), limits)
	if err != nil || first.Delivered != 2 || first.ScannedTargets != 2 {
		t.Fatalf("first bounded page = %+v, %v", first, err)
	}
	second, err := worker.RepairQualificationOutbox(context.Background(), outboxJob(), limits)
	if err != nil || second.Delivered != 1 || second.ScannedTargets != 1 {
		t.Fatalf("second page starved = %+v, %v", second, err)
	}
}
