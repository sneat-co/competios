package api4competiosapp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

func TestPresentationConfigurationRefusals(t *testing.T) {
	t.Parallel()
	app := quietFacade(t)
	configure := func(values ...SeriesPresentationConfig) error {
		_, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{SeriesService: app.presentation.seriesService,
			Editions: app.editions, Competitions: app.presentation.competitions, Series: values})
		return err
	}
	if err := configure(app.config); err != nil {
		t.Fatalf("valid configuration = %v", err)
	}
	other := func(competition string, aliases ...string) SeriesPresentationConfig {
		return SeriesPresentationConfig{Slug: "second-cup", CurrentEditionSlug: "season-1",
			Competitions: []CompetitionPresentationConfig{{Slug: competition, EditionSlug: "season-1", LegacyAliases: aliases}}}
	}
	change := func(mutate func(*SeriesPresentationConfig)) []SeriesPresentationConfig {
		value := app.config
		mutate(&value)
		return []SeriesPresentationConfig{value}
	}
	for name, test := range map[string]struct {
		values []SeriesPresentationConfig
		want   string
	}{
		"nothing":               {nil, "public presentation series are required and bounded"},
		"series twice":          {[]SeriesPresentationConfig{app.config, app.config}, "duplicate public series route"},
		"competition twice":     {[]SeriesPresentationConfig{app.config, other("cup")}, "duplicate public competition route"},
		"competition was alias": {[]SeriesPresentationConfig{app.config, other("old-cup")}, "competition route collides with an alias"},
		"alias is competition":  {[]SeriesPresentationConfig{app.config, other("another-cup", "cup")}, "competition alias collides with a canonical route"},
		"alias twice":           {[]SeriesPresentationConfig{app.config, other("another-cup", "old-cup")}, "duplicate competition alias"},
		"series slug":           {change(func(v *SeriesPresentationConfig) { v.Slug = "Not A Slug" }), "invalid public series presentation configuration"},
		"current edition":       {change(func(v *SeriesPresentationConfig) { v.CurrentEditionSlug = "Not A Slug" }), "invalid current edition route"},
		"empty rule":            {change(func(v *SeriesPresentationConfig) { v.Rules = []string{" "} }), "invalid public rule"},
		"control character":     {change(func(v *SeriesPresentationConfig) { v.Rules = []string{"Be\x01fair"} }), "invalid public rule"},
		"history repeats":       {change(func(v *SeriesPresentationConfig) { v.HistoryEditionSlugs = []string{"season-now"} }), "duplicate or invalid edition history route"},
		"unlisted edition": {change(func(v *SeriesPresentationConfig) {
			v.Competitions = []CompetitionPresentationConfig{{Slug: "cup", EditionSlug: "season-x"}}
		}), "invalid public competition route"},
	} {
		if err := configure(test.values...); err == nil || err.Error() != "api4competiosapp: "+test.want {
			t.Errorf("%s = %v", name, err)
		}
	}
	if _, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{}); err == nil || !strings.Contains(err.Error(), "repositories are required") {
		t.Errorf("no repositories = %v", err)
	}
	if _, err := NewProductionEditionSlugResolver(nil); err == nil {
		t.Error("a resolver without a repository was built")
	}
}

