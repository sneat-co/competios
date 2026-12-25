package dal4competios

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/api4competios"
)

const (
	rateLimitsCollection  = "rateLimits"
	legacyRateLimitSchema = 1
	rateLimitSchema       = 2
	maxRateLimitSweep     = 100
)

// RateLimiterConfig contains the Competios-owned durable limiter inputs. The
// host supplies only immutable policy and deployment configuration; callers'
// principals and trusted clients are never persisted in raw form.
type RateLimiterConfig struct {
	DB              dal.DB
	Policy          api4competios.RateLimitPolicy
	DeploymentScope string
	IdentityKey     []byte
	Now             func() time.Time
}

// RateLimitCompactionOutcome reports bounded retention work. More indicates
// that another invocation is needed; it is not an authorization decision.
type RateLimitCompactionOutcome struct {
	Processed int
	More      bool
}

// RateLimiter persists one signed fixed-window counter per exact
// principal/client/route tuple. Its document ID is a keyed digest, so neither
// identity nor client secret becomes enumerable from Firestore paths.
type RateLimiter struct {
	db              dal.DB
	policy          api4competios.RateLimitPolicy
	deploymentScope string
	identityKey     []byte
	now             func() time.Time
}

var _ api4competios.RateLimiter = (*RateLimiter)(nil)

func NewRateLimiter(config RateLimiterConfig) (*RateLimiter, error) {
	if config.DB == nil || !validRateLimitPolicy(config.Policy) || config.DeploymentScope == "" || len(config.DeploymentScope) > 128 || len(config.IdentityKey) < 32 || config.Now == nil {
		return nil, errors.New("competios rate limiter: incomplete configuration")
	}
	return &RateLimiter{db: config.DB, policy: config.Policy, deploymentScope: config.DeploymentScope, identityKey: append([]byte(nil), config.IdentityKey...), now: config.Now}, nil
}

func validRateLimitPolicy(policy api4competios.RateLimitPolicy) bool {
	return boundedPolicyVersion(policy.Version) &&
		policy.Window >= time.Second && policy.Window <= 24*time.Hour &&
		policy.MaxRequests >= 1 && policy.MaxRequests <= 100_000 &&
		policy.Retention >= policy.Window && policy.Retention <= 90*24*time.Hour
}

func boundedPolicyVersion(value string) bool {
	return utf8.ValidString(value) && len(value) > 0 && len(value) <= 128
}

func validRateLimitRequest(request api4competios.RateLimitRequest) bool {
	return boundedIdentityPart(request.Principal.Subject) && boundedIdentityPart(request.Client.ID) &&
		utf8.ValidString(request.Route) && len(request.Route) > 0 && len(request.Route) <= 256
}

func boundedIdentityPart(value string) bool {
	return utf8.ValidString(value) && len(value) > 0 && len(value) <= 256
}

type persistedRateLimit struct {
	Schema         int       `firestore:"schema" json:"schema"`
	ScopeDigest    string    `firestore:"scopeDigest" json:"scopeDigest"`
	PolicyDigest   string    `firestore:"policyDigest" json:"policyDigest"`
	PolicyVersion  string    `firestore:"policyVersion" json:"policyVersion"`
	BucketStart    time.Time `firestore:"bucketStart" json:"bucketStart"`
	WindowNanos    int64     `firestore:"windowNanos" json:"windowNanos"`
	MaxRequests    int       `firestore:"maxRequests" json:"maxRequests"`
	RetentionNanos int64     `firestore:"retentionNanos" json:"retentionNanos"`
	Count          int       `firestore:"count" json:"count"`
	RetireAt       time.Time `firestore:"retireAt" json:"retireAt"`
	Signature      string    `firestore:"signature" json:"signature"`
}

type persistedRateLimitEntry = record.DataWithID[string, *persistedRateLimit]

func rateLimitKey(digest string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), rateLimitsCollection, digest)
}

func newRateLimitEntry(digest string) persistedRateLimitEntry {
	return record.NewDataWithID(digest, rateLimitKey(digest), new(persistedRateLimit))
}

func newRateLimitQueryRecord() record.Record {
	return record.NewRecordWithData(record.NewIncompleteKey(rateLimitsCollection, reflect.String, extensionKey()), new(persistedRateLimit))
}

