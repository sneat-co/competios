package competiostest

import (
	"context"
	"errors"
	"fmt"

	"github.com/sneat-co/competios/backend/competios"
)

type RulesetValidatorFactory func() competios.RulesetValidator

// CheckRulesetValidator exercises the baseline strict two-participant ruleset
// used by first-slice Chess Raiders adapters and test fakes.
func CheckRulesetValidator(factory RulesetValidatorFactory) []error {
	return runChecks(factory, checkRulesetValidator)
}

func checkRulesetValidator(validator competios.RulesetValidator) []error {
	ctx := context.Background()
	ruleset := competios.RulesetRef{
		GameID:          "chess-raiders",
		RulesetVersion:  "v1",
		ParticipantKind: competios.ParticipantKindPerson,
	}
	contest := competios.Contest{
		ID: "contest-1",
		Slots: []competios.Slot{
			{EntryID: "white"},
			{EntryID: "black"},
		},
	}
	lineups := []competios.LineupSnapshot{
		{EntryID: "white", Members: []competios.RosterMember{{UserID: "w1"}}},
		{EntryID: "black", Members: []competios.RosterMember{{UserID: "b1"}}},
	}
	result := competios.OrderedResult{
		ID:             "result-1",
		ContestID:      contest.ID,
		RulesetVersion: ruleset.RulesetVersion,
		Placements: []competios.Placement{
			{EntryID: "white", Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: "black", Rank: 2, Status: competios.PlacementStatusFinished},
		},
	}
	var violations []error
	if err := validator.ValidateCompetition(ctx, ruleset); err != nil {
		violations = append(violations, fmt.Errorf("valid competition ruleset: %w", err))
	}
	if err := validator.ValidateEntry(ctx, ruleset, competios.Entry{
		ID:            "white",
		ParticipantID: "w1",
		Kind:          competios.ParticipantKindPerson,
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
	outOfOrder.Placements = append([]competios.Placement(nil), result.Placements...)
	outOfOrder.Placements[0], outOfOrder.Placements[1] =
		outOfOrder.Placements[1], outOfOrder.Placements[0]
	if err := validator.ValidateResult(ctx, ruleset, contest, outOfOrder); err == nil {
		violations = append(violations, errors.New("out-of-order result accepted"))
	}
	unknown := result
	unknown.Placements = append([]competios.Placement(nil), result.Placements...)
	unknown.Placements[0].EntryID = "unknown"
	if err := validator.ValidateResult(ctx, ruleset, contest, unknown); err == nil {
		violations = append(violations, errors.New("unknown result participant accepted"))
	}
	duplicateRanks := result
	duplicateRanks.Placements = append([]competios.Placement(nil), result.Placements...)
	duplicateRanks.Placements[1].Rank = duplicateRanks.Placements[0].Rank
	if err := validator.ValidateResult(ctx, ruleset, contest, duplicateRanks); err == nil {
		violations = append(violations, errors.New("forbidden duplicate ranks accepted"))
	}
	foreignLineup := append([]competios.LineupSnapshot(nil), lineups...)
	foreignLineup[0].Members = []competios.RosterMember{{UserID: ""}}
	if err := validator.ValidateLineups(ctx, ruleset, contest, foreignLineup); err == nil {
		violations = append(violations, errors.New("invalid lineup member accepted"))
	}
	return violations
}
