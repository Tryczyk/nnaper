package jobs

import (
	"context"
	"fmt"
	"log"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/parser"
	"nnaper/internal/profilestats"
	"os"
	"time"
)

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
			job.Stage = "aborted"
			m.enqueuePersistLocked(job, true)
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
	var saved int64
	if stats != nil {
		saved = stats.Epochs
	}
	m.mu.Lock()
	job := m.jobs[jobID]
	if job != nil {
		job.Epochs = saved
		if job.AbortRequested {
			// Respect concurrent user abort — never overwrite to "done".
			job.Status = "error"
			job.Stage = "aborted"
			errStr := "Przerwano na życzenie użytkownika." + savedBeforeStop(saved)
			job.Error = &errStr
			job.Message = errStr
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			m.enqueuePersistLocked(job, true)
		} else if err != nil {
			job.Status = "error"
			job.Stage = "error"
			errStr := err.Error() + savedBeforeStop(saved)
			job.Error = &errStr
			job.Message = "Błąd parsowania: " + errStr
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			m.enqueuePersistLocked(job, true)
		} else {
			job.Status = "done"
			job.Stage = "done"
			job.Percent = 100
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

	// Paczki zapisane przed przerwaniem lub błędem zostają w bazie, więc mapa i statystyki muszą je uwzględnić.
	if saved > 0 {
		if dirtyErr := discovery.MarkProfileCoverageDirty(context.Background(), m.pool, profileID); dirtyErr != nil {
			log.Printf("[DISCOVERY WARNING] MarkProfileCoverageDirty (%s): %v", profileID, dirtyErr)
		}
	}

	if completedNormally {
		m.recordHistory(userID, filename, fileSize, saved, profileID, profileName)
	}
	if completedNormally || saved > 0 {
		if m.tiles != nil {
			m.tiles.ClearUserCache(userID)
		}
		if m.onUserDataChanged != nil {
			m.onUserDataChanged(userID)
		}
		m.refreshProfileStats(profileID)
	}
}

func savedBeforeStop(saved int64) string {
	if saved == 0 {
		return ""
	}
	return fmt.Sprintf(" Punkty zapisane wcześniej zostają na mapie: %d.", saved)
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
	var err error
	if m.appCtx.Err() != nil {
		// Serwer się zatrzymuje: pełne przeliczenie zrobi pierwsze otwarcie statystyk.
		_, err = m.pool.Exec(ctx, `UPDATE profiles SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = $1::uuid), stats_updated_at = NULL WHERE profile_id = $1::uuid`, profileID)
	} else {
		err = profilestats.Refresh(ctx, m.pool, profileID)
	}
	if err != nil {
		log.Printf("[PARSER JOBS WARNING] Nie udało się odświeżyć statystyk profilu %s: %v", profileID, err)
	}
}
