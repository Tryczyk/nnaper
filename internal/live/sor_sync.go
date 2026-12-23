package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Service) discoverSORDirectoryURL(ctx context.Context) string {
	pageURL := s.sorPageURL
	if pageURL == "" {
		return s.sorDefaultDirectoryURL
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, pageURL, nil)
	if err != nil {
		return s.sorDefaultDirectoryURL
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return s.sorDefaultDirectoryURL
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return s.sorDefaultDirectoryURL
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return s.sorDefaultDirectoryURL
	}
	m := reDrupalSettings.FindSubmatch(body)
	if len(m) < 2 {
		return s.sorDefaultDirectoryURL
	}
	var settings struct {
		CezMaps struct {
			Maps map[string]struct {
				MapPointsFile string `json:"map_points_file"`
			} `json:"maps"`
		} `json:"cez_maps"`
	}
	if err := json.Unmarshal(m[1], &settings); err != nil {
		return s.sorDefaultDirectoryURL
	}
	for _, entry := range settings.CezMaps.Maps {
		p := strings.TrimSpace(entry.MapPointsFile)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			return p
		}
		if strings.HasPrefix(p, "/") {
			return "https://pacjent.gov.pl" + p
		}
	}
	return s.sorDefaultDirectoryURL
}

func (s *Service) loadSORDirectory(ctx context.Context) ([]sorHospitalMeta, error) {
	s.sorDirMu.RLock()
	if len(s.sorDirList) > 0 && time.Since(s.sorDirAt) < sorDirectoryTTL {
		out := make([]sorHospitalMeta, len(s.sorDirList))
		copy(out, s.sorDirList)
		s.sorDirMu.RUnlock()
		return out, nil
	}
	s.sorDirMu.RUnlock()

	dirURL := s.discoverSORDirectoryURL(ctx)
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, dirURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("katalog SOR HTTP %d (%s)", resp.StatusCode, dirURL)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	list, err := parseSORDirectoryJSON(raw)
	if err != nil {
		return nil, err
	}

	s.sorDirMu.Lock()
	s.sorDirList = list
	s.sorDirAt = time.Now()
	s.sorDirMu.Unlock()
	return list, nil
}

func (s *Service) fetchSingleTOPSOR(ctx context.Context, bookNumber string) (sorQueueSnapshot, error) {
	if bookNumber == "" {
		return sorQueueSnapshot{MaxWaitMin: -1, WaitLabel: "Brak danych TOPSOR", WaitSeverity: "unknown", WaitColor: "#64748b"}, nil
	}
	u := fmt.Sprintf("%s/%s?_format=json&t=%d", strings.TrimRight(s.sorAPIBaseURL, "/"), bookNumber, time.Now().Unix())
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return sorQueueSnapshot{}, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return sorQueueSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
		return sorQueueSnapshot{}, fmt.Errorf("datatopsor %s HTTP %d", bookNumber, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return sorQueueSnapshot{}, err
	}
	var raw sorTopsorRawResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return sorQueueSnapshot{}, err
	}
	return parseTopsorSnapshot(raw), nil
}