// Allow is one serializable transition. The datastore may re-run the
// callback before commit (the Firestore SDK retries on ABORTED up to 5
// times, and dalgo2memory's upcoming default does the same), so the
// callback must derive its outcome fresh on every invocation rather than
// latching decisions in a captured variable across attempts. A second HTTP
// request is intentionally a second request: the transport supplies no
// replay key.
func (r *RateLimiter) Allow(ctx context.Context, request api4competios.RateLimitRequest) error {
	if r == nil || r.db == nil || !validRateLimitPolicy(r.policy) || len(r.identityKey) < 32 || r.now == nil || !validRateLimitRequest(request) {
		return api4competios.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := r.now().UTC()
	if now.IsZero() {
		return api4competios.ErrInvalid
	}
	bucket := now.Truncate(r.policy.Window)
	digest := r.scopeDigest(request, bucket)
	allowed := false
	err := r.db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset
		// per-attempt state first so a stale decision from an aborted
		// attempt can never survive into this attempt's outcome.
		allowed = false
		if err := txCtx.Err(); err != nil {
			return err
		}
		entry := newRateLimitEntry(digest)
		if err := tx.Get(txCtx, entry.Record); err != nil {
			if !record.IsNotFound(err) {
				return err
			}
			value := r.newRecord(digest, bucket)
			value.Count = 1
			value.Signature = r.recordSignature(value)
			*entry.Data = value
			if err := tx.Insert(txCtx, entry.Record); err != nil {
				return err
			}
			allowed = true
			return nil
		}
		value := *entry.Data
		if !r.validCurrentRecord(value, digest, bucket) {
			return api4competios.ErrInvalid
		}
		if value.Count >= r.policy.MaxRequests {
			return nil // null action: a rejected request does not extend retention.
		}
		value.Count++
		value.Signature = r.recordSignature(value)
		*entry.Data = value
		if err := tx.Set(txCtx, entry.Record); err != nil {
			return err
		}
		allowed = true
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return err
	}
	if !allowed {
		return api4competios.ErrRateLimited
	}
	return nil
}

func (r *RateLimiter) newRecord(digest string, bucket time.Time) persistedRateLimit {
	return persistedRateLimit{
		Schema: rateLimitSchema, ScopeDigest: digest, PolicyDigest: r.policyDigest(r.policy), PolicyVersion: r.policy.Version,
		BucketStart: bucket.UTC(), WindowNanos: int64(r.policy.Window), MaxRequests: r.policy.MaxRequests,
		RetentionNanos: int64(r.policy.Retention), RetireAt: bucket.Add(r.policy.Retention).UTC(),
	}
}

func (r *RateLimiter) scopeDigest(request api4competios.RateLimitRequest, bucket time.Time) string {
	mac := hmac.New(sha256.New, r.identityKey)
	writeRateLimitPart(mac, "competios:rate-limit:v2")
	writeRateLimitPart(mac, r.deploymentScope)
	writeRateLimitPart(mac, r.policyDigest(r.policy))
	writeRateLimitPart(mac, request.Principal.Subject)
	writeRateLimitPart(mac, request.Client.ID)
	writeRateLimitPart(mac, request.Route)
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], uint64(bucket.UnixNano()))
	_, _ = mac.Write(raw[:])
	return hex.EncodeToString(mac.Sum(nil))
}

func (r *RateLimiter) policyDigest(policy api4competios.RateLimitPolicy) string {
	mac := hmac.New(sha256.New, r.identityKey)
	writeRateLimitPart(mac, "competios:rate-limit-policy:v1")
	writeRateLimitPart(mac, policy.Version)
	var raw [8]byte
	for _, item := range []int64{int64(policy.Window), int64(policy.MaxRequests), int64(policy.Retention)} {
		binary.BigEndian.PutUint64(raw[:], uint64(item))
		_, _ = mac.Write(raw[:])
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func writeRateLimitPart(mac interface{ Write([]byte) (int, error) }, value string) {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], uint32(len(value)))
	_, _ = mac.Write(raw[:])
	_, _ = mac.Write([]byte(value))
}

