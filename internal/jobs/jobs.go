package jobs

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log"
	"nnaper/internal/config"
	"nnaper/internal/parser"
	"nnaper/internal/tiles"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	maxConcurrentJobs = 2
	maxRetainedJobs   = 200
)

type JobRecord struct {
	JobID          string  `json:"job_id"`
	UserID         string  `json:"user_id"`
	ProfileID      string  `json:"profile_id"`
	ProfileName    string  `json:"profile_name"`
	Filename       string  `json:"filename"`
	FileSize       int64   `json:"file_size"`
	ProcessedBytes int64   `json:"processed_bytes"`
	Status         string  `json:"status"` // queued, running, done, error
	Stage          string  `json:"stage"`
	Percent        int     `json:"percent"`
	Lines          int64   `json:"lines"`
	Epochs         int64   `json:"epochs"`
	Satellites     int64   `json:"satellites"`
	ETAStr         string  `json:"eta_str"`
	ETASec         int64   `json:"eta_seconds"`
	SpeedMbS       float64 `json:"speed_mb_s"`
	Message        string  `json:"message"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
	AbortRequested bool    `json:"abort_requested"`
	Error          *string `json:"error"`
}

func (j JobRecord) clone() JobRecord {
	cp := j
	if j.Error != nil {
		s := *j.Error
		cp.Error = &s
	}
	return cp
}

type FileHistoryItem struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Epochs      int64  `json:"epochs"`
	ProfileID   string `json:"profile_id"`
	ProfileName string `json:"profile_name"`
	ParsedAt    string `json:"parsed_at"`
}

type diskSpaceWriter struct {
	w             io.Writer
	uploadDir     string
	written       int64
	lastCheck     int64
	checkInterval int64
	minFreeBytes  uint64
	maxBytes      int64
}

var errUploadTooLarge = errors.New("przesyłany plik przekracza maksymalny dopuszczalny rozmiar")

func (dsw *diskSpaceWriter) Write(p []byte) (int, error) {
	if dsw.maxBytes > 0 && dsw.written+int64(len(p)) > dsw.maxBytes {
		return 0, errUploadTooLarge
	}
	if dsw.written == 0 || dsw.written-dsw.lastCheck >= dsw.checkInterval {
		if freeBytes, err := GetFreeDiskSpace(dsw.uploadDir); err == nil && freeBytes < dsw.minFreeBytes {
			return 0, fmt.Errorf("niewystarczająca ilość wolnego miejsca na dysku (pozostało: %d MB, wymagany bufor bezpieczeństwa: %d MB)", freeBytes/(1024*1024), dsw.minFreeBytes/(1024*1024))
		}
		dsw.lastCheck = dsw.written
	}
	n, err := dsw.w.Write(p)
	dsw.written += int64(n)
	return n, err
}

type Manager struct {
	pool              *pgxpool.Pool
	cfg               *config.Config
	tiles             *tiles.Service
	onUserDataChanged func(userID string)
	parserEng         *parser.Engine

	appCtx    context.Context
	appCancel context.CancelFunc
	wg        sync.WaitGroup // zadania parsera
	persistWG sync.WaitGroup // pojedynczy worker zapisu do DB
	sem       chan struct{}

	mu          sync.RWMutex
	jobs        map[string]*JobRecord
	lastPersist map[string]time.Time
	persistCh   chan JobRecord
	closing     bool // chronione przez mu: nie przyjmujemy nowych zadań
	persistDone bool // chronione przez mu: persistCh jest zamknięty

	historyMu   sync.RWMutex
	historyFile string
	historyData map[string]map[string]FileHistoryItem
}

func NewManager(pool *pgxpool.Pool, cfg *config.Config, tilesService *tiles.Service, onUserDataChanged ...func(userID string)) *Manager {
	dbClient := parser.NewDBClientFromPool(pool)
	parserEng := parser.NewEngine(dbClient, cfg.OSRMURL, cfg.OSRMConcurrency, cfg.MatchChunkSize)

	var cb func(string)
	if len(onUserDataChanged) > 0 {
		cb = onUserDataChanged[0]
	}

	if entries, err := os.ReadDir(cfg.UploadDir); err == nil {
		cutoff := time.Now().Add(-24 * time.Hour)
		for _, entry := range entries {
			if !entry.IsDir() {
				if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
					_ = os.Remove(filepath.Join(cfg.UploadDir, entry.Name()))
				}
			}
		}
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	mgr := &Manager{
		pool:              pool,
		cfg:               cfg,
		tiles:             tilesService,
		onUserDataChanged: cb,
		parserEng:         parserEng,
		appCtx:            appCtx,
		appCancel:         appCancel,
		sem:               make(chan struct{}, maxConcurrentJobs),
		jobs:              make(map[string]*JobRecord),
		lastPersist:       make(map[string]time.Time),
		persistCh:         make(chan JobRecord, 256),
		historyFile:       cfg.HistoryFile,
		historyData:       make(map[string]map[string]FileHistoryItem),
	}
	mgr.loadHistory()
	mgr.loadJobs()

	// Single ordered DB persistence worker eliminates out-of-order status regressions & pool storms.
	mgr.persistWG.Add(1)
	go mgr.persistenceLoop()

	return mgr
}

type QueueStats struct {
	Total         int `json:"total"`
	Queued        int `json:"queued"`
	Running       int `json:"running"`
	Done          int `json:"done"`
	Error         int `json:"error"`
	PersistBuffer int `json:"persist_buffer"`
}

// QueueStats zwraca aktualne statystyki kolejki zadań parsera bez ujawniania danych użytkowników.
func (m *Manager) QueueStats() QueueStats {
	if m == nil {
		return QueueStats{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	stats := QueueStats{
		Total:         len(m.jobs),
		PersistBuffer: len(m.persistCh),
	}
	for _, j := range m.jobs {
		switch j.Status {
		case "queued":
			stats.Queued++
		case "running":
			stats.Running++
		case "done":
			stats.Done++
		case "error":
			stats.Error++
		}
	}
	return stats
}

// Shutdown cancels active parsing jobs, waits for them to record their final state,
// and only then closes and drains the DB persistence queue.
func (m *Manager) Shutdown(timeout time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	m.closing = true
	m.mu.Unlock()
	m.appCancel()

	deadline := time.Now().Add(timeout)
	if !waitTimeout(&m.wg, timeout) {
		log.Printf("[PARSER JOBS WARNING] Parser jobs still running after %v", timeout)
	}

	// Senders hold m.mu, so closing under the same lock can never race with a send.
	m.mu.Lock()
	m.persistDone = true
	close(m.persistCh)
	m.mu.Unlock()

	if !waitTimeout(&m.persistWG, max(time.Until(deadline), time.Second)) {
		log.Printf("[PARSER JOBS WARNING] Job persistence did not drain before shutdown")
	}
}

func waitTimeout(wg *sync.WaitGroup, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
