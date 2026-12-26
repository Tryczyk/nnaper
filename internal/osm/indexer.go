package osm

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var indexMu sync.Mutex

type coordPair struct {
	lat   float64
	lon   float64
	valid bool
}

type infraRecord struct {
	osmID    int64
	osmType  string
	category string
	subtype  string
	name     string
	maxspeed string
	tagsJSON string
	wkt      string
}

type poiRecord struct {
	osmID        int64
	osmType      string
	category     string
	subclass     string
	name         string
	openingHours string
	street       string
	housenumber  string
	city         string
	postcode     string
	phone        string
	website      string
	cuisine      string
	operator     string
	brand        string
	tagsJSON     string
	lat          float64
	lon          float64
}

type addressRecord struct {
	osmID      int64
	osmType    string
	placeType  string
	name       string
	street     string
	housenum   string
	city       string
	postcode   string
	searchText string
	importance int16
	lat        float64
	lon        float64
}

type roadEdgeRecord struct {
	osmWayID         int64
	sourceNode       int64
	targetNode       int64
	oneway           int16
	highway          string
	name             string
	roadRef          string
	lengthM          float64
	speedKMH         float64
	durationS        float64
	isRoundabout     bool
	speedBumps       int
	crossings        int
	trafficSignals   int
	isIntersection   bool
	accessRestricted bool
	wkt              string
}

const (
	nodeFlagSignal   uint8 = 1 << 0
	nodeFlagBump     uint8 = 1 << 1
	nodeFlagCrossing uint8 = 1 << 2
	nodeFlagCamera   uint8 = 1 << 3

	currentParserVersion = 2
)

