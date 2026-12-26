package foggrid

import (
	"container/heap"
	"math"
)

const (
	bucketShift    = 6 // spatial hash cell: 64 grid cells (~0.7 km in Poland)
	graphTileShift = 4 // graph tile: 16 x 16 buckets (~11 km in Poland)
)

type bucketKey struct {
	bx int32
	by int32
}

func bucketForLonLat(lon, lat float64) bucketKey {
	fx, fy := LonLatToGrid20(lon, lat)
	return bucketKey{
		bx: int32(int(fx) >> bucketShift),
		by: int32(int(fy) >> bucketShift),
	}
}

type graphTileKey struct {
	x int32
	y int32
}

func (b bucketKey) tile() graphTileKey {
	return graphTileKey{x: b.bx >> graphTileShift, y: b.by >> graphTileShift}
}

// bounds covers every node hashed into the tile, with a small margin for rounding.
func (k graphTileKey) bounds() lonLatBox {
	const cells = 1 << (bucketShift + graphTileShift)
	const eps = 1e-6
	return lonLatBox{
		minLon: gridColLon(float64(k.x)*cells) - eps,
		maxLon: gridColLon(float64(k.x+1)*cells) + eps,
		minLat: gridRowLat(float64(k.y+1)*cells) - eps,
		maxLat: gridRowLat(float64(k.y)*cells) + eps,
	}
}

func gridColLon(gx float64) float64 {
	return gx/float64(GridDim)*360.0 - 180.0
}

func gridRowLat(gy float64) float64 {
	return math.Atan(math.Sinh(math.Pi*(1.0-2.0*gy/float64(GridDim)))) * 180.0 / math.Pi
}

type graphLink struct {
	toNode  int64
	toCoord [2]float64
	costM   float64
	coords  [][2]float64 // geometry in the digitized direction
	reverse bool
}

type graphNode struct {
	id    int64
	coord [2]float64
}

// graphTile holds the nodes located inside one tile with all their road links,
// including links that lead to nodes of neighbouring tiles.
type graphTile struct {
	links   map[int64][]graphLink
	buckets map[bucketKey][]graphNode
	bytes   int64
}

func buildGraphTile(key graphTileKey, edges []roadEdge) *graphTile {
	t := &graphTile{
		links:   make(map[int64][]graphLink),
		buckets: make(map[bucketKey][]graphNode),
		bytes:   256,
	}
	addLink := func(from int64, fromCoord [2]float64, link graphLink) bool {
		bucket := bucketForLonLat(fromCoord[0], fromCoord[1])
		if bucket.tile() != key {
			return false
		}
		if _, known := t.links[from]; !known {
			t.buckets[bucket] = append(t.buckets[bucket], graphNode{id: from, coord: fromCoord})
			t.bytes += 128
		}
		t.links[from] = append(t.links[from], link)
		t.bytes += 80
		return true
	}
	for _, e := range edges {
		first, last := e.coords[0], e.coords[len(e.coords)-1]
		cost := math.Max(e.lengthM, 1.0)
		revCost := cost
		if e.oneway == 1 {
			revCost *= 1.35 // soft penalty allows bridging oneway digitization mismatches
		}
		fromSource := addLink(e.sourceNode, first, graphLink{toNode: e.targetNode, toCoord: last, costM: cost, coords: e.coords})
		fromTarget := addLink(e.targetNode, last, graphLink{toNode: e.sourceNode, toCoord: first, costM: revCost, coords: e.coords, reverse: true})
		if fromSource || fromTarget {
			t.bytes += int64(len(e.coords)) * 16
		}
	}
	return t
}

// roadMatcher finds road paths between GPS points, loading graph tiles on demand.
type roadMatcher struct {
	loadTile func(graphTileKey) (*graphTile, error)
}

func (m *roadMatcher) nearestNode(lon, lat, maxDistM float64) (graphNode, bool, error) {
	center := bucketForLonLat(lon, lat)
	bestDist := math.Inf(1)
	var best graphNode
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			bucket := bucketKey{bx: center.bx + dx, by: center.by + dy}
			tile, err := m.loadTile(bucket.tile())
			if err != nil {
				return graphNode{}, false, err
			}
			for _, n := range tile.buckets[bucket] {
				if dist := HaversineMeters(lat, lon, n.coord[1], n.coord[0]); dist < bestDist {
					bestDist, best = dist, n
				}
			}
		}
	}
	return best, bestDist <= maxDistM, nil
}

