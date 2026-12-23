package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Regression: Shutdown used to close persistCh while jobs were still reporting
// their final state, which panicked with "send on closed channel".
func TestShutdownWaitsForJobsBeforeClosingPersistQueue(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://x:x@127.0.0.1:1/x?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		pool: pool, appCtx: ctx, appCancel: cancel,
		sem:         make(chan struct{}), // full: every job stays queued
		jobs:        map[string]*JobRecord{},
		lastPersist: map[string]time.Time{},
		persistCh:   make(chan JobRecord, 256),
	}
	m.persistWG.Add(1)
	go m.persistenceLoop()

	for _, id := range []string{"a", "b", "c"} {
		m.jobs[id] = &JobRecord{JobID: id, UserID: "u", Status: "queued"}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			<-m.appCtx.Done()
			time.Sleep(50 * time.Millisecond)
			m.markJobFailed(id, "stop")
		}()
	}

	m.Shutdown(5 * time.Second)
	m.Shutdown(time.Second) // idempotent

	for id, j := range m.jobs {
		if j.Status != "error" {
			t.Errorf("job %s: status %q, want error", id, j.Status)
		}
	}
	m.markJobFailed("a", "late") // a late update must be ignored, not panic
}
