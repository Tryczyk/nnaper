package foggrid

import (
	"math"
	"testing"
)

func makeSyntheticLoopRoute(cc ChunkCoord, x0, y0, x1, y1 int) map[ChunkCoord]*ChunkBits {
	rc := &ChunkBits{}
	for x := x0; x <= x1; x++ {
		rc.Set(x, y0)
		rc.Set(x, y1)
	}
	for y := y0; y <= y1; y++ {
		rc.Set(x0, y)
		rc.Set(x1, y)
	}
	return map[ChunkCoord]*ChunkBits{cc: rc}
}

func TestEnclosureWithoutUncoveredRoadsUnlocksInterior(t *testing.T) {
	cc := ChunkCoord{X: 2260, Y: 1308}
	route := makeSyntheticLoopRoute(cc, 20, 20, 40, 40)
	osmChunks := map[ChunkCoord]*OSMChunkBits{}
	win := ChunkBox{MinX: cc.X, MaxX: cc.X, MinY: cc.Y, MaxY: cc.Y}

	enclosed := ComputeEnclosedMasks(route, osmChunks, win, nil, false)
	ec := enclosed[cc]
	if ec == nil {
		t.Fatal("expected enclosed chunk to be populated")
	}
	// Interior is 19x19 = 361 cells
	if got := ec.PopCount(); got != 361 {
		t.Fatalf("expected 361 enclosed interior cells, got %d", got)
	}
	if !ec.Get(30, 30) {
		t.Fatal("expected center cell (30,30) to be enclosed")
	}
	// Exterior cell outside the loop must remain unvisited
	if ec.Get(5, 5) {
		t.Fatal("expected exterior cell (5,5) to remain unvisited (no unbounded neighbor spread)")
	}
}

func TestEnclosureBlockedByUncoveredPublicRoadAndUnlockedAfterDrivingIt(t *testing.T) {
	cc := ChunkCoord{X: 2260, Y: 1308}
	route := makeSyntheticLoopRoute(cc, 20, 20, 40, 40)
	oc := &OSMChunkBits{}
	// Undriven public residential cul-de-sac extending into the interior
	for y := 21; y <= 35; y++ {
		oc.Drivable.Set(30, y)
	}
	osmChunks := map[ChunkCoord]*OSMChunkBits{cc: oc}
	win := ChunkBox{MinX: cc.X, MaxX: cc.X, MinY: cc.Y, MaxY: cc.Y}

	enclosedBefore := ComputeEnclosedMasks(route, osmChunks, win, nil, false)
	if ec := enclosedBefore[cc]; ec != nil && ec.PopCount() > 0 {
		t.Fatalf("expected 0 enclosed cells while interior public road is uncovered, got %d", ec.PopCount())
	}

	// Now drive into the cul-de-sac
	for y := 21; y <= 35; y++ {
		route[cc].Set(30, y)
	}
	enclosedAfter := ComputeEnclosedMasks(route, osmChunks, win, nil, false)
	ec := enclosedAfter[cc]
	if ec == nil || ec.PopCount() != 361-15 {
		got := 0
		if ec != nil {
			got = ec.PopCount()
		}
		t.Fatalf("expected %d enclosed cells after driving interior cul-de-sac, got %d", 361-15, got)
	}
}

func TestServiceAndRestrictedRoadsDoNotBlockEnclosure(t *testing.T) {
	cc := ChunkCoord{X: 2260, Y: 1308}
	route := makeSyntheticLoopRoute(cc, 20, 20, 40, 40)
	oc := &OSMChunkBits{}
	// highway=service / access=private road is present in AllRoads, NOT in Drivable
	for y := 22; y <= 38; y++ {
		oc.AllRoads.Set(30, y)
	}
	osmChunks := map[ChunkCoord]*OSMChunkBits{cc: oc}
	win := ChunkBox{MinX: cc.X, MaxX: cc.X, MinY: cc.Y, MaxY: cc.Y}

	enclosed := ComputeEnclosedMasks(route, osmChunks, win, nil, false)
	ec := enclosed[cc]
	if ec == nil || ec.PopCount() != 361 {
		t.Fatalf("expected service/private road not to block enclosure (want 361, got %v)", ec)
	}
}

