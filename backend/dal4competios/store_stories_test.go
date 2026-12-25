package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/series"
)

// storyT lets a store suite use the fixtures of ordinary tests: it collects
// their failures, because a suite must fail when a transaction is lost.
type storyT struct {
	testing.TB
	failures []error
}

func (t *storyT) Helper()           {}
func (t *storyT) Error(args ...any) { t.failures = append(t.failures, errors.New(fmt.Sprint(args...))) }
func (t *storyT) Errorf(f string, args ...any) {
	t.failures = append(t.failures, fmt.Errorf(f, args...))
}
func (t *storyT) Fatal(args ...any) {
	t.Error(args...)
	runtime.Goexit()
}
func (t *storyT) Fatalf(f string, args ...any) {
	t.Errorf(f, args...)
	runtime.Goexit()
}

func (t *storyT) want(step string, err, want error) {
	if !errors.Is(err, want) || want == nil && err != nil {
		t.Errorf("%s: error = %v, want %v", step, err, want)
	}
}

func story(tell func(*storyT, dal.DB)) func(func() dal.DB) []error {
	return func(newDB func() dal.DB) []error {
		t := new(storyT)
		done := make(chan struct{})
		go func() {
			defer close(done)
			tell(t, newDB())
		}()
		<-done
		return t.failures
	}
}

func init() {
	storeSuites["qualification ledger"] = func(newDB func() dal.DB) []error {
		return competiostest.CheckQualificationLedger(func() competiostest.QualificationLedger {
			service, err := competios.NewQualificationService(New(newDB()), qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, &qualificationPersistenceMirror{}, qualificationPersistenceContests{})
			if err != nil {
				panic(err)
			}
			return service
		})
	}
	storeSuites["qualified roster"] = story(tellQualifiedRoster)
	storeSuites["qualification outbox"] = story(tellQualificationOutbox)
	storeSuites["qualification backfill"] = story(tellQualificationBackfill)
	storeSuites["rate limits"] = story(tellRateLimits)
	storeSuites["series"] = story(tellSeries)
}

// tellQualifiedRoster locks a qualified party with its Competition entry and
// corrects one before its first contest.
func tellQualifiedRoster(t *storyT, db dal.DB) {
	ctx := context.Background()
	repository := New(db)
	scenario := qualifiedRosterRaceFixture(t, repository, repository, "corrected-cup")
	fence := scenario.correction.Qualification
	noop := func(*competios.QualificationState) error { return nil }
	if _, err := repository.UpdateQualificationStateWithCorrectionFence(ctx, fence, noop); err != nil {
		t.Errorf("correction fence: %v", err)
	}
	fence.SupersedesID = "unknown"
	_, err := repository.UpdateQualificationStateWithCorrectionFence(ctx, fence, noop)
	t.want("correction of an unknown relation", err, competios.ErrInvalidQualification)
	_, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, scenario.competitionID, scenario.correction.ExpectedCompetitionVersion, noop)
	t.want("version fence", err, nil)
	_, err = repository.UpdateQualificationStateWithCompetitionVersionFence(ctx, scenario.competitionID, scenario.correction.ExpectedCompetitionVersion+1, noop)
	t.want("stale version fence", err, competios.ErrCompetitionStaleVersion)
	outcome, err := repository.CorrectQualifiedEventRoster(ctx, scenario.correction, scenario.correctionAt)
	t.want("correction", err, nil)
	corrected, err := repository.Get(ctx, scenario.competitionID)
	t.want("corrected competition", err, nil)
	if err == nil && (outcome.Relation.ID != "new-relation" || !slices.ContainsFunc(corrected.Entries[0].Roster, func(member competios.RosterMember) bool { return member.UserID == "replacement" })) {
		t.Errorf("correction = %+v, competition = %+v", outcome, corrected.Entries)
	}
}

