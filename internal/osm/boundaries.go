package osm

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	boundariesMu       sync.Mutex
	boundariesIndexing atomic.Bool
)

// IsBoundariesIndexing reports whether boundary ingestion is currently running in-process.
func IsBoundariesIndexing() bool {
	return boundariesIndexing.Load()
}

// EnsureBoundariesIndexed extracts administrative boundaries from pbfPath and attributes road edges
// whenever osm_admin_units is empty, osm_road_edges exist without osm_road_edge_admin rows
// or a previous run was interrupted. An interrupted run continues from the last saved batch.
func EnsureBoundariesIndexed(ctx context.Context, pool *pgxpool.Pool, pbfPath string) error {
	boundariesMu.Lock()
	defer boundariesMu.Unlock()

	unitsCount, realUnitsCount, needsWork, err := checkBoundariesWork(ctx, pool)
	if err != nil || !needsWork {
		return err
	}
	boundariesIndexing.Store(true)
	defer boundariesIndexing.Store(false)

	start := time.Now()
	var source boundarySource
	info, statErr := os.Stat(pbfPath)
	if statErr == nil {
		source = boundarySource{file: filepath.Base(pbfPath), size: info.Size()}
	}

	saved, wayERefs, unfinished, err := loadBoundaryProgress(ctx, pool)
	if err != nil {
		return err
	}
	if unfinished {
		// Stopped while the units themselves were being saved: they are incomplete and have to be read again.
		unitsCount, saved = 0, nil
	}
	if saved != nil && unitsCount > 0 && (statErr != nil || *saved == source) {
		log.Printf("[OSM BOUNDARIES] Wznawiam przerwane przypisywanie krawędzi do granic.")
		if err := attributeEdgesAndBuildStreets(ctx, pool, wayERefs); err != nil {
			return err
		}
		log.Printf("[OSM BOUNDARIES] Zakończono wznowione indeksowanie granic w %v.", time.Since(start).Round(time.Millisecond))
		return nil
	}

	if statErr != nil {
		if unitsCount > 0 && realUnitsCount > 0 {
			if err := runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
				return startBoundaryProgressTx(ctx, tx, source, nil, 0)
			}); err != nil {
				return err
			}
			return attributeEdgesAndBuildStreets(ctx, pool, nil)
		}
		return ensureFallbackHierarchyLocked(ctx, pool)
	}

	log.Printf("[OSM BOUNDARIES] Indeksowanie granic administracyjnych z %s...", pbfPath)
	extracted, placeWikidata, wayERefs, err := extractAdminBoundariesAndMetaFromPBF(pbfPath)
	if err != nil {
		return fmt.Errorf("ekstrakcja granic z PBF: %w", err)
	}
	if len(extracted) == 0 {
		log.Printf("[OSM BOUNDARIES] Brak zamkniętych granic w %s — używam hierarchii zastępczej.", pbfPath)
		return ensureFallbackHierarchyLocked(ctx, pool)
	}

	if err := ingestBoundaries(ctx, pool, source, extracted, placeWikidata, wayERefs); err != nil {
		return err
	}
	log.Printf("[OSM BOUNDARIES] Granice i miejscowości zapisane po %v.", time.Since(start).Round(time.Second))
	if err := attributeEdgesAndBuildStreets(ctx, pool, wayERefs); err != nil {
		return err
	}
	log.Printf("[OSM BOUNDARIES] Zakończono indeksowanie %d granic w %v.", len(extracted), time.Since(start).Round(time.Millisecond))
	return nil
}

// EnsureFallbackHierarchyIfEmpty creates synthetic world->continent->country hierarchy when osm_admin_units is empty.
func EnsureFallbackHierarchyIfEmpty(ctx context.Context, pool *pgxpool.Pool) error {
	boundariesMu.Lock()
	defer boundariesMu.Unlock()

	_, _, needsWork, err := checkBoundariesWork(ctx, pool)
	if err != nil || !needsWork {
		return err
	}
	boundariesIndexing.Store(true)
	defer boundariesIndexing.Store(false)
	return ensureFallbackHierarchyLocked(ctx, pool)
}

