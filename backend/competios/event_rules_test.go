package competios

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// checkRefusedChanges proves that validate accepts the fixture and refuses it
// after each change.
func checkRefusedChanges[T any](t *testing.T, fixture func() *T, validate func(*T) error, want error, changes map[string]func(*T)) {
	t.Helper()
	if err := validate(fixture()); err != nil {
		t.Fatalf("the unchanged fixture is refused: %v", err)
	}
	for name, change := range changes {
		value := fixture()
		change(value)
		if err := validate(value); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
}

// unencodable has no JSON form, unlike every other time.
var unencodable = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

func TestEventRecordsAreRefused(t *testing.T) {
	t.Parallel()
	checkRefusedChanges(t, validDraftEvent, ValidateEvent, ErrInvalidEventRecord, map[string]func(*Event){
		"no name":                 func(event *Event) { event.Name = "" },
		"no ID":                   func(event *Event) { event.ID = "" },
		"tournament without ID":   func(event *Event) { event.TournamentIDs = []TournamentID{""} },
		"tournament with a space": func(event *Event) { event.TournamentIDs = []TournamentID{"trn a"} },
	})
	checkRefusedChanges(t, func() *Tournament { return validDraftTournament(validDraftEvent()) }, ValidateTournament, ErrInvalidEventRecord, map[string]func(*Tournament){
		"no name":        func(tournament *Tournament) { tournament.Name = "" },
		"public draft":   func(tournament *Tournament) { tournament.Visibility = VisibilityPublic },
		"earlier update": func(tournament *Tournament) { tournament.UpdatedAt = tournament.CreatedAt.Add(-time.Second) },
	})
	if event, err := CloneEvent(&Event{}); event != nil || !errors.Is(err, ErrInvalidEventRecord) {
		t.Errorf("clone of an invalid Event = %+v, %v", event, err)
	}
	if tournament, err := CloneTournament(&Tournament{}); tournament != nil || !errors.Is(err, ErrInvalidEventRecord) {
		t.Errorf("clone of an invalid Tournament = %+v, %v", tournament, err)
	}
	event := validDraftEvent()
	event.UpdatedAt = unencodable
	if clone, err := CloneEvent(event); clone != nil || err == nil {
		t.Errorf("clone of an Event without a stored form = %+v, %v", clone, err)
	}
	if EventsEqual(event, event) {
		t.Error("records without a stored form are never equal")
	}
}

func TestParticipationOffersAreRefused(t *testing.T) {
	t.Parallel()
	price, mode, err := NewParticipationOffer("offer", 1, ParticipationOfferInput{Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateParticipationOffer(ParticipationPrice{}, mode); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Errorf("no price: %v", err)
	}
	if err := ValidateParticipationOffer(price, "other"); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Errorf("unknown fulfilment: %v", err)
	}
	if _, _, err := NewParticipationOffer("offer", 1, ParticipationOfferInput{Currency: "EURO"}); !errors.Is(err, ErrInvalidParticipationOffer) {
		t.Errorf("currency of four letters: %v", err)
	}
}

func TestEventPathsOfASeries(t *testing.T) {
	t.Parallel()
	event := validDraftEvent()
	if event.SupersededOneOffPath() != "" {
		t.Error("a one-off Event has replaced its own path")
	}
	event.SeriesSpaceID, event.SeriesSlug, event.EditionPathSegments = "series", "open", []string{"spring"}
	if path, old := event.CanonicalPath(), event.SupersededOneOffPath(); path != "/events/open/spring" || old != "/events/spring-open" {
		t.Errorf("paths = %q and %q, want the edition path and the former one", path, old)
	}
	event.SeriesSlug = ""
	if path := event.CanonicalPath(); path != "" {
		t.Errorf("path in a Series without a slug = %q", path)
	}
	var none *Event
	if none.CanonicalPath() != "" || none.SupersededOneOffPath() != "" || none.HasTournament("trn-open-singles") {
		t.Error("no Event has a path or a Tournament")
	}
	if !event.HasTournament("trn-open-singles") || event.HasTournament("other") {
		t.Error("an Event has its own Tournaments only")
	}
}

func TestEventGrammar(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"/": false, "/events/spring": true, "events/spring": false, "/events/spring?x": false, "/events/a\\b": false, "/events/ü": true,
		"/" + strings.Repeat("a", 512): false, "/events/spring ": false,
	} {
		if got := validPublicRouteLookupPath(path); got != want {
			t.Errorf("lookup of %q = %t, want %t", path, got, want)
		}
	}
	if validCanonicalTournamentPath("") || validPayloadHash("00") || validStableToken("a/b", 8) {
		t.Error("an invalid path, hash or token is accepted")
	}
	checkRefusedChanges(t, func() *EventClassification {
		return &EventClassification{Kind: EventClassificationSport, Sport: &SportSelection{Descriptor: SportDescriptor{Key: "chess", LabelKey: "sports.chess"}}}
	}, func(value *EventClassification) error { return validateEventClassification(*value) }, ErrInvalidEventClassification, map[string]func(*EventClassification){
		"no sport":     func(value *EventClassification) { value.Sport = nil },
		"unknown kind": func(value *EventClassification) { value.Kind = "both" },
	})
}

