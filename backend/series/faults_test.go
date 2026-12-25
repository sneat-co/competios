package series_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

// faultyRepository and faultyPorts report the outcome of every call to one
// script, which may replace it.
type faultyRepository struct {
	*seriesmemory.Repository
	script *faulttest.Script
}

func (r *faultyRepository) Create(ctx context.Context, value *series.Series) error {
	return r.script.Result("Create", r.Repository.Create(ctx, value))
}
func (r *faultyRepository) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	value, err := r.Repository.Get(ctx, id)
	return value, r.script.Result("Get", err)
}
func (r *faultyRepository) GetBySlug(ctx context.Context, slug string) (*series.Series, error) {
	value, err := r.Repository.GetBySlug(ctx, slug)
	return value, r.script.Result("GetBySlug", err)
}
func (r *faultyRepository) List(ctx context.Context) ([]*series.Series, error) {
	value, err := r.Repository.List(ctx)
	return value, r.script.Result("List", err)
}
func (r *faultyRepository) Update(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	value, err := r.Repository.Update(ctx, id, update)
	return value, r.script.Result("Update", err)
}
func (r *faultyRepository) ListSeriesCataloguePage(ctx context.Context, cursor series.SeriesCatalogueCursor, limit int) (series.SeriesCataloguePage, error) {
	value, err := r.Repository.ListSeriesCataloguePage(ctx, cursor, limit)
	return value, r.script.Result("ListSeriesCataloguePage", err)
}
func (r *faultyRepository) ScanPrivateDataRedactionDue(ctx context.Context, before time.Time, cursor series.PrivateDataRedactionCursor, limit int) (series.PrivateDataRedactionScan, error) {
	return series.ScanPrivateDataRedactionDueFromSource(ctx, r, before, cursor, limit)
}
func (r *faultyRepository) EnsureSeriesCatalogueBootstrap(ctx context.Context, value *series.Series, receipt series.SeriesCatalogueBootstrapReceipt) (*series.Series, bool, error) {
	stored, created, err := r.Repository.EnsureSeriesCatalogueBootstrap(ctx, value, receipt)
	return stored, created, r.script.Result("EnsureSeriesCatalogueBootstrap", err)
}

type faultyPorts struct {
	seriestest.Spaces
	seriestest.Authority
	seriestest.Associations
	seriestest.Editions
	script *faulttest.Script
}

func (p *faultyPorts) VerifyTournamentSeriesSpace(ctx context.Context, id series.SpaceID) error {
	return p.script.Result("VerifyTournamentSeriesSpace", p.Spaces.VerifyTournamentSeriesSpace(ctx, id))
}
func (p *faultyPorts) IsPublicSpace(ctx context.Context, id series.SpaceID) (bool, error) {
	value, err := p.Spaces.IsPublicSpace(ctx, id)
	return value, p.script.Result("IsPublicSpace", err)
}
func (p *faultyPorts) Authorize(ctx context.Context, id series.SpaceID, actor string, capability series.Capability) error {
	return p.script.Result("Authorize", p.Authority.Authorize(ctx, id, actor, capability))
}
func (p *faultyPorts) OfficialAssociation(ctx context.Context, id series.SpaceID) (series.Association, error) {
	value, err := p.Associations.OfficialAssociation(ctx, id)
	return value, p.script.Result("OfficialAssociation", err)
}
func (p *faultyPorts) Eligibility(ctx context.Context, id series.SpaceID, edition series.EditionID, creator series.CreatorID) error {
	return p.script.Result("Eligibility", p.Editions.Eligibility(ctx, id, edition, creator))
}
func (p *faultyPorts) ConfirmedCapacity(ctx context.Context, id series.SpaceID, edition series.EditionID) (int, error) {
	value, err := p.Editions.ConfirmedCapacity(ctx, id, edition)
	return value, p.script.Result("ConfirmedCapacity", err)
}
func (p *faultyPorts) ApplicationPrivacyNotice(ctx context.Context, id series.SpaceID, version string) (series.PublicDocument, error) {
	value, err := p.Editions.ApplicationPrivacyNotice(ctx, id, version)
	return value, p.script.Result("ApplicationPrivacyNotice", err)
}
func (p *faultyPorts) CurrentApplicationPrivacyNotice(ctx context.Context, id series.SpaceID) (series.PublicDocument, error) {
	value, err := p.Editions.CurrentApplicationPrivacyNotice(ctx, id)
	return value, p.script.Result("CurrentApplicationPrivacyNotice", err)
}
func (p *faultyPorts) ParticipationRequirements(ctx context.Context, id series.SpaceID, edition series.EditionID, version string) (series.PublicDocument, error) {
	value, err := p.Editions.ParticipationRequirements(ctx, id, edition, version)
	return value, p.script.Result("ParticipationRequirements", err)
}

