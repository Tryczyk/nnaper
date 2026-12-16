package canard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/httpx"
)

const (
	defaultPolandBbox = "49.0,14.1,54.9,24.2"
	maxImportBytes    = 15 << 20 // 15 MiB
	maxOverpassBytes  = 25 << 20 // 25 MiB
)

var defaultOverpassEndpoints = []string{
	"https://overpass-api.de/api/interpreter",
	"https://lz4.overpass-api.de/api/interpreter",
	"https://z.overpass-api.de/api/interpreter",
	"https://overpass.kumi.systems/api/interpreter",
	"https://overpass.private.coffee/api/interpreter",
	"https://overpass.openstreetmap.fr/api/interpreter",
}

// DeviceRecord is a normalized speed camera, OPP section/gate, or RedLight record.
type DeviceRecord struct {
	ExternalID  string
	Source      string
	Category    string
	Subtype     string
	Name        string
	Locality    string
	Voivodeship string
	RoadRef     string
	Maxspeed    string
	DeviceModel string
	Direction   string
	CanardRef   string
	TagsJSON    string
	WKT         string
}

type StatusResponse struct {
	Syncing         bool       `json:"syncing"`
	LastSyncedAt    *time.Time `json:"last_synced_at"`
	LastSource      string     `json:"last_source"`
	LastError       string     `json:"last_error,omitempty"`
	SpeedCamerasCnt int        `json:"speed_cameras_count"`
	OPPSectionsCnt  int        `json:"opp_sections_count"`
	OPPGatesCnt     int        `json:"opp_gates_count"`
	RedLightCnt     int        `json:"red_light_count"`
	TotalCount      int        `json:"total_count"`
}

type Service struct {
	pool              *pgxpool.Pool
	httpClient        *http.Client
	overpassEndpoints []string
	syncBbox          string
	onSynced          func()

	mu      sync.Mutex
	syncing bool
}

func NewService(pool *pgxpool.Pool, syncBbox string, onSynced func()) *Service {
	bbox := strings.TrimSpace(syncBbox)
	if !isValidOverpassBbox(bbox) {
		bbox = defaultPolandBbox
	}
	return &Service{
		pool: pool,
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
		},
		overpassEndpoints: append([]string(nil), defaultOverpassEndpoints...),
		syncBbox:          bbox,
		onSynced:          onSynced,
	}
}

func isValidOverpassBbox(bbox string) bool {
	if bbox == "" {
		return false
	}
	parts := strings.Split(bbox, ",")
	if len(parts) != 4 {
		return false
	}
	var vals [4]float64
	for i, p := range parts {
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%f", &vals[i]); err != nil {
			return false
		}
		if math.IsNaN(vals[i]) || math.IsInf(vals[i], 0) {
			return false
		}
	}
	return vals[0] >= -90 && vals[2] <= 90 && vals[0] < vals[2] &&
		vals[1] >= -180 && vals[3] <= 180 && vals[1] < vals[3]
}

