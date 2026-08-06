package seriesmemory_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestRepositoryIsolatesAndRollsBack(t *testing.T) {
	repository := seriesmemory.NewRepository()
	value := &series.Series{SpaceID: "space", Slug: "cup", Name: "Cup", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{}}
	if err := repository.Create(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	value.Name = "changed by caller"
	stored, err := repository.Get(context.Background(), "space")
	if err != nil || stored.Name != "Cup" {
		t.Fatalf("create isolation = (%+v, %v)", stored, err)
	}
	sentinel := errors.New("rollback")
	if _, err := repository.Update(context.Background(), "space", func(candidate *series.Series) error { candidate.Name = "must not persist"; return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("rollback = %v", err)
	}
	stored, _ = repository.Get(context.Background(), "space")
	if stored.Name != "Cup" {
		t.Fatalf("failed update persisted %q", stored.Name)
	}
}

func TestRepositorySeriesCatalogueConformance(t *testing.T) {
	if err := seriestest.CheckSeriesCatalogueRepository(context.Background(), seriesmemory.NewRepository(), time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryRejectsConcurrentGlobalSlugCollision(t *testing.T) {
	repository := seriesmemory.NewRepository()
	var wait sync.WaitGroup
	errorsBySpace := make(chan error, 2)
	for _, spaceID := range []series.SpaceID{"space-a", "space-b"} {
		wait.Add(1)
		go func(id series.SpaceID) {
			defer wait.Done()
			errorsBySpace <- repository.Create(context.Background(), &series.Series{SpaceID: id, Slug: "global-cup", Name: string(id), Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{}, Commands: map[series.CommandID]series.CommandReceipt{}})
		}(spaceID)
	}
	wait.Wait()
	close(errorsBySpace)
	successes, collisions := 0, 0
	for err := range errorsBySpace {
		if err == nil {
			successes++
		} else if errors.Is(err, series.ErrSeriesSlugTaken) {
			collisions++
		} else {
			t.Fatalf("create race = %v", err)
		}
	}
	if successes != 1 || collisions != 1 {
		t.Fatalf("slug race successes=%d collisions=%d", successes, collisions)
	}
	stored, err := repository.GetBySlug(context.Background(), "global-cup")
	if err != nil || stored == nil {
		t.Fatalf("lookup unique slug = (%+v, %v)", stored, err)
	}
}
