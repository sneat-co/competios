package memoryrepo

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestOrganiserOperationPlanRepositoryConformance(t *testing.T) {
	for _, violation := range competiostest.CheckOrganiserOperationPlanRepository(func() competios.OrganiserOperationPlanRepository {
		return NewOrganiserOperationPlanRepository()
	}) {
		t.Error(violation)
	}
}

func TestOrganiserOperationPlanRepositoryRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository := &OrganiserOperationPlanRepository{}
	accept := func(*competios.OrganiserOperationPlan) error { return nil }
	for name, test := range map[string]struct {
		call func() error
		want error
	}{
		"create an invalid plan": {func() error { return repository.CreateOrganiserOperationPlan(ctx, nil) }, competios.ErrInvalidCommand},
		"get without a space":    {func() error { _, err := repository.GetOrganiserOperationPlan(ctx, "", "edition"); return err }, competios.ErrInvalidCommand},
		"get an absent plan":     {func() error { _, err := repository.GetOrganiserOperationPlan(ctx, "space", "edition"); return err }, contract4competios.ErrNotFound},
		"update without a change": {func() error {
			_, err := repository.UpdateOrganiserOperationPlan(ctx, "space", "edition", nil)
			return err
		}, competios.ErrInvalidCommand},
		"update an absent plan": {func() error {
			_, err := repository.UpdateOrganiserOperationPlan(ctx, "space", "edition", accept)
			return err
		}, contract4competios.ErrNotFound},
	} {
		if err := test.call(); !errors.Is(err, test.want) {
			t.Errorf("%s = %v, want %v", name, err, test.want)
		}
	}
	// The zero value is a usable, empty store.
	plan := &competios.OrganiserOperationPlan{SeriesSpaceID: "space", EditionID: "edition", TargetCompetitionID: "competition", Version: 1}
	if err := repository.CreateOrganiserOperationPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if stored, err := repository.GetOrganiserOperationPlan(ctx, "space", "edition"); err != nil || stored.TargetCompetitionID != "competition" {
		t.Errorf("stored plan = (%+v, %v)", stored, err)
	}
}
