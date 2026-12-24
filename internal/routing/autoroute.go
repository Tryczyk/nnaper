package routing

import (
	"container/heap"
	"context"
	"math"
	"sort"
	"time"
)

const (
	newRoadsTolerance  = 0.15 // dopuszczalna odchyłka od zadanego czasu lub długości
	newRoadsTimeBudget = 8 * time.Second
)

// targetDeviation zwraca względną odchyłkę trasy od celu i mnożnik promienia, który ją zmniejsza.
func targetDeviation(req RoutePlanRequest, targetKM, distM, durS float64) (dev, ratio float64) {
	var ratios []float64
	if req.TargetMinutes > 0 && durS > 0 {
		ratios = append(ratios, req.TargetMinutes*60/durS)
	}
	if (req.TargetKM > 0 || req.TargetMinutes <= 0) && distM > 0 {
		ratios = append(ratios, targetKM*1000/distM)
	}
	if len(ratios) == 0 {
		return math.MaxFloat64, 1
	}
	for _, r := range ratios {
		dev += math.Abs(1-1/r) / float64(len(ratios))
		ratio += r / float64(len(ratios))
	}
	return dev, math.Max(0.2, math.Min(2.5, ratio))
}

// newRoadMeters liczy nowe drogi na trasie; odcinek przejechany dwa razy liczy się raz.
func (g *Graph) newRoadMeters(steps []prevStep) float64 {
	seen := make(map[int]bool, len(steps))
	total := 0.0
	for _, st := range steps {
		if !seen[st.edgeIdx] && !g.Edges[st.edgeIdx].InitiallyTraversed {
			total += g.Edges[st.edgeIdx].LengthM
		}
		seen[st.edgeIdx] = true
	}
	return total
}

// scoreAutoRouteCandidate ocenia dopasowanie trasy kandydata zgodnie z kryteriami użytkownika.
func scoreAutoRouteCandidate(req RoutePlanRequest, targetKM float64, distM float64, durationS float64) (score float64, isOptimal bool) {
	distKM := distM / 1000.0
	durMin := durationS / 60.0

	if req.TargetMinutes > 0 && req.TargetKM <= 0 {
		diffMin := math.Abs(durMin - req.TargetMinutes)
		score = diffMin
		isOptimal = diffMin <= math.Max(1.0, req.TargetMinutes*0.06)
		return
	}

	if req.TargetKM > 0 && req.TargetMinutes <= 0 {
		diffKM := math.Abs(distKM - req.TargetKM)
		score = diffKM + (durationS/3600.0)*0.04
		isOptimal = diffKM <= math.Max(0.5, req.TargetKM*0.06)
		return
	}

	if req.TargetKM > 0 && req.TargetMinutes > 0 {
		relDist := math.Abs(distKM-req.TargetKM) / req.TargetKM
		relTime := math.Abs(durMin-req.TargetMinutes) / req.TargetMinutes
		score = relDist + relTime
		isOptimal = relDist <= 0.08 && relTime <= 0.08
		return
	}

	diffKM := math.Abs(distKM - targetKM)
	score = diffKM
	isOptimal = diffKM <= targetKM*0.10
	return
}

func (g *Graph) relaxReturnZoneAroundStart(startCoord [2]float64, radiusM float64) {
	for eIdx := range g.Edges {
		if g.Edges[eIdx].UsedCount > 0 {
			c := g.Edges[eIdx].Coords[0]
			if haversineM(startCoord[1], startCoord[0], c[1], c[0]) <= radiusM {
				g.Edges[eIdx].UsedCount = 0
				g.Edges[eIdx].Traversed = g.Edges[eIdx].InitiallyTraversed
			}
		}
	}
}

