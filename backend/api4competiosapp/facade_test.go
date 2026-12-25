package api4competiosapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

type faultySeries struct {
	*seriesmemory.Repository
	script *faulttest.Script
}

func (r faultySeries) Get(ctx context.Context, id series.SpaceID) (value *series.Series, err error) {
	value, err = r.Repository.Get(ctx, id)
	return value, r.script.Result("Series.Get", err)
}
func (r faultySeries) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	value, err := r.Repository.GetBySlug(ctx, slug)
	return value, r.script.Result("Series.GetBySlug", err)
}
func (r faultySeries) List(ctx context.Context) ([]*series.Series, error) {
	values, err := r.Repository.List(ctx)
	return values, r.script.Result("Series.List", err)
}
func (r faultySeries) Update(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	value, err := r.Repository.Update(ctx, id, update)
	return value, r.script.Result("Series.Update", err)
}

type faultyEditions struct {
	series.EditionSlugIdentityRepository
	script *faulttest.Script
}

func (r faultyEditions) GetEdition(ctx context.Context, spaceID series.SpaceID, id series.EditionID) (series.Edition, error) {
	value, err := r.EditionSlugIdentityRepository.GetEdition(ctx, spaceID, id)
	return value, r.script.Result("GetEdition", err)
}
func (r faultyEditions) ResolveEditionIDBySlug(ctx context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	id, err := r.EditionSlugIdentityRepository.ResolveEditionIDBySlug(ctx, spaceID, slug)
	return id, r.script.Result("ResolveEditionIDBySlug", err)
}

type faultyDocuments struct {
	*seriestest.Editions
	script *faulttest.Script
}

func (r faultyDocuments) ApplicationPrivacyNotice(ctx context.Context, id series.SpaceID, version string) (series.PublicDocument, error) {
	value, err := r.Editions.ApplicationPrivacyNotice(ctx, id, version)
	return value, r.script.Result("ApplicationPrivacyNotice", err)
}
func (r faultyDocuments) CurrentApplicationPrivacyNotice(ctx context.Context, id series.SpaceID) (series.PublicDocument, error) {
	value, err := r.Editions.CurrentApplicationPrivacyNotice(ctx, id)
	return value, r.script.Result("CurrentApplicationPrivacyNotice", err)
}
func (r faultyDocuments) ParticipationRequirements(ctx context.Context, id series.SpaceID, edition series.EditionID, version string) (series.PublicDocument, error) {
	value, err := r.Editions.ParticipationRequirements(ctx, id, edition, version)
	return value, r.script.Result("ParticipationRequirements", err)
}

type faultyCompetitions struct {
	*memoryrepo.Repository
	script *faulttest.Script
}

func (r faultyCompetitions) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	value, err := r.Repository.Get(ctx, id)
	return value, r.script.Result("Competitions.Get", err)
}

func (r faultyCompetitions) Update(ctx context.Context, id competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	value, err := r.Repository.Update(ctx, id, update)
	return value, r.script.Result("Competitions.Update", err)
}

type faultyOperations struct {
	workspace api4competios.OrganiserOperationsWorkspaceDTO
	script    *faulttest.Script
}

func (p faultyOperations) ReadOrganiserOperations(context.Context, OrganiserOperationContext) (api4competios.OrganiserOperationsWorkspaceDTO, error) {
	return p.workspace, p.script.Result("ReadOrganiserOperations", nil)
}
func (p faultyOperations) ExecuteOrganiserOperation(context.Context, OrganiserOperationContext, api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error) {
	return api4competios.OrganiserOperationDTO{CompetitionVersion: 1, Action: "lock-bracket"}, p.script.Result("ExecuteOrganiserOperation", nil)
}

// seriesFacade is one application over the production presentation adapters, with a
// current edition, a past one, and every store behind the script.
type seriesFacade struct {
	*Application
	presentation *RepositoryPublicPresentation
	editions     adapterEditionStore
	config       SeriesPresentationConfig
	// seriesOver returns the Series service over another view of the store.
	seriesOver func(rewrite func(*series.Series)) *series.Service
}

// rewrittenSeries serves corrupted copies of what is stored.
type rewrittenSeries struct {
	*seriesmemory.Repository
	rewrite func(*series.Series)
}

func (r rewrittenSeries) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	value, err := r.Repository.GetBySlug(ctx, slug)
	if err == nil {
		r.rewrite(value)
	}
	return value, err
}

