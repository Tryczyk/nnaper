package jobs

import (
	"context"
	"fmt"
	"log"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/parser"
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
				LAG(pt) OVER (PARTITION BY (timestamp AT TIME ZONE nnaper_tz())::date ORDER BY timestamp ASC) AS prev_pt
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
				count(DISTINCT (timestamp AT TIME ZONE nnaper_tz())::date) AS days_count,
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
