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

// getCountingRepository lets a test prove that Repository.Get is never
// reached once authorization has failed, rather than merely that the
// resulting value was discarded.
type getCountingRepository struct {
	*seriesmemory.Repository
	gets int
}

func (r *getCountingRepository) Get(ctx context.Context, id series.SpaceID) (*series.Series, error) {
	r.gets++
	return r.Repository.Get(ctx, id)
}

// reviewerQueueService builds a Service whose Authority denies CapabilityReview
// for deniedActor (and only that actor), backed by a Get-counting repository so
// tests can assert the aggregate was never read.
func reviewerQueueService(t *testing.T, space series.SpaceID, deniedActor string) (context.Context, *series.Service, *getCountingRepository, *seriestest.Authority) {
	t.Helper()
	wrapped := &getCountingRepository{Repository: seriesmemory.NewRepository()}
	authority := &seriestest.Authority{Denied: map[string]map[series.Capability]error{
		deniedActor: {series.CapabilityReview: series.ErrUnauthorized},
	}}
	s, err := series.NewService(
		wrapped,
		&seriestest.Spaces{Public: map[series.SpaceID]bool{space: true}},
		authority,
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		&seriestest.Editions{Capacity: 2, TermsVersion: "terms-v1"},
		func() time.Time { return seriestest.Now },
	)
	if err != nil {
		t.Fatal(err)
	}
	return context.Background(), s, wrapped, authority
}

// TestReviewerQueueAuthorizesBeforeReadingExistingSeries proves the ordering
// stated in ReviewerQueue's own doc comment: authorization runs before the
// aggregate is read. Regression caught: a refactor that reorders the checks
// (e.g. to reuse a value already loaded elsewhere) would turn this into an
// existence oracle — an unauthorized caller could tell a real Series apart
// from a missing one by timing, error shape, or a future field on the error.
func TestReviewerQueueAuthorizesBeforeReadingExistingSeries(t *testing.T) {
	ctx, service, repository, _ := reviewerQueueService(t, "space", "outsider")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	repository.gets = 0

	_, _, _, err := service.ReviewerQueue(ctx, series.CallerContext{SubjectID: "outsider"}, "space", "", 10)
	if !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("ReviewerQueue() on existing series with denied reviewer error = %v, want ErrUnauthorized", err)
	}
	if repository.gets != 0 {
		t.Fatalf("ReviewerQueue() read the aggregate before failing authorization: %d Get calls", repository.gets)
	}
}

// TestReviewerQueueAuthorizesBeforeReadingMissingSeries is the companion half
// of the existence-oracle proof: the same denied caller against a Space that
// was never created gets the identical outcome, because authorization never
// lets execution reach the point where "exists" vs. "does not exist" could be
// observed.
func TestReviewerQueueAuthorizesBeforeReadingMissingSeries(t *testing.T) {
	ctx, service, repository, _ := reviewerQueueService(t, "space", "outsider")
	repository.gets = 0

	_, _, _, err := service.ReviewerQueue(ctx, series.CallerContext{SubjectID: "outsider"}, "never-created-space", "", 10)
	if !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("ReviewerQueue() on missing series with denied reviewer error = %v, want ErrUnauthorized", err)
	}
	if repository.gets != 0 {
		t.Fatalf("ReviewerQueue() read the aggregate before failing authorization: %d Get calls", repository.gets)
	}
}

// TestReviewerQueueRejectsEmptyCallerBeforeAuthorizing proves the ordering one
// step earlier: an unauthenticated caller is refused before the authority
// port is even consulted. Regression caught: a bug that lets an anonymous
// caller trigger a real Authorize() call (and thus, once ReviewerQueue is
// extended, a real aggregate read) merely because SubjectID is empty rather
// than absent.
func TestReviewerQueueRejectsEmptyCallerBeforeAuthorizing(t *testing.T) {
	ctx, service, repository, authority := reviewerQueueService(t, "space", "outsider")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	repository.gets = 0
	authority.Calls = nil

	_, _, _, err := service.ReviewerQueue(ctx, series.CallerContext{}, "space", "", 10)
	if !errors.Is(err, series.ErrUnauthorized) {
		t.Fatalf("ReviewerQueue() with empty caller error = %v, want ErrUnauthorized", err)
	}
	if len(authority.Calls) != 0 {
		t.Fatalf("ReviewerQueue() consulted the authority port for an empty caller: %v", authority.Calls)
	}
	if repository.gets != 0 {
		t.Fatalf("ReviewerQueue() read the aggregate for an empty caller: %d Get calls", repository.gets)
	}
}

// TestReviewerQueueRejectsLimitOutOfRange proves the limit bound is enforced
// once authorization has already succeeded (so this is validation, not an
// authorization bypass). Regression caught: an authorized reviewer paging
// with an out-of-range limit getting an unbounded or zero-length read instead
// of a clean rejection.
func TestReviewerQueueRejectsLimitOutOfRange(t *testing.T) {
	ctx, service, _, _ := reviewerQueueService(t, "space", "outsider")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	reviewer := series.CallerContext{SubjectID: "reviewer"}
	for _, limit := range []int{0, -1, 101} {
		if _, _, _, err := service.ReviewerQueue(ctx, reviewer, "space", "", limit); !errors.Is(err, series.ErrInvalidCommand) {
			t.Fatalf("ReviewerQueue() limit=%d error = %v, want ErrInvalidCommand", limit, err)
		}
	}
}

