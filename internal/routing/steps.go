package routing

import (
	"fmt"
	"math"
	"strings"
)

type osrmRawStep struct {
	Distance float64 `json:"distance"`
	Duration float64 `json:"duration"`
	Name     string  `json:"name"`
	Maneuver struct {
		Type     string     `json:"type"`
		Modifier string     `json:"modifier"`
		Location [2]float64 `json:"location"`
		Exit     int        `json:"exit"`
	} `json:"maneuver"`
}

func bearingDeg(lon1, lat1, lon2, lat2 float64) float64 {
	phi1 := lat1 * math.Pi / 180.0
	phi2 := lat2 * math.Pi / 180.0
	dLam := (lon2 - lon1) * math.Pi / 180.0
	y := math.Sin(dLam) * math.Cos(phi2)
	x := math.Cos(phi1)*math.Sin(phi2) - math.Sin(phi1)*math.Cos(phi2)*math.Cos(dLam)
	if x == 0 && y == 0 {
		return 0
	}
	deg := math.Atan2(y, x) * 180.0 / math.Pi
	return math.Mod(deg+360.0, 360.0)
}

func turnAngleDeg(inBearing, outBearing float64) float64 {
	diff := math.Mod(outBearing-inBearing+540.0, 360.0) - 180.0
	if diff <= -180.0 {
		diff += 360.0
	}
	return diff
}

func classifyTurnManeuver(angle float64, isRoundabout bool) string {
	if isRoundabout {
		return "roundabout"
	}
	absA := math.Abs(angle)
	if absA < 25.0 {
		return "straight"
	}
	if absA >= 165.0 {
		return "uturn"
	}
	if angle > 0 {
		if angle < 55.0 {
			return "slight_right"
		}
		if angle < 135.0 {
			return "right"
		}
		return "sharp_right"
	}
	if angle > -55.0 {
		return "slight_left"
	}
	if angle > -135.0 {
		return "left"
	}
	return "sharp_left"
}

func formatPolishInstruction(maneuver, roadName string) string {
	road := strings.TrimSpace(roadName)
	withRoad := func(prefix string) string {
		if road == "" {
			return prefix
		}
		return prefix + " w " + road
	}
	switch maneuver {
	case "depart":
		return withRoad("Ruszaj")
	case "straight":
		if road == "" {
			return "Jedź prosto"
		}
		return "Jedź prosto: " + road
	case "slight_left":
		return withRoad("Trzymaj się lewej")
	case "left":
		return withRoad("Skręć w lewo")
	case "sharp_left":
		return withRoad("Skręć ostro w lewo")
	case "slight_right":
		return withRoad("Trzymaj się prawej")
	case "right":
		return withRoad("Skręć w prawo")
	case "sharp_right":
		return withRoad("Skręć ostro w prawo")
	case "uturn":
		return withRoad("Zawróć")
	case "roundabout":
		if road == "" {
			return "Wjedź na rondo"
		}
		return "Na rondzie zjedź w " + road
	case "arrive":
		return "Dojechałeś do celu"
	default:
		return withRoad("Jedź dalej")
	}
}

func orientedEdgeCoords(e GraphEdge, reverse bool) [][2]float64 {
	n := len(e.Coords)
	if n == 0 {
		return nil
	}
	out := make([][2]float64, n)
	if !reverse {
		copy(out, e.Coords)
		return out
	}
	for i := 0; i < n; i++ {
		out[i] = e.Coords[n-1-i]
	}
	return out
}

func edgeEntryBearing(pts [][2]float64) float64 {
	if len(pts) < 2 {
		return 0
	}
	p0 := pts[0]
	for i := 1; i < len(pts); i++ {
		if haversineM(p0[1], p0[0], pts[i][1], pts[i][0]) >= 15.0 || i == len(pts)-1 {
			return bearingDeg(p0[0], p0[1], pts[i][0], pts[i][1])
		}
	}
	return bearingDeg(pts[0][0], pts[0][1], pts[len(pts)-1][0], pts[len(pts)-1][1])
}

