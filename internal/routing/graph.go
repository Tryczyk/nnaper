package routing

import "math"

func spatialNodeGridKey(gx, gy int64) int64 {
	return (gx << 32) | (gy & 0xffffffff)
}

func nodeToGridCell(lon, lat float64) (int64, int64) {
	return int64(math.Floor(lon * 100.0)), int64(math.Floor(lat * 100.0))
}

const MaxSnapDistanceM = 1500.0

func NewGraph() *Graph {
	return newGraphSized(0)
}

// newGraphSized rezerwuje miejsce na edges krawędzi, żeby mapy nie rosły wielokrotnie przy budowie grafu.
func newGraphSized(edges int) *Graph {
	nodes := edges * 3 / 4 // w sieci drogowej węzłów jest nieco mniej niż krawędzi
	return &Graph{
		Edges:       make([]GraphEdge, 0, edges),
		NodeCoords:  make(map[int64][2]float64, nodes),
		Adj:         make(map[int64][]adjEdge, nodes),
		InDegree:    make(map[int64]int, nodes),
		spatialGrid: make(map[int64][]int64),
		nodeEdges:   make(map[int64][]int, nodes),
	}
}

func (g *Graph) addNodeToSpatialGrid(nid int64, coord [2]float64) {
	if g.spatialGrid == nil {
		g.spatialGrid = make(map[int64][]int64)
	}
	gx, gy := nodeToGridCell(coord[0], coord[1])
	key := spatialNodeGridKey(gx, gy)
	g.spatialGrid[key] = append(g.spatialGrid[key], nid)
}

func (g *Graph) AddEdge(e GraphEdge) {
	if len(e.Coords) < 2 {
		return
	}
	if !e.InitiallyTraversed && e.Traversed {
		e.InitiallyTraversed = true
	}
	idx := len(g.Edges)
	g.Edges = append(g.Edges, e)
	g.nodeEdges[e.SourceNode] = append(g.nodeEdges[e.SourceNode], idx)
	g.nodeEdges[e.TargetNode] = append(g.nodeEdges[e.TargetNode], idx)

	if _, exists := g.NodeCoords[e.SourceNode]; !exists {
		g.NodeCoords[e.SourceNode] = e.Coords[0]
		g.addNodeToSpatialGrid(e.SourceNode, e.Coords[0])
	}
	if _, exists := g.NodeCoords[e.TargetNode]; !exists {
		g.NodeCoords[e.TargetNode] = e.Coords[len(e.Coords)-1]
		g.addNodeToSpatialGrid(e.TargetNode, e.Coords[len(e.Coords)-1])
	}

	g.Adj[e.SourceNode] = append(g.Adj[e.SourceNode], adjEdge{
		toNode:  e.TargetNode,
		edgeIdx: idx,
		reverse: false,
	})
	if g.InDegree == nil {
		g.InDegree = make(map[int64]int)
	}
	g.InDegree[e.TargetNode]++
	if e.Oneway == 0 {
		g.Adj[e.TargetNode] = append(g.Adj[e.TargetNode], adjEdge{
			toNode:  e.SourceNode,
			edgeIdx: idx,
			reverse: true,
		})
		g.InDegree[e.SourceNode]++
	}
}

func (g *Graph) ResetUsedEdges() {
	for i := range g.Edges {
		g.Edges[i].UsedCount = 0
		g.Edges[i].Traversed = g.Edges[i].InitiallyTraversed
	}
}

func (g *Graph) FindNearestNode(lon, lat float64) (int64, bool) {
	return g.FindNearestNodeWithMinDegree(lon, lat, 1)
}

func (g *Graph) findNearestNodeFiltered(lon, lat, maxDistM float64, match func(int64) bool) (int64, bool) {
	if len(g.NodeCoords) == 0 {
		return 0, false
	}
	var bestID int64
	bestDist := math.MaxFloat64
	found := false

	if len(g.spatialGrid) > 0 {
		centerGx, centerGy := nodeToGridCell(lon, lat)
		ringWidthM := minCellRingWidthM(lat)
		maxRadius := int64(25)
		if maxDistM > 0 {
			rLim := int64(math.Ceil(maxDistM/ringWidthM)) + 1
			if rLim < maxRadius {
				maxRadius = rLim
			}
		}
		for r := int64(0); r <= maxRadius; r++ {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					if r > 0 && dx > -r && dx < r && dy > -r && dy < r {
						continue
					}
					for _, nid := range g.spatialGrid[spatialNodeGridKey(centerGx+dx, centerGy+dy)] {
						if !match(nid) {
							continue
						}
						c := g.NodeCoords[nid]
						d := haversineM(lat, lon, c[1], c[0])
						if maxDistM > 0 && d > maxDistM {
							continue
						}
						if d < bestDist {
							bestDist = d
							bestID = nid
							found = true
						}
					}
				}
			}
			if found && r > 0 && bestDist < float64(r)*ringWidthM {
				return bestID, true
			}
		}
		if found {
			return bestID, true
		}
		if maxDistM > 0 {
			return 0, false
		}
	}

	for nid, c := range g.NodeCoords {
		if !match(nid) {
			continue
		}
		d := haversineM(lat, lon, c[1], c[0])
		if maxDistM > 0 && d > maxDistM {
			continue
		}
		if d < bestDist {
			bestDist = d
			bestID = nid
			found = true
		}
	}
	return bestID, found
}

