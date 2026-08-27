package seriesinteraction

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

type cardBindingFixture struct {
	binding TournamentSeriesCardBinding
	refresh TournamentSeriesCardRefresh
	bound   int
	read    int
}

func (f *cardBindingFixture) BindTournamentSeriesCard(_ context.Context, request TournamentSeriesCardBindingRequest) (TournamentSeriesCardBinding, error) {
	f.bound++
	if request.SeriesSlug != f.binding.Presentation.Series.Slug {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	return f.binding, nil
}

func (f *cardBindingFixture) PresentationForTournamentSeriesCard(_ context.Context, _ TournamentSeriesCardPresentationRequest) (TournamentSeriesCardRefresh, error) {
	f.read++
	return f.refresh, nil
}

func cardPresentation(now time.Time) contract4competios.TournamentSeriesCardPresentation {
	deadline := now.Add(24 * time.Hour).UTC()
	return contract4competios.TournamentSeriesCardPresentation{
		Series: contract4competios.PublicTournamentSeriesProjection{
			Slug: "winter-cup", Name: "Winter Cup", Official: true, CurrentEdition: "season-1", MinimumParties: 8, TargetParties: 16, MaximumParties: 16,
			Navigation: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationSeries, SeriesSlug: "winter-cup"}, ProjectionVersion: "catalogue-v1",
		},
		Edition: contract4competios.PublicTournamentEditionProjection{
			Slug: "season-1", Name: "Winter Cup Season 1", State: "enrolling", ConfirmedParties: 8, MaximumParties: 16,
			Bracket: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEdition, SeriesSlug: "winter-cup", EditionSlug: "season-1"},
			History: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationHistory, SeriesSlug: "winter-cup", EditionSlug: "season-1"}, ProjectionVersion: "edition-v1",
		},
		ParticipationRequirements: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "season-1-participation-v1"},
		FormatSummary:             "Single-elimination, 8–16 parties",
		PublishedTimeline:         "Applications close before the published qualifier window.",
		PublishedDeadline:         &deadline,
		ProjectionVersion:         "cardcopy-v1",
	}
}

func newCardFacadeFixture(t *testing.T) (*TournamentSeriesCardFacade, *cardBindingFixture, *time.Time) {
	t.Helper()
	interactions, _, _, source, now := newFixture(t)
	source.projection.Qualifier = &contract4competios.PersonalQualifierProjection{State: "not-started", Registration: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationQualifier, SeriesSlug: "winter-cup", EditionSlug: "season-1"}}
	source.projection.Pairing = &contract4competios.PersonalPairingProjection{State: "scheduled", Battle: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationBattle, SeriesSlug: "winter-cup", EditionSlug: "season-1", OpaqueRef: "nav1.MDEyMzQ1Njc4OWFiY2RlZg"}}
	presentation := cardPresentation(*now)
	bindings := &cardBindingFixture{
		binding: TournamentSeriesCardBinding{OperationRef: testOperationRef(), BindingRef: testBindingRef(), ParticipationRequirementsVersion: "season-1-participation-v1", ExpiresAt: now.Add(time.Hour), Presentation: presentation},
		refresh: TournamentSeriesCardRefresh{ParticipationRequirementsVersion: "season-1-participation-v1", ExpiresAt: now.Add(time.Hour), Presentation: presentation},
	}
	facade, err := NewTournamentSeriesCardFacade(interactions, bindings, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	return facade, bindings, now
}

func openCard(t *testing.T, facade *TournamentSeriesCardFacade) contract4competios.TournamentSeriesCard {
	t.Helper()
	card, err := facade.OpenTournamentSeriesCard(context.Background(), contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram})
	if err != nil {
		t.Fatal(err)
	}
	return card
}

