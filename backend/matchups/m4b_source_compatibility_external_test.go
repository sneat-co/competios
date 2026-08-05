package matchups_test

import (
	"testing"
	"time"

	"github.com/sneat-co/matchups/backend/matchups"
)

// TestReleasedCompetitionPositionalLiteralCompiles protects the exported
// aggregate shape used before M4b. Managed enrolment is reconstructed from the
// existing immutable ProcessedCommands receipts, so this milestone must not add
// a field and break downstream positional composite literals.
func TestReleasedCompetitionPositionalLiteralCompiles(t *testing.T) {
	_ = matchups.Competition{
		matchups.CompetitionID("source-compatible-competition"),
		"Source compatible competition",
		matchups.SpaceID("owner-space"),
		matchups.SpaceID("league-space"),
		"chess-raiders",
		"v1",
		matchups.ParticipantKindTeam,
		matchups.VisibilityPublic,
		matchups.EnrollmentPolicyOpen,
		matchups.Format{},
		matchups.RosterPolicy{},
		matchups.PostLockWithdrawalPolicyForfeit,
		matchups.CompetitionStatusEnrolling,
		[]matchups.Entry(nil),
		[]matchups.Entry(nil),
		[]matchups.WithdrawalRecord(nil),
		[]matchups.Stage(nil),
		map[string]matchups.ProcessedCommand(nil),
		(*matchups.SeedingSnapshot)(nil),
		int64(0),
		time.Time{},
		time.Time{},
		time.Time{},
		time.Time{},
	}
}
