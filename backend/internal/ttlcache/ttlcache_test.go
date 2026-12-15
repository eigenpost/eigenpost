package ttlcache

import (
	"testing"
	"time"
)

func TestCache(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New[string, int](2)
	c.Put("a", 1, now, time.Minute)
	c.Put("b", 2, now, time.Hour)
	if v, ok := c.Get("a", now.Add(59*time.Second)); !ok || v != 1 {
		t.Errorf("a before it expires = %d %v", v, ok)
	}
	if _, ok := c.Get("a", now.Add(time.Minute)); ok {
		t.Error("a kept past its minute")
	}

	// Full: the expired one goes first.
	later := now.Add(2 * time.Minute)
	c.Put("c", 3, later, time.Hour)
	if _, ok := c.Get("b", later); !ok {
		t.Error("b dropped while a had expired")
	}
	// Full of live values: one goes, and the cap holds.
	c.Put("d", 4, later, time.Hour)
	if v, ok := c.Get("d", later); !ok || v != 4 || len(c.entries) != 2 {
		t.Errorf("d = %d %v with %d kept, want 4 with 2 kept", v, ok, len(c.entries))
	}
}
