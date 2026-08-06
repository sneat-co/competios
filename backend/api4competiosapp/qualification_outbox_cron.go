package api4competiosapp

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/competios"
)

// QualificationOutboxCron is an internal composition seam for a trusted cron
// trigger. It is intentionally separate from Application and api4competios, so
// no browser route can provide a deployment/job capability or invoke it.
type QualificationOutboxCron struct {
	service *competios.QualificationOutboxRepairService
	job     competios.QualificationOutboxJob
	limits  competios.QualificationOutboxRepairLimits
}

type QualificationOutboxCronConfig struct {
	Service *competios.QualificationOutboxRepairService
	Job     competios.QualificationOutboxJob
	Limits  competios.QualificationOutboxRepairLimits
}

func NewQualificationOutboxCron(config QualificationOutboxCronConfig) (*QualificationOutboxCron, error) {
	if config.Service == nil || !config.Job.Valid() || !config.Limits.Valid() {
		return nil, errors.New("api4competiosapp: incomplete qualification outbox cron configuration")
	}
	return &QualificationOutboxCron{service: config.Service, job: config.Job, limits: config.Limits}, nil
}

// Run is suitable for a scheduler binding. Its result is bounded aggregate
// telemetry only; target IDs and qualification relations stay inside Competios.
func (c *QualificationOutboxCron) Run(ctx context.Context) (competios.QualificationOutboxRepairStats, error) {
	if c == nil || c.service == nil {
		return competios.QualificationOutboxRepairStats{}, errors.New("api4competiosapp: qualification outbox cron is not configured")
	}
	return c.service.RepairQualificationOutbox(ctx, c.job, c.limits)
}
