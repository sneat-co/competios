package integration4spaces

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

// TournamentSeriesAuthorityConfig maps Core's canonical current roles to the
// small set of Competios Series operations. Core remains responsible for
// active ordinary-Space, module, membership, and role facts; this adapter owns
// only product policy and never reads Core persistence directly.
type TournamentSeriesAuthorityConfig struct {
	Access          contract4spaceus.AccessAuthority
	ModuleID        string
	PublicSpaces    []series.SpaceID
	CapabilityRoles map[series.Capability][]string
}

// TournamentSeriesAuthority implements both Series Space and role ports from
// one immutable configuration. Publicness is explicit per Series Space: it is
// never inferred from an ID, title, slug, association, or rank.
type TournamentSeriesAuthority struct {
	access          contract4spaceus.AccessAuthority
	moduleID        string
	publicSpaces    map[series.SpaceID]struct{}
	capabilityRoles map[series.Capability][]string
}

var _ series.SpacePort = (*TournamentSeriesAuthority)(nil)
var _ series.AuthorityPort = (*TournamentSeriesAuthority)(nil)

func NewTournamentSeriesAuthority(config TournamentSeriesAuthorityConfig) (*TournamentSeriesAuthority, error) {
	if config.Access == nil || !validModuleID(config.ModuleID) {
		return nil, errors.New("integration4spaces: Core access authority and module ID are required")
	}
	result := &TournamentSeriesAuthority{
		access:          config.Access,
		moduleID:        config.ModuleID,
		publicSpaces:    make(map[series.SpaceID]struct{}, len(config.PublicSpaces)),
		capabilityRoles: make(map[series.Capability][]string, len(seriesCapabilities)),
	}
	for _, spaceID := range config.PublicSpaces {
		if spaceID == "" {
			return nil, errors.New("integration4spaces: public Series Space ID is required")
		}
		if _, exists := result.publicSpaces[spaceID]; exists {
			return nil, errors.New("integration4spaces: duplicate public Series Space")
		}
		result.publicSpaces[spaceID] = struct{}{}
	}
	for _, capability := range seriesCapabilities {
		roles := canonicalRoles(config.CapabilityRoles[capability])
		if len(roles) == 0 {
			return nil, errors.New("integration4spaces: every Series capability needs current standard Space roles")
		}
		result.capabilityRoles[capability] = roles
	}
	return result, nil
}

func (a *TournamentSeriesAuthority) VerifyTournamentSeriesSpace(ctx context.Context, spaceID series.SpaceID) error {
	if a == nil || a.access == nil || spaceID == "" {
		return series.ErrUnauthorized
	}
	return a.access.VerifyActiveOrdinarySpace(ctx, coretypes.SpaceID(spaceID), a.moduleID)
}

func (a *TournamentSeriesAuthority) IsPublicSpace(ctx context.Context, spaceID series.SpaceID) (bool, error) {
	if err := a.VerifyTournamentSeriesSpace(ctx, spaceID); err != nil {
		return false, err
	}
	_, public := a.publicSpaces[spaceID]
	return public, nil
}

func (a *TournamentSeriesAuthority) Authorize(ctx context.Context, spaceID series.SpaceID, actorID string, capability series.Capability) error {
	if a == nil || a.access == nil || spaceID == "" || strings.TrimSpace(actorID) == "" {
		return series.ErrUnauthorized
	}
	if err := a.access.VerifyActiveOrdinarySpace(ctx, coretypes.SpaceID(spaceID), a.moduleID); err != nil {
		return err
	}
	roles, exists := a.capabilityRoles[capability]
	if !exists {
		return series.ErrUnauthorized
	}
	return a.access.AuthorizeCurrentRoles(ctx, coretypes.SpaceID(spaceID), actorID, append([]string(nil), roles...))
}

var seriesCapabilities = []series.Capability{
	series.CapabilityManageSeries,
	series.CapabilityReview,
	series.CapabilityModerate,
	series.CapabilityIngestMetrics,
	series.CapabilityRedactPrivate,
}

func validModuleID(value string) bool {
	if len(value) == 0 || len(value) > 64 || strings.TrimSpace(value) != value {
		return false
	}
	for _, runeValue := range value {
		if (runeValue >= 'a' && runeValue <= 'z') || (runeValue >= '0' && runeValue <= '9') || runeValue == '.' || runeValue == '_' || runeValue == '-' {
			continue
		}
		return false
	}
	return true
}

func canonicalRoles(values []string) []string {
	roles := append([]string(nil), values...)
	for _, role := range roles {
		if !isCoreManagementRole(role) {
			return nil
		}
	}
	sort.Strings(roles)
	roles = slicesCompact(roles)
	return roles
}

func isCoreManagementRole(role string) bool {
	switch role {
	case "owner", "admin", "contributor":
		return true
	default:
		return false
	}
}

func slicesCompact(values []string) []string {
	if len(values) < 2 {
		return values
	}
	index := 1
	for _, value := range values[1:] {
		if value != values[index-1] {
			values[index] = value
			index++
		}
	}
	return values[:index]
}
