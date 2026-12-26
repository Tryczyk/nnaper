package foggrid

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/cache"
	"nnaper/internal/osm"
)

// roadBandRows is the number of chunk rows rasterized at once when the road grid is rebuilt.
// It bounds memory: only the chunks of one band are held at a time.
const roadBandRows = 16

// OSMChunkBits holds the static OSM road bitplanes for a ZChunk block.
type OSMChunkBits struct {
	Drivable ChunkBits
	AllRoads ChunkBits
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// osmRoads reads road data of one OSM import from the database, only for the area that is asked for.
// The whole network of a country does not fit in the memory of a small server.
type osmRoads struct {
	signature string
	tiles     *cache.LRU[*graphTile]
}

// matcher returns a road matcher reading through q, so a caller inside a transaction needs no second connection.
func (r *osmRoads) matcher(ctx context.Context, q querier) *roadMatcher {
	return &roadMatcher{loadTile: func(key graphTileKey) (*graphTile, error) {
		cacheKey := r.signature + "|" + strconv.Itoa(int(key.x)) + "/" + strconv.Itoa(int(key.y))
		if t, ok := r.tiles.Get(cacheKey); ok {
			return t, nil
		}
		edges, err := queryRoadEdges(ctx, q, key.bounds())
		if err != nil {
			return nil, err
		}
		t := buildGraphTile(key, edges)
		r.tiles.Set(cacheKey, t)
		return t, nil
	}}
}

// drivable loads the drivable road bitplanes of the given chunks.
func (r *osmRoads) drivable(ctx context.Context, q querier) drivableLoader {
	return func(coords []ChunkCoord) (map[ChunkCoord]*ChunkBits, error) {
		xs := make([]int32, len(coords))
		ys := make([]int32, len(coords))
		for i, c := range coords {
			xs[i], ys[i] = c.X, c.Y
		}
		rows, err := q.Query(ctx, `
			SELECT c.chunk_x, c.chunk_y, c.drivable_road_mask
			FROM unnest($1::int[], $2::int[]) AS want(x, y)
			JOIN osm_discovery_grid_chunks c ON c.chunk_x = want.x AND c.chunk_y = want.y
			WHERE c.drivable_cells > 0;
		`, xs, ys)
		if err != nil {
			return nil, fmt.Errorf("load road chunks: %w", err)
		}
		defer rows.Close()
		out := make(map[ChunkCoord]*ChunkBits)
		for rows.Next() {
			var cc ChunkCoord
			var mask []byte
			if err := rows.Scan(&cc.X, &cc.Y, &mask); err != nil {
				return nil, err
			}
			out[cc] = ChunkBitsFromBytes(mask)
		}
		return out, rows.Err()
	}
}

type lonLatBox struct {
	minLon, minLat, maxLon, maxLat float64
}

type roadEdge struct {
	sourceNode int64
	targetNode int64
	oneway     int16
	lengthM    float64
	coords     [][2]float64 // [lon, lat]
}

func queryRoadEdges(ctx context.Context, q querier, box lonLatBox) ([]roadEdge, error) {
	rows, err := q.Query(ctx, `
		SELECT source_node, target_node, oneway, length_m, ST_AsBinary(geom)
		FROM osm_road_edges
		WHERE geom && ST_MakeEnvelope($1, $2, $3, $4, 4326)
		ORDER BY edge_id;
	`, box.minLon, box.minLat, box.maxLon, box.maxLat)
	if err != nil {
		return nil, fmt.Errorf("load road graph tile: %w", err)
	}
	defer rows.Close()
	var edges []roadEdge
	for rows.Next() {
		var e roadEdge
		var wkb []byte
		if err := rows.Scan(&e.sourceNode, &e.targetNode, &e.oneway, &e.lengthM, &wkb); err != nil {
			return nil, err
		}
		if e.coords = ParseWKBLineString(wkb); len(e.coords) >= 2 {
			edges = append(edges, e)
		}
	}
	return edges, rows.Err()
}

// ParseWKBLineString decodes a standard PostGIS WKB/EWKB LineString into [lon, lat] pairs.
func ParseWKBLineString(wkb []byte) [][2]float64 {
	if len(wkb) < 9 {
		return nil
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if wkb[0] == 0 {
		bo = binary.BigEndian
	}
	rawType := bo.Uint32(wkb[1:5])
	offset := 5
	if rawType&0x20000000 != 0 { // EWKB SRID flag
		offset += 4
	}
	geomType := rawType & 0xFF
	if geomType != 2 || len(wkb) < offset+4 {
		return nil
	}
	nPts := int(bo.Uint32(wkb[offset : offset+4]))
	offset += 4
	if nPts < 2 || len(wkb) < offset+nPts*16 {
		return nil
	}
	coords := make([][2]float64, nPts)
	for i := 0; i < nPts; i++ {
		lon := math.Float64frombits(bo.Uint64(wkb[offset : offset+8]))
		lat := math.Float64frombits(bo.Uint64(wkb[offset+8 : offset+16]))
		coords[i] = [2]float64{lon, lat}
		offset += 16
	}
	return coords
}

func queryOSMSignature(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	var cnt, maxID, restrictedCnt int64
	err := pool.QueryRow(ctx, `
		SELECT
			COUNT(*)::bigint,
			COALESCE(MAX(edge_id), 0)::bigint,
			COUNT(*) FILTER (WHERE access_restricted)::bigint
		FROM osm_road_edges;
	`).Scan(&cnt, &maxID, &restrictedCnt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("v1:%d:%d:%d", cnt, maxID, restrictedCnt), nil
}

// ensureRoadChunks rebuilds osm_discovery_grid_chunks when they come from another OSM import.
// Roads are rasterized band by band from north to south to keep memory use flat.
func ensureRoadChunks(ctx context.Context, pool *pgxpool.Pool, sig string) error {
	const current = `SELECT EXISTS (SELECT 1 FROM osm_discovery_grid_meta WHERE id = 1 AND osm_signature = $1);`
	var fresh bool
	if err := pool.QueryRow(ctx, current, sig).Scan(&fresh); err != nil {
		return fmt.Errorf("read road grid signature: %w", err)
	}
	if fresh {
		return nil
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('osm_discovery_grid_chunks'));`); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, current, sig).Scan(&fresh); err != nil {
		return err
	}
	if fresh {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM osm_discovery_grid_chunks;`); err != nil {
		return err
	}

	var minLat, maxLat *float64
	if err := tx.QueryRow(ctx, `SELECT MIN(ST_YMin(geom)), MAX(ST_YMax(geom)) FROM osm_road_edges;`).Scan(&minLat, &maxLat); err != nil {
		return fmt.Errorf("read road network extent: %w", err)
	}
	if minLat != nil && maxLat != nil {
		firstRow, lastRow := chunkRow(*maxLat), chunkRow(*minLat)
		for row := firstRow; row <= lastRow; row += roadBandRows {
			chunks, err := rasterizeRoadBand(ctx, tx, row, min32(row+roadBandRows-1, lastRow))
			if err != nil {
				return err
			}
			if err := copyRoadChunks(ctx, tx, chunks); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO osm_discovery_grid_meta (id, osm_signature, updated_at)
		VALUES (1, $1, CURRENT_TIMESTAMP)
		ON CONFLICT (id) DO UPDATE SET
			osm_signature = EXCLUDED.osm_signature,
			updated_at = EXCLUDED.updated_at;
	`, sig); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func chunkRow(lat float64) int32 {
	_, fy := LonLatToGrid20(0, lat)
	return int32(fy) >> ChunkShift
}

func rasterizeRoadBand(ctx context.Context, q querier, firstRow, lastRow int32) (map[ChunkCoord]*OSMChunkBits, error) {
	// One cell of margin: a segment may touch a cell exactly on the band's edge.
	north := gridRowLat(float64(int(firstRow)<<ChunkShift) - 1)
	south := gridRowLat(float64(int(lastRow+1)<<ChunkShift) + 1)
	rows, err := q.Query(ctx, `
		SELECT highway, access_restricted, ST_AsBinary(geom)
		FROM osm_road_edges
		WHERE geom && ST_MakeEnvelope(-180, $1, 180, $2, 4326);
	`, south, north)
	if err != nil {
		return nil, fmt.Errorf("load roads of rows %d..%d: %w", firstRow, lastRow, err)
	}
	defer rows.Close()

	chunks := make(map[ChunkCoord]*OSMChunkBits, 1024)
	for rows.Next() {
		var highway string
		var restricted bool
		var wkb []byte
		if err := rows.Scan(&highway, &restricted, &wkb); err != nil {
			return nil, err
		}
		isBlocking := osm.IsEnclosureBlockingHighway(highway, restricted)
		coords := ParseWKBLineString(wkb)
		for i := 0; i < len(coords)-1; i++ {
			fx0, fy0 := LonLatToGrid20(coords[i][0], coords[i][1])
			fx1, fy1 := LonLatToGrid20(coords[i+1][0], coords[i+1][1])
			RasterizeSegmentSupercover(fx0, fy0, fx1, fy1, 0, func(gx, gy int) {
				cc, lx, ly := Grid20ToChunkLocal(gx, gy)
				if cc.Y < firstRow || cc.Y > lastRow {
					return
				}
				oc := chunks[cc]
				if oc == nil {
					oc = &OSMChunkBits{}
					chunks[cc] = oc
				}
				oc.AllRoads.Set(lx, ly)
				if isBlocking {
					oc.Drivable.Set(lx, ly)
				}
			})
		}
	}
	return chunks, rows.Err()
}

func copyRoadChunks(ctx context.Context, tx pgx.Tx, chunks map[ChunkCoord]*OSMChunkBits) error {
	if len(chunks) == 0 {
		return nil
	}
	coords := make([]ChunkCoord, 0, len(chunks))
	for cc := range chunks {
		coords = append(coords, cc)
	}
	cols := []string{"chunk_x", "chunk_y", "drivable_road_mask", "all_road_mask", "drivable_cells"}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"osm_discovery_grid_chunks"}, cols,
		pgx.CopyFromSlice(len(coords), func(i int) ([]any, error) {
			oc := chunks[coords[i]]
			return []any{coords[i].X, coords[i].Y, oc.Drivable.ToBytes(), oc.AllRoads.ToBytes(), oc.Drivable.PopCount()}, nil
		}))
	if err != nil {
		return fmt.Errorf("save road chunks: %w", err)
	}
	return nil
}