// FindNearestStartNode zwraca najbliższy węzeł z co najmniej jedną krawędzią wychodzącą w limicie MaxSnapDistanceM.
func (g *Graph) FindNearestStartNode(lon, lat float64) (int64, bool) {
	return g.findNearestNodeFiltered(lon, lat, MaxSnapDistanceM, func(nid int64) bool {
		return len(g.Adj[nid]) >= 1
	})
}

// FindNearestEndNode zwraca najbliższy węzeł z co najmniej jedną krawędzią wchodzącą w limicie MaxSnapDistanceM.
func (g *Graph) FindNearestEndNode(lon, lat float64) (int64, bool) {
	return g.findNearestNodeFiltered(lon, lat, MaxSnapDistanceM, func(nid int64) bool {
		return g.InDegree[nid] >= 1
	})
}

func minCellRingWidthM(lat float64) float64 {
	// Jedna komórka siatki to 0.01 deg x 0.01 deg (~1113m N-S, ~1113m * cos(lat) E-W).
	// Szerokość pierścienia jest ograniczona przez mniejszy z tych wymiarów (z zapasem bezpieczeństwa 0.95).
	cosLat := math.Max(0.10, math.Cos(lat*math.Pi/180.0))
	return 1113.2 * cosLat * 0.95
}

func (g *Graph) FindNearestNodeWithMinDegree(lon, lat float64, minDegree int) (int64, bool) {
	if len(g.NodeCoords) == 0 {
		return 0, false
	}
	if minDegree < 1 {
		minDegree = 1
	}

	var bestID int64
	bestDist := math.MaxFloat64
	found := false

	if len(g.spatialGrid) > 0 {
		centerGx, centerGy := nodeToGridCell(lon, lat)
		ringWidthM := minCellRingWidthM(lat)
		const maxRadius = int64(25)
		for r := int64(0); r <= maxRadius; r++ {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					if r > 0 && dx > -r && dx < r && dy > -r && dy < r {
						continue
					}
					cellKey := spatialNodeGridKey(centerGx+dx, centerGy+dy)
					nodes := g.spatialGrid[cellKey]
					for _, nid := range nodes {
						if len(g.Adj[nid]) < minDegree {
							continue
						}
						c := g.NodeCoords[nid]
						d := haversineM(lat, lon, c[1], c[0])
						if d < bestDist {
							bestDist = d
							bestID = nid
							found = true
						}
					}
				}
			}

			if found && r > 0 && bestDist < float64(r)*ringWidthM {
				return bestID, true
			}
		}

		if found {
			return bestID, true
		}
	}

	for nid, c := range g.NodeCoords {
		if len(g.Adj[nid]) < minDegree {
			continue
		}
		d := haversineM(lat, lon, c[1], c[0])
		if d < bestDist {
			bestDist = d
			bestID = nid
			found = true
		}
	}
	return bestID, found
}

