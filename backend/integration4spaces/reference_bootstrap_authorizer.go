// Package integration4spaces adapts the stable Core Spaces capability contract
// to the Competios reference-bootstrap authority port.  It intentionally does
// not import a Core Spaces facade or persistence implementation.
package integration4spaces

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

const (
	// capabilityTournamentSeriesBootstrap is the normal extension marker. A
	// successful role-aware bootstrap therefore makes the Space usable by the
	// same current-Space verifier that guards every later Series operation.
	capabilityTournamentSeriesBootstrap = "competios"
	purposeReferenceBootstrap           = "reference-bootstrap"
)

// ReferenceBootstrapAuthorizer maps a short-lived Core Spaces reservation to
// Competios' provider-neutral bootstrap evidence. The actor comes only from
// trusted bootstrap provenance, never a browser field.
type ReferenceBootstrapAuthorizer struct {
	authority contract4spaceus.RoleCapabilityAuthority
	validator contract4spaceus.TransactionalReservationValidator
	roles     []string
	now       func() time.Time
}

func NewReferenceBootstrapAuthorizer(authority contract4spaceus.RoleCapabilityAuthority, requiredRoles []string, now func() time.Time) (*ReferenceBootstrapAuthorizer, error) {
	validator, ok := authority.(contract4spaceus.TransactionalReservationValidator)
	roles := canonicalRoles(requiredRoles)
	if authority == nil || !ok || now == nil || len(roles) == 0 {
		return nil, errors.New("integration4spaces: role capability authority, standard roles, and clock are required")
	}
	return &ReferenceBootstrapAuthorizer{authority: authority, validator: validator, roles: roles, now: now}, nil
}

func (a *ReferenceBootstrapAuthorizer) ReserveReferenceBootstrapAuthority(ctx context.Context, provenance series.BootstrapProvenance, spaceID series.SpaceID) (series.ReferenceBootstrapAuthorityReservation, error) {
	if a == nil || a.authority == nil || a.now == nil || provenance.ActorID == "" || spaceID == "" {
		return series.ReferenceBootstrapAuthorityReservation{}, series.ErrReferenceBootstrapAuthority
	}
	// Core owns current membership and ordinary-space/capability validation.
	// A Competios stage can never request an unbounded authority window.
	reservation, err := a.authority.ReserveRoleCapability(facade.NewContextWithUserID(ctx, provenance.ActorID), contract4spaceus.ReserveRoleCapabilityRequest{
		ReserveCapabilityRequest: contract4spaceus.ReserveCapabilityRequest{
			SpaceID:    coretypes.SpaceID(spaceID),
			Capability: capabilityTournamentSeriesBootstrap,
			Purpose:    purposeReferenceBootstrap,
			Stage:      string(provenance.Stage),
			CommandID:  coreCommandID(provenance.StageCommandID),
			TTL:        series.MaxReferenceBootstrapAuthorityReservationTTL,
		},
		RequiredRoles: a.roles,
	})
	if err != nil {
		return series.ReferenceBootstrapAuthorityReservation{}, fmt.Errorf("reserve Core Spaces capability: %w", err)
	}
	if err = a.authority.ValidateReservation(ctx, reservation); err != nil {
		return series.ReferenceBootstrapAuthorityReservation{}, fmt.Errorf("validate Core Spaces capability: %w", err)
	}
	if reservation.SpaceID != coretypes.SpaceID(spaceID) || reservation.ActorID != provenance.ActorID ||
		reservation.Capability != capabilityTournamentSeriesBootstrap || reservation.Purpose != purposeReferenceBootstrap ||
		reservation.Stage != string(provenance.Stage) || reservation.TTL <= 0 || reservation.TTL > series.MaxReferenceBootstrapAuthorityReservationTTL ||
		reservation.IssuedAt.IsZero() || reservation.ExpiresAt.IsZero() || reservation.ID == "" || reservation.EvidenceID == "" || reservation.CommandDigest == "" {
		return series.ReferenceBootstrapAuthorityReservation{}, series.ErrReferenceBootstrapAuthority
	}
	issuedAt, expiresAt := reservation.IssuedAt.UTC(), reservation.ExpiresAt.UTC()
	if !expiresAt.After(issuedAt) || expiresAt.Sub(issuedAt) > series.MaxReferenceBootstrapAuthorityReservationTTL || a.now().UTC().Before(issuedAt) || !a.now().UTC().Before(expiresAt) {
		return series.ReferenceBootstrapAuthorityReservation{}, series.ErrReferenceBootstrapAuthority
	}
	return series.ReferenceBootstrapAuthorityReservation{
		ProviderID: "core-spaces-capability-v1", ReservationID: reservation.ID, CommandDigest: reservation.CommandDigest,
		RootCommandID: provenance.RootCommandID, StageCommandID: provenance.StageCommandID,
		ActorID: provenance.ActorID, SpaceID: spaceID, Stage: provenance.Stage,
		Revision: strconv.Itoa(reservation.SpaceRevision), EvidenceID: reservation.EvidenceID,
		ReservedAt: issuedAt, ExpiresAt: expiresAt,
	}, nil
}

