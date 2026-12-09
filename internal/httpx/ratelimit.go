package httpx

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// RateLimiter implements a bounded per-client token-bucket HTTP middleware.
type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*bucket
	ratePerSec  float64
	burst       float64
	maxEntries  int
	staleAfter  time.Duration
	lastCleanup time.Time
	now         func() time.Time
}

// NewRateLimiter creates a rate limiter allowing ratePerMin requests per minute with the given burst.
func NewRateLimiter(ratePerMin float64, burst int) *RateLimiter {
	if ratePerMin <= 0 {
		ratePerMin = 60
	}
	if burst <= 0 {
		burst = 1
	}
	return &RateLimiter{
		buckets:     make(map[string]*bucket),
		ratePerSec:  ratePerMin / 60.0,
		burst:       float64(burst),
		maxEntries:  10000,
		staleAfter:  15 * time.Minute,
		lastCleanup: time.Now(),
		now:         time.Now,
	}
}

// Allow checks if key is allowed to make a request and returns (allowed, retryAfterSeconds).
func (rl *RateLimiter) Allow(key string) (bool, int) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.now()
	if now.Sub(rl.lastCleanup) > 5*time.Minute || len(rl.buckets) >= rl.maxEntries {
		for k, b := range rl.buckets {
			if now.Sub(b.lastSeen) > rl.staleAfter {
				delete(rl.buckets, k)
			}
		}
		// If still full (e.g. IP flood), drop oldest half arbitrarily to bound RAM
		if len(rl.buckets) >= rl.maxEntries {
			for k := range rl.buckets {
				delete(rl.buckets, k)
				if len(rl.buckets) < rl.maxEntries/2 {
					break
				}
			}
		}
		rl.lastCleanup = now
	}

	b, ok := rl.buckets[key]
	if !ok {
		b = &bucket{tokens: rl.burst, lastSeen: now}
		rl.buckets[key] = b
	} else {
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(rl.burst, b.tokens+elapsed*rl.ratePerSec)
		}
		b.lastSeen = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := (1.0 - b.tokens) / rl.ratePerSec
	retryAfter := int(math.Ceil(needed))
	if retryAfter < 1 {
		retryAfter = 1
	}
	return false, retryAfter
}

// Middleware wraps an HTTP handler with per-IP rate limiting.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r)
		allowed, retryAfter := rl.Allow(ip)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			WriteError(w, http.StatusTooManyRequests, "Zbyt wiele żądań. Spróbuj ponownie za chwilę.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ClientIP extracts a clean IP string from r.RemoteAddr (which chi's RealIP already normalizes).
func ClientIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return host
	}
	if addr == "" {
		return "unknown"
	}
	return addr
}
