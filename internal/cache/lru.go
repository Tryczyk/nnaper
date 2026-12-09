package cache

import (
	"container/list"
	"strings"
	"sync"
	"time"
)

type entry[V any] struct {
	key       string
	value     V
	sizeBytes int64
	expiresAt time.Time
}

// LRU is a thread-safe generic LRU cache with entry count, byte-size bounds, optional TTL,
// and targeted prefix/user invalidation. Uses a single sync.Mutex (avoiding RLock->Lock churn).
type LRU[V any] struct {
	mu          sync.Mutex
	maxEntries  int
	maxBytes    int64
	curBytes    int64
	defaultTTL  time.Duration
	items       map[string]*list.Element
	order       *list.List
	sizeOf      func(V) int64
	now         func() time.Time
}

// NewLRU constructs a bounded LRU cache. maxBytes <= 0 disables byte accounting.
// defaultTTL <= 0 disables expiration.
func NewLRU[V any](maxEntries int, maxBytes int64, defaultTTL time.Duration, sizeOf func(V) int64) *LRU[V] {
	if maxEntries <= 0 {
		maxEntries = 1024
	}
	if sizeOf == nil {
		sizeOf = func(V) int64 { return 0 }
	}
	return &LRU[V]{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		defaultTTL: defaultTTL,
		items:      make(map[string]*list.Element, min(maxEntries, 1024)),
		order:      list.New(),
		sizeOf:     sizeOf,
		now:        time.Now,
	}
}

// Get retrieves key, updating LRU recency if present and unexpired.
func (c *LRU[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var zero V
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	ent := el.Value.(*entry[V])
	if !ent.expiresAt.IsZero() && c.now().After(ent.expiresAt) {
		c.removeElementLocked(el)
		return zero, false
	}
	c.order.MoveToFront(el)
	return ent.value, true
}

// Set inserts or updates key with the default TTL.
func (c *LRU[V]) Set(key string, value V) {
	c.SetWithTTL(key, value, c.defaultTTL)
}

// SetWithTTL inserts or updates key with an explicit TTL (<= 0 means no expiry).
func (c *LRU[V]) SetWithTTL(key string, value V, ttl time.Duration) {
	sz := c.sizeOf(value)
	if sz < 0 {
		sz = 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Do not cache single items larger than the whole byte budget.
	if c.maxBytes > 0 && sz > c.maxBytes {
		if el, ok := c.items[key]; ok {
			c.removeElementLocked(el)
		}
		return
	}

	var exp time.Time
	if ttl > 0 {
		exp = c.now().Add(ttl)
	}

	if el, ok := c.items[key]; ok {
		ent := el.Value.(*entry[V])
		c.curBytes -= ent.sizeBytes
		ent.value = value
		ent.sizeBytes = sz
		ent.expiresAt = exp
		c.curBytes += sz
		c.order.MoveToFront(el)
	} else {
		ent := &entry[V]{
			key:       key,
			value:     value,
			sizeBytes: sz,
			expiresAt: exp,
		}
		el := c.order.PushFront(ent)
		c.items[key] = el
		c.curBytes += sz
	}

	c.evictLocked()
}

// Delete removes a single key.
func (c *LRU[V]) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.removeElementLocked(el)
	}
}

// InvalidatePrefix removes all entries whose keys start with prefix (e.g. "user:<uuid>|").
func (c *LRU[V]) InvalidatePrefix(prefix string) int {
	if prefix == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for k, el := range c.items {
		if strings.HasPrefix(k, prefix) {
			c.removeElementLocked(el)
			removed++
		}
	}
	return removed
}

// Clear removes every entry from the cache.
func (c *LRU[V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*list.Element)
	c.order.Init()
	c.curBytes = 0
}

// Len returns the current number of entries.
func (c *LRU[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

// Bytes returns the current accounted byte usage.
func (c *LRU[V]) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBytes
}

func (c *LRU[V]) removeElementLocked(el *list.Element) {
	ent := el.Value.(*entry[V])
	c.order.Remove(el)
	delete(c.items, ent.key)
	c.curBytes -= ent.sizeBytes
	if c.curBytes < 0 {
		c.curBytes = 0
	}
}

func (c *LRU[V]) evictLocked() {
	for len(c.items) > c.maxEntries || (c.maxBytes > 0 && c.curBytes > c.maxBytes) {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeElementLocked(back)
	}
}
