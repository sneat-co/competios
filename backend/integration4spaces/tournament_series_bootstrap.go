package integration4spaces

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

// TournamentSeriesSpaceBootstrap adapts the role-aware Core reservation to
// the Series Space bootstrap boundary. Reserving the normal "competios"
// capability is the atomic Core write that enables the module; this adapter
// then rechecks the exact reservation and present Space state before allowing
// later Competios bootstrap stages to continue.
type TournamentSeriesSpaceBootstrap struct {
	bootstrap *ReferenceBootstrapAuthorizer
	access    contract4spaceus.AccessAuthority
	moduleID  string
}

var _ series.TournamentSeriesSpaceBootstrapPort = (*TournamentSeriesSpaceBootstrap)(nil)

func NewTournamentSeriesSpaceBootstrap(bootstrap *ReferenceBootstrapAuthorizer, access contract4spaceus.AccessAuthority, moduleID string) (*TournamentSeriesSpaceBootstrap, error) {
	if bootstrap == nil || access == nil || !validModuleID(moduleID) || moduleID != CapabilityNamespace() {
		return nil, errors.New("integration4spaces: role bootstrap authority and normal Competios module are required")
	}
	return &TournamentSeriesSpaceBootstrap{bootstrap: bootstrap, access: access, moduleID: moduleID}, nil
}

func (a *TournamentSeriesSpaceBootstrap) EnsureTournamentSeriesSpace(ctx context.Context, request series.EnsureTournamentSeriesSpaceRequest) error {
	if a == nil || request.Spec.ID == "" || request.Spec.ID != request.AuthorityReservation.SpaceID || request.Provenance.Stage != series.BootstrapStageSpace ||
		request.AuthorityReservation.Stage != series.BootstrapStageSpace || request.Provenance.ActorID == "" || request.Provenance.ActorID != request.AuthorityReservation.ActorID {
		return series.ErrReferenceBootstrapAuthority
	}
	if err := a.bootstrap.ValidateReferenceBootstrapAuthority(ctx, request.AuthorityReservation); err != nil {
		return err
	}
	return a.access.VerifyActiveOrdinarySpace(ctx, coretypes.SpaceID(request.Spec.ID), a.moduleID)
}