// buildCircularLoopRoute buduje spójną pętlę („kółko”) o zadanej długości targetKM wokół
// wyznaczonego centrum geometrycznego.
func (g *Graph) buildCircularLoopRoute(req RoutePlanRequest, startNode int64, startCoord [2]float64, targetKM float64) (RoutePlanResponse, bool) {
	cosLat := math.Max(0.15, math.Cos(startCoord[1]*math.Pi/180.0))
	baseR := math.Max(400.0, (targetKM*1000.0)/13.8)

	type loopCandidate struct {
		anchorCoords [][2]float64
		score        float64
		bearingDeg   float64
		clockwise    bool
	}

	buildAnchorsForR := func(R float64) []loopCandidate {
		var cands []loopCandidate
		for bDeg := 0.0; bDeg < 360.0; bDeg += 30.0 {
			bRad := bDeg * math.Pi / 180.0
			centerLon := startCoord[0] + (R*math.Sin(bRad))/(111320.0*cosLat)
			centerLat := startCoord[1] + (R*math.Cos(bRad))/111320.0
			startAngle := bRad + math.Pi

			for _, clockwise := range []bool{true, false} {
				dirSign := 1.0
				if !clockwise {
					dirSign = -1.0
				}

				var legCoords [][2]float64
				legCoords = append(legCoords, startCoord)
				valid := true
				loopScore := 0.0

				for step := 1; step <= 5; step++ {
					stepAng := startAngle + dirSign*float64(step)*(2.0*math.Pi/6.0)
					targetLon := centerLon + (R*math.Sin(stepAng))/(111320.0*cosLat)
					targetLat := centerLat + (R*math.Cos(stepAng))/111320.0

					nodeID, okNode := g.FindNearestTransitNode(targetLon, targetLat)
					if !okNode {
						valid = false
						break
					}
					nodeCoord := g.NodeCoords[nodeID]
					dFromTarget := haversineM(targetLat, targetLon, nodeCoord[1], nodeCoord[0])
					if dFromTarget > math.Max(4000.0, R*0.75) {
						valid = false
						break
					}

					prev := legCoords[len(legCoords)-1]
					dFromPrev := haversineM(prev[1], prev[0], nodeCoord[1], nodeCoord[0])
					if dFromPrev < math.Max(120.0, R*0.18) {
						valid = false
						break
					}

					if step >= 2 && step <= 4 {
						dFromStart := haversineM(startCoord[1], startCoord[0], nodeCoord[1], nodeCoord[0])
						if dFromStart < math.Max(200.0, R*0.30) {
							valid = false
							break
						}
					}

					hitAvoid := false
					for _, ap := range req.AvoidPoints {
						rad := ap.RadiusM
						if rad <= 0 {
							rad = 300
						}
						if haversineM(ap.Lat, ap.Lon, nodeCoord[1], nodeCoord[0]) <= rad {
							hitAvoid = true
							break
						}
					}
					if hitAvoid {
						valid = false
						break
					}

					adjs := g.Adj[nodeID]
					if len(adjs) < 2 {
						valid = false
						break
					}
					for _, a := range adjs {
						e := g.Edges[a.edgeIdx]
						if (req.Preferences.AvoidHighways || req.Preferences.AversionHighways > 0) && isHighwayClass(e.Highway) {
							loopScore -= 5000.0
						}
						if req.Preferences.AvoidBelowSpeedKMH > 0 && (req.Preferences.AvoidBelowSpeed || req.Preferences.AversionBelowSpeed > 0) {
							spd := e.SpeedKMH
							if spd <= 0 {
								spd = 30.0
							}
							if spd < req.Preferences.AvoidBelowSpeedKMH {
								loopScore -= 2500.0 * math.Max(1.0, req.Preferences.AversionBelowSpeed)
							}
						}
						if req.Preferences.AvoidAboveSpeedKMH > 0 && (req.Preferences.AvoidAboveSpeed || req.Preferences.AversionAboveSpeed > 0) {
							spd := e.SpeedKMH
							if spd <= 0 {
								spd = 30.0
							}
							if spd > req.Preferences.AvoidAboveSpeedKMH {
								loopScore -= 2500.0 * math.Max(1.0, req.Preferences.AversionAboveSpeed)
							}
						}
						if !e.Traversed && e.UsedCount == 0 {
							loopScore += e.LengthM * 1.2
						} else {
							loopScore -= 2000.0 * math.Max(1.0, req.Preferences.AversionTraversed)
						}
						loopScore -= float64(e.SpeedBumps*25 + e.Crossings*10 + e.TrafficSignals*15)
					}
					loopScore -= dFromTarget * 1.5

					legCoords = append(legCoords, nodeCoord)
				}

				if !valid || len(legCoords) != 6 {
					continue
				}

				legCoords = append(legCoords, startCoord)
				cands = append(cands, loopCandidate{
					anchorCoords: legCoords,
					score:        loopScore,
					bearingDeg:   bDeg,
					clockwise:    clockwise,
				})
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].score > cands[j].score
		})
		return cands
	}

	routeAnchors := func(anchors [][2]float64) (RoutePlanResponse, float64, bool) {
		g.ResetUsedEdges()
		var allSteps []prevStep
		totalAvoided := 0

		for i := 0; i < len(anchors)-1; i++ {
			p1 := anchors[i]
			p2 := anchors[i+1]
			if i == len(anchors)-2 {
				g.relaxReturnZoneAroundStart(startCoord, 2500.0)
			}
			legSteps, _, avHits, okLeg := g.findShortestPathSteps(context.Background(), p1[0], p1[1], p2[0], p2[1], req.AvoidPoints, req.AvoidMode, req.Preferences, lastStep(allSteps)...)
			if !okLeg || len(legSteps) == 0 {
				return RoutePlanResponse{}, 0, false
			}
			_, _, _, _ = g.materializeSteps(legSteps, true)
			totalAvoided += avHits
			allSteps = append(allSteps, legSteps...)
		}

		if len(allSteps) == 0 {
			return RoutePlanResponse{}, 0, false
		}

		allSteps = g.pruneAntennaSteps(allSteps)
		fullCoords, distM, durS, obs := g.materializeSteps(allSteps, false)
		resp := RoutePlanResponse{
			Status:      "ok",
			DistanceM:   math.Round(distM*10) / 10,
			DurationS:   math.Round(durS*10) / 10,
			Coordinates: fullCoords,
			Waypoints:   [][2]float64{anchors[0], anchors[len(anchors)-1]},
			Legs: []RouteLegSummary{
				{
					DistanceM:   math.Round(distM*10) / 10,
					DurationS:   math.Round(durS*10) / 10,
					Coordinates: fullCoords,
				},
			},
			Steps:        g.buildGraphRouteSteps(allSteps, 0),
			Obstacles:    obs,
			AvoidedCount: totalAvoided,
			NewRoadsM:    math.Round(g.newRoadMeters(allSteps)),
		}
		return resp, distM, true
	}

	candidates := buildAnchorsForR(baseR)
	if len(candidates) == 0 {
		return RoutePlanResponse{}, false
	}

	if req.PreferNewRoads {
		var best RoutePlanResponse
		bestDev, found := math.MaxFloat64, false
		consider := func(cand loopCandidate) (ratio float64, onTarget bool) {
			resp, distM, ok := routeAnchors(cand.anchorCoords)
			if !ok {
				return 1, true // tego kierunku nie da się poprawić zmianą promienia
			}
			dev, ratio := targetDeviation(req, targetKM, distM, resp.DurationS)
			onTarget = dev <= newRoadsTolerance
			better := !found || dev < bestDev
			if found && onTarget && bestDev <= newRoadsTolerance {
				better = resp.NewRoadsM > best.NewRoadsM
			}
			if better {
				best, bestDev, found = resp, dev, true
			}
			return ratio, onTarget
		}
		deadline := time.Now().Add(newRoadsTimeBudget)
		for _, cand := range candidates[:min(12, len(candidates))] {
			if found && time.Now().After(deadline) {
				break
			}
			ratio, onTarget := consider(cand)
			if onTarget {
				continue
			}
			for _, cc := range buildAnchorsForR(baseR * ratio) {
				if cc.bearingDeg == cand.bearingDeg && cc.clockwise == cand.clockwise {
					consider(cc)
					break
				}
			}
		}
		g.ResetUsedEdges()
		return best, found
	}

	var bestResp RoutePlanResponse
	bestScore := math.MaxFloat64
	foundAny := false
	var bestCandidate *loopCandidate

	maxInitial := min(8, len(candidates))
	for i := 0; i < maxInitial; i++ {
		cand := candidates[i]
		resp, distM, ok := routeAnchors(cand.anchorCoords)
		if !ok {
			continue
		}
		score, isOpt := scoreAutoRouteCandidate(req, targetKM, distM, resp.DurationS)
		if !foundAny || score < bestScore {
			bestScore = score
			bestResp = resp
			foundAny = true
			candCopy := cand
			bestCandidate = &candCopy
		}
		if isOpt {
			g.ResetUsedEdges()
			return bestResp, true
		}
	}

	calibNeeded := false
	if foundAny && bestCandidate != nil && bestResp.DistanceM > 0 {
		if req.TargetMinutes > 0 && req.TargetKM <= 0 {
			calibNeeded = math.Abs((bestResp.DurationS/60.0)-req.TargetMinutes) > req.TargetMinutes*0.08
		} else if req.TargetKM > 0 && req.TargetMinutes <= 0 {
			calibNeeded = math.Abs((bestResp.DistanceM/1000.0)-req.TargetKM) > req.TargetKM*0.08
		} else if req.TargetKM > 0 && req.TargetMinutes > 0 {
			relDist := math.Abs((bestResp.DistanceM/1000.0)-req.TargetKM) / req.TargetKM
			relTime := math.Abs((bestResp.DurationS/60.0)-req.TargetMinutes) / req.TargetMinutes
			calibNeeded = (relDist + relTime) > 0.16
		} else {
			calibNeeded = bestScore > targetKM*0.12
		}
	}

	if calibNeeded {
		var calibRatio float64
		if req.TargetMinutes > 0 && req.TargetKM <= 0 && bestResp.DurationS > 0 {
			calibRatio = (req.TargetMinutes * 60.0) / bestResp.DurationS
		} else if req.TargetKM > 0 && req.TargetMinutes <= 0 && bestResp.DistanceM > 0 {
			calibRatio = (req.TargetKM * 1000.0) / bestResp.DistanceM
		} else if req.TargetKM > 0 && req.TargetMinutes > 0 && bestResp.DistanceM > 0 && bestResp.DurationS > 0 {
			rDist := (req.TargetKM * 1000.0) / bestResp.DistanceM
			rTime := (req.TargetMinutes * 60.0) / bestResp.DurationS
			calibRatio = (rDist + rTime) / 2.0
		} else {
			calibRatio = (targetKM * 1000.0) / bestResp.DistanceM
		}
		calibRatio = math.Max(0.2, math.Min(2.5, calibRatio))
		calibR := baseR * calibRatio
		calibCands := buildAnchorsForR(calibR)
		for _, cc := range calibCands {
			if cc.bearingDeg == bestCandidate.bearingDeg && cc.clockwise == bestCandidate.clockwise {
				if calibResp, calibDistM, okCalib := routeAnchors(cc.anchorCoords); okCalib {
					sc, _ := scoreAutoRouteCandidate(req, targetKM, calibDistM, calibResp.DurationS)
					if sc < bestScore {
						bestScore = sc
						bestResp = calibResp
					}
				}
				break
			}
		}
	}

	g.ResetUsedEdges()
	return bestResp, foundAny
}

