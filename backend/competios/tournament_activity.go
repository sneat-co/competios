package competios

import (
	"context"
	"sort"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const OrganiserScoredActivityKey = "organiser-scored"

// TournamentActivityDescriptor is the server-owned bridge from a usable
// organiser choice to immutable Competition game/ruleset authority. GameID and
// RulesetVersion stay internal; HTTP projections expose the safe descriptor
// key, label and supported structural choices only.
type TournamentActivityDescriptor struct {
	Key                 string
	Label               string
	Description         string
	GameID              string
	RulesetVersion      string
	SupportedEntryKinds []contract4competios.ParticipantKind
	SupportedFormats    []string
}

type TournamentActivityCatalog interface {
	ListTournamentActivities(context.Context) ([]TournamentActivityDescriptor, error)
	ResolveTournamentActivity(context.Context, string) (TournamentActivityDescriptor, error)
	ResolveTournamentRuleset(context.Context, string, string) (TournamentActivityDescriptor, error)
}

type StaticTournamentActivityCatalog struct {
	byKey     map[string]TournamentActivityDescriptor
	byRuleset map[string]TournamentActivityDescriptor
}

func NewStaticTournamentActivityCatalog(values []TournamentActivityDescriptor) (*StaticTournamentActivityCatalog, error) {
	if len(values) < 1 || len(values) > 64 {
		return nil, ErrInvalidEventRecord
	}
	result := &StaticTournamentActivityCatalog{byKey: make(map[string]TournamentActivityDescriptor, len(values)), byRuleset: make(map[string]TournamentActivityDescriptor, len(values))}
	for _, value := range values {
		if !validTournamentActivityDescriptor(value) || result.byKey[value.Key].Key != "" || result.byRuleset[activityRulesetKey(value.GameID, value.RulesetVersion)].Key != "" {
			return nil, ErrInvalidEventRecord
		}
		value.SupportedEntryKinds = append([]contract4competios.ParticipantKind(nil), value.SupportedEntryKinds...)
		value.SupportedFormats = append([]string(nil), value.SupportedFormats...)
		result.byKey[value.Key], result.byRuleset[activityRulesetKey(value.GameID, value.RulesetVersion)] = value, value
	}
	return result, nil
}

func DefaultTournamentActivityCatalog() *StaticTournamentActivityCatalog {
	result, _ := NewStaticTournamentActivityCatalog([]TournamentActivityDescriptor{{
		Key: OrganiserScoredActivityKey, Label: "Organiser-scored activity", Description: "The organiser records results for an in-person or otherwise externally played activity.",
		GameID: "competios-offline", RulesetVersion: "organiser-scored-v1",
		SupportedEntryKinds: []contract4competios.ParticipantKind{contract4competios.ParticipantIndividual, contract4competios.ParticipantPair, contract4competios.ParticipantTeam},
		SupportedFormats:    []string{"single-elimination", "round-robin"},
	}})
	return result
}

func (c *StaticTournamentActivityCatalog) ListTournamentActivities(_ context.Context) ([]TournamentActivityDescriptor, error) {
	if c == nil {
		return nil, ErrPortNotConfigured
	}
	result := make([]TournamentActivityDescriptor, 0, len(c.byKey))
	for _, value := range c.byKey {
		result = append(result, cloneTournamentActivityDescriptor(value))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result, nil
}

func (c *StaticTournamentActivityCatalog) ResolveTournamentActivity(_ context.Context, key string) (TournamentActivityDescriptor, error) {
	if c == nil {
		return TournamentActivityDescriptor{}, ErrPortNotConfigured
	}
	value, ok := c.byKey[key]
	if !ok {
		return TournamentActivityDescriptor{}, ErrInvalidEventRecord
	}
	return cloneTournamentActivityDescriptor(value), nil
}

func (c *StaticTournamentActivityCatalog) ResolveTournamentRuleset(_ context.Context, gameID, rulesetVersion string) (TournamentActivityDescriptor, error) {
	if c == nil {
		return TournamentActivityDescriptor{}, ErrPortNotConfigured
	}
	value, ok := c.byRuleset[activityRulesetKey(gameID, rulesetVersion)]
	if !ok {
		return TournamentActivityDescriptor{}, ErrInvalidEventRecord
	}
	return cloneTournamentActivityDescriptor(value), nil
}

func validTournamentActivityDescriptor(value TournamentActivityDescriptor) bool {
	if !profileSlugPattern.MatchString(value.Key) || !validTrimmedUTF8(value.Label, 1, 120) || !validTrimmedUTF8(value.Description, 1, 500) || value.GameID == "" || value.RulesetVersion == "" || len(value.SupportedEntryKinds) < 1 || len(value.SupportedFormats) < 1 {
		return false
	}
	entryKinds := make(map[contract4competios.ParticipantKind]bool, len(value.SupportedEntryKinds))
	for _, kind := range value.SupportedEntryKinds {
		if entryKinds[kind] || (kind != contract4competios.ParticipantIndividual && kind != contract4competios.ParticipantPair && kind != contract4competios.ParticipantTeam) {
			return false
		}
		entryKinds[kind] = true
	}
	formats := make(map[string]bool, len(value.SupportedFormats))
	for _, format := range value.SupportedFormats {
		if formats[format] || (format != "single-elimination" && format != "round-robin") {
			return false
		}
		formats[format] = true
	}
	return true
}

func (value TournamentActivityDescriptor) Supports(entryKind contract4competios.ParticipantKind, format string) bool {
	entrySupported, formatSupported := false, false
	for _, candidate := range value.SupportedEntryKinds {
		entrySupported = entrySupported || candidate == entryKind
	}
	for _, candidate := range value.SupportedFormats {
		formatSupported = formatSupported || candidate == format
	}
	return entrySupported && formatSupported
}

func cloneTournamentActivityDescriptor(value TournamentActivityDescriptor) TournamentActivityDescriptor {
	value.SupportedEntryKinds = append([]contract4competios.ParticipantKind(nil), value.SupportedEntryKinds...)
	value.SupportedFormats = append([]string(nil), value.SupportedFormats...)
	return value
}

func activityRulesetKey(gameID, rulesetVersion string) string {
	return gameID + "\x00" + rulesetVersion
}

// OrganiserScoredRulesetValidator is the real generic structural ruleset for
// the Competios-owned offline activity. Competition remains responsible for
// Entry, lineup and ordered-result invariants; this validator rejects use of
// the descriptor outside its exact game/version and participant bounds.
type OrganiserScoredRulesetValidator struct{}

func (OrganiserScoredRulesetValidator) ValidateCompetition(_ context.Context, ruleset RulesetRef) error {
	if ruleset.GameID != "competios-offline" || ruleset.RulesetVersion != "organiser-scored-v1" || (ruleset.ParticipantKind != ParticipantKindPerson && ruleset.ParticipantKind != ParticipantKindPair && ruleset.ParticipantKind != ParticipantKindTeam) {
		return ErrInvalidCompetition
	}
	if ruleset.ParticipantKind == ParticipantKindPair && (ruleset.RosterPolicy.MinTeamMembers != 2 || ruleset.RosterPolicy.MaxTeamMembers != 2) {
		return ErrInvalidCompetition
	}
	if ruleset.ParticipantKind == ParticipantKindTeam && (ruleset.RosterPolicy.MinTeamMembers < 1 || ruleset.RosterPolicy.MaxTeamMembers < ruleset.RosterPolicy.MinTeamMembers || ruleset.RosterPolicy.MaxTeamMembers > 256) {
		return ErrInvalidCompetition
	}
	return nil
}

func (v OrganiserScoredRulesetValidator) ValidateEntry(ctx context.Context, ruleset RulesetRef, _ Entry) error {
	return v.ValidateCompetition(ctx, ruleset)
}
func (v OrganiserScoredRulesetValidator) ValidateLineups(ctx context.Context, ruleset RulesetRef, _ Contest, _ []LineupSnapshot) error {
	return v.ValidateCompetition(ctx, ruleset)
}
func (v OrganiserScoredRulesetValidator) ValidateResult(ctx context.Context, ruleset RulesetRef, _ Contest, _ OrderedResult) error {
	return v.ValidateCompetition(ctx, ruleset)
}

type activityRulesetValidator struct {
	activity RulesetValidator
	fallback RulesetValidator
}

func NewTournamentActivityRulesetValidator(fallback RulesetValidator) (RulesetValidator, error) {
	if fallback == nil {
		return nil, ErrPortNotConfigured
	}
	return activityRulesetValidator{activity: OrganiserScoredRulesetValidator{}, fallback: fallback}, nil
}

func (v activityRulesetValidator) delegate(ruleset RulesetRef) RulesetValidator {
	if ruleset.GameID == "competios-offline" {
		return v.activity
	}
	return v.fallback
}
func (v activityRulesetValidator) ValidateCompetition(ctx context.Context, ruleset RulesetRef) error {
	return v.delegate(ruleset).ValidateCompetition(ctx, ruleset)
}
func (v activityRulesetValidator) ValidateEntry(ctx context.Context, ruleset RulesetRef, entry Entry) error {
	return v.delegate(ruleset).ValidateEntry(ctx, ruleset, entry)
}
func (v activityRulesetValidator) ValidateLineups(ctx context.Context, ruleset RulesetRef, contest Contest, lineups []LineupSnapshot) error {
	return v.delegate(ruleset).ValidateLineups(ctx, ruleset, contest, lineups)
}
func (v activityRulesetValidator) ValidateResult(ctx context.Context, ruleset RulesetRef, contest Contest, result OrderedResult) error {
	return v.delegate(ruleset).ValidateResult(ctx, ruleset, contest, result)
}
