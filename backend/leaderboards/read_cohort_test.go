package leaderboards

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestReadCohortClosesBeforeAuthoritativeRead(t *testing.T) {
	var cohorts ReadCohorts[string, string]
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstResult := make(chan string, 1)
	go func() {
		first, err := cohorts.Read(t.Context(), "window", func(context.Context) (string, error) {
			close(firstStarted)
			<-releaseFirst
			return "old epoch", nil
		})
		if err != nil {
			t.Error(err)
		}
		firstResult <- first
	}()
	<-firstStarted
	// This request starts after the older authoritative read has begun. The
	// later cohort must not consume the old result even while it is in flight.
	fresh, err := cohorts.Read(t.Context(), "window", func(context.Context) (string, error) {
		return "new epoch", nil
	})
	close(releaseFirst)
	if err != nil || fresh != "new epoch" || <-firstResult != "old epoch" {
		t.Fatalf("Fresh read joined a closed cohort: %q, %v", fresh, err)
	}
}

func TestReadCohortBoundAndCancellation(t *testing.T) {
	var cohorts ReadCohorts[string, int]
	alreadyCanceled, cancel := context.WithCancel(t.Context())
	cancel()
	unexpected := func(context.Context) (int, error) { t.Error("canceled caller started a read"); return 0, nil }
	if _, err := cohorts.Read(alreadyCanceled, "board", unexpected); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	waiting, stop := context.WithCancel(t.Context())
	found := make(chan error, 1)
	entered := make(chan struct{})
	release := make(chan struct{})
	completed := make(chan struct{})
	go func() {
		_, err := cohorts.Read(waiting, "board", func(context.Context) (int, error) {
			close(entered)
			<-release
			close(completed)
			return 17, nil
		})
		found <- err
	}()
	<-entered
	stop()
	if err := <-found; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	<-completed
	cohorts.mu.Lock()
	for index := range 512 {
		key := fmt.Sprint(index)
		cohorts.open[key] = &readCohort[int]{done: make(chan struct{})}
	}
	cohorts.mu.Unlock()
	value, err := cohorts.Read(t.Context(), "overflow", func(context.Context) (int, error) { return 9, nil })
	if err != nil || value != 9 {
		t.Fatalf("Overflow read = %d, %v", value, err)
	}
}