func edgeExitBearing(pts [][2]float64) float64 {
	if len(pts) < 2 {
		return 0
	}
	pLast := pts[len(pts)-1]
	for i := len(pts) - 2; i >= 0; i-- {
		if haversineM(pts[i][1], pts[i][0], pLast[1], pLast[0]) >= 15.0 || i == 0 {
			return bearingDeg(pts[i][0], pts[i][1], pLast[0], pLast[1])
		}
	}
	return bearingDeg(pts[0][0], pts[0][1], pLast[0], pLast[1])
}

func round1(v float64) float64 {
	return math.Round(v*10.0) / 10.0
}

func (g *Graph) buildGraphRouteSteps(rawSteps []prevStep, startCoordIndex int) []RouteStep {
	if len(rawSteps) == 0 {
		return nil
	}

	var result []RouteStep
	coordCursor := startCoordIndex
	prevExitBearing := 0.0
	prevWasRoundabout := false
	lastCoord := [2]float64{}

	for i, st := range rawSteps {
		if st.edgeIdx < 0 || st.edgeIdx >= len(g.Edges) {
			continue
		}
		e := g.Edges[st.edgeIdx]
		pts := orientedEdgeCoords(e, st.reverse)
		if len(pts) < 2 {
			continue
		}

		edgeStartIdx := coordCursor
		if i == 0 && startCoordIndex == 0 {
			coordCursor += len(pts) - 1
		} else {
			// When joining onto an existing coordinate sequence, pts[0] overlaps the previous last point.
			coordCursor += len(pts) - 1
		}
		lastCoord = pts[len(pts)-1]

		entryB := edgeEntryBearing(pts)
		exitB := edgeExitBearing(pts)
		roadName := strings.TrimSpace(e.Name)

		if len(result) == 0 {
			result = append(result, RouteStep{
				Maneuver:      "depart",
				RoadName:      roadName,
				Instruction:   formatPolishInstruction("depart", roadName),
				DistanceM:     e.LengthM,
				DurationS:     e.DurationS,
				SpeedLimitKMH: e.SpeedKMH,
				Location:      pts[0],
				CoordIndex:    edgeStartIdx,
			})
			prevExitBearing = exitB
			prevWasRoundabout = e.IsRoundabout
			continue
		}

		cur := &result[len(result)-1]

		// Roundabout aggregation: enter roundabout -> accumulate while inside -> attach exit road name upon exit.
		if e.IsRoundabout {
			if prevWasRoundabout {
				cur.DistanceM += e.LengthM
				cur.DurationS += e.DurationS
				if cur.SpeedLimitKMH == 0 && e.SpeedKMH > 0 {
					cur.SpeedLimitKMH = e.SpeedKMH
				}
			} else {
				result = append(result, RouteStep{
					Maneuver:      "roundabout",
					RoadName:      roadName,
					Instruction:   formatPolishInstruction("roundabout", roadName),
					DistanceM:     e.LengthM,
					DurationS:     e.DurationS,
					SpeedLimitKMH: e.SpeedKMH,
					Location:      pts[0],
					CoordIndex:    edgeStartIdx,
				})
			}
			prevExitBearing = exitB
			prevWasRoundabout = true
			continue
		}

		if prevWasRoundabout {
			if cur.Maneuver == "roundabout" && cur.RoadName == "" && roadName != "" {
				cur.RoadName = roadName
				cur.Instruction = formatPolishInstruction("roundabout", roadName)
			}
			// Continue directly onto the exit street if it has the same name, otherwise start a new step.
			if cur.Maneuver == "roundabout" && (roadName == "" || roadName == cur.RoadName) {
				cur.DistanceM += e.LengthM
				cur.DurationS += e.DurationS
				if e.SpeedKMH > 0 {
					cur.SpeedLimitKMH = e.SpeedKMH
				}
				prevExitBearing = exitB
				prevWasRoundabout = false
				continue
			}
		}

		angle := turnAngleDeg(prevExitBearing, entryB)
		sameRoad := roadName == cur.RoadName || roadName == "" || cur.RoadName == ""
		if math.Abs(angle) < 30.0 && sameRoad {
			cur.DistanceM += e.LengthM
			cur.DurationS += e.DurationS
			if cur.RoadName == "" && roadName != "" {
				cur.RoadName = roadName
				cur.Instruction = formatPolishInstruction(cur.Maneuver, roadName)
			}
			if cur.SpeedLimitKMH == 0 && e.SpeedKMH > 0 {
				cur.SpeedLimitKMH = e.SpeedKMH
			}
			prevExitBearing = exitB
			prevWasRoundabout = false
			continue
		}

		maneuver := classifyTurnManeuver(angle, false)
		result = append(result, RouteStep{
			Maneuver:      maneuver,
			RoadName:      roadName,
			Instruction:   formatPolishInstruction(maneuver, roadName),
			DistanceM:     e.LengthM,
			DurationS:     e.DurationS,
			SpeedLimitKMH: e.SpeedKMH,
			Location:      pts[0],
			CoordIndex:    edgeStartIdx,
		})
		prevExitBearing = exitB
		prevWasRoundabout = false
	}

	if len(result) == 0 {
		return nil
	}

	for i := range result {
		result[i].DistanceM = round1(result[i].DistanceM)
		result[i].DurationS = round1(result[i].DurationS)
	}

	result = append(result, RouteStep{
		Maneuver:    "arrive",
		Instruction: formatPolishInstruction("arrive", ""),
		DistanceM:   0,
		DurationS:   0,
		Location:    lastCoord,
		CoordIndex:  coordCursor,
	})
	return result
}

