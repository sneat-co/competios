package dal4competios

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// legacyLimiterFixture builds a RateLimiter whose current policy is schema 2,
// so the records under test can only ever be accepted as legacy records, not
// promoted to current capacity.
func legacyLimiterFixture(t *testing.T) *RateLimiter {
	t.Helper()
	limiter, err := NewRateLimiter(RateLimiterConfig{
		DB:              sneatcoretesting.NewInMemoryTestDB(),
		Policy:          api4competios.RateLimitPolicy{Version: "v2", Window: time.Minute, MaxRequests: 5, Retention: 10 * time.Minute},
		DeploymentScope: "competios-legacy-test",
		IdentityKey:     []byte("rate-limit-legacy-test-key-32-bytes!!"),
		Now:             func() time.Time { return time.Date(2026, time.August, 19, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return limiter
}

func wellFormedLegacyRecord(limiter *RateLimiter, digest string) persistedRateLimit {
	bucketStart := time.Date(2026, time.August, 19, 11, 0, 0, 0, time.UTC)
	value := persistedRateLimit{
		Schema:      legacyRateLimitSchema,
		ScopeDigest: digest,
		BucketStart: bucketStart,
		WindowNanos: int64(time.Minute),
		Count:       3,
		RetireAt:    bucketStart.Add(15 * time.Minute),
	}
	value.Signature = limiter.legacyRecordSignature(value)
	return value
}

// TestValidLegacyStoredRecordRoundTrips proves the happy path: a record
// written and signed by the pre-rotation (schema 1) limiter is accepted.
// Regression caught: a change to the legacy verifier that rejects every
// genuinely legacy record, which would strand pre-rotation data and (worse)
// mask a validator that has stopped checking anything at all.
func TestValidLegacyStoredRecordRoundTrips(t *testing.T) {
	t.Parallel()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	value := wellFormedLegacyRecord(limiter, digest)
	if !limiter.validLegacyStoredRecord(value, digest) {
		t.Fatalf("well-formed legacy record rejected: %+v", value)
	}
}

// TestValidLegacyStoredRecordRejectsSignedFieldTampering proves every field
// covered by the legacy HMAC is load-bearing: changing it after signing must
// invalidate the record. Regression caught: a corrupted or hand-edited
// legacy row silently continuing to validate, which is exactly the fail-open
// this function exists to prevent.
func TestValidLegacyStoredRecordRejectsSignedFieldTampering(t *testing.T) {
	t.Parallel()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	for _, test := range []struct {
		name   string
		mutate func(*persistedRateLimit)
	}{
		{name: "scope digest", mutate: func(v *persistedRateLimit) { v.ScopeDigest = strings.Repeat("b", sha256DigestHexLength) }},
		{name: "schema", mutate: func(v *persistedRateLimit) { v.Schema = rateLimitSchema }},
		{name: "bucket start", mutate: func(v *persistedRateLimit) { v.BucketStart = v.BucketStart.Add(time.Minute) }},
		{name: "window nanos", mutate: func(v *persistedRateLimit) { v.WindowNanos = int64(2 * time.Minute) }},
		{name: "count", mutate: func(v *persistedRateLimit) { v.Count++ }},
		{name: "retire at", mutate: func(v *persistedRateLimit) { v.RetireAt = v.RetireAt.Add(time.Hour) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := wellFormedLegacyRecord(limiter, digest)
			test.mutate(&value)
			if limiter.validLegacyStoredRecord(value, digest) {
				t.Fatalf("tampered legacy record (%s) accepted: %+v", test.name, value)
			}
		})
	}
}

// TestValidLegacyStoredRecordRejectsRotationEraFields proves that populating
// any rotation-era field is rejected even though the legacy HMAC does not
// cover those fields, so a record cannot be re-signed and still smuggle
// itself in. Regression caught: a stored record forged (or corrupted with a
// still-consistent legacy signature over the untouched fields) into carrying
// rotation-era metadata being treated as a legitimate, current-policy record
// — the schema-confusion path a keyed signature alone would not stop.
func TestValidLegacyStoredRecordRejectsRotationEraFields(t *testing.T) {
	t.Parallel()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	for _, test := range []struct {
		name   string
		mutate func(*persistedRateLimit)
	}{
		{name: "policy digest", mutate: func(v *persistedRateLimit) { v.PolicyDigest = strings.Repeat("c", sha256DigestHexLength) }},
		{name: "policy version", mutate: func(v *persistedRateLimit) { v.PolicyVersion = "v2" }},
		{name: "max requests", mutate: func(v *persistedRateLimit) { v.MaxRequests = 5 }},
		{name: "retention nanos", mutate: func(v *persistedRateLimit) { v.RetentionNanos = int64(10 * time.Minute) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := wellFormedLegacyRecord(limiter, digest)
			test.mutate(&value)
			// The legacy HMAC does not cover these fields, so the signature
			// computed over the base record still matches: the explicit
			// zero-value checks are the only thing standing in the way.
			if limiter.legacyRecordSignature(value) != value.Signature {
				t.Fatalf("test fixture assumption broken: %s changed the legacy signature input", test.name)
			}
			if limiter.validLegacyStoredRecord(value, digest) {
				t.Fatalf("legacy record carrying rotation-era field (%s) accepted: %+v", test.name, value)
			}
		})
	}
}

// TestValidLegacyStoredRecordRejectsRetireAtOutsideRetention proves the
// derived-retention identity actually gates: a record whose RetireAt has
// been re-signed to be consistent with itself, but whose implied retention
// falls outside the legacy policy's valid bounds, is still rejected.
// Regression caught: an attacker or corruption bug producing a
// self-consistent (freshly re-signed) record with a retention of zero or
// less, which would make the record immediately eligible for silent
// compaction/removal or, worse, immediate reuse.
func TestValidLegacyStoredRecordRejectsRetireAtOutsideRetention(t *testing.T) {
	t.Parallel()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	value := wellFormedLegacyRecord(limiter, digest)
	// RetireAt equal to BucketStart implies zero retention: below the
	// legacy policy's window floor, so validRateLimitPolicy must refuse it
	// even though the record re-signs itself consistently.
	value.RetireAt = value.BucketStart
	value.Signature = limiter.legacyRecordSignature(value)
	if limiter.validLegacyStoredRecord(value, digest) {
		t.Fatalf("legacy record with zero implied retention accepted: %+v", value)
	}
}

// TestCompactRateLimitsFailsClosedOnTamperedLegacyRecord proves the only
// live caller of the legacy validator: CompactRateLimits. A tampered legacy
// record due for retirement must abort the whole sweep rather than being
// silently skipped or, worse, silently deleted as if it had been verified.
// Regression caught: a corrupt legacy row lifting the rate limit by fooling
// the retention sweep into treating unverified data as trustworthy — the
// production-facing edge of this defect class.
func TestCompactRateLimitsFailsClosedOnTamperedLegacyRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	value := wellFormedLegacyRecord(limiter, digest)
	value.Count = 999_999 // tampered after signing: breaks the HMAC.
	if err := limiter.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newRateLimitEntry(digest)
		*entry.Data = value
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	before := value.RetireAt.Add(time.Hour)
	outcome, err := limiter.CompactRateLimits(ctx, before, 10)
	if err == nil {
		t.Fatalf("compaction of a tampered legacy record succeeded: %+v", outcome)
	}
	if outcome.Processed != 0 {
		t.Fatalf("compaction processed a record it failed to validate: %+v", outcome)
	}

	// The tampered record must still be present: fail closed means the sweep
	// refuses to touch data it cannot verify, not that it silently discards it.
	if err := limiter.db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newRateLimitEntry(digest)
		return tx.Get(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatalf("tampered legacy record was removed despite failed validation: %v", err)
	}
}

// TestCompactRateLimitsRetiresWellFormedLegacyRecord is the control for the
// fail-closed test above: a genuinely valid legacy record due for retirement
// is compacted normally, proving the strict validator is not simply
// rejecting everything.
func TestCompactRateLimitsRetiresWellFormedLegacyRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	limiter := legacyLimiterFixture(t)
	digest := strings.Repeat("a", sha256DigestHexLength)
	value := wellFormedLegacyRecord(limiter, digest)
	if err := limiter.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newRateLimitEntry(digest)
		*entry.Data = value
		return tx.Insert(ctx, entry.Record)
	}, dal.TxWithIsolationLevel(dal.TxSerializable)); err != nil {
		t.Fatal(err)
	}

	before := value.RetireAt.Add(time.Hour)
	outcome, err := limiter.CompactRateLimits(ctx, before, 10)
	if err != nil || outcome.Processed != 1 {
		t.Fatalf("compaction of a well-formed legacy record = %+v, %v", outcome, err)
	}
}
