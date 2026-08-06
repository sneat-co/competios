package competios

import (
	"context"
	"time"
)

const (
	// QualificationOutboxRepairPurpose is deliberately a job purpose, not a
	// user action. Browser transports must not construct this capability.
	QualificationOutboxRepairPurpose = "repair-qualification-link-outbox"

	MaxQualificationOutboxRepairTargets    = 32
	MaxQualificationOutboxRepairDeliveries = 64
	MaxQualificationOutboxRepairRuntime    = 30 * time.Second
)

// QualificationOutboxJob identifies a deployment-owned scheduled job. Its
// fields are checked by QualificationOutboxAuthority before the repository is
// scanned; it is never an HTTP request payload.
type QualificationOutboxJob struct {
	DeploymentID string
	JobID        string
	Purpose      string
}

func (j QualificationOutboxJob) valid() bool {
	return validQualificationOutboxJobID(j.DeploymentID) && validQualificationOutboxJobID(j.JobID) && j.Purpose == QualificationOutboxRepairPurpose
}

// Valid reports whether the fixed scheduler identity has the bounded shape
// required by the Competios repair worker. Production composition uses it to
// reject an incomplete cron before any host can schedule it.
func (j QualificationOutboxJob) Valid() bool {
	return j.valid()
}

func validQualificationOutboxJobID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

// QualificationOutboxAuthority is distinct from QualificationAuthorizer: an
// outbox repair has no organiser or user actor to fabricate. Implementations
// bind a trusted deployment, scheduled job and fixed purpose.
type QualificationOutboxAuthority interface {
	ReserveQualificationOutboxRepair(context.Context, QualificationOutboxJob) (QualificationOutboxAuthorityReservation, error)
}

type QualificationOutboxAuthorityReservation struct {
	ID           string
	DeploymentID string
	JobID        string
	Purpose      string
}

func (r QualificationOutboxAuthorityReservation) binds(job QualificationOutboxJob) bool {
	return validQualificationOutboxJobID(r.ID) && r.DeploymentID == job.DeploymentID && r.JobID == job.JobID && r.Purpose == job.Purpose
}

// QualificationOutboxTarget is an opaque repository work item. It never
// leaves the Competios application service in a worker response.
type QualificationOutboxTarget struct {
	CompetitionID CompetitionID
	PendingCount  int
}

// QualificationOutboxScanner returns only pending targets, in deterministic
// order, and honours limit. Production implementations must use a maintained
// pending index rather than walk delivered records.
type QualificationOutboxScanner interface {
	ListPendingQualificationOutboxTargets(context.Context, int) ([]QualificationOutboxTarget, error)
}

// QualificationOutboxAcknowledger atomically and idempotently marks one
// immutable relation delivered. It must not invoke external systems.
type QualificationOutboxAcknowledger interface {
	MarkQualificationOutboxDelivered(context.Context, CompetitionID, QualificationRelationID, time.Time) error
}

type QualificationOutboxIndexBackfiller interface {
	BackfillLegacyQualificationOutboxIndexes(context.Context, int) error
}

type QualificationOutboxRepairRepository interface {
	QualificationRepository
	QualificationOutboxScanner
	QualificationOutboxAcknowledger
	QualificationOutboxIndexBackfiller
}

type QualificationOutboxRepairLimits struct {
	TargetLimit   int
	DeliveryLimit int
	MaxRuntime    time.Duration
}

func DefaultQualificationOutboxRepairLimits() QualificationOutboxRepairLimits {
	return QualificationOutboxRepairLimits{TargetLimit: MaxQualificationOutboxRepairTargets, DeliveryLimit: MaxQualificationOutboxRepairDeliveries, MaxRuntime: MaxQualificationOutboxRepairRuntime}
}

func (l QualificationOutboxRepairLimits) valid() bool {
	return l.TargetLimit > 0 && l.TargetLimit <= MaxQualificationOutboxRepairTargets &&
		l.DeliveryLimit > 0 && l.DeliveryLimit <= MaxQualificationOutboxRepairDeliveries &&
		l.MaxRuntime > 0 && l.MaxRuntime <= MaxQualificationOutboxRepairRuntime
}

// Valid reports whether a scheduler page is bounded by Competios' hard limits.
func (l QualificationOutboxRepairLimits) Valid() bool {
	return l.valid()
}

