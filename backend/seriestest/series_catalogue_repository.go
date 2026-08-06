package seriestest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/sneat-co/competios/backend/series"
)

// CheckSeriesCatalogueRepository exercises the exact same lightweight paging
// and bounded retention scan contract against memory and Firestore adapters.
func CheckSeriesCatalogueRepository(ctx context.Context, repository series.Repository, now time.Time) error {
	if repository == nil || now.IsZero() {
		return errors.New("invalid series catalogue fixture")
	}
	const fixtureCount = series.MaxPrivateDataRedactionScanAggregates + 5
	wantOrder := make([]series.SpaceID, 0, fixtureCount)
	for i := 0; i < fixtureCount; i++ {
		// Creation order is deliberately different from lexical order. The cursor
		// contract follows immutable catalogue ordinals, not map or title ordering.
		spaceID := series.SpaceID(fmt.Sprintf("catalogue-%02d", fixtureCount-i))
		wantOrder = append(wantOrder, spaceID)
		applications := map[series.CreatorID]series.CreatorApplication{
			"active": {CreatorID: "active", State: series.ApplicationApproved, Private: series.PrivateData{Contact: "must-not-project@example.test"}},
		}
		if i == fixtureCount-1 {
			dueAt := now.Add(-series.TerminalPrivateRetention)
			applications["due-a"] = series.CreatorApplication{CreatorID: "due-a", State: series.ApplicationDeclined, TerminalAt: dueAt, Private: series.PrivateData{Contact: "private-a@example.test"}}
			applications["due-b"] = series.CreatorApplication{CreatorID: "due-b", State: series.ApplicationWithdrawn, TerminalAt: dueAt, Private: series.PrivateData{Contact: "private-b@example.test"}}
		}
		value := &series.Series{SpaceID: spaceID, Slug: fmt.Sprintf("catalogue-%02d", i), Name: fmt.Sprintf("Catalogue %02d", i), Visibility: series.VisibilityPublic, EditorialRank: i, ConfirmedCapacity: 1, Version: int64(i + 1), Applications: applications, Commands: map[series.CommandID]series.CommandReceipt{}}
		if err := repository.Create(ctx, value); err != nil {
			return fmt.Errorf("create catalogue fixture %q: %w", spaceID, err)
		}
	}

	var cursor series.SeriesCatalogueCursor
	gotOrder := make([]series.SpaceID, 0, fixtureCount)
	pageCount := 0
	for {
		page, err := repository.ListSeriesCataloguePage(ctx, cursor, 3)
		if err != nil {
			return fmt.Errorf("catalogue page %d: %w", pageCount, err)
		}
		pageCount++
		for _, entry := range page.Entries {
			if entry.SpaceID == "" || entry.Slug == "" || entry.Name == "" {
				return fmt.Errorf("invalid lightweight entry: %#v", entry)
			}
			gotOrder = append(gotOrder, entry.SpaceID)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if pageCount <= 4 || !reflect.DeepEqual(gotOrder, wantOrder) {
		return fmt.Errorf("catalogue pages=%d order=%v want=%v", pageCount, gotOrder, wantOrder)
	}
	if _, err := repository.ListSeriesCataloguePage(ctx, "invalid", 3); !errors.Is(err, series.ErrInvalidCommand) {
		return fmt.Errorf("invalid catalogue cursor = %v", err)
	}
	if _, err := repository.ListSeriesCataloguePage(ctx, "", series.MaxSeriesCataloguePageEntries+1); !errors.Is(err, series.ErrInvalidCommand) {
		return fmt.Errorf("oversized catalogue page = %v", err)
	}
	beyondEnd, err := series.NewSeriesCatalogueCursor(fixtureCount + 1)
	if err != nil {
		return fmt.Errorf("build beyond-end catalogue cursor: %w", err)
	}
	if _, err := repository.ListSeriesCataloguePage(ctx, beyondEnd, 1); !errors.Is(err, series.ErrInvalidCommand) {
		return fmt.Errorf("beyond-end catalogue cursor = %v", err)
	}

	first, err := repository.ScanPrivateDataRedactionDue(ctx, now, "", 1)
	if err != nil {
		return fmt.Errorf("first retention scan: %w", err)
	}
	if first.ScannedAggregates != series.MaxPrivateDataRedactionScanAggregates || len(first.Targets) != 0 || first.NextCursor == "" {
		return fmt.Errorf("zero-hit retention continuation = %#v", first)
	}
	second, err := repository.ScanPrivateDataRedactionDue(ctx, now, first.NextCursor, 1)
	if err != nil {
		return fmt.Errorf("second retention scan: %w", err)
	}
	lastSpace := wantOrder[len(wantOrder)-1]
	if len(second.Targets) != 1 || second.Targets[0].SpaceID != lastSpace || second.Targets[0].CreatorID != "due-a" || second.NextCursor == "" {
		return fmt.Errorf("eventual due target = %#v", second)
	}
	third, err := repository.ScanPrivateDataRedactionDue(ctx, now, second.NextCursor, 1)
	if err != nil {
		return fmt.Errorf("third retention scan: %w", err)
	}
	if len(third.Targets) != 1 || third.Targets[0].SpaceID != lastSpace || third.Targets[0].CreatorID != "due-b" {
		return fmt.Errorf("within-aggregate continuation = %#v", third)
	}
	if _, err := repository.ScanPrivateDataRedactionDue(ctx, now, "", series.MaxPrivateDataRedactionTargets+1); !errors.Is(err, series.ErrInvalidCommand) {
		return fmt.Errorf("oversized retention target limit = %v", err)
	}
	if _, err := repository.ScanPrivateDataRedactionDue(ctx, now, "invalid", 1); !errors.Is(err, series.ErrInvalidCommand) {
		return fmt.Errorf("invalid retention cursor = %v", err)
	}
	return nil
}
