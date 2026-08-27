package integration4spaces

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

const (
	competitionCreationAuthorityProvider = "core-spaces-competition-creation-v1"
	purposeCompetitionCreation           = "competition-creation"
	stageCompetitionCreation             = "reference-bootstrap-target-competition"
)

// CompetitionCreationAuthorityConfig maps one explicit Core Space role to
// protected reference-bootstrap competition creation. One role avoids
// recording an ambiguous role label in a durable Competios receipt; Core still
// owns the current role, membership, module and reservation evidence.
type CompetitionCreationAuthorityConfig struct {
	Authority    contract4spaceus.RoleCapabilityAuthority
	RequiredRole string
	Now          func() time.Time
}

// CompetitionCreationAuthority reserves and transactionally revalidates an
// organiser's Core Space authority. It is intentionally specific to creation:
// other Competios operations retain their own authority ports and policies.
type CompetitionCreationAuthority struct {
	authority    contract4spaceus.RoleCapabilityAuthority
	validator    contract4spaceus.TransactionalReservationValidator
	requiredRole string
	now          func() time.Time
}

func NewCompetitionCreationAuthority(config CompetitionCreationAuthorityConfig) (*CompetitionCreationAuthority, error) {
	validator, ok := config.Authority.(contract4spaceus.TransactionalReservationValidator)
	roles := canonicalRoles([]string{config.RequiredRole})
	if config.Authority == nil || !ok || config.Now == nil || len(roles) != 1 {
		return nil, errors.New("integration4spaces: one Core role-capability authority, standard role, and clock are required for competition creation")
	}
	return &CompetitionCreationAuthority{authority: config.Authority, validator: validator, requiredRole: roles[0], now: config.Now}, nil
}

// ReserveCompetitionCreation binds Core's opaque reservation to the exact
// protected Competios command. Browser-provided role or Space data is never
// consulted; the trusted caller's authenticated actor is the sole subject.
func (a *CompetitionCreationAuthority) ReserveCompetitionCreation(
	ctx context.Context,
	caller contract4competios.CallerContext,
	request competios.CompetitionCreationAuthorityRequest,
) (competios.ReservedCompetitionOrganiserIdentity, error) {
	if a == nil || a.authority == nil || a.now == nil || caller.Principal.Kind != contract4competios.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" || string(caller.Principal.ActorID) != request.ActorID || request.CommandID == "" ||
		request.CompetitionID == "" || request.OwnerSpaceID == "" {
		return competios.ReservedCompetitionOrganiserIdentity{}, contract4competios.ErrNotFound
	}
	reservation, err := a.authority.ReserveRoleCapability(facade.NewContextWithUserID(ctx, string(caller.Principal.ActorID)), contract4spaceus.ReserveRoleCapabilityRequest{
		ReserveCapabilityRequest: contract4spaceus.ReserveCapabilityRequest{
			SpaceID:    coretypes.SpaceID(request.OwnerSpaceID),
			Capability: CapabilityNamespace(),
			Purpose:    purposeCompetitionCreation,
			Stage:      stageCompetitionCreation,
			CommandID:  coreCommandID(request.CommandID),
			TTL:        contract4spaceus.MaxReservationTTL,
		},
		RequiredRoles: []string{a.requiredRole},
	})
	if err != nil {
		return competios.ReservedCompetitionOrganiserIdentity{}, fmt.Errorf("reserve Core Space competition authority: %w", err)
	}
	if err = a.authority.ValidateReservation(ctx, reservation); err != nil {
		return competios.ReservedCompetitionOrganiserIdentity{}, fmt.Errorf("validate Core Space competition authority: %w", err)
	}
	if reservation.SpaceID != coretypes.SpaceID(request.OwnerSpaceID) || reservation.ActorID != request.ActorID ||
		reservation.Capability != CapabilityNamespace() || reservation.Purpose != purposeCompetitionCreation || reservation.Stage != stageCompetitionCreation ||
		reservation.ID == "" || reservation.EvidenceID == "" || reservation.CommandDigest == "" || reservation.IssuedAt.IsZero() || reservation.ExpiresAt.IsZero() ||
		!reservation.ExpiresAt.After(reservation.IssuedAt) || reservation.ExpiresAt.Sub(reservation.IssuedAt) > contract4spaceus.MaxReservationTTL ||
		a.now().UTC().Before(reservation.IssuedAt) || !a.now().UTC().Before(reservation.ExpiresAt) {
		return competios.ReservedCompetitionOrganiserIdentity{}, contract4competios.ErrNotFound
	}
	return competios.ReservedCompetitionOrganiserIdentity{
		CompetitionOrganiserIdentity: competios.CompetitionOrganiserIdentity{
			UserID: request.ActorID, SpaceID: request.OwnerSpaceID, Role: a.requiredRole, EvidenceID: reservation.EvidenceID,
		},
		Reservation: competios.EnrollmentAuthorityReservation{
			ProviderID: competitionCreationAuthorityProvider, ReservationID: reservation.ID, CommandDigest: reservation.CommandDigest, CommandID: request.CommandID,
			SubjectUserID: request.ActorID, ActorRole: a.requiredRole, ScopeID: string(request.OwnerSpaceID),
			Decision: competios.EnrollmentAuthorityCompetitionCreation, Revision: strconv.Itoa(reservation.SpaceRevision), EvidenceID: reservation.EvidenceID,
			ReservedAt: reservation.IssuedAt.UTC(), ExpiresAt: reservation.ExpiresAt.UTC(),
		},
	}, nil
}