func (g *Graph) FindNearestTransitNode(lon, lat float64) (int64, bool) {
	if len(g.NodeCoords) == 0 {
		return 0, false
	}

	var bestID int64
	bestDist := math.MaxFloat64
	found := false

	if len(g.spatialGrid) > 0 {
		centerGx, centerGy := nodeToGridCell(lon, lat)
		ringWidthM := minCellRingWidthM(lat)
		const maxRadius = int64(25)
		for r := int64(0); r <= maxRadius; r++ {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					if r > 0 && dx > -r && dx < r && dy > -r && dy < r {
						continue
					}
					cellKey := spatialNodeGridKey(centerGx+dx, centerGy+dy)
					nodes := g.spatialGrid[cellKey]
					for _, nid := range nodes {
						c := g.NodeCoords[nid]
						d := haversineM(lat, lon, c[1], c[0])
						if d < bestDist && g.isTransitNode(nid) {
							bestDist = d
							bestID = nid
							found = true
						}
					}
				}
			}

			if found && r > 0 && bestDist < float64(r)*ringWidthM {
				return bestID, true
			}
		}

		if found {
			return bestID, true
		}
	}

	for nid, c := range g.NodeCoords {
		if !g.isTransitNode(nid) {
			continue
		}
		d := haversineM(lat, lon, c[1], c[0])
		if d < bestDist {
			bestDist = d
			bestID = nid
			found = true
		}
	}
	if found {
		return bestID, true
	}
	return g.FindNearestNodeWithMinDegree(lon, lat, 2)
}

func (g *Graph) isDeadEnd(nodeID int64, incomingEdgeIdx int) bool {
	for _, adj := range g.Adj[nodeID] {
		if adj.edgeIdx != incomingEdgeIdx {
			return false
		}
	}
	return true
}

func (g *Graph) isTransitNode(nodeID int64) bool {
	adjs := g.Adj[nodeID]
	if len(adjs) < 2 {
		return false
	}
	hasTransitEdge := false
	distinctOutNodes := make(map[int64]bool)
	for _, a := range adjs {
		e := g.Edges[a.edgeIdx]
		if isTransitHighway(e.Highway) {
			hasTransitEdge = true
		}
		distinctOutNodes[a.toNode] = true
	}
	return hasTransitEdge && len(distinctOutNodes) >= 2
}

func isHighwayClass(hw string) bool {
	switch hw {
	case "motorway", "motorway_link", "trunk", "trunk_link":
		return true
	default:
		return false
	}
}

func isTransitHighway(hw string) bool {
	switch hw {
	case "motorway", "motorway_link", "trunk", "trunk_link",
		"primary", "primary_link", "secondary", "secondary_link",
		"tertiary", "tertiary_link":
		return true
	default:
		return false
	}
}

func highwayRank(hw string) int {
	switch hw {
	case "motorway", "motorway_link", "trunk", "trunk_link":
		return 5
	case "primary", "primary_link":
		return 4
	case "secondary", "secondary_link":
		return 3
	case "tertiary", "tertiary_link":
		return 2
	case "unclassified", "residential":
		return 1
	default:
		return 0
	}
}

func (g *Graph) pruneAntennaSteps(steps []prevStep) []prevStep {
	if len(steps) < 2 {
		return steps
	}
	for {
		pruned := false
		var out []prevStep
		for i := 0; i < len(steps); i++ {
			if i+1 < len(steps) && steps[i].edgeIdx == steps[i+1].edgeIdx && steps[i].reverse != steps[i+1].reverse &&
				(len(out) == 0 || i+2 >= len(steps) || g.turnAllowed(out[len(out)-1].edgeIdx, steps[i].fromNode, steps[i+2].edgeIdx)) {
				i++
				pruned = true
			} else {
				out = append(out, steps[i])
			}
		}
		steps = out
		if !pruned {
			break
		}
	}
	return steps
}

// minDistPolylineToPointM oblicza minimalną odległość w metrach od punktu (lat, lon) do łamanej coords ([lon, lat]).
func minDistPolylineToPointM(coords [][2]float64, lat, lon float64) float64 {
	if len(coords) == 0 {
		return math.MaxFloat64
	}
	cosLat := math.Max(0.15, math.Cos(lat*math.Pi/180.0))
	best := math.MaxFloat64
	for i := 0; i < len(coords); i++ {
		d := haversineM(lat, lon, coords[i][1], coords[i][0])
		if d < best {
			best = d
		}
		if i+1 < len(coords) {
			ax := (coords[i][0] - lon) * 111320.0 * cosLat
			ay := (coords[i][1] - lat) * 111320.0
			bx := (coords[i+1][0] - lon) * 111320.0 * cosLat
			by := (coords[i+1][1] - lat) * 111320.0
			dx := bx - ax
			dy := by - ay
			lenSq := dx*dx + dy*dy
			if lenSq > 1e-6 {
				t := -(ax*dx + ay*dy) / lenSq
				if t > 0 && t < 1 {
					px := ax + t*dx
					py := ay + t*dy
					segD := math.Hypot(px, py)
					if segD < best {
						best = segD
					}
				}
			}
		}
	}
	return best
}

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	la1 := lat1 * math.Pi / 180.0
	la2 := lat2 * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	return 2 * R * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
