package integration4spaces

import (
	"context"
	"errors"
	"strings"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

// CompetitionAuthorityConfig maps Core's canonical current roles to
// Competios' enrolment and adjudication decisions. Core remains responsible
// for active ordinary-Space, module, membership, and role facts; this
// adapter owns only which standard roles may enrol an entry or adjudicate a
// contest -- both currently minimal, fail-closed-construction-only policies
// (see this package's godoc references to the Season 1 founder ruling):
// CRCC enters the roster through QualificationService.LockQualifiedEventRoster,
// not through either of these ports.
type CompetitionAuthorityConfig struct {
	Access            contract4spaceus.AccessAuthority
	ModuleID          string
	EnrollmentRoles   []string
	AdjudicationRoles []string
}

// CompetitionAuthority implements both competios.EnrollmentAuthorizer and
// competios.AdjudicationAuthorizer from one immutable configuration. It
// mirrors TournamentSeriesAuthority.Authorize exactly: verify the current
// active ordinary Space, then require one of the configured current Core
// roles for the acting user.
type CompetitionAuthority struct {
	access            contract4spaceus.AccessAuthority
	moduleID          string
	enrollmentRoles   []string
	adjudicationRoles []string
}

var _ competios.EnrollmentAuthorizer = (*CompetitionAuthority)(nil)
var _ competios.AdjudicationAuthorizer = (*CompetitionAuthority)(nil)

func NewCompetitionAuthority(config CompetitionAuthorityConfig) (*CompetitionAuthority, error) {
	enrollmentRoles := canonicalRoles(config.EnrollmentRoles)
	adjudicationRoles := canonicalRoles(config.AdjudicationRoles)
	if config.Access == nil || !validModuleID(config.ModuleID) || len(enrollmentRoles) == 0 || len(adjudicationRoles) == 0 {
		return nil, errors.New("integration4spaces: Core access authority, module ID, and standard enrolment/adjudication roles are required")
	}
	return &CompetitionAuthority{
		access: config.Access, moduleID: config.ModuleID,
		enrollmentRoles: enrollmentRoles, adjudicationRoles: adjudicationRoles,
	}, nil
}

// AuthorizeEnrollment requires the entry's accepting actor to currently hold
// one of the configured enrolment roles in the competition's owner Space.
func (a *CompetitionAuthority) AuthorizeEnrollment(ctx context.Context, competition competios.Competition, entry competios.Entry) error {
	return a.authorize(ctx, series.SpaceID(competition.OwnerSpaceID), entry.Acceptance.ActorUserID, a.enrollmentRoles)
}

// AuthorizeAdjudication requires the adjudicating actor to currently hold one
// of the configured adjudication roles in the competition's owner Space.
func (a *CompetitionAuthority) AuthorizeAdjudication(ctx context.Context, competition competios.Competition, _ competios.Contest, input competios.AdjudicationInput) error {
	return a.authorize(ctx, series.SpaceID(competition.OwnerSpaceID), input.ActorUserID, a.adjudicationRoles)
}

func (a *CompetitionAuthority) authorize(ctx context.Context, spaceID series.SpaceID, actorID string, roles []string) error {
	if a == nil || a.access == nil || spaceID == "" || strings.TrimSpace(actorID) == "" {
		return series.ErrUnauthorized
	}
	if err := a.access.VerifyActiveOrdinarySpace(ctx, coretypes.SpaceID(spaceID), a.moduleID); err != nil {
		return err
	}
	return a.access.AuthorizeCurrentRoles(ctx, coretypes.SpaceID(spaceID), actorID, append([]string(nil), roles...))
}
