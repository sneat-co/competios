package series_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestAuthenticatedCallerPreventsTakeoverAndContactLeakage(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	attack := creatorCommand(repository, "space", "takeover", creator)
	if _, err := service.UpdateDraft(ctx, series.CallerContext{SubjectID: "attacker"}, "space", attack); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("takeover = %v", err)
	}
	if _, err := service.Applicant(ctx, series.CallerContext{SubjectID: "attacker"}, "space", creator); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("contact read = %v", err)
	}
	applicant, err := service.Applicant(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creator)
	if err != nil || applicant.Contact == "" {
		t.Fatalf("own contact = (%+v, %v)", applicant, err)
	}
}

func TestMetricProvenanceCannotBeForged(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	report := creatorCommand(repository, "space", "forged", creator)
	report.Observation = series.MetricObservation{ChannelID: report.Profile.Primary.ID, Platform: report.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: 99, Source: series.MetricSourcePlatformAPI, ReportedAt: seriestest.Now, VerifiedAt: seriestest.Now, VerificationStatus: series.VerificationVerified, Provenance: series.MetricProvenance{EvidenceID: "forged"}}
	if _, err := service.ReportMetric(ctx, series.CallerContext{SubjectID: string(creator)}, "space", report); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("forged creator provenance = %v", err)
	}
	unsafe := report
	unsafe.CommandID = "unsafe-json-integer"
	unsafe.Observation = series.MetricObservation{ChannelID: unsafe.Profile.Primary.ID, Platform: unsafe.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: series.MaxMetricExactValue + 1, Source: series.MetricSourceCreatorReported, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationUnverified}
	if _, err := service.ReportMetric(ctx, series.CallerContext{SubjectID: string(creator)}, "space", unsafe); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("unsafe JSON metric integer = %v", err)
	}
	trusted := report
	trusted.CommandID = "trusted"
	trusted.Observation.Provenance.EvidenceID = "provider-receipt"
	if _, err := service.IngestMetric(ctx, series.CallerContext{SubjectID: "organiser"}, "space", trusted); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.Get(ctx, "space")
	got := stored.Applications[creator].Observations[0]
	if got.Provenance.RecordedBy != "organiser" || got.Provenance.EvidenceID != "provider-receipt" {
		t.Fatalf("bound provenance = %+v", got.Provenance)
	}
}

func TestCommitmentsAreEditionScopedWithImmutableHistory(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	prepareApproved(t, ctx, service, repository, "space", creator)
	for _, edition := range []series.EditionID{"season-1", "season-2"} {
		invite := creatorCommand(repository, "space", "invite-"+string(edition), creator)
		invite.EditionID, invite.TermsVersion = edition, "terms-v1"
		if _, err := service.Invite(ctx, series.CallerContext{SubjectID: "organiser"}, "space", invite); err != nil {
			t.Fatal(err)
		}
		accept := creatorCommand(repository, "space", "accept-"+string(edition), creator)
		accept.EditionID = edition
		if _, err := service.Accept(ctx, series.CallerContext{SubjectID: string(creator)}, "space", accept); err != nil {
			t.Fatal(err)
		}
		confirm := creatorCommand(repository, "space", "confirm-"+string(edition), creator)
		confirm.EditionID = edition
		if _, err := service.Confirm(ctx, series.CallerContext{SubjectID: string(creator)}, "space", confirm); err != nil {
			t.Fatal(err)
		}
	}
	stored, _ := repository.Get(ctx, "space")
	for _, edition := range []series.EditionID{"season-1", "season-2"} {
		commitment := stored.Applications[creator].Commitments[edition]
		if commitment.State != series.CommitmentConfirmed || len(commitment.History) != 3 {
			t.Fatalf("%s = %+v", edition, commitment)
		}
	}
}

func TestPublicMetricsExposeSafeProvenanceAndFreshness(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	consent := creatorCommand(repository, "space", "consent", creator)
	yes := true
	consent.ListingConsent, consent.MetricsConsent = &yes, &yes
	if _, err := service.SetConsents(ctx, series.CallerContext{SubjectID: string(creator)}, "space", consent); err != nil {
		t.Fatal(err)
	}
	metric := creatorCommand(repository, "space", "metric", creator)
	metric.Observation = series.MetricObservation{ChannelID: metric.Profile.Primary.ID, Platform: metric.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: 7, Source: series.MetricSourceCreatorReported, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationUnverified}
	if _, err := service.ReportMetric(ctx, series.CallerContext{SubjectID: string(creator)}, "space", metric); err != nil {
		t.Fatal(err)
	}
	public, err := service.PublicCatalogue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := public[0].Creators[0].Metrics[0]
	if got.Source != series.MetricSourceCreatorReported || got.VerificationStatus != series.VerificationUnverified || got.Freshness < 0 {
		t.Fatalf("public metric = %+v", got)
	}
}

func prepareApproved(t *testing.T, ctx context.Context, s *series.Service, r *seriesmemory.Repository, space series.SpaceID, creator series.CreatorID) {
	t.Helper()
	caller := series.CallerContext{SubjectID: string(creator)}
	if _, err := s.CreateDraft(ctx, caller, space, creatorCommand(r, space, "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(ctx, caller, space, creatorCommand(r, space, "submit", creator)); err != nil {
		t.Fatal(err)
	}
	for _, state := range []series.ApplicationState{series.ApplicationUnderReview, series.ApplicationApproved} {
		if _, err := s.Review(ctx, series.CallerContext{SubjectID: "organiser"}, space, creatorCommand(r, space, "review-"+string(state), creator), state); err != nil {
			t.Fatal(err)
		}
	}
}
func testService(t *testing.T, space series.SpaceID) (context.Context, *series.Service, *seriesmemory.Repository) {
	t.Helper()
	r := seriesmemory.NewRepository()
	s, err := series.NewService(r, &seriestest.Spaces{Public: map[series.SpaceID]bool{space: true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	return context.Background(), s, r
}
func creatorCommand(r *seriesmemory.Repository, space series.SpaceID, id string, creator series.CreatorID) series.Command {
	return seriestest.CreatorCommand(id, version(r, space), creator)
}
func version(r *seriesmemory.Repository, space series.SpaceID) int64 {
	v, e := r.Get(context.Background(), space)
	if e != nil {
		panic(e)
	}
	return v.Version
}
