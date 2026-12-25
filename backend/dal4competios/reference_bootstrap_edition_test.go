package dal4competios

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// TestResolveEditionIDBySlugRoundTrips proves the slug-to-ID join the
// production edition-slug resolver depends on actually resolves a real,
// bootstrapped edition. Regression caught: ResolveEditionIDBySlug returning a
// zero-value or mismatched ID instead of failing, which the resolver's own
// defensive checks would then have to catch — this proves the repository side
// of that join is sound on its own.
func TestResolveEditionIDBySlugRoundTrips(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	repository := NewWithReferenceBootstrapClock(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("resolve-root", "resolve-edition", "resolve-season", now)
	if err := service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	editionID, err := repository.ResolveEditionIDBySlug(ctx, request.SpaceID, request.Spec.Slug)
	if err != nil || editionID != request.Spec.ID {
		t.Fatalf("ResolveEditionIDBySlug() = (%q, %v), want (%q, nil)", editionID, err, request.Spec.ID)
	}
}

// TestResolveEditionIDBySlugUnknownSlugNotFound proves an unregistered slug is
// refused with a typed not-found error rather than a zero-value ID that a
// careless caller could treat as real.
func TestResolveEditionIDBySlugUnknownSlugNotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	repository := NewWithReferenceBootstrapClock(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	if editionID, err := repository.ResolveEditionIDBySlug(ctx, "series-space", "never-created"); !errors.Is(err, series.ErrEditionNotFound) || editionID != "" {
		t.Fatalf("ResolveEditionIDBySlug() on an unknown slug = (%q, %v), want (\"\", ErrEditionNotFound)", editionID, err)
	}
}

// TestResolveEditionIDBySlugWrongSpaceNotFound is the identity-boundary proof
// task 11 exists for: the same slug string registered under one Space must
// not resolve under a different Space. Regression caught: one Space's Edition
// being reachable through another Space's slug namespace, which would let an
// edition-scoped route leak across tenants.
func TestResolveEditionIDBySlugWrongSpaceNotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	repository := NewWithReferenceBootstrapClock(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("cross-space-root", "cross-space-edition", "shared-slug", now)
	if err := service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	if editionID, err := repository.ResolveEditionIDBySlug(ctx, "a-different-space", request.Spec.Slug); !errors.Is(err, series.ErrEditionNotFound) || editionID != "" {
		t.Fatalf("ResolveEditionIDBySlug() under the wrong Space = (%q, %v), want (\"\", ErrEditionNotFound)", editionID, err)
	}
	// Control: the exact same slug still resolves under its own Space.
	if editionID, err := repository.ResolveEditionIDBySlug(ctx, request.SpaceID, request.Spec.Slug); err != nil || editionID != request.Spec.ID {
		t.Fatalf("ResolveEditionIDBySlug() under the owning Space = (%q, %v), want (%q, nil)", editionID, err, request.Spec.ID)
	}
}

// TestEnsureEditionTargetCompetitionRefusesSecondDifferentTargetAndPreservesFirst
// proves the write-once binding: once an Edition has adopted a target
// Competition, a second EnsureEditionTargetCompetition naming a different
// Competition is refused, and the original binding is left completely intact.
// Regression caught: one Competition adopted by two Editions (or one Edition
// silently retargeted to a second Competition) — season standings would then
// be computed from a Competition belonging to the wrong season, which is
// exactly the integrity failure this AC exists to prevent.
func TestEnsureEditionTargetCompetitionRefusesSecondDifferentTargetAndPreservesFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	repository := NewWithReferenceBootstrapClock(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("retarget-root", "retarget-edition", "retarget-season", now)
	if err := service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	firstBinding, firstCompetition, firstReceipt := dalEditionTargetCreationNamed(t, "first-target-root", "first-competition", "First Competition", now)
	firstStored, created, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, firstBinding, firstCompetition, firstReceipt)
	if err != nil || !created || firstStored.ID != firstCompetition.ID {
		t.Fatalf("first target binding = (%+v, %v, %v)", firstStored, created, err)
	}

	secondBinding, secondCompetition, secondReceipt := dalEditionTargetCreationNamed(t, "second-target-root", "second-competition", "Second Competition", now)
	if stored, created, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, secondBinding, secondCompetition, secondReceipt); !errors.Is(err, series.ErrEditionTargetConflict) || stored != nil || created {
		t.Fatalf("second, different target = (%+v, %v, %v), want (nil, false, ErrEditionTargetConflict)", stored, created, err)
	}

	// The first binding must still be exactly what it was: re-observing it
	// with the same inputs replays cleanly rather than erroring or drifting.
	replayed, created, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, firstBinding, firstCompetition, firstReceipt)
	if err != nil || created || replayed == nil || replayed.ID != firstCompetition.ID {
		t.Fatalf("re-observed first target after a rejected retarget = (%+v, %v, %v), want the original, unreplaced binding", replayed, created, err)
	}
	edition, err := repository.GetEdition(ctx, request.SpaceID, request.Spec.ID)
	if err != nil || edition.Target == nil || edition.Target.CompetitionID != firstCompetition.ID {
		t.Fatalf("Edition target after a rejected retarget = %+v, %v, want it still bound to %q", edition.Target, err, firstCompetition.ID)
	}
}

// TestEnsureEditionTargetCompetitionSameTargetIsIdempotent proves the
// companion half of the write-once guarantee: repeating the exact same
// binding is a safe replay, not a conflict, and does not create a second
// Competition record.
func TestEnsureEditionTargetCompetitionSameTargetIsIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	repository := NewWithReferenceBootstrapClock(sneatcoretesting.NewInMemoryTestDB(), func() time.Time { return now })
	service, err := series.NewEditionService(repository, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := dalEditionRequest("idempotent-root", "idempotent-edition", "idempotent-season", now)
	if err := service.EnsureEdition(ctx, request); err != nil {
		t.Fatal(err)
	}
	binding, competition, receipt := dalEditionTargetCreation(t, "idempotent-target-root", "idempotent-competition", now)
	first, created, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, binding, competition, receipt)
	if err != nil || !created {
		t.Fatalf("first target binding = (%+v, %v, %v)", first, created, err)
	}
	second, created, err := repository.EnsureEditionTargetCompetition(ctx, request.SpaceID, request.Spec.ID, binding, competition, receipt)
	if err != nil || created {
		t.Fatalf("idempotent replay = (%+v, created=%v, %v), want created=false", second, created, err)
	}
	if !competios.SameImmutableCompetition(first, second) {
		t.Fatalf("idempotent replay returned a different Competition: first=%+v second=%+v", first, second)
	}
}
