package jobs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/config"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/parser"
	"nnaper/internal/tiles"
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
	wg        sync.WaitGroup
	sem       chan struct{}

	mu          sync.RWMutex
	jobs        map[string]*JobRecord
	lastPersist map[string]time.Time
	persistCh   chan JobRecord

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
	mgr.wg.Add(1)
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

// Shutdown cancels active parsing jobs and drains ordered DB persistence cleanly.
func (m *Manager) Shutdown(timeout time.Duration) {
	if m == nil {
		return
	}
	m.appCancel()
	close(m.persistCh)

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("[PARSER JOBS WARNING] Shutdown timed out after %v", timeout)
	}
}

func (m *Manager) persistenceLoop() {
	defer m.wg.Done()
	for job := range m.persistCh {
		m.persistJobToDB(job)
	}
}

func (m *Manager) enqueuePersistLocked(job *JobRecord, force bool) {
	if m.pool == nil || job == nil || job.UserID == "" {
		return
	}
	if !force {
		if last, ok := m.lastPersist[job.JobID]; ok && time.Since(last) < 2*time.Second {
			return
		}
	}
	m.lastPersist[job.JobID] = time.Now()
	snap := job.clone()
	select {
	case m.persistCh <- snap:
	default:
		if force {
			// Terminal state must not be dropped; block briefly or persist directly.
			go m.persistJobToDB(snap)
		}
	}
}

func (m *Manager) loadJobs() {
	if m.pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Mark any jobs interrupted by a prior server crash/restart as error instead of leaving them stuck "running".
	_, _ = m.pool.Exec(ctx, `
		UPDATE parser_jobs
		SET status = 'error',
		    stage = 'error',
		    error = COALESCE(error, 'Przerwano z powodu restartu serwera.'),
		    message = 'Przerwano z powodu restartu serwera.',
		    updated_at = CURRENT_TIMESTAMP
		WHERE status IN ('queued', 'running')
	`)

	rows, err := m.pool.Query(ctx, `
		SELECT job_id::text, user_id::text, COALESCE(profile_id::text, ''), COALESCE(profile_name, ''),
		       filename, file_size, status, percent, stage, error, epochs, satellites,
		       COALESCE(eta_str, '--:--'), eta_seconds, COALESCE(speed_mb_s, 0)::double precision,
		       COALESCE(message, ''), abort_requested, created_at, updated_at
		FROM parser_jobs
		ORDER BY updated_at DESC
		LIMIT 100
	`)
	if err != nil {
		log.Printf("[PARSER JOBS WARNING] Nie udało się załadować zadań z PostgreSQL: %v", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var j JobRecord
		var created, updated time.Time
		if err := rows.Scan(
			&j.JobID, &j.UserID, &j.ProfileID, &j.ProfileName,
			&j.Filename, &j.FileSize, &j.Status, &j.Percent, &j.Stage, &j.Error,
			&j.Epochs, &j.Satellites, &j.ETAStr, &j.ETASec, &j.SpeedMbS,
			&j.Message, &j.AbortRequested, &created, &updated,
		); err == nil {
			j.CreatedAt = created.UTC().Format(time.RFC3339)
			j.UpdatedAt = updated.UTC().Format(time.RFC3339)
			m.jobs[j.JobID] = &j
		}
	}
}

func (m *Manager) persistJobToDB(job JobRecord) {
	if m.pool == nil || job.UserID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var profID *string
	if httpx.IsValidUUID(job.ProfileID) {
		profID = &job.ProfileID
	}
	_, err := m.pool.Exec(ctx, `
		INSERT INTO parser_jobs (
			job_id, user_id, profile_id, profile_name, filename, file_size,
			status, percent, stage, error, epochs, satellites,
			eta_str, eta_seconds, speed_mb_s, message, abort_requested, updated_at
		)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, CURRENT_TIMESTAMP)
		ON CONFLICT (job_id) DO UPDATE SET
			status = EXCLUDED.status,
			percent = EXCLUDED.percent,
			stage = EXCLUDED.stage,
			error = EXCLUDED.error,
			epochs = EXCLUDED.epochs,
			satellites = EXCLUDED.satellites,
			eta_str = EXCLUDED.eta_str,
			eta_seconds = EXCLUDED.eta_seconds,
			speed_mb_s = EXCLUDED.speed_mb_s,
			message = EXCLUDED.message,
			abort_requested = EXCLUDED.abort_requested,
			updated_at = CURRENT_TIMESTAMP
	`, job.JobID, job.UserID, profID, job.ProfileName, job.Filename, job.FileSize,
		job.Status, job.Percent, job.Stage, job.Error, job.Epochs, job.Satellites,
		job.ETAStr, job.ETASec, job.SpeedMbS, job.Message, job.AbortRequested)
	if err != nil {
		log.Printf("[PARSER JOBS WARNING] Błąd zapisu parser_jobs (%s): %v", job.JobID, err)
	}
}

func (m *Manager) pruneJobsLocked() {
	if len(m.jobs) <= maxRetainedJobs {
		return
	}
	type pair struct {
		id      string
		updated string
	}
	var finished []pair
	for id, j := range m.jobs {
		if j.Status == "done" || j.Status == "error" {
			finished = append(finished, pair{id: id, updated: j.UpdatedAt})
		}
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].updated < finished[j].updated })
	toRemove := len(m.jobs) - maxRetainedJobs
	for i := 0; i < len(finished) && i < toRemove; i++ {
		delete(m.jobs, finished[i].id)
		delete(m.lastPersist, finished[i].id)
	}
}

