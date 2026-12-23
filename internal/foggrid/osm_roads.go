package foggrid

import (
	"container/heap"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/osm"
)

// OSMChunkBits holds the static OSM road bitplanes for a ZChunk block.
type OSMChunkBits struct {
	Drivable ChunkBits
	AllRoads ChunkBits
}

type roadEdge struct {
	sourceNode int64
	targetNode int64
	oneway     int16
	lengthM    float64
	coords     [][2]float64 // [lon, lat]
}

type adjRef struct {
	edgeIdx int32
	toNode  int64
	reverse bool
	costM   float64
}

type bucketKey struct {
	bx int32
	by int32
}

// OSMRoadData holds the cached static OSM road grid and compact road graph
// used for both enclosure checking and sparse-GPS / tunnel map-matching.
type OSMRoadData struct {
	Signature  string
	Chunks     map[ChunkCoord]*OSMChunkBits
	edges      []roadEdge
	adj        map[int64][]adjRef
	nodeCoords map[int64][2]float64
	buckets    map[bucketKey][]int32 // Z=14 spatial hash -> edge indices
	loadedAt   time.Time
}

func bucketForLonLat(lon, lat float64) bucketKey {
	fx, fy := LonLatToGrid20(lon, lat)
	return bucketKey{
		bx: int32(int(fx) >> 6), // 2^14 buckets (~1.4 km in Trojmiasto)
		by: int32(int(fy) >> 6),
	}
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

// BuildOSMRoadData loads osm_road_edges, builds the static 25 m road bitplanes
// and compact routing graph, and persists osm_discovery_grid_chunks if stale.
func BuildOSMRoadData(ctx context.Context, pool *pgxpool.Pool) (*OSMRoadData, error) {
	sig, err := queryOSMSignature(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("query osm road signature: %w", err)
	}

	data := &OSMRoadData{
		Signature:  sig,
		Chunks:     make(map[ChunkCoord]*OSMChunkBits, 1024),
		edges:      make([]roadEdge, 0, 65536),
		adj:        make(map[int64][]adjRef, 65536),
		nodeCoords: make(map[int64][2]float64, 65536),
		buckets:    make(map[bucketKey][]int32, 8192),
		loadedAt:   time.Now(),
	}

	rows, err := pool.Query(ctx, `
		SELECT source_node, target_node, oneway, highway, access_restricted, length_m, ST_AsBinary(geom)
		FROM osm_road_edges;
	`)
	if err != nil {
		return nil, fmt.Errorf("load osm_road_edges: %w", err)
	}
	defer rows.Close()

	markChunk := func(gx, gy int, isBlocking bool) {
		cc, lx, ly := Grid20ToChunkLocal(gx, gy)
		oc := data.Chunks[cc]
		if oc == nil {
			oc = &OSMChunkBits{}
			data.Chunks[cc] = oc
		}
		oc.AllRoads.Set(lx, ly)
		if isBlocking {
			oc.Drivable.Set(lx, ly)
		}
	}

	for rows.Next() {
		var src, dst int64
		var oneway int16
		var highway string
		var restricted bool
		var lengthM float64
		var wkb []byte
		if err := rows.Scan(&src, &dst, &oneway, &highway, &restricted, &lengthM, &wkb); err != nil {
			return nil, err
		}
		coords := ParseWKBLineString(wkb)
		if len(coords) < 2 {
			continue
		}
		isBlocking := osm.IsEnclosureBlockingHighway(highway, restricted)
		for i := 0; i < len(coords)-1; i++ {
			fx0, fy0 := LonLatToGrid20(coords[i][0], coords[i][1])
			fx1, fy1 := LonLatToGrid20(coords[i+1][0], coords[i+1][1])
			RasterizeSegmentSupercover(fx0, fy0, fx1, fy1, 0, func(gx, gy int) {
				markChunk(gx, gy, isBlocking)
			})
		}

		eIdx := int32(len(data.edges))
		data.edges = append(data.edges, roadEdge{
			sourceNode: src,
			targetNode: dst,
			oneway:     oneway,
			lengthM:    math.Max(lengthM, 1.0),
			coords:     coords,
		})
		data.nodeCoords[src] = coords[0]
		data.nodeCoords[dst] = coords[len(coords)-1]

		data.adj[src] = append(data.adj[src], adjRef{edgeIdx: eIdx, toNode: dst, reverse: false, costM: math.Max(lengthM, 1.0)})
		revCost := math.Max(lengthM, 1.0)
		if oneway == 1 {
			revCost *= 1.35 // soft penalty allows bridging oneway digitization mismatches
		}
		data.adj[dst] = append(data.adj[dst], adjRef{edgeIdx: eIdx, toNode: src, reverse: true, costM: revCost})

		bStart := bucketForLonLat(coords[0][0], coords[0][1])
		bEnd := bucketForLonLat(coords[len(coords)-1][0], coords[len(coords)-1][1])
		data.buckets[bStart] = append(data.buckets[bStart], eIdx)
		if bEnd != bStart {
			data.buckets[bEnd] = append(data.buckets[bEnd], eIdx)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	_ = persistOSMChunksIfChanged(ctx, pool, sig, data.Chunks)
	return data, nil
}

func persistOSMChunksIfChanged(ctx context.Context, pool *pgxpool.Pool, sig string, chunks map[ChunkCoord]*OSMChunkBits) error {
	var existingSig string
	err := pool.QueryRow(ctx, `SELECT osm_signature FROM osm_discovery_grid_meta WHERE id = 1;`).Scan(&existingSig)
	if err == nil && existingSig == sig {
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
	if _, err := tx.Exec(ctx, `DELETE FROM osm_discovery_grid_chunks;`); err != nil {
		return err
	}

	rows := make([][]any, 0, len(chunks))
	for cc, oc := range chunks {
		rows = append(rows, []any{
			cc.X, cc.Y, oc.Drivable.ToBytes(), oc.AllRoads.ToBytes(), oc.Drivable.PopCount(),
		})
	}
	if len(rows) > 0 {
		cols := []string{"chunk_x", "chunk_y", "drivable_road_mask", "all_road_mask", "drivable_cells"}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"osm_discovery_grid_chunks"}, cols, pgx.CopyFromRows(rows)); err != nil {
			return err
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

func (d *OSMRoadData) nearestNode(lon, lat, maxDistM float64) (int64, float64, bool) {
	if d == nil || len(d.edges) == 0 {
		return 0, 0, false
	}
	bk := bucketForLonLat(lon, lat)
	bestDist := maxDistM + 1.0
	var bestNode int64
	found := false

	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			for _, eIdx := range d.buckets[bucketKey{bx: bk.bx + dx, by: bk.by + dy}] {
				e := d.edges[eIdx]
				c0 := e.coords[0]
				if dist := HaversineMeters(lat, lon, c0[1], c0[0]); dist < bestDist {
					bestDist = dist
					bestNode = e.sourceNode
					found = true
				}
				c1 := e.coords[len(e.coords)-1]
				if dist := HaversineMeters(lat, lon, c1[1], c1[0]); dist < bestDist {
					bestDist = dist
					bestNode = e.targetNode
					found = true
				}
			}
		}
	}
	if !found || bestDist > maxDistM {
		return 0, 0, false
	}
	return bestNode, bestDist, true
}

type astarItem struct {
	node int64
	g    float64
	f    float64
}

type astarPQ []astarItem

func (p astarPQ) Len() int            { return len(p) }
func (p astarPQ) Less(i, j int) bool  { return p[i].f < p[j].f }
func (p astarPQ) Swap(i, j int)       { p[i], p[j] = p[j], p[i] }
func (p *astarPQ) Push(x any)         { *p = append(*p, x.(astarItem)) }
func (p *astarPQ) Pop() any           { old := *p; it := old[len(old)-1]; *p = old[:len(old)-1]; return it }

// MatchGapToOSMRoads finds a bounded shortest path along osm_road_edges between
// two GPS points (bridging sparse 10-30s GPS sampling and tunnels up to 2.5 km).
func (d *OSMRoadData) MatchGapToOSMRoads(lon1, lat1, lon2, lat2 float64) ([][2]float64, bool) {
	if d == nil || len(d.edges) == 0 {
		return nil, false
	}
	directM := HaversineMeters(lat1, lon1, lat2, lon2)
	if directM < 1.0 || directM > 2500.0 {
		return nil, false
	}

	snapRadius := 60.0
	if directM > 300.0 {
		snapRadius = 90.0
	}
	startNode, _, ok1 := d.nearestNode(lon1, lat1, snapRadius)
	endNode, _, ok2 := d.nearestNode(lon2, lat2, snapRadius)
	if !ok1 || !ok2 {
		return nil, false
	}
	if startNode == endNode {
		return [][2]float64{{lon1, lat1}, d.nodeCoords[startNode], {lon2, lat2}}, true
	}

	maxCost := math.Max(directM*1.85, directM+180.0)
	endCoord := d.nodeCoords[endNode]

	pq := &astarPQ{{node: startNode, g: 0, f: directM}}
	heap.Init(pq)
	bestG := map[int64]float64{startNode: 0}
	type prevStep struct {
		fromNode int64
		edgeIdx  int32
		reverse  bool
	}
	parent := make(map[int64]prevStep, 128)

	const maxExpanded = 1200
	expanded := 0
	found := false

	for pq.Len() > 0 && expanded < maxExpanded {
		cur := heap.Pop(pq).(astarItem)
		if cur.node == endNode {
			found = true
			break
		}
		if g, ok := bestG[cur.node]; ok && cur.g > g+1e-6 {
			continue
		}
		expanded++
		for _, ref := range d.adj[cur.node] {
			ng := cur.g + ref.costM
			if ng > maxCost {
				continue
			}
			if oldG, ok := bestG[ref.toNode]; ok && ng >= oldG {
				continue
			}
			nc := d.nodeCoords[ref.toNode]
			h := HaversineMeters(nc[1], nc[0], endCoord[1], endCoord[0])
			if ng+h > maxCost {
				continue
			}
			bestG[ref.toNode] = ng
			parent[ref.toNode] = prevStep{fromNode: cur.node, edgeIdx: ref.edgeIdx, reverse: ref.reverse}
			heap.Push(pq, astarItem{node: ref.toNode, g: ng, f: ng + h})
		}
	}
	if !found {
		return nil, false
	}

	var revSteps []prevStep
	for cur := endNode; cur != startNode; {
		ps, ok := parent[cur]
		if !ok {
			return nil, false
		}
		revSteps = append(revSteps, ps)
		cur = ps.fromNode
	}

	path := make([][2]float64, 0, len(revSteps)*4+2)
	path = append(path, [2]float64{lon1, lat1})
	for i := len(revSteps) - 1; i >= 0; i-- {
		st := revSteps[i]
		ec := d.edges[st.edgeIdx].coords
		if !st.reverse {
			path = append(path, ec...)
		} else {
			for k := len(ec) - 1; k >= 0; k-- {
				path = append(path, ec[k])
			}
		}
	}
	path = append(path, [2]float64{lon2, lat2})
	return path, true
}