func newFacade(script *faulttest.Script) (*seriesFacade, error) {
	ctx := context.Background()
	now := seriestest.Now
	clock := func() time.Time { return now }
	repository := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true, "space-two": true}}
	authority := &seriestest.Authority{}
	associations := &seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}}
	documents := &seriestest.Editions{Capacity: 2, TermsVersions: map[series.EditionID]string{"edition-now": "terms-v1", "edition-past": "terms-v0"}}
	seeding, err := series.NewService(repository, spaces, authority, associations, documents, clock)
	if err != nil {
		return nil, err
	}
	for _, spaceID := range []series.SpaceID{"space", "space-two"} {
		command := seriestest.CreateCommand(spaceID)
		if spaceID != "space" {
			command.Slug = "second-cup"
		}
		if _, err = seeding.Create(ctx, series.CallerContext{SubjectID: "organiser"}, command); err != nil {
			return nil, err
		}
	}
	competitions := memoryrepo.New()
	editions := adapterEditionStore{editions: map[series.EditionID]series.Edition{}, slugs: map[string]series.EditionID{}}
	for _, name := range []string{"now", "past"} {
		competition, err := competios.NewCompetition(competios.NewCompetitionInput{ID: competios.CompetitionID("cup-" + name), Name: "Cup " + name, OwnerSpaceID: "space",
			GameID: "generic-game", RulesetVersion: "v1", ParticipantKind: competios.ParticipantKindPerson, Visibility: competios.VisibilityPublic,
			EnrollmentPolicy: competios.EnrollmentPolicyOpen, Format: competios.Format{Kind: competios.FormatKindFixedKnockout, KnockoutRounds: 1}, CreatedAt: now})
		if err != nil {
			return nil, err
		}
		if err = competitions.Create(ctx, competition); err != nil {
			return nil, err
		}
		edition := adapterEdition(now, "space", series.EditionID("edition-"+name), "season-"+name, "Season "+name, competition.ID)
		editions.editions[edition.ID], editions.slugs[edition.Slug] = edition, edition.ID
	}
	service, err := series.NewService(faultySeries{repository, script}, spaces, authority, associations, faultyDocuments{documents, script}, clock)
	if err != nil {
		return nil, err
	}
	config := SeriesPresentationConfig{Slug: "community-cup", Description: "Description",
		Actions: []Action{
			{Label: "Series", Target: NavigationTarget{Kind: "series", SeriesSlug: "community-cup"}},
			{Label: "Notice", Target: NavigationTarget{Kind: "application-privacy-notice", SeriesSlug: "community-cup", DocumentVersion: "application-privacy-v1"}},
			{Label: "Terms", Target: NavigationTarget{Kind: "edition-participation-requirements", SeriesSlug: "community-cup", EditionSlug: "season-now", DocumentVersion: "terms-v1"}},
		},
		CurrentEditionSlug: "season-now", HistoryEditionSlugs: []string{"season-past", "season-unwritten"},
		Competitions: []CompetitionPresentationConfig{{Slug: "cup", EditionSlug: "season-now", LegacyAliases: []string{"old-cup"}}, {Slug: "past-cup", EditionSlug: "season-past"}}}
	faulted := faultyEditions{editions, script}
	presentation, err := NewRepositoryPublicPresentation(RepositoryPublicPresentationConfig{SeriesService: service, Editions: faulted,
		Competitions: faultyCompetitions{competitions, script}, Series: []SeriesPresentationConfig{config, {Slug: "second-cup"}, {Slug: "unwritten-cup"}}})
	if err != nil {
		return nil, err
	}
	resolver, err := NewProductionEditionSlugResolver(faulted)
	if err != nil {
		return nil, err
	}
	operations := faultyOperations{api4competios.OrganiserOperationsWorkspaceDTO{CompetitionVersion: 1}, script}
	application, err := New(Config{Service: service, Editions: resolver, Public: presentation, Operations: operations, Now: clock, CursorKey: []byte("facade-test-cursor-key")})
	seriesOver := func(rewrite func(*series.Series)) *series.Service {
		service, _ := series.NewService(rewrittenSeries{repository, rewrite}, spaces, authority, associations, documents, clock)
		return service
	}
	return &seriesFacade{application, presentation, editions, config, seriesOver}, err
}