type astarItem struct {
	node graphNode
	g    float64
	f    float64
}

type astarPQ []astarItem

func (p astarPQ) Len() int           { return len(p) }
func (p astarPQ) Less(i, j int) bool { return p[i].f < p[j].f }
func (p astarPQ) Swap(i, j int)      { p[i], p[j] = p[j], p[i] }
func (p *astarPQ) Push(x any)        { *p = append(*p, x.(astarItem)) }
func (p *astarPQ) Pop() any          { old := *p; it := old[len(old)-1]; *p = old[:len(old)-1]; return it }

// matchGap finds a bounded shortest path along the road network between
// two GPS points (bridging sparse 10-30s GPS sampling and tunnels up to 2.5 km).
func (m *roadMatcher) matchGap(lon1, lat1, lon2, lat2 float64) ([][2]float64, bool, error) {
	directM := HaversineMeters(lat1, lon1, lat2, lon2)
	if directM < 1.0 || directM > 2500.0 {
		return nil, false, nil
	}

	snapRadius := 60.0
	if directM > 300.0 {
		snapRadius = 90.0
	}
	start, ok, err := m.nearestNode(lon1, lat1, snapRadius)
	if err != nil || !ok {
		return nil, false, err
	}
	end, ok, err := m.nearestNode(lon2, lat2, snapRadius)
	if err != nil || !ok {
		return nil, false, err
	}
	if start.id == end.id {
		return [][2]float64{{lon1, lat1}, start.coord, {lon2, lat2}}, true, nil
	}

	maxCost := math.Max(directM*1.85, directM+180.0)

	pq := &astarPQ{{node: start, g: 0, f: directM}}
	bestG := map[int64]float64{start.id: 0}
	type prevStep struct {
		fromNode int64
		link     *graphLink
	}
	parent := make(map[int64]prevStep, 128)

	const maxExpanded = 1200
	found := false
	for expanded := 0; pq.Len() > 0 && expanded < maxExpanded; {
		cur := heap.Pop(pq).(astarItem)
		if cur.node.id == end.id {
			found = true
			break
		}
		if cur.g > bestG[cur.node.id]+1e-6 {
			continue
		}
		expanded++
		tile, err := m.loadTile(bucketForLonLat(cur.node.coord[0], cur.node.coord[1]).tile())
		if err != nil {
			return nil, false, err
		}
		links := tile.links[cur.node.id]
		for i := range links {
			link := &links[i]
			ng := cur.g + link.costM
			if ng > maxCost {
				continue
			}
			if oldG, ok := bestG[link.toNode]; ok && ng >= oldG {
				continue
			}
			h := HaversineMeters(link.toCoord[1], link.toCoord[0], end.coord[1], end.coord[0])
			if ng+h > maxCost {
				continue
			}
			bestG[link.toNode] = ng
			parent[link.toNode] = prevStep{fromNode: cur.node.id, link: link}
			heap.Push(pq, astarItem{node: graphNode{id: link.toNode, coord: link.toCoord}, g: ng, f: ng + h})
		}
	}
	if !found {
		return nil, false, nil
	}

	var revSteps []*graphLink
	for cur := end.id; cur != start.id; {
		ps, ok := parent[cur]
		if !ok {
			return nil, false, nil
		}
		revSteps = append(revSteps, ps.link)
		cur = ps.fromNode
	}

	path := make([][2]float64, 0, len(revSteps)*4+2)
	path = append(path, [2]float64{lon1, lat1})
	for i := len(revSteps) - 1; i >= 0; i-- {
		coords := revSteps[i].coords
		if !revSteps[i].reverse {
			path = append(path, coords...)
			continue
		}
		for k := len(coords) - 1; k >= 0; k-- {
			path = append(path, coords[k])
		}
	}
	return append(path, [2]float64{lon2, lat2}), true, nil
}
