package canard

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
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
