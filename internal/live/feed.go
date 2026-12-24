package live

import (
	"context"
	"sync"
	"time"
)

// feed keeps one upstream dataset in memory. After a failed refresh it serves the previous copy
// and waits before asking again, so an outage neither empties the map nor floods the source.
type feed[T any] struct {
	mu    sync.Mutex
	value T
	ok    bool
	err   error
	next  time.Time
}

const feedRetryAfter = 2 * time.Minute

func (f *feed[T]) get(ctx context.Context, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.next) {
		if f.ok {
			return f.value, nil
		}
		return f.value, f.err
	}
	// Zamknięcie karty przez jednego użytkownika nie przerywa pobierania dla pozostałych.
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	v, err := load(loadCtx)
	if err != nil {
		f.err, f.next = err, time.Now().Add(feedRetryAfter)
		if f.ok {
			return f.value, nil
		}
		return f.value, err
	}
	f.value, f.ok, f.err, f.next = v, true, nil, time.Now().Add(ttl)
	return v, nil
}