func quietFacade(t *testing.T) *seriesFacade {
	t.Helper()
	app, err := newFacade(&faulttest.Script{})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func submission(key string) api4competios.SubmitCreatorApplicationCommand {
	return api4competios.SubmitCreatorApplicationCommand{IdempotencyKey: key, EditionSlug: "season-now", DisplayName: "Creator", Platform: "YouTube",
		ChannelURL: "https://example.test/channel", CoarseRegion: "IE", Category: "Chess", Contact: "creator@example.test", Motivation: "Host a qualifier.",
		QualifierPlan: "A public bracket.", ListingConsent: true, ApplicationNoticeAccepted: true, ApplicationNoticeVersion: "application-privacy-v1",
		InitialMetrics: []api4competios.InitialMetricInput{{Type: "subscribers", ExactValue: 1200}, {Type: "monthly-views", ExactValue: 4500}}}
}

// seriesSeason drives every Series operation of the facade once, and stops at
// the first that fails.
func seriesSeason(script *faulttest.Script) error {
	ctx := context.Background()
	app, err := newFacade(script)
	if err != nil {
		return err
	}
	const slug = "community-cup"
	creator, organiser := api4competios.Principal{Subject: "creator-1"}, api4competios.Principal{Subject: "organiser"}
	version := int64(0)
	mutation := func(call func() (api4competios.MutationDTO, error)) func() error {
		return func() error {
			outcome, err := call()
			version = outcome.SeriesVersion
			return err
		}
	}
	read := func(ok bool, err error) error {
		if err == nil && !ok {
			err = errors.New("unexpected answer")
		}
		return err
	}
	commitment := func(principal api4competios.Principal, action, edition, terms, reason string) func() error {
		return mutation(func() (api4competios.MutationDTO, error) {
			return app.Commitment(ctx, principal, slug, "creator-1", edition, api4competios.CommitmentCommand{
				IdempotencyKey: fmt.Sprintf("%s-%d", action, version), ExpectedVersion: version, Action: action, TermsVersion: terms, Reason: reason})
		})
	}
	review := func(creatorID, state string) func() error {
		return mutation(func() (api4competios.MutationDTO, error) {
			return app.ReviewCreatorApplication(ctx, organiser, slug, creatorID, api4competios.ReviewCreatorApplicationCommand{
				IdempotencyKey: creatorID + state, ExpectedVersion: version, State: state})
		})
	}
	cursor := ""
	for index, step := range []func() error{
		func() error {
			value, err := app.PublicCatalogue(ctx)
			return read(len(value.Series) == 2 && value.Revision == "v1", err)
		},
		func() error {
			value, err := app.PublicSeries(ctx, slug)
			return read(value.CurrentEdition != nil && value.CurrentEdition.CompetitionSlug == "cup" && len(value.History) == 1 && value.History[0].Slug == "season-past" && len(value.Actions) == 3, err)
		},
		func() error {
			value, err := app.PublicEdition(ctx, slug, "season-now")
			return read(value.Title == "Season now", err)
		},
		func() error {
			value, err := app.PublicCompetitionAlias(ctx, "old-cup")
			return read(value.CanonicalSlug == "cup", err)
		},
		func() error {
			value, err := app.ApplicationPrivacyNotice(ctx, slug, "application-privacy-v1")
			return read(value.Version == "application-privacy-v1", err)
		},
		func() error {
			value, err := app.CurrentApplicationPrivacyNotice(ctx, slug)
			return read(value.Version == "application-privacy-v1", err)
		},
		func() error {
			value, err := app.ParticipationRequirements(ctx, slug, "season-now", "terms-v1")
			return read(value.Version == "terms-v1", err)
		},
		mutation(func() (api4competios.MutationDTO, error) {
			return app.SubmitCreatorApplication(ctx, creator, slug, submission("submit-1"))
		}),
		mutation(func() (api4competios.MutationDTO, error) {
			return app.SubmitCreatorApplication(ctx, api4competios.Principal{Subject: "creator-2"}, slug, submission("submit-2"))
		}),
		func() error {
			value, err := app.MyCreatorApplication(ctx, creator, slug, "season-past")
			return read(value.SubmittedEditionSlug == "season-now" && value.Commitment.EditionSlug == "season-past", err)
		},
		mutation(func() (api4competios.MutationDTO, error) {
			return app.UpdateCreatorProfile(ctx, creator, slug, api4competios.CreatorProfileCommand{IdempotencyKey: "profile", ExpectedVersion: version,
				DisplayName: "Renamed", Platform: "youtube", ChannelURL: "https://example.test/channel", CoarseRegion: "IE", Category: "Chess"})
		}),
		mutation(func() (api4competios.MutationDTO, error) {
			return app.UpdateCreatorConsents(ctx, creator, slug, api4competios.CreatorConsentsCommand{IdempotencyKey: "consents", ExpectedVersion: version, ListingConsent: true, MetricsConsent: true})
		}),
		mutation(func() (api4competios.MutationDTO, error) {
			return app.ReportCreatorMetric(ctx, creator, slug, api4competios.CreatorMetricCommand{IdempotencyKey: "metric", ExpectedVersion: version, Type: "subscribers", ExactValue: 5})
		}),
		func() error {
			value, err := app.CreatorApplicationQueue(ctx, organiser, slug, api4competios.ReviewerQueuePageRequest{Limit: 1, EditionSlug: "season-past"})
			cursor = value.NextCursor
			return read(cursor != "" && len(value.Applications) == 1 && value.Applications[0].Commitment.EditionSlug == "season-past", err)
		},
		func() error {
			value, err := app.CreatorApplicationQueue(ctx, organiser, slug, api4competios.ReviewerQueuePageRequest{Limit: 1, Cursor: cursor})
			return read(value.NextCursor == "" && len(value.Applications) == 1 && value.Applications[0].CreatorID == "creator-2", err)
		},
		mutation(func() (api4competios.MutationDTO, error) {
			return app.ModerateCreatorPublicListing(ctx, organiser, slug, "creator-1", api4competios.ModeratePublicListingCommand{IdempotencyKey: "hide", ExpectedVersion: version, Hidden: true})
		}),
		review("creator-1", "under-review"), review("creator-1", "approved"),
		commitment(organiser, "invite", "season-past", "terms-v0", ""), commitment(creator, "decline", "season-past", "", ""),
		commitment(organiser, "invite", "season-now", "terms-v1", ""), commitment(creator, "accept", "season-now", "", ""), commitment(creator, "confirm", "season-now", "", ""),
		commitment(organiser, "correct", "season-now", "", "Entered by mistake"),
		mutation(func() (api4competios.MutationDTO, error) {
			return app.WithdrawCreatorApplication(ctx, api4competios.Principal{Subject: "creator-2"}, slug, api4competios.WithdrawCreatorApplicationCommand{IdempotencyKey: "withdraw", ExpectedVersion: version, Reason: "Busy"})
		}),
		func() error {
			value, err := app.OrganiserOperationsWorkspace(ctx, organiser, slug, "season-now")
			return read(value.CompetitionVersion == 1, err)
		},
		func() error {
			value, err := app.OrganiserOperation(ctx, organiser, slug, "season-now", api4competios.OrganiserOperationCommand{IdempotencyKey: "operation",
				ExpectedVersion: 1, Action: api4competios.OrganiserOperationLockBracket, SelectionHandle: "ops1.abcdefghijklmnop"})
			return read(value.Action == "lock-bracket", err)
		},
	} {
		if err := step(); err != nil {
			return fmt.Errorf("step %d: %w", index+1, err)
		}
	}
	return nil
}

func TestEverySeriesStoreFailureReachesTheCaller(t *testing.T) {
	t.Parallel()
	faulttest.EveryCall(t, faulttest.Fail, seriesSeason)
}

// The catalogue revision must change whenever the most recent Series changes,
// also once versions have more than one digit.
func TestCatalogueRevisionFollowsTheNewestSeries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	app := quietFacade(t)
	consents := func(slug string, times int) {
		t.Helper()
		creator := api4competios.Principal{Subject: "creator-1"}
		current, err := app.MyCreatorApplication(ctx, creator, slug, "")
		if err != nil {
			t.Fatal(err)
		}
		for version := current.SeriesVersion; times > 0; times-- {
			outcome, err := app.UpdateCreatorConsents(ctx, creator, slug, api4competios.CreatorConsentsCommand{
				IdempotencyKey: fmt.Sprintf("consents-%d", version), ExpectedVersion: version, ListingConsent: times%2 == 0})
			if err != nil {
				t.Fatal(err)
			}
			version = outcome.SeriesVersion
		}
	}
	if _, err := app.SubmitCreatorApplication(ctx, api4competios.Principal{Subject: "creator-1"}, "community-cup", submission("submit")); err != nil {
		t.Fatal(err)
	}
	consents("community-cup", 8)
	edition := adapterEdition(seriestest.Now, "space-two", "edition-now", "season-now", "Season", "cup-now")
	app.editions.editions[edition.ID] = edition
	if _, err := app.SubmitCreatorApplication(ctx, api4competios.Principal{Subject: "creator-1"}, "second-cup", submission("submit")); err != nil {
		t.Fatal(err)
	}
	app.presentation.bySeriesSlug["community-cup"] = SeriesPresentationConfig{Slug: "community-cup"}
	consents("second-cup", 7)
	catalogue, err := app.PublicCatalogue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	revisions := []string{}
	for _, value := range catalogue.Series {
		revisions = append(revisions, value.Revision)
	}
	if strings.Join(revisions, " ") != "v10 v9" || catalogue.Revision != "v10" {
		t.Errorf("Series revisions = %v, catalogue revision = %q", revisions, catalogue.Revision)
	}
}
