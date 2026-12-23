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
	for _, alt := range alts {
		if alt.ID == "calm" || alt.Label == "Bez przeszkód" {
			t.Fatalf("did not expect 'Bez przeszkód' variant when no obstacles are checked, got %+v", alts)
		}
	}
	if len(alts) != 2 {
		t.Fatalf("expected 2 distinct alternatives (fastest + discovery) for logged-in user without obstacles, got %d: %+v", len(alts), alts)
	}

	var foundDiscovery bool
	for _, alt := range alts {
		if alt.ID == "discovery" && alt.NewRoadsM == 2400 && alt.NewRoadsPercent == 100 {
			foundDiscovery = true
		}
	}
	if !foundDiscovery {
		t.Fatalf("expected discovery alternative selecting 2400m unvisited roads, got %+v", alts)
	}

	// Anonymous user with no obstacles checked -> only 1 variant ("fastest"), no "Bez przeszkód"
	anonAlts := buildAlternativeRoutes(context.Background(), nil, g, req, "", primary)
	if len(anonAlts) != 1 || anonAlts[0].ID != "fastest" {
		t.Fatalf("expected only fastest variant when no obstacles are checked for guest, got %+v", anonAlts)
	}

	// With speed bumps obstacle checked -> "Bez przeszkód" (calm) + "Najszybsza" (fastest) appear
	reqWithBumps := RoutePlanRequest{
		Points:       [][2]float64{{18.60, 54.35}, {18.62, 54.35}},
		AvoidMode:    "exclude",
		Alternatives: true,
		Preferences:  RoutePreferences{AversionSpeedBumps: 8},
	}
	calmPrimary, ok := g.routeAllLegs(reqWithBumps.Points, nil, reqWithBumps.AvoidMode, reqWithBumps.Preferences)
	if !ok {
		t.Fatal("calm primary route failed")
	}
	bumpAlts := buildAlternativeRoutes(context.Background(), nil, g, reqWithBumps, "", calmPrimary)
	if len(bumpAlts) != 2 || bumpAlts[0].ID != "calm" || bumpAlts[1].ID != "fastest" {
		t.Fatalf("expected calm ('Bez przeszkód') and fastest ('Najszybsza') variants when obstacles are checked, got %+v", bumpAlts)
	}
}

func TestCountCamerasNearRouteSplitsPointAndSectionalOPP(t *testing.T) {
	route := [][2]float64{
		{18.4859, 54.4200},
		{18.4860, 54.4097},
		{18.5188, 54.3474},
	}
	cams := []speedCameraCoord{
		// 3 sub-ways of PLN.O.2.014 + 2 sub-ways of PLN.O.2.015 + 1 off-route speed camera 45m away
		{lon: 18.4859, lat: 54.4190, category: "average_speed", groupKey: "PLN.O.2.014"},
		{lon: 18.48595, lat: 54.4120, category: "average_speed", groupKey: "PLN.O.2.014"},
		{lon: 18.4860, lat: 54.4097, category: "average_speed", groupKey: "PLN.O.2.014"},
		{lon: 18.5188, lat: 54.3474, category: "average_speed", groupKey: "PLN.O.2.015"},
		{lon: 18.5188, lat: 54.3475, category: "average_speed", groupKey: "PLN.O.2.015"},
		{lon: 18.5200, lat: 54.3474, category: "speed_camera", groupKey: "node:999"}, // > 45m off route
	}
	points, opp := countCamerasNearRoute(route, cams)
	if points != 0 || opp != 2 {
		t.Fatalf("expected 0 point cameras and 2 sectional OPP on S6 Gdynia-Gdansk, got points=%d opp=%d", points, opp)
	}
}