func (m *Manager) loadHistory() {
	if m.historyFile == "" {
		return
	}
	data, err := os.ReadFile(m.historyFile)
	if err != nil {
		return
	}
	var parsed map[string]map[string]FileHistoryItem
	if err := json.Unmarshal(data, &parsed); err != nil {
		log.Printf("[PARSER JOBS WARNING] Uszkodzony plik historii %s (zachowuję bez nadpisywania): %v", m.historyFile, err)
		return
	}
	if parsed != nil {
		m.historyData = parsed
	}
}

func (m *Manager) getHistory(userID string) map[string]FileHistoryItem {
	m.historyMu.RLock()
	defer m.historyMu.RUnlock()

	res := make(map[string]FileHistoryItem)
	if userHist, ok := m.historyData[userID]; ok {
		for k, v := range userHist {
			res[k] = v
		}
	}
	return res
}

func (m *Manager) recordHistory(userID, filename string, size, epochs int64, profileID, profileName string) {
	m.historyMu.Lock()
	defer m.historyMu.Unlock()

	if m.historyData[userID] == nil {
		m.historyData[userID] = make(map[string]FileHistoryItem)
	}
	m.historyData[userID][filename] = FileHistoryItem{
		Name:        filename,
		Size:        size,
		Epochs:      epochs,
		ProfileID:   profileID,
		ProfileName: profileName,
		ParsedAt:    time.Now().UTC().Format(time.RFC3339),
	}

	if m.historyFile == "" {
		return
	}
	data, err := json.MarshalIndent(m.historyData, "", "  ")
	if err != nil {
		return
	}
	tmpPath := m.historyFile + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		log.Printf("[PARSER JOBS WARNING] Nie udało się zapisać historii tymczasowej: %v", err)
		return
	}
	if err := os.Rename(tmpPath, m.historyFile); err != nil {
		_ = os.Remove(tmpPath)
		log.Printf("[PARSER JOBS WARNING] Nie udało się zamienić pliku historii: %v", err)
	}
}