// EnsureIndexed sprawdza, czy dane z pliku .osm.pbf zostały już zaimportowane do PostGIS,
// a jeśli nie — wykonuje jednorazowy, strumieniowy import infrastruktury, POI, adresów i grafu dróg.
func EnsureIndexed(ctx context.Context, pool *pgxpool.Pool, pbfPath string, onIndexed ...func()) error {
	indexMu.Lock()
	defer indexMu.Unlock()

	info, err := os.Stat(pbfPath)
	if err != nil {
		log.Printf("[OSM INDEXER] Plik PBF (%s) niedostępny (%v) — sprawdzam dane w bazie.", pbfPath, err)
		return EnsureFallbackHierarchyIfEmpty(ctx, pool)
	}

	fileName := filepath.Base(pbfPath)
	fileSize := info.Size()

	var existingSize int64
	var existingParserVer int
	err = pool.QueryRow(ctx, `SELECT file_size, COALESCE(parser_version, 1) FROM osm_import_meta WHERE file_name = $1`, fileName).Scan(&existingSize, &existingParserVer)
	if err == nil && existingSize == fileSize && existingParserVer >= currentParserVersion {
		var infraCount, poiCount, addrCount, edgeCount int64
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_infrastructure`).Scan(&infraCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_infrastructure: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_pois`).Scan(&poiCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_pois: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_addresses`).Scan(&addrCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_addresses: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_road_edges`).Scan(&edgeCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_road_edges: %w", err)
		}
		if edgeCount > 0 && (infraCount > 0 || poiCount > 0 || addrCount > 0) {
			log.Printf("[OSM INDEXER] Indeks PostGIS dla %s jest aktualny (v%d, infra=%d, poi=%d, adresy=%d, krawędzie=%d).",
				fileName, existingParserVer, infraCount, poiCount, addrCount, edgeCount)
			if err := EnsureRoadAccessBackfilled(ctx, pool, pbfPath); err != nil {
				log.Printf("[OSM INDEXER WARNING] Backfill access_restricted: %v", err)
			}
			if err := EnsureTurnRestrictionsBackfilled(ctx, pool, pbfPath); err != nil {
				log.Printf("[OSM INDEXER WARNING] Zakazy skrętu: %v", err)
			}
			return EnsureBoundariesIndexed(ctx, pool, pbfPath)
		}
	}

	log.Printf("[OSM INDEXER] Rozpoczynanie strumieniowego indeksowania pliku %s (%.1f MB) do PostGIS...", fileName, float64(fileSize)/(1024*1024))
	startTime := time.Now()

	// Krok 1: Skanowanie dróg i relacji — rejestrujemy potrzebne ID węzłów w kompaktowym indeksie (bez trzymania dróg w RAM)
	nodeStore := newCompactNodeStore(defaultNodeStoreChunkLimit)
	defer nodeStore.Close()

	nodeObstacleFlags := make(map[int64]uint8, 64_000)
	enforcementRelations, enforcementWayIDs, turns, err := runIndexPass1(pbfPath, nodeStore)
	if err != nil {
		return err
	}
	log.Printf("[OSM INDEXER] Przebieg 1/3 zakończony (%d unikalnych węzłów, %d relacji enforcement) w %v.",
		nodeStore.Len(), len(enforcementRelations), time.Since(startTime).Round(time.Millisecond))

	var infraCnt, poiCnt, addrCnt, edgeCnt int64
	err = runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			SET LOCAL synchronous_commit = off;
			SET LOCAL work_mem = '64MB';
			SET LOCAL maintenance_work_mem = '256MB';
			TRUNCATE TABLE osm_infrastructure, osm_pois, osm_addresses, osm_road_edges,
			               osm_road_edge_admin, osm_streets, osm_admin_units, osm_boundaries_progress, profile_road_coverage, user_road_coverage,
			               osm_discovery_grid_chunks, osm_discovery_grid_meta
			RESTART IDENTITY CASCADE;
		`); err != nil {
			return fmt.Errorf("błąd czyszczenia tabel OSM: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE profile_discovery_sync
			SET is_dirty = TRUE, needs_full = TRUE, synced_epochs_cnt = 0, sync_version = sync_version + 1;
		`); err != nil {
			return fmt.Errorf("błąd resetowania profile_discovery_sync: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_discovery_sync
			SET is_dirty = TRUE, sync_version = sync_version + 1;
		`); err != nil {
			return fmt.Errorf("błąd resetowania user_discovery_sync: %w", err)
		}

		stager, err := newOSMBatchStager(ctx, tx)
		if err != nil {
			return err
		}

		if err := runIndexPass2Nodes(pbfPath, nodeStore, nodeObstacleFlags, stager); err != nil {
			return err
		}
		log.Printf("[OSM INDEXER] Przebieg 2/3 (węzły) zakończony w %v.", time.Since(startTime).Round(time.Millisecond))

		enforcementWayCoords, err := runIndexPass3Ways(pbfPath, nodeStore, nodeObstacleFlags, enforcementWayIDs, stager)
		if err != nil {
			return err
		}

		if err := processEnforcementRelations(enforcementRelations, enforcementWayCoords, nodeStore, nodeObstacleFlags, stager); err != nil {
			return err
		}
		if err := stager.flushAll(); err != nil {
			return err
		}
		if err := replaceTurnRestrictions(ctx, tx, turns); err != nil {
			return err
		}
		infraCnt, poiCnt, addrCnt, edgeCnt = stager.infraCnt, stager.poiCnt, stager.addrCnt, stager.edgeCnt

		// Zwolnienie pamięci po indeksowaniu przed ciężką deduplikacją/granicami
		nodeStore.Close()
		nodeObstacleFlags = nil
		enforcementWayCoords = nil
		enforcementWayIDs = nil
		enforcementRelations = nil
		runtime.GC()

		if err := postProcessIndexedInfraTx(ctx, tx); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO osm_import_meta (file_name, file_size, parser_version, access_backfilled, turns_backfilled, imported_at)
			VALUES ($1, $2, $3, TRUE, TRUE, CURRENT_TIMESTAMP)
			ON CONFLICT (file_name) DO UPDATE SET
				file_size = EXCLUDED.file_size,
				parser_version = EXCLUDED.parser_version,
				access_backfilled = TRUE,
				turns_backfilled = TRUE,
				imported_at = CURRENT_TIMESTAMP
		`, fileName, fileSize, currentParserVersion); err != nil {
			return fmt.Errorf("błąd zapisu osm_import_meta: %w", err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	log.Printf("[OSM INDEXER] Przebieg 3/3 + zapis DB zakończone w %v (infra=%d, poi=%d, adresy=%d, krawędzie=%d).",
		time.Since(startTime).Round(time.Millisecond), infraCnt, poiCnt, addrCnt, edgeCnt)

	if err := EnsureBoundariesIndexed(ctx, pool, pbfPath); err != nil {
		return fmt.Errorf("indeksowanie granic administracyjnych: %w", err)
	}

	for _, fn := range onIndexed {
		if fn != nil {
			fn()
		}
	}

	log.Printf("[OSM INDEXER] Zakończono indeksowanie %s w %v: infra=%d, poi=%d, adresy=%d, krawędzie=%d",
		fileName, time.Since(startTime).Round(time.Millisecond),
		infraCnt, poiCnt, addrCnt, edgeCnt)
	return nil
}
