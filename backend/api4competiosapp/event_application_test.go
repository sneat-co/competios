package api4competiosapp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
)

var eventApplicationNow = time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)

func eventApplicationWorkspace(t *testing.T) competios.EventWorkspace {
	t.Helper()
	editionRef := competios.EditionHappeningRef{SpaceID: "space-1", HappeningID: "edition-1"}
	tournamentRef := competios.TournamentHappeningRef{SpaceID: "space-1", HappeningID: "tournament-1"}
	competition, err := competios.NewCompetition(competios.NewCompetitionInput{
		ID: "competition-1", Name: "Singles", OwnerSpaceID: "space-1", GameID: "competios-offline", RulesetVersion: "organiser-scored-v1",
		ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityUnlisted, EnrollmentPolicy: competios.EnrollmentPolicyOpen,
		Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 3}, ExecutionPolicy: competios.ExecutionPolicy{Kind: competios.ExecutionPolicyKindParticipantScheduled, ParticipantScheduled: &competios.ParticipantScheduledPolicy{}}, CreatedAt: eventApplicationNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	competition.Version = 1
	competition.Entries = []competios.Entry{{ID: "entry-1", ParticipantID: "participant-1", Kind: competios.ParticipantKindPerson, DisplayName: "Ada", PublicDisplayName: true, Acceptance: competios.EntryAcceptance{ActorUserID: "owner", ActorRole: "organiser", EvidenceID: "evidence", AcceptedAt: eventApplicationNow}}}
	return competios.EventWorkspace{
		Happening: competios.EditionHappeningProjection{Ref: editionRef, Slug: "summer-games", CanonicalPath: "/events/summer-games", Title: "Summer Games", Lifecycle: competios.HappeningLifecycleDraft, Visibility: competios.VisibilityUnlisted, Version: 2, TournamentRefs: []competios.TournamentHappeningRef{tournamentRef}},
		Profile:   competios.EditionProfile{EditionRef: editionRef, Classification: competios.TournamentClassification{Kind: competios.TournamentClassificationSport, Sport: &competios.SportSelection{Descriptor: competios.SportDescriptor{Key: "tennis", LabelKey: "sportius.sport.tennis"}}}, Version: 1, CreatedAt: eventApplicationNow},
		Tournaments: []competios.TournamentWorkspace{{
			Happening:   competios.TournamentHappeningProjection{Ref: tournamentRef, EditionRef: editionRef, Slug: "singles", CanonicalPath: "/events/summer-games/tournaments/singles", Title: "Singles", Lifecycle: competios.HappeningLifecycleDraft, Visibility: competios.VisibilityUnlisted, Version: 1, Prices: []competios.HappeningPriceProjection{{PriceID: "participation", AmountMinor: 2500, Currency: "EUR", Label: "Entry", Revision: "price-rev-1"}}},
			Profile:     competios.TournamentProfile{TournamentRef: tournamentRef, CompetitionID: competition.ID, ActivityKey: competios.OrganiserScoredActivityKey, Version: 1, CreatedAt: eventApplicationNow},
			Competition: competition,
		}},
	}
}

func TestEventApplicationKeepsPublicAndManageProjectionsSeparate(t *testing.T) {
	workspace := eventApplicationWorkspace(t)
	public, err := mapPublicEvent(workspace)
	if err != nil || public.CanonicalPath != "/events/summer-games" || len(public.Tournaments) != 1 || public.Tournaments[0].Prices[0].AmountMinor != 2500 {
		t.Fatalf("public projection = (%+v, %v)", public, err)
	}
	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "happeningID") || strings.Contains(string(encoded), "competitionID") || strings.Contains(string(encoded), "receipt") {
		t.Fatalf("public projection leaks opaque authority: %s", encoded)
	}
	manage, err := mapManageEvent(workspace)
	if err != nil || manage.SpaceID != "space-1" || manage.HappeningID != "edition-1" || manage.Tournaments[0].CompetitionID != "competition-1" || len(manage.Tournaments[0].Entries) != 1 || !manage.Tournaments[0].Entries[0].PublicDisplayName {
		t.Fatalf("manage projection = (%+v, %v)", manage, err)
	}
	encoded, err = json.Marshal(manage)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(encoded), `"tournaments"`) != 1 {
		t.Fatalf("manage JSON contains an ambiguous embedded tournaments field: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"publicDisplayName":true`) {
		t.Fatalf("manage JSON omitted organiser-only public-name attestation: %s", encoded)
	}
}