// EnsureFallbackHierarchy builds the synthetic 3-level hierarchy (world -> continent -> country)
// and attributes all existing osm_road_edges + osm_streets when no PBF file is available.
func EnsureFallbackHierarchy(ctx context.Context, pool *pgxpool.Pool) error {
	boundariesMu.Lock()
	defer boundariesMu.Unlock()
	boundariesIndexing.Store(true)
	defer boundariesIndexing.Store(false)
	return ensureFallbackHierarchyLocked(ctx, pool)
}

func checkBoundariesWork(ctx context.Context, pool *pgxpool.Pool) (unitsCount, realUnitsCount int64, needsWork bool, err error) {
	var edgesCount, edgeAdminCount int64
	if err = pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE is_synthetic = FALSE) FROM osm_admin_units`).Scan(&unitsCount, &realUnitsCount); err != nil {
		return 0, 0, false, fmt.Errorf("sprawdzanie osm_admin_units: %w", err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM osm_road_edges`).Scan(&edgesCount); err != nil {
		return 0, 0, false, fmt.Errorf("sprawdzanie osm_road_edges: %w", err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM osm_road_edge_admin`).Scan(&edgeAdminCount); err != nil {
		return 0, 0, false, fmt.Errorf("sprawdzanie osm_road_edge_admin: %w", err)
	}
	var interrupted bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM osm_boundaries_progress)`).Scan(&interrupted); err != nil {
		return 0, 0, false, fmt.Errorf("sprawdzanie osm_boundaries_progress: %w", err)
	}
	needsWork = interrupted || unitsCount == 0 || (edgesCount > 0 && edgeAdminCount == 0)
	return unitsCount, realUnitsCount, needsWork, nil
}

