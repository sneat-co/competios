package api4competiosapp

import (
	"context"
	"sort"
	"strings"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/const4contactus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

type EventOwnerSpace struct {
	SpaceID   string
	Title     string
	SpaceType string
}

type EventOwnerSpaceDirectory interface {
	ListEventOwnerSpaces(context.Context, api4competios.Principal) ([]EventOwnerSpace, error)
}

// ManagedEventOwnerSpaceDirectory is the Competios-owned adapter around the
// Core current-state directory. Module and role filters are constants here;
// neither is accepted from an HTTP request.
type ManagedEventOwnerSpaceDirectory struct {
	directory contract4spaceus.ManagedSpaceDirectory
}

func NewManagedEventOwnerSpaceDirectory(directory contract4spaceus.ManagedSpaceDirectory) (*ManagedEventOwnerSpaceDirectory, error) {
	if directory == nil {
		return nil, api4competios.ErrInvalid
	}
	return &ManagedEventOwnerSpaceDirectory{directory: directory}, nil
}

func (d *ManagedEventOwnerSpaceDirectory) ListEventOwnerSpaces(ctx context.Context, principal api4competios.Principal) ([]EventOwnerSpace, error) {
	if d == nil || d.directory == nil || strings.TrimSpace(principal.Subject) == "" {
		return nil, api4competios.ErrNotFound
	}
	userContext := facade.NewContextWithUserID(ctx, principal.Subject)
	// Content management (creating/editing Events, Tournaments, Competitions)
	// is a "member" privilege, not an "owner" one: any venue employee is a
	// Space member and may manage venue content. "owner" is reserved for
	// membership changes and critical settings. See
	// spec/decisions/0009-venue-content-management-requires-member-role.md.
	// A Space creator also holds "member" (alongside creator/owner/contributor,
	// per facade4spaceus.CreateSpace), so this filter is a strict widening: no
	// caller who could create Events before loses that ability.
	values, err := d.directory.ListActiveOrdinarySpacesForRoles(userContext, coretypes.ExtID(contract4competios.ExtensionID), []string{string(const4contactus.SpaceMemberRoleMember)})
	if err != nil {
		return nil, err
	}
	result := make([]EventOwnerSpace, len(values))
	for index, value := range values {
		if value.SpaceID == "" || strings.TrimSpace(value.Title) == "" || value.SpaceType == "" {
			return nil, api4competios.ErrInvalid
		}
		result[index] = EventOwnerSpace{SpaceID: string(value.SpaceID), Title: value.Title, SpaceType: string(value.SpaceType)}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Title == result[j].Title {
			return result[i].SpaceID < result[j].SpaceID
		}
		return result[i].Title < result[j].Title
	})
	return result, nil
}

var _ EventOwnerSpaceDirectory = (*ManagedEventOwnerSpaceDirectory)(nil)
