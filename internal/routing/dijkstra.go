package routing

import (
	"context"
	"math"
	"time"
)

// ComputeEdgeCost wylicza ważony koszt przejazdu przez krawędź z uwzględnieniem punktów unikania,
// unikania autostrad, suwaków niechęci do przeszkód, progów prędkości oraz unikania przebytych dróg.
// Zwraca (cost, excluded, hitAvoidPoint).
func ComputeEdgeCost(e GraphEdge, avoidPoints []AvoidPoint, avoidMode string, prefs RoutePreferences) (float64, bool, bool) {
	isTraversed := e.Traversed || e.UsedCount > 0

	cost := math.Max(e.DurationS, 0.5)
	if prefs.AutoExploratory {
		cost = math.Max(e.LengthM/12.5, 0.5)
		if !(prefs.AvoidHighways && isHighwayClass(e.Highway)) {
			switch highwayRank(e.Highway) {
			case 5:
				cost *= 0.90
			case 4:
				cost *= 1.00
			case 3:
				cost *= 1.06
			case 2:
				cost *= 1.15
			case 1:
				if e.Highway == "residential" && !(prefs.preferNew && !isTraversed) {
					cost *= 2.80
				} else {
					cost *= 1.30
				}
			default:
				cost = cost*30.0 + 5000.0
			}

			if !isTraversed {
				cost *= 0.50
			} else if prefs.preferNew {
				cost *= 3
			}
		}
	}
	hitAvoid := false

	// 0. Unikanie autostrad i dróg ekspresowych (stosowane dokładnie raz)
	if (prefs.AvoidHighways || prefs.AversionHighways > 0) && isHighwayClass(e.Highway) {
		if prefs.AversionHighways > 0 {
			cost += (cost*500.0 + 350000.0) * prefs.AversionHighways
		} else {
			cost = cost*5000.0 + 2500000.0
		}
	}

	// 0b. Unikanie dróg z dopuszczalną prędkością poniżej zadanego progu (< X km/h)
	if prefs.AvoidBelowSpeedKMH > 0 && (prefs.AvoidBelowSpeed || prefs.AversionBelowSpeed > 0) {
		speed := e.SpeedKMH
		if speed <= 0 {
			speed = 30.0
		}
		if speed < prefs.AvoidBelowSpeedKMH {
			ratio := (prefs.AvoidBelowSpeedKMH - speed) / prefs.AvoidBelowSpeedKMH
			if ratio < 0 {
				ratio = 0
			}
			penaltyFactor := 1.0 + ratio*2.0
			if prefs.AversionBelowSpeed >= 10.5 {
				cost += 2500000.0 * penaltyFactor
			} else if prefs.AversionBelowSpeed > 0 {
				cost += (cost*150.0 + 35000.0) * prefs.AversionBelowSpeed * penaltyFactor
			} else {
				cost += (cost*1000.0 + 250000.0) * penaltyFactor
			}
		}
	}

	// 0c. Unikanie dróg z dopuszczalną prędkością powyżej zadanego progu (> X km/h)
	if prefs.AvoidAboveSpeedKMH > 0 && (prefs.AvoidAboveSpeed || prefs.AversionAboveSpeed > 0) {
		speed := e.SpeedKMH
		if speed <= 0 {
			speed = 30.0
		}
		if speed > prefs.AvoidAboveSpeedKMH {
			ratio := (speed - prefs.AvoidAboveSpeedKMH) / prefs.AvoidAboveSpeedKMH
			if ratio < 0 {
				ratio = 0
			}
			penaltyFactor := 1.0 + ratio*2.0
			if prefs.AversionAboveSpeed >= 10.5 {
				cost += 2500000.0 * penaltyFactor
			} else if prefs.AversionAboveSpeed > 0 {
				cost += (cost*150.0 + 35000.0) * prefs.AversionAboveSpeed * penaltyFactor
			} else {
				cost += (cost*1000.0 + 250000.0) * penaltyFactor
			}
		}
	}

	// 1. Sprawdzenie punktów unikania
	if len(avoidPoints) > 0 && len(e.Coords) >= 2 {
		for _, ap := range avoidPoints {
			rad := ap.RadiusM
			if rad <= 0 {
				rad = 250.0
			}
			minD := minDistPolylineToPointM(e.Coords, ap.Lat, ap.Lon)
			if minD <= rad {
				hitAvoid = true
				if avoidMode == "exclude" {
					return math.Inf(1), true, true
				}
				cost = cost*10000.0 + 5000000.0
			}
		}
	}

	// 2. Kary za przeszkody drogowe
	if prefs.AversionSpeedBumps > 0 && e.SpeedBumps > 0 {
		if prefs.AversionSpeedBumps >= 10.5 {
			cost += float64(e.SpeedBumps) * 2500000.0
		} else {
			cost += float64(e.SpeedBumps) * prefs.AversionSpeedBumps * 1000.0
		}
	}
	if prefs.AversionCrossings > 0 && e.Crossings > 0 {
		if prefs.AversionCrossings >= 10.5 {
			cost += float64(e.Crossings) * 2500000.0
		} else {
			cost += float64(e.Crossings) * prefs.AversionCrossings * 1000.0
		}
	}
	if prefs.AversionTrafficSignals > 0 && e.TrafficSignals > 0 {
		if prefs.AversionTrafficSignals >= 10.5 {
			cost += float64(e.TrafficSignals) * 2500000.0
		} else {
			cost += float64(e.TrafficSignals) * prefs.AversionTrafficSignals * 1000.0
		}
	}
	if prefs.AversionRoundabouts > 0 && e.IsRoundabout {
		if prefs.AversionRoundabouts >= 10.5 {
			cost += 2500000.0
		} else {
			cost += prefs.AversionRoundabouts * 1000.0
		}
	}
	if prefs.AversionIntersections > 0 && e.IsIntersection {
		if prefs.AversionIntersections >= 10.5 {
			cost += 2500000.0
		} else {
			cost += prefs.AversionIntersections * 1000.0
		}
	}

	// 3. Unikanie przebytych już dróg (waga w liście przeszkód)
	if (prefs.AvoidTraversed || prefs.AversionTraversed > 0) && isTraversed {
		if prefs.AversionTraversed > 0 {
			cost += (cost*2.5 + 35.0) * prefs.AversionTraversed
		} else {
			cost = cost*16.0 + 200.0
		}
	}

	// 4. Unikanie jechania 2 razy tą samą drogą w ramach wyznaczanej trasy
	if e.UsedCount > 0 {
		cost += (cost*15.0 + 800.0) * float64(e.UsedCount)
	}

	return cost, false, hitAvoid
}

