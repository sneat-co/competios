package grants

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// stubKey is KeyMaterial whose parts disagree, as a faulty key provider would.
type stubKey struct {
	id  string
	key any
}

func (k stubKey) KeyID() string           { return k.id }
func (stubKey) Method() jwt.SigningMethod { return jwt.SigningMethodHS256 }
func (k stubKey) Key() any                { return k.key }

func TestIssuerFailsClosedOnUnusableKeyMaterial(t *testing.T) {
	t.Parallel()
	secret := testHMACKey(t, "kid").Key()
	for name, test := range map[string]struct {
		key  stubKey
		want error
	}{
		"key without an ID":              {stubKey{key: secret}, contract4competios.ErrInvalidGrant},
		"key of the wrong type for HMAC": {stubKey{id: "kid", key: "not bytes"}, jwt.ErrInvalidKeyType},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			issuer, err := NewIssuer(chessDirection(t, test.key, nil))
			if err != nil {
				t.Fatal(err)
			}
			issued, err := issuer.IssueOperationGrant(t.Context(), requestForPurpose(contract4competios.GrantPurposeContestLaunch))
			if !errors.Is(err, test.want) || issued != (contract4competios.IssuedOperationAccessToken{}) {
				t.Fatalf("issue = %+v, %v; want no token and %v", issued, err, test.want)
			}
		})
	}
}

func TestVerifierRejectsSignedButMalformedClaims(t *testing.T) {
	t.Parallel()
	key := testHMACKey(t, "kid")
	direction := chessDirection(t, key, NewMemoryReplayStore(testClock))
	verifier, err := NewVerifier(direction)
	if err != nil {
		t.Fatal(err)
	}
	valid := grantForSigning(t, direction, key, requestForPurpose(contract4competios.GrantPurposeContestLaunch), testFixtureTime)
	for name, test := range map[string]struct {
		mutate    func(*accessTokenClaims)
		malformed bool
	}{
		"second audience": {func(c *accessTokenClaims) { c.Audience = append(c.Audience, "another-service") }, true},
		"no issued-at":    {func(c *accessTokenClaims) { c.IssuedAt = nil }, false},
		"no contest":      {func(c *accessTokenClaims) { c.ContestID = "" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			claims := valid
			claims.Audience = append(jwt.ClaimStrings(nil), valid.Audience...)
			test.mutate(&claims)
			token := jwt.NewWithClaims(key.Method(), claims)
			token.Header["kid"], token.Header["typ"] = key.KeyID(), tokenTypeHeader
			signed, err := token.SignedString(key.Key())
			if err != nil {
				t.Fatal(err)
			}
			_, err = verifier.VerifyOperationGrant(t.Context(), contract4competios.EncodedAccessToken(signed))
			if !errors.Is(err, contract4competios.ErrInvalidGrant) || errors.Is(err, ErrMalformedClaims) != test.malformed {
				t.Fatalf("err = %v, want ErrInvalidGrant (malformed claims: %t)", err, test.malformed)
			}
		})
	}
}

func TestDirectionUsesWallClockByDefault(t *testing.T) {
	t.Parallel()
	before := time.Now()
	got := Direction{}.now()
	if got.Before(before) || got.After(time.Now()) || got.Location() != time.UTC {
		t.Fatalf("now() = %v, want the current time in UTC", got)
	}
}

// unreadableDB fails every transactional Get.
type unreadableDB struct {
	dal.DB
	err error
}

type unreadableTx struct {
	dal.ReadwriteTransaction
	err error
}

func (db unreadableDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, options ...dal.TransactionOption) error {
	return db.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return f(ctx, unreadableTx{tx, db.err})
	}, options...)
}

func (tx unreadableTx) Get(context.Context, record.Record) error { return tx.err }

func TestDalgoReplayStoreReportsReadFailureAndConsumesNothing(t *testing.T) {
	t.Parallel()
	db, unavailable := sneatcoretesting.NewInMemoryTestDB(), errors.New("store unavailable")
	broken, err := NewDalgoReplayStore(unreadableDB{db, unavailable}, testClock)
	if err != nil {
		t.Fatal(err)
	}
	if err = broken.Seen(t.Context(), "jti", testFixtureTime); !errors.Is(err, unavailable) {
		t.Fatalf("Seen = %v, want the read failure", err)
	}
	healthy, err := NewDalgoReplayStore(db, testClock)
	if err != nil {
		t.Fatal(err)
	}
	if err = healthy.Seen(t.Context(), "jti", testFixtureTime); err != nil {
		t.Fatalf("the failed attempt consumed the token: %v", err)
	}
}
