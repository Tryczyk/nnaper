package osm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// edgeBatchSpan is the edge_id range attributed and committed in one transaction.
var edgeBatchSpan int64 = 250_000

// boundarySource identifies the PBF file the saved progress belongs to.
type boundarySource struct {
	file string
	size int64
}

func loadBoundaryProgress(ctx context.Context, pool *pgxpool.Pool) (*boundarySource, map[int64]string, error) {
	var src boundarySource
	var refs []byte
	err := pool.QueryRow(ctx, `SELECT file_name, file_size, way_e_refs FROM osm_boundaries_progress`).Scan(&src.file, &src.size, &refs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("odczyt postępu granic: %w", err)
	}
	wayERefs := make(map[int64]string)
	if err := json.Unmarshal(refs, &wayERefs); err != nil {
		return nil, nil, fmt.Errorf("odczyt numerów dróg E: %w", err)
	}
	return &src, wayERefs, nil
}

func startBoundaryProgressTx(ctx context.Context, tx pgx.Tx, src boundarySource, wayERefs map[int64]string) error {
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
	if _, err := tx.Exec(ctx, `INSERT INTO osm_boundaries_progress (file_name, file_size, way_e_refs) VALUES ($1, $2, $3::text::jsonb)`,
		src.file, src.size, string(refs)); err != nil {
		return fmt.Errorf("zapis postępu granic: %w", err)
	}
	return nil
}

// attributeEdgesAndBuildStreets continues from osm_boundaries_progress. Every batch of edges is committed
// together with its position, so stopping the server loses at most one batch.
func attributeEdgesAndBuildStreets(ctx context.Context, pool *pgxpool.Pool, wayERefs map[int64]string) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	if err := attributeEdges(ctx, conn); err != nil {
		return err
	}
	return runInConnTx(ctx, conn, func(tx pgx.Tx) error {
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

func runInConnTx(ctx context.Context, conn *pgxpool.Conn, fn func(pgx.Tx) error) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET LOCAL synchronous_commit = off; SET LOCAL work_mem = '64MB'; SET LOCAL maintenance_work_mem = '256MB';`); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func attributeEdges(ctx context.Context, conn *pgxpool.Conn) error {
	var nextEdgeID, minEdgeID, maxEdgeID int64
	if err := conn.QueryRow(ctx, `SELECT next_edge_id FROM osm_boundaries_progress`).Scan(&nextEdgeID); err != nil {
		return fmt.Errorf("odczyt postępu granic: %w", err)
	}
	if err := conn.QueryRow(ctx, `SELECT COALESCE(MIN(edge_id), 0), COALESCE(MAX(edge_id), 0) FROM osm_road_edges`).Scan(&minEdgeID, &maxEdgeID); err != nil {
		return fmt.Errorf("odczyt zakresu edge_id: %w", err)
	}
	startID := max(minEdgeID, nextEdgeID)
	if maxEdgeID == 0 || startID > maxEdgeID {
		return nil
	}

	var hasPolys bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM osm_admin_units WHERE geom IS NOT NULL)`).Scan(&hasPolys); err != nil {
		return fmt.Errorf("sprawdzanie geometrii jednostek administracyjnych: %w", err)
	}
	if !hasPolys {
		return runInConnTx(ctx, conn, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `
				INSERT INTO osm_road_edge_admin (edge_id, world_id, continent_id, country_id)
				SELECT r.edge_id, (SELECT unit_id FROM osm_admin_units WHERE level = 'world' ORDER BY unit_id LIMIT 1),
					(SELECT unit_id FROM osm_admin_units WHERE level = 'continent' ORDER BY unit_id LIMIT 1),
					(SELECT unit_id FROM osm_admin_units WHERE level = 'country' ORDER BY unit_id LIMIT 1)
				FROM osm_road_edges r ON CONFLICT (edge_id) DO NOTHING;`)
			return err
		})
	}

	// The temporary table outlives single transactions, so it is dropped before the connection returns to the pool.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(cleanupCtx, `DROP TABLE IF EXISTS pg_temp._subdiv_admin`)
	}()
	if err := runInConnTx(ctx, conn, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			DROP TABLE IF EXISTS pg_temp._subdiv_admin;
			CREATE TEMP TABLE _subdiv_admin AS
			SELECT u.unit_id, u.level, u.level_order, u.world_id, u.continent_id,
				u.country_id, u.voivodeship_id, u.county_id, u.commune_id, u.locality_id,
				ST_Subdivide(u.geom, 128) AS geom
			FROM osm_admin_units u
			WHERE u.level_order BETWEEN 3 AND 8 AND u.geom IS NOT NULL AND NOT ST_IsEmpty(u.geom);
			CREATE INDEX ON _subdiv_admin USING GIST (geom);
			ANALYZE _subdiv_admin;`)
		return err
	}); err != nil {
		return fmt.Errorf("przygotowanie podziału geometrii granic: %w", err)
	}

	var hasVoiv, hasAnyPoly bool
	if err := conn.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM _subdiv_admin WHERE level = 'voivodeship'),
			EXISTS (SELECT 1 FROM _subdiv_admin WHERE level IN ('county','commune','locality','country'))
	`).Scan(&hasVoiv, &hasAnyPoly); err != nil {
		return fmt.Errorf("sprawdzanie warstw podziału granic: %w", err)
	}

	for ; startID <= maxEdgeID; startID += edgeBatchSpan {
		endID := startID + edgeBatchSpan
		if err := runInConnTx(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, attributeEdgesSQL, startID, endID, hasVoiv, hasAnyPoly); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE osm_boundaries_progress SET next_edge_id = $1`, endID)
			return err
		}); err != nil {
			return fmt.Errorf("przypisanie krawędzi dróg (%d..%d): %w", startID, endID, err)
		}
		if maxEdgeID-minEdgeID > edgeBatchSpan {
			log.Printf("[OSM BOUNDARIES] Przypisano krawędzie do granic: %d / %d", min(endID-1, maxEdgeID), maxEdgeID)
		}
	}
	return nil
}

const attributeEdgesSQL = `
	WITH ep AS (
		SELECT r.edge_id, ST_PointOnSurface(r.geom) AS pt
		FROM osm_road_edges r
		WHERE r.edge_id >= $1 AND r.edge_id < $2
	),
	fe AS (
		SELECT ep.edge_id, ep.pt FROM ep
		WHERE ($3::boolean AND EXISTS (SELECT 1 FROM _subdiv_admin v WHERE v.level = 'voivodeship' AND v.geom && ep.pt AND ST_Covers(v.geom, ep.pt)))
		   OR (NOT $3::boolean AND $4::boolean AND EXISTS (SELECT 1 FROM _subdiv_admin a WHERE a.level IN ('county','commune','locality','country') AND a.geom && ep.pt AND ST_Covers(a.geom, ep.pt)))
		   OR (NOT $3::boolean AND NOT $4::boolean)
	),
	deepest AS (
		SELECT DISTINCT ON (fe.edge_id) fe.edge_id, u.unit_id, u.level, u.world_id, u.continent_id,
			u.country_id, u.voivodeship_id, u.county_id, u.commune_id, u.locality_id
		FROM fe JOIN _subdiv_admin u ON u.geom && fe.pt AND ST_Covers(u.geom, fe.pt)
		ORDER BY fe.edge_id, u.level_order DESC, u.unit_id ASC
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
	ON CONFLICT (edge_id) DO NOTHING;`
