package series_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestApplySubmitsBrowserDraftAtomicallyAndReplays(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	command := creatorCommand(repository, "space", "application-submit", creator)
	command.ExpectedVersion = 0
	command.EditionID = "season-1"
	command.Private.Motivation = "I want to bring my community into the cup."
	command.Private.QualifierPlan = "I will run a public Competios qualifier."
	command.ApplicationNoticeAccepted = true
	listing, metrics := true, false
	command.ListingConsent, command.MetricsConsent = &listing, &metrics
	command.InitialMetrics = []series.InitialMetric{{Type: series.MetricSubscribers, ExactValue: 1200}, {Type: series.MetricMonthlyViews, ExactValue: 4500}}

	first, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command)
	if err != nil || first.State != series.ApplicationSubmitted || first.SeriesVersion != 2 {
		t.Fatalf("first apply = %+v, %v", first, err)
	}
	replay, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command)
	if err != nil || !replay.Replayed || replay.SeriesVersion != first.SeriesVersion {
		t.Fatalf("replay apply = %+v, %v", replay, err)
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	application := stored.Applications[creator]
	if application.State != series.ApplicationSubmitted || application.SubmittedForEdition != "season-1" || application.ApplicationNoticeVersion != "application-privacy-v1" ||
		!application.PublicListingConsent || application.PublicMetricsConsent || application.Private.Motivation != command.Private.Motivation ||
		len(application.Observations) != 2 || application.Observations[0].ChannelID != command.Profile.Primary.ID || application.Observations[0].Platform != command.Profile.Primary.Platform || application.Observations[0].Source != series.MetricSourceCreatorReported || application.Observations[0].VerificationStatus != series.VerificationUnverified || application.Observations[0].Provenance.RecordedBy != string(creator) || len(application.Audit) != 1 || len(stored.Commands) != 2 {
		t.Fatalf("stored application = %+v; commands=%d", application, len(stored.Commands))
	}
	changed := command
	changed.InitialMetrics = append([]series.InitialMetric(nil), command.InitialMetrics...)
	changed.InitialMetrics[0].ExactValue++
	if _, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", changed); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("changed metric replay = %v", err)
	}

	duplicate := command
	duplicate.CommandID = "second-application"
	if _, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", duplicate); !errors.Is(err, series.ErrApplicationExists) {
		t.Fatalf("duplicate application = %v", err)
	}
}

func TestApplySerializesDifferentCreatorsWithoutAggregateVersionContention(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creators := []series.CreatorID{"creator-a", "creator-b"}
	errorsByCreator := make([]error, len(creators))
	start := make(chan struct{})
	var wait sync.WaitGroup
	for index, creator := range creators {
		wait.Add(1)
		go func() {
			defer wait.Done()
			command := seriestest.CreatorCommand("apply-"+string(creator), 0, creator)
			command.EditionID = "season-1"
			command.Private.Motivation = "A concrete motivation"
			command.Private.QualifierPlan = "A concrete qualifier plan"
			command.ApplicationNoticeAccepted = true
			listing, metrics := false, false
			command.ListingConsent, command.MetricsConsent = &listing, &metrics
			command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: 22}, {Type: series.MetricMonthlyViews, ExactValue: 33}}
			<-start
			_, errorsByCreator[index] = service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command)
		}()
	}
	close(start)
	wait.Wait()
	for index, err := range errorsByCreator {
		if err != nil {
			t.Fatalf("creator %s Apply() = %v", creators[index], err)
		}
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil || stored.Version != 3 || len(stored.Applications) != len(creators) || len(stored.Commands) != 3 {
		t.Fatalf("concurrent applications = %+v, %v", stored, err)
	}
}

func TestApplyRejectsUnboundedOrPrematureParticipationInputWithoutMutation(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	base := creatorCommand(repository, "space", "application-submit", "creator")
	base.ExpectedVersion = 0
	base.EditionID = "season-1"
	base.Private.Motivation = "A concrete motivation"
	base.Private.QualifierPlan = "A concrete qualifier plan"
	base.ApplicationNoticeAccepted = true
	no, yes := false, true
	base.ListingConsent, base.MetricsConsent = &no, &yes
	base.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: 1}, {Type: series.MetricMonthlyViews, ExactValue: 2}}

	tests := map[string]func(*series.Command){
		"notice not accepted":    func(command *series.Command) { command.ApplicationNoticeAccepted = false },
		"unknown notice version": func(command *series.Command) { command.ApplicationNoticeVersion = "application-privacy-v2" },
		"missing motivation":     func(command *series.Command) { command.Private.Motivation = "" },
		"missing plan":           func(command *series.Command) { command.Private.QualifierPlan = "" },
		"oversized contact": func(command *series.Command) {
			command.Private.Contact = strings.Repeat("x", series.MaxCreatorContactBytes+1)
		},
		"credentialed URL": func(command *series.Command) {
			command.Profile.Primary.URL = "https://user:password@example.test/channel"
		},
		"fragment channel URL": func(command *series.Command) {
			command.Profile.Primary.URL = "https://example.test/channel#private"
		},
		"duplicate metric type": func(command *series.Command) {
			command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: 1}, {Type: series.MetricFollowers, ExactValue: 2}}
		},
		"unknown metric type": func(command *series.Command) {
			command.InitialMetrics = []series.InitialMetric{{Type: "impressions", ExactValue: 1}, {Type: series.MetricMonthlyViews, ExactValue: 2}}
		},
		"negative metric": func(command *series.Command) {
			command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: -1}, {Type: series.MetricMonthlyViews, ExactValue: 2}}
		},
		"metric exceeds exact JSON range": func(command *series.Command) {
			command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: series.MaxMetricExactValue + 1}, {Type: series.MetricMonthlyViews, ExactValue: 2}}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			command := base
			mutate(&command)
			if _, err := service.Apply(ctx, series.CallerContext{SubjectID: "creator"}, "space", command); !errors.Is(err, series.ErrInvalidCommand) {
				t.Fatalf("Apply() = %v", err)
			}
			stored, err := repository.Get(ctx, "space")
			if err != nil || stored.Version != 1 || len(stored.Applications) != 0 || len(stored.Commands) != 1 {
				t.Fatalf("rejected submit mutated aggregate: %+v, %v", stored, err)
			}
		})
	}
}