func runInTx(ctx context.Context, pool *pgxpool.Pool, fn func(context.Context, pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ensureFallbackHierarchyLocked(ctx context.Context, pool *pgxpool.Pool) error {
	return runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `TRUNCATE TABLE osm_road_edge_admin, osm_streets, osm_admin_units, osm_boundaries_progress RESTART IDENTITY CASCADE;`); err != nil {
			return fmt.Errorf("czyszczenie przed fallback hierarchy: %w", err)
		}
		worldID, continentID, err := insertWorldAndContinentTx(ctx, tx)
		if err != nil {
			return err
		}
		var countryID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO osm_admin_units (unit_key, osm_id, osm_type, level, level_order, admin_level, name, name_normalized, parent_id, world_id, continent_id, is_synthetic, has_full_osm_data)
			VALUES ('country:PL', 49715, 'synthetic', 'country', 3, 2, 'Polska', 'polska', $1, $2, $1, TRUE, FALSE)
			RETURNING unit_id`, continentID, worldID).Scan(&countryID); err != nil {
			return fmt.Errorf("wstawianie fallback country:PL: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO osm_road_edge_admin (edge_id, world_id, continent_id, country_id)
			SELECT edge_id, $1, $2, $3 FROM osm_road_edges ON CONFLICT (edge_id) DO NOTHING;`, worldID, continentID, countryID); err != nil {
			return fmt.Errorf("przypisanie krawędzi fallback: %w", err)
		}
		if err := buildStreetsFromEdgesTx(ctx, tx, nil); err != nil {
			return err
		}
		if err := updateChildCountsAndMetricsTx(ctx, tx); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			WITH ext AS (SELECT MIN(ST_XMin(geom)) AS min_lon, MIN(ST_YMin(geom)) AS min_lat, MAX(ST_XMax(geom)) AS max_lon, MAX(ST_YMax(geom)) AS max_lat FROM osm_road_edges)
			UPDATE osm_admin_units u SET bbox_min_lon = ext.min_lon, bbox_min_lat = ext.min_lat, bbox_max_lon = ext.max_lon, bbox_max_lat = ext.max_lat,
				centroid_lon = (ext.min_lon + ext.max_lon)*0.5, centroid_lat = (ext.min_lat + ext.max_lat)*0.5
			FROM ext WHERE ext.min_lon IS NOT NULL AND u.unit_id IN ($1, $2, $3);`, worldID, continentID, countryID)
		return err
	})
}

func extractAdminBoundariesFromPBF(pbfPath string) ([]extractedBoundary, error) {
	out, _, _, err := extractAdminBoundariesAndMetaFromPBF(pbfPath)
	return out, err
}

func extractAdminBoundariesAndMetaFromPBF(pbfPath string) ([]extractedBoundary, map[int64]string, map[int64]string, error) {
	var relations []boundaryRelation
	neededWays := make(map[int64]struct{}, 16_000)
	wayERefs := make(map[int64]string, 4096)
	if err := ReadPBF(pbfPath, Callbacks{OnRelation: func(r RelationData) {
		if r.Tags["type"] == "route" && r.Tags["route"] == "road" {
			network := strings.ToLower(r.Tags["network"])
			if network == "" || strings.Contains(network, "e-road") {
				if eRefs := extractERoadRefs(r.Tags["ref"]); len(eRefs) > 0 {
					joined := strings.Join(eRefs, ";")
					for _, m := range r.Members {
						if m.Type == 1 {
							wayERefs[m.ID] = combineRoadRefs(wayERefs[m.ID], joined)
						}
					}
				}
			}
			return
		}
		if r.Tags["boundary"] != "administrative" {
			return
		}
		level, order, admLevel, ok := adminLevelMeta(r.Tags["admin_level"])
		name := firstNonEmpty(r.Tags["name"], r.Tags["name:pl"])
		if !ok || name == "" {
			return
		}
		hasWay := false
		for _, m := range r.Members {
			if m.Type == 1 && (m.Role == "" || m.Role == "outer" || m.Role == "inner") {
				neededWays[m.ID] = struct{}{}
				hasWay = true
			}
		}
		if hasWay {
			relations = append(relations, boundaryRelation{
				ID: r.ID, Name: name, Level: level, LevelOrder: order,
				AdmLevel: admLevel, ISO3166_2: r.Tags["ISO3166-2"], Wikidata: r.Tags["wikidata"], Members: r.Members,
			})
		}
	}}); err != nil || len(relations) == 0 {
		return nil, nil, nil, err
	}

	wayNodes := make(map[int64][]int64, len(neededWays))
	neededNodes := make(map[int64]struct{}, len(neededWays)*16)
	if err := ReadPBF(pbfPath, Callbacks{OnWay: func(w WayData) {
		if intRef := w.Tags["int_ref"]; intRef != "" {
			if eRefs := extractERoadRefs(intRef); len(eRefs) > 0 {
				wayERefs[w.ID] = combineRoadRefs(wayERefs[w.ID], strings.Join(eRefs, ";"))
			}
		}
		if _, ok := neededWays[w.ID]; ok && len(w.NodeIDs) >= 2 {
			wayNodes[w.ID] = w.NodeIDs
			for _, nid := range w.NodeIDs {
				neededNodes[nid] = struct{}{}
			}
		}
	}}); err != nil {
		return nil, nil, nil, err
	}

	nodeCoords := make(map[int64]coordPair, len(neededNodes))
	placeWikidata := make(map[int64]string, 4096)
	if err := ReadPBF(pbfPath, Callbacks{OnNode: func(n NodeData) {
		if _, ok := neededNodes[n.ID]; ok {
			nodeCoords[n.ID] = coordPair{lat: n.Lat, lon: n.Lon, valid: true}
		}
		if place := n.Tags["place"]; (place == "city" || place == "town" || place == "village") && n.Tags["wikidata"] != "" {
			placeWikidata[n.ID] = n.Tags["wikidata"]
		}
	}}); err != nil {
		return nil, nil, nil, err
	}

	out := make([]extractedBoundary, 0, len(relations))
	for _, rel := range relations {
		if wkt, bbox, ok := assembleRelationPolygonWKT(rel, wayNodes, nodeCoords); ok {
			out = append(out, extractedBoundary{
				UnitKey: fmt.Sprintf("rel:%d", rel.ID), OSMID: rel.ID,
				Level: rel.Level, LevelOrder: rel.LevelOrder, AdminLevel: rel.AdmLevel,
				Name: rel.Name, NameNormalized: FoldPolish(rel.Name), ISO3166_2: rel.ISO3166_2, Wikidata: rel.Wikidata,
				MultiLineWKT: wkt, MinLon: bbox[0], MinLat: bbox[1], MaxLon: bbox[2], MaxLat: bbox[3],
			})
		}
	}
	return out, placeWikidata, wayERefs, nil
}

// ingestBoundaries saves the units on several connections, so it is not one transaction.
// Until it ends, osm_boundaries_progress holds unitsUnfinished and a restart begins from the file again.
func ingestBoundaries(ctx context.Context, pool *pgxpool.Pool, source boundarySource, extracted []extractedBoundary, placeWikidata, wayERefs map[int64]string) error {
	var continentID int64
	if err := runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `TRUNCATE TABLE osm_road_edge_admin, osm_streets, osm_admin_units RESTART IDENTITY CASCADE;`); err != nil {
			return fmt.Errorf("czyszczenie tabel granic: %w", err)
		}
		if err := startBoundaryProgressTx(ctx, tx, source, wayERefs, unitsUnfinished); err != nil {
			return err
		}
		var err error
		_, continentID, err = insertWorldAndContinentTx(ctx, tx)
		return err
	}); err != nil {
		return err
	}

	const batchSize = 100
	batches := (len(extracted) + batchSize - 1) / batchSize
	if err := runParallel(ctx, importWorkers(pool), batches, func(ctx context.Context, i int) error {
		first := i * batchSize
		return insertBoundaries(ctx, pool, continentID+int64(first)+1, extracted[first:min(first+batchSize, len(extracted))])
	}); err != nil {
		return err
	}

	if err := runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('osm_admin_units', 'unit_id'), $1)`, continentID+int64(len(extracted))); err != nil {
			return fmt.Errorf("numeracja granic: %w", err)
		}
		if _, err := tx.Exec(ctx, `ANALYZE osm_admin_units;`); err != nil {
			return err
		}
		return linkAdminHierarchyTx(ctx, tx, continentID, inferFallbackCountry(extracted))
	}); err != nil {
		return err
	}
	if err := synthesizeMissingLocalities(ctx, pool, placeWikidata); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `ANALYZE osm_admin_units;`); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, `UPDATE osm_boundaries_progress SET next_edge_id = 0`)
	return err
}

