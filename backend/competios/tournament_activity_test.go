package competios

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

func TestTournamentActivityCatalogResolvesOnlyServerOwnedRulesets(t *testing.T) {
	t.Parallel()
	catalogue := DefaultTournamentActivityCatalog()
	values, err := catalogue.ListTournamentActivities(t.Context())
	if err != nil || len(values) != 1 || values[0].Key != OrganiserScoredActivityKey || values[0].GameID != "competios-offline" || values[0].RulesetVersion != "organiser-scored-v1" || !values[0].Supports(contract4competios.ParticipantTeam, "round-robin") {
		t.Fatalf("activity catalogue = (%+v, %v)", values, err)
	}
	resolved, err := catalogue.ResolveTournamentRuleset(t.Context(), "competios-offline", "organiser-scored-v1")
	if err != nil || resolved.Key != OrganiserScoredActivityKey {
		t.Fatalf("ruleset reverse lookup = (%+v, %v)", resolved, err)
	}
	if _, err = catalogue.ResolveTournamentActivity(t.Context(), "browser-invented"); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("invented activity error = %v, want ErrInvalidEventRecord", err)
	}
	if _, err = catalogue.ResolveTournamentRuleset(t.Context(), "competios-offline", "browser-v2"); !errors.Is(err, ErrInvalidEventRecord) {
		t.Fatalf("invented ruleset error = %v, want ErrInvalidEventRecord", err)
	}
}

func TestOrganiserScoredRulesetIsStructuralAndExact(t *testing.T) {
	t.Parallel()
	validator := OrganiserScoredRulesetValidator{}
	for _, ruleset := range []RulesetRef{
		{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindPerson},
		{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindPair, RosterPolicy: RosterPolicy{MinTeamMembers: 2, MaxTeamMembers: 2}},
		{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindTeam, RosterPolicy: RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 16}},
	} {
		if err := validator.ValidateCompetition(t.Context(), ruleset); err != nil {
			t.Fatalf("valid organiser-scored ruleset %+v: %v", ruleset, err)
		}
	}
	for _, ruleset := range []RulesetRef{
		{GameID: "competios-offline", RulesetVersion: "browser-v2", ParticipantKind: ParticipantKindPerson},
		{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindProviderEntity},
		{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindPair, RosterPolicy: RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}},
	} {
		if err := validator.ValidateCompetition(t.Context(), ruleset); !errors.Is(err, ErrInvalidCompetition) {
			t.Fatalf("invalid organiser-scored ruleset %+v error = %v", ruleset, err)
		}
	}
}

type activityFallbackValidator struct{ calls int }

func (v *activityFallbackValidator) validate(RulesetRef) error { v.calls++; return nil }
func (v *activityFallbackValidator) ValidateCompetition(_ context.Context, ruleset RulesetRef) error {
	return v.validate(ruleset)
}
func (v *activityFallbackValidator) ValidateEntry(_ context.Context, ruleset RulesetRef, _ Entry) error {
	return v.validate(ruleset)
}
func (v *activityFallbackValidator) ValidateLineups(_ context.Context, ruleset RulesetRef, _ Contest, _ []LineupSnapshot) error {
	return v.validate(ruleset)
}
func (v *activityFallbackValidator) ValidateResult(_ context.Context, ruleset RulesetRef, _ Contest, _ OrderedResult) error {
	return v.validate(ruleset)
}

func TestTournamentActivityRulesetCompositionKeepsHostGames(t *testing.T) {
	t.Parallel()
	fallback := new(activityFallbackValidator)
	validator, err := NewTournamentActivityRulesetValidator(fallback)
	if err != nil {
		t.Fatal(err)
	}
	if err = validator.ValidateCompetition(t.Context(), RulesetRef{GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: ParticipantKindPerson}); err != nil || fallback.calls != 1 {
		t.Fatalf("host fallback = (%d, %v)", fallback.calls, err)
	}
	if err = validator.ValidateCompetition(t.Context(), RulesetRef{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindPerson}); err != nil || fallback.calls != 1 {
		t.Fatalf("Competios activity dispatch = (%d, %v)", fallback.calls, err)
	}
}