func TestPresentationRefusesContradictingStores(t *testing.T) {
	t.Parallel()
	edition := func(app *seriesFacade) error {
		_, err := app.presentation.EditionPresentation(t.Context(), "space", "edition-now", "season-now")
		return err
	}
	competition := func(app *seriesFacade) error {
		_, err := app.presentation.CompetitionPresentation(t.Context(), "cup")
		return err
	}
	seriesPage := func(app *seriesFacade) error {
		_, err := app.presentation.SeriesPresentation(t.Context(), "community-cup")
		return err
	}
	resolve := func(app *seriesFacade) error {
		_, err := app.Application.editions.ResolveEditionSlug(t.Context(), "space", "season-now")
		return err
	}
	slugOf := func(app *seriesFacade) error {
		_, err := app.Application.editions.EditionSlug(t.Context(), "space", "edition-now")
		return err
	}
	alter := func(change func(*series.Edition)) func(*seriesFacade) {
		return func(app *seriesFacade) {
			value := app.editions.editions["edition-now"]
			change(&value)
			app.editions.editions["edition-now"] = value
		}
	}
	configure := func(change func(*SeriesPresentationConfig)) func(*seriesFacade) {
		return func(app *seriesFacade) {
			value := app.presentation.bySeriesSlug["community-cup"]
			change(&value)
			app.presentation.bySeriesSlug["community-cup"] = value
		}
	}
	serve := func(rewrite func(*series.Series)) func(*seriesFacade) {
		return func(app *seriesFacade) { app.presentation.seriesService = app.seriesOver(rewrite) }
	}
	for name, test := range map[string]struct {
		corrupt func(*seriesFacade)
		read    func(*seriesFacade) error
		want    error
	}{
		"edition of another address":  {alter(func(v *series.Edition) { v.Slug = "season-past" }), edition, series.ErrInvalidSeries},
		"edition with no competition": {alter(func(v *series.Edition) { v.Target = nil }), edition, series.ErrSeriesNotFound},
		"competition page of none":    {alter(func(v *series.Edition) { v.Target = nil }), competition, series.ErrInvalidSeries},
		"competition is gone":         {alter(func(v *series.Edition) { target := *v.Target; target.CompetitionID = "gone"; v.Target = &target }), competition, series.ErrSeriesNotFound},
		"competition is not public":   {func(app *seriesFacade) { hideCompetition(t, app, "cup-now") }, competition, series.ErrInvalidSeries},
		"edition without a route":     {configure(func(v *SeriesPresentationConfig) { v.Competitions = nil }), edition, series.ErrSeriesNotFound},
		"document of another series": {configure(func(v *SeriesPresentationConfig) {
			v.Actions = []Action{{Label: "Notice", Target: NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "second-cup", DocumentVersion: "application-privacy-v1"}}}
		}), seriesPage, series.ErrInvalidSeries},
		"series of another address":   {serve(func(v *series.Series) { v.Slug = "renamed" }), seriesPage, series.ErrInvalidSeries},
		"two series in one space":     {serve(func(v *series.Series) { v.SpaceID = "space" }), edition, series.ErrInvalidSeries},
		"resolved edition is invalid": {alter(func(v *series.Edition) { v.Name = "" }), resolve, series.ErrInvalidSeries},
		"named edition is invalid":    {alter(func(v *series.Edition) { v.Name = "" }), slugOf, series.ErrInvalidSeries},
		"address leads to another":    {func(app *seriesFacade) { app.editions.slugs["season-now"] = "edition-past" }, slugOf, series.ErrInvalidSeries},
	} {
		app := quietFacade(t)
		if err := test.read(app); err != nil {
			t.Fatalf("%s: intact store = %v", name, err)
		}
		test.corrupt(app)
		if err := test.read(app); !errors.Is(err, test.want) {
			t.Errorf("%s = %v, want %v", name, err, test.want)
		}
	}
}