// ValidateReferenceBootstrapAuthorityInTransaction reconstitutes precisely the
// Core reservation that was issued above and validates it in Competios' own
// write transaction. It is the required revocation fence; Reserve/Validate
// outside a write transaction is intentionally insufficient.
func (a *ReferenceBootstrapAuthorizer) ValidateReferenceBootstrapAuthorityInTransaction(ctx context.Context, tx dal.ReadwriteTransaction, value series.ReferenceBootstrapAuthorityReservation, observedAt time.Time) error {
	if a == nil || a.validator == nil || tx == nil || observedAt.IsZero() || value.ProviderID != "core-spaces-capability-v1" ||
		value.ReservationID == "" || value.CommandDigest == "" || value.EvidenceID == "" || value.ActorID == "" || value.SpaceID == "" ||
		value.ReservedAt.IsZero() || value.ExpiresAt.IsZero() || !value.ExpiresAt.After(value.ReservedAt) || value.ExpiresAt.Sub(value.ReservedAt) > series.MaxReferenceBootstrapAuthorityReservationTTL {
		return series.ErrReferenceBootstrapAuthority
	}
	reservation, err := coreReservation(value)
	if err != nil {
		return series.ErrReferenceBootstrapAuthority
	}
	return a.validator.ValidateReservationInTransaction(ctx, tx, reservation, observedAt.UTC())
}

// ValidateReferenceBootstrapAuthority rechecks a reservation outside a
// caller-owned transaction. It is appropriate only for a read-only bootstrap
// boundary; durable Competios writes continue to use the transaction-bound
// method above.
func (a *ReferenceBootstrapAuthorizer) ValidateReferenceBootstrapAuthority(ctx context.Context, value series.ReferenceBootstrapAuthorityReservation) error {
	if a == nil || a.authority == nil || value.ProviderID != "core-spaces-capability-v1" {
		return series.ErrReferenceBootstrapAuthority
	}
	reservation, err := coreReservation(value)
	if err != nil {
		return series.ErrReferenceBootstrapAuthority
	}
	if err = a.authority.ValidateReservation(ctx, reservation); err != nil {
		return errors.Join(series.ErrReferenceBootstrapAuthority, err)
	}
	return nil
}

func coreReservation(value series.ReferenceBootstrapAuthorityReservation) (contract4spaceus.Reservation, error) {
	revision, err := strconv.Atoi(value.Revision)
	if err != nil || revision < 0 {
		return contract4spaceus.Reservation{}, errors.New("invalid Core Space revision")
	}
	return contract4spaceus.Reservation{
		ID: value.ReservationID, EvidenceID: value.EvidenceID, CommandDigest: value.CommandDigest,
		SpaceID: coretypes.SpaceID(value.SpaceID), ActorID: value.ActorID,
		Capability: capabilityTournamentSeriesBootstrap, Purpose: purposeReferenceBootstrap, Stage: string(value.Stage),
		IssuedAt: value.ReservedAt, ExpiresAt: value.ExpiresAt, TTL: value.ExpiresAt.Sub(value.ReservedAt), SpaceRevision: revision,
	}, nil
}

var _ series.ReferenceBootstrapAuthorizer = (*ReferenceBootstrapAuthorizer)(nil)
var _ dal4competios.ReferenceBootstrapTransactionValidator = (*ReferenceBootstrapAuthorizer)(nil)

// coreCommandID maps Competios' longer stage command identifier into Core's
// strict 64-byte safe-label namespace without losing uniqueness. The original
// stage command remains in Competios' reservation and durable receipts.
func coreCommandID(stageCommandID string) string {
	sum := sha256.Sum256([]byte(stageCommandID))
	return fmt.Sprintf("m.%x", sum[:31]) // 2 + 62 == Core's 64-byte limit.
}

// CapabilityNamespace documents the only Core capability this adapter can
// reserve. It is useful to host composition without exposing mutable knobs.
func CapabilityNamespace() string { return capabilityTournamentSeriesBootstrap }