// QualificationOutboxRepairStats deliberately contains no target IDs or
// relations, so a cron caller cannot turn a repair response into a data leak.
type QualificationOutboxRepairStats struct {
	ScannedTargets int
	Delivered      int
	Pending        int
}

// QualificationOutboxRepairService performs bounded, at-least-once link
// delivery for relations that were already committed. A mirror can be repeated
// after a process crash or concurrent worker; the mirror deduplicates relation
// IDs and acknowledgement never removes a pending fact before delivery.
type QualificationOutboxRepairService struct {
	repository QualificationOutboxRepairRepository
	authority  QualificationOutboxAuthority
	mirror     QualificationLinkMirror
	now        func() time.Time
}

func NewQualificationOutboxRepairService(repository QualificationOutboxRepairRepository, authority QualificationOutboxAuthority, mirror QualificationLinkMirror, now func() time.Time) (*QualificationOutboxRepairService, error) {
	if repository == nil || authority == nil || mirror == nil || now == nil {
		return nil, ErrPortNotConfigured
	}
	return &QualificationOutboxRepairService{repository: repository, authority: authority, mirror: mirror, now: now}, nil
}

// RepairQualificationOutbox is the Competios-owned scheduled-job operation.
// It reserves job authority before any index/repository read. now is sampled
// once outside DAL retry callbacks, and MirrorQualification is always called
// outside a DAL transaction.
func (s *QualificationOutboxRepairService) RepairQualificationOutbox(ctx context.Context, job QualificationOutboxJob, limits QualificationOutboxRepairLimits) (QualificationOutboxRepairStats, error) {
	if s == nil || !job.valid() || !limits.valid() {
		return QualificationOutboxRepairStats{}, ErrInvalidQualification
	}
	// Capture the delivery timestamp before any repository operation. DAL may
	// retry acknowledgement transactions, which must not observe a new clock.
	now := s.now().UTC()
	if now.IsZero() {
		return QualificationOutboxRepairStats{}, ErrInvalidQualification
	}
	jobCtx, cancel := context.WithTimeout(ctx, limits.MaxRuntime)
	defer cancel()
	grant, err := s.authority.ReserveQualificationOutboxRepair(jobCtx, job)
	if err != nil {
		return QualificationOutboxRepairStats{}, err
	}
	if !grant.binds(job) {
		return QualificationOutboxRepairStats{}, ErrInvalidQualification
	}
	if err := s.repository.BackfillLegacyQualificationOutboxIndexes(jobCtx, limits.TargetLimit); err != nil {
		return QualificationOutboxRepairStats{}, err
	}
	targets, err := s.repository.ListPendingQualificationOutboxTargets(jobCtx, limits.TargetLimit)
	if err != nil {
		return QualificationOutboxRepairStats{}, err
	}
	if len(targets) > limits.TargetLimit {
		return QualificationOutboxRepairStats{}, ErrInvalidQualification
	}
	stats := QualificationOutboxRepairStats{ScannedTargets: len(targets)}
	for _, target := range targets {
		if target.CompetitionID == "" || ValidateCompetitionID(target.CompetitionID) != nil || target.PendingCount < 1 {
			return stats, ErrInvalidQualification
		}
		state, err := s.repository.GetQualificationState(jobCtx, target.CompetitionID)
		if err != nil {
			return stats, err
		}
		if err := state.Validate(); err != nil {
			return stats, err
		}
		pending := 0
		for _, item := range state.Outbox {
			if item.DeliveredAt.IsZero() {
				pending++
			}
		}
		// PendingCount is a scan-time index hint. Another worker can acknowledge
		// or a new command can commit between scan and this read; use the freshly
		// validated immutable state rather than rejecting safe concurrent work.
		stats.Pending += pending
		for _, item := range state.Outbox {
			if !item.DeliveredAt.IsZero() {
				continue
			}
			if stats.Delivered >= limits.DeliveryLimit {
				return stats, nil
			}
			// State.Validate proves this item exactly equals a committed relation.
			if err := s.mirror.MirrorQualification(jobCtx, item.Relation); err != nil {
				return stats, err
			}
			if err := s.repository.MarkQualificationOutboxDelivered(jobCtx, target.CompetitionID, item.Relation.ID, now); err != nil {
				return stats, err
			}
			stats.Delivered++
		}
	}
	return stats, nil
}
