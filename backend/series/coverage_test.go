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

func TestCreateIsGloballyUniqueAndCommandsFailClosed(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	service, err := series.NewService(repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space-a": true, "space-b": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	create := seriestest.CreateCommand("space-a")
	if first, err := service.Create(ctx, organiser, create); err != nil || first.SeriesVersion != 1 {
		t.Fatalf("first create = (%+v, %v)", first, err)
	}
	if replay, err := service.Create(ctx, organiser, create); err != nil || !replay.Replayed || replay.SeriesVersion != 1 {
		t.Fatalf("create replay = (%+v, %v)", replay, err)
	}
	conflict := create
	conflict.Name = "Changed Cup"
	if _, err := service.Create(ctx, organiser, conflict); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("conflicting create replay = %v", err)
	}
	other := seriestest.CreateCommand("space-b")
	other.CommandID = "create-other-series"
	if _, err := service.Create(ctx, organiser, other); !errors.Is(err, series.ErrSeriesSlugTaken) {
		t.Fatalf("global slug collision = %v", err)
	}

	creator := series.CreatorID("creator")
	draft := creatorCommand(repository, "space-a", "draft", creator)
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space-a", draft); err != nil {
		t.Fatal(err)
	}
	stale := creatorCommand(repository, "space-a", "stale-update", creator)
	stale.ExpectedVersion--
	if _, err := service.UpdateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space-a", stale); !errors.Is(err, series.ErrStaleVersion) {
		t.Fatalf("stale draft update = %v", err)
	}
}

func TestEnsureCatalogueConvergesAcrossAuthorisedRootCommands(t *testing.T) {
	ctx, service, _ := testService(t, "space")
	caller := series.CallerContext{SubjectID: "organiser"}
	create := seriestest.CreateCommand("space")
	if outcome, err := service.EnsureCatalogue(ctx, caller, create); err != nil || outcome.Replayed {
		t.Fatalf("first ensure = (%+v, %v)", outcome, err)
	}
	second := create
	second.CommandID = "different-authorised-root"
	if outcome, err := service.EnsureCatalogue(ctx, caller, second); err != nil || !outcome.Replayed || outcome.SeriesVersion != 1 {
		t.Fatalf("equal different-root ensure = (%+v, %v)", outcome, err)
	}
	second.Name = "Conflicting catalogue"
	if _, err := service.EnsureCatalogue(ctx, caller, second); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("different stable payload = %v", err)
	}
}

func TestPublicCatalogueUsesConsentModerationAndSafeAggregate(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	service, err := series.NewService(repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true, "private-space": false}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{"space": true}},
		&seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	private := seriestest.CreateCommand("private-space")
	private.CommandID, private.Slug, private.Name = "create-private", "private-cup", "Private Cup"
	if _, err := service.Create(ctx, organiser, private); err != nil {
		t.Fatal(err)
	}
	visible := series.CreatorID("visible")
	hidden := series.CreatorID("hidden")
	for _, creator := range []series.CreatorID{visible, hidden} {
		caller := series.CallerContext{SubjectID: string(creator)}
		if _, err := service.CreateDraft(ctx, caller, "space", creatorCommand(repository, "space", "draft-"+string(creator), creator)); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Submit(ctx, caller, "space", creatorCommand(repository, "space", "submit-"+string(creator), creator)); err != nil {
			t.Fatal(err)
		}
		yes := true
		consent := creatorCommand(repository, "space", "consent-"+string(creator), creator)
		consent.ListingConsent, consent.MetricsConsent = &yes, &yes
		if _, err := service.SetConsents(ctx, caller, "space", consent); err != nil {
			t.Fatal(err)
		}
		metric := creatorCommand(repository, "space", "metric-"+string(creator), creator)
		metric.Observation = series.MetricObservation{ChannelID: metric.Profile.Primary.ID, Platform: metric.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: 11, Source: series.MetricSourceCreatorReported, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationUnverified}
		if _, err := service.ReportMetric(ctx, caller, "space", metric); err != nil {
			t.Fatal(err)
		}
	}
	hide := creatorCommand(repository, "space", "hide-hidden", hidden)
	if _, err := service.HidePublicListing(ctx, organiser, "space", hide, true); err != nil {
		t.Fatal(err)
	}
	public, err := service.PublicCatalogue(ctx)
	if err != nil || len(public) != 1 {
		t.Fatalf("catalogue = (%+v, %v)", public, err)
	}
	got := public[0]
	if !got.Official || len(got.Creators) != 1 || got.Creators[0].DisplayName != "Creator visible" {
		t.Fatalf("public creators = %+v", got)
	}
	if got.Momentum.UniqueCreators != 1 || got.Momentum.SubscribersFollowers != 11 || got.Momentum.ByRegion["IE"] != 1 || got.Momentum.ByPlatform["youtube"] != 1 {
		t.Fatalf("public aggregate = %+v", got.Momentum)
	}
	if got.Momentum.Receipt.SeriesSpaceID != "space" || got.Momentum.Receipt.SourceVersion < 1 {
		t.Fatalf("aggregate receipt = %+v", got.Momentum.Receipt)
	}
}

