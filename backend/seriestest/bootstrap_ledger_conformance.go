package seriestest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/series"
)

// ReferenceBootstrapLedgerFactory creates a fresh ledger for conformance.
type ReferenceBootstrapLedgerFactory func() series.ReferenceBootstrapLedger

// CheckReferenceBootstrapLedger verifies the command/fingerprint invariant on
// which bootstrap retries depend. It intentionally includes a concurrency
// probe: a ledger that merely checks then writes without serialization is not
// safe for a host retry storm.
func CheckReferenceBootstrapLedger(factory ReferenceBootstrapLedgerFactory) []error {
	var ledger series.ReferenceBootstrapLedger
	if factory != nil {
		ledger = factory()
	}
	if ledger == nil {
		return []error{errors.New("nil reference bootstrap ledger")}
	}
	ctx := context.Background()
	authority := func(commandID string) series.ReferenceBootstrapAuthorityReservation {
		reservedAt := time.Now().UTC().Add(-time.Second)
		return series.ReferenceBootstrapAuthorityReservation{
			ProviderID: "authority", ReservationID: "reservation-" + commandID, RootCommandID: commandID,
			StageCommandID: series.BootstrapStageCommandID(commandID, series.BootstrapStageClaim), ActorID: "organiser", SpaceID: "space",
			Stage: series.BootstrapStageClaim, Revision: "revision", EvidenceID: "evidence", ReservedAt: reservedAt, ExpiresAt: reservedAt.Add(time.Minute),
		}
	}
	claim := series.ReferenceBootstrapClaim{CommandID: "bootstrap-command", Fingerprint: strings.Repeat("a", series.ReferenceBootstrapFingerprintLength)}
	if err := ledger.ClaimReferenceBootstrap(ctx, claim, authority(claim.CommandID)); err != nil {
		return []error{fmt.Errorf("first claim: %w", err)}
	}
	if err := ledger.ClaimReferenceBootstrap(ctx, claim, authority(claim.CommandID)); err != nil {
		return []error{fmt.Errorf("idempotent replay: %w", err)}
	}
	if err := ledger.ClaimReferenceBootstrap(ctx, series.ReferenceBootstrapClaim{CommandID: claim.CommandID, Fingerprint: strings.Repeat("b", series.ReferenceBootstrapFingerprintLength)}, authority(claim.CommandID)); !errors.Is(err, series.ErrReferenceBootstrapCommandConflict) {
		return []error{fmt.Errorf("conflicting payload = %v", err)}
	}
	expired := authority(claim.CommandID)
	expired.ReservedAt = time.Now().UTC().Add(-2 * time.Minute)
	expired.ExpiresAt = expired.ReservedAt.Add(time.Minute)
	if err := ledger.ClaimReferenceBootstrap(ctx, claim, expired); err == nil {
		return []error{errors.New("expired replay authority accepted")}
	}
	var wait sync.WaitGroup
	errs := make(chan error, 16)
	for range cap(errs) {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errs <- ledger.ClaimReferenceBootstrap(ctx, series.ReferenceBootstrapClaim{CommandID: "concurrent-command", Fingerprint: strings.Repeat("c", series.ReferenceBootstrapFingerprintLength)}, authority("concurrent-command"))
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return []error{fmt.Errorf("concurrent replay: %w", err)}
		}
	}
	return nil
}