// insertBoundaries numbers the units itself: when units of one level overlap, the lower unit_id wins,
// and that must not depend on which connection was faster.
func insertBoundaries(ctx context.Context, pool *pgxpool.Pool, firstUnitID int64, boundaries []extractedBoundary) error {
	batch := &pgx.Batch{}
	for i, b := range boundaries {
		batch.Queue(`
			INSERT INTO osm_admin_units (unit_id, unit_key, osm_id, osm_type, level, level_order, admin_level, name, name_normalized,
				is_synthetic, has_full_osm_data, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat, centroid_lon, centroid_lat, geom, wikidata)
			SELECT $10, $1, $2, 'relation', $3, $4, $5, $6, $7, FALSE, TRUE,
				ST_XMin(g), ST_YMin(g), ST_XMax(g), ST_YMax(g), ST_X(pt), ST_Y(pt), g, NULLIF($9, '')
			FROM (SELECT ST_Multi(ST_CollectionExtract(ST_MakeValid(ST_BuildArea(ST_GeomFromText($8, 4326))), 3)) AS g OFFSET 0) sub
			CROSS JOIN LATERAL (SELECT ST_PointOnSurface(g) AS pt OFFSET 0) p
			WHERE g IS NOT NULL AND NOT ST_IsEmpty(g) AND ST_Area(g) > 0;`,
			b.UnitKey, b.OSMID, b.Level, b.LevelOrder, b.AdminLevel, b.Name, b.NameNormalized, b.MultiLineWKT, b.Wikidata, firstUnitID+int64(i))
	}
	if err := pool.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("wstawianie geometrii granic: %w", err)
	}
	return nil
}

