package routing

import (
	"math"
	"strings"
	"testing"
)

func TestTurnAngleAndClassifyManeuver(t *testing.T) {
	if m := classifyTurnManeuver(turnAngleDeg(0, 5), false); m != "straight" {
		t.Fatalf("expected straight, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 40), false); m != "slight_right" {
		t.Fatalf("expected slight_right, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 90), false); m != "right" {
		t.Fatalf("expected right, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 150), false); m != "sharp_right" {
		t.Fatalf("expected sharp_right, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 320), false); m != "slight_left" {
		t.Fatalf("expected slight_left, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 270), false); m != "left" {
		t.Fatalf("expected left, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 210), false); m != "sharp_left" {
		t.Fatalf("expected sharp_left, got %s", m)
	}
	if m := classifyTurnManeuver(turnAngleDeg(0, 180), false); m != "uturn" {
		t.Fatalf("expected uturn, got %s", m)
	}
	if m := classifyTurnManeuver(0, true); m != "roundabout" {
		t.Fatalf("expected roundabout, got %s", m)
	}
}

func TestBuildGraphRouteSteps(t *testing.T) {
	g := NewGraph()
	// 1 -> 2 -> 3 straight along "ul. Grunwaldzka" (northbound), then 3 -> 4 right 90 deg onto "ul. Morska", then 4 -> 5 roundabout
	g.AddEdge(GraphEdge{
		EdgeID: 1, SourceNode: 1, TargetNode: 2, Name: "ul. Grunwaldzka",
		LengthM: 220, SpeedKMH: 50, DurationS: 16,
		Coords: [][2]float64{{18.6000, 54.3500}, {18.6000, 54.3520}},
	})
	g.AddEdge(GraphEdge{
		EdgeID: 2, SourceNode: 2, TargetNode: 3, Name: "ul. Grunwaldzka",
		LengthM: 220, SpeedKMH: 50, DurationS: 16,
		Coords: [][2]float64{{18.6000, 54.3520}, {18.6000, 54.3540}},
	})
	g.AddEdge(GraphEdge{
		EdgeID: 3, SourceNode: 3, TargetNode: 4, Name: "ul. Morska",
		LengthM: 350, SpeedKMH: 60, DurationS: 21,
		Coords: [][2]float64{{18.6000, 54.3540}, {18.6050, 54.3540}},
	})
	g.AddEdge(GraphEdge{
		EdgeID: 4, SourceNode: 4, TargetNode: 5, IsRoundabout: true, Name: "",
		LengthM: 80, SpeedKMH: 40, DurationS: 7,
		Coords: [][2]float64{{18.6050, 54.3540}, {18.6055, 54.3544}, {18.6050, 54.3548}},
	})

	resp, ok := g.routeAllLegs([][2]float64{{18.6000, 54.3500}, {18.6050, 54.3548}}, nil, "high_cost", RoutePreferences{})
	if !ok {
		t.Fatalf("expected routeAllLegs to succeed")
	}
	if len(resp.Steps) != 4 {
		t.Fatalf("expected 4 merged steps (depart, right, roundabout, arrive), got %d: %+v", len(resp.Steps), resp.Steps)
	}
	if resp.Steps[0].Maneuver != "depart" || resp.Steps[0].RoadName != "ul. Grunwaldzka" || math.Abs(resp.Steps[0].DistanceM-440) > 0.2 {
		t.Fatalf("unexpected depart step: %+v", resp.Steps[0])
	}
	if resp.Steps[1].Maneuver != "right" || resp.Steps[1].RoadName != "ul. Morska" || !strings.Contains(resp.Steps[1].Instruction, "Skręć w prawo") {
		t.Fatalf("unexpected right step: %+v", resp.Steps[1])
	}
	if resp.Steps[2].Maneuver != "roundabout" {
		t.Fatalf("unexpected roundabout step: %+v", resp.Steps[2])
	}
	if resp.Steps[3].Maneuver != "arrive" || resp.Steps[3].CoordIndex != len(resp.Coordinates)-1 {
		t.Fatalf("unexpected arrive step: %+v (coords len=%d)", resp.Steps[3], len(resp.Coordinates))
	}
	for i, st := range resp.Steps {
		if st.CoordIndex < 0 || st.CoordIndex >= len(resp.Coordinates) {
			t.Fatalf("step %d CoordIndex=%d out of range [0, %d)", i, st.CoordIndex, len(resp.Coordinates))
		}
	}
}

func TestBuildOSRMRouteSteps(t *testing.T) {
	coords := [][2]float64{
		{18.60, 54.35},
		{18.61, 54.35},
		{18.61, 54.36},
	}
	raw := []osrmRawStep{
		{Distance: 650, Duration: 45, Name: "al. Zwycięstwa"},
		{Distance: 1100, Duration: 70, Name: "ul. Spacerowa"},
		{Distance: 0, Duration: 0, Name: ""},
	}
	raw[0].Maneuver.Type = "depart"
	raw[0].Maneuver.Location = coords[0]
	raw[1].Maneuver.Type = "turn"
	raw[1].Maneuver.Modifier = "left"
	raw[1].Maneuver.Location = coords[1]
	raw[2].Maneuver.Type = "arrive"
	raw[2].Maneuver.Location = coords[2]

	steps := buildOSRMRouteSteps(raw, coords)
	if len(steps) != 3 {
		t.Fatalf("expected 3 OSRM steps, got %d", len(steps))
	}
	if steps[0].Maneuver != "depart" || steps[0].CoordIndex != 0 {
		t.Fatalf("unexpected step 0: %+v", steps[0])
	}
	if steps[1].Maneuver != "left" || steps[1].CoordIndex != 1 || !strings.Contains(steps[1].Instruction, "ul. Spacerowa") {
		t.Fatalf("unexpected step 1: %+v", steps[1])
	}
	if steps[2].Maneuver != "arrive" || steps[2].CoordIndex != 2 {
		t.Fatalf("unexpected step 2: %+v", steps[2])
	}
}