func TestApplyInitialMetricsAreConsentGatedInPublicMomentum(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	apply := func(creator series.CreatorID, commandID string, metricsConsent bool, audience, views int64) {
		command := creatorCommand(repository, "space", commandID, creator)
		command.ExpectedVersion, command.EditionID = 0, "season-1"
		command.Private.Motivation, command.Private.QualifierPlan = "A concrete motivation", "A concrete qualifier plan"
		command.ApplicationNoticeAccepted = true
		listing := true
		command.ListingConsent, command.MetricsConsent = &listing, &metricsConsent
		command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: audience}, {Type: series.MetricMonthlyViews, ExactValue: views}}
		if _, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command); err != nil {
			t.Fatalf("apply %s = %v", creator, err)
		}
	}
	apply("private-metrics", "submit-private-metrics", false, 100, 1000)
	apply("public-metrics", "submit-public-metrics", true, 200, 2000)

	projection, err := service.PublicBySlug(ctx, "community-cup")
	if err != nil {
		t.Fatal(err)
	}
	if projection.Momentum.UniqueCreators != 2 || projection.Momentum.SubscribersFollowers != 200 || projection.Momentum.MonthlyViews != 2000 {
		t.Fatalf("consent-gated aggregate = %+v", projection.Momentum)
	}
	metricsByCreator := make(map[string]int, len(projection.Creators))
	for _, creator := range projection.Creators {
		metricsByCreator[creator.DisplayName] = len(creator.Metrics)
	}
	if len(projection.Creators) != 2 || metricsByCreator["Creator private-metrics"] != 0 || metricsByCreator["Creator public-metrics"] != 2 {
		t.Fatalf("unexpected public creator list = %+v", projection.Creators)
	}
}

func TestPublicMomentumSaturatesAtExactJSONIntegerLimit(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	for index, value := range []int64{series.MaxMetricExactValue, 1} {
		creator := series.CreatorID(fmt.Sprintf("creator-%d", index))
		command := creatorCommand(repository, "space", fmt.Sprintf("submit-%d", index), creator)
		command.ExpectedVersion, command.EditionID = 0, "season-1"
		command.Private.Motivation, command.Private.QualifierPlan = "A concrete motivation", "A concrete qualifier plan"
		command.ApplicationNoticeAccepted = true
		listing, metrics := true, true
		command.ListingConsent, command.MetricsConsent = &listing, &metrics
		command.InitialMetrics = []series.InitialMetric{{Type: series.MetricFollowers, ExactValue: value}, {Type: series.MetricMonthlyViews, ExactValue: value}}
		if _, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command); err != nil {
			t.Fatalf("apply %s = %v", creator, err)
		}
	}
	projection, err := service.PublicBySlug(ctx, "community-cup")
	if err != nil {
		t.Fatal(err)
	}
	if projection.Momentum.SubscribersFollowers != series.MaxMetricExactValue || projection.Momentum.MonthlyViews != series.MaxMetricExactValue {
		t.Fatalf("unsafe public momentum total = %+v", projection.Momentum)
	}
}

func TestApplyInitialMetricReplayDoesNotFingerprintOrRefreshObservationTime(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	observedAt := seriestest.Now
	service, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}}, &seriestest.Editions{Capacity: 2}, func() time.Time { return observedAt })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	command := seriestest.CreatorCommand("initial-metrics-retry", 0, creator)
	command.EditionID = "season-1"
	command.Private.Motivation, command.Private.QualifierPlan = "A concrete motivation", "A concrete qualifier plan"
	command.ApplicationNoticeAccepted = true
	listing, metrics := false, false
	command.ListingConsent, command.MetricsConsent = &listing, &metrics
	command.InitialMetrics = []series.InitialMetric{{Type: series.MetricSubscribers, ExactValue: 12}, {Type: series.MetricMonthlyViews, ExactValue: 34}}
	first, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command)
	if err != nil {
		t.Fatal(err)
	}
	observedAt = observedAt.Add(time.Hour)
	replay, err := service.Apply(ctx, series.CallerContext{SubjectID: string(creator)}, "space", command)
	if err != nil || !replay.Replayed || replay.SeriesVersion != first.SeriesVersion {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil || len(stored.Applications[creator].Observations) != 2 || !stored.Applications[creator].Observations[0].ReportedAt.Equal(seriestest.Now) {
		t.Fatalf("replay refreshed initial observation = %+v, %v", stored.Applications[creator].Observations, err)
	}
}
