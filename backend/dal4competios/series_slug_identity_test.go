package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// TestGetSeriesBySlugRoundTripsAndRefusesUnknownSlug proves the public
// slug-to-ID join behind every Series URL: a known slug resolves to the exact
// aggregate that owns it, and an unknown slug is refused with a typed
// not-found error rather than a zero-value Series a careless caller could
// render as if it were real.
func TestGetSeriesBySlugRoundTripsAndRefusesUnknownSlug(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewSeriesRepository(New(sneatcoretesting.NewInMemoryTestDB()))
	value := persistenceSeriesFixture("slug-space", "slug-cup")
	if err := repository.Create(ctx, value); err != nil {
		t.Fatal(err)
	}
	loaded, err := repository.GetBySlug(ctx, "slug-cup")
	if err != nil || loaded.SpaceID != value.SpaceID || loaded.Slug != "slug-cup" {
		t.Fatalf("GetBySlug() = (%+v, %v), want the created Series", loaded, err)
	}
	if loaded, err := repository.GetBySlug(ctx, "never-registered-slug"); !errors.Is(err, series.ErrSeriesNotFound) || loaded != nil {
		t.Fatalf("GetBySlug() on an unknown slug = (%+v, %v), want (nil, ErrSeriesNotFound)", loaded, err)
	}
}

// TestGetSeriesBySlugCollisionCannotBindTwice proves the identity boundary
// task 10 exists for: two Series cannot both own the same public slug, and
// the slug continues to resolve to whichever Series actually claimed it
// first. Regression caught: one Series' private application data being
// served under a second Series' slug, which is the exact leak this join
// protects against.
func TestGetSeriesBySlugCollisionCannotBindTwice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewSeriesRepository(New(sneatcoretesting.NewInMemoryTestDB()))
	first := persistenceSeriesFixture("first-space", "shared-slug")
	if err := repository.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := persistenceSeriesFixture("second-space", "shared-slug")
	second.Applications["other-creator"] = series.CreatorApplication{CreatorID: "other-creator", State: series.ApplicationSubmitted, Private: series.PrivateData{Contact: "should-never-be-served@example.test"}, Commitments: map[series.EditionID]series.Commitment{}}
	if err := repository.Create(ctx, second); !errors.Is(err, series.ErrSeriesSlugTaken) {
		t.Fatalf("colliding slug create = %v, want ErrSeriesSlugTaken", err)
	}
	loaded, err := repository.GetBySlug(ctx, "shared-slug")
	if err != nil || loaded.SpaceID != first.SpaceID {
		t.Fatalf("GetBySlug() after a rejected collision = (%+v, %v), want the original Series %q", loaded, err, first.SpaceID)
	}
	if loaded.Applications["other-creator"].Private.Contact != "" {
		t.Fatalf("GetBySlug() leaked the rejected second Series' private data: %+v", loaded.Applications["other-creator"])
	}
}

// TestListSeriesCataloguePageVisitsEveryRecordExactlyOnce proves the public
// catalogue paging seam is complete and non-overlapping: following the
// returned cursor from an empty start visits every created Series exactly
// once, in a stable order, and terminates with an empty cursor.
// Regression caught: a catalogue page that skips or repeats entries across
// cursors — invisible in a single-page test, but exactly what a real
// multi-page catalogue would hit.
func TestListSeriesCataloguePageVisitsEveryRecordExactlyOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewSeriesRepository(New(sneatcoretesting.NewInMemoryTestDB()))
	const total = 5
	want := make(map[series.SpaceID]bool, total)
	for i := 0; i < total; i++ {
		id := series.SpaceID(seriesSlugPagingID(i))
		if err := repository.Create(ctx, persistenceSeriesFixture(id, "catalogue-slug-"+seriesSlugPagingID(i))); err != nil {
			t.Fatal(err)
		}
		want[id] = true
	}
	seen := make(map[series.SpaceID]bool, total)
	var cursor series.SeriesCatalogueCursor
	for pages := 0; ; pages++ {
		if pages > total {
			t.Fatalf("catalogue paging did not terminate after %d pages; seen=%v", pages, seen)
		}
		page, err := repository.ListSeriesCataloguePage(ctx, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Entries {
			if seen[entry.SpaceID] {
				t.Fatalf("catalogue paging visited %q twice", entry.SpaceID)
			}
			seen[entry.SpaceID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("catalogue paging visited %d of %d records: %v", len(seen), total, seen)
	}
	for id := range want {
		if !seen[id] {
			t.Fatalf("catalogue paging never visited %q", id)
		}
	}
}

func seriesSlugPagingID(index int) string {
	const letters = "abcdefghij"
	return "paging-" + string(letters[index])
}

// TestScanPrivateDataRedactionDueReturnsExactlyRecordsAtTheirBoundary proves
// the redaction sweep's own boundary predicate through the real dal4competios
// adapter (ScanPrivateDataRedactionDue was 0% covered before this: the shared
// helper it delegates to is generic, but nothing had exercised this
// repository's wiring of it against a real store). Regression caught: private
// application data outliving its 90-day retention because the due-scan
// silently returns nothing for this adapter — or, just as bad, redacting data
// before its deadline.
func TestScanPrivateDataRedactionDueReturnsExactlyRecordsAtTheirBoundary(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := NewSeriesRepository(New(sneatcoretesting.NewInMemoryTestDB()))
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)

	atBoundary := persistenceSeriesFixture("at-boundary-space", "at-boundary-cup")
	atBoundary.Applications["creator"] = series.CreatorApplication{
		CreatorID: "creator", State: series.ApplicationDeclined,
		TerminalAt:  now.Add(-series.TerminalPrivateRetention), // exactly at the deadline
		Private:     series.PrivateData{Contact: "due@example.test"},
		Commitments: map[series.EditionID]series.Commitment{},
	}
	if err := repository.Create(ctx, atBoundary); err != nil {
		t.Fatal(err)
	}

	beforeBoundary := persistenceSeriesFixture("before-boundary-space", "before-boundary-cup")
	beforeBoundary.Applications["creator"] = series.CreatorApplication{
		CreatorID: "creator", State: series.ApplicationDeclined,
		TerminalAt:  now.Add(-series.TerminalPrivateRetention).Add(time.Second), // one second short of due
		Private:     series.PrivateData{Contact: "not-due@example.test"},
		Commitments: map[series.EditionID]series.Commitment{},
	}
	if err := repository.Create(ctx, beforeBoundary); err != nil {
		t.Fatal(err)
	}

	notTerminal := persistenceSeriesFixture("not-terminal-space", "not-terminal-cup")
	if err := repository.Create(ctx, notTerminal); err != nil {
		t.Fatal(err)
	}

	scan, err := repository.ScanPrivateDataRedactionDue(ctx, now, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Targets) != 1 || scan.Targets[0].SpaceID != atBoundary.SpaceID || scan.Targets[0].CreatorID != "creator" {
		t.Fatalf("ScanPrivateDataRedactionDue() targets = %+v, want exactly the at-boundary application", scan.Targets)
	}
}
