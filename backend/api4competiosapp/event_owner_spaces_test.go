package api4competiosapp

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

type managedEventSpaceDirectoryFake struct {
	values []contract4spaceus.ManagedSpace
	err    error
	actor  string
	module coretypes.ExtID
	roles  []string
}

func (f *managedEventSpaceDirectoryFake) ListActiveOrdinarySpacesForRoles(ctx facade.ContextWithUser, module coretypes.ExtID, roles []string) ([]contract4spaceus.ManagedSpace, error) {
	f.actor, f.module, f.roles = ctx.User().GetUserID(), module, append([]string(nil), roles...)
	return append([]contract4spaceus.ManagedSpace(nil), f.values...), f.err
}

// TestManagedEventOwnerSpaceDirectoryUsesServerOwnedAuthorityFilters was
// changed 2026-08-19 (founder ruling): the requested role filter narrowed
// from [owner, admin] to [member]. Venue content management (Events,
// Tournaments, Competitions) is a member privilege now; owner is reserved
// for membership changes and critical settings. See
// spec/decisions/0009-venue-content-management-requires-member-role.md.
func TestManagedEventOwnerSpaceDirectoryUsesServerOwnedAuthorityFilters(t *testing.T) {
	fake := &managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{
		{SpaceID: "space-b", Title: "Zulu", SpaceType: "family"},
		{SpaceID: "space-a", Title: "Alpha", SpaceType: "team"},
	}}
	directory, err := NewManagedEventOwnerSpaceDirectory(fake)
	if err != nil {
		t.Fatal(err)
	}
	values, err := directory.ListEventOwnerSpaces(t.Context(), api4competios.Principal{Subject: "actor-user"})
	if err != nil || len(values) != 2 || values[0].SpaceID != "space-a" || values[1].SpaceID != "space-b" {
		t.Fatalf("safe sorted projection = (%+v, %v)", values, err)
	}
	if fake.actor != "actor-user" || fake.module != coretypes.ExtID(contract4competios.ExtensionID) || !reflect.DeepEqual(fake.roles, []string{"member"}) {
		t.Fatalf("trusted directory inputs = actor %q module %q roles %+v", fake.actor, fake.module, fake.roles)
	}
}

// TestManagedEventOwnerSpaceDirectoryMemberOnlyCallerIsListed covers a caller
// who holds only the "member" role on a Competios-enabled Space (any venue
// employee, per the founder ruling): the directory still surfaces that Space,
// requesting exactly the "member" filter and nothing wider.
func TestManagedEventOwnerSpaceDirectoryMemberOnlyCallerIsListed(t *testing.T) {
	fake := &managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{
		{SpaceID: "venue-space", Title: "Venue", SpaceType: "business"},
	}}
	directory, err := NewManagedEventOwnerSpaceDirectory(fake)
	if err != nil {
		t.Fatal(err)
	}
	values, err := directory.ListEventOwnerSpaces(t.Context(), api4competios.Principal{Subject: "member-employee"})
	if err != nil || len(values) != 1 || values[0].SpaceID != "venue-space" {
		t.Fatalf("member-only listing = (%+v, %v)", values, err)
	}
	if !reflect.DeepEqual(fake.roles, []string{"member"}) {
		t.Fatalf("member-only role filter = %+v, want [member]", fake.roles)
	}
}

// TestManagedEventOwnerSpaceDirectoryNoMembershipYieldsNoSpaces covers a
// caller with no membership at all on the Space: the underlying spaceus
// directory reports no active Spaces for the requested role (as it would for
// any caller holding none of them), and the adapter must relay that as an
// empty, error-free list rather than surfacing anything — the property that
// keeps event creation failing closed for non-members.
func TestManagedEventOwnerSpaceDirectoryNoMembershipYieldsNoSpaces(t *testing.T) {
	fake := &managedEventSpaceDirectoryFake{}
	directory, err := NewManagedEventOwnerSpaceDirectory(fake)
	if err != nil {
		t.Fatal(err)
	}
	values, err := directory.ListEventOwnerSpaces(t.Context(), api4competios.Principal{Subject: "outsider"})
	if err != nil || len(values) != 0 {
		t.Fatalf("no-membership listing = (%+v, %v)", values, err)
	}
	if !reflect.DeepEqual(fake.roles, []string{"member"}) {
		t.Fatalf("no-membership role filter = %+v, want [member]", fake.roles)
	}
}

func TestManagedEventOwnerSpaceDirectoryFailsClosed(t *testing.T) {
	outage := errors.New("directory unavailable")
	directory, err := NewManagedEventOwnerSpaceDirectory(&managedEventSpaceDirectoryFake{err: outage})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := directory.ListEventOwnerSpaces(t.Context(), api4competios.Principal{Subject: "actor-user"}); !errors.Is(err, outage) {
		t.Fatalf("directory outage = %v, want original error", err)
	}
	if _, err := directory.ListEventOwnerSpaces(t.Context(), api4competios.Principal{}); !errors.Is(err, api4competios.ErrNotFound) {
		t.Fatalf("missing actor = %v, want not found", err)
	}
	invalid, err := NewManagedEventOwnerSpaceDirectory(&managedEventSpaceDirectoryFake{values: []contract4spaceus.ManagedSpace{{SpaceID: "space", SpaceType: "family"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.ListEventOwnerSpaces(t.Context(), api4competios.Principal{Subject: "actor-user"}); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("invalid provider projection = %v, want invalid", err)
	}
}