func hideCompetition(t *testing.T, app *seriesFacade, id competios.CompetitionID) {
	t.Helper()
	if _, err := app.presentation.competitions.Update(t.Context(), id, func(value *competios.Competition) error {
		value.Visibility = competios.VisibilityUnlisted
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPresentationHidesUnknownAddresses(t *testing.T) {
	t.Parallel()
	ctx, app := t.Context(), quietFacade(t)
	for name, test := range map[string]struct {
		read func() error
		want error
	}{
		"edition address": {func() error {
			_, err := app.presentation.EditionPresentation(ctx, "space", "edition-now", "Not A Slug")
			return err
		}, series.ErrInvalidSeries},
		"edition elsewhere": {func() error {
			_, err := app.presentation.EditionPresentation(ctx, "space-x", "edition-now", "season-now")
			return err
		}, series.ErrSeriesNotFound},
		"edition unlisted": {func() error {
			_, err := app.presentation.EditionPresentation(ctx, "space", "edition-now", "season-x")
			return err
		}, series.ErrSeriesNotFound},
		"competition address": {func() error { _, err := app.presentation.CompetitionPresentation(ctx, "Not A Slug"); return err }, series.ErrSeriesNotFound},
		"competition":         {func() error { _, err := app.presentation.CompetitionPresentation(ctx, "unknown"); return err }, series.ErrSeriesNotFound},
		"alias address":       {func() error { _, err := app.presentation.CompetitionAlias(ctx, "Not A Slug"); return err }, series.ErrSeriesNotFound},
		"alias":               {func() error { _, err := app.presentation.CompetitionAlias(ctx, "cup"); return err }, series.ErrSeriesNotFound},
		"series address":      {func() error { _, err := app.presentation.SeriesPresentation(ctx, "Not A Slug"); return err }, series.ErrSeriesNotFound},
		"series":              {func() error { _, err := app.presentation.SeriesPresentation(ctx, "unknown"); return err }, series.ErrSeriesNotFound},
		"edition slug": {func() error {
			_, err := app.Application.editions.ResolveEditionSlug(ctx, "space", "Not A Slug")
			return err
		}, series.ErrInvalidSeries},
		"edition ID": {func() error { _, err := app.Application.editions.EditionSlug(ctx, "space", ""); return err }, series.ErrInvalidSeries},
	} {
		if err := test.read(); !errors.Is(err, test.want) {
			t.Errorf("%s = %v, want %v", name, err, test.want)
		}
	}
}

func TestEntrantsOnPublicPages(t *testing.T) {
	t.Parallel()
	entrants, _, _ := buildCompetitionProjection(&competios.Competition{Entries: []competios.Entry{
		{ID: "a", ParticipantID: "a", DisplayName: "Ada", PublicDisplayName: true},
		{ID: "b", ParticipantID: "b", DisplayName: "Bea", PublicDisplayName: true, WithdrawnAt: time.Unix(1, 0)},
		{ID: "c", ParticipantID: "c", DisplayName: "Private name"},
		{ID: "d", ParticipantID: "private-id", PublicDisplayName: true},
	}})
	want := []Entrant{{DisplayName: "Ada"}, {DisplayName: "Contestant 3"}, {DisplayName: "Contestant 4"}}
	if !slices.Equal(entrants, want) {
		t.Errorf("entrants = %+v, want %+v", entrants, want)
	}
}

// emptyAlias is a presentation port that answers without an address.
type emptyAlias struct{ offlinePresentation }

func (emptyAlias) CompetitionAlias(context.Context, string) (string, error) { return "", nil }

func TestSeriesCommandsAreRefusedAtTheBoundary(t *testing.T) {
	t.Parallel()
	const slug = "community-cup"
	ctx, app := t.Context(), quietFacade(t)
	creator, organiser := api4competios.Principal{Subject: "creator-1"}, api4competios.Principal{Subject: "organiser"}
	if _, err := app.SubmitCreatorApplication(ctx, creator, slug, submission("submit")); err != nil {
		t.Fatal(err)
	}
	insecure, unnamed := submission("insecure"), submission("unnamed")
	insecure.ChannelURL, unnamed.Platform = "http://example.test/channel", " "
	submit := func(command api4competios.SubmitCreatorApplicationCommand) func() error {
		return func() error { _, err := app.SubmitCreatorApplication(ctx, creator, slug, command); return err }
	}
	queue := func(cursor string) func() error {
		return func() error {
			_, err := app.CreatorApplicationQueue(ctx, organiser, slug, api4competios.ReviewerQueuePageRequest{Limit: 1, Cursor: cursor})
			return err
		}
	}
	commitment := func(action, terms, reason string) func() error {
		return func() error {
			_, err := app.Commitment(ctx, organiser, slug, "creator-1", "season-now", api4competios.CommitmentCommand{IdempotencyKey: "c", Action: action, TermsVersion: terms, Reason: reason})
			return err
		}
	}
	for name, call := range map[string]func() error{
		"insecure channel": submit(insecure),
		"unnamed platform": submit(unnamed),
		"profile channel": func() error {
			_, err := app.UpdateCreatorProfile(ctx, creator, slug, api4competios.CreatorProfileCommand{IdempotencyKey: "p", Platform: "youtube", ChannelURL: "channel"})
			return err
		},
		"unknown metric": func() error {
			_, err := app.ReportCreatorMetric(ctx, creator, slug, api4competios.CreatorMetricCommand{IdempotencyKey: "m", Type: "likes", ExactValue: 1})
			return err
		},
		"unknown review state": func() error {
			_, err := app.ReviewCreatorApplication(ctx, organiser, slug, "creator-1", api4competios.ReviewCreatorApplicationCommand{IdempotencyKey: "r", State: "submitted"})
			return err
		},
		"short cursor":              queue("AAAA"),
		"cursor of another series":  queue(app.encodeCursor("space-two", "creator-1")),
		"cursor to nobody":          queue(app.encodeCursor("space", "")),
		"unknown action":            commitment("cancel", "", ""),
		"invitation without terms":  commitment("invite", "", ""),
		"acceptance with a reason":  commitment("accept", "", "Why not"),
		"revocation without reason": commitment("revoke", "", ""),
	} {
		if err := call(); err != api4competios.ErrInvalid {
			t.Errorf("%s = %v", name, err)
		}
	}
	app.public = emptyAlias{}
	if _, err := app.PublicCompetitionAlias(ctx, "old-cup"); err != api4competios.ErrNotFound {
		t.Errorf("alias without an address = %v", err)
	}
	offline := newOfflineFixture(t)
	offline.app.offline = deniedOffline{}
	if _, err := offline.app.changeOffline(ctx, offline.principal, offline.slug, offline.editionSlug, nil); err != api4competios.ErrForbidden {
		t.Errorf("offline command without authority = %v", err)
	}
}

type deniedOffline struct{}

func (deniedOffline) ResolveOfflineCompetition(context.Context, OrganiserOperationContext) (competios.CompetitionID, error) {
	return "", api4competios.ErrForbidden
}

func TestOrganiserConsoleShowsOnlySafeOptions(t *testing.T) {
	t.Parallel()
	ctx, app := t.Context(), quietFacade(t)
	option := api4competios.OrganiserOperationOptionDTO{Action: "lock-bracket", Label: "Lock bracket", SelectionHandle: "ops1.abcdefghijklmnop"}
	relabelled := func(label string) []api4competios.OrganiserOperationOptionDTO {
		value := option
		value.Label = label
		return []api4competios.OrganiserOperationOptionDTO{value}
	}
	read := func(version int64, options []api4competios.OrganiserOperationOptionDTO) error {
		operations := app.operations.(faultyOperations)
		operations.workspace = api4competios.OrganiserOperationsWorkspaceDTO{CompetitionVersion: version, Options: options}
		app.operations = operations
		_, err := app.OrganiserOperationsWorkspace(ctx, eventOrganiser, "community-cup", "season-now")
		return err
	}
	if err := read(1, relabelled("Lock bracket")); err != nil {
		t.Fatalf("safe option = %v", err)
	}
	for name, test := range map[string]struct {
		version int64
		options []api4competios.OrganiserOperationOptionDTO
	}{
		"no version":        {0, nil},
		"handle twice":      {1, []api4competios.OrganiserOperationOptionDTO{option, option}},
		"empty label":       {1, relabelled("")},
		"control character": {1, relabelled("Lock\tbracket")},
	} {
		if err := read(test.version, test.options); err != api4competios.ErrInvalid {
			t.Errorf("%s = %v", name, err)
		}
	}
	app.operations = nil
	if _, err := app.OrganiserOperationsWorkspace(ctx, eventOrganiser, "community-cup", "season-now"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("no operations = %v", err)
	}
}

func TestChannelAddressesAreCanonical(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"https://Example.Test":              "https://example.test/",
		"https://example.test:443/a":        "https://example.test/a",
		"https://example.test:8443/a?b=2&a": "https://example.test:8443/a?a=&b=2",
	} {
		if got, err := canonicalHTTPSURL(raw); err != nil || got != want {
			t.Errorf("%s = (%q, %v), want %q", raw, got, err, want)
		}
	}
}
