package competios_test

import (
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// TestReleasedCompetitionPositionalLiteralCompiles protects the exported
// aggregate shape. The execution-policy union was added between
// PostLockWithdrawalPolicy and Status in the automated-execution-policy
// milestone; update the literal here whenever a new top-level field is
// appended so downstream positional callers remain source-compatible.
func TestReleasedCompetitionPositionalLiteralCompiles(t *testing.T) {
	t.Parallel()
	// Fixed-knockout callers may use positional literals for the released
	// descriptor and slot shapes. Bye evidence is exposed through an additive
	// API, so this guard proves their source layouts remain intact.
	_ = competios.Format{competios.FormatKindFixedKnockout, 1, false}
	_ = competios.Slot{competios.EntryID("source-compatible-entry"), nil}
	// SeedingSnapshot was released before bye-capable knockout. Bye evidence
	// must remain an additive API so positional callers retain this exact layout.
	_ = competios.SeedingSnapshot{
		competios.SeedPolicyAdmin,
		0,
		nil,
		"",
		nil,
		"organiser",
		time.Time{},
	}
	_ = competios.Competition{
		competios.CompetitionID("source-compatible-competition"),
		"Source compatible competition",
		competios.SpaceID("owner-space"),
		competios.SpaceID("league-space"),
		"chess-raiders",
		"v1",
		competios.ParticipantKindTeam,
		competios.VisibilityPublic,
		competios.EnrollmentPolicyOpen,
		competios.Format{},
		competios.RosterPolicy{},
		competios.PostLockWithdrawalPolicyForfeit,
		// ExecutionPolicy was added by the automated-execution-policy milestone.
		competios.ExecutionPolicy{},
		competios.CompetitionStatusEnrolling,
		[]competios.Entry(nil),
		[]competios.Entry(nil),
		[]competios.WithdrawalRecord(nil),
		[]competios.Stage(nil),
		map[string]competios.ProcessedCommand(nil),
		(*competios.SeedingSnapshot)(nil),
		int64(0),
		time.Time{},
		time.Time{},
		time.Time{},
		time.Time{},
	}
}
