package jobs

import (
	"context"
	"encoding/json"
	"log"
	"nnaper/internal/httpx"
	"os"
	"sort"
	"time"
)

func (m *Manager) persistenceLoop() {
	defer m.persistWG.Done()
	for job := range m.persistCh {
		m.persistJobToDB(job)
	}
}

func (m *Manager) enqueuePersistLocked(job *JobRecord, force bool) {
	if m.pool == nil || m.persistDone || job == nil || job.UserID == "" {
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