type pqItem struct {
	state int   // -1 = startNode, >=0 = (edgeIdx*2 + reverseBit)
	node  int64 // bieżący węzeł
	prio  float64
}

// priorityQueue to kopiec binarny trzymający wartości, a nie wskaźniki: bez alokacji na każdy element
// i bez wywołań przez interfejs, jak w container/heap.
type priorityQueue []pqItem

func (pq *priorityQueue) push(x pqItem) {
	h := append(*pq, x)
	i := len(h) - 1
	for i > 0 {
		parent := (i - 1) / 2
		if h[parent].prio <= x.prio {
			break
		}
		h[i] = h[parent]
		i = parent
	}
	h[i] = x
	*pq = h
}

func (pq *priorityQueue) pop() pqItem {
	h := *pq
	top := h[0]
	n := len(h) - 1
	x := h[n]
	h = h[:n]
	*pq = h
	if n == 0 {
		return top
	}
	i := 0
	for {
		child := 2*i + 1
		if child >= n {
			break
		}
		if child+1 < n && h[child+1].prio < h[child].prio {
			child++
		}
		if h[child].prio >= x.prio {
			break
		}
		h[i] = h[child]
		i = child
	}
	h[i] = x
	return top
}

// FindShortestPath uruchamia algorytm Dijkstry / A* na grafie g z uwzględnieniem punktów unikania i preferencji użytkownika.
func (g *Graph) FindShortestPath(
	startLon, startLat, endLon, endLat float64,
	avoidPoints []AvoidPoint,
	avoidMode string,
	prefs RoutePreferences,
) (coords [][2]float64, distM, durS float64, obs RouteObstacleSummary, avoidedHits int, ok bool) {
	return g.FindShortestPathContext(context.Background(), startLon, startLat, endLon, endLat, avoidPoints, avoidMode, prefs)
}

// FindShortestPathContext uruchamia A* z obsługą anulowania kontekstu i limitu czasu.
func (g *Graph) FindShortestPathContext(
	ctx context.Context,
	startLon, startLat, endLon, endLat float64,
	avoidPoints []AvoidPoint,
	avoidMode string,
	prefs RoutePreferences,
) (coords [][2]float64, distM, durS float64, obs RouteObstacleSummary, avoidedHits int, ok bool) {
	coords, distM, durS, obs, avoidedHits, _, ok = g.findShortestPathDetailed(ctx, startLon, startLat, endLon, endLat, avoidPoints, avoidMode, prefs)
	return
}

