package series_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/competios/backend/seriesmemory"
	"github.com/sneat-co/competios/backend/seriestest"
)

func TestTerminalPrivateDataRedactionAtRetentionBoundary(t *testing.T) {
	ctx := context.Background()
	now := seriestest.Now
	repository := seriesmemory.NewRepository()
	denied := errors.New("retention worker access revoked")
	authority := &seriestest.Authority{Denied: map[string]map[series.Capability]error{
		"former-worker": {series.CapabilityRedactPrivate: denied},
	}}
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		authority,
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 2},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	creator := series.CreatorID("creator")
	creatorCaller := series.CallerContext{SubjectID: string(creator)}
	if _, err = service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateDraft(ctx, creatorCaller, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Submit(ctx, creatorCaller, "space", creatorCommand(repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	decline := creatorCommand(repository, "space", "decline", creator)
	decline.Private.ReviewerNotes = "private reviewer note"
	decline.Reason = "private decline reason"
	if _, err = service.Review(ctx, organiser, "space", decline, series.ApplicationDeclined); err != nil {
		t.Fatal(err)
	}

	terminal, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	terminalApplication := terminal.Applications[creator]
	if terminalApplication.Private.Contact == "" || terminalApplication.Private.ReviewerNotes == "" || terminalApplication.Private.DeclineReason == "" {
		t.Fatalf("terminal private data was not retained: %+v", terminalApplication.Private)
	}
	before, err := service.Reviewer(ctx, organiser, "space", creator)
	if err != nil || before.Private != terminalApplication.Private {
		t.Fatalf("reviewer projection before deadline = (%+v, %v)", before.Private, err)
	}
	applicantBefore, err := service.Applicant(ctx, creatorCaller, "space", creator)
	if err != nil || applicantBefore.Contact != terminalApplication.Private.Contact {
		t.Fatalf("applicant projection before deadline = (%+v, %v)", applicantBefore, err)
	}

	redact := series.Command{CommandID: "redact-private", ExpectedVersion: terminal.Version, CreatorID: creator}
	now = terminalApplication.TerminalAt.Add(series.TerminalPrivateRetention - time.Nanosecond)
	if _, err = service.RedactExpiredPrivateData(ctx, series.CallerContext{SubjectID: "retention-worker"}, "space", redact); !errors.Is(err, series.ErrPrivateRetentionNotDue) {
		t.Fatalf("before deadline = %v", err)
	}
	retained, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	if retained.Version != terminal.Version || retained.Applications[creator].Private != terminalApplication.Private {
		t.Fatalf("early redaction mutated aggregate: version=%d private=%+v", retained.Version, retained.Applications[creator].Private)
	}

	now = terminalApplication.TerminalAt.Add(series.TerminalPrivateRetention)
	// The sweep may run later. At the exact deadline both private projections
	// must already fail closed while the stored aggregate remains unchanged.
	deadlineApplicant, err := service.Applicant(ctx, creatorCaller, "space", creator)
	if err != nil || deadlineApplicant.Contact != "" {
		t.Fatalf("applicant projection at deadline = (%+v, %v)", deadlineApplicant, err)
	}
	deadlineReviewer, err := service.Reviewer(ctx, organiser, "space", creator)
	if err != nil || deadlineReviewer.Private != (series.PrivateData{}) {
		t.Fatalf("reviewer projection at deadline = (%+v, %v)", deadlineReviewer.Private, err)
	}
	preSweep, err := repository.Get(ctx, "space")
	if err != nil || preSweep.Applications[creator].Private != terminalApplication.Private {
		t.Fatalf("physical data before sweep = (%+v, %v)", preSweep, err)
	}
	unauthorisedSweep, err := service.SweepExpiredPrivateData(ctx, series.CallerContext{SubjectID: "former-worker"}, "", 1)
	if !errors.Is(err, denied) || unauthorisedSweep != (series.PrivateDataRedactionSweepOutcome{}) {
		t.Fatalf("unauthorised sweep = (%+v, %v)", unauthorisedSweep, err)
	}
	stillPreSweep, err := repository.Get(ctx, "space")
	if err != nil || stillPreSweep.Applications[creator].Private != terminalApplication.Private {
		t.Fatalf("unauthorised sweep mutated aggregate = (%+v, %v)", stillPreSweep, err)
	}
	outcome, err := service.RedactExpiredPrivateData(ctx, series.CallerContext{SubjectID: "retention-worker"}, "space", redact)
	if err != nil {
		t.Fatal(err)
	}
	redacted, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	application := redacted.Applications[creator]
	if application.Private != (series.PrivateData{}) {
		t.Fatalf("private data survived deadline: %+v", application.Private)
	}
	if application.TerminalAt != terminalApplication.TerminalAt || application.PrivateRedactedAt != now {
		t.Fatalf("retention timestamps = terminal %v, redacted %v", application.TerminalAt, application.PrivateRedactedAt)
	}
	lastAudit := application.Audit[len(application.Audit)-1]
	if lastAudit.Action != "redact-expired-private-data" || lastAudit.From != series.ApplicationDeclined || lastAudit.To != series.ApplicationDeclined {
		t.Fatalf("redaction audit = %+v", lastAudit)
	}
	if len(redacted.Commands) != len(terminal.Commands)+1 || outcome.SeriesVersion != terminal.Version+1 {
		t.Fatalf("retained receipts/version = %d/%d", len(redacted.Commands), outcome.SeriesVersion)
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		t.Fatal(err)
	}
	for _, privateValue := range []string{"private@example.test", "private reviewer note", "private decline reason"} {
		if strings.Contains(string(encoded), privateValue) {
			t.Fatalf("redacted aggregate still contains %q", privateValue)
		}
	}
	after, err := service.Reviewer(ctx, organiser, "space", creator)
	if err != nil || after.Private != (series.PrivateData{}) {
		t.Fatalf("reviewer projection after deadline = (%+v, %v)", after.Private, err)
	}

	replay, err := service.RedactExpiredPrivateData(ctx, series.CallerContext{SubjectID: "retention-worker"}, "space", redact)
	if err != nil || !replay.Replayed || replay.SeriesVersion != outcome.SeriesVersion {
		t.Fatalf("authorized replay = (%+v, %v)", replay, err)
	}
	if _, err = service.RedactExpiredPrivateData(ctx, series.CallerContext{SubjectID: "former-worker"}, "space", redact); !errors.Is(err, denied) {
		t.Fatalf("replay after authority revocation = %v", err)
	}
}

func TestSweepExpiredPrivateDataRedactsDueTerminalApplicationsAndSkipsSafeRecords(t *testing.T) {
	ctx := context.Background()
	base := seriestest.Now
	now := base
	repository := seriesmemory.NewRepository()
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 2},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err = service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	declined := series.CreatorID("declined")
	withdrawn := series.CreatorID("withdrawn")
	active := series.CreatorID("active")
	legacy := series.CreatorID("legacy")
	createAndSubmit := func(creator series.CreatorID) {
		t.Helper()
		caller := series.CallerContext{SubjectID: string(creator)}
		if _, err := service.CreateDraft(ctx, caller, "space", creatorCommand(repository, "space", "draft-"+string(creator), creator)); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Submit(ctx, caller, "space", creatorCommand(repository, "space", "submit-"+string(creator), creator)); err != nil {
			t.Fatal(err)
		}
	}
	createAndSubmit(declined)
	decline := creatorCommand(repository, "space", "decline", declined)
	decline.Private.ReviewerNotes = "declined reviewer-only note"
	decline.Reason = "declined private reason"
	if _, err := service.Review(ctx, organiser, "space", decline, series.ApplicationDeclined); err != nil {
		t.Fatal(err)
	}
	createAndSubmit(withdrawn)
	if _, err := service.Withdraw(ctx, series.CallerContext{SubjectID: string(withdrawn)}, "space", creatorCommand(repository, "space", "withdraw", withdrawn)); err != nil {
		t.Fatal(err)
	}
	// Active data is not a retention target, even after the worker clock moves.
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(active)}, "space", creatorCommand(repository, "space", "draft-active", active)); err != nil {
		t.Fatal(err)
	}
	createAndSubmit(legacy)
	legacyDecline := creatorCommand(repository, "space", "decline-legacy", legacy)
	legacyDecline.Reason = "legacy private reason"
	if _, err := service.Review(ctx, organiser, "space", legacyDecline, series.ApplicationDeclined); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(ctx, "space", func(value *series.Series) error {
		application := value.Applications[legacy]
		application.TerminalAt = time.Time{}
		value.Applications[legacy] = application
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	before, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	now = base.Add(series.TerminalPrivateRetention)
	// Exact-boundary reads are safe even before the operational sweep writes.
	for _, creator := range []series.CreatorID{declined, withdrawn, legacy} {
		applicant, err := service.Applicant(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creator)
		if err != nil || applicant.Contact != "" {
			t.Fatalf("applicant %s at deadline = (%+v, %v)", creator, applicant, err)
		}
		reviewer, err := service.Reviewer(ctx, organiser, "space", creator)
		if err != nil || reviewer.Private != (series.PrivateData{}) {
			t.Fatalf("reviewer %s at deadline = (%+v, %v)", creator, reviewer.Private, err)
		}
	}
	activeApplicant, err := service.Applicant(ctx, series.CallerContext{SubjectID: string(active)}, "space", active)
	if err != nil || activeApplicant.Contact == "" {
		t.Fatalf("active private data = (%+v, %v)", activeApplicant, err)
	}
	scan, err := repository.ScanPrivateDataRedactionDue(ctx, now, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	targets := scan.Targets
	if len(targets) != 2 || targets[0].CreatorID != declined || targets[1].CreatorID != withdrawn {
		t.Fatalf("due targets = %+v", targets)
	}
	encodedTargets, err := json.Marshal(targets)
	if err != nil {
		t.Fatal(err)
	}
	for _, privateValue := range []string{"private@example.test", "declined reviewer-only note", "declined private reason", "legacy private reason"} {
		if strings.Contains(string(encodedTargets), privateValue) {
			t.Fatalf("retention target contains private value %q", privateValue)
		}
	}

	sweep, err := service.SweepExpiredPrivateData(ctx, organiser, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if sweep.Scanned != 2 || sweep.Redacted != 2 || sweep.Replayed != 0 || sweep.Stale != 0 {
		t.Fatalf("sweep outcome = %+v", sweep)
	}
	after, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Commands) != len(before.Commands)+2 || after.Version != before.Version+2 {
		t.Fatalf("sweep receipts/version = %d/%d", len(after.Commands), after.Version)
	}
	for _, creator := range []series.CreatorID{declined, withdrawn} {
		got := after.Applications[creator]
		was := before.Applications[creator]
		if got.State != was.State || got.TerminalAt != was.TerminalAt || got.PrivateRedactedAt != now || got.Private != (series.PrivateData{}) {
			t.Fatalf("redacted %s = %+v", creator, got)
		}
		if len(got.Audit) != len(was.Audit)+1 || got.Audit[len(got.Audit)-1].Action != "redact-expired-private-data" {
			t.Fatalf("redaction audit %s = %+v", creator, got.Audit)
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		for _, privateValue := range []string{"private@example.test", "declined reviewer-only note", "declined private reason"} {
			if strings.Contains(string(encoded), privateValue) {
				t.Fatalf("redacted application %s contains private value %q", creator, privateValue)
			}
		}
	}
	if after.Applications[active].Private.Contact == "" || after.Applications[legacy].Private.Contact == "" || !after.Applications[legacy].PrivateRedactedAt.IsZero() {
		t.Fatalf("active/legacy physical data changed: active=%+v legacy=%+v", after.Applications[active].Private, after.Applications[legacy])
	}
	if repeat, err := service.SweepExpiredPrivateData(ctx, organiser, "", 10); err != nil || repeat.Scanned != 0 {
		t.Fatalf("repeat sweep = (%+v, %v)", repeat, err)
	}
}

func TestPrivateDataRedactionRejectsActiveApplication(t *testing.T) {
	ctx, service, repository := testService(t, "space")
	organiser := series.CallerContext{SubjectID: "organiser"}
	if _, err := service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	if _, err := service.CreateDraft(ctx, series.CallerContext{SubjectID: string(creator)}, "space", creatorCommand(repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	command := series.Command{CommandID: "redact-active", ExpectedVersion: version(repository, "space"), CreatorID: creator}
	if _, err := service.RedactExpiredPrivateData(ctx, organiser, "space", command); !errors.Is(err, series.ErrInvalidTransition) {
		t.Fatalf("active redaction = %v", err)
	}
	stored, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Applications[creator].Private.Contact == "" {
		t.Fatal("active application contact was redacted")
	}
}

func TestSweepExpiredPrivateDataRetriesStaleTargetOnNextPass(t *testing.T) {
	ctx := context.Background()
	now := seriestest.Now
	repository := &staleOnceSeriesRepository{Repository: seriesmemory.NewRepository()}
	service, err := series.NewService(
		repository,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 2},
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}
	organiser := series.CallerContext{SubjectID: "organiser"}
	creator := series.CreatorID("creator")
	creatorCaller := series.CallerContext{SubjectID: string(creator)}
	if _, err = service.Create(ctx, organiser, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateDraft(ctx, creatorCaller, "space", creatorCommand(repository.Repository, "space", "draft", creator)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Submit(ctx, creatorCaller, "space", creatorCommand(repository.Repository, "space", "submit", creator)); err != nil {
		t.Fatal(err)
	}
	decline := creatorCommand(repository.Repository, "space", "decline", creator)
	decline.Reason = "private decline reason"
	if _, err = service.Review(ctx, organiser, "space", decline, series.ApplicationDeclined); err != nil {
		t.Fatal(err)
	}
	before, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	beforeApplication := before.Applications[creator]
	now = beforeApplication.TerminalAt.Add(series.TerminalPrivateRetention)
	repository.makeNextUpdateStale()

	first, err := service.SweepExpiredPrivateData(ctx, organiser, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Scanned != 1 || first.Stale != 1 || first.Redacted != 0 || first.Replayed != 0 {
		t.Fatalf("stale sweep outcome = %+v", first)
	}
	afterStale, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	afterStaleApplication := afterStale.Applications[creator]
	if afterStaleApplication.Private != beforeApplication.Private || !afterStaleApplication.PrivateRedactedAt.IsZero() {
		t.Fatalf("stale sweep changed private data: %+v", afterStaleApplication)
	}
	if len(afterStaleApplication.Audit) != len(beforeApplication.Audit) || len(afterStale.Commands) != len(before.Commands) {
		t.Fatalf("stale sweep wrote audit/receipt: audit=%d commands=%d", len(afterStaleApplication.Audit), len(afterStale.Commands))
	}

	second, err := service.SweepExpiredPrivateData(ctx, organiser, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if second.Scanned != 1 || second.Redacted != 1 || second.Stale != 0 || second.Replayed != 0 {
		t.Fatalf("retry sweep outcome = %+v", second)
	}
	afterRetry, err := repository.Get(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	if afterRetry.Applications[creator].Private != (series.PrivateData{}) || afterRetry.Applications[creator].PrivateRedactedAt != now {
		t.Fatalf("retry did not redact target: %+v", afterRetry.Applications[creator])
	}
}

// staleOnceSeriesRepository inserts one serialized aggregate update between a
// sweep's version read and its redaction write. The first redaction therefore
// observes an ordinary optimistic-concurrency conflict without test sleeps.
type staleOnceSeriesRepository struct {
	*seriesmemory.Repository
	mu        sync.Mutex
	staleNext bool
}

func (r *staleOnceSeriesRepository) makeNextUpdateStale() {
	r.mu.Lock()
	r.staleNext = true
	r.mu.Unlock()
}

func (r *staleOnceSeriesRepository) Update(ctx context.Context, id series.SpaceID, update func(*series.Series) error) (*series.Series, error) {
	r.mu.Lock()
	stale := r.staleNext
	r.staleNext = false
	r.mu.Unlock()
	if stale {
		if _, err := r.Repository.Update(ctx, id, func(value *series.Series) error {
			value.Version++
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return r.Repository.Update(ctx, id, update)
}
