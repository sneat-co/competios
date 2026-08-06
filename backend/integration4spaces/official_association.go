package integration4spaces

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/linkage/contract4linkage"
	"github.com/sneat-co/sneat-core-modules/linkage/dto4linkage"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

// OfficialAssociationConfig binds a product-owned association identifier to
// one exact Core Linkage edge. The identifier is configuration, not proof;
// OfficialAssociation returns true only while the reciprocal edge exists with
// precisely the configured pair of roles.
type OfficialAssociationConfig struct {
	ID            string
	SourceSpaceID coretypes.SpaceID
	TargetSpaceID series.SpaceID
	Roles         dto4linkage.SpaceLinkRolePair
}

// OfficialAssociationAuthority implements the Series official-association
// query and bootstrap verification ports. It intentionally has no write
// method: creation/revocation of the generic Linkage edge remains with the
// authoritative Linkage owner, and Competios cannot promote a loose edge into
// an official relationship.
type OfficialAssociationAuthority struct {
	reader  contract4linkage.DirectedSpaceLinkReader
	bySpace map[series.SpaceID]OfficialAssociationConfig
}

var _ series.AssociationPort = (*OfficialAssociationAuthority)(nil)
var _ series.OfficialAssociationBootstrapPort = (*OfficialAssociationAuthority)(nil)

func NewOfficialAssociationAuthority(reader contract4linkage.DirectedSpaceLinkReader, values []OfficialAssociationConfig) (*OfficialAssociationAuthority, error) {
	if reader == nil {
		return nil, errors.New("integration4spaces: Core Linkage reader is required")
	}
	result := &OfficialAssociationAuthority{reader: reader, bySpace: make(map[series.SpaceID]OfficialAssociationConfig, len(values))}
	seenIDs := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value.ID == "" || value.TargetSpaceID == "" || value.SourceSpaceID == "" || value.SourceSpaceID == coretypes.SpaceID(value.TargetSpaceID) || value.Roles.Validate() != nil {
			return nil, errors.New("integration4spaces: invalid official association configuration")
		}
		if _, exists := result.bySpace[value.TargetSpaceID]; exists {
			return nil, errors.New("integration4spaces: duplicate official association target")
		}
		if _, exists := seenIDs[value.ID]; exists {
			return nil, errors.New("integration4spaces: duplicate official association ID")
		}
		seenIDs[value.ID] = struct{}{}
		result.bySpace[value.TargetSpaceID] = value
	}
	return result, nil
}

func (a *OfficialAssociationAuthority) OfficialAssociation(ctx context.Context, spaceID series.SpaceID) (series.Association, error) {
	if a == nil || a.reader == nil || spaceID == "" {
		return series.Association{}, series.ErrUnauthorized
	}
	config, exists := a.bySpace[spaceID]
	if !exists {
		return series.Association{Official: false}, nil
	}
	official, err := a.reader.HasDirectedSpaceLink(ctx, contract4linkage.DirectedSpaceLink{
		SourceSpaceID: config.SourceSpaceID,
		TargetSpaceID: coretypes.SpaceID(config.TargetSpaceID),
		Roles:         config.Roles,
	})
	if err != nil {
		return series.Association{}, err
	}
	return series.Association{ID: config.ID, Official: official}, nil
}

func (a *OfficialAssociationAuthority) EnsureTrustedOfficialAssociation(ctx context.Context, request series.EnsureOfficialAssociationRequest) error {
	if a == nil || request.SpaceID == "" || request.Spec.ID == "" || request.SpaceID != request.AuthorityReservation.SpaceID ||
		request.Provenance.ActorID == "" || request.Provenance.ActorID != request.AuthorityReservation.ActorID ||
		request.Provenance.Stage != series.BootstrapStageAssociation || request.AuthorityReservation.Stage != series.BootstrapStageAssociation {
		return series.ErrReferenceBootstrapAuthority
	}
	association, err := a.OfficialAssociation(ctx, request.SpaceID)
	if err != nil {
		return err
	}
	if association.ID != request.Spec.ID || !association.Official {
		return series.ErrUnauthorized
	}
	return nil
}