func (m *Manager) HandleUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, m.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Musisz być zalogowany, aby importować dane GPS.")
		return
	}

	query := r.URL.Query()
	rawFilename := query.Get("filename")
	if rawFilename == "" {
		rawFilename = r.Header.Get("X-Filename")
	}
	if rawFilename == "" {
		rawFilename = "plik.txt"
	}

	safeFilename := filepath.Base(strings.TrimSpace(rawFilename))
	if safeFilename == "" || safeFilename == "." || safeFilename == ".." || safeFilename == "/" || safeFilename == "\\" {
		safeFilename = "plik.txt"
	}

	snap := query.Get("snap") != "false"
	profileID := strings.TrimSpace(query.Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	filters := parser.DefaultNMEAFilterOptions()
	if v := query.Get("enable_fix_quality"); v != "" {
		filters.EnableFixQuality = (v == "true" || v == "1")
	}
	if v := query.Get("min_fix_quality"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filters.MinFixQuality = n
		}
	}
	if v := query.Get("enable_satellites"); v != "" {
		filters.EnableSatellites = (v == "true" || v == "1")
	}
	if v := query.Get("min_satellites"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filters.MinSatellites = n
		}
	}
	if v := query.Get("enable_hdop"); v != "" {
		filters.EnableHDOP = (v == "true" || v == "1")
	}
	if v := query.Get("max_hdop"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			filters.MaxHDOP = f
		}
	}
	if v := query.Get("enable_pdop"); v != "" {
		filters.EnablePDOP = (v == "true" || v == "1")
	}
	if v := query.Get("max_pdop"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			filters.MaxPDOP = f
		}
	}
	if v := query.Get("enable_altitude"); v != "" {
		filters.EnableAltitude = (v == "true" || v == "1")
	}
	if v := query.Get("min_altitude"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			filters.MinAltitude = f
		}
	}
	if v := query.Get("max_altitude"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			filters.MaxAltitude = f
		}
	}
	if v := query.Get("enable_max_speed"); v != "" {
		filters.EnableMaxSpeed = (v == "true" || v == "1")
	}
	if v := query.Get("max_speed_kmh"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			filters.MaxSpeedKmh = f
		}
	}
	if v := query.Get("require_valid_rmc"); v != "" {
		filters.RequireValidRMC = (v == "true" || v == "1")
	}

	if err := os.MkdirAll(m.cfg.UploadDir, 0o755); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd przygotowania katalogu uploadów.", err)
		return
	}

	if m.cfg.MaxUploadBytes > 0 && r.ContentLength > m.cfg.MaxUploadBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Plik przekracza maksymalny rozmiar (%d MB).", m.cfg.MaxUploadBytes/(1024*1024)))
		return
	}

	const minSafetyReserve = 500 * 1024 * 1024
	if freeBytes, diskErr := GetFreeDiskSpace(m.cfg.UploadDir); diskErr == nil {
		if freeBytes < minSafetyReserve {
			httpx.WriteError(w, http.StatusInsufficientStorage, fmt.Sprintf("Brak wolnego miejsca na dysku serwera (dostępne: %d MB, wymagany bufor: %d MB).", freeBytes/(1024*1024), minSafetyReserve/(1024*1024)))
			return
		}
		if r.ContentLength > 0 && freeBytes < uint64(r.ContentLength)+minSafetyReserve {
			httpx.WriteError(w, http.StatusInsufficientStorage, fmt.Sprintf("Plik (%d MB) przekracza dostępne miejsce na dysku (dostępne z rezerwą: %d MB).", r.ContentLength/(1024*1024), (freeBytes-minSafetyReserve)/(1024*1024)))
			return
		}
	}

	jobID := parser.NewUUID()
	savedPath := filepath.Join(m.cfg.UploadDir, fmt.Sprintf("%s_%s_%s", userID, jobID, safeFilename))
	outFile, err := os.Create(savedPath)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się utworzyć pliku tymczasowego.", err)
		return
	}

	bufWriter := bufio.NewWriterSize(outFile, 2*1024*1024)
	dsw := &diskSpaceWriter{
		w:             bufWriter,
		uploadDir:     m.cfg.UploadDir,
		checkInterval: 16 * 1024 * 1024,
		minFreeBytes:  minSafetyReserve,
		maxBytes:      m.cfg.MaxUploadBytes,
	}
	fileSize, copyErr := io.Copy(dsw, r.Body)
	if flushErr := bufWriter.Flush(); flushErr != nil && copyErr == nil {
		copyErr = flushErr
	}
	_ = outFile.Close()
	if copyErr != nil {
		_ = os.Remove(savedPath)
		switch {
		case errors.Is(copyErr, errUploadTooLarge):
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, copyErr.Error())
		case strings.Contains(copyErr.Error(), "niewystarczająca ilość wolnego miejsca"):
			httpx.WriteError(w, http.StatusInsufficientStorage, copyErr.Error())
		default:
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd przesyłania pliku.", copyErr)
		}
		return
	}

	var targetProfileID, targetProfileName string
	if profileID != "" {
		if err := m.pool.QueryRow(ctx,
			"SELECT profile_id::text, name FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid",
			profileID, userID,
		).Scan(&targetProfileID, &targetProfileName); err != nil {
			_ = os.Remove(savedPath)
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanego profilu.")
			return
		}
	}

	if targetProfileID == "" {
		err := m.pool.QueryRow(ctx,
			"SELECT profile_id::text, name FROM profiles WHERE user_id = $1::uuid ORDER BY created_at ASC LIMIT 1",
			userID,
		).Scan(&targetProfileID, &targetProfileName)
		if err != nil {
			if err := m.pool.QueryRow(ctx,
				"INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Główny') RETURNING profile_id::text, name",
				userID,
			).Scan(&targetProfileID, &targetProfileName); err != nil {
				_ = os.Remove(savedPath)
				httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się utworzyć domyślnego profilu.", err)
				return
			}
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	job := &JobRecord{
		JobID:       jobID,
		UserID:      userID,
		ProfileID:   targetProfileID,
		ProfileName: targetProfileName,
		Filename:    safeFilename,
		FileSize:    fileSize,
		Status:      "queued",
		Stage:       "queued",
		Percent:     0,
		ETAStr:      "--:--",
		Message:     fmt.Sprintf("Plik przesłany. Zadanie przypisane do profilu '%s' oczekuje w kolejce...", targetProfileName),
		CreatedAt:   nowStr,
		UpdatedAt:   nowStr,
	}

	m.mu.Lock()
	m.jobs[jobID] = job
	m.pruneJobsLocked()
	m.enqueuePersistLocked(job, true)
	jobSnapshot := job.clone() // Race-free value snapshot before spawning goroutine!
	m.mu.Unlock()

	m.wg.Add(1)
	go m.runBackgroundJob(jobID, savedPath, safeFilename, userID, targetProfileID, targetProfileName, snap, filters, fileSize)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"job_id":  jobID,
		"job":     jobSnapshot,
		"message": "Plik został pomyślnie przesłany i jest przetwarzany w tle na serwerze.",
	})
}