// EnsureSeeded populates the verified baseline CANARD OPP & RedLight dataset idempotently
// only when live Overpass data has not yet been synced; once Overpass data exists, it removes
// superseded offline seed records and any legacy 2-point node-only straight OPP lines.
func (s *Service) EnsureSeeded(ctx context.Context) error {
	var hasOverpass bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM canard_devices WHERE source = 'overpass' AND is_active = TRUE)`).Scan(&hasOverpass); err == nil && hasOverpass {
		return s.CleanupSupersededSeedAndStraightOPP(ctx)
	}

	records := BuildSeedRecords()
	if len(records) == 0 {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin canard seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	for _, r := range records {
		batch.Queue(`
			INSERT INTO canard_devices (
				external_id, source, category, subtype, name, locality, voivodeship,
				road_ref, maxspeed, device_model, direction, canard_ref, is_active, tags, geom
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, TRUE, $13::jsonb, ST_GeomFromText($14, 4326)
			)
			ON CONFLICT (external_id) DO NOTHING
		`, r.ExternalID, r.Source, r.Category, r.Subtype, r.Name, r.Locality, r.Voivodeship,
			r.RoadRef, r.Maxspeed, r.DeviceModel, r.Direction, r.CanardRef, r.TagsJSON, r.WKT)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("seed canard_devices: %w", err)
	}
	if err := refreshCountsTx(ctx, tx, "canard_seed", ""); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CleanupSupersededSeedAndStraightOPP removes offline seed placeholders (which are approximate
// 2-point straight lines) and any legacy 2-point node-only Overpass OPP lines once live Overpass
// road-following data is present. User-imported records (source = 'canard_import') are preserved.
func (s *Service) CleanupSupersededSeedAndStraightOPP(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin canard cleanup tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM canard_devices WHERE source = 'canard_seed'`); err != nil {
		return fmt.Errorf("delete superseded canard_seed: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM canard_devices
		WHERE source = 'overpass'
		  AND category = 'average_speed'
		  AND external_id ~ '^osm:rel:[0-9]+$'
		  AND ST_NumPoints(geom) = 2
	`); err != nil {
		return fmt.Errorf("delete straight node-only overpass opp: %w", err)
	}
	if err := refreshCountsTx(ctx, tx, "overpass", ""); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// BuildSeedRecords converts BaselineSeedDevices into normalized DB records including OPP start/end gates.
func BuildSeedRecords() []DeviceRecord {
	out := make([]DeviceRecord, 0, len(BaselineSeedDevices)*2)
	for _, d := range BaselineSeedDevices {
		if len(d.Coords) == 0 {
			continue
		}
		tagsBytes, _ := json.Marshal(map[string]string{
			"source":       "CANARD GITD",
			"road_ref":     d.RoadRef,
			"locality":     d.Locality,
			"voivodeship":  d.Voivodeship,
			"device_model": d.DeviceModel,
			"direction":    d.Direction,
			"maxspeed":     d.Maxspeed,
			"canard_ref":   d.CanardRef,
		})
		if len(d.Coords) == 1 {
			out = append(out, DeviceRecord{
				ExternalID:  d.ExternalID,
				Source:      "canard_seed",
				Category:    d.Category,
				Subtype:     d.Subtype,
				Name:        d.Name,
				Locality:    d.Locality,
				Voivodeship: d.Voivodeship,
				RoadRef:     d.RoadRef,
				Maxspeed:    d.Maxspeed,
				DeviceModel: d.DeviceModel,
				Direction:   d.Direction,
				CanardRef:   d.CanardRef,
				TagsJSON:    string(tagsBytes),
				WKT:         pointWKT(d.Coords[0][0], d.Coords[0][1]),
			})
		} else {
			out = append(out, DeviceRecord{
				ExternalID:  d.ExternalID,
				Source:      "canard_seed",
				Category:    d.Category,
				Subtype:     d.Subtype,
				Name:        d.Name,
				Locality:    d.Locality,
				Voivodeship: d.Voivodeship,
				RoadRef:     d.RoadRef,
				Maxspeed:    d.Maxspeed,
				DeviceModel: d.DeviceModel,
				Direction:   d.Direction,
				CanardRef:   d.CanardRef,
				TagsJSON:    string(tagsBytes),
				WKT:         lineWKT(d.Coords),
			})
			if d.Category == "average_speed" {
				start := d.Coords[0]
				end := d.Coords[len(d.Coords)-1]
				out = append(out,
					DeviceRecord{
						ExternalID:  d.ExternalID + ":start",
						Source:      "canard_seed",
						Category:    "average_speed_point",
						Subtype:     "start",
						Name:        "Początek " + d.Name,
						Locality:    d.Locality,
						Voivodeship: d.Voivodeship,
						RoadRef:     d.RoadRef,
						Maxspeed:    d.Maxspeed,
						DeviceModel: d.DeviceModel,
						Direction:   d.Direction,
						TagsJSON:    string(tagsBytes),
						WKT:         pointWKT(start[0], start[1]),
					},
					DeviceRecord{
						ExternalID:  d.ExternalID + ":end",
						Source:      "canard_seed",
						Category:    "average_speed_point",
						Subtype:     "end",
						Name:        "Koniec " + d.Name,
						Locality:    d.Locality,
						Voivodeship: d.Voivodeship,
						RoadRef:     d.RoadRef,
						Maxspeed:    d.Maxspeed,
						DeviceModel: d.DeviceModel,
						Direction:   d.Direction,
						TagsJSON:    string(tagsBytes),
						WKT:         pointWKT(end[0], end[1]),
					},
				)
			}
		}
	}
	return out
}

// StartAutoSync seeds baseline records immediately and performs a non-blocking Overpass sync
// if the last successful Overpass sync is older than 24 hours.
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

type overpassResponse struct {
	Elements []overpassElement `json:"elements"`
}

type overpassElement struct {
	Type     string            `json:"type"`
	ID       int64             `json:"id"`
	Lat      float64           `json:"lat"`
	Lon      float64           `json:"lon"`
	Tags     map[string]string `json:"tags"`
	Geometry []overpassCoord   `json:"geometry"`
	Members  []overpassMember  `json:"members"`
}

type overpassCoord struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type overpassMember struct {
	Type     string          `json:"type"`
	Ref      int64           `json:"ref"`
	Role     string          `json:"role"`
	Lat      float64         `json:"lat"`
	Lon      float64         `json:"lon"`
	Geometry []overpassCoord `json:"geometry"`
}

// ParseOverpassEnforcementJSON converts Overpass JSON (`out body geom;`) into deduplicated DeviceRecords.
func ParseOverpassEnforcementJSON(raw []byte) ([]DeviceRecord, error) {
	var parsed overpassResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parsowanie Overpass JSON: %w", err)
	}

	out := make([]DeviceRecord, 0, len(parsed.Elements))
	seen := make(map[string]bool, len(parsed.Elements))
	addRec := func(r DeviceRecord) {
		if r.ExternalID == "" || r.WKT == "" || seen[r.ExternalID] {
			return
		}
		seen[r.ExternalID] = true
		out = append(out, r)
	}

	for _, el := range parsed.Elements {
		tags := el.Tags
		if len(tags) == 0 {
			continue
		}
		tagsBytes, _ := json.Marshal(tags)
		tagsStr := string(tagsBytes)
		enf := tags["enforcement"]
		roadRef := firstNonEmpty(tags["ref"], tags["road_ref"], tags["addr:street"])
		locality := firstNonEmpty(tags["addr:city"], tags["is_in:city"], tags["addr:place"])
		model := firstNonEmpty(tags["device:model"], tags["camera:type"], tags["operator"])
		dir := tags["direction"]
		canardRef := firstNonEmpty(tags["ref:canard"], tags["ref:gitd"])
		maxspeed := tags["maxspeed"]

		switch el.Type {
		case "node":
			if !validCoord(el.Lat, el.Lon) {
				continue
			}
			cat, sub, defName := classifyEnforcementTags(tags)
			if cat == "" {
				continue
			}
			addRec(DeviceRecord{
				ExternalID:  fmt.Sprintf("osm:node:%d", el.ID),
				Source:      "overpass",
				Category:    cat,
				Subtype:     sub,
				Name:        firstNonEmpty(tags["name"], tags["description"], defName),
				Locality:    locality,
				RoadRef:     roadRef,
				Maxspeed:    maxspeed,
				DeviceModel: model,
				Direction:   dir,
				CanardRef:   canardRef,
				TagsJSON:    tagsStr,
				WKT:         pointWKT(el.Lon, el.Lat),
			})

		case "way":
			if enf != "average_speed" || len(el.Geometry) < 2 {
				continue
			}
			coords := coordsFromOverpass(el.Geometry)
			if len(coords) < 2 {
				continue
			}
			name := firstNonEmpty(tags["name"], tags["description"], "Odcinkowy pomiar prędkości")
			addRec(DeviceRecord{
				ExternalID:  fmt.Sprintf("osm:way:%d", el.ID),
				Source:      "overpass",
				Category:    "average_speed",
				Subtype:     "section",
				Name:        name,
				Locality:    locality,
				RoadRef:     roadRef,
				Maxspeed:    maxspeed,
				DeviceModel: model,
				Direction:   dir,
				CanardRef:   canardRef,
				TagsJSON:    tagsStr,
				WKT:         lineWKT(coords),
			})
			addOPPGates(addRec, fmt.Sprintf("osm:way:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, coords[0], coords[len(coords)-1])

		case "relation":
			switch enf {
			case "average_speed":
				name := firstNonEmpty(tags["name"], tags["description"], "Odcinkowy pomiar prędkości")
				var waySegments [][][2]float64
				var fromPts, toPts, devPts [][2]float64

				for _, m := range el.Members {
					if m.Type == "way" && len(m.Geometry) >= 2 {
						c := coordsFromOverpass(m.Geometry)
						if len(c) >= 2 {
							waySegments = append(waySegments, c)
						}
					} else if m.Type == "node" && validCoord(m.Lat, m.Lon) {
						pt := [2]float64{m.Lon, m.Lat}
						switch m.Role {
						case "from":
							fromPts = append(fromPts, pt)
						case "to":
							toPts = append(toPts, pt)
						case "device", "force", "":
							devPts = append(devPts, pt)
						}
					}
				}

				if len(waySegments) > 0 {
					for idx, seg := range waySegments {
						addRec(DeviceRecord{
							ExternalID:  fmt.Sprintf("osm:rel:%d:w%d", el.ID, idx),
							Source:      "overpass",
							Category:    "average_speed",
							Subtype:     "section",
							Name:        name,
							Locality:    locality,
							RoadRef:     roadRef,
							Maxspeed:    maxspeed,
							DeviceModel: model,
							Direction:   dir,
							CanardRef:   canardRef,
							TagsJSON:    tagsStr,
							WKT:         lineWKT(seg),
						})
					}
					firstSeg := waySegments[0]
					lastSeg := waySegments[len(waySegments)-1]
					startPt := firstSeg[0]
					endPt := lastSeg[len(lastSeg)-1]
					if len(fromPts) > 0 {
						startPt = fromPts[0]
					}
					if len(toPts) > 0 {
						endPt = toPts[len(toPts)-1]
					}
					addOPPGates(addRec, fmt.Sprintf("osm:rel:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, startPt, endPt)
				} else {
					var startPt, endPt [2]float64
					hasPair := false
					switch {
					case len(fromPts) > 0 && len(toPts) > 0:
						startPt, endPt, hasPair = fromPts[0], toPts[len(toPts)-1], true
					case len(devPts) >= 2:
						startPt, endPt, hasPair = devPts[0], devPts[len(devPts)-1], true
					case len(fromPts) > 0 && len(devPts) > 0:
						startPt, endPt, hasPair = fromPts[0], devPts[0], true
					case len(toPts) > 0 && len(devPts) > 0:
						startPt, endPt, hasPair = devPts[0], toPts[0], true
					}
					if hasPair {
						// Node-only OPP relation (no road way members): emit only the verified start/end
						// camera gate markers rather than an invented straight line cutting across fields.
						addOPPGates(addRec, fmt.Sprintf("osm:rel:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, startPt, endPt)
					} else if len(devPts) == 1 {
						addRec(DeviceRecord{
							ExternalID:  fmt.Sprintf("osm:rel:%d:gate", el.ID),
							Source:      "overpass",
							Category:    "average_speed_point",
							Subtype:     "camera",
							Name:        name,
							Locality:    locality,
							RoadRef:     roadRef,
							Maxspeed:    maxspeed,
							DeviceModel: model,
							Direction:   dir,
							CanardRef:   canardRef,
							TagsJSON:    tagsStr,
							WKT:         pointWKT(devPts[0][0], devPts[0][1]),
						})
					}
				}

			case "traffic_signals":
				name := firstNonEmpty(tags["name"], tags["description"], "Kamera RedLight (czerwone światło)")
				if pt, ok := pickRelationPoint(el.Members); ok {
					addRec(DeviceRecord{
						ExternalID:  fmt.Sprintf("osm:rel:%d", el.ID),
						Source:      "overpass",
						Category:    "red_light",
						Subtype:     "traffic_signals",
						Name:        name,
						Locality:    locality,
						RoadRef:     roadRef,
						Maxspeed:    maxspeed,
						DeviceModel: model,
						Direction:   dir,
						CanardRef:   canardRef,
						TagsJSON:    tagsStr,
						WKT:         pointWKT(pt[0], pt[1]),
					})
				}

			case "maxspeed":
				name := firstNonEmpty(tags["name"], tags["description"], "Fotoradar")
				if pt, ok := pickRelationPoint(el.Members); ok {
					addRec(DeviceRecord{
						ExternalID:  fmt.Sprintf("osm:rel:%d", el.ID),
						Source:      "overpass",
						Category:    "speed_camera",
						Subtype:     "maxspeed",
						Name:        name,
						Locality:    locality,
						RoadRef:     roadRef,
						Maxspeed:    maxspeed,
						DeviceModel: model,
						Direction:   dir,
						CanardRef:   canardRef,
						TagsJSON:    tagsStr,
						WKT:         pointWKT(pt[0], pt[1]),
					})
				}
			}
		}
	}

	return out, nil
}

func classifyEnforcementTags(tags map[string]string) (cat, sub, defName string) {
	enf := tags["enforcement"]
	switch enf {
	case "traffic_signals":
		return "red_light", "traffic_signals", "Kamera RedLight (czerwone światło)"
	case "average_speed":
		return "average_speed_point", "camera", "Odcinkowy pomiar prędkości (bramka)"
	case "maxspeed":
		return "speed_camera", "maxspeed", "Fotoradar"
	}
	if tags["highway"] == "speed_camera" {
		return "speed_camera", "maxspeed", "Fotoradar"
	}
	return "", "", ""
}

func pickRelationPoint(members []overpassMember) ([2]float64, bool) {
	for _, prefRole := range []string{"device", "force", "from", ""} {
		for _, m := range members {
			if m.Type == "node" && m.Role == prefRole && validCoord(m.Lat, m.Lon) {
				return [2]float64{m.Lon, m.Lat}, true
			}
		}
	}
	return [2]float64{}, false
}

func addOPPGates(
	add func(DeviceRecord),
	baseID, name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr string,
	startPt, endPt [2]float64,
) {
	add(DeviceRecord{
		ExternalID:  baseID + ":start",
		Source:      "overpass",
		Category:    "average_speed_point",
		Subtype:     "start",
		Name:        "Początek OPP (" + name + ")",
		Locality:    locality,
		RoadRef:     roadRef,
		Maxspeed:    maxspeed,
		DeviceModel: model,
		Direction:   dir,
		CanardRef:   canardRef,
		TagsJSON:    tagsStr,
		WKT:         pointWKT(startPt[0], startPt[1]),
	})
	add(DeviceRecord{
		ExternalID:  baseID + ":end",
		Source:      "overpass",
		Category:    "average_speed_point",
		Subtype:     "end",
		Name:        "Koniec OPP (" + name + ")",
		Locality:    locality,
		RoadRef:     roadRef,
		Maxspeed:    maxspeed,
		DeviceModel: model,
		Direction:   dir,
		CanardRef:   canardRef,
		TagsJSON:    tagsStr,
		WKT:         pointWKT(endPt[0], endPt[1]),
	})
}

func coordsFromOverpass(pts []overpassCoord) [][2]float64 {
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if validCoord(p.Lat, p.Lon) {
			out = append(out, [2]float64{p.Lon, p.Lat})
		}
	}
	return out
}

func validCoord(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) &&
		!math.IsInf(lat, 0) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 &&
		!(lat == 0 && lon == 0)
}

func pointWKT(lon, lat float64) string {
	return fmt.Sprintf("POINT(%.6f %.6f)", lon, lat)
}

func lineWKT(coords [][2]float64) string {
	var sb strings.Builder
	sb.WriteString("LINESTRING(")
	for i, c := range coords {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(fmt.Sprintf("%.6f %.6f", c[0], c[1]))
	}
	sb.WriteString(")")
	return sb.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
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
func ParseGeoJSONImport(raw []byte) ([]DeviceRecord, error) {
	var fc struct {
		Type     string `json:"type"`
		Features []struct {
			ID         any               `json:"id"`
			Properties map[string]any    `json:"properties"`
			Geometry   struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(raw, &fc); err != nil {
		return nil, fmt.Errorf("niepoprawny GeoJSON: %w", err)
	}
	if fc.Type != "FeatureCollection" || len(fc.Features) == 0 {
		return nil, errors.New("oczekiwano FeatureCollection z co najmniej jednym obiektem")
	}

	propStr := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k]; ok && v != nil {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}

	out := make([]DeviceRecord, 0, len(fc.Features))
	for i, f := range fc.Features {
		cat := strings.ToLower(propStr(f.Properties, "category", "type"))
		switch cat {
		case "speed_camera", "fotoradar", "maxspeed":
			cat = "speed_camera"
		case "average_speed", "opp", "odcinkowy":
			cat = "average_speed"
		case "average_speed_point", "opp_gate":
			cat = "average_speed_point"
		case "red_light", "redlight", "rl", "traffic_signals":
			cat = "red_light"
		default:
			continue
		}

		extID := propStr(f.Properties, "external_id", "id", "canard_ref")
		if extID == "" && f.ID != nil {
			extID = fmt.Sprintf("import:%v", f.ID)
		}
		if extID == "" {
			extID = fmt.Sprintf("import:%s:%d", cat, i+1)
		}
		if !strings.HasPrefix(extID, "import:") {
			extID = "import:" + extID
		}

		tagsBytes, _ := json.Marshal(f.Properties)
		base := DeviceRecord{
			ExternalID:  extID,
			Source:      "canard_import",
			Category:    cat,
			Subtype:     propStr(f.Properties, "subtype"),
			Name:        propStr(f.Properties, "name", "nazwa", "locality"),
			Locality:    propStr(f.Properties, "locality", "miejscowosc", "city"),
			Voivodeship: propStr(f.Properties, "voivodeship", "wojewodztwo"),
			RoadRef:     propStr(f.Properties, "road_ref", "droga", "ref"),
			Maxspeed:    propStr(f.Properties, "maxspeed", "limit"),
			DeviceModel: propStr(f.Properties, "device_model", "model"),
			Direction:   propStr(f.Properties, "direction", "kierunek"),
			CanardRef:   propStr(f.Properties, "canard_ref"),
			TagsJSON:    string(tagsBytes),
		}

		switch f.Geometry.Type {
		case "Point":
			var pt []float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &pt); err != nil || len(pt) < 2 || !validCoord(pt[1], pt[0]) {
				continue
			}
			base.WKT = pointWKT(pt[0], pt[1])
			out = append(out, base)
		case "LineString":
			var line [][2]float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &line); err != nil || len(line) < 2 {
				continue
			}
			var clean [][2]float64
			for _, pt := range line {
				if validCoord(pt[1], pt[0]) {
					clean = append(clean, pt)
				}
			}
			if len(clean) < 2 {
				continue
			}
			base.WKT = lineWKT(clean)
			out = append(out, base)
			if cat == "average_speed" {
				addOPPGates(func(r DeviceRecord) {
					r.Source = "canard_import"
					out = append(out, r)
				}, extID, base.Name, base.Locality, base.RoadRef, base.Maxspeed, base.DeviceModel, base.Direction, base.CanardRef, base.TagsJSON, clean[0], clean[len(clean)-1])
			}
		}
	}

	if len(out) == 0 {
		return nil, errors.New("nie znaleziono poprawnych urządzeń CANARD w GeoJSON")
	}
	return out, nil
}

// HandleStatus returns current CANARD sync stats (public).
func (s *Service) HandleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	syncing := s.syncing
	s.mu.Unlock()

	var resp StatusResponse
	resp.Syncing = syncing
	err := s.pool.QueryRow(r.Context(), `
		SELECT last_synced_at, COALESCE(last_source, ''), COALESCE(last_error, ''),
		       speed_cameras_cnt, opp_sections_cnt, opp_gates_cnt, red_light_cnt
		FROM canard_sync_meta WHERE id = 1
	`).Scan(
		&resp.LastSyncedAt, &resp.LastSource, &resp.LastError,
		&resp.SpeedCamerasCnt, &resp.OPPSectionsCnt, &resp.OPPGatesCnt, &resp.RedLightCnt,
	)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu statusu CANARD")
		return
	}
	resp.TotalCount = resp.SpeedCamerasCnt + resp.OPPSectionsCnt + resp.RedLightCnt
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleSync triggers a background sync from public Overpass mirrors (admin-only).
func (s *Service) HandleSync(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
			"status":  "syncing",
			"message": "Synchronizacja CANARD już trwa.",
		})
		return
	}
	s.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if n, err := s.SyncFromOverpass(ctx); err != nil {
			log.Printf("[CANARD] Ręczna synchronizacja nie powiodła się: %v", err)
		} else {
			log.Printf("[CANARD] Ręczna synchronizacja zakończona: %d urządzeń.", n)
		}
	}()

	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
		"status":  "started",
		"message": "Rozpoczęto synchronizację urządzeń CANARD/OSM w tle.",
	})
}

// HandleImport imports a GeoJSON FeatureCollection of CANARD devices (admin-only).
func (s *Service) HandleImport(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxImportBytes+1))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Błąd odczytu danych importu")
		return
	}
	if int64(len(raw)) > maxImportBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Plik GeoJSON przekracza limit 15 MB")
		return
	}
	records, err := ParseGeoJSONImport(raw)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.upsertRecords(r.Context(), records, "canard_import"); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu urządzeń CANARD")
		return
	}
	if s.onSynced != nil {
		s.onSynced()
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"imported": len(records),
	})
}
