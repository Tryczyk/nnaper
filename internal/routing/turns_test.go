package routing

import (
	"context"
	"testing"

	"nnaper/internal/testdb"
)

// Layout (way ids in brackets):  1 --[10]-- 2 --[20]-- 3   and a detour 2 --[30]-- 4 --[40]-- 3.
func turnTestGraph(rules map[int64][]turnRule) *Graph {
	g := NewGraph()
	c := map[int64][2]float64{1: {18.600, 54.350}, 2: {18.610, 54.350}, 3: {18.620, 54.350}, 4: {18.615, 54.360}}
	for _, e := range []struct{ way, a, b int64 }{{10, 1, 2}, {20, 2, 3}, {30, 2, 4}, {40, 4, 3}} {
		l := haversineM(c[e.a][1], c[e.a][0], c[e.b][1], c[e.b][0])
		g.AddEdge(GraphEdge{EdgeID: e.way, WayID: e.way, SourceNode: e.a, TargetNode: e.b, Highway: "primary", LengthM: l, DurationS: l / 14, SpeedKMH: 50, Coords: [][2]float64{c[e.a], c[e.b]}})
	}
	g.applyTurnRules(rules)
	return g
}

func waysOf(g *Graph, steps []prevStep) (out []int64) {
	for _, s := range steps {
		out = append(out, g.Edges[s.edgeIdx].WayID)
	}
	return out
}

func TestTurnRestrictions(t *testing.T) {
	for name, tc := range map[string]struct {
		rules map[int64][]turnRule
		legs  int
	}{
		"no rules":            {nil, 2},
		"banned":              {map[int64][]turnRule{2: {{10, 20, false}}}, 3},
		"only other way":      {map[int64][]turnRule{2: {{10, 30, true}}}, 3},
		"only this way":       {map[int64][]turnRule{2: {{10, 20, true}}}, 2},
		"other direction":     {map[int64][]turnRule{2: {{20, 10, false}}}, 2},
		"target not in graph": {map[int64][]turnRule{2: {{10, 99, true}}}, 2},
	} {
		g := turnTestGraph(tc.rules)
		steps, _, _, ok := g.findShortestPathSteps(context.Background(), 18.600, 54.350, 18.620, 54.350, nil, "high_cost", RoutePreferences{})
		if !ok || len(steps) != tc.legs {
			t.Errorf("%s: ok=%v ways=%v, want %d edges", name, ok, waysOf(g, steps), tc.legs)
		}
	}
}

func TestTurnRestrictionHoldsAtWaypoint(t *testing.T) {
	g := turnTestGraph(map[int64][]turnRule{2: {{10, 20, false}}})
	resp, ok := g.routeAllLegs([][2]float64{{18.600, 54.350}, {18.610, 54.350}, {18.620, 54.350}}, nil, "high_cost", RoutePreferences{})
	if !ok || len(resp.Coordinates) != 4 {
		t.Fatalf("waypoint on the junction must not lift the restriction: ok=%v coords=%v", ok, resp.Coordinates)
	}
}

func TestTurnRuleIgnoredWhenWayPassesThroughViaNode(t *testing.T) {
	g := turnTestGraph(nil)
	g.Edges[1].WayID = 10 // way 10 now runs 1-2-3 through the via node
	g.applyTurnRules(map[int64][]turnRule{2: {{10, 30, true}}})
	if len(g.turns) != 0 {
		t.Fatalf("ambiguous rule applied: %+v", g.turns)
	}
}

func TestTurnRestrictionsLoadedFromDB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM osm_road_edges WHERE osm_way_id BETWEEN 990010 AND 990040`)
		_, _ = pool.Exec(ctx, `DELETE FROM osm_turn_restrictions WHERE from_way = 990010`)
	}
	clean()
	defer clean()
	if _, err := pool.Exec(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, length_m, speed_kmh, duration_s, geom)
		SELECT way, a, b, 'primary', 700, 50, 50, ST_GeomFromText(wkt, 4326) FROM (VALUES
			(990010, 991, 992, 'LINESTRING(3.60 40.35, 3.61 40.35)'),
			(990020, 992, 993, 'LINESTRING(3.61 40.35, 3.62 40.35)'),
			(990030, 992, 994, 'LINESTRING(3.61 40.35, 3.615 40.36)'),
			(990040, 994, 993, 'LINESTRING(3.615 40.36, 3.62 40.35)')) v(way, a, b, wkt)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO osm_turn_restrictions VALUES (990010, 992, 990020, FALSE)`); err != nil {
		t.Fatal(err)
	}
	points := [][2]float64{{3.60, 40.35}, {3.62, 40.35}}
	g, err := NewService(pool, "").loadSubgraphFromDB(ctx, "", "", points)
	if err != nil {
		t.Fatal(err)
	}
	steps, _, _, ok := g.findShortestPathSteps(ctx, 3.60, 40.35, 3.62, 40.35, nil, "high_cost", RoutePreferences{})
	if !ok || len(steps) != 3 {
		t.Fatalf("ok=%v ways=%v, want the detour of 3 edges", ok, waysOf(g, steps))
	}
}
