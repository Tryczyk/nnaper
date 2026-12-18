package routing

import (
	"context"
	"testing"
)

func buildTestDiamondGraph() *Graph {
	g := NewGraph()
	// Node 1 -> Node 2 -> Node 4 (short highway, ALREADY TRAVERSED, with speed bumps)
	// Node 1 -> Node 3 -> Node 4 (slightly longer secondary road, UNVISITED, zero bumps)
	edges := []GraphEdge{
		{
			EdgeID: 1, SourceNode: 1, TargetNode: 2, Highway: "primary", Name: "Przebyta A",
			LengthM: 1000, SpeedKMH: 60, DurationS: 60, SpeedBumps: 3, TrafficSignals: 2,
			Traversed: true, InitiallyTraversed: true,
			Coords: [][2]float64{{18.60, 54.35}, {18.61, 54.35}},
		},
		{
			EdgeID: 2, SourceNode: 2, TargetNode: 4, Highway: "primary", Name: "Przebyta B",
			LengthM: 1000, SpeedKMH: 60, DurationS: 60, SpeedBumps: 2, TrafficSignals: 1,
			Traversed: true, InitiallyTraversed: true,
			Coords: [][2]float64{{18.61, 54.35}, {18.62, 54.35}},
		},
		{
			EdgeID: 3, SourceNode: 1, TargetNode: 3, Highway: "secondary", Name: "Nowa A",
			LengthM: 1200, SpeedKMH: 60, DurationS: 72,
			Traversed: false, InitiallyTraversed: false,
			Coords: [][2]float64{{18.60, 54.35}, {18.61, 54.36}},
		},
		{
			EdgeID: 4, SourceNode: 3, TargetNode: 4, Highway: "secondary", Name: "Nowa B",
			LengthM: 1200, SpeedKMH: 60, DurationS: 72,
			Traversed: false, InitiallyTraversed: false,
			Coords: [][2]float64{{18.61, 54.36}, {18.62, 54.35}},
		},
	}
	for _, e := range edges {
		g.AddEdge(e)
	}
	return g
}

func TestPreferUnvisitedCostAndDetourGuard(t *testing.T) {
	unvisited := GraphEdge{EdgeID: 10, Highway: "secondary", LengthM: 1000, DurationS: 60, Traversed: false}
	visited := GraphEdge{EdgeID: 11, Highway: "secondary", LengthM: 1000, DurationS: 60, Traversed: true}

	cU, _, _ := ComputeEdgeCost(unvisited, nil, "exclude", RoutePreferences{PreferUnvisited: true, DiscoveryBias: 0.5})
	cV, _, _ := ComputeEdgeCost(visited, nil, "exclude", RoutePreferences{PreferUnvisited: true, DiscoveryBias: 0.5})
	if cU >= cV || cU <= 0 {
		t.Fatalf("expected unvisited cost < visited cost and > 0, got cU=%v cV=%v", cU, cV)
	}
	// Verify bias keeps detour bounded (visited/unvisited ratio < 3.5x so absurd 5x detours do not win)
	if cV/cU > 3.5 {
		t.Fatalf("discovery penalty ratio too extreme: %v", cV/cU)
	}
}

func TestBuildAlternativeRoutesVariantsAndNewRoads(t *testing.T) {
	g := buildTestDiamondGraph()
	req := RoutePlanRequest{
		Points:       [][2]float64{{18.60, 54.35}, {18.62, 54.35}},
		AvoidMode:    "exclude",
		Alternatives: true,
	}

	primary, ok := g.routeAllLegs(req.Points, nil, req.AvoidMode, req.Preferences)
	if !ok {
		t.Fatal("primary fastest route failed")
	}
	if primary.DistanceM != 2000 || primary.NewRoadsM != 0 {
		t.Fatalf("expected primary to take 2000m traversed path with 0 new_roads_m, got dist=%v new=%v", primary.DistanceM, primary.NewRoadsM)
	}

	alts := buildAlternativeRoutes(context.Background(), nil, g, req, "user-123", primary)
	if len(alts) < 2 {
		t.Fatalf("expected at least 2 distinct alternatives (fastest vs discovery/calm), got %d", len(alts))
	}

	var foundDiscovery bool
	for _, alt := range alts {
		if alt.NewRoadsM == 2400 && alt.NewRoadsPercent == 100 {
			foundDiscovery = true
		}
	}
	if !foundDiscovery {
		t.Fatalf("expected alternative selecting 2400m unvisited roads, got %+v", alts)
	}
}