func insertWorldAndContinentTx(ctx context.Context, tx pgx.Tx) (int64, int64, error) {
	var worldID, continentID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO osm_admin_units (unit_key, osm_type, level, level_order, name, name_normalized, is_synthetic, has_full_osm_data, wikidata)
		VALUES ('world:earth', 'synthetic', 'world', 1, 'Ziemia', 'ziemia', TRUE, FALSE, 'Q2') RETURNING unit_id`).Scan(&worldID); err != nil {
		return 0, 0, fmt.Errorf("wstawianie world:earth: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO osm_admin_units (unit_key, osm_type, level, level_order, name, name_normalized, parent_id, world_id, is_synthetic, has_full_osm_data, wikidata)
		VALUES ('continent:europe', 'synthetic', 'continent', 2, 'Europa', 'europa', $1, $1, TRUE, FALSE, 'Q46') RETURNING unit_id`, worldID).Scan(&continentID); err != nil {
		return 0, 0, fmt.Errorf("wstawianie continent:europe: %w", err)
	}
	return worldID, continentID, nil
}

type fallbackCountryMeta struct {
	unitKey  string
	name     string
	nameNorm string
	wikidata string
}

func inferFallbackCountry(extracted []extractedBoundary) fallbackCountryMeta {
	counts := make(map[string]int)
	for _, b := range extracted {
		if b.LevelOrder == 4 && b.ISO3166_2 != "" {
			if idx := strings.IndexByte(b.ISO3166_2, '-'); idx > 0 {
				cc := strings.ToUpper(strings.TrimSpace(b.ISO3166_2[:idx]))
				if len(cc) == 2 {
					counts[cc]++
				}
			}
		}
	}
	bestCC, bestCnt := "", 0
	for cc, cnt := range counts {
		if cnt > bestCnt || (cnt == bestCnt && cc < bestCC) {
			bestCC, bestCnt = cc, cnt
		}
	}
	switch bestCC {
	case "PL":
		return fallbackCountryMeta{unitKey: "country:PL", name: "Polska", nameNorm: "polska", wikidata: "Q36"}
	case "":
		return fallbackCountryMeta{unitKey: "country:REGION", name: "Region", nameNorm: "region", wikidata: ""}
	default:
		return fallbackCountryMeta{
			unitKey:  "country:" + bestCC,
			name:     bestCC,
			nameNorm: strings.ToLower(bestCC),
			wikidata: "",
		}
	}
}

