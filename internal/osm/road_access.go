package osm

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func isRestrictedAccessValue(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "private", "no", "restricted", "military", "emergency",
		"agricultural", "forestry", "employees", "staff",
		"delivery", "permit", "customers":
		return true
	default:
		return false
	}
}

func isPermissiveAccessValue(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "yes", "designated", "permissive", "destination", "official":
		return true
	default:
		return false
	}
}

// IsRestrictedRoadAccess reports whether an OSM way's tags indicate private,
// forbidden, or internal non-through motor-vehicle access (driveways, parking
// aisles, gated private streets, military/restricted zones).
func IsRestrictedRoadAccess(tags map[string]string) bool {
	if len(tags) == 0 {
		return false
	}
	for _, key := range []string{"motorcar", "motor_vehicle", "vehicle", "access"} {
		if v := strings.TrimSpace(tags[key]); v != "" {
			if isPermissiveAccessValue(v) {
				break
			}
			if isRestrictedAccessValue(v) {
				return true
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(tags["service"])) {
	case "driveway", "parking_aisle", "alley", "yard", "emergency_access", "drive-through":
		return true
	}
	return false
}

// IsEnclosureBlockingHighway reports whether an OSM road edge represents a
// public drivable through-road that must be visited before an enclosed area
// around it can be marked as discovered by enclosure.
// Private/restricted roads and highway=service (driveways, courtyards, parking
// aisles) never permanently block enclosure discovery.
func IsEnclosureBlockingHighway(highway string, accessRestricted bool) bool {
	if accessRestricted {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(highway)) {
	case "motorway", "motorway_link", "trunk", "trunk_link",
		"primary", "primary_link", "secondary", "secondary_link",
		"tertiary", "tertiary_link", "unclassified",
		"residential", "living_street", "road":
		return true
	default:
		return false
	}
}

// EnsureRoadAccessBackfilled performs a one-time fast way-only scan of pbfPath
// to populate osm_road_edges.access_restricted on databases that were already
// indexed prior to migration 00014.
func EnsureRoadAccessBackfilled(ctx context.Context, pool *pgxpool.Pool, pbfPath string) error {
	if pool == nil || strings.TrimSpace(pbfPath) == "" {
		return nil
	}
	if _, err := os.Stat(pbfPath); err != nil {
		return nil
	}

	fileName := filepath.Base(pbfPath)
	var alreadyDone bool
	err := pool.QueryRow(ctx, `
		SELECT COALESCE(access_backfilled, FALSE)
		FROM osm_import_meta
		WHERE file_name = $1;
	`, fileName).Scan(&alreadyDone)
	if err != nil {
		return nil
	}
	if alreadyDone {
		return nil
	}

	start := time.Now()
	restrictedWayIDs := make([]int64, 0, 8192)
	if err := ReadPBF(pbfPath, Callbacks{
		OnWay: func(w WayData) {
			if len(w.Tags) == 0 {
				return
			}
			if !isDrivableHighway(w.Tags["highway"]) {
				return
			}
			if IsRestrictedRoadAccess(w.Tags) {
				restrictedWayIDs = append(restrictedWayIDs, w.ID)
			}
		},
	}); err != nil {
		return fmt.Errorf("backfill access_restricted z PBF: %w", err)
	}

	var updated int64
	err = runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if len(restrictedWayIDs) > 0 {
			const batchSize = 10_000
			for i := 0; i < len(restrictedWayIDs); i += batchSize {
				end := i + batchSize
				if end > len(restrictedWayIDs) {
					end = len(restrictedWayIDs)
				}
				tag, err := tx.Exec(ctx, `
					UPDATE osm_road_edges
					SET access_restricted = TRUE
					WHERE osm_way_id = ANY($1::bigint[])
					  AND access_restricted = FALSE;
				`, restrictedWayIDs[i:end])
				if err != nil {
					return err
				}
				updated += tag.RowsAffected()
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE osm_import_meta
			SET access_backfilled = TRUE
			WHERE file_name = $1;
		`, fileName); err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, `DELETE FROM osm_discovery_grid_meta;`)
		return nil
	})
	if err != nil {
		return fmt.Errorf("zapis access_restricted backfill: %w", err)
	}

	log.Printf("[OSM INDEXER] Backfill access_restricted dla %s zakończony w %v (oznaczono %d krawędzi z %d dróg prywatnych/ograniczonych).",
		fileName, time.Since(start).Round(time.Millisecond), updated, len(restrictedWayIDs))
	return nil
}
