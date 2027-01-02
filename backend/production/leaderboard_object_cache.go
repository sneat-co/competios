package production

import (
	"bytes"
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/dal4competios"
	"golang.org/x/sync/singleflight"
)

const leaderboardArtifactCacheSize = 16 << 20
const leaderboardArtifactCacheTTL = 5 * time.Minute

type cachedLeaderboardArtifact struct {
	key     string
	body    []byte
	expires time.Time
}

// The cache only serves private immutable artifacts selected by a fresh
// authoritative fence read. It never caches access decisions or private identity mappings.
type leaderboardObjectCache struct {
	objects dal4competios.LeaderboardObjects
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]*list.Element
	order   list.List
	bytes   int
	max     int
	reads   singleflight.Group
}

func (c *leaderboardObjectCache) Get(ctx context.Context, key string) ([]byte, error) {
	if body := c.cached(key); body != nil {
		return body, nil
	}
	loaded := c.reads.DoChan(key, func() (any, error) { return c.load(ctx, key) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case value := <-loaded:
		body, _ := value.Val.([]byte)
		return bytes.Clone(body), value.Err
	}
}

func (c *leaderboardObjectCache) load(ctx context.Context, key string) ([]byte, error) {
	if body := c.cached(key); body != nil {
		return body, nil
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	body, err := c.objects.Get(readCtx, key)
	if err == nil {
		c.remember(key, body)
	}
	return body, err
}

func (c *leaderboardObjectCache) cached(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire(c.now())
	entry := c.entries[key]
	if entry == nil {
		return nil
	}
	return bytes.Clone(entry.Value.(cachedLeaderboardArtifact).body)
}

func (c *leaderboardObjectCache) PutImmutable(ctx context.Context, key string, body []byte) error {
	if err := c.objects.PutImmutable(ctx, key, body); err != nil {
		return err
	}
	c.remember(key, body)
	return nil
}

func (c *leaderboardObjectCache) remember(key string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.expire(now)
	if len(body) == 0 || len(body) > c.max || c.entries[key] != nil {
		return
	}
	for c.bytes+len(body) > c.max {
		c.remove(c.order.Back())
	}
	c.entries[key] = c.order.PushFront(cachedLeaderboardArtifact{key, bytes.Clone(body), now.Add(leaderboardArtifactCacheTTL)})
	c.bytes += len(body)
}

func (c *leaderboardObjectCache) expire(now time.Time) {
	for entry := c.order.Back(); entry != nil && !now.Before(entry.Value.(cachedLeaderboardArtifact).expires); entry = c.order.Back() {
		c.remove(entry)
	}
}

func (c *leaderboardObjectCache) remove(entry *list.Element) {
	value := entry.Value.(cachedLeaderboardArtifact)
	delete(c.entries, value.key)
	c.bytes -= len(value.body)
	c.order.Remove(entry)
}
