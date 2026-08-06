package seriesmemory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
)

func TestRepositoryListsIsolatedSeriesAndRetentionTargetsInStableOrder(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	deadline := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	for _, value := range []*series.Series{
		{SpaceID: "space-b", Slug: "beta", Name: "Beta", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 3, Applications: map[series.CreatorID]series.CreatorApplication{
			"due-b": {CreatorID: "due-b", State: series.ApplicationWithdrawn, TerminalAt: deadline.Add(-series.TerminalPrivateRetention), Private: series.PrivateData{Contact: "b@example.test"}},
		}, Commands: map[series.CommandID]series.CommandReceipt{}},
		{SpaceID: "space-a", Slug: "alpha", Name: "Alpha", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 4, Applications: map[series.CreatorID]series.CreatorApplication{
			"active": {CreatorID: "active", State: series.ApplicationSubmitted, Private: series.PrivateData{Contact: "active@example.test"}},
			"due-a":  {CreatorID: "due-a", State: series.ApplicationDeclined, TerminalAt: deadline.Add(-series.TerminalPrivateRetention), Private: series.PrivateData{Contact: "a@example.test"}},
		}, Commands: map[series.CommandID]series.CommandReceipt{}},
	} {
		if err := repository.Create(ctx, value); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := repository.List(ctx)
	if err != nil || len(listed) != 2 || listed[0].SpaceID != "space-a" || listed[1].SpaceID != "space-b" {
		t.Fatalf("stable list = (%+v, %v)", listed, err)
	}
	listed[0].Name = "mutated caller copy"
	stored, err := repository.Get(ctx, "space-a")
	if err != nil || stored.Name != "Alpha" {
		t.Fatalf("list isolation = (%+v, %v)", stored, err)
	}
	scan, err := repository.ScanPrivateDataRedactionDue(ctx, deadline, "", 2)
	if err != nil || len(scan.Targets) != 2 || scan.Targets[0].SpaceID != "space-b" || scan.Targets[0].CreatorID != "due-b" || scan.Targets[1].CreatorID != "due-a" {
		t.Fatalf("due targets = (%+v, %v)", scan.Targets, err)
	}
	if _, err := repository.ScanPrivateDataRedactionDue(ctx, time.Time{}, "", 1); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("zero deadline = %v", err)
	}
	if _, err := repository.ScanPrivateDataRedactionDue(ctx, deadline, "", 0); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("zero limit = %v", err)
	}
}

func TestRepositoryRejectsInvalidAggregateIdentityChanges(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	value := &series.Series{SpaceID: "space", Slug: "cup", Name: "Cup", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{}}
	if err := repository.Create(ctx, value); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(ctx, "space", func(candidate *series.Series) error { candidate.SpaceID = "other"; return nil }); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("space identity mutation = %v", err)
	}
	if _, err := repository.Update(ctx, "space", func(candidate *series.Series) error { candidate.Slug = "other"; return nil }); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("slug identity mutation = %v", err)
	}
	if _, err := repository.Update(ctx, "", func(*series.Series) error { return nil }); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("empty update id = %v", err)
	}
}
