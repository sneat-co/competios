package production

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/dal4competios"
	"github.com/sneat-co/competios/backend/leaderboards"
	"google.golang.org/api/googleapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type LeaderboardConfig struct {
	DB               dal.DB
	Objects          dal4competios.LeaderboardObjects
	StorageClient    *storage.Client
	PrivateBucket    string
	DeliveryGate     dal4competios.LeaderboardDeliveryGate
	BindingAuthority dal4competios.LeaderboardBindingAuthority
	RateLimiter      leaderboards.RateLimiter
	RateLimitPolicy  api4competios.RateLimitPolicy
	DeploymentScope  string
	Key              []byte
	Now              func() time.Time
}

type LeaderboardApplication struct {
	Service *leaderboards.Service
	Workers dal4competios.LeaderboardViews
}

func (a *LeaderboardApplication) Handler(authenticate api4competios.LeaderboardAuthenticator) http.Handler {
	return api4competios.NewLeaderboardHandler(a.Service, authenticate)
}

// NewLeaderboards composes the dedicated ordinary-game service. It never uses
// the contest ingress or substitutes a process-local repository or limiter.
func NewLeaderboards(config LeaderboardConfig) (*LeaderboardApplication, error) {
	if config.DB == nil || config.BindingAuthority == nil {
		return nil, errors.New("competios leaderboards: incomplete authority or durable store")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Objects == nil {
		if config.StorageClient == nil || strings.TrimSpace(config.PrivateBucket) == "" {
			return nil, errors.New("competios leaderboards: private publication storage required")
		}
		config.Objects = &leaderboardObjectCache{
			objects: GCSLeaderboardObjects{Bucket: config.StorageClient.Bucket(config.PrivateBucket)},
			now:     time.Now, entries: make(map[string]*list.Element), max: leaderboardArtifactCacheSize,
		}
	}
	if config.DeliveryGate == nil {
		config.DeliveryGate = BoundedLeaderboardDeliveryGate{}
	}
	if config.RateLimiter == nil {
		limiter, err := dal4competios.NewRateLimiter(dal4competios.RateLimiterConfig{
			DB: config.DB, Policy: config.RateLimitPolicy,
			DeploymentScope: config.DeploymentScope, IdentityKey: config.Key, Now: config.Now,
		})
		if err != nil {
			return nil, err
		}
		config.RateLimiter = leaderboardQuota{limiter}
	}
	repository := dal4competios.LeaderboardRepository{DB: config.DB}
	views := (dal4competios.LeaderboardViews{Repository: repository, Objects: config.Objects, Gate: config.DeliveryGate, Now: config.Now}).WithReadCohorts()
	identity := dal4competios.LeaderboardIdentity{Views: views, Authority: config.BindingAuthority}
	service, err := leaderboards.New(repository, views, identity, config.RateLimiter, config.Key, config.Now)
	if err != nil {
		return nil, err
	}
	return &LeaderboardApplication{Service: service, Workers: views}, nil
}

type leaderboardQuota struct{ limiter api4competios.RateLimiter }

func (q leaderboardQuota) Allow(ctx context.Context, operation, boardID, actor string) error {
	err := q.limiter.Allow(ctx, api4competios.RateLimitRequest{
		Principal: api4competios.Principal{Subject: actor},
		Client:    api4competios.TrustedClient{ID: boardID},
		Route:     "leaderboards/" + operation,
	})
	if errors.Is(err, api4competios.ErrRateLimited) {
		return leaderboards.ErrThrottled
	}
	return err
}

type GCSLeaderboardObjects struct{ Bucket *storage.BucketHandle }

func (g GCSLeaderboardObjects) Get(ctx context.Context, key string) ([]byte, error) {
	reader, err := g.Bucket.Object(key).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, leaderboards.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	const maxBytes = 100 << 10
	body, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	err = errors.Join(err, reader.Close())
	if len(body) > maxBytes {
		return nil, leaderboards.ErrUnavailable
	}
	return body, err
}

func (g GCSLeaderboardObjects) PutImmutable(ctx context.Context, key string, body []byte) error {
	w := g.Bucket.Object(key).If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
	w.ContentType = "application/json"
	w.CacheControl = "private, no-store"
	w.ChunkSize = 0
	_, writeErr := w.Write(body)
	err := errors.Join(writeErr, w.Close())
	if err == nil {
		return nil
	}
	var apiError *googleapi.Error
	httpPrecondition := errors.As(err, &apiError) && apiError.Code == http.StatusPreconditionFailed
	grpcCode := status.Code(err)
	if !httpPrecondition && grpcCode != codes.FailedPrecondition && grpcCode != codes.AlreadyExists {
		return err
	}
	existing, readErr := g.Get(ctx, key)
	if readErr != nil {
		return readErr
	}
	if !bytes.Equal(existing, body) {
		return leaderboards.ErrConflict
	}
	return nil
}

// BoundedLeaderboardDeliveryGate works across instances without process-local
// permit state. The repository rechecks the durable epoch before each admitted
// delivery. Every supported HTTP origin and proxy must bound response commits
// to LeaderboardResponseWindow from request admission. After advancing the
// durable epoch, wait a full permit interval before acknowledging tightening.
type BoundedLeaderboardDeliveryGate struct{}

func (BoundedLeaderboardDeliveryGate) Deliver(ctx context.Context, _ dal4competios.LeaderboardDeliveryScope, _ int64, deliver func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return deliver()
}

func (BoundedLeaderboardDeliveryGate) Fence(ctx context.Context, _ dal4competios.LeaderboardDeliveryScope, _ int64) error {
	timer := time.NewTimer(api4competios.LeaderboardResponseWindow)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
