package seriesinteraction

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type ProjectionSourceCommandFixture struct {
	Subject     Subject
	Interaction StoredInteraction
	Action      contract4competios.InteractionAction
	Conflict    contract4competios.InteractionAction
	CommandID   string
	Version     string
}

// CheckProjectionSourceCommandConformance proves the command-ID contract that
// Service recovery relies upon: concurrent identical attempts converge on one
// canonical projection/receipt, Find reads it, and conflicting reuse of the
// same ID fails closed. A source that performs effects outside its aggregate
// receipt transaction cannot satisfy this contract reliably.
func CheckProjectionSourceCommandConformance(ctx context.Context, source ProjectionSource, fixture ProjectionSourceCommandFixture) error {
	if source == nil || !statefulAction(fixture.Action) || !statefulAction(fixture.Conflict) || fixture.Action == fixture.Conflict || fixture.CommandID == "" || !validVersion(fixture.Version) {
		return fmt.Errorf("invalid projection source conformance fixture")
	}
	type result struct {
		projection contract4competios.PersonalTournamentStatusProjection
		err        error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			projection, err := source.ExecuteInteractionAction(ctx, fixture.Subject, cloneInteraction(fixture.Interaction), fixture.Action, fixture.CommandID, fixture.Version)
			results <- result{projection: cloneProjection(projection), err: err}
		}()
	}
	wg.Wait()
	close(results)
	var canonical []byte
	for result := range results {
		if result.err != nil {
			return fmt.Errorf("identical execute: %w", result.err)
		}
		encoded, err := json.Marshal(result.projection)
		if err != nil {
			return err
		}
		if canonical == nil {
			canonical = encoded
		} else if string(canonical) != string(encoded) {
			return fmt.Errorf("identical command returned divergent projections")
		}
	}
	foundProjection, found, err := source.FindInteractionCommand(ctx, fixture.Subject, cloneInteraction(fixture.Interaction), fixture.Action, fixture.CommandID, fixture.Version)
	if err != nil || !found {
		return fmt.Errorf("find canonical receipt found=%v: %w", found, err)
	}
	encodedFound, err := json.Marshal(foundProjection)
	if err != nil || string(canonical) != string(encodedFound) {
		return fmt.Errorf("find returned non-canonical projection: %w", err)
	}
	if _, err := source.ExecuteInteractionAction(ctx, fixture.Subject, cloneInteraction(fixture.Interaction), fixture.Conflict, fixture.CommandID, fixture.Version); err == nil {
		return fmt.Errorf("conflicting command-ID reuse succeeded")
	}
	return nil
}
