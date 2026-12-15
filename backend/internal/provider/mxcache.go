package provider

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/eigenpost/webmail/backend/internal/ttlcache"
)

// MX answers are kept as discovery keeps its results: an answer (or "no such
// domain") for an hour, any other failure for a minute, so a burst of
// sign-in pages for the same lists costs one round of lookups.
const (
	mxCacheTTL        = time.Hour
	mxCacheFailureTTL = time.Minute
	mxCacheMaxEntries = 4096
)

// MXCache is an MXResolver that remembers the answers of another. A lookup
// cut short by its caller's context is never kept. It is safe for
// concurrent use.
type MXCache struct {
	resolver MXResolver
	now      func() time.Time
	entries  *ttlcache.Cache[string, mxEntry]
}

type mxEntry struct {
	records []*net.MX
	err     error
}

// NewMXCache caches resolver's answers.
func NewMXCache(resolver MXResolver) *MXCache {
	return &MXCache{resolver: resolver, now: time.Now, entries: ttlcache.New[string, mxEntry](mxCacheMaxEntries)}
}

// LookupMX answers from the cache, else asks the resolver and keeps its
// answer.
func (c *MXCache) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if e, ok := c.entries.Get(name, c.now()); ok {
		return e.records, e.err
	}

	records, err := c.resolver.LookupMX(ctx, name)
	if err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return records, err
	}
	ttl := mxCacheTTL
	var dnsErr *net.DNSError
	if err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
		ttl = mxCacheFailureTTL
	}
	c.entries.Put(name, mxEntry{records: records, err: err}, c.now(), ttl)
	return records, err
}