// TestEveryPortFailureReachesTheCaller runs a whole creator programme, from
// the bootstrap of its Series to the redaction of a withdrawn application, and
// fails each port call in turn. An outcome must never accompany the error.
func TestEveryPortFailureReachesTheCaller(t *testing.T) {
	t.Parallel()
	const space, creator = series.SpaceID("space"), series.CreatorID("creator")
	organiser, applicant := series.CallerContext{SubjectID: "organiser"}, series.CallerContext{SubjectID: string(creator)}
	calls := faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
		ctx, now := context.Background(), seriestest.Now
		clock := func() time.Time { return now }
		repository := &faultyRepository{seriesmemory.NewRepositoryWithClock(clock), script}
		ports := &faultyPorts{Spaces: seriestest.Spaces{Public: map[series.SpaceID]bool{space: true}},
			Editions: seriestest.Editions{Capacity: 1, TermsVersion: "terms-v1"}, script: script}
		service, err := series.NewService(repository, ports, ports, ports, ports, clock)
		if err != nil {
			return err
		}
		step := func(id string, run func(series.Command) (series.Outcome, error)) {
			if err != nil {
				return
			}
			command := creatorCommand(repository.Repository, space, id, creator)
			command.EditionID, command.TermsVersion = "edition", "terms-v1"
			var outcome series.Outcome
			if outcome, err = run(command); err != nil && outcome != (series.Outcome{}) {
				t.Errorf("%s returned %+v with error %v", id, outcome, err)
			}
		}
		if err = service.EnsureBootstrapCatalogue(ctx, catalogueBootstrapRequest("root", now)); err != nil {
			return err
		}
		if _, err = service.PublicCatalogue(ctx); err != nil {
			return err
		}
		if _, err = service.PublicBySlug(ctx, "series"); err != nil {
			return err
		}
		if _, err = service.CurrentApplicationPrivacyNotice(ctx, space); err != nil {
			return err
		}
		step("apply", func(c series.Command) (series.Outcome, error) {
			yes := true
			c.ExpectedVersion, c.ApplicationNoticeAccepted, c.ListingConsent, c.MetricsConsent = 0, true, &yes, &yes
			c.Private = series.PrivateData{Contact: "a@b.example", Motivation: "motivation", QualifierPlan: "plan"}
			c.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: 1}, {Type: series.MetricMonthlyViews, ExactValue: 2}}
			return service.Apply(ctx, applicant, space, c)
		})
		for _, state := range []series.ApplicationState{series.ApplicationUnderReview, series.ApplicationShortlisted, series.ApplicationApproved} {
			step(string(state), func(c series.Command) (series.Outcome, error) { return service.Review(ctx, organiser, space, c, state) })
		}
		step("invite", func(c series.Command) (series.Outcome, error) { return service.Invite(ctx, organiser, space, c) })
		step("accept", func(c series.Command) (series.Outcome, error) { return service.Accept(ctx, applicant, space, c) })
		step("confirm", func(c series.Command) (series.Outcome, error) { return service.Confirm(ctx, applicant, space, c) })
		if err != nil {
			return err
		}
		if _, err = service.Applicant(ctx, applicant, space, creator); err != nil {
			return err
		}
		if _, err = service.Reviewer(ctx, organiser, space, creator); err != nil {
			return err
		}
		if _, _, _, err = service.ReviewerQueue(ctx, organiser, space, "", 1); err != nil {
			return err
		}
		step("withdraw", func(c series.Command) (series.Outcome, error) { return service.Withdraw(ctx, applicant, space, c) })
		if err != nil {
			return err
		}
		now = now.Add(series.TerminalPrivateRetention)
		swept, err := service.SweepExpiredPrivateData(ctx, organiser, "", 10)
		if err == nil && swept.Redacted != 1 {
			t.Errorf("sweep = %+v", swept)
		}
		return err
	})
	if len(calls) < 35 {
		t.Errorf("the scenario made only %d port calls: %v", len(calls), calls)
	}
}