func (m *Manager) runBackgroundJob(jobID, filePath, filename, userID, profileID, profileName string, snap bool, filters parser.NMEAFilterOptions, fileSize int64) {
	defer m.wg.Done()
	defer func() {
		_ = os.Remove(filePath)
	}()

	// Bound concurrent heavy parsing jobs via semaphore.
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-m.appCtx.Done():
		m.markJobFailed(jobID, "Przerwano z powodu zatrzymania serwera.")
		return
	}

	m.mu.Lock()
	if job, ok := m.jobs[jobID]; ok {
		if job.AbortRequested {
			m.mu.Unlock()
			return
		}
		job.Status = "running"
		job.Stage = "parsing"
		job.Percent = 1
		job.Message = "Rozpoczęto odczyt i parsowanie danych GPS..."
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.enqueuePersistLocked(job, true)
	}
	m.mu.Unlock()

	opts := parser.ParseOptions{
		FilePath:    filePath,
		ProfileID:   profileID,
		SnapToRoads: snap,
		Filters:     filters,
		AbortCheck: func() bool {
			m.mu.RLock()
			defer m.mu.RUnlock()
			if j, ok := m.jobs[jobID]; ok {
				return j.AbortRequested
			}
			return false
		},
		OnProgress: func(p parser.ProgressEvent) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if j, ok := m.jobs[jobID]; ok {
				if j.AbortRequested || j.Status == "done" || j.Status == "error" {
					return
				}
				stageChanged := j.Stage != p.Stage
				j.Percent = p.Percent
				j.Stage = p.Stage
				j.Lines = p.Lines
				j.Epochs = p.Epochs
				j.Satellites = p.Satellites
				j.ProcessedBytes = p.ProcessedBytes
				j.ETAStr = p.ETAStr
				j.ETASec = p.ETASec
				j.SpeedMbS = p.SpeedMbS
				j.Message = p.Message
				j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				m.enqueuePersistLocked(j, stageChanged)
			}
		},
	}

	stats, err := m.parserEng.ParseFile(m.appCtx, opts)

	completedNormally := false
	m.mu.Lock()
	job := m.jobs[jobID]
	if job != nil {
		if job.AbortRequested {
			// Respect concurrent user abort — never overwrite to "done".
			job.Status = "error"
			job.Stage = "aborted"
			errStr := "Przerwano na życzenie użytkownika."
			job.Error = &errStr
			job.Message = errStr
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			m.enqueuePersistLocked(job, true)
		} else if err != nil {
			job.Status = "error"
			job.Stage = "error"
			errStr := err.Error()
			job.Error = &errStr
			job.Message = fmt.Sprintf("Błąd parsowania: %v", err)
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			m.enqueuePersistLocked(job, true)
		} else {
			job.Status = "done"
			job.Stage = "done"
			job.Percent = 100
			job.Epochs = stats.Epochs
			job.Satellites = stats.Satellites
			job.Lines = stats.Lines
			job.ETAStr = "00:00"
			job.Message = fmt.Sprintf("Zakończono pomyślnie. Zapisano %d epok.", stats.Epochs)
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			m.enqueuePersistLocked(job, true)
			completedNormally = true
		}
	}
	m.mu.Unlock()

	if stats != nil && stats.Epochs > 0 {
		if dirtyErr := discovery.MarkProfileCoverageDirty(context.Background(), m.pool, profileID); dirtyErr != nil {
			log.Printf("[DISCOVERY WARNING] MarkProfileCoverageDirty (%s): %v", profileID, dirtyErr)
		}
	}

	if completedNormally {
		m.recordHistory(userID, filename, fileSize, stats.Epochs, profileID, profileName)
		if m.tiles != nil {
			m.tiles.ClearUserCache(userID)
		}
		if m.onUserDataChanged != nil {
			m.onUserDataChanged(userID)
		}
		m.refreshProfileStats(profileID)
	}
}