func TestRoundRobinPublicCapacityIsUnboundedNotInternalSentinel(t *testing.T) {
	workspace := eventApplicationWorkspace(t).Tournaments[0]
	workspace.Competition.Format = competios.Format{Kind: competios.FormatKindRoundRobin}
	projection, err := mapPublicTournament(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Capacity != 0 {
		t.Fatalf("round-robin public capacity = %d, want 0 (unbounded)", projection.Capacity)
	}
}

func TestTournamentProjectionSeparatesHappeningLifecycleFromCompetitionStatus(t *testing.T) {
	workspace := eventApplicationWorkspace(t).Tournaments[0]
	projection, err := mapPublicTournament(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Lifecycle != "draft" || projection.Status != "enrolling" {
		t.Fatalf("tournament lifecycle/status = %q/%q, want draft/enrolling", projection.Lifecycle, projection.Status)
	}
}

func TestPublicTournamentProgressionUsesConsentAwareStableLabelsAndNoOpaqueIDs(t *testing.T) {
	workspace := eventApplicationWorkspace(t).Tournaments[0]
	competition := workspace.Competition
	competition.Entries = []competios.Entry{
		{ID: "entry-ada", ParticipantID: "participant-ada", Kind: competios.ParticipantKindPerson, DisplayName: "Ada", PublicDisplayName: true},
		{ID: "entry-secret", ParticipantID: "participant-secret", Kind: competios.ParticipantKindPerson, DisplayName: "Secret Name", PublicDisplayName: false},
	}
	competition.Status = competios.CompetitionStatusCompleted
	competition.Stages = []competios.Stage{{Index: 0, Name: "Final", Contests: []competios.Contest{{
		ID: "contest-final", StageIndex: 0, Index: 0,
		Slots: []competios.Slot{{EntryID: "entry-ada"}, {EntryID: "entry-secret"}}, AdvanceCount: 1,
		Status: competios.ContestStatusCompleted, EffectiveResultID: "result-final",
		Scheduling: competios.SchedulingDetails{Status: competios.SchedulingStatusConfirmed, ConfirmedStartAt: eventApplicationNow.Add(2 * time.Hour)},
		Results: []competios.OrderedResult{{ID: "result-final", Placements: []competios.Placement{
			{EntryID: "entry-secret", Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: "entry-ada", Rank: 2, Status: competios.PlacementStatusFinished},
		}}},
	}}}}

	summary, err := mapPublicTournament(workspace)
	if err != nil {
		t.Fatal(err)
	}
	matches, standings, champion, err := mapPublicTournamentProgression(competition)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || len(matches[0].Participants) != 2 || len(standings) != 0 {
		t.Fatalf("progression = matches=%+v standings=%+v", matches, standings)
	}
	if matches[0].RoundName != "Final" || matches[0].ScheduledAt != "2026-08-14T14:00:00Z" || matches[0].SchedulingStatus != "confirmed" {
		t.Fatalf("public schedule = %+v", matches[0])
	}
	if got := matches[0].Participants[0]; got.DisplayName != "Ada" || got.Advanced == nil || *got.Advanced || got.Rank != 2 || got.Result != "finished" {
		t.Fatalf("consented finalist = %+v", got)
	}
	if got := matches[0].Participants[1]; got.DisplayName != "Contestant 2" || got.Advanced == nil || !*got.Advanced || got.Rank != 1 || got.Result != "finished" {
		t.Fatalf("anonymous finalist = %+v", got)
	}
	if champion != "Contestant 2" {
		t.Fatalf("anonymous champion = %q", champion)
	}
	detail := api4competios.TournamentDetailDTO{EventCanonicalPath: "/events/summer-games", Tournament: summary, Matches: matches, Champion: champion}
	encoded, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"Secret Name", `"entryID"`, `"contestID"`, `"competitionID"`, `"happeningID"`, `"participantID"`, `"publicDisplayName"`, `"commandID"`, `"receipt"`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("public Tournament detail contains %q: %s", forbidden, encoded)
		}
	}
	summaryJSON, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(summaryJSON), "Ada") || strings.Contains(string(summaryJSON), "Contestant") || strings.Contains(string(summaryJSON), "champion") {
		t.Fatalf("Event-card Tournament summary contains progression: %s", summaryJSON)
	}
}

func TestRoundRobinPublicStandingsReuseConsentAwareLabels(t *testing.T) {
	competition := eventApplicationWorkspace(t).Tournaments[0].Competition
	competition.Format = competios.Format{Kind: competios.FormatKindRoundRobin}
	competition.Entries = []competios.Entry{
		{ID: "entry-ada", Kind: competios.ParticipantKindPerson, DisplayName: "Ada", PublicDisplayName: true},
		{ID: "entry-secret", Kind: competios.ParticipantKindPerson, DisplayName: "Secret Name"},
	}
	competition.Status = competios.CompetitionStatusCompleted
	competition.Stages = []competios.Stage{{Index: 0, Name: "Round Robin", Contests: []competios.Contest{{
		ID: "contest-1", StageIndex: 0, Index: 0,
		Slots: []competios.Slot{{EntryID: "entry-ada"}, {EntryID: "entry-secret"}}, AdvanceCount: 2,
		Status: competios.ContestStatusCompleted, EffectiveResultID: "result-1",
		Scheduling: competios.SchedulingDetails{Status: competios.SchedulingStatusNotRequested},
		Results: []competios.OrderedResult{{ID: "result-1", Placements: []competios.Placement{
			{EntryID: "entry-ada", Rank: 1, Status: competios.PlacementStatusFinished},
			{EntryID: "entry-secret", Rank: 2, Status: competios.PlacementStatusFinished},
		}}},
	}}}}
	matches, standings, champion, err := mapPublicTournamentProgression(competition)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || len(standings) != 2 || standings[0].DisplayName != "Ada" || standings[0].Points != 3 || standings[1].DisplayName != "Contestant 2" || standings[1].Losses != 1 || champion != "Ada" {
		t.Fatalf("round-robin public progression = matches=%+v standings=%+v champion=%q", matches, standings, champion)
	}
}