func (g *Graph) findShortestPathDetailed(
	ctx context.Context,
	startLon, startLat, endLon, endLat float64,
	avoidPoints []AvoidPoint,
	avoidMode string,
	prefs RoutePreferences,
	arrivedBy ...prevStep,
) (coords [][2]float64, distM, durS float64, obs RouteObstacleSummary, avoidedHits int, rawSteps []prevStep, ok bool) {
	steps, _, avoidedHits, ok := g.findShortestPathSteps(ctx, startLon, startLat, endLon, endLat, avoidPoints, avoidMode, prefs, arrivedBy...)
	if !ok {
		return nil, 0, 0, obs, avoidedHits, nil, false
	}
	if len(steps) == 0 {
		startNode, _ := g.FindNearestStartNode(startLon, startLat)
		c := g.NodeCoords[startNode]
		return [][2]float64{c, {endLon, endLat}}, 0, 0, obs, 0, nil, true
	}
	coords, distM, durS, obs = g.materializeSteps(steps, true)
	return coords, distM, durS, obs, avoidedHits, steps, len(coords) >= 2
}

// lastStep is the step by which the previous leg reached its waypoint, if any.
func lastStep(steps []prevStep) []prevStep {
	return steps[max(0, len(steps)-1):]
}

// arrivedBy (optional) is the last step of the previous leg, so that turn restrictions also hold at waypoints.
func (g *Graph) findShortestPathSteps(
	ctx context.Context,
	startLon, startLat, endLon, endLat float64,
	avoidPoints []AvoidPoint,
	avoidMode string,
	prefs RoutePreferences,
	arrivedBy ...prevStep,
) (steps []prevStep, pathNodes []int64, avoidedHits int, ok bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, nil, 0, false
	}
	legCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	startNode, ok1 := g.FindNearestStartNode(startLon, startLat)
	endNode, ok2 := g.FindNearestEndNode(endLon, endLat)
	if !ok1 || !ok2 {
		return nil, nil, 0, false
	}
	if startNode == endNode {
		return nil, []int64{startNode}, 0, true
	}

	// Prekomputacja kosztów krawędzi raz na odcinek (eliminuje wielokrotne minDistPolylineToPointM dla stref unikania).
	type precomputedEdge struct {
		cost     float64
		excluded bool
		hitAvoid bool
	}
	precomp := make([]precomputedEdge, len(g.Edges))
	for i := range g.Edges {
		c, ex, hit := ComputeEdgeCost(g.Edges[i], avoidPoints, avoidMode, prefs)
		precomp[i] = precomputedEdge{cost: c, excluded: ex, hitAvoid: hit}
	}

	// Dopuszczalna heurystyka A* również przy wagach niestandardowych (dolne ograniczenie kosztu/m).
	heuristicFactor := 1.0 / 45.0
	if prefs.AutoExploratory {
		heuristicFactor = 0.45 / 45.0
	}

	const startState = -1
	endCoord := g.NodeCoords[endNode]

	// Stan = skierowana krawędź (edgeIdx*2 + revBit), co poprawnie obsługuje zakaz zawracania i kary za zjazd.
	// Stany są gęste, więc tablice zamiast map; stan startowy (-1) ma indeks 0, stąd wszędzie +1.
	stateCount := 2*len(g.Edges) + 1
	distScore := make([]float64, stateCount)
	for i := range distScore {
		distScore[i] = math.Inf(1)
	}
	distScore[startState+1] = 0
	prevState := make([]int, stateCount)
	stepInfo := make([]prevStep, stateCount)
	visited := make([]bool, stateCount)

	var pq priorityQueue
	pq.push(pqItem{state: startState, node: startNode, prio: 0})

	endState := -2
	pops := 0
	for len(pq) > 0 {
		pops++
		if pops&255 == 0 && legCtx.Err() != nil {
			return nil, nil, avoidedHits, false
		}
		curr := pq.pop()
		if curr.node == endNode {
			endState = curr.state
			break
		}
		if visited[curr.state+1] {
			continue
		}
		visited[curr.state+1] = true
		gU := distScore[curr.state+1]

		hasPrev := curr.state >= 0
		prevEdgeIdx := -1
		if hasPrev {
			prevEdgeIdx = curr.state >> 1
		}

		for _, adj := range g.Adj[curr.node] {
			if hasPrev && adj.edgeIdx == prevEdgeIdx {
				continue
			}

			fromEdge := prevEdgeIdx
			if !hasPrev && len(arrivedBy) > 0 {
				fromEdge = arrivedBy[0].edgeIdx
			}
			if fromEdge >= 0 && !g.turnAllowed(fromEdge, curr.node, adj.edgeIdx) {
				continue
			}

			if adj.toNode != endNode && g.isDeadEnd(adj.toNode, adj.edgeIdx) {
				continue
			}

			pc := precomp[adj.edgeIdx]
			if pc.hitAvoid {
				avoidedHits++
			}
			if pc.excluded {
				continue
			}
			edgeCost := pc.cost

			if prefs.AutoExploratory && hasPrev {
				prevE := g.Edges[prevEdgeIdx]
				e := g.Edges[adj.edgeIdx]
				if isTransitHighway(prevE.Highway) && e.Highway == "residential" && adj.toNode != endNode {
					edgeCost += 600.0
				}
			}

			nextState := adj.edgeIdx << 1
			if adj.reverse {
				nextState |= 1
			}
			if visited[nextState+1] {
				continue
			}

			tentativeG := gU + edgeCost
			if tentativeG < distScore[nextState+1] {
				distScore[nextState+1] = tentativeG
				prevState[nextState+1] = curr.state
				stepInfo[nextState+1] = prevStep{
					fromNode: curr.node,
					edgeIdx:  adj.edgeIdx,
					reverse:  adj.reverse,
				}
				toCoord := g.NodeCoords[adj.toNode]
				h := haversineM(toCoord[1], toCoord[0], endCoord[1], endCoord[0]) * heuristicFactor
				pq.push(pqItem{
					state: nextState,
					node:  adj.toNode,
					prio:  tentativeG + h,
				})
			}
		}
	}

	if endState < 0 {
		return nil, nil, avoidedHits, false
	}

	var revSteps []prevStep
	var revNodes []int64
	revNodes = append(revNodes, endNode)
	curSt := endState
	for curSt != startState {
		st := stepInfo[curSt+1]
		revSteps = append(revSteps, st)
		revNodes = append(revNodes, st.fromNode)
		curSt = prevState[curSt+1]
	}

	steps = make([]prevStep, len(revSteps))
	for i := range revSteps {
		steps[i] = revSteps[len(revSteps)-1-i]
	}
	pathNodes = make([]int64, len(revNodes))
	for i := range revNodes {
		pathNodes[i] = revNodes[len(revNodes)-1-i]
	}
	return steps, pathNodes, avoidedHits, true
}

