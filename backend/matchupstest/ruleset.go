package matchupstest

import (
	"context"
	"errors"
	"fmt"

	"github.com/sneat-co/matchups/backend/matchups"
)

type RulesetValidatorFactory func() matchups.RulesetValidator

// CheckRulesetValidator exercises the baseline strict two-participant ruleset
// used by first-slice Chess Raiders adapters and test fakes.
func CheckRulesetValidator(factory RulesetValidatorFactory) []error {
	ctx := context.Background()
	ruleset := matchups.RulesetRef{
		GameID:          "chess-raiders",
		RulesetVersion:  "v1",
		ParticipantKind: matchups.ParticipantKindIndividual,
	}
	contest := matchups.Contest{
		ID: "contest-1",
		Slots: []matchups.Slot{
			{EntryID: "white"},
			{EntryID: "black"},
		},
	}
	lineups := []matchups.LineupSnapshot{
		{EntryID: "white", Members: []matchups.RosterMember{{UserID: "w1"}}},
		{EntryID: "black", Members: []matchups.RosterMember{{UserID: "b1"}}},
	}
	result := matchups.OrderedResult{
		ID:             "result-1",
		ContestID:      contest.ID,
		RulesetVersion: ruleset.RulesetVersion,
		Placements: []matchups.Placement{
			{EntryID: "white", Rank: 1, Status: matchups.PlacementStatusFinished},
			{EntryID: "black", Rank: 2, Status: matchups.PlacementStatusFinished},
		},
	}
	validator := factory()
	var violations []error
	if err := validator.ValidateCompetition(ctx, ruleset); err != nil {
		violations = append(violations, fmt.Errorf("valid competition ruleset: %w", err))
	}
	if err := validator.ValidateEntry(ctx, ruleset, matchups.Entry{
		ID:            "white",
		ParticipantID: "w1",
		Kind:          matchups.ParticipantKindIndividual,
	}); err != nil {
		violations = append(violations, fmt.Errorf("valid entry: %w", err))
	}
	if err := validator.ValidateLineups(ctx, ruleset, contest, lineups); err != nil {
		violations = append(violations, fmt.Errorf("valid lineups: %w", err))
	}
	if err := validator.ValidateResult(ctx, ruleset, contest, result); err != nil {
		violations = append(violations, fmt.Errorf("valid ordered result: %w", err))
	}

	outOfOrder := result
	outOfOrder.Placements = append([]matchups.Placement(nil), result.Placements...)
	outOfOrder.Placements[0], outOfOrder.Placements[1] =
		outOfOrder.Placements[1], outOfOrder.Placements[0]
	if err := factory().ValidateResult(ctx, ruleset, contest, outOfOrder); err == nil {
		violations = append(violations, errors.New("out-of-order result accepted"))
	}
	unknown := result
	unknown.Placements = append([]matchups.Placement(nil), result.Placements...)
	unknown.Placements[0].EntryID = "unknown"
	if err := factory().ValidateResult(ctx, ruleset, contest, unknown); err == nil {
		violations = append(violations, errors.New("unknown result participant accepted"))
	}
	duplicateRanks := result
	duplicateRanks.Placements = append([]matchups.Placement(nil), result.Placements...)
	duplicateRanks.Placements[1].Rank = duplicateRanks.Placements[0].Rank
	if err := factory().ValidateResult(ctx, ruleset, contest, duplicateRanks); err == nil {
		violations = append(violations, errors.New("forbidden duplicate ranks accepted"))
	}
	foreignLineup := append([]matchups.LineupSnapshot(nil), lineups...)
	foreignLineup[0].Members = []matchups.RosterMember{{UserID: ""}}
	if err := factory().ValidateLineups(ctx, ruleset, contest, foreignLineup); err == nil {
		violations = append(violations, errors.New("invalid lineup member accepted"))
	}
	return violations
}
