package osm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
)

// edgeBatchSpan is the edge_id range attributed and committed in one transaction.
var edgeBatchSpan int64 = 250_000

// unitsUnfinished in next_edge_id means that the admin units were still being saved.
const unitsUnfinished int64 = -1

// importWorkers is the number of connections importing at once. It leaves half of the processor
// and most of the pool to requests.
func importWorkers(pool *pgxpool.Pool) int {
	return max(1, min(4, runtime.NumCPU()/2, int(pool.Config().MaxConns)/4))
}

// runParallel calls fn for 0..n-1 on up to workers goroutines, starting in order. The first error stops the rest.
func runParallel(ctx context.Context, workers, n int, fn func(ctx context.Context, i int) error) error {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(workers)
	for i := 0; i < n && ctx.Err() == nil; i++ {
		g.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return fn(ctx, i)
		})
	}
	return g.Wait()
}

// boundarySource identifies the PBF file the saved progress belongs to.
type boundarySource struct {
	file string
	size int64
}

func loadBoundaryProgress(ctx context.Context, pool *pgxpool.Pool) (saved *boundarySource, wayERefs map[int64]string, unfinished bool, err error) {
	var src boundarySource
	var refs []byte
	var nextEdgeID int64
	err = pool.QueryRow(ctx, `SELECT file_name, file_size, next_edge_id, way_e_refs FROM osm_boundaries_progress`).Scan(&src.file, &src.size, &nextEdgeID, &refs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("odczyt postępu granic: %w", err)
	}
	if err := json.Unmarshal(refs, &wayERefs); err != nil {
		return nil, nil, false, fmt.Errorf("odczyt numerów dróg E: %w", err)
	}
	return &src, wayERefs, nextEdgeID == unitsUnfinished, nil
}

func startBoundaryProgressTx(ctx context.Context, tx pgx.Tx, src boundarySource, wayERefs map[int64]string, nextEdgeID int64) error {
	if wayERefs == nil {
		wayERefs = map[int64]string{}
	}
	refs, err := json.Marshal(wayERefs)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `TRUNCATE TABLE osm_road_edge_admin, osm_streets, osm_boundaries_progress RESTART IDENTITY CASCADE;`); err != nil {
		return fmt.Errorf("czyszczenie przypisań krawędzi: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO osm_boundaries_progress (file_name, file_size, next_edge_id, way_e_refs) VALUES ($1, $2, $3, $4::text::jsonb)`,
		src.file, src.size, nextEdgeID, string(refs)); err != nil {
		return fmt.Errorf("zapis postępu granic: %w", err)
	}
	return nil
}

// attributeEdgesAndBuildStreets continues from osm_boundaries_progress. Batches of edges are committed
// one by one, so stopping the server loses only the batches in progress.
func attributeEdgesAndBuildStreets(ctx context.Context, pool *pgxpool.Pool, wayERefs map[int64]string) error {
	if err := attributeEdges(ctx, pool); err != nil {
		return err
	}
	return runImportTx(ctx, pool, func(tx pgx.Tx) error {
		if err := buildStreetsFromEdgesTx(ctx, tx, wayERefs); err != nil {
			return err
		}
		if err := updateChildCountsAndMetricsTx(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM osm_boundaries_progress`)
		return err
	})
}

func runImportTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL synchronous_commit = off; SET LOCAL work_mem = '64MB'; SET LOCAL maintenance_work_mem = '256MB'; SET LOCAL jit = off;`); err != nil {
			return err
		}
		return fn(tx)
	})
}

func attributeEdges(ctx context.Context, pool *pgxpool.Pool) error {
	var nextEdgeID, minEdgeID, maxEdgeID int64
	if err := pool.QueryRow(ctx, `SELECT next_edge_id FROM osm_boundaries_progress`).Scan(&nextEdgeID); err != nil {
		return fmt.Errorf("odczyt postępu granic: %w", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MIN(edge_id), 0), COALESCE(MAX(edge_id), 0) FROM osm_road_edges`).Scan(&minEdgeID, &maxEdgeID); err != nil {
		return fmt.Errorf("odczyt zakresu edge_id: %w", err)
	}
	startID := max(minEdgeID, nextEdgeID)
	if maxEdgeID == 0 || startID > maxEdgeID {
		return nil
	}

	var hasPolys bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM osm_admin_units WHERE geom IS NOT NULL)`).Scan(&hasPolys); err != nil {
		return fmt.Errorf("sprawdzanie geometrii jednostek administracyjnych: %w", err)
	}
	if !hasPolys {
		_, err := pool.Exec(ctx, `
			INSERT INTO osm_road_edge_admin (edge_id, world_id, continent_id, country_id)
			SELECT r.edge_id, (SELECT unit_id FROM osm_admin_units WHERE level = 'world' ORDER BY unit_id LIMIT 1),
				(SELECT unit_id FROM osm_admin_units WHERE level = 'continent' ORDER BY unit_id LIMIT 1),
				(SELECT unit_id FROM osm_admin_units WHERE level = 'country' ORDER BY unit_id LIMIT 1)
			FROM osm_road_edges r ON CONFLICT (edge_id) DO NOTHING;`)
		return err
	}

	workers := importWorkers(pool)
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DROP TABLE IF EXISTS osm_admin_pieces_tmp`)
	}()
	if err := prepareAdminPieces(ctx, pool, workers); err != nil {
		return fmt.Errorf("przygotowanie podziału geometrii granic: %w", err)
	}

	var hasVoiv, hasAnyPoly bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM osm_admin_pieces_tmp WHERE level = 'voivodeship'),
			EXISTS (SELECT 1 FROM osm_admin_pieces_tmp WHERE level IN ('county','commune','locality','country'))
	`).Scan(&hasVoiv, &hasAnyPoly); err != nil {
		return fmt.Errorf("sprawdzanie warstw podziału granic: %w", err)
	}

	batches := int((maxEdgeID-startID)/edgeBatchSpan) + 1
	// Batches may finish out of order; the saved position moves only over an unbroken run of finished ones.
	var mu sync.Mutex
	finished := make([]bool, batches)
	next := 0
	return runParallel(ctx, workers, batches, func(ctx context.Context, i int) error {
		from := startID + int64(i)*edgeBatchSpan
		if err := runImportTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, attributeEdgesSQL, from, from+edgeBatchSpan, hasVoiv, hasAnyPoly)
			return err
		}); err != nil {
			return fmt.Errorf("przypisanie krawędzi dróg (%d..%d): %w", from, from+edgeBatchSpan, err)
		}

		mu.Lock()
		defer mu.Unlock()
		finished[i] = true
		if i != next {
			return nil
		}
		for next < batches && finished[next] {
			next++
		}
		position := startID + int64(next)*edgeBatchSpan
		if _, err := pool.Exec(ctx, `UPDATE osm_boundaries_progress SET next_edge_id = $1`, position); err != nil {
			return fmt.Errorf("zapis postępu granic: %w", err)
		}
		if batches > 1 {
			log.Printf("[OSM BOUNDARIES] Przypisano krawędzie do granic: %d / %d", min(position-1, maxEdgeID), maxEdgeID)
		}
		return nil
	})
}