func (g *Graph) materializeSteps(steps []prevStep, markUsed bool) (coords [][2]float64, distM, durS float64, obs RouteObstacleSummary) {
	var totalLenM, newLenM float64
	for _, st := range steps {
		if markUsed {
			g.Edges[st.edgeIdx].UsedCount++
			g.Edges[st.edgeIdx].Traversed = true
			e := g.Edges[st.edgeIdx]
			for _, adj := range g.Adj[e.SourceNode] {
				if adj.toNode == e.TargetNode && adj.edgeIdx != st.edgeIdx {
					g.Edges[adj.edgeIdx].UsedCount++
					g.Edges[adj.edgeIdx].Traversed = true
				}
			}
			for _, adj := range g.Adj[e.TargetNode] {
				if adj.toNode == e.SourceNode && adj.edgeIdx != st.edgeIdx {
					g.Edges[adj.edgeIdx].UsedCount++
					g.Edges[adj.edgeIdx].Traversed = true
				}
			}
		}

		e := g.Edges[st.edgeIdx]
		distM += e.LengthM
		durS += e.DurationS
		totalLenM += e.LengthM
		if e.InitiallyTraversed {
			obs.TraversedEdges++
		} else {
			newLenM += e.LengthM
		}
		obs.SpeedBumps += e.SpeedBumps
		obs.Crossings += e.Crossings
		obs.TrafficSignals += e.TrafficSignals
		if e.IsRoundabout {
			obs.Roundabouts++
		}
		if e.IsIntersection {
			obs.Intersections++
		}

		if !st.reverse {
			for k, pt := range e.Coords {
				if len(coords) > 0 && k == 0 {
					continue
				}
				coords = append(coords, pt)
			}
		} else {
			for k := len(e.Coords) - 1; k >= 0; k-- {
				if len(coords) > 0 && k == len(e.Coords)-1 {
					continue
				}
				coords = append(coords, e.Coords[k])
			}
		}
	}

	if totalLenM > 0 {
		obs.NewRoadsPercent = math.Round((newLenM/totalLenM)*1000) / 10.0
	} else {
		obs.NewRoadsPercent = 100.0
	}
	return coords, distM, durS, obs
}