func TestSportCatalogueIsRefused(t *testing.T) {
	t.Parallel()
	for name, values := range map[string][]SportDescriptor{
		"empty":         nil,
		"same sport":    {{Key: "chess", LabelKey: "chess"}, {Key: "chess", LabelKey: "chess"}},
		"free chess":    {{Key: "chess", LabelKey: "chess", AllowsOther: true}},
		"unnamed":       {{Key: "chess"}},
		"without other": {{Key: "chess", LabelKey: "chess"}},
	} {
		if lookup, err := NewStaticSportDescriptorLookup(values); lookup != nil || !errors.Is(err, ErrInvalidEventClassification) {
			t.Errorf("%s catalogue = %v, %v, want ErrInvalidEventClassification", name, lookup, err)
		}
	}
	var none *StaticSportDescriptorLookup
	if values, err := none.ListSportDescriptors(context.Background()); values != nil || !errors.Is(err, ErrPortNotConfigured) {
		t.Errorf("list without a catalogue = %v, %v", values, err)
	}
	if value, err := none.ResolveSportDescriptor(context.Background(), "chess"); value != (SportDescriptor{}) || !errors.Is(err, ErrPortNotConfigured) {
		t.Errorf("sport without a catalogue = %v, %v", value, err)
	}
}

func TestActivityCatalogue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	activity := func(key string) TournamentActivityDescriptor {
		return TournamentActivityDescriptor{Key: key, Label: key, Description: key, GameID: key, RulesetVersion: "v1",
			SupportedEntryKinds: []contract4competios.ParticipantKind{contract4competios.ParticipantTeam}, SupportedFormats: []string{"round-robin"}}
	}
	catalogue, err := NewStaticTournamentActivityCatalog([]TournamentActivityDescriptor{activity("relay"), activity("chess")})
	if err != nil {
		t.Fatal(err)
	}
	values, err := catalogue.ListTournamentActivities(ctx)
	if err != nil || len(values) != 2 || values[0].Key != "chess" || values[1].Key != "relay" {
		t.Errorf("activities = %+v, %v, want chess and relay", values, err)
	}
	changed := func(change func(*TournamentActivityDescriptor)) []TournamentActivityDescriptor {
		value := activity("chess")
		change(&value)
		return []TournamentActivityDescriptor{value}
	}
	for name, values := range map[string][]TournamentActivityDescriptor{
		"empty":            nil,
		"same activity":    {activity("chess"), activity("chess")},
		"without a label":  changed(func(value *TournamentActivityDescriptor) { value.Label = "" }),
		"for nobody known": changed(func(value *TournamentActivityDescriptor) { value.SupportedEntryKinds[0] = "robot" }),
		"in no known form": changed(func(value *TournamentActivityDescriptor) { value.SupportedFormats[0] = "swiss" }),
	} {
		if catalogue, err := NewStaticTournamentActivityCatalog(values); catalogue != nil || !errors.Is(err, ErrInvalidEventRecord) {
			t.Errorf("catalogue %s = %v, %v, want ErrInvalidEventRecord", name, catalogue, err)
		}
	}
	var none *StaticTournamentActivityCatalog
	_, listErr := none.ListTournamentActivities(ctx)
	_, keyErr := none.ResolveTournamentActivity(ctx, "chess")
	_, rulesetErr := none.ResolveTournamentRuleset(ctx, "chess", "v1")
	if !errors.Is(listErr, ErrPortNotConfigured) || !errors.Is(keyErr, ErrPortNotConfigured) || !errors.Is(rulesetErr, ErrPortNotConfigured) {
		t.Errorf("without a catalogue: %v, %v, %v", listErr, keyErr, rulesetErr)
	}
}