func (s *Service) upsertSORDirectoryOnly(ctx context.Context, hospitals []sorHospitalMeta) error {
	if s.pool == nil || len(hospitals) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	for _, h := range hospitals {
		batch.Queue(`
			INSERT INTO sor_queues (
				sor_key, book_number, name, department_name, city, street, house_number,
				postal_code, voivodeship, county, phone, website, notes, geom
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13,
				ST_SetSRID(ST_MakePoint($14, $15), 4326)
			)
			ON CONFLICT (sor_key) DO UPDATE SET
				book_number = EXCLUDED.book_number,
				name = EXCLUDED.name,
				department_name = EXCLUDED.department_name,
				city = EXCLUDED.city,
				street = EXCLUDED.street,
				house_number = EXCLUDED.house_number,
				postal_code = EXCLUDED.postal_code,
				voivodeship = EXCLUDED.voivodeship,
				county = EXCLUDED.county,
				phone = EXCLUDED.phone,
				website = EXCLUDED.website,
				notes = EXCLUDED.notes,
				geom = EXCLUDED.geom
		`, h.SorKey, h.BookNumber, h.Name, h.DepartmentName, h.City, h.Street, h.HouseNumber,
			h.PostalCode, h.Voivodeship, h.County, h.Phone, h.Website, h.Notes, h.Lon, h.Lat)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SyncSORQueues fetches the hospital list + live TOPSOR queues and persists them into PostgreSQL/PostGIS.
func (s *Service) SyncSORQueues(ctx context.Context) error {
	start := time.Now()
	hospitals, err := s.loadSORDirectory(ctx)
	if err != nil {
		return fmt.Errorf("pobieranie katalogu SOR: %w", err)
	}
	if len(hospitals) == 0 {
		return fmt.Errorf("pusty katalog placówek SOR")
	}

	if err := s.upsertSORDirectoryOnly(ctx, hospitals); err != nil {
		log.Printf("[SOR] Ostrzeżenie przy zapisie katalogu SOR: %v", err)
	}

	uniqueBooks := make([]string, 0, len(hospitals))
	seenBooks := make(map[string]bool, len(hospitals))
	for _, h := range hospitals {
		if h.BookNumber != "" && !seenBooks[h.BookNumber] {
			seenBooks[h.BookNumber] = true
			uniqueBooks = append(uniqueBooks, h.BookNumber)
		}
	}

	const workers = 6
	jobs := make(chan string, len(uniqueBooks))
	for _, b := range uniqueBooks {
		jobs <- b
	}
	close(jobs)

	var mu sync.Mutex
	snapshots := make(map[string]sorQueueSnapshot, len(uniqueBooks))
	okCount := 0
	failCount := 0

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for book := range jobs {
				if ctx.Err() != nil {
					return
				}
				snap, fetchErr := s.fetchSingleTOPSOR(ctx, book)
				mu.Lock()
				if fetchErr == nil {
					snapshots[book] = snap
					if snap.DataAvailable {
						okCount++
					}
				} else {
					failCount++
				}
				mu.Unlock()

				select {
				case <-ctx.Done():
					return
				case <-time.After(40 * time.Millisecond):
				}
			}
		}()
	}
	wg.Wait()

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if s.pool != nil {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin sor tx: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		batch := &pgx.Batch{}
		now := time.Now().UTC()
		for _, h := range hospitals {
			snap, exists := snapshots[h.BookNumber]
			if !exists {
				continue
			}
			stagesJSON, _ := json.Marshal(snap.Stages)
			if len(stagesJSON) == 0 || string(stagesJSON) == "null" {
				stagesJSON = []byte("[]")
			}
			batch.Queue(`
				UPDATE sor_queues SET
					total_patients = $2,
					waiting_for_doctor = $3,
					max_wait_min = $4,
					wait_label = $5,
					wait_severity = $6,
					wait_color = $7,
					triage_stages = $8::jsonb,
					data_available = $9,
					source_timestamp = $10,
					updated_at = $11
				WHERE sor_key = $1
			`, h.SorKey, snap.TotalPatients, snap.WaitingForDoctor, snap.MaxWaitMin,
				snap.WaitLabel, snap.WaitSeverity, snap.WaitColor, string(stagesJSON),
				snap.DataAvailable, snap.SourceTimestamp, now)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("upsert sor_queues: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit sor_queues: %w", err)
		}
	}

	if s.sorCache != nil {
		s.sorCache.Clear()
	}
	log.Printf("[SOR] Zsynchronizowano %d placówek SOR (TOPSOR aktywne: %d, błędy: %d) w %v",
		len(hospitals), okCount, failCount, time.Since(start).Round(time.Millisecond))
	return nil
}

// StartSORAutoSync runs an immediate background sync and refreshes TOPSOR queues every 5 minutes.
func (s *Service) StartSORAutoSync(ctx context.Context, wg *sync.WaitGroup) {
	if s.pool == nil {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.SyncSORQueues(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[SOR WARNING] Pierwsza synchronizacja TOPSOR nie powiodła się: %v", err)
		}
		ticker := time.NewTicker(sorSyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.SyncSORQueues(ctx); err != nil && ctx.Err() == nil {
					log.Printf("[SOR WARNING] Okresowa synchronizacja TOPSOR nie powiodła się: %v", err)
				}
			}
		}
	}()
}

// HandleSOR serves cached TOPSOR hospital emergency department queues as GeoJSON from PostgreSQL/PostGIS.