// TestReviewerQueueReturnsQueueForAuthorizedReviewer is the control for the
// tests above: an authorized reviewer paging an existing series with a valid
// limit actually gets the pending application back, proving the ordering
// checks are not simply rejecting everything.
func TestReviewerQueueReturnsQueueForAuthorizedReviewer(t *testing.T) {
	ctx, service, repository, _ := reviewerQueueService(t, "space", "outsider")
	if _, err := service.Create(ctx, series.CallerContext{SubjectID: "organiser"}, seriestest.CreateCommand("space")); err != nil {
		t.Fatal(err)
	}
	creator := series.CreatorID("creator")
	prepareApproved(t, ctx, service, repository.Repository, "space", creator)

	reviewer := series.CallerContext{SubjectID: "reviewer"}
	applications, next, version, err := service.ReviewerQueue(ctx, reviewer, "space", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(applications) != 1 || applications[0].CreatorID != creator {
		t.Fatalf("ReviewerQueue() applications = %+v, want exactly the approved creator", applications)
	}
	if next != "" {
		t.Fatalf("ReviewerQueue() next cursor = %q, want empty when everything fit in one page", next)
	}
	if version == 0 {
		t.Fatalf("ReviewerQueue() aggregate version = %d, want the stored version", version)
	}
}

// TestValidatePublicDocumentRefusesRatherThanTruncates covers the exported
// validator production adapters use to refuse a malformed configured public
// document at construction time (task 17's factory relies on this refusing
// rather than silently accepting or truncating). Regression caught: a
// configured privacy notice or requirements document that is too long, has
// too many blocks, or carries a version mismatch getting silently accepted
// (and, downstream, truncated or served malformed) instead of blocking
// startup.
func TestValidatePublicDocumentRefusesRatherThanTruncates(t *testing.T) {
	valid := series.PublicDocument{Version: "v1", Title: "Notice", Blocks: []string{"one block"}}
	if err := series.ValidatePublicDocument(valid, "v1"); err != nil {
		t.Fatalf("ValidatePublicDocument() on a valid document = %v, want nil", err)
	}
	for _, test := range []struct {
		name     string
		document series.PublicDocument
		version  string
	}{
		{name: "version mismatch", document: valid, version: "v2"},
		{name: "empty title", document: series.PublicDocument{Version: "v1", Title: "", Blocks: []string{"one block"}}, version: "v1"},
		{name: "no blocks", document: series.PublicDocument{Version: "v1", Title: "Notice", Blocks: nil}, version: "v1"},
		{name: "too many blocks", document: series.PublicDocument{Version: "v1", Title: "Notice", Blocks: make([]string, series.MaxCreatorDocumentBlocks+1)}, version: "v1"},
		{name: "oversized title", document: series.PublicDocument{Version: "v1", Title: string(make([]byte, series.MaxCreatorDocumentTitleBytes+1)), Blocks: []string{"one block"}}, version: "v1"},
		{name: "oversized block", document: series.PublicDocument{Version: "v1", Title: "Notice", Blocks: []string{string(make([]byte, series.MaxCreatorDocumentBlockBytes+1))}}, version: "v1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := series.ValidatePublicDocument(test.document, test.version); !errors.Is(err, series.ErrInvalidCommand) {
				t.Fatalf("ValidatePublicDocument(%q) error = %v, want ErrInvalidCommand", test.name, err)
			}
		})
	}
}

// malformedDocumentEditions is a minimal EditionPort fake that always returns
// a fixed (possibly malformed) document for CurrentApplicationPrivacyNotice,
// so validateCurrentApplicationPrivacyNotice's own re-validation can be
// exercised independently of ValidatePublicDocument.
type malformedDocumentEditions struct{ document series.PublicDocument }

func (m malformedDocumentEditions) Eligibility(context.Context, series.SpaceID, series.EditionID, series.CreatorID) error {
	return nil
}
func (m malformedDocumentEditions) ConfirmedCapacity(context.Context, series.SpaceID, series.EditionID) (int, error) {
	return 0, nil
}
func (m malformedDocumentEditions) ApplicationPrivacyNotice(context.Context, series.SpaceID, string) (series.PublicDocument, error) {
	return m.document, nil
}
func (m malformedDocumentEditions) CurrentApplicationPrivacyNotice(context.Context, series.SpaceID) (series.PublicDocument, error) {
	return m.document, nil
}
func (m malformedDocumentEditions) ParticipationRequirements(context.Context, series.SpaceID, series.EditionID, string) (series.PublicDocument, error) {
	return series.PublicDocument{}, nil
}

// TestCurrentApplicationPrivacyNoticeRefusesMalformedConfiguredDocument proves
// the service re-validates whatever the host's EditionPort hands back, rather
// than trusting it as pre-checked. Regression caught: a misconfigured or
// buggy host adapter serving an empty-blocks or oversized privacy notice
// straight through to a public reader.
func TestCurrentApplicationPrivacyNoticeRefusesMalformedConfiguredDocument(t *testing.T) {
	ctx := context.Background()
	editions := malformedDocumentEditions{document: series.PublicDocument{Version: "v1", Title: "Notice", Blocks: nil}}
	s, err := series.NewService(
		seriesmemory.NewRepository(),
		&seriestest.Spaces{Public: map[series.SpaceID]bool{"space": true}},
		&seriestest.Authority{Denied: map[string]map[series.Capability]error{}},
		&seriestest.Associations{Official: map[series.SpaceID]bool{}},
		editions,
		func() time.Time { return seriestest.Now },
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CurrentApplicationPrivacyNotice(ctx, "space"); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("CurrentApplicationPrivacyNotice() with malformed configured document error = %v, want ErrInvalidCommand", err)
	}
}