func TestInvitationsRespectEditionCapacityAndTerminalLifecycle(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	service, err := series.NewService(repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 1, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	first, second := series.CreatorID("first"), series.CreatorID("second")
	for _, creator := range []series.CreatorID{first, second} {
		prepareApprovedWithIDs(t, ctx, service, repository, "space", creator)
		invite := creatorCommand(repository, "space", "invite-"+string(creator), creator)
		invite.EditionID, invite.TermsVersion = "edition", "terms-v1"
		if _, err := service.Invite(ctx, organiser, "space", invite); err != nil {
			t.Fatal(err)
		}
		accept := creatorCommand(repository, "space", "accept-"+string(creator), creator)
		accept.EditionID = "edition"
		if _, err := service.Accept(ctx, series.CallerContext{SubjectID: string(creator)}, "space", accept); err != nil {
			t.Fatal(err)
		}
	}
	confirmFirst := creatorCommand(repository, "space", "confirm-first", first)
	confirmFirst.EditionID = "edition"
	if _, err := service.Confirm(ctx, series.CallerContext{SubjectID: string(first)}, "space", confirmFirst); err != nil {
		t.Fatal(err)
	}
	confirmSecond := creatorCommand(repository, "space", "confirm-second", second)
	confirmSecond.EditionID = "edition"
	if _, err := service.Confirm(ctx, series.CallerContext{SubjectID: string(second)}, "space", confirmSecond); !errors.Is(err, series.ErrCapacityReached) {
		t.Fatalf("capacity overrun = %v", err)
	}
	withdraw := creatorCommand(repository, "space", "withdraw-first", first)
	if _, err := service.Withdraw(ctx, series.CallerContext{SubjectID: string(first)}, "space", withdraw); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	app := stored.Applications[first]
	if app.State != series.ApplicationWithdrawn || app.Commitments["edition"].State != series.CommitmentWithdrawn || app.TerminalAt.IsZero() {
		t.Fatalf("withdrawn commitment = %+v", app)
	}
	if _, err := service.SetPublicProfile(ctx, series.CallerContext{SubjectID: string(first)}, "space", creatorCommand(repository, "space", "terminal-profile", first)); !errors.Is(err, series.ErrInvalidTransition) {
		t.Fatalf("terminal profile change = %v", err)
	}
}

func TestCommitmentCorrectionsAndReviewerAuthorization(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	prepareApproved(t, ctx, service, repository, "space", creator)
	invite := creatorCommand(repository, "space", "invite", creator)
	invite.EditionID, invite.TermsVersion = "edition", "terms-v1"
	if _, err := service.Invite(ctx, organiser, "space", invite); err != nil {
		t.Fatal(err)
	}
	correct := creatorCommand(repository, "space", "correct", creator)
	correct.EditionID, correct.Reason = "edition", "duplicate invitation"
	if outcome, err := service.RevokeOrCorrect(ctx, organiser, "space", correct, true); err != nil || outcome.Commitment != series.CommitmentCorrected {
		t.Fatalf("correct = (%+v, %v)", outcome, err)
	}
	if _, err := service.RevokeOrCorrect(ctx, organiser, "space", creatorCommand(repository, "space", "recorrect", creator), true); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("missing correction reason = %v", err)
	}
	stored, _ := repository.Get(ctx, "space")
	commitment := stored.Applications[creator].Commitments["edition"]
	if commitment.State != series.CommitmentCorrected || len(commitment.History) != 2 || commitment.History[1].ReasonDigest == "" {
		t.Fatalf("correction history = %+v", commitment)
	}
	if _, err := service.Reviewer(ctx, series.CallerContext{SubjectID: ""}, "space", creator); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("anonymous reviewer = %v", err)
	}
}