func (g *Graph) routeAllLegs(points [][2]float64, avoidPoints []AvoidPoint, avoidMode string, prefs RoutePreferences) (RoutePlanResponse, bool) {
	return g.routeAllLegsContext(context.Background(), points, avoidPoints, avoidMode, prefs)
}

func (g *Graph) routeAllLegsContext(ctx context.Context, points [][2]float64, avoidPoints []AvoidPoint, avoidMode string, prefs RoutePreferences) (RoutePlanResponse, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	g.ResetUsedEdges()
	var allCoords [][2]float64
	var legs []RouteLegSummary
	var allRawSteps []prevStep
	var totalDist, totalDur float64
	var totalObs RouteObstacleSummary
	var totalAvoided int
	var totalLen, newLen float64
	relaxedAvoid := false

	for i := 0; i < len(points)-1; i++ {
		p1 := points[i]
		p2 := points[i+1]
		legCoords, legDist, legDur, legObs, avoidedHits, legRawSteps, ok := g.findShortestPathDetailed(
			reqCtx, p1[0], p1[1], p2[0], p2[1],
			avoidPoints, avoidMode, prefs, lastStep(allRawSteps)...,
		)
		if !ok && avoidMode == "exclude" && reqCtx.Err() == nil {
			legCoords, legDist, legDur, legObs, avoidedHits, legRawSteps, ok = g.findShortestPathDetailed(
				reqCtx, p1[0], p1[1], p2[0], p2[1],
				avoidPoints, "high_cost", prefs, lastStep(allRawSteps)...,
			)
			if ok {
				relaxedAvoid = true
			}
		}
		if !ok || len(legCoords) < 2 {
			return RoutePlanResponse{}, false
		}

		allRawSteps = append(allRawSteps, legRawSteps...)
		for k, c := range legCoords {
			if len(allCoords) > 0 && k == 0 {
				continue
			}
			allCoords = append(allCoords, c)
		}
		legs = append(legs, RouteLegSummary{
			DistanceM:   math.Round(legDist*10) / 10,
			DurationS:   math.Round(legDur*10) / 10,
			Coordinates: legCoords,
		})
		totalDist += legDist
		totalDur += legDur
		totalAvoided += avoidedHits
		totalObs.SpeedBumps += legObs.SpeedBumps
		totalObs.Crossings += legObs.Crossings
		totalObs.TrafficSignals += legObs.TrafficSignals
		totalObs.Roundabouts += legObs.Roundabouts
		totalObs.Intersections += legObs.Intersections
		totalObs.TraversedEdges += legObs.TraversedEdges
		totalLen += legDist
		newLen += legDist * (legObs.NewRoadsPercent / 100.0)
	}

	if len(allCoords) < 2 {
		return RoutePlanResponse{}, false
	}
	if totalLen > 0 {
		totalObs.NewRoadsPercent = math.Round((newLen/totalLen)*1000) / 10.0
	} else {
		totalObs.NewRoadsPercent = 100.0
	}

	routeSteps := g.buildGraphRouteSteps(allRawSteps, 0)
	if len(routeSteps) == 0 && len(allCoords) >= 2 {
		routeSteps = []RouteStep{
			{Maneuver: "depart", Instruction: formatPolishInstruction("depart", ""), DistanceM: math.Round(totalDist*10) / 10, DurationS: math.Round(totalDur*10) / 10, Location: allCoords[0], CoordIndex: 0},
			{Maneuver: "arrive", Instruction: formatPolishInstruction("arrive", ""), DistanceM: 0, DurationS: 0, Location: allCoords[len(allCoords)-1], CoordIndex: len(allCoords) - 1},
		}
	}

	var warnings []string
	if relaxedAvoid {
		warnings = append(warnings, "Brak trasy całkowicie omijającej strefy unikania — zastosowano przejazd awaryjny przez strefę.")
	}

	return RoutePlanResponse{
		Status:           "ok",
		Warnings:         warnings,
		RelaxedAvoidMode: relaxedAvoid,
		DistanceM:        math.Round(totalDist*10) / 10,
		DurationS:        math.Round(totalDur*10) / 10,
		Coordinates:      allCoords,
		Waypoints:        points,
		Legs:             legs,
		Steps:            routeSteps,
		Obstacles:        totalObs,
		AvoidedCount:     totalAvoided,
		NewRoadsM:        math.Round(newLen*10) / 10,
	}, true
}
