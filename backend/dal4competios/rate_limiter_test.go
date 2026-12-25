package dal4competios

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func rateLimiterFixture(t *testing.T, maximum int) (*RateLimiter, *time.Time, api4competios.RateLimitRequest) {
	t.Helper()
	return rateLimiterOn(t, sneatcoretesting.NewInMemoryTestDB(), maximum)
}

func rateLimiterOn(t testing.TB, db dal.DB, maximum int) (*RateLimiter, *time.Time, api4competios.RateLimitRequest) {
	t.Helper()
	now := time.Date(2026, time.August, 6, 12, 0, 31, 0, time.UTC)
	limiter, err := NewRateLimiter(RateLimiterConfig{
		DB: db, Policy: api4competios.RateLimitPolicy{Version: "v1", Window: time.Minute, MaxRequests: maximum, Retention: 2 * time.Minute},
		DeploymentScope: "competios-test", IdentityKey: []byte("rate-limit-test-key-must-be-at-least-32"), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return limiter, &now, api4competios.RateLimitRequest{Principal: api4competios.Principal{Subject: "creator-private-subject"}, Client: api4competios.TrustedClient{ID: "trusted-client-secret"}, Route: "/v0/api4competios/series/chess-raiders"}
}

func TestRateLimiterRetryExpiryAndExactScope(t *testing.T) {
	t.Parallel()
	limiter, now, request := rateLimiterFixture(t, 2)
	ctx := context.Background()
	if err := limiter.Allow(ctx, request); err != nil {
		t.Fatal(err)
	}
	// A transport retry is a new request; the API has no caller replay key.
	if err := limiter.Allow(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Allow(ctx, request); !errors.Is(err, api4competios.ErrRateLimited) {
		t.Fatalf("third request error = %v, want rate limit", err)
	}

	bucket := now.Truncate(time.Minute)
	digest := limiter.scopeDigest(request, bucket)
	if len(digest) != 64 || strings.Contains(digest, request.Principal.Subject) || strings.Contains(digest, request.Client.ID) {
		t.Fatalf("document digest leaks an identity: %q", digest)
	}
	entry := newRateLimitEntry(digest)
	if err := limiter.db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error { return tx.Get(ctx, entry.Record) }, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if entry.Data.Count != 2 || entry.Data.ScopeDigest != digest || strings.Contains(string(entry.Data.Signature), request.Principal.Subject) || strings.Contains(entry.Data.PolicyVersion, request.Principal.Subject) {
		t.Fatalf("unsafe or non-null rejected write: %+v", entry.Data)
	}
	*now = now.Add(time.Minute)
	if err := limiter.Allow(ctx, request); err != nil {
		t.Fatalf("new window error = %v", err)
	}

	otherRoute := request
	otherRoute.Route += "/me"
	if err := limiter.Allow(ctx, otherRoute); err != nil {
		t.Fatalf("route scope was not exact: %v", err)
	}
	otherClient := request
	otherClient.Client.ID = "other-trusted-client"
	if err := limiter.Allow(ctx, otherClient); err != nil {
		t.Fatalf("client scope was not exact: %v", err)
	}
	otherPrincipal := request
	otherPrincipal.Principal.Subject = "other-creator-private-subject"
	if err := limiter.Allow(ctx, otherPrincipal); err != nil {
		t.Fatalf("principal scope was not exact: %v", err)
	}
}

func TestRateLimiterConcurrencyNeverExceedsCapacity(t *testing.T) {
	t.Parallel()
	limiter, _, request := rateLimiterFixture(t, 5)
	var allowed atomic.Int32
	var unexpected atomic.Value
	var group sync.WaitGroup
	for range 32 {
		group.Add(1)
		go func() {
			defer group.Done()
			err := limiter.Allow(context.Background(), request)
			if err == nil {
				allowed.Add(1)
				return
			}
			if !errors.Is(err, api4competios.ErrRateLimited) {
				unexpected.CompareAndSwap(nil, err)
			}
		}()
	}
	group.Wait()
	if err, _ := unexpected.Load().(error); err != nil {
		t.Fatalf("concurrent allow error = %v", err)
	}
	if got := allowed.Load(); got != 5 {
		t.Fatalf("allowed = %d, want exactly 5", got)
	}
}

func TestRateLimiterFailsClosedOnCorruptionAndCancelledNullAction(t *testing.T) {
	t.Parallel()
	limiter, _, request := rateLimiterFixture(t, 1)
	ctx := context.Background()
	bucket := limiter.now().UTC().Truncate(time.Minute)
	digest := limiter.scopeDigest(request, bucket)
	if err := limiter.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newRateLimitEntry(digest)
		entry.Data.Schema, entry.Data.ScopeDigest, entry.Data.Count = rateLimitSchema, digest, 1 // invalid: no authenticated envelope
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Allow(ctx, request); !errors.Is(err, api4competios.ErrInvalid) || errors.Is(err, api4competios.ErrRateLimited) {
		t.Fatalf("corrupt state error = %v, want fail-closed unavailable", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := limiter.Allow(cancelled, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled null action error = %v", err)
	}
}

func TestRateLimiterCompactsBoundedExpiredWindows(t *testing.T) {
	t.Parallel()
	limiter, now, request := rateLimiterFixture(t, 3)
	if err := limiter.Allow(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	oldDigest := limiter.scopeDigest(request, now.Truncate(time.Minute))
	*now = now.Add(3 * time.Minute)
	if err := limiter.Allow(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	result, err := limiter.CompactRateLimits(context.Background(), *now, 1)
	if err != nil || result.Processed != 1 || result.More {
		t.Fatalf("compaction = %+v, %v", result, err)
	}
	old := newRateLimitEntry(oldDigest)
	err = limiter.db.RunReadonlyTransaction(context.Background(), func(ctx context.Context, tx dal.ReadTransaction) error { return tx.Get(ctx, old.Record) }, dal.TxWithIsolationLevel(dal.TxSerializable))
	if !record.IsNotFound(err) {
		t.Fatalf("expired record still present: %v", err)
	}
	result, err = limiter.CompactRateLimits(context.Background(), *now, 1)
	if err != nil || result.Processed != 0 || result.More {
		t.Fatalf("empty compaction = %+v, %v", result, err)
	}
}

func TestRateLimiterPolicyRotationSeparatesCurrentCapacityAndCompactsOldPolicy(t *testing.T) {
	t.Parallel()
	oldLimiter, now, request := rateLimiterFixture(t, 1)
	oldPolicy := oldLimiter.policy
	oldPolicy.Retention = time.Minute
	var err error
	oldLimiter, err = NewRateLimiter(RateLimiterConfig{DB: oldLimiter.db, Policy: oldPolicy, DeploymentScope: oldLimiter.deploymentScope, IdentityKey: oldLimiter.identityKey, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := oldLimiter.Allow(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	bucket := now.Truncate(time.Minute)
	oldDigest := oldLimiter.scopeDigest(request, bucket)

	rotatedPolicy := oldLimiter.policy
	rotatedPolicy.Version = "v2"
	rotatedPolicy.MaxRequests = 2
	rotatedPolicy.Retention = 2 * time.Minute
	rotated, err := NewRateLimiter(RateLimiterConfig{DB: oldLimiter.db, Policy: rotatedPolicy, DeploymentScope: oldLimiter.deploymentScope, IdentityKey: oldLimiter.identityKey, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := rotated.Allow(context.Background(), request); err != nil {
		t.Fatalf("rotated policy collided with old capacity: %v", err)
	}
	newDigest := rotated.scopeDigest(request, bucket)
	if oldDigest == newDigest || strings.Contains(newDigest, request.Principal.Subject) || strings.Contains(newDigest, request.Client.ID) {
		t.Fatalf("policy rotation did not produce a private distinct scope: old=%q new=%q", oldDigest, newDigest)
	}

	*now = now.Add(3 * time.Minute)
	// Generate a second expired rotated record, so More proves compaction stays bounded.
	if err := rotated.Allow(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	result, err := rotated.CompactRateLimits(context.Background(), *now, 1)
	if err != nil || result.Processed != 1 || !result.More {
		t.Fatalf("first rotated compaction = %+v, %v; want one processed with more", result, err)
	}
	old := newRateLimitEntry(oldDigest)
	err = rotated.db.RunReadonlyTransaction(context.Background(), func(ctx context.Context, tx dal.ReadTransaction) error { return tx.Get(ctx, old.Record) }, dal.TxWithIsolationLevel(dal.TxSerializable))
	if !record.IsNotFound(err) {
		t.Fatalf("old-policy record was not compacted after expiry: %v", err)
	}
	result, err = rotated.CompactRateLimits(context.Background(), *now, 1)
	if err != nil || result.Processed != 1 || result.More {
		t.Fatalf("second rotated compaction = %+v, %v", result, err)
	}
}

func TestNewRateLimiterRejectsIncompletePolicy(t *testing.T) {
	t.Parallel()
	_, err := NewRateLimiter(RateLimiterConfig{DB: sneatcoretesting.NewInMemoryTestDB(), Policy: api4competios.RateLimitPolicy{Version: "v1", Window: time.Minute, MaxRequests: 1, Retention: time.Hour}, DeploymentScope: "scope", IdentityKey: []byte("rate-limit-test-key-must-be-at-least-32")})
	if err == nil {
		t.Fatal("missing clock accepted")
	}
	_, err = NewRateLimiter(RateLimiterConfig{DB: sneatcoretesting.NewInMemoryTestDB(), Policy: api4competios.RateLimitPolicy{Window: time.Minute, MaxRequests: 1, Retention: time.Hour}, DeploymentScope: "scope", IdentityKey: []byte("rate-limit-test-key-must-be-at-least-32"), Now: time.Now})
	if err == nil {
		t.Fatal("missing policy version accepted")
	}
}