// A settled commitment has no further transition: revoking one would store a
// history that every bound read of the application then rejects as corrupt.
func TestSettledCommitmentsCannotBeRevoked(t *testing.T) {
	t.Parallel()
	for name, settle := range map[string]programmeCall{
		"declined":  asApplicant((*series.Service).DeclineInvite),
		"withdrawn": asApplicant((*series.Service).Withdraw),
	} {
		p := programmeAt(t, "invited")
		if _, err := settle(p, p.command("settle")); err != nil {
			t.Fatal(err)
		}
		if outcome, err := revoke(p, p.command("revoke")); !errors.Is(err, series.ErrInvalidTransition) {
			t.Errorf("%s: revoke = %+v, %v", name, outcome, err)
		}
		stored, err := p.repository.Get(context.Background(), programmeSpace)
		if err != nil {
			t.Fatal(err)
		}
		if bound, err := series.ValidateBoundCreatorApplication(stored, programmeCreator, "edition"); err != nil || string(bound.Commitment.State) != name {
			t.Errorf("%s: bound application = %+v, %v", name, bound.Commitment, err)
		}
	}
}

func TestDraftLifecycleRejectsInvalidChangesAndDeclinedInvitationIsAudited(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	caller := series.CallerContext{SubjectID: string(creator)}
	if _, err := service.CreateDraft(ctx, caller, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	invalid := creatorCommand(repository, "space", "invalid-draft", creator)
	invalid.Profile.Primary.URL = "http://not-secure.example/creator"
	if _, err := service.UpdateDraft(ctx, caller, "space", invalid); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("invalid draft profile = %v", err)
	}
	updated := creatorCommand(repository, "space", "update-draft", creator)
	updated.Profile.DisplayName = "Updated creator"
	if _, err := service.UpdateDraft(ctx, caller, "space", updated); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(ctx, caller, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateDraft(ctx, caller, "space", creatorCommand(repository, "space", "update-after-submit", creator)); !errors.Is(err, series.ErrInvalidTransition) {
		t.Fatalf("draft update after submit = %v", err)
	}
	if _, err := service.SetConsents(ctx, caller, "space", creatorCommand(repository, "space", "empty-consent", creator)); !errors.Is(err, series.ErrInvalidTransition) {
		t.Fatalf("empty consent update = %v", err)
	}

	if _, err := service.Review(ctx, organiser, "space", creatorCommand(repository, "space", "under-review", creator), series.ApplicationUnderReview); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Review(ctx, organiser, "space", creatorCommand(repository, "space", "approve", creator), series.ApplicationApproved); err != nil {
		t.Fatal(err)
	}
	invite := creatorCommand(repository, "space", "invite", creator)
	invite.EditionID, invite.TermsVersion = "edition", "terms-v1"
	if _, err := service.Invite(ctx, organiser, "space", invite); err != nil {
		t.Fatal(err)
	}
	decline := creatorCommand(repository, "space", "decline-invite", creator)
	decline.EditionID = "edition"
	if outcome, err := service.DeclineInvite(ctx, caller, "space", decline); err != nil || outcome.Commitment != series.CommitmentDeclined {
		t.Fatalf("decline invitation = (%+v, %v)", outcome, err)
	}
	stored, _ := repository.Get(ctx, "space")
	commitment := stored.Applications[creator].Commitments["edition"]
	if commitment.State != series.CommitmentDeclined || len(commitment.History) != 2 || commitment.History[1].ActorID != string(creator) {
		t.Fatalf("declined invitation history = %+v", commitment)
	}
}

func TestReviewAndMetricsFailClosedForUnauthorizedOrMalformedInput(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	creatorCaller := series.CallerContext{SubjectID: string(creator)}
	if _, err := service.CreateDraft(ctx, creatorCaller, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(ctx, creatorCaller, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	missingReason := creatorCommand(repository, "space", "decline-without-reason", creator)
	if _, err := service.Review(ctx, organiser, "space", missingReason, series.ApplicationDeclined); !errors.Is(err, series.ErrInvalidTransition) {
		t.Fatalf("decline without reason = %v", err)
	}
	if _, err := service.Review(ctx, organiser, "space", creatorCommand(repository, "space", "unsupported-review", creator), series.ApplicationDraft); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("unsupported review state = %v", err)
	}
	badCreatorMetric := creatorCommand(repository, "space", "bad-creator-metric", creator)
	badCreatorMetric.Observation = series.MetricObservation{ChannelID: badCreatorMetric.Profile.Primary.ID, Platform: badCreatorMetric.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: 1, Source: series.MetricSourceCreatorReported, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationVerified, VerifiedAt: seriestest.Now}
	if _, err := service.ReportMetric(ctx, creatorCaller, "space", badCreatorMetric); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("verified creator metric = %v", err)
	}
	badTrustedMetric := creatorCommand(repository, "space", "bad-trusted-metric", creator)
	badTrustedMetric.Observation = series.MetricObservation{ChannelID: badTrustedMetric.Profile.Primary.ID, Platform: badTrustedMetric.Profile.Primary.Platform, Type: series.MetricFollowers, ExactValue: 1, Source: series.MetricSourcePlatformAPI, ReportedAt: seriestest.Now, VerificationStatus: series.VerificationVerified, Provenance: series.MetricProvenance{EvidenceID: "receipt"}}
	if _, err := service.IngestMetric(ctx, organiser, "space", badTrustedMetric); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("unverified trusted timestamp = %v", err)
	}
	denied := errors.New("review permission removed")
	deniedService, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{"former-reviewer": {series.CapabilityReview: denied}}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deniedService.Reviewer(ctx, series.CallerContext{SubjectID: "former-reviewer"}, "space", creator); !errors.Is(err, denied) {
		t.Fatalf("revoked reviewer = %v", err)
	}
}

