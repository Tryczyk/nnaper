package foggrid

import (
	"context"
	"testing"

	"nnaper/internal/testdb"
)

func TestRoadGridFollowsOSMImport(t *testing.T) {
	pool := testdb.OpenIsolated(t)
	ctx := context.Background()
	addRoad := func(src, dst int, highway, wkt string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, length_m, speed_kmh, duration_s, geom)
			SELECT 1, $1, $2, $3, ST_Length(g::geography), 50, 1, g FROM ST_GeomFromText($4, 4326) g;
		`, src, dst, highway, wkt); err != nil {
			t.Fatal(err)
		}
	}
	// A road long enough to cross several bands and graph tiles, and a service road.
	addRoad(1, 2, "primary", "LINESTRING(18.60 54.30, 18.60 54.31)")
	addRoad(2, 3, "primary", "LINESTRING(18.60 54.31, 18.60 52.30)")
	addRoad(4, 5, "service", "LINESTRING(19.60 54.30, 19.61 54.30)")

	svc := NewService(pool)
	roads, err := svc.ensureOSMRoads(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var chunks, rowsInRange, drivableChunks int
	if err := pool.QueryRow(ctx, `
		SELECT count(*), max(chunk_y) - min(chunk_y) + 1, count(*) FILTER (WHERE drivable_cells > 0)
		FROM osm_discovery_grid_chunks`).Scan(&chunks, &rowsInRange, &drivableChunks); err != nil {
		t.Fatal(err)
	}
	if rowsInRange <= 2*roadBandRows {
		t.Fatalf("the test road should cross several bands, got %d rows", rowsInRange)
	}
	if drivableChunks != rowsInRange {
		t.Fatalf("a straight north-south road should fill one chunk per row: %d chunks, %d rows", drivableChunks, rowsInRange)
	}
	if chunks <= drivableChunks {
		t.Fatal("the service road should be stored as a non-drivable chunk")
	}

	path, ok, err := roads.matcher(ctx, pool).matchGap(18.60, 54.3001, 18.60, 54.3099)
	if err != nil || !ok || len(path) != 4 {
		t.Fatalf("expected a path along the road, got %v ok=%v err=%v", path, ok, err)
	}
	fx, fy := LonLatToGrid20(18.60, 53.0)
	onRoad, lx, ly := Grid20ToChunkLocal(int(fx), int(fy))
	fx, fy = LonLatToGrid20(19.605, 54.30)
	onService, _, _ := Grid20ToChunkLocal(int(fx), int(fy))
	loaded, err := roads.drivable(ctx, pool)([]ChunkCoord{onRoad, onService})
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[onRoad] == nil || !loaded[onRoad].Get(lx, ly) {
		t.Fatalf("expected only the drivable chunk with the road cell set, got %d chunks", len(loaded))
	}

	addRoad(6, 7, "primary", "LINESTRING(20.60 54.30, 20.61 54.30)")
	svc.InvalidateOSM()
	updated, err := svc.ensureOSMRoads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var after int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_discovery_grid_chunks`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if updated.signature == roads.signature || after <= chunks {
		t.Fatalf("a new road should rebuild the grid: %q -> %q, %d -> %d chunks", roads.signature, updated.signature, chunks, after)
	}
}
