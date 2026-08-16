package api4competiosapp

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/ext-competios/backend/contract4competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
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
	if fake.actor != "actor-user" || fake.module != coretypes.ExtID(contract4competios.ExtensionID) || !reflect.DeepEqual(fake.roles, []string{"owner", "admin"}) {
		t.Fatalf("trusted directory inputs = actor %q module %q roles %+v", fake.actor, fake.module, fake.roles)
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