func (m *Manager) markJobFailed(jobID, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job, ok := m.jobs[jobID]; ok {
		job.Status = "error"
		job.Stage = "error"
		job.Error = &msg
		job.Message = msg
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.enqueuePersistLocked(job, true)
	}
}

func (m *Manager) refreshProfileStats(profileID string) {
	if m.pool == nil || !httpx.IsValidUUID(profileID) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Use global geodesic ST_Length(::geography) + fallback for unsnapped points + UTC days.
	_, err := m.pool.Exec(ctx, `
		WITH filtered AS (
			SELECT
				e.timestamp,
				e.geom AS pt_raw,
				COALESCE(e.geom_snapped, e.geom) AS pt,
				e.geom_snapped,
				e.geom_line,
				COALESCE(e.speed_kmh, 0) AS speed_kmh
			FROM epochs e
			WHERE e.profile_id = $1::uuid
		),
		ordered AS (
			SELECT
				pt,
				LAG(pt) OVER (PARTITION BY (timestamp AT TIME ZONE 'UTC')::date ORDER BY timestamp ASC) AS prev_pt
			FROM filtered
		),
		fallback_dist AS (
			SELECT COALESCE(round((sum(ST_Distance(pt::geography, prev_pt::geography)) / 1000.0)::numeric, 2), 0) AS km
			FROM ordered
			WHERE prev_pt IS NOT NULL AND ST_Distance(pt::geography, prev_pt::geography) < 2000
		),
		unique_cells AS (
			SELECT DISTINCT
				floor(ST_X(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cx,
				floor(ST_Y(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cy,
				cos(radians(ST_Y(geom_snapped))) AS lat_cos
			FROM filtered
			WHERE geom_snapped IS NOT NULL
			  AND ST_Y(geom_snapped) BETWEEN -85.0 AND 85.0
		),
		agg AS (
			SELECT
				count(*) AS epochs_count,
				count(DISTINCT (timestamp AT TIME ZONE 'UTC')::date) AS days_count,
				COALESCE(round(max(speed_kmh)::numeric, 2), 0) AS max_speed_kmh,
				COALESCE(round(avg(speed_kmh)::numeric, 2), 0) AS avg_speed_kmh,
				COALESCE(round((sum(ST_Length(geom_line::geography)) / 1000.0)::numeric, 2), 0) AS snapped_km,
				COALESCE((SELECT round((sum(0.025 * GREATEST(lat_cos, 0.1)))::numeric, 2) FROM unique_cells), 0) AS unique_km,
				round(min(ST_Y(pt_raw))::numeric, 6) AS min_lat,
				round(max(ST_Y(pt_raw))::numeric, 6) AS max_lat,
				round(min(ST_X(pt_raw))::numeric, 6) AS min_lon,
				round(max(ST_X(pt_raw))::numeric, 6) AS max_lon,
				(max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[1] AS north_lat,
				(max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[2] AS north_lon,
				(min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[1] AS south_lat,
				(min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[2] AS south_lon,
				(max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[2] AS east_lat,
				(max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[1] AS east_lon,
				(min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[2] AS west_lat,
				(min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[1] AS west_lon
			FROM filtered
		)
		UPDATE profiles p
		SET epochs_count = agg.epochs_count,
			days_count = agg.days_count,
			max_speed_kmh = agg.max_speed_kmh,
			avg_speed_kmh = agg.avg_speed_kmh,
			total_km = GREATEST(CASE WHEN agg.snapped_km > 0 THEN agg.snapped_km ELSE fallback_dist.km END, agg.unique_km),
			unique_km = agg.unique_km,
			min_lat = agg.min_lat,
			max_lat = agg.max_lat,
			min_lon = agg.min_lon,
			max_lon = agg.max_lon,
			north_lat = agg.north_lat,
			north_lon = agg.north_lon,
			south_lat = agg.south_lat,
			south_lon = agg.south_lon,
			east_lat = agg.east_lat,
			east_lon = agg.east_lon,
			west_lat = agg.west_lat,
			west_lon = agg.west_lon,
			stats_updated_at = NOW()
		FROM agg, fallback_dist
		WHERE p.profile_id = $1::uuid;
	`, profileID)
	if err != nil {
		log.Printf("[PARSER JOBS WARNING] Nie udało się odświeżyć statystyk profilu %s: %v", profileID, err)
	}
}

