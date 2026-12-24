package routing

import "testing"

// Siatka ulic co ok. 500 m; na zachód od startu wszystko już przejechane.
func newRoadsGrid() *Graph {
	g := NewGraph()
	const n = 41
	const dLon, dLat = 0.0077, 0.0045
	node := func(x, y int) int64 { return int64(y*n + x + 1) }
	at := func(x, y int) [2]float64 { return [2]float64{18.5 + float64(x-n/2)*dLon, 54.3 + float64(y-n/2)*dLat} }
	add := func(x1, y1, x2, y2 int) {
		g.AddEdge(GraphEdge{
			EdgeID: int64(len(g.Edges) + 1), SourceNode: node(x1, y1), TargetNode: node(x2, y2), Highway: "residential",
			LengthM: 500, SpeedKMH: 45, DurationS: 40, Coords: [][2]float64{at(x1, y1), at(x2, y2)}, Traversed: x1 < n/2,
		})
	}
	for y := range n {
		for x := range n {
			if x+1 < n {
				add(x, y, x+1, y)
			}
			if y+1 < n {
				add(x, y, x, y+1)
			}
		}
	}
	return g
}

func TestPreferNewRoadsPicksTheUndrivenSide(t *testing.T) {
	req := RoutePlanRequest{Points: [][2]float64{{18.5, 54.3}}, TargetMinutes: 30, ReturnToStart: true, PreferNewRoads: true}
	req.Preferences.AutoExploratory, req.Preferences.preferNew = true, true
	resp, ok := newRoadsGrid().buildIntelligentAutoRoute(req, 30*0.72)
	if !ok {
		t.Fatal("no loop")
	}
	if min := resp.DurationS / 60; min < 30*(1-newRoadsTolerance) || min > 30*(1+newRoadsTolerance) {
		t.Errorf("loop takes %.1f min, want about 30", min)
	}
	if resp.NewRoadsM < resp.DistanceM*0.75 || resp.NewRoadsM > resp.DistanceM {
		t.Errorf("%.0f m of new roads on %.0f m", resp.NewRoadsM, resp.DistanceM)
	}
	first, last := resp.Coordinates[0], resp.Coordinates[len(resp.Coordinates)-1]
	if first != last {
		t.Errorf("not a loop: %v %v", first, last)
	}
}
