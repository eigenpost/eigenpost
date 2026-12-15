// Package ttlcache keeps values for a while, in a map of bounded size. The
// caller passes the time, so each keeps its own clock.
package ttlcache

import (
	"sync"
	"time"
)

// Cache keeps at most max values, each until its expiry. It is safe for
// concurrent use.
type Cache[K comparable, V any] struct {
	max int

	mu      sync.Mutex
	entries map[K]entry[V]
}

type entry[V any] struct {
	value   V
	expires time.Time
}

// New makes a cache of at most max values.
func New[K comparable, V any](max int) *Cache[K, V] {
	return &Cache[K, V]{max: max, entries: map[K]entry[V]{}}
}

// Get returns k's value, unless none is kept or it expired by now.
func (c *Cache[K, V]) Get(k K, now time.Time) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || !now.Before(e.expires) {
		var zero V
		return zero, false
	}
	return e.value, true
}

// Put keeps v for k for ttl from now. A full cache first drops what expired,
// then, still full, any one value.
func (c *Cache[K, V]) Put(k K, v V, now time.Time, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[k]; !ok && len(c.entries) >= c.max {
		for old, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, old)
			}
		}
		for old := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, old)
		}
	}
	c.entries[k] = entry[V]{value: v, expires: now.Add(ttl)}
}