// prepareAdminPieces cuts the units into small polygons, which are quick to search. The table is shared
// by all import connections, so it cannot be a temporary one.
func prepareAdminPieces(ctx context.Context, pool *pgxpool.Pool, workers int) error {
	if _, err := pool.Exec(ctx, `
		DROP TABLE IF EXISTS osm_admin_pieces_tmp;
		CREATE UNLOGGED TABLE osm_admin_pieces_tmp AS
		SELECT unit_id, level, level_order, world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id, geom::geometry AS geom
		FROM osm_admin_units WITH NO DATA;`); err != nil {
		return err
	}
	if err := runParallel(ctx, workers, workers, func(ctx context.Context, i int) error {
		_, err := pool.Exec(ctx, `
			INSERT INTO osm_admin_pieces_tmp
			SELECT u.unit_id, u.level, u.level_order, u.world_id, u.continent_id,
				u.country_id, u.voivodeship_id, u.county_id, u.commune_id, u.locality_id,
				ST_Subdivide(u.geom, 128)
			FROM osm_admin_units u
			WHERE u.level_order BETWEEN 3 AND 8 AND u.geom IS NOT NULL AND NOT ST_IsEmpty(u.geom)
			  AND u.unit_id % $1 = $2;`, workers, i)
		return err
	}); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, `
		CREATE INDEX ON osm_admin_pieces_tmp USING GIST (geom);
		ANALYZE osm_admin_pieces_tmp;`)
	return err
}

// attributeEdgesSQL assigns every edge to the deepest unit covering its middle. Edges outside
// all voivodeships (the map file reaches a little abroad) are left out.
const attributeEdgesSQL = `
	WITH ep AS MATERIALIZED (
		SELECT r.edge_id, ST_PointOnSurface(r.geom) AS pt
		FROM osm_road_edges r
		WHERE r.edge_id >= $1 AND r.edge_id < $2
	),
	deepest AS (
		SELECT DISTINCT ON (ep.edge_id) ep.edge_id, u.unit_id, u.level, u.world_id, u.continent_id,
			u.country_id, u.voivodeship_id, u.county_id, u.commune_id, u.locality_id,
			bool_or(u.level = 'voivodeship') OVER (PARTITION BY ep.edge_id) AS in_voivodeship,
			bool_or(u.level <> 'district') OVER (PARTITION BY ep.edge_id) AS in_unit
		FROM ep JOIN osm_admin_pieces_tmp u ON ST_Covers(u.geom, ep.pt)
		ORDER BY ep.edge_id, u.level_order DESC, u.unit_id ASC
	)
	INSERT INTO osm_road_edge_admin (edge_id, world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id, district_id)
	SELECT d.edge_id, d.world_id, d.continent_id,
		CASE WHEN d.level = 'country' THEN d.unit_id ELSE d.country_id END,
		CASE WHEN d.level = 'voivodeship' THEN d.unit_id ELSE d.voivodeship_id END,
		CASE WHEN d.level = 'county' THEN d.unit_id ELSE d.county_id END,
		CASE WHEN d.level = 'commune' THEN d.unit_id ELSE d.commune_id END,
		CASE WHEN d.level = 'locality' THEN d.unit_id ELSE d.locality_id END,
		CASE WHEN d.level = 'district' THEN d.unit_id ELSE NULL END
	FROM deepest d
	WHERE CASE WHEN $3::boolean THEN d.in_voivodeship WHEN $4::boolean THEN d.in_unit ELSE TRUE END
	ON CONFLICT (edge_id) DO NOTHING;`