func TestServicePortsAndPublicCatalogueFailClosed(t *testing.T) {
	ctx := context.Background()
	if _, err := series.NewService(nil, nil, nil, nil, nil, nil); !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("missing ports = %v", err)
	}
	verifyErr := errors.New("not a series-enabled space")
	blockedSpaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}, VerifyErr: verifyErr}
	service, err := series.NewService(seriesmemory.NewRepository(), blockedSpaces, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); !errors.Is(err, verifyErr) {
		t.Fatalf("unverified space create = %v", err)
	}
	if _, err := service.Create(ctx, series.CallerContext{}, seriestest.CreateCommand("space")); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("anonymous create = %v", err)
	}

	repository := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}
	associations := &seriestest.Associations{Official: map[series.SpaceID]bool{}}
	denied := errors.New("cannot manage")
	authority := &seriestest.Authority{Denied: map[string]map[series.Capability]error{"blocked": {series.CapabilityManageSeries: denied}}}
	service, err = series.NewService(repository, spaces, authority, associations, &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "blocked"}, seriestest.CreateCommand("space")); !errors.Is(err, denied) {
		t.Fatalf("blocked create = %v", err)
	}
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	spaces.VerifyErr = errors.New("catalogue visibility unavailable")
	if _, err := service.PublicCatalogue(ctx); !errors.Is(err, spaces.VerifyErr) {
		t.Fatalf("catalogue visibility failure = %v", err)
	}
	spaces.VerifyErr = nil
	associations.Err = errors.New("association lookup unavailable")
	if _, err := service.PublicCatalogue(ctx); !errors.Is(err, associations.Err) {
		t.Fatalf("catalogue association failure = %v", err)
	}
}

