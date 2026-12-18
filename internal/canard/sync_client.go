package canard

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Service) StartAutoSync(ctx context.Context, enabled bool) {
	if err := s.EnsureSeeded(ctx); err != nil {
		log.Printf("[CANARD WARNING] Błąd inicjalizacji bazy bazowej CANARD: %v", err)
	}
	if !enabled {
		return
	}

	var lastSynced *time.Time
	var lastSource string
	_ = s.pool.QueryRow(ctx, `SELECT last_synced_at, last_source FROM canard_sync_meta WHERE id = 1`).Scan(&lastSynced, &lastSource)
	if lastSynced != nil && lastSource == "overpass" && time.Since(*lastSynced) < 24*time.Hour {
		log.Printf("[CANARD] Synchronizacja Overpass aktualna (ostatnia: %s).", lastSynced.Format(time.RFC3339))
		return
	}

	go func() {
		syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if n, err := s.SyncFromOverpass(syncCtx); err != nil {
			log.Printf("[CANARD WARNING] Automatyczna synchronizacja Overpass nie powiodła się (aktywna baza lokalna OSM + seed): %v", err)
		} else {
			log.Printf("[CANARD] Zsynchronizowano %d urządzeń CANARD/OSM (fotoradary, OPP, RedLight).", n)
		}
	}()
}

// SyncFromOverpass fetches all speed cameras, OPP sections/gates, and RedLight cameras
// in the configured bbox from public Overpass API mirrors and upserts them into canard_devices.
func (s *Service) SyncFromOverpass(ctx context.Context) (int, error) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		return 0, errors.New("synchronizacja CANARD już trwa")
	}
	s.syncing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.syncing = false
		s.mu.Unlock()
	}()

	query := buildOverpassEnforcementQuery(s.syncBbox)
	var body []byte
	var lastErr error
	for _, endpoint := range s.overpassEndpoints {
		data, err := s.fetchOverpass(ctx, endpoint, query)
		if err == nil {
			body = data
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("%s: %w", endpoint, err)
	}
	if lastErr != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE canard_sync_meta SET last_error = $1 WHERE id = 1`, lastErr.Error())
		return 0, lastErr
	}

	records, err := ParseOverpassEnforcementJSON(body)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE canard_sync_meta SET last_error = $1 WHERE id = 1`, err.Error())
		return 0, err
	}
	if len(records) == 0 {
		return 0, errors.New("Overpass zwrócił 0 urządzeń")
	}

	if err := s.upsertRecords(ctx, records, "overpass"); err != nil {
		return 0, err
	}
	if s.onSynced != nil {
		s.onSynced()
	}
	return len(records), nil
}

func (s *Service) fetchOverpass(ctx context.Context, endpoint, query string) ([]byte, error) {
	form := url.Values{}
	form.Set("data", query)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "NNaper/2.0 (https://github.com/Tryczyk/nnaper)")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOverpassBytes))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return nil, errors.New("niepoprawna odpowiedź Overpass (nie-JSON / timeout)")
	}
	return body, nil
}

func buildOverpassEnforcementQuery(bbox string) string {
	// Fetch nodes with `out body;` (already include lat/lon) and ways/relations with `out body geom;`
	// to minimize load and avoid timeouts on public Overpass API mirrors.
	return fmt.Sprintf(`[out:json][timeout:35];
(
  node["highway"="speed_camera"](%s);
  node["enforcement"~"^(maxspeed|average_speed|traffic_signals)$"](%s);
);
out body;
(
  way["enforcement"="average_speed"](%s);
  relation["type"="enforcement"]["enforcement"~"^(maxspeed|average_speed|traffic_signals)$"](%s);
);
out body geom;`, bbox, bbox, bbox, bbox)
}

func (s *Service) upsertRecords(ctx context.Context, records []DeviceRecord, source string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if source == "overpass" && len(records) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM canard_devices WHERE source IN ('overpass', 'canard_seed')`); err != nil {
			return fmt.Errorf("clear stale canard_devices: %w", err)
		}
	}

	const batchSize = 500
	for i := 0; i < len(records); i += batchSize {
		end := min(i+batchSize, len(records))
		batch := &pgx.Batch{}
		for _, r := range records[i:end] {
			batch.Queue(`
				INSERT INTO canard_devices (
					external_id, source, category, subtype, name, locality, voivodeship,
					road_ref, maxspeed, device_model, direction, canard_ref, is_active, tags, geom, updated_at
				) VALUES (
					$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, TRUE, $13::jsonb, ST_GeomFromText($14, 4326), CURRENT_TIMESTAMP
				)
				ON CONFLICT (external_id) DO UPDATE SET
					source = EXCLUDED.source,
					category = EXCLUDED.category,
					subtype = EXCLUDED.subtype,
					name = EXCLUDED.name,
					locality = EXCLUDED.locality,
					voivodeship = EXCLUDED.voivodeship,
					road_ref = EXCLUDED.road_ref,
					maxspeed = EXCLUDED.maxspeed,
					device_model = EXCLUDED.device_model,
					direction = EXCLUDED.direction,
					canard_ref = EXCLUDED.canard_ref,
					is_active = TRUE,
					tags = EXCLUDED.tags,
					geom = EXCLUDED.geom,
					updated_at = CURRENT_TIMESTAMP
			`, r.ExternalID, r.Source, r.Category, r.Subtype, r.Name, r.Locality, r.Voivodeship,
				r.RoadRef, r.Maxspeed, r.DeviceModel, r.Direction, r.CanardRef, r.TagsJSON, r.WKT)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("upsert canard_devices: %w", err)
		}
	}

	if err := refreshCountsTx(ctx, tx, source, ""); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func refreshCountsTx(ctx context.Context, tx pgx.Tx, source, lastErr string) error {
	_, err := tx.Exec(ctx, `
		UPDATE canard_sync_meta
		SET last_synced_at = CURRENT_TIMESTAMP,
		    last_source = $1,
		    last_error = $2,
		    speed_cameras_cnt = (SELECT COUNT(*) FROM canard_devices WHERE is_active = TRUE AND category = 'speed_camera'),
		    opp_sections_cnt  = (SELECT COUNT(*) FROM canard_devices WHERE is_active = TRUE AND category = 'average_speed'),
		    opp_gates_cnt     = (SELECT COUNT(*) FROM canard_devices WHERE is_active = TRUE AND category = 'average_speed_point'),
		    red_light_cnt     = (SELECT COUNT(*) FROM canard_devices WHERE is_active = TRUE AND category = 'red_light')
		WHERE id = 1
	`, source, lastErr)
	return err
}

// ParseGeoJSONImport converts an uploaded GeoJSON FeatureCollection into DeviceRecords.
