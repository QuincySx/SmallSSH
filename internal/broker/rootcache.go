package broker

import (
	"strings"
	"sync"
	"time"
)

// A mutation used to spend two SFTP round trips per protected root — eleven of
// them by default — before touching the file it was approved for. The roots are
// the owner's configuration, so their canonical form is cached briefly; a policy
// change drops it, and a link swapped after the fact is still caught because the
// path under the root is resolved every time.
const (
	protectedRootsTTL = 30 * time.Second
	// Every distinct profile, route and policy is its own key; the bound keeps
	// a long-running broker from collecting them.
	protectedRootsMax = 256
)

type protectedRootEntry struct {
	canonical []string
	expires   time.Time
}

type protectedRootKey struct {
	lease poolLease
	roots string
}

type protectedRootCache struct {
	mu      sync.Mutex
	entries map[protectedRootKey]protectedRootEntry
	now     func() time.Time
}

func (c *protectedRootCache) get(key protectedRootKey) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || !c.clock().Before(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.canonical, true
}

func (c *protectedRootCache) put(key protectedRootKey, canonical []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[protectedRootKey]protectedRootEntry{}
	}
	now := c.clock()
	if _, ok := c.entries[key]; !ok && len(c.entries) >= protectedRootsMax {
		c.sweepLocked(now)
		for len(c.entries) >= protectedRootsMax {
			c.evictOldestLocked()
		}
	}
	c.entries[key] = protectedRootEntry{canonical: canonical, expires: now.Add(protectedRootsTTL)}
}

// sweep drops expired entries that no later lookup came back for.
func (c *protectedRootCache) sweep() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked(c.clock())
}

func (c *protectedRootCache) sweepLocked(now time.Time) {
	for key, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, key)
		}
	}
}

func (c *protectedRootCache) evictOldestLocked() {
	var oldest protectedRootKey
	var expires time.Time
	found := false
	for key, entry := range c.entries {
		if !found || entry.expires.Before(expires) {
			oldest, expires, found = key, entry.expires, true
		}
	}
	if found {
		delete(c.entries, oldest)
	}
}

// clear drops every entry, for a policy change, a profile update or a lock.
// clock is the cache's time source, overridable in tests.
func (c *protectedRootCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *protectedRootCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
}

func rootCacheKey(lease poolLease, roots []string) protectedRootKey {
	return protectedRootKey{lease: lease, roots: strings.Join(roots, "\x00")}
}
