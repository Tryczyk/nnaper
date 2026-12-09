package cache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestLRUBoundsAndEviction(t *testing.T) {
	c := NewLRU[[]byte](3, 10, 0, func(b []byte) int64 { return int64(len(b)) })
	c.Set("u1|a", []byte("1234"))
	c.Set("u1|b", []byte("1234"))
	c.Set("u2|c", []byte("1234")) // total 12 > 10 -> evicts u1|a

	if _, ok := c.Get("u1|a"); ok {
		t.Fatal("expected u1|a to be evicted by byte cap")
	}
	if _, ok := c.Get("u1|b"); !ok {
		t.Fatal("expected u1|b to remain")
	}
	if c.Bytes() != 8 {
		t.Fatalf("expected 8 bytes, got %d", c.Bytes())
	}

	// Single oversized item should not be cached
	c.Set("big", make([]byte, 20))
	if _, ok := c.Get("big"); ok {
		t.Fatal("oversized item should not be stored")
	}

	// Prefix invalidation removes only matching user
	removed := c.InvalidatePrefix("u1|")
	if removed != 1 {
		t.Fatalf("expected 1 removed, got %d", removed)
	}
	if _, ok := c.Get("u1|b"); ok {
		t.Fatal("expected u1|b invalidated")
	}
	if _, ok := c.Get("u2|c"); !ok {
		t.Fatal("expected u2|c untouched")
	}
}

func TestLRUTTL(t *testing.T) {
	c := NewLRU[string](10, 0, 5*time.Second, nil)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	c.Set("k", "v")
	if v, ok := c.Get("k"); !ok || v != "v" {
		t.Fatalf("expected hit, got %q %v", v, ok)
	}
	now = now.Add(6 * time.Second)
	if _, ok := c.Get("k"); ok {
		t.Fatal("expected expired entry")
	}
}

func TestLRUConcurrentAccess(t *testing.T) {
	c := NewLRU[[]byte](64, 4096, time.Minute, func(b []byte) int64 { return int64(len(b)) })
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				k := fmt.Sprintf("u%d|%d", id%3, i%40)
				c.Set(k, []byte("payload"))
				c.Get(k)
				if i%25 == 0 {
					c.InvalidatePrefix(fmt.Sprintf("u%d|", id%3))
				}
			}
		}(g)
	}
	wg.Wait()
}