func linkAdminHierarchyTx(ctx context.Context, tx pgx.Tx, continentID int64, fallbackCountry fallbackCountryMeta) error {
	if _, err := tx.Exec(ctx, `UPDATE osm_admin_units SET parent_id = $1 WHERE level_order = 3 AND parent_id IS NULL;`, continentID); err != nil {
		return err
	}
	if err := linkLevelToParentsTx(ctx, tx, 4, []int16{3}, false); err != nil {
		return err
	}

	var unlinkedVoiv, countryCount int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE level_order = 4 AND parent_id IS NULL`).Scan(&unlinkedVoiv); err != nil {
		return fmt.Errorf("sprawdzanie niepowiązanych regionów: %w", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE level_order = 3`).Scan(&countryCount); err != nil {
		return fmt.Errorf("sprawdzanie liczby krajów: %w", err)
	}
	if unlinkedVoiv > 0 || countryCount == 0 {
		var countryFallbackID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO osm_admin_units (unit_key, osm_type, level, level_order, admin_level, name, name_normalized, parent_id, is_synthetic, has_full_osm_data, wikidata)
			VALUES ($1, 'synthetic', 'country', 3, 2, $2, $3, $4, TRUE, FALSE, NULLIF($5, ''))
			ON CONFLICT (unit_key) DO UPDATE SET parent_id = EXCLUDED.parent_id, wikidata = COALESCE(osm_admin_units.wikidata, EXCLUDED.wikidata) RETURNING unit_id`,
			fallbackCountry.unitKey, fallbackCountry.name, fallbackCountry.nameNorm, continentID, fallbackCountry.wikidata).Scan(&countryFallbackID); err != nil {
			return fmt.Errorf("tworzenie %s: %w", fallbackCountry.unitKey, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE osm_admin_units SET parent_id = $1 WHERE level_order = 4 AND parent_id IS NULL;`, countryFallbackID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			WITH cu AS (SELECT ST_Multi(ST_Union(geom)) AS g FROM osm_admin_units WHERE parent_id = $1 AND geom IS NOT NULL),
			fu AS (SELECT ST_Multi(ST_Union(geom)) AS g FROM osm_admin_units WHERE level_order = (SELECT MIN(level_order) FROM osm_admin_units WHERE level_order >= 4 AND geom IS NOT NULL) AND geom IS NOT NULL),
			ch AS (SELECT COALESCE((SELECT g FROM cu), (SELECT g FROM fu)) AS g)
			UPDATE osm_admin_units u SET geom = ch.g, bbox_min_lon = ST_XMin(ch.g), bbox_min_lat = ST_YMin(ch.g),
				bbox_max_lon = ST_XMax(ch.g), bbox_max_lat = ST_YMax(ch.g), centroid_lon = ST_X(ST_PointOnSurface(ch.g)), centroid_lat = ST_Y(ST_PointOnSurface(ch.g))
			FROM ch WHERE u.unit_id = $1 AND ch.g IS NOT NULL;`, countryFallbackID); err != nil {
			return err
		}
	}

	parentChoice := func(order int16, primary, fallback []int16) ([]int16, error) {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM osm_admin_units WHERE level_order = $1)`, order).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			return primary, nil
		}
		return fallback, nil
	}
	p5, err := parentChoice(4, []int16{4}, []int16{3})
	if err != nil {
		return err
	}
	p6, err := parentChoice(5, []int16{5}, []int16{4, 3})
	if err != nil {
		return err
	}
	p7, err := parentChoice(6, []int16{6}, []int16{5, 4, 3})
	if err != nil {
		return err
	}
	for _, st := range []struct {
		child   int16
		parents []int16
	}{
		{5, p5},
		{6, p6},
		{7, p7},
		{8, []int16{7, 6}},
	} {
		if err := linkLevelToParentsTx(ctx, tx, st.child, st.parents, true); err != nil {
			return err
		}
	}

	for order := int16(2); order <= 8; order++ {
		if _, err := tx.Exec(ctx, `
			UPDATE osm_admin_units c SET
				world_id = COALESCE(p.world_id, CASE WHEN p.level = 'world' THEN p.unit_id END),
				continent_id = COALESCE(p.continent_id, CASE WHEN p.level = 'continent' THEN p.unit_id END),
				country_id = COALESCE(p.country_id, CASE WHEN p.level = 'country' THEN p.unit_id END),
				voivodeship_id = COALESCE(p.voivodeship_id, CASE WHEN p.level = 'voivodeship' THEN p.unit_id END),
				county_id = COALESCE(p.county_id, CASE WHEN p.level = 'county' THEN p.unit_id END),
				commune_id = COALESCE(p.commune_id, CASE WHEN p.level = 'commune' THEN p.unit_id END),
				locality_id = COALESCE(p.locality_id, CASE WHEN p.level = 'locality' THEN p.unit_id END)
			FROM osm_admin_units p WHERE c.parent_id = p.unit_id AND c.level_order = $1;`, order); err != nil {
			return fmt.Errorf("propagacja przodków %d: %w", order, err)
		}
	}
	for _, pOrder := range []int16{2, 1} {
		if _, err := tx.Exec(ctx, `
			WITH agg AS (SELECT parent_id, MIN(bbox_min_lon) AS min_lon, MIN(bbox_min_lat) AS min_lat, MAX(bbox_max_lon) AS max_lon, MAX(bbox_max_lat) AS max_lat
				FROM osm_admin_units WHERE parent_id IS NOT NULL AND bbox_min_lon IS NOT NULL GROUP BY parent_id)
			UPDATE osm_admin_units p SET bbox_min_lon = agg.min_lon, bbox_min_lat = agg.min_lat, bbox_max_lon = agg.max_lon, bbox_max_lat = agg.max_lat,
				centroid_lon = (agg.min_lon + agg.max_lon)*0.5, centroid_lat = (agg.min_lat + agg.max_lat)*0.5
			FROM agg WHERE p.unit_id = agg.parent_id AND p.level_order = $1;`, pOrder); err != nil {
			return fmt.Errorf("agregacja bbox %d: %w", pOrder, err)
		}
	}
	return nil
}