func TestTournamentSeriesCardFacadeIssuesDisplaySafeBoundCard(t *testing.T) {
	facade, _, _ := newCardFacadeFixture(t)
	card := openCard(t, facade)
	if card.LaunchHandle == "" || card.Presentation.Series.Slug != "winter-cup" || card.Presentation.Edition.Slug != "season-1" || card.Presentation.ParticipationRequirements.DocumentVersion != "season-1-participation-v1" {
		t.Fatalf("unexpected card: %#v", card)
	}
	encoded, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"op1.", "br1.", "account-a", "telegram-user-a", "CreatorID", "SpaceID"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("card leaked %q: %s", forbidden, encoded)
		}
	}
	seen := map[contract4competios.TournamentSeriesCardActionKind]contract4competios.TournamentSeriesCardAction{}
	for _, action := range card.Actions {
		if action.Callback != nil && action.Handoff != nil || action.Callback == nil && action.Handoff == nil {
			t.Fatalf("action must have exactly one transport: %#v", action)
		}
		if action.Callback != nil && len(action.Callback.Data) > 64 {
			t.Fatalf("callback exceeds Telegram limit: %d", len(action.Callback.Data))
		}
		if action.Handoff != nil && strings.Contains(action.Handoff.Target.OpaqueRef, "://") {
			t.Fatalf("opaque navigation reference became a URL: %#v", action.Handoff)
		}
		seen[action.Kind] = action
	}
	for _, kind := range []contract4competios.TournamentSeriesCardActionKind{
		contract4competios.TournamentSeriesCardActionRefresh,
		contract4competios.TournamentSeriesCardActionOpenApplication,
		contract4competios.TournamentSeriesCardActionOpenParticipationTerms,
		contract4competios.TournamentSeriesCardActionOpenQualifier,
		contract4competios.TournamentSeriesCardActionOpenEntry,
		contract4competios.TournamentSeriesCardActionOpenPairing,
		contract4competios.TournamentSeriesCardActionOpenBattle,
		contract4competios.TournamentSeriesCardActionOpenBracket,
		contract4competios.TournamentSeriesCardActionOpenHistory,
	} {
		if _, ok := seen[kind]; !ok {
			t.Fatalf("missing %q action: %#v", kind, card.Actions)
		}
	}
}

func TestTournamentSeriesCardFacadeTruthfullyAllowsUnannouncedDeadline(t *testing.T) {
	facade, bindings, _ := newCardFacadeFixture(t)
	bindings.binding.Presentation.PublishedDeadline = nil
	bindings.binding.Presentation.PublishedTimeline = "Dates to be announced."
	card := openCard(t, facade)
	if card.Presentation.PublishedDeadline != nil || card.Presentation.PublishedTimeline != "Dates to be announced." {
		t.Fatalf("unannounced deadline was not preserved truthfully: %#v", card.Presentation)
	}
	encoded, err := json.Marshal(card.Presentation)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "publishedDeadline") {
		t.Fatalf("nil deadline must be omitted from public JSON: %s", encoded)
	}
}

func TestTournamentSeriesCardFacadeAllowsPublishedPastDeadline(t *testing.T) {
	facade, bindings, now := newCardFacadeFixture(t)
	past := now.Add(-24 * time.Hour).UTC()
	bindings.binding.Presentation.PublishedDeadline = &past
	bindings.binding.Presentation.PublishedTimeline = "Qualifier window has closed."
	card := openCard(t, facade)
	if card.Presentation.PublishedDeadline == nil || !card.Presentation.PublishedDeadline.Equal(past) {
		t.Fatalf("published past deadline was not preserved: %#v", card.Presentation)
	}
}

func TestTournamentSeriesCardPresentationCloneDoesNotAliasDeadline(t *testing.T) {
	facade, bindings, _ := newCardFacadeFixture(t)
	card := openCard(t, facade)
	if card.Presentation.PublishedDeadline == nil || bindings.binding.Presentation.PublishedDeadline == nil {
		t.Fatal("fixture deadline missing")
	}
	original := *bindings.binding.Presentation.PublishedDeadline
	*card.Presentation.PublishedDeadline = card.Presentation.PublishedDeadline.Add(24 * time.Hour)
	if !bindings.binding.Presentation.PublishedDeadline.Equal(original) {
		t.Fatalf("card client mutated adapter presentation deadline: got %s want %s", bindings.binding.Presentation.PublishedDeadline, original)
	}
}

