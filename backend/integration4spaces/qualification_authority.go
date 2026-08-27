package integration4spaces

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

const stageQualificationAuthority = "qualification-authority"

// QualificationAuthorityConfig binds one explicit Core Space role to
// protected qualification-ledger writes. QualificationCommand carries no
// SpaceID (see the Season 1 founder-reviewable default this adapter
// implements), so the Series Space is fixed here in configuration rather
// than read from the command; generalising to a per-command or per-creator
// Space is deferred until a second series needs it.
type QualificationAuthorityConfig struct {
	Authority    contract4spaceus.RoleCapabilityAuthority
	SpaceID      series.SpaceID
	RequiredRole string
	Now          func() time.Time
}

// QualificationAuthority reserves and hard-checks Core Space authority for
// every qualification-ledger command. It mirrors
// CompetitionCreationAuthority.ReserveCompetitionCreation exactly: reserve,
// validate, then recheck every returned Core field before trusting it.
type QualificationAuthority struct {
	authority    contract4spaceus.RoleCapabilityAuthority
	validator    contract4spaceus.TransactionalReservationValidator
	spaceID      series.SpaceID
	requiredRole string
	now          func() time.Time
}

var _ competios.QualificationAuthorizer = (*QualificationAuthority)(nil)

func NewQualificationAuthority(config QualificationAuthorityConfig) (*QualificationAuthority, error) {
	validator, ok := config.Authority.(contract4spaceus.TransactionalReservationValidator)
	roles := canonicalRoles([]string{config.RequiredRole})
	if config.Authority == nil || !ok || config.SpaceID == "" || config.Now == nil || len(roles) != 1 {
		return nil, errors.New("integration4spaces: one Core role-capability authority, fixed Series Space, standard role, and clock are required for qualification authority")
	}
	return &QualificationAuthority{authority: config.Authority, validator: validator, spaceID: config.SpaceID, requiredRole: roles[0], now: config.Now}, nil
}

// ReserveQualificationAuthority runs before any protected qualification
// target, repository, or source-result read (see the port's own doc
// comment). Purpose is the exact command action string (e.g.
// "assign-qualified-champion" or "correct-qualified-event-roster"), so a
// reservation for one qualification action can never be replayed for
// another; the fixed Series Space and required role are this adapter's own
// configuration, never caller-supplied.
func (a *QualificationAuthority) ReserveQualificationAuthority(ctx context.Context, authorization competios.QualificationAuthorization) (competios.QualificationAuthorityReservation, error) {
	command := authorization.Command
	if a == nil || a.authority == nil || a.now == nil || authorization.Action == "" ||
		command.CommandID == "" || command.TargetCompetitionID == "" || command.ActorUserID == "" {
		return competios.QualificationAuthorityReservation{}, contract4competios.ErrNotFound
	}
	reservation, err := a.authority.ReserveRoleCapability(facade.NewContextWithUserID(ctx, command.ActorUserID), contract4spaceus.ReserveRoleCapabilityRequest{
		ReserveCapabilityRequest: contract4spaceus.ReserveCapabilityRequest{
			SpaceID:    coretypes.SpaceID(a.spaceID),
			Capability: CapabilityNamespace(),
			Purpose:    authorization.Action,
			Stage:      stageQualificationAuthority,
			CommandID:  coreCommandID(command.CommandID),
			TTL:        contract4spaceus.MaxReservationTTL,
		},
		RequiredRoles: []string{a.requiredRole},
	})
	if err != nil {
		return competios.QualificationAuthorityReservation{}, fmt.Errorf("reserve Core Space qualification authority: %w", err)
	}
	if err = a.authority.ValidateReservation(ctx, reservation); err != nil {
		return competios.QualificationAuthorityReservation{}, fmt.Errorf("validate Core Space qualification authority: %w", err)
	}
	if reservation.SpaceID != coretypes.SpaceID(a.spaceID) || reservation.ActorID != command.ActorUserID ||
		reservation.Capability != CapabilityNamespace() || reservation.Purpose != authorization.Action || reservation.Stage != stageQualificationAuthority ||
		reservation.ID == "" || reservation.EvidenceID == "" || reservation.CommandDigest == "" || reservation.IssuedAt.IsZero() || reservation.ExpiresAt.IsZero() ||
		!reservation.ExpiresAt.After(reservation.IssuedAt) || reservation.ExpiresAt.Sub(reservation.IssuedAt) > contract4spaceus.MaxReservationTTL ||
		a.now().UTC().Before(reservation.IssuedAt) || !a.now().UTC().Before(reservation.ExpiresAt) {
		return competios.QualificationAuthorityReservation{}, contract4competios.ErrNotFound
	}
	return competios.QualificationAuthorityReservation{
		ID: reservation.ID, CommandID: command.CommandID,
		TargetCompetitionID: command.TargetCompetitionID, ActorUserID: command.ActorUserID,
	}, nil
}