// buildIntelligentAutoRoute buduje spójną trasę o zadanej długości targetKM bezpośrednio po grafie drogowym g.
func (g *Graph) buildIntelligentAutoRoute(req RoutePlanRequest, targetKM float64) (RoutePlanResponse, bool) {
	if len(req.Points) == 0 || len(g.Edges) == 0 {
		return RoutePlanResponse{}, false
	}

	startPt := req.Points[0]
	startNode, ok := g.FindNearestNode(startPt[0], startPt[1])
	if !ok {
		return RoutePlanResponse{}, false
	}
	startCoord := g.NodeCoords[startNode]

	if req.ReturnToStart || len(req.Points) == 1 {
		if loopResp, okLoop := g.buildCircularLoopRoute(req, startNode, startCoord, targetKM); okLoop {
			return loopResp, true
		}
	}

	skipHighwaysInBFS := req.Preferences.AvoidHighways || req.Preferences.AversionHighways > 0

	roadDist := map[int64]float64{startNode: 0}
	visited := make(map[int64]bool)
	pq := &priorityQueue{}
	heap.Init(pq)
	heap.Push(pq, &pqItem{node: startNode, prio: 0})

	maxExploreM := math.Max(4000.0, targetKM*1000.0*0.85)
	for pq.Len() > 0 {
		it := heap.Pop(pq).(*pqItem)
		u := it.node
		if visited[u] {
			continue
		}
		visited[u] = true
		dU := roadDist[u]
		if dU > maxExploreM {
			break
		}
		for _, adj := range g.Adj[u] {
			e := g.Edges[adj.edgeIdx]
			if skipHighwaysInBFS && isHighwayClass(e.Highway) {
				continue
			}
			_, excluded, hitAvoid := ComputeEdgeCost(e, req.AvoidPoints, req.AvoidMode, req.Preferences)
			if excluded || hitAvoid {
				continue
			}
			nd := dU + e.LengthM
			if old, exists := roadDist[adj.toNode]; !exists || nd < old {
				roadDist[adj.toNode] = nd
				heap.Push(pq, &pqItem{node: adj.toNode, prio: nd})
			}
		}
	}

	type candidateHub struct {
		nodeID       int64
		coord        [2]float64
		roadDistM    float64
		angleRad     float64
		newRoadBonus float64
	}
	cosLat := math.Max(0.15, math.Cos(startCoord[1]*math.Pi/180.0))
	var hubs []candidateHub

	for nid, rDist := range roadDist {
		if rDist < 250.0 {
			continue
		}
		adjs := g.Adj[nid]
		if len(adjs) < 2 {
			continue
		}
		isBad := false
		untraversedLen := 0.0
		obstaclePenalty := 0.0
		rankBonus := 0.0
		for _, a := range adjs {
			e := g.Edges[a.edgeIdx]
			if skipHighwaysInBFS && isHighwayClass(e.Highway) {
				isBad = true
				break
			}
			if !e.Traversed {
				untraversedLen += e.LengthM
				switch highwayRank(e.Highway) {
				case 5:
					if !skipHighwaysInBFS {
						rankBonus += 15000.0
					}
				case 4:
					rankBonus += 12000.0
				case 3:
					rankBonus += 6000.0
				case 2:
					rankBonus += 2500.0
				case 1:
					rankBonus += 600.0
				}
			}
			obstaclePenalty += float64(e.SpeedBumps*30 + e.Crossings*10 + e.TrafficSignals*20)
			if req.Preferences.AvoidBelowSpeedKMH > 0 && (req.Preferences.AvoidBelowSpeed || req.Preferences.AversionBelowSpeed > 0) {
				spd := e.SpeedKMH
				if spd <= 0 {
					spd = 30.0
				}
				if spd < req.Preferences.AvoidBelowSpeedKMH {
					obstaclePenalty += 400.0 * math.Max(1.0, req.Preferences.AversionBelowSpeed)
				}
			}
			if req.Preferences.AvoidAboveSpeedKMH > 0 && (req.Preferences.AvoidAboveSpeed || req.Preferences.AversionAboveSpeed > 0) {
				spd := e.SpeedKMH
				if spd <= 0 {
					spd = 30.0
				}
				if spd > req.Preferences.AvoidAboveSpeedKMH {
					obstaclePenalty += 400.0 * math.Max(1.0, req.Preferences.AversionAboveSpeed)
				}
			}
		}
		if isBad {
			continue
		}
		c := g.NodeCoords[nid]
		dx := (c[0] - startCoord[0]) * 111320.0 * cosLat
		dy := (c[1] - startCoord[1]) * 111320.0
		ang := math.Atan2(dx, dy)
		hubs = append(hubs, candidateHub{
			nodeID:       nid,
			coord:        c,
			roadDistM:    rDist,
			angleRad:     ang,
			newRoadBonus: untraversedLen*2.0 + rankBonus - obstaclePenalty,
		})
	}

	if len(hubs) < 4 {
		return RoutePlanResponse{}, false
	}

	isLoop := req.ReturnToStart || len(req.Points) == 1
	endCoord := startCoord
	if !isLoop && len(req.Points) >= 2 {
		if endNID, okEnd := g.FindNearestNode(req.Points[len(req.Points)-1][0], req.Points[len(req.Points)-1][1]); okEnd {
			endCoord = g.NodeCoords[endNID]
		}
	}

	bestBaseAngle := 0.0
	bestSectorScore := -1e18
	for aDeg := 0.0; aDeg < 360.0; aDeg += 30.0 {
		aRad := (aDeg - 180.0) * math.Pi / 180.0
		secScore := 0.0
		for _, h := range hubs {
			diff := math.Abs(math.Remainder(h.angleRad-aRad, 2.0*math.Pi))
			if diff <= math.Pi/2.2 && h.roadDistM <= targetKM*1000.0*0.48 {
				secScore += h.newRoadBonus + 80.0
			}
		}
		if secScore > bestSectorScore {
			bestSectorScore = secScore
			bestBaseAngle = aRad
		}
	}

	scales := []float64{0.82, 1.0, 1.24}
	var bestResp RoutePlanResponse
	bestScore := math.MaxFloat64
	foundAny := false

	for _, sc := range scales {
		var anchorPts [][2]float64
		anchorPts = append(anchorPts, startCoord)

		if isLoop {
			targetLegRoadDist := math.Max(400.0, (targetKM*1000.0/4.2)*sc)
			sectorOffsets := []float64{-0.75, -0.25, 0.30, 0.80}
			usedHubs := make(map[int64]bool)

			for _, off := range sectorOffsets {
				desiredAng := bestBaseAngle + off
				var bestH *candidateHub
				bestHScore := -1e18

				for i := range hubs {
					h := &hubs[i]
					if usedHubs[h.nodeID] {
						continue
					}
					angDiff := math.Abs(math.Remainder(h.angleRad-desiredAng, 2.0*math.Pi))
					if angDiff > 0.75 {
						continue
					}
					distRatio := math.Abs(h.roadDistM-targetLegRoadDist) / math.Max(targetLegRoadDist, 500.0)
					if distRatio > 0.65 {
						continue
					}
					minPrevDist := math.MaxFloat64
					for _, prev := range anchorPts {
						dPrev := haversineM(prev[1], prev[0], h.coord[1], h.coord[0])
						if dPrev < minPrevDist {
							minPrevDist = dPrev
						}
					}
					if minPrevDist < math.Max(200.0, targetLegRoadDist*0.28) {
						continue
					}
					score := -distRatio*1000.0 - angDiff*400.0 + h.newRoadBonus*1.5
					if score > bestHScore {
						bestHScore = score
						bestH = h
					}
				}
				if bestH != nil {
					usedHubs[bestH.nodeID] = true
					anchorPts = append(anchorPts, bestH.coord)
				}
			}
			anchorPts = append(anchorPts, startCoord)
		} else {
			directM := haversineM(startCoord[1], startCoord[0], endCoord[1], endCoord[0])
			targetRadiusM := math.Max(500.0, ((targetKM*1000.0-directM*0.5)*0.34)*sc)
			usedHubs := make(map[int64]bool)

			for step := 1; step <= 3; step++ {
				frac := float64(step) / 4.0
				midLon := startCoord[0] + (endCoord[0]-startCoord[0])*frac
				midLat := startCoord[1] + (endCoord[1]-startCoord[1])*frac
				var bestH *candidateHub
				bestHScore := -1e18

				for i := range hubs {
					h := &hubs[i]
					if usedHubs[h.nodeID] {
						continue
					}
					dMid := haversineM(midLat, midLon, h.coord[1], h.coord[0])
					distDiff := math.Abs(dMid - targetRadiusM)
					if distDiff > targetRadiusM*0.85 {
						continue
					}
					score := -distDiff + h.newRoadBonus*2.0
					if score > bestHScore {
						bestHScore = score
						bestH = h
					}
				}
				if bestH != nil {
					usedHubs[bestH.nodeID] = true
					anchorPts = append(anchorPts, bestH.coord)
				}
			}
			anchorPts = append(anchorPts, endCoord)
		}

		if len(anchorPts) < 3 {
			continue
		}

		g.ResetUsedEdges()
		var allSteps []prevStep
		totalAvoided := 0
		valid := true

		for i := 0; i < len(anchorPts)-1; i++ {
			p1 := anchorPts[i]
			p2 := anchorPts[i+1]
			if isLoop && i == len(anchorPts)-2 {
				g.relaxReturnZoneAroundStart(startCoord, 2500.0)
			}
			legSteps, _, avHits, okLeg := g.findShortestPathSteps(context.Background(), p1[0], p1[1], p2[0], p2[1], req.AvoidPoints, req.AvoidMode, req.Preferences, lastStep(allSteps)...)
			if !okLeg || len(legSteps) == 0 {
				valid = false
				break
			}
			_, _, _, _ = g.materializeSteps(legSteps, true)
			totalAvoided += avHits
			allSteps = append(allSteps, legSteps...)
		}

		if !valid || len(allSteps) == 0 {
			continue
		}

		allSteps = g.pruneAntennaSteps(allSteps)
		fullCoords, distM, durS, obs := g.materializeSteps(allSteps, false)
		candResp := RoutePlanResponse{
			Status:      "ok",
			DistanceM:   math.Round(distM*10) / 10,
			DurationS:   math.Round(durS*10) / 10,
			Coordinates: fullCoords,
			Waypoints:   [][2]float64{anchorPts[0], anchorPts[len(anchorPts)-1]},
			Legs: []RouteLegSummary{
				{
					DistanceM:   math.Round(distM*10) / 10,
					DurationS:   math.Round(durS*10) / 10,
					Coordinates: fullCoords,
				},
			},
			Steps:        g.buildGraphRouteSteps(allSteps, 0),
			Obstacles:    obs,
			AvoidedCount: totalAvoided,
		}

		score, _ := scoreAutoRouteCandidate(req, targetKM, distM, durS)
		if !foundAny || score < bestScore {
			bestScore = score
			bestResp = candResp
			foundAny = true
		}
	}

	g.ResetUsedEdges()
	return bestResp, foundAny
}

func (s *Service) generateAutoWaypointsFallback(req RoutePlanRequest) [][2]float64 {
	start := [2]float64{
		math.Round(req.Points[0][0]*1e6) / 1e6,
		math.Round(req.Points[0][1]*1e6) / 1e6,
	}
	targetKM := req.TargetKM
	if targetKM <= 0 && req.TargetMinutes > 0 {
		targetKM = req.TargetMinutes * 0.72
	}
	if targetKM <= 0.5 {
		targetKM = 10.0
	}
	cosLat := math.Max(0.15, math.Cos(start[1]*math.Pi/180.0))
	stepLat := (targetKM * 0.18) / 111.32
	stepLon := (targetKM * 0.18) / (111.32 * cosLat)
	return [][2]float64{
		start,
		{math.Round((start[0]-stepLon)*1e6) / 1e6, math.Round((start[1]+stepLat*0.5)*1e6) / 1e6},
		{math.Round((start[0]-stepLon*0.5)*1e6) / 1e6, math.Round((start[1]+stepLat)*1e6) / 1e6},
		start,
	}
}
