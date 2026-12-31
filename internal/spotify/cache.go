package spotify

import (
	"sync"
	"time"
)

// cacheEntry is one decoded Web API answer, kept for the session only.
type cacheEntry struct {
	value   any
	etag    string
	expires time.Time
	used    time.Time
}

// memCache is the small session cache the Developer Terms allow ("temporary
// caching of metadata and cover art", section IV.3.2). It lives in memory,
// is bounded, and is emptied on sign-out; nothing in it ever reaches disk.
type memCache struct {
	mu      sync.Mutex
	max     int
	entries map[string]*cacheEntry
}

func newMemCache(max int) *memCache {
	return &memCache{max: max, entries: make(map[string]*cacheEntry)}
}

// get returns the entry and whether it is still fresh. A stale entry is
// returned too: its ETag lets the next request ask "has this changed?".
func (c *memCache) get(key string, now time.Time) (e *cacheEntry, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e = c.entries[key]
	if e == nil {
		return nil, false
	}
	e.used = now
	return e, now.Before(e.expires)
}

func (c *memCache) put(key string, value any, etag string, ttl time.Duration, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.max {
		if _, ok := c.entries[key]; !ok {
			c.evictLocked()
		}
	}
	c.entries[key] = &cacheEntry{value: value, etag: etag, expires: now.Add(ttl), used: now}
}

// touch extends an entry after Spotify answered 304 Not Modified.
func (c *memCache) touch(key string, ttl time.Duration, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		e.expires = now.Add(ttl)
		e.used = now
	}
}

// evictLocked drops the least recently used entry.
func (c *memCache) evictLocked() {
	var oldestKey string
	var oldest time.Time
	for k, e := range c.entries {
		if oldestKey == "" || e.used.Before(oldest) {
			oldestKey, oldest = k, e.used
		}
	}
	delete(c.entries, oldestKey)
}

func (c *memCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*cacheEntry)
}

func (c *memCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
