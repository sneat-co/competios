package integration4spaces

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/series"
)

// OrganiserOperationAuthority adapts the already-configured Series capability
// policy to the protected organiser console. It deliberately adds no parallel
// organiser role: the Series authority rechecks the current Core Space/module
// and configured standard roles before every console action or replay read.
type OrganiserOperationAuthority struct {
	seriesAuthority series.AuthorityPort
}

var _ api4competiosapp.OrganiserOperationAuthority = (*OrganiserOperationAuthority)(nil)

func NewOrganiserOperationAuthority(authority series.AuthorityPort) (*OrganiserOperationAuthority, error) {
	if authority == nil {
		return nil, errors.New("integration4spaces: Series authority is required for organiser operations")
	}
	return &OrganiserOperationAuthority{seriesAuthority: authority}, nil
}

func (a *OrganiserOperationAuthority) AuthorizeOrganiserOperation(ctx context.Context, spaceID series.SpaceID, actorID string) error {
	if a == nil || a.seriesAuthority == nil || spaceID == "" || actorID == "" {
		return series.ErrUnauthorized
	}
	return a.seriesAuthority.Authorize(ctx, spaceID, actorID, series.CapabilityManageSeries)
}
