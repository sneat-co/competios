package leaderboards

import (
	"context"
	"sync"
	"time"
)

const authoritativeReadCohortDelay = 2 * time.Millisecond
const authoritativeReadTimeout = 500 * time.Millisecond

// ReadCohorts briefly coalesces identical, scope-only backing reads. It is
// deliberately not a cache: admissions close before the authoritative read
// starts. Never use it to share a viewer identity, access decision, or mutation.
type ReadCohorts[K comparable, V any] struct {
	mu   sync.Mutex
	open map[K]*readCohort[V]
}

type readCohort[V any] struct {
	done  chan struct{}
	value V
	err   error
}

func (c *ReadCohorts[K, V]) Read(ctx context.Context, key K, load func(context.Context) (V, error)) (V, error) {
	if err := ctx.Err(); err != nil {
		var zero V
		return zero, err
	}
	c.mu.Lock()
	batch := c.open[key]
	if batch == nil {
		if len(c.open) >= 512 {
			c.mu.Unlock()
			return load(ctx)
		}
		if c.open == nil {
			c.open = make(map[K]*readCohort[V])
		}
		batch = &readCohort[V]{done: make(chan struct{})}
		c.open[key] = batch
		go c.read(context.WithoutCancel(ctx), key, batch, load)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	case <-batch.done:
		return batch.value, batch.err
	}
}

func (c *ReadCohorts[K, V]) read(ctx context.Context, key K, batch *readCohort[V], load func(context.Context) (V, error)) {
	timer := time.NewTimer(authoritativeReadCohortDelay)
	<-timer.C
	c.mu.Lock()
	delete(c.open, key)
	c.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, authoritativeReadTimeout)
	defer cancel()
	batch.value, batch.err = load(readCtx)
	close(batch.done)
}