// tellQualificationOutbox delivers what a broken mirror left behind.
func tellQualificationOutbox(t *storyT, db dal.DB) {
	ctx := context.Background()
	repository := New(db)
	mirror := qualificationOutboxPersistenceMirror{err: errors.New("linkage unavailable")}
	service, err := competios.NewQualificationService(repository, qualificationPersistenceAuthorizer{}, qualificationPersistenceEvidence{}, mirror, qualificationPersistenceContests{})
	t.want("service", err, nil)
	var commands []competios.QualificationCommand
	for _, id := range []string{"a", "b"} {
		command := competiostest.QualificationFixture("outbox-" + id)
		command.TargetCompetitionID = competios.CompetitionID("outbox-cup-" + id)
		_, err := service.AssignQualifiedChampion(ctx, command, storeSuiteTime)
		t.want("assign", err, mirror.err)
		commands = append(commands, command)
	}
	for pending := len(commands); pending >= 0; pending-- {
		targets, err := repository.ListPendingQualificationOutboxTargets(ctx, 10)
		t.want("pending", err, nil)
		if len(targets) != pending {
			t.Fatalf("pending targets = %+v, want %d", targets, pending)
		}
		if pending > 0 {
			command := commands[pending-1]
			t.want("early delivery", repository.MarkQualificationOutboxDelivered(ctx, command.TargetCompetitionID, command.RelationID, storeSuiteTime.Add(-time.Hour)), competios.ErrInvalidQualification)
			t.want("delivery", repository.MarkQualificationOutboxDelivered(ctx, command.TargetCompetitionID, command.RelationID, storeSuiteTime), nil)
			t.want("unknown delivery", repository.MarkQualificationOutboxDelivered(ctx, command.TargetCompetitionID, "unknown", storeSuiteTime), competios.ErrInvalidQualification)
		}
	}
}

func tellQualificationBackfill(t *storyT, db dal.DB) {
	ctx := context.Background()
	repository := New(db)
	for _, id := range []string{"a", "b"} {
		command := competiostest.QualificationFixture("backfill-" + id)
		command.TargetCompetitionID = competios.CompetitionID("backfill-cup-" + id)
		assignPersistedQualification(t, repository, command, storeSuiteTime)
	}
	for range 3 {
		t.want("backfill", repository.BackfillLegacyQualificationOutboxIndexes(ctx, 1), nil)
	}
	cursor := newQualificationOutboxBackfillEntry()
	t.want("cursor", db.Get(ctx, cursor.Record), nil)
	if cursor.Data.Cursor != "backfill-cup-b" {
		t.Errorf("cursor = %q", cursor.Data.Cursor)
	}
}

func tellRateLimits(t *storyT, db dal.DB) {
	ctx := context.Background()
	limiter, now, request := rateLimiterOn(t, db, 2)
	other := request
	other.Principal.Subject = "other"
	t.want("other request", limiter.Allow(ctx, other), nil)
	for _, want := range []error{nil, nil, api4competios.ErrRateLimited} {
		t.want("request", limiter.Allow(ctx, request), want)
	}
	for _, want := range []RateLimitCompactionOutcome{{Processed: 2}, {}} {
		if outcome, err := limiter.CompactRateLimits(ctx, now.Add(time.Hour), 2); err != nil || outcome != want {
			t.Errorf("compaction = (%+v, %v), want %+v", outcome, err, want)
		}
	}
}

// tellSeries creates, reads and updates Series by every key.
func tellSeries(t *storyT, db dal.DB) {
	ctx := context.Background()
	repository := NewSeriesRepository(New(db))
	for _, id := range []series.SpaceID{"b", "a"} {
		t.want("create", repository.Create(ctx, persistenceSeriesFixture(id, "slug-"+string(id))), nil)
	}
	t.want("repeated create", repository.Create(ctx, persistenceSeriesFixture("a", "slug-a")), series.ErrSeriesAlreadyExists)
	t.want("taken slug", repository.Create(ctx, persistenceSeriesFixture("c", "slug-a")), series.ErrSeriesSlugTaken)
	for name, update := range map[string]func(*series.Series) error{
		"space": func(value *series.Series) error { value.SpaceID = "z"; return nil },
		"slug":  func(value *series.Series) error { value.Slug = "z"; return nil },
	} {
		_, err := repository.Update(ctx, "a", update)
		t.want("changed "+name, err, series.ErrInvalidSeries)
	}
	updated, err := repository.Update(ctx, "a", func(value *series.Series) error { value.Name = "Renamed"; value.Version++; return nil })
	t.want("update", err, nil)
	bySlug, err := repository.GetBySlug(ctx, "slug-a")
	t.want("get by slug", err, nil)
	if err == nil && (updated == nil || updated.Name != "Renamed" || bySlug.SpaceID != "a" || bySlug.Name != "Renamed") {
		t.Errorf("updated series = %+v, stored = %+v", updated, bySlug)
	}
	values, err := repository.List(ctx)
	t.want("list", err, nil)
	page, more, err := New(db).ListSeriesPage(ctx, 0)
	t.want("page", err, nil)
	for _, listed := range [][]*series.Series{values, page} {
		if len(listed) != 2 || listed[0].SpaceID != "a" || listed[1].SpaceID != "b" || more {
			t.Errorf("listed series = %+v, more = %t", listed, more)
		}
	}
	entries, err := repository.ListSeriesCataloguePage(ctx, "", 5)
	t.want("catalogue", err, nil)
	if err == nil && (len(entries.Entries) != 2 || entries.Entries[1].Name != "Renamed") {
		t.Errorf("catalogue = %+v", entries)
	}
}
