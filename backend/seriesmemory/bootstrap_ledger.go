package seriesmemory

import (
	"context"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/series"
)

// ReferenceBootstrapLedger is the in-memory transactional implementation for
// tests and host fixtures. Production adapters must provide the same global
// command/fingerprint uniqueness guarantee durably.
type ReferenceBootstrapLedger struct {
	mu     sync.Mutex
	claims map[string]string
	clock  func() time.Time
}

func NewReferenceBootstrapLedger() *ReferenceBootstrapLedger {
	return NewReferenceBootstrapLedgerWithClock(time.Now)
}

func NewReferenceBootstrapLedgerWithClock(clock func() time.Time) *ReferenceBootstrapLedger {
	if clock == nil {
		clock = time.Now
	}
	return &ReferenceBootstrapLedger{claims: make(map[string]string), clock: clock}
}

func (l *ReferenceBootstrapLedger) ClaimReferenceBootstrap(_ context.Context, claim series.ReferenceBootstrapClaim, authority series.ReferenceBootstrapAuthorityReservation) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	provenance := series.BootstrapProvenance{RootCommandID: claim.CommandID, StageCommandID: series.BootstrapStageCommandID(claim.CommandID, series.BootstrapStageClaim), ActorID: authority.ActorID, Stage: series.BootstrapStageClaim}
	if !series.ValidReferenceBootstrapClaim(claim) || !series.ValidReferenceBootstrapAuthorityReservation(authority, provenance, authority.SpaceID, l.clock().UTC()) {
		return series.ErrInvalidSeries
	}
	if fingerprint, exists := l.claims[claim.CommandID]; exists {
		if fingerprint != claim.Fingerprint {
			return series.ErrReferenceBootstrapCommandConflict
		}
		return nil
	}
	l.claims[claim.CommandID] = claim.Fingerprint
	return nil
}

var _ series.ReferenceBootstrapLedger = (*ReferenceBootstrapLedger)(nil)