func TestSparseSamplingAndTunnelBridgedByOSMRoadGraph(t *testing.T) {
	// Construct a curved ~800m OSM road loop (4 edges of ~200-300m each) near Gdansk
	baseLon, baseLat := 18.6400, 54.3500
	dLon, dLat := 0.0040, 0.0025 // ~260m x 278m

	pA := [2]float64{baseLon, baseLat}
	pB := [2]float64{baseLon + dLon, baseLat}
	pC := [2]float64{baseLon + dLon, baseLat + dLat}
	pD := [2]float64{baseLon, baseLat + dLat}

	osmData := &OSMRoadData{
		Chunks:     make(map[ChunkCoord]*OSMChunkBits),
		adj:        make(map[int64][]adjRef),
		nodeCoords: map[int64][2]float64{1: pA, 2: pB, 3: pC, 4: pD},
		buckets:    make(map[bucketKey][]int32),
	}
	addEdge := func(src, dst int64, c0, c1 [2]float64) {
		lenM := HaversineMeters(c0[1], c0[0], c1[1], c1[0])
		idx := int32(len(osmData.edges))
		osmData.edges = append(osmData.edges, roadEdge{
			sourceNode: src, targetNode: dst, lengthM: lenM, coords: [][2]float64{c0, c1},
		})
		osmData.adj[src] = append(osmData.adj[src], adjRef{edgeIdx: idx, toNode: dst, costM: lenM})
		osmData.adj[dst] = append(osmData.adj[dst], adjRef{edgeIdx: idx, toNode: src, reverse: true, costM: lenM})
		b0 := bucketForLonLat(c0[0], c0[1])
		b1 := bucketForLonLat(c1[0], c1[1])
		osmData.buckets[b0] = append(osmData.buckets[b0], idx)
		if b1 != b0 {
			osmData.buckets[b1] = append(osmData.buckets[b1], idx)
		}
	}
	addEdge(1, 2, pA, pB)
	addEdge(2, 3, pB, pC)
	addEdge(3, 4, pC, pD)
	addEdge(4, 1, pD, pA)

	// Sparse 10s sampling (~270m per step at ~95 km/h) with only 5 corner samples!
	samples := []epochSample{
		{tsUnix: 1000, hasTS: true, lon: pA[0], lat: pA[1]},
		{tsUnix: 1010, hasTS: true, lon: pB[0], lat: pB[1]},
		{tsUnix: 1020, hasTS: true, lon: pC[0], lat: pC[1]},
		{tsUnix: 1030, hasTS: true, lon: pD[0], lat: pD[1]},
		{tsUnix: 1040, hasTS: true, lon: pA[0], lat: pA[1]},
	}

	routeChunks := make(map[ChunkCoord]*ChunkBits)
	var touched ChunkBox
	hasTouched := false
	RasterizeTrajectoryIntoChunks(samples, osmData, routeChunks, &touched, &hasTouched)
	if !hasTouched {
		t.Fatal("expected touched chunks from sparse GPS loop")
	}

	win := ChunkBox{MinX: touched.MinX - 1, MaxX: touched.MaxX + 1, MinY: touched.MinY - 1, MaxY: touched.MaxY + 1}
	enclosed := ComputeEnclosedMasks(routeChunks, osmData.Chunks, win, nil, false)
	snap := assembleSnapshot(routeChunks, enclosed)
	if snap.EncloseCells == 0 {
		t.Fatalf("expected enclosed interior cells from sparse 10s GPS loop, got 0 (route=%d)", snap.RouteCells)
	}
	// Center of the loop must be discovered
	fxC, fyC := LonLatToGrid20(baseLon+dLon/2, baseLat+dLat/2)
	if !snap.IsCellDiscovered(int(math.Floor(fxC)), int(math.Floor(fyC))) {
		t.Fatal("expected center of sparse-sampled road loop to be discovered by enclosure")
	}
}

func TestDissolveMVTSolidClearSaddleAndHole(t *testing.T) {
	// 1. Solid fog tile -> single 4-vertex polygon
	solid := RenderTileMVT(&GridSnapshot{}, 14, 9040, 5232)
	if len(solid) == 0 || len(solid) > 80 {
		t.Fatalf("expected compact solid MVT tile (~40 bytes), got %d bytes", len(solid))
	}

	// 2. Saddle checkerboard (2x2 diagonal fog cells) -> 2 disjoint simple exterior rings
	n := 4
	padded := make([]bool, (n+2)*(n+2))
	padded[2*(n+2)+2] = true
	padded[3*(n+2)+3] = true
	polys := dissolvePaddedGrid(n, mvtExtent/n, padded)
	if len(polys) != 2 {
		t.Fatalf("expected 2 separate simple polygons at saddle vertex, got %d", len(polys))
	}

	// 3. Discovered island inside fog -> 1 exterior CW ring + 1 interior CCW hole ring
	allFogWithHole := make([]bool, (n+2)*(n+2))
	for i := range allFogWithHole {
		allFogWithHole[i] = true
	}
	allFogWithHole[2*(n+2)+2] = false
	allFogWithHole[2*(n+2)+3] = false
	holePolys := dissolvePaddedGrid(n, mvtExtent/n, allFogWithHole)
	if len(holePolys) != 1 || len(holePolys[0]) != 2 {
		t.Fatalf("expected 1 exterior ring + 1 hole ring, got %d polys", len(holePolys))
	}
}
