package jobs

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"io"
	"net/http"
	"nnaper/internal/auth"
	"nnaper/internal/httpx"
	"nnaper/internal/parser"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
	if m.closing {
		m.mu.Unlock()
		_ = os.Remove(savedPath)
		httpx.WriteError(w, http.StatusServiceUnavailable, "Serwer jest zatrzymywany. Spróbuj ponownie za chwilę.")
		return
	}
	m.jobs[jobID] = job
	m.pruneJobsLocked()
	m.enqueuePersistLocked(job, true)
	jobSnapshot := job.clone() // Race-free value snapshot before spawning goroutine!
	m.wg.Add(1)
	m.mu.Unlock()

	go m.runBackgroundJob(jobID, savedPath, safeFilename, userID, targetProfileID, targetProfileName, snap, filters, fileSize)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"job_id":  jobID,
		"job":     jobSnapshot,
		"message": "Plik został pomyślnie przesłany i jest przetwarzany w tle na serwerze.",
	})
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
	job.Stage = "aborting" // "aborted" ustawia zadanie, gdy wiadomo już, ile punktów zapisano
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