func TestActivityRulesetsAreDelegated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if validator, err := NewTournamentActivityRulesetValidator(nil); validator != nil || !errors.Is(err, ErrPortNotConfigured) {
		t.Errorf("validator without a fallback = %v, %v", validator, err)
	}
	fallback := new(activityFallbackValidator)
	validator, err := NewTournamentActivityRulesetValidator(fallback)
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]func(RulesetRef) error{
		"Competition": func(ruleset RulesetRef) error { return validator.ValidateCompetition(ctx, ruleset) },
		"entry":       func(ruleset RulesetRef) error { return validator.ValidateEntry(ctx, ruleset, Entry{}) },
		"lineups":     func(ruleset RulesetRef) error { return validator.ValidateLineups(ctx, ruleset, Contest{}, nil) },
		"result": func(ruleset RulesetRef) error {
			return validator.ValidateResult(ctx, ruleset, Contest{}, OrderedResult{})
		},
	}
	for name, check := range checks {
		fallback.calls = 0
		if err := check(RulesetRef{GameID: "chess-raiders", RulesetVersion: "v1", ParticipantKind: ParticipantKindPerson}); err != nil || fallback.calls != 1 {
			t.Errorf("%s of a host game = %v after %d calls of its validator, want one", name, err, fallback.calls)
		}
		offline := RulesetRef{GameID: "competios-offline", RulesetVersion: "organiser-scored-v1", ParticipantKind: ParticipantKindTeam, RosterPolicy: RosterPolicy{MinTeamMembers: 1, MaxTeamMembers: 2}}
		if err := check(offline); err != nil {
			t.Errorf("%s of a team activity = %v", name, err)
		}
		offline.RosterPolicy.MaxTeamMembers = 257
		if err := check(offline); !errors.Is(err, ErrInvalidCompetition) || fallback.calls != 1 {
			t.Errorf("%s of teams that are too large = %v, want ErrInvalidCompetition", name, err)
		}
	}
}

func TestOrganiserPlansAreRefused(t *testing.T) {
	t.Parallel()
	validate := (*OrganiserOperationPlan).Validate
	seeding := func(input SeedInput) func(*OrganiserOperationPlan) {
		return func(plan *OrganiserOperationPlan) { plan.Seeding = &input }
	}
	checkRefusedChanges(t, organiserOperationPlanFixture, validate, ErrInvalidSeeding, map[string]func(*OrganiserOperationPlan){
		"random order with a ranking": seeding(SeedInput{Policy: SeedPolicyRandom, RankingSnapshotID: "ranking"}),
		"admin order of nobody":       seeding(SeedInput{Policy: SeedPolicyAdmin}),
		"admin order of no entry":     seeding(SeedInput{Policy: SeedPolicyAdmin, AdminOrder: []EntryID{""}}),
		"unknown policy":              seeding(SeedInput{Policy: "other"}),
	})
	checkRefusedChanges(t, organiserOperationPlanFixture, validate, ErrInvalidCommand, map[string]func(*OrganiserOperationPlan){
		"launch of no contest": func(plan *OrganiserOperationPlan) { plan.ContestLaunches[0].ContestID = "" },
		"nobody qualifies":     func(plan *OrganiserOperationPlan) { plan.Qualifications[0].CreatorID = "" },
		"no stored form":       func(plan *OrganiserOperationPlan) { plan.Qualifications[0].Roster.LockedAt = unencodable },
	})
	plan := organiserOperationPlanFixture()
	plan.Seeding, plan.Qualifications[0].Correction = &SeedInput{Policy: SeedPolicyRandom, RandomSeed: 7}, nil
	if err := plan.Validate(); err != nil {
		t.Errorf("random order without a correction = %v", err)
	}
	plan.Seeding = nil
	if err := plan.Validate(); err != nil {
		t.Errorf("plan without an order = %v", err)
	}
}

func TestExecutionPoliciesAreCompared(t *testing.T) {
	t.Parallel()
	scheduled := ExecutionPolicy{Kind: ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &ParticipantScheduledPolicy{}}
	provider := ExecutionPolicy{Kind: ExecutionPolicyKindProviderExecuted, ProviderExecuted: &ProviderExecutedPolicy{}}
	policies := []ExecutionPolicy{{}, scheduled, provider}
	for index, left := range policies {
		for other, right := range policies {
			if got := sameExecutionPolicy(left, right); got != (index == other) {
				t.Errorf("policies %q and %q are the same: %t", left.Kind, right.Kind, got)
			}
		}
	}
	twin := scheduled
	twin.ParticipantScheduled = new(ParticipantScheduledPolicy)
	if !sameExecutionPolicy(scheduled, twin) {
		t.Error("policies with equal terms differ")
	}
}
