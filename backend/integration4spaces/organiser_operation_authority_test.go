package integration4spaces

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
)

type seriesAuthorityStub struct {
	spaceID    series.SpaceID
	actorID    string
	capability series.Capability
	err        error
}

func (s *seriesAuthorityStub) Authorize(_ context.Context, spaceID series.SpaceID, actorID string, capability series.Capability) error {
	s.spaceID, s.actorID, s.capability = spaceID, actorID, capability
	return s.err
}

func TestOrganiserOperationAuthority_UsesCurrentManageSeriesCapability(t *testing.T) {
	seriesAuthority := new(seriesAuthorityStub)
	authority, err := NewOrganiserOperationAuthority(seriesAuthority)
	if err != nil {
		t.Fatal(err)
	}
	if err = authority.AuthorizeOrganiserOperation(context.Background(), "series-space", "organiser"); err != nil ||
		seriesAuthority.spaceID != "series-space" || seriesAuthority.actorID != "organiser" || seriesAuthority.capability != series.CapabilityManageSeries {
		t.Fatalf("authorisation err=%v call=(%q,%q,%q)", err, seriesAuthority.spaceID, seriesAuthority.actorID, seriesAuthority.capability)
	}
	denied := errors.New("role revoked")
	seriesAuthority.err = denied
	if err = authority.AuthorizeOrganiserOperation(context.Background(), "series-space", "organiser"); !errors.Is(err, denied) {
		t.Fatalf("revoked authority = %v", err)
	}
}

func TestOrganiserOperationAuthority_FailsClosed(t *testing.T) {
	if _, err := NewOrganiserOperationAuthority(nil); err == nil {
		t.Fatal("nil Series authority accepted")
	}
	authority, _ := NewOrganiserOperationAuthority(new(seriesAuthorityStub))
	if err := authority.AuthorizeOrganiserOperation(context.Background(), "", "organiser"); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("empty space = %v", err)
	}
	if err := authority.AuthorizeOrganiserOperation(context.Background(), "series-space", ""); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("empty actor = %v", err)
	}
}