func mapOSRMManeuver(mType, modifier string, exit int) string {
	switch mType {
	case "depart":
		return "depart"
	case "arrive":
		return "arrive"
	case "roundabout", "rotary", "exit roundabout", "exit rotary":
		return "roundabout"
	default:
		switch modifier {
		case "uturn":
			return "uturn"
		case "sharp left":
			return "sharp_left"
		case "left":
			return "left"
		case "slight left":
			return "slight_left"
		case "sharp right":
			return "sharp_right"
		case "right":
			return "right"
		case "slight right":
			return "slight_right"
		default:
			if exit > 0 {
				return "roundabout"
			}
			return "straight"
		}
	}
}

func buildOSRMRouteSteps(rawSteps []osrmRawStep, fullCoords [][2]float64) []RouteStep {
	if len(rawSteps) == 0 {
		return nil
	}
	out := make([]RouteStep, 0, len(rawSteps))
	searchFrom := 0
	for _, st := range rawSteps {
		maneuver := mapOSRMManeuver(st.Maneuver.Type, st.Maneuver.Modifier, st.Maneuver.Exit)
		road := strings.TrimSpace(st.Name)
		instr := formatPolishInstruction(maneuver, road)
		if maneuver == "roundabout" && st.Maneuver.Exit > 0 {
			if road != "" {
				instr = fmt.Sprintf("Na rondzie %d. zjazd w %s", st.Maneuver.Exit, road)
			} else {
				instr = fmt.Sprintf("Na rondzie wybierz %d. zjazd", st.Maneuver.Exit)
			}
		}

		coordIdx := 0
		if len(fullCoords) > 0 {
			coordIdx = searchFrom
			bestD := math.MaxFloat64
			limit := min(len(fullCoords), searchFrom+1500)
			for j := searchFrom; j < limit; j++ {
				d := haversineM(st.Maneuver.Location[1], st.Maneuver.Location[0], fullCoords[j][1], fullCoords[j][0])
				if d < bestD {
					bestD = d
					coordIdx = j
				}
			}
			if bestD > 200.0 {
				for j := searchFrom; j < len(fullCoords); j++ {
					d := haversineM(st.Maneuver.Location[1], st.Maneuver.Location[0], fullCoords[j][1], fullCoords[j][0])
					if d < bestD {
						bestD = d
						coordIdx = j
					}
				}
			}
			searchFrom = coordIdx
		}

		out = append(out, RouteStep{
			Instruction: instr,
			Maneuver:    maneuver,
			RoadName:    road,
			DistanceM:   round1(st.Distance),
			DurationS:   round1(st.Duration),
			Location:    st.Maneuver.Location,
			CoordIndex:  coordIdx,
		})
	}
	return out
}