func linkLevelToParentsTx(ctx context.Context, tx pgx.Tx, childOrder int16, parentOrders []int16, pruneOrphans bool) error {
	for _, pOrder := range parentOrders {
		if _, err := tx.Exec(ctx, linkToParentsSQL, childOrder, pOrder); err != nil {
			return fmt.Errorf("linkowanie %d->%d: %w", childOrder, pOrder, err)
		}
	}
	if pruneOrphans {
		_, err := tx.Exec(ctx, `DELETE FROM osm_admin_units WHERE level_order = $1 AND parent_id IS NULL;`, childOrder)
		return err
	}
	return nil
}

// linkToParentsSQL picks the parent that covers the child's inner point. Intersections are slow,
// so they are computed only for children covered by several parents or by none. When several parents
// contain the whole child, the smallest one is the closest.
const linkToParentsSQL = `
	WITH ch AS MATERIALIZED (
		SELECT unit_id, geom, ST_SetSRID(ST_MakePoint(centroid_lon, centroid_lat), 4326) AS pt
		FROM osm_admin_units
		WHERE level_order = $1 AND parent_id IS NULL AND geom IS NOT NULL
	),
	covering AS MATERIALIZED (
		SELECT ch.unit_id AS child_id, pa.unit_id AS parent_id, count(*) OVER (PARTITION BY ch.unit_id) AS parents
		FROM ch JOIN osm_admin_units pa ON pa.level_order = $2 AND ST_Covers(pa.geom, ch.pt)
	),
	best AS (
		SELECT child_id, parent_id FROM covering WHERE parents = 1
		UNION ALL
		(SELECT DISTINCT ON (c.child_id) c.child_id, c.parent_id
		 FROM covering c JOIN ch ON ch.unit_id = c.child_id JOIN osm_admin_units pa ON pa.unit_id = c.parent_id
		 WHERE c.parents > 1
		 ORDER BY c.child_id, round((ST_Area(ST_Intersection(pa.geom, ch.geom)) / ST_Area(ch.geom))::numeric, 6) DESC,
			ST_Area(pa.geom), c.parent_id)
		UNION ALL
		(SELECT DISTINCT ON (ch.unit_id) ch.unit_id, pa.unit_id
		 FROM ch JOIN osm_admin_units pa ON pa.level_order = $2 AND pa.geom && ch.geom
		 CROSS JOIN LATERAL (SELECT ST_Area(ST_Intersection(pa.geom, ch.geom)) AS shared OFFSET 0) x
		 WHERE NOT EXISTS (SELECT 1 FROM covering c WHERE c.child_id = ch.unit_id)
		   AND x.shared > ST_Area(ch.geom) * 0.5
		 ORDER BY ch.unit_id, x.shared DESC, pa.unit_id)
	)
	UPDATE osm_admin_units c SET parent_id = best.parent_id FROM best WHERE c.unit_id = best.child_id;`
