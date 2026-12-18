package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nnaper/internal/auth"
	"nnaper/internal/config"
)

func TestHandleGetJobsConcurrentSnapshotNoRace(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &config.Config{
		UploadDir:       filepath.Join(tmpDir, "uploads"),
		HistoryFile:     filepath.Join(tmpDir, "history.json"),
		OSRMURL:         "http://127.0.0.1:59999",
		OSRMConcurrency: 2,
		MatchChunkSize:  10,
	}
	mgr := NewManager(nil, cfg, nil)
	defer mgr.Shutdown(time.Second)

	userID := "550e8400-e29b-41d4-a716-446655440000"
	jobID := "550e8400-e29b-41d4-a716-446655440001"
	mgr.mu.Lock()
	mgr.jobs[jobID] = &JobRecord{
		JobID:     jobID,
		UserID:    userID,
		Status:    "running",
		Stage:     "parsing",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	mgr.mu.Unlock()

	var wg sync.WaitGroup
	// Concurrent writer simulating OnProgress mutations
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			mgr.mu.Lock()
			j := mgr.jobs[jobID]
			j.Percent = i % 100
			j.Message = "progress"
			j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			mgr.mu.Unlock()
		}
	}()

	// Concurrent readers calling HandleGetJobs
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				req := httptest.NewRequest(http.MethodGet, "/api/parser/jobs", nil)
				req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: userID}))
				rec := httptest.NewRecorder()
				mgr.HandleGetJobs(rec, req)
				if rec.Code != http.StatusOK {
					t.Errorf("expected 200, got %d", rec.Code)
				}
			}
		}()
	}

	wg.Wait()
}