// ValidateCompetitionCreationAuthorityInTransaction reconstitutes the exact
// Core proof recorded in a creation receipt and checks it in the caller's
// Firestore transaction. Reserve/Validate before the transaction is never a
// sufficient substitute for this revocation fence.
func (a *CompetitionCreationAuthority) ValidateCompetitionCreationAuthorityInTransaction(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	receipt competios.CompetitionCreationReceipt,
	observedAt time.Time,
) error {
	if a == nil || a.validator == nil || tx == nil || observedAt.IsZero() || !competios.ValidCompetitionCreationReceiptAt(receipt, observedAt.UTC()) {
		return competios.ErrInvalidCompetition
	}
	reservation, err := competitionCreationCoreReservation(receipt)
	if err != nil {
		return competios.ErrInvalidCompetition
	}
	if err = a.validator.ValidateReservationInTransaction(ctx, tx, reservation, observedAt.UTC()); err != nil {
		return errors.Join(competios.ErrInvalidCompetition, err)
	}
	return nil
}

func competitionCreationCoreReservation(receipt competios.CompetitionCreationReceipt) (contract4spaceus.Reservation, error) {
	request, value := receipt.Request, receipt.Authority
	revision, err := strconv.Atoi(value.Revision)
	if err != nil || revision < 0 || value.ProviderID != competitionCreationAuthorityProvider ||
		value.ReservationID == "" || value.CommandDigest == "" || value.EvidenceID == "" || value.SubjectUserID != request.ActorID || value.ActorRole == "" ||
		value.CommandID != request.CommandID || value.ScopeID != string(request.OwnerSpaceID) || value.Decision != competios.EnrollmentAuthorityCompetitionCreation ||
		value.ReservedAt.IsZero() || value.ExpiresAt.IsZero() || !value.ExpiresAt.After(value.ReservedAt) || value.ExpiresAt.Sub(value.ReservedAt) > contract4spaceus.MaxReservationTTL {
		return contract4spaceus.Reservation{}, errors.New("invalid Core competition-creation reservation")
	}
	return contract4spaceus.Reservation{
		ID: value.ReservationID, EvidenceID: value.EvidenceID, CommandDigest: value.CommandDigest,
		SpaceID: coretypes.SpaceID(request.OwnerSpaceID), ActorID: request.ActorID,
		Capability: CapabilityNamespace(), Purpose: purposeCompetitionCreation, Stage: stageCompetitionCreation,
		IssuedAt: value.ReservedAt, ExpiresAt: value.ExpiresAt, TTL: value.ExpiresAt.Sub(value.ReservedAt), SpaceRevision: revision,
	}, nil
}

var _ competios.CompetitionCreationAuthority = (*CompetitionCreationAuthority)(nil)
