package integration4spaces

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/linkage/contract4linkage"
	"github.com/sneat-co/sneat-core-modules/linkage/dto4linkage"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

type linkReaderStub struct {
	link  contract4linkage.DirectedSpaceLink
	found bool
	err   error
}

func (s *linkReaderStub) HasDirectedSpaceLink(_ context.Context, link contract4linkage.DirectedSpaceLink) (bool, error) {
	s.link = link
	return s.found, s.err
}

var _ contract4linkage.DirectedSpaceLinkReader = (*linkReaderStub)(nil)

func TestOfficialAssociationAuthority_RequiresConfiguredExactLink(t *testing.T) {
	reader := &linkReaderStub{found: true}
	authority, err := NewOfficialAssociationAuthority(reader, []OfficialAssociationConfig{{
		ID: "chess-raiders-platform", SourceSpaceID: "chess-raiders-platform", TargetSpaceID: "crcc-space",
		Roles: dto4linkage.SpaceLinkRolePair{Source: "official-association", Target: "competition-series"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	association, err := authority.OfficialAssociation(context.Background(), "crcc-space")
	if err != nil || !association.Official || association.ID != "chess-raiders-platform" || reader.link.SourceSpaceID != coretypes.SpaceID("chess-raiders-platform") || reader.link.TargetSpaceID != "crcc-space" {
		t.Fatalf("association=%+v link=%+v err=%v", association, reader.link, err)
	}
	reader.found = false
	association, err = authority.OfficialAssociation(context.Background(), "crcc-space")
	if err != nil || association.Official {
		t.Fatalf("removed link association=%+v err=%v", association, err)
	}
	reader.err = errors.New("corrupt linkage")
	_, err = authority.OfficialAssociation(context.Background(), "crcc-space")
	if !errors.Is(err, reader.err) {
		t.Fatalf("reader failure err=%v", err)
	}
}

func TestOfficialAssociationAuthority_RejectsUnconfiguredBootstrap(t *testing.T) {
	authority, err := NewOfficialAssociationAuthority(&linkReaderStub{found: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = authority.EnsureTrustedOfficialAssociation(context.Background(), series.EnsureOfficialAssociationRequest{
		SpaceID: "crcc-space", Spec: series.OfficialAssociationSpec{ID: "unknown"},
		Provenance:           series.BootstrapProvenance{ActorID: "owner", Stage: series.BootstrapStageAssociation},
		AuthorityReservation: series.ReferenceBootstrapAuthorityReservation{ActorID: "owner", SpaceID: "crcc-space", Stage: series.BootstrapStageAssociation},
	})
	if !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("unconfigured association bootstrap err=%v", err)
	}
}