func (r *RateLimiter) recordSignature(value persistedRateLimit) string {
	mac := hmac.New(sha256.New, r.identityKey)
	writeRateLimitPart(mac, "competios:rate-limit-record:v2")
	writeRateLimitPart(mac, value.ScopeDigest)
	writeRateLimitPart(mac, value.PolicyDigest)
	writeRateLimitPart(mac, value.PolicyVersion)
	var raw [8]byte
	for _, item := range []int64{int64(value.Schema), value.BucketStart.UnixNano(), value.WindowNanos, int64(value.MaxRequests), value.RetentionNanos, int64(value.Count), value.RetireAt.UnixNano()} {
		binary.BigEndian.PutUint64(raw[:], uint64(item))
		_, _ = mac.Write(raw[:])
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// legacyRecordSignature verifies records written by the first durable limiter
// revision. It exists only so bounded compaction can retire already-written
// counters after this schema adds authenticated policy rotation metadata.
func (r *RateLimiter) legacyRecordSignature(value persistedRateLimit) string {
	mac := hmac.New(sha256.New, r.identityKey)
	writeRateLimitPart(mac, "competios:rate-limit-record:v1")
	writeRateLimitPart(mac, value.ScopeDigest)
	var raw [8]byte
	for _, item := range []int64{int64(value.Schema), value.BucketStart.UnixNano(), value.WindowNanos, int64(value.Count), value.RetireAt.UnixNano()} {
		binary.BigEndian.PutUint64(raw[:], uint64(item))
		_, _ = mac.Write(raw[:])
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func (r *RateLimiter) recordPolicy(value persistedRateLimit) (api4competios.RateLimitPolicy, bool) {
	policy := api4competios.RateLimitPolicy{Version: value.PolicyVersion, Window: time.Duration(value.WindowNanos), MaxRequests: value.MaxRequests, Retention: time.Duration(value.RetentionNanos)}
	return policy, validRateLimitPolicy(policy)
}

// validStoredRecord verifies a persisted record against the policy it carries,
// rather than the current process policy. This permits bounded retention after
// a deliberate policy rotation while the keyed signature rejects tampering.
func (r *RateLimiter) validStoredRecord(value persistedRateLimit, digest string) bool {
	if value.Schema == legacyRateLimitSchema {
		return r.validLegacyStoredRecord(value, digest)
	}
	policy, policyOK := r.recordPolicy(value)
	if value.Schema != rateLimitSchema || value.ScopeDigest != digest || !validHash(value.ScopeDigest) || !validHash(value.PolicyDigest) || !policyOK || value.PolicyDigest != r.policyDigest(policy) || value.BucketStart.IsZero() || value.Count < 1 || value.Count > policy.MaxRequests || !value.RetireAt.Equal(value.BucketStart.Add(policy.Retention).UTC()) || !validHash(value.Signature) {
		return false
	}
	return hmac.Equal([]byte(value.Signature), []byte(r.recordSignature(value)))
}

func (r *RateLimiter) validLegacyStoredRecord(value persistedRateLimit, digest string) bool {
	retention := value.RetireAt.Sub(value.BucketStart)
	legacyPolicy := api4competios.RateLimitPolicy{Version: "legacy", Window: time.Duration(value.WindowNanos), MaxRequests: 100_000, Retention: retention}
	return value.ScopeDigest == digest && validHash(value.ScopeDigest) && value.PolicyDigest == "" && value.PolicyVersion == "" && value.MaxRequests == 0 && value.RetentionNanos == 0 && !value.BucketStart.IsZero() && value.Count >= 1 && value.Count <= legacyPolicy.MaxRequests && validRateLimitPolicy(legacyPolicy) && value.RetireAt.Equal(value.BucketStart.Add(retention).UTC()) && validHash(value.Signature) && hmac.Equal([]byte(value.Signature), []byte(r.legacyRecordSignature(value)))
}

// validCurrentRecord keeps admission strict: only a record created under the
// exact current policy may consume current-policy capacity.
func (r *RateLimiter) validCurrentRecord(value persistedRateLimit, digest string, bucket time.Time) bool {
	return value.Schema == rateLimitSchema && r.validStoredRecord(value, digest) && value.BucketStart.Equal(bucket.UTC()) &&
		value.PolicyVersion == r.policy.Version && value.WindowNanos == int64(r.policy.Window) &&
		value.MaxRequests == r.policy.MaxRequests && value.RetentionNanos == int64(r.policy.Retention) &&
		value.PolicyDigest == r.policyDigest(r.policy)
}

// CompactRateLimits deletes at most limit expired windows. It is deliberately
// separate from Allow so a normal caller never turns a traffic spike into an
// unbounded retention scan.
func (r *RateLimiter) CompactRateLimits(ctx context.Context, before time.Time, limit int) (RateLimitCompactionOutcome, error) {
	if r == nil || r.db == nil || !validRateLimitPolicy(r.policy) || len(r.identityKey) < 32 || before.IsZero() || limit < 1 || limit > maxRateLimitSweep {
		return RateLimitCompactionOutcome{}, api4competios.ErrInvalid
	}
	result := RateLimitCompactionOutcome{}
	err := r.db.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		// The transaction callback may be re-run by the datastore on a
		// retryable conflict (e.g. Firestore retries on ABORTED). Reset the
		// captured outcome first so an aborted attempt's partial Processed
		// count can never be double-counted into a later successful attempt.
		result = RateLimitCompactionOutcome{}
		query := dal.From(dal.NewCollectionRef(rateLimitsCollection, "", extensionKey())).NewQuery().
			WhereField("retireAt", dal.LessOrEqual, before.UTC()).OrderBy(dal.AscendingField("retireAt")).Limit(limit + 1).
			SelectIntoRecord(func() record.Record { return newRateLimitQueryRecord() })
		records, err := dal.ExecuteQueryAndReadAllToRecords(txCtx, query, tx, dal.WithLimit(limit+1))
		if err != nil {
			return err
		}
		result.More = len(records) > limit
		for index, item := range records {
			if index == limit {
				break
			}
			value, ok := item.Data().(*persistedRateLimit)
			digest := fmt.Sprint(item.Key().ID)
			if !ok || value == nil || !item.Key().Equal(rateLimitKey(digest)) || !validHash(digest) || !r.validStoredRecord(*value, digest) {
				return api4competios.ErrInvalid
			}
			if err := tx.Delete(txCtx, item.Key()); err != nil {
				return err
			}
			result.Processed++
		}
		return nil
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	if err != nil {
		return RateLimitCompactionOutcome{}, err
	}
	return result, nil
}