func TestCreationPortFailures(t *testing.T) {
	t.Parallel()
	organiser := series.CallerContext{SubjectID: "organiser"}
	for name, ensure := range map[string]func(*series.Service, series.CreateSeriesCommand) (series.Outcome, error){
		"create": func(s *series.Service, c series.CreateSeriesCommand) (series.Outcome, error) {
			return s.Create(context.Background(), organiser, c)
		},
		"ensure": func(s *series.Service, c series.CreateSeriesCommand) (series.Outcome, error) {
			return s.EnsureCatalogue(context.Background(), organiser, c)
		},
	} {
		faulttest.EveryCall(t, faulttest.Fail, func(script *faulttest.Script) error {
			repository := &faultyRepository{seriesmemory.NewRepository(), script}
			ports := &faultyPorts{script: script}
			service, err := series.NewService(repository, ports, ports, ports, ports, nil)
			if err != nil {
				return err
			}
			// The Series appears between the lookup and the insert.
			racing := &racingRepository{faultyRepository: repository}
			if name == "create" {
				if service, err = series.NewService(racing, ports, ports, ports, ports, nil); err != nil {
					return err
				}
			}
			outcome, err := ensure(service, seriestest.CreateCommand("space"))
			if err != nil {
				return err
			}
			if outcome.SeriesVersion != 1 || outcome.Replayed != (name == "create") {
				t.Errorf("%s = %+v", name, outcome)
			}
			return nil
		})
	}
	racing := &racingRepository{faultyRepository: &faultyRepository{seriesmemory.NewRepository(), &faulttest.Script{}}}
	ports := &faultyPorts{script: &faulttest.Script{}}
	service, err := series.NewService(racing, ports, ports, ports, ports, nil)
	if err != nil {
		t.Fatal(err)
	}
	command := seriestest.CreateCommand("space")
	command.CommandID = "another-command"
	if outcome, err := service.EnsureCatalogue(context.Background(), organiser, command); err != nil || !outcome.Replayed {
		t.Errorf("ensure of a concurrently created equal Series = %+v, %v", outcome, err)
	}
	if _, err := service.Create(context.Background(), organiser, series.CreateSeriesCommand{}); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("empty creation = %v", err)
	}
}

// racingRepository lets another worker's creation win just before Create.
type racingRepository struct{ *faultyRepository }

func (r *racingRepository) Create(ctx context.Context, value *series.Series) error {
	other, err := series.NewService(r.Repository, &seriestest.Spaces{}, &seriestest.Authority{}, &seriestest.Associations{}, &seriestest.Editions{}, nil)
	if err != nil {
		return err
	}
	if _, err = other.Create(ctx, series.CallerContext{SubjectID: "other-worker"}, seriestest.CreateCommand(value.SpaceID)); err != nil {
		return err
	}
	return r.faultyRepository.Create(ctx, value)
}