func TestProfileAndConfirmationPreflightPreserveCreatorData(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	spaces := &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}
	authority := &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}
	editions := &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}
	service, err := series.NewService(repository, spaces, authority, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, editions, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	creator := series.CreatorID("creator")
	creatorCaller := series.CallerContext{SubjectID: string(creator)}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateDraft(ctx, creatorCaller, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	profile := creatorCommand(repository, "space", "set-profile", creator)
	profile.Profile.DisplayName, profile.Private.Contact = "Creator public name", "must-not-change@example.test"
	if _, err := service.SetPublicProfile(ctx, creatorCaller, "space", profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.Get(ctx, "space")
	if got := stored.Applications[creator]; got.Profile.DisplayName != "Creator public name" || got.Private.Contact != "private@example.test" {
		t.Fatalf("profile update leaked into private data = %+v", got)
	}
	if _, err := service.Submit(ctx, creatorCaller, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Review(ctx, organiser, "space", creatorCommand(repository, "space", "under-review", creator), series.ApplicationUnderReview); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Review(ctx, organiser, "space", creatorCommand(repository, "space", "approved", creator), series.ApplicationApproved); err != nil {
		t.Fatal(err)
	}
	invite := creatorCommand(repository, "space", "invite", creator)
	invite.EditionID, invite.TermsVersion = "edition", "terms-v1"
	if _, err := service.Invite(ctx, organiser, "space", invite); err != nil {
		t.Fatal(err)
	}
	accept := creatorCommand(repository, "space", "accept", creator)
	accept.EditionID = "edition"
	if _, err := service.Accept(ctx, creatorCaller, "space", accept); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("edition eligibility revoked")
	editions.Denied = denied
	confirm := creatorCommand(repository, "space", "confirm-denied", creator)
	confirm.EditionID = "edition"
	if _, err := service.Confirm(ctx, creatorCaller, "space", confirm); !errors.Is(err, denied) {
		t.Fatalf("eligibility preflight = %v", err)
	}
	editions.Denied = nil
	editions.Capacity = 0
	confirm.CommandID = "confirm-invalid-capacity"
	confirm.ExpectedVersion = version(repository, "space")
	if _, err := service.Confirm(ctx, creatorCaller, "space", confirm); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("zero edition capacity = %v", err)
	}
}

func TestInviteRequiresResolvableEditionTermsWithoutMutation(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	editions := &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		editions,
		func() time.Time { return seriestest.Now },
	)
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	creator := series.CreatorID("creator")
	if _, err = service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	prepareApproved(t, ctx, service, repository, "space", creator)
	before, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	invite := creatorCommand(repository, "space", "invite-unknown-terms", creator)
	invite.EditionID, invite.TermsVersion = "edition", "terms-v2"
	if _, err = service.Invite(ctx, organiser, "space", invite); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("unknown participation terms = %v", err)
	}
	after, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version || len(after.Applications[creator].Commitments) != 0 {
		t.Fatalf("failed invitation mutated aggregate: before=%d after=%d commitments=%+v", before.Version, after.Version, after.Applications[creator].Commitments)
	}

	lookupFailure := errors.New("participation terms registry unavailable")
	editions.TermsErr = lookupFailure
	invite.CommandID, invite.TermsVersion = "invite-lookup-failure", "terms-v1"
	if _, err = service.Invite(ctx, organiser, "space", invite); !errors.Is(err, lookupFailure) {
		t.Fatalf("terms lookup failure = %v", err)
	}
}

func TestInviteReplaySurvivesTermsResolverOutageAndAcceptanceStillFailsClosed(t *testing.T) {
	ctx := context.Background()
	repository := seriesmemory.NewRepository()
	editions := &seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"}
	service, err := series.NewService(repository, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, editions, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser, creator := series.CallerContext{SubjectID: "organiser"}, series.CreatorID("creator")
	if _, err = service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	prepareApproved(t, ctx, service, repository, "space", creator)
	invite := creatorCommand(repository, "space", "invite-replay", creator)
	invite.EditionID, invite.TermsVersion = "edition", "terms-v1"
	first, err := service.Invite(ctx, organiser, "space", invite)
	if err != nil || first.Replayed {
		t.Fatalf("first invite = %+v, %v", first, err)
	}
	before, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	editions.TermsErr = errors.New("terms resolver unavailable")
	replay, err := service.Invite(ctx, organiser, "space", invite)
	if err != nil || !replay.Replayed || replay.SeriesVersion != first.SeriesVersion {
		t.Fatalf("invite replay during outage = %+v, %v", replay, err)
	}
	conflict := invite
	conflict.TermsVersion = "terms-v2"
	if _, err = service.Invite(ctx, organiser, "space", conflict); !errors.Is(err, series.ErrCommandConflict) {
		t.Fatalf("changed invite replay = %v", err)
	}
	after, err := repository.Get(ctx, "space")
	if err != nil || after.Version != before.Version || after.Applications[creator].Commitments["edition"].State != series.CommitmentInvited {
		t.Fatalf("replay/outage mutated invitation: before=%+v after=%+v err=%v", before, after, err)
	}
	accept := creatorCommand(repository, "space", "accept-without-document", creator)
	accept.EditionID = "edition"
	if _, err = service.Accept(ctx, series.CallerContext{SubjectID: string(creator)}, "space", accept); !errors.Is(err, editions.TermsErr) {
		t.Fatalf("accept with unresolvable exact document = %v", err)
	}
	afterAccept, err := repository.Get(ctx, "space")
	if err != nil || afterAccept.Version != before.Version || afterAccept.Applications[creator].Commitments["edition"].State != series.CommitmentInvited {
		t.Fatalf("failed acceptance mutated invitation: %+v, %v", afterAccept, err)
	}
}

func TestCloneRejectsNilAndDeepCopiesSeries(t *testing.T) {
	if _, err := series.Clone(nil); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("nil clone = %v", err)
	}
	original := &series.Series{SpaceID: "space", Slug: "cup", Name: "Cup", Visibility: series.VisibilityPublic, ConfirmedCapacity: 1, Version: 1, Applications: map[series.CreatorID]series.CreatorApplication{"creator": {CreatorID: "creator", Private: series.PrivateData{Contact: "private@example.test"}}}, Commands: map[series.CommandID]series.CommandReceipt{}}
	clone, err := series.Clone(original)
	if err != nil {
		t.Fatal(err)
	}
	clone.Applications["creator"] = series.CreatorApplication{CreatorID: "creator", Private: series.PrivateData{Contact: "changed@example.test"}}
	if original.Applications["creator"].Private.Contact != "private@example.test" {
		t.Fatalf("clone alias mutated original: %+v", original)
	}
}