func (m *Manager) HandleGetJobs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, m.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"active_jobs": []JobRecord{},
			"jobs":        []JobRecord{},
			"history":     map[string]FileHistoryItem{},
		})
		return
	}

	// Copy values under lock so sorting/encoding never races with background job updates!
	m.mu.RLock()
	userJobs := make([]JobRecord, 0)
	for _, j := range m.jobs {
		if j.UserID == userID {
			userJobs = append(userJobs, j.clone())
		}
	}
	m.mu.RUnlock()

	sort.Slice(userJobs, func(i, j int) bool {
		return userJobs[i].CreatedAt > userJobs[j].CreatedAt
	})
	if len(userJobs) > 20 {
		userJobs = userJobs[:20]
	}

	activeJobs := make([]JobRecord, 0)
	for _, j := range userJobs {
		if j.Status == "queued" || j.Status == "running" {
			activeJobs = append(activeJobs, j)
		}
	}

	history := m.getHistory(userID)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"jobs":        userJobs,
		"active_jobs": activeJobs,
		"history":     history,
	})
}

func (m *Manager) HandleAbortJob(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, m.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	jobID := strings.TrimSpace(chi.URLParam(r, "job_id"))
	if !httpx.IsValidUUID(jobID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator zadania.")
		return
	}

	m.mu.Lock()
	job, ok := m.jobs[jobID]
	if !ok || job.UserID != userID {
		m.mu.Unlock()
		httpx.WriteError(w, http.StatusNotFound, "Zadanie nie zostało znalezione.")
		return
	}
	if job.Status == "done" || job.Status == "error" {
		m.mu.Unlock()
		httpx.WriteError(w, http.StatusConflict, "Zadanie zostało już zakończone.")
		return
	}

	job.AbortRequested = true
	job.Status = "error"
	job.Stage = "aborted"
	errMsg := "Przerwano na życzenie użytkownika."
	job.Error = &errMsg
	job.Message = errMsg
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.enqueuePersistLocked(job, true)
	m.mu.Unlock()

	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": "Zadanie zostało przerwane.",
	})
}
