package seriesinteractiontest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesinteraction"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type faultyRepository struct {
	seriesinteraction.Repository
	script *faulttest.Script
}

func (r faultyRepository) Create(ctx context.Context, value seriesinteraction.StoredInteraction) error {
	return r.script.Result("Create", r.Repository.Create(ctx, value))
}
func (r faultyRepository) Get(ctx context.Context, hash string) (seriesinteraction.StoredInteraction, error) {
	value, err := r.Repository.Get(ctx, hash)
	return value, r.script.Result("Get", err)
}
func (r faultyRepository) GetCommand(ctx context.Context, hash string) (seriesinteraction.StoredCommand, error) {
	value, err := r.Repository.GetCommand(ctx, hash)
	return value, r.script.Result("GetCommand", err)
}
func (r faultyRepository) ReserveAndLinkCommand(ctx context.Context, hash string, value seriesinteraction.StoredCommand) (seriesinteraction.StoredCommand, bool, error) {
	command, created, err := r.Repository.ReserveAndLinkCommand(ctx, hash, value)
	return command, created, r.script.Result("ReserveAndLinkCommand", err)
}
func (r faultyRepository) UpdateCommand(ctx context.Context, hash string, update func(*seriesinteraction.StoredCommand) error) (seriesinteraction.StoredCommand, error) {
	value, err := r.Repository.UpdateCommand(ctx, hash, update)
	return value, r.script.Result("UpdateCommand", err)
}

func TestRecoverySuitesNoticeEveryRepositoryDefect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, check := range map[string]func(seriesinteraction.Repository, *time.Time) error{
		"service": func(repository seriesinteraction.Repository, clock *time.Time) error {
			return CheckServiceRecoveryConformance(ctx, repository, clock, RecoveryOptions{})
		},
		"series receipt": func(repository seriesinteraction.Repository, clock *time.Time) error {
			return CheckSeriesReceiptBindingRecoveryConformance(ctx, repository, clock)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			faulttest.EveryCall(t, faulttest.Invert, func(script *faulttest.Script) error {
				now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
				return check(faultyRepository{Repository: &seriesinteraction.MemoryRepository{Now: func() time.Time { return now }}, script: script}, &now)
			})
			now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
			if err := check(nil, &now); err == nil {
				t.Error("suite ran without a repository")
			}
			if err := check(&seriesinteraction.MemoryRepository{}, nil); err == nil {
				t.Error("suite ran without a clock")
			}
		})
	}
}

func TestSlowSourceStopsWithItsCaller(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := newSlowSource(false)
	_, err := source.ExecuteInteractionAction(ctx, seriesinteraction.Subject{}, seriesinteraction.StoredInteraction{}, contract4competios.InteractionActionAcceptInvite, "command", "v1")
	if attempts, effects := source.counts(); !errors.Is(err, context.Canceled) || attempts != 1 || effects != 0 {
		t.Fatalf("attempts=%d effects=%d err=%v", attempts, effects, err)
	}
}

func TestMutableFixtureReportsAMissingSeries(t *testing.T) {
	t.Parallel()
	fixture := &mutableSeriesFixture{repository: seriesmemory.NewRepository()}
	if _, err := fixture.CurrentInteractionProjection(context.Background(), seriesinteraction.Subject{}, seriesinteraction.StoredInteraction{}); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("err=%v", err)
	}
}