func TestTournamentSeriesCardFacadeRefreshIsBoundAndDeterministic(t *testing.T) {
	facade, bindings, now := newCardFacadeFixture(t)
	opened := openCard(t, facade)
	request := contract4competios.RefreshTournamentSeriesCardRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), LaunchHandle: opened.LaunchHandle, Surface: contract4competios.InteractionSurfaceTelegram}
	first, err := facade.RefreshTournamentSeriesCard(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := facade.RefreshTournamentSeriesCard(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("refresh should be deterministic\nfirst=%s\nsecond=%s", firstJSON, secondJSON)
	}
	if bindings.read != 2 {
		t.Fatalf("expected two presentation reads, got %d", bindings.read)
	}
	bindings.read = 0
	wrongBot := request
	wrongBot.BotProfileID = "different-bot"
	if _, err := facade.RefreshTournamentSeriesCard(context.Background(), wrongBot); err == nil || bindings.read != 0 {
		t.Fatalf("wrong bot must fail closed before presentation read: err=%v reads=%d", err, bindings.read)
	}
	wrongUser := request
	wrongUser.Subject.PrincipalRef = "account-b"
	if _, err := facade.RefreshTournamentSeriesCard(context.Background(), wrongUser); err == nil || bindings.read != 0 {
		t.Fatalf("wrong subject must fail closed before presentation read: err=%v reads=%d", err, bindings.read)
	}
	*now = now.Add(2 * time.Hour)
	if _, err := facade.RefreshTournamentSeriesCard(context.Background(), request); err == nil || bindings.read != 0 {
		t.Fatalf("expired launch must fail closed before presentation read: err=%v reads=%d", err, bindings.read)
	}
}

func TestTournamentSeriesCardFacadeRejectsMissingOrSubstitutedRequirementsVersion(t *testing.T) {
	for _, test := range []struct {
		name            string
		bindingDoc      contract4competios.DocumentVersion
		presentationDoc contract4competios.DocumentVersion
	}{
		{name: "missing", bindingDoc: ""},
		{name: "substituted", bindingDoc: "season-1-participation-v1", presentationDoc: "some-other-document-v1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			facade, bindings, _ := newCardFacadeFixture(t)
			bindings.binding.ParticipationRequirementsVersion = test.bindingDoc
			if test.presentationDoc != "" {
				bindings.binding.Presentation.ParticipationRequirements.DocumentVersion = test.presentationDoc
			}
			if _, err := facade.OpenTournamentSeriesCard(context.Background(), contract4competios.OpenTournamentSeriesCardRequest{BotProfileID: "chess-raiders-bot", Subject: fixtureTelegramSubject(), SeriesSlug: "winter-cup", Surface: contract4competios.InteractionSurfaceTelegram}); err == nil {
				t.Fatal("expected invalid immutable requirements version to fail closed")
			}
		})
	}
}

func TestTournamentNavigationParticipationRequirementsRequiresExactVersion(t *testing.T) {
	for _, target := range []contract4competios.TournamentNavigationTarget{
		{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1"},
		{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "bad.version"},
		{Kind: contract4competios.TournamentNavigationEntry, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "season-1-participation-v1"},
	} {
		if validNavigation(target) {
			t.Fatalf("target should fail closed: %#v", target)
		}
	}
	valid := contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "season-1-participation-v1"}
	if !validNavigation(valid) {
		t.Fatalf("exact immutable requirements target rejected: %#v", valid)
	}
}

func TestTournamentNavigationKindsUseCanonicalWebVocabulary(t *testing.T) {
	tests := []struct {
		target contract4competios.TournamentNavigationTarget
		want   string
	}{
		{target: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationCreatorApplication, SeriesSlug: "winter-cup", EditionSlug: "season-1"}, want: "creator-application"},
		{target: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationQualifier, SeriesSlug: "winter-cup", EditionSlug: "season-1"}, want: "player-qualifier"},
		{target: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: "winter-cup", EditionSlug: "season-1", DocumentVersion: "season-1-participation-v1"}, want: "edition-participation-requirements"},
	}
	for _, test := range tests {
		encoded, err := json.Marshal(test.target)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), `"kind":"`+test.want+`"`) {
			t.Fatalf("navigation kind = %s, want %q", encoded, test.want)
		}
	}
}