func TestRetentionSweepRejectsUnsafeInputsAndHandlesStaleTargets(t *testing.T) {
	ctx := context.Background()
	base := seriesmemory.NewRepository()
	service, err := series.NewService(base, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 1, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.SweepExpiredPrivateData(ctx, organiser, "", 0); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("zero sweep limit = %v", err)
	}
	if _, err := service.SweepExpiredPrivateData(ctx, organiser, "", series.MaxPrivateDataRedactionSweepTargets+1); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("oversized sweep limit = %v", err)
	}
	if _, err := service.SweepExpiredPrivateData(ctx, series.CallerContext{}, "", 1); !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("anonymous sweep = %v", err)
	}

	listingFailure := errors.New("retention index unavailable")
	failing := &scriptedRedactionRepository{Repository: base, listErr: listingFailure}
	service, err = series.NewService(failing, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 1, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SweepExpiredPrivateData(ctx, organiser, "", 1); !errors.Is(err, listingFailure) {
		t.Fatalf("listing failure = %v", err)
	}

	for _, target := range []series.PrivateDataRedactionTarget{
		{SpaceID: "", CreatorID: "creator", ExpectedVersion: 1},
		{SpaceID: "missing", CreatorID: "creator", ExpectedVersion: 1},
	} {
		scripted := &scriptedRedactionRepository{Repository: base, targets: []series.PrivateDataRedactionTarget{target}}
		sweepService, err := series.NewService(scripted, &seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}}, &seriestest.Authority{Denied: map[string]map[series.Capability]error{}}, &seriestest.Associations{Official: map[series.SpaceID]bool{}}, &seriestest.Editions{Capacity: 1, TermsVersion: "terms-v1"}, func() time.Time { return seriestest.Now })
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := sweepService.SweepExpiredPrivateData(ctx, organiser, "", 1)
		if target.SpaceID == "" {
			if !errors.Is(err, series.ErrInvalidSeries) {
				t.Fatalf("invalid target = %v", err)
			}
			continue
		}
		if err != nil || outcome.Scanned != 1 || outcome.Stale != 1 {
			t.Fatalf("missing target = (%+v, %v)", outcome, err)
		}
	}
}

type scriptedRedactionRepository struct {
	series.Repository
	targets []series.PrivateDataRedactionTarget
	listErr error
}

func (r *scriptedRedactionRepository) ScanPrivateDataRedactionDue(context.Context, time.Time, series.PrivateDataRedactionCursor, int) (series.PrivateDataRedactionScan, error) {
	if r.listErr != nil {
		return series.PrivateDataRedactionScan{}, r.listErr
	}
	return series.PrivateDataRedactionScan{Targets: append([]series.PrivateDataRedactionTarget(nil), r.targets...), ScannedAggregates: 1}, nil
}

func prepareApprovedWithIDs(t *testing.T, ctx context.Context, s *series.Service, r *seriesmemory.Repository, space series.SpaceID, creator series.CreatorID) {
	t.Helper()
	caller := series.CallerContext{SubjectID: string(creator)}
	if _, err := s.CreateDraft(ctx, caller, space, creatorCommand(r, space, "draft-"+string(creator), creator)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(ctx, caller, space, creatorCommand(r, space, "submit-"+string(creator), creator)); err != nil {
		t.Fatal(err)
	}
	for _, state := range []series.ApplicationState{series.ApplicationUnderReview, series.ApplicationApproved} {
		command := creatorCommand(r, space, "review-"+string(state)+"-"+string(creator), creator)
		if _, err := s.Review(ctx, series.CallerContext{SubjectID: "organiser"}, space, command, state); err != nil {
			t.Fatal(err)
		}
	}
}
