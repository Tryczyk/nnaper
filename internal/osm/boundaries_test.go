package osm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"nnaper/internal/db"

	"nnaper/internal/testdb"
)

func TestFoldPolish(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Gdańsk", "gdansk"},
		{"  Aleja   Grunwaldzka ", "aleja grunwaldzka"},
		{"Żółć Łąka Źdźbło Ćma Śnieg Ń", "zolc laka zdzblo cma snieg n"},
		{"ĄĆĘŁŃÓŚŹŻ", "acelnoszz"},
		{"ul. Świętojańska", "ul. swietojanska"},
		{"Łódź", "lodz"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := FoldPolish(tc.in); got != tc.want {
			t.Errorf("FoldPolish(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAdminLevelMeta(t *testing.T) {
	valid := map[string]struct {
		level string
		order int16
	}{
		"2":  {"country", 3},
		"4":  {"voivodeship", 4},
		"6":  {"county", 5},
		"7":  {"commune", 6},
		"8":  {"locality", 7},
		"10": {"locality", 7},
		"9":  {"district", 8},
	}
	for k, want := range valid {
		lvl, ord, _, ok := adminLevelMeta(k)
		if !ok || lvl != want.level || ord != want.order {
			t.Errorf("adminLevelMeta(%q) = (%q, %d, %v), want (%q, %d, true)", k, lvl, ord, ok, want.level, want.order)
		}
	}
	for _, bad := range []string{"", "3", "5", "11"} {
		if _, _, _, ok := adminLevelMeta(bad); ok {
			t.Errorf("adminLevelMeta(%q) expected false", bad)
		}
	}
}

func TestAssembleRelationPolygonWKT_ClosedRingsAndHoles(t *testing.T) {
	nodeCoords := map[int64]coordPair{
		1: {lat: 54.0, lon: 18.0},
		2: {lat: 54.0, lon: 19.0},
		3: {lat: 55.0, lon: 19.0},
		4: {lat: 55.0, lon: 18.0},
		// inner hole
		10: {lat: 54.2, lon: 18.2},
		11: {lat: 54.2, lon: 18.8},
		12: {lat: 54.8, lon: 18.8},
		13: {lat: 54.8, lon: 18.2},
	}
	wayNodes := map[int64][]int64{
		// 3 open ways forming outer square, with way 102 reversed to test stitching
		101: {1, 2, 3},
		102: {4, 3},
		103: {4, 1},
		// single closed inner way
		201: {10, 11, 12, 13, 10},
	}
	rel := boundaryRelation{
		ID:         130975,
		Name:       "województwo pomorskie",
		Level:      "voivodeship",
		LevelOrder: 4,
		AdmLevel:   4,
		Members: []RelationMember{
			{ID: 101, Type: 1, Role: "outer"},
			{ID: 102, Type: 1, Role: ""}, // empty role treated as outer
			{ID: 103, Type: 1, Role: "outer"},
			{ID: 103, Type: 1, Role: "outer"}, // duplicate member must be deduplicated
			{ID: 201, Type: 1, Role: "inner"},
		},
	}

	wkt, bbox, ok := assembleRelationPolygonWKT(rel, wayNodes, nodeCoords)
	if !ok {
		t.Fatalf("expected valid closed polygon WKT")
	}
	if !strings.HasPrefix(wkt, "MULTILINESTRING((") {
		t.Fatalf("unexpected WKT prefix: %s", wkt)
	}
	// Should contain 2 rings: outer and inner
	if strings.Count(wkt, "), (") != 1 {
		t.Fatalf("expected 2 rings in MULTILINESTRING, got: %s", wkt)
	}
	if bbox[0] < 17.99 || bbox[1] < 53.99 || bbox[2] > 19.01 || bbox[3] > 55.01 {
		t.Fatalf("unexpected bbox: %+v", bbox)
	}
}

func TestAssembleRelationPolygonWKT_MultiOuterIslands(t *testing.T) {
	nodeCoords := map[int64]coordPair{
		1: {lat: 54.0, lon: 18.0}, 2: {lat: 54.0, lon: 18.2}, 3: {lat: 54.2, lon: 18.2}, 4: {lat: 54.2, lon: 18.0},
		5: {lat: 54.5, lon: 18.5}, 6: {lat: 54.5, lon: 18.7}, 7: {lat: 54.7, lon: 18.7}, 8: {lat: 54.7, lon: 18.5},
	}
	wayNodes := map[int64][]int64{
		101: {1, 2, 3, 4, 1},
		102: {5, 6},
		103: {6, 7, 8},
		104: {8, 5},
	}
	rel := boundaryRelation{
		ID: 777, Name: "Wyspa i Ląd", Level: "commune", LevelOrder: 6, AdmLevel: 7,
		Members: []RelationMember{
			{ID: 101, Type: 1, Role: "outer"},
			{ID: 102, Type: 1, Role: "outer"},
			{ID: 103, Type: 1, Role: "outer"},
			{ID: 104, Type: 1, Role: "outer"},
		},
	}
	wkt, bbox, ok := assembleRelationPolygonWKT(rel, wayNodes, nodeCoords)
	if !ok {
		t.Fatalf("expected multi-outer island polygon WKT")
	}
	if strings.Count(wkt, "), (") != 1 {
		t.Fatalf("expected 2 outer rings, got: %s", wkt)
	}
	if bbox[0] > 18.01 || bbox[2] < 18.69 || bbox[1] > 54.01 || bbox[3] < 54.69 {
		t.Fatalf("unexpected multi-island bbox: %+v", bbox)
	}
}

func TestStreetNameAndDiscoverySchemaHelpers(t *testing.T) {
	if got := pickBestStreetName(map[string]int{"ul. Długa": 2, "Długa": 5}); got != "Długa" {
		t.Errorf("pickBestStreetName = %q, want Długa", got)
	}
	if got := pickBestStreetName(map[string]int{"A": 2, "B": 2}); got != "A" {
		t.Errorf("pickBestStreetName tie-breaker = %q, want A", got)
	}
	v := int64(42)
	if got := firstNonNilInt64(nil, &v, nil); got == nil || *got != 42 {
		t.Errorf("firstNonNilInt64 failed: %v", got)
	}
	// Tie-breaker test: DK91 (priority 3) must beat DW211 (priority 4) and 211 (priority 4) even if lexicographically larger
	if got := pickBestRoadRef(map[string]int{"211": 5, "DK91": 5}, 10); got != "DK91" {
		t.Errorf("pickBestRoadRef priority tie-breaker = %q, want DK91", got)
	}
	if got := pickBestRoadRef(map[string]int{"S7": 2, "A1": 2}, 4); got != "A1" {
		t.Errorf("pickBestRoadRef A1 vs S7 = %q, want A1", got)
	}
	if mph := parseRoadSpeed("secondary", "50 mph"); mph < 80 || mph > 81 {
		t.Errorf("parseRoadSpeed(50 mph) = %.2f, want ~80.47", mph)
	}
	if got := normalizeSearchText("Gdańsk", "ul. Świętojańska"); got != "gdansk ul. swietojanska" {
		t.Errorf("normalizeSearchText = %q", got)
	}
	if d := haversineMeters(0, 0, 0, 180); d < 20000000 {
		t.Errorf("haversineMeters antipodal = %f", d)
	}
	if err := db.EnsureDiscoverySchema(context.Background(), nil); err == nil {
		t.Errorf("expected error for nil pool in EnsureDiscoverySchema")
	}
	var nilDB *db.DB
	if err := nilDB.EnsureDiscoverySchema(context.Background()); err == nil {
		t.Errorf("expected error for nil *db.DB in EnsureDiscoverySchema")
	}
}

func TestAssembleRelationPolygonWKT_IncompleteRejected(t *testing.T) {
	nodeCoords := map[int64]coordPair{
		1: {lat: 54.0, lon: 18.0},
		2: {lat: 54.0, lon: 19.0},
		3: {lat: 55.0, lon: 19.0},
		4: {lat: 55.0, lon: 18.0},
	}
	wayNodes := map[int64][]int64{
		101: {1, 2, 3},
		102: {3, 4},
		103: {4, 1},
		104: {1, 2, 999}, // node 999 missing
	}

	// 1. Clipped open ring (missing closing way 103)
	openRel := boundaryRelation{
		ID: 49715,
		Members: []RelationMember{
			{ID: 101, Type: 1, Role: "outer"},
			{ID: 102, Type: 1, Role: "outer"},
		},
	}
	if _, _, ok := assembleRelationPolygonWKT(openRel, wayNodes, nodeCoords); ok {
		t.Errorf("expected clipped/open relation to be rejected")
	}

	// 2. Missing way member
	missingWayRel := boundaryRelation{
		ID: 49716,
		Members: []RelationMember{
			{ID: 101, Type: 1, Role: "outer"},
			{ID: 8888, Type: 1, Role: "outer"},
		},
	}
	if _, _, ok := assembleRelationPolygonWKT(missingWayRel, wayNodes, nodeCoords); ok {
		t.Errorf("expected relation with missing way to be rejected")
	}

	// 3. Missing node coordinate
	missingNodeRel := boundaryRelation{
		ID: 49717,
		Members: []RelationMember{
			{ID: 104, Type: 1, Role: "outer"},
			{ID: 102, Type: 1, Role: "outer"},
		},
	}
	if _, _, ok := assembleRelationPolygonWKT(missingNodeRel, wayNodes, nodeCoords); ok {
		t.Errorf("expected relation with missing node coordinate to be rejected")
	}

	// 4. Inner only (no outer ring)
	innerOnlyRel := boundaryRelation{
		ID: 49718,
		Members: []RelationMember{
			{ID: 101, Type: 1, Role: "inner"},
			{ID: 102, Type: 1, Role: "inner"},
			{ID: 103, Type: 1, Role: "inner"},
		},
	}
	if _, _, ok := assembleRelationPolygonWKT(innerOnlyRel, wayNodes, nodeCoords); ok {
		t.Errorf("expected inner-only relation to be rejected")
	}
}

func TestExtractPomorskieBoundaries(t *testing.T) {
	pbfPath := "../../osm_data/pomorskie.osm.pbf"
	if _, err := os.Stat(pbfPath); os.IsNotExist(err) {
		t.Skip("pomorskie.osm.pbf not present in test environment")
	}

	boundaries, err := extractAdminBoundariesFromPBF(pbfPath)
	if err != nil {
		t.Fatalf("extractAdminBoundariesFromPBF failed: %v", err)
	}

	counts := map[string]int{}
	keys := make(map[string]bool, len(boundaries))
	for _, b := range boundaries {
		counts[b.Level]++
		if keys[b.UnitKey] {
			t.Fatalf("duplicate unit_key detected: %s", b.UnitKey)
		}
		keys[b.UnitKey] = true
	}

	t.Logf("Extracted closed boundaries from pomorskie.osm.pbf: %+v", counts)
	if counts["voivodeship"] != 1 {
		t.Errorf("expected 1 closed voivodeship (pomorskie), got %d", counts["voivodeship"])
	}
	if counts["county"] < 20 {
		t.Errorf("expected >= 20 closed counties, got %d", counts["county"])
	}
	if counts["commune"] < 123 {
		t.Errorf("expected >= 123 closed communes, got %d", counts["commune"])
	}
	if counts["locality"] < 800 {
		t.Errorf("expected >= 800 closed localities, got %d", counts["locality"])
	}
	if counts["district"] < 70 {
		t.Errorf("expected >= 70 closed districts, got %d", counts["district"])
	}
}

func TestDiscoveryHierarchyAndFallback_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)

	if IsBoundariesIndexing() {
		t.Fatalf("IsBoundariesIndexing should be false when idle")
	}

	// Verify fallback hierarchy builds world->continent->country without error
	// Only run destructive fallback test when explicitly enabled or on empty test DB
	var realCount int64
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE is_synthetic = FALSE`).Scan(&realCount)
	if realCount == 0 {
		if err := EnsureFallbackHierarchy(ctx, pool); err != nil {
			t.Fatalf("EnsureFallbackHierarchy failed: %v", err)
		}
		var worldCnt, contCnt, countryCnt int64
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE unit_key='world:earth'`).Scan(&worldCnt)
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE unit_key='continent:europe'`).Scan(&contCnt)
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE unit_key='country:PL'`).Scan(&countryCnt)
		if worldCnt != 1 || contCnt != 1 || countryCnt != 1 {
			t.Fatalf("expected 1 world/continent/country in fallback hierarchy, got %d/%d/%d", worldCnt, contCnt, countryCnt)
		}
	}
}

func TestBoundaryImportResumesAfterInterruption_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.OpenIsolated(t)
	oldSpan := edgeBatchSpan
	edgeBatchSpan = 2
	t.Cleanup(func() { edgeBatchSpan = oldSpan })

	for _, q := range []string{
		`INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, name, highway, length_m, speed_kmh, duration_s, geom)
		 SELECT 100 + i, i, i + 1, 'Długa', 'residential', 100, 50, 7,
			ST_SetSRID(ST_MakeLine(ST_MakePoint(18.1 + i*0.01, 54.5), ST_MakePoint(18.11 + i*0.01, 54.5)), 4326)
		 FROM generate_series(1, 6) i`,
		`INSERT INTO osm_admin_units (unit_key, osm_type, level, level_order, name, name_normalized, is_synthetic, geom)
		 VALUES ('rel:1', 'relation', 'voivodeship', 4, 'Pomorskie', 'pomorskie', FALSE,
			ST_Multi(ST_SetSRID(ST_MakeEnvelope(18, 54, 19, 55), 4326)))`,
		// Two batches of three were saved before the server stopped; the marker row shows they are not redone.
		`INSERT INTO osm_boundaries_progress (file_name, file_size, next_edge_id, way_e_refs)
		 SELECT 'mapa.osm.pbf', 10, min(edge_id) + 4, '{"106": "E 28"}' FROM osm_road_edges`,
		`INSERT INTO osm_road_edge_admin (edge_id, voivodeship_id, district_id)
		 SELECT e.edge_id, u.unit_id, u.unit_id FROM osm_road_edges e, osm_admin_units u ORDER BY e.edge_id LIMIT 4`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}

	if err := EnsureBoundariesIndexed(ctx, pool, "brak-pliku.osm.pbf"); err != nil {
		t.Fatal(err)
	}
	var edges, kept, withStreet, progress int
	var refs string
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM osm_road_edge_admin WHERE voivodeship_id IS NOT NULL),
			(SELECT count(*) FROM osm_road_edge_admin WHERE district_id IS NOT NULL),
			(SELECT count(*) FROM osm_road_edge_admin WHERE street_id IS NOT NULL),
			(SELECT count(*) FROM osm_boundaries_progress),
			(SELECT string_agg(COALESCE(road_ref, ''), ',') FROM osm_streets)`).Scan(&edges, &kept, &withStreet, &progress, &refs); err != nil {
		t.Fatal(err)
	}
	if edges != 6 || kept != 4 || withStreet != 6 || progress != 0 {
		t.Fatalf("edges=%d kept=%d withStreet=%d progress=%d, want 6/4/6/0", edges, kept, withStreet, progress)
	}
	if !strings.Contains(refs, "E 28") && !strings.Contains(refs, "E28") {
		t.Fatalf("numery dróg E nie przetrwały wznowienia: %q", refs)
	}
	if _, _, needsWork, err := checkBoundariesWork(ctx, pool); err != nil || needsWork {
		t.Fatalf("po zakończeniu nie powinno być pracy: %v %v", needsWork, err)
	}
}

func TestBoundaryIngest_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.OpenIsolated(t)
	square := func(x0, y0, x1, y1 float64) string {
		return fmt.Sprintf("MULTILINESTRING((%[1]f %[2]f, %[3]f %[2]f, %[3]f %[4]f, %[1]f %[4]f, %[1]f %[2]f))", x0, y0, x1, y1)
	}
	units := []extractedBoundary{
		{UnitKey: "rel:1", OSMID: 1, Level: "voivodeship", LevelOrder: 4, Name: "Województwo", ISO3166_2: "PL-22", MultiLineWKT: square(18, 54, 19, 55)},
		{UnitKey: "rel:2", OSMID: 2, Level: "county", LevelOrder: 5, Name: "Powiat", MultiLineWKT: square(18, 54, 19, 55)},
		{UnitKey: "rel:3", OSMID: 3, Level: "commune", LevelOrder: 6, Name: "Gmina A", MultiLineWKT: square(18, 54, 18.5, 55)},
		{UnitKey: "rel:4", OSMID: 4, Level: "commune", LevelOrder: 6, Name: "Gmina B", MultiLineWKT: square(18.5, 54, 19, 55)},
		// The city and one of its estates are saved on the same level; the district lies in both.
		{UnitKey: "rel:5", OSMID: 5, Level: "locality", LevelOrder: 7, Name: "Miasto", MultiLineWKT: square(18, 54, 18.4, 54.4)},
		{UnitKey: "rel:6", OSMID: 6, Level: "locality", LevelOrder: 7, Name: "Osiedle", MultiLineWKT: square(18.1, 54.1, 18.3, 54.3)},
		{UnitKey: "rel:7", OSMID: 7, Level: "district", LevelOrder: 8, Name: "Dzielnica", MultiLineWKT: square(18.1, 54.1, 18.2, 54.2)},
		{UnitKey: "rel:8", OSMID: 8, Level: "locality", LevelOrder: 7, Name: "Za granicą", MultiLineWKT: square(20, 54, 20.1, 54.1)},
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO osm_addresses (osm_id, osm_type, place_type, name, search_text, geom)
		SELECT id, 'node', 'village', name, name, ST_SetSRID(ST_MakePoint(lon, 54.5), 4326)
		FROM (VALUES (11, 'Wieś Pierwsza', 18.6), (12, 'Wieś Druga', 18.9)) v(id, name, lon)`); err != nil {
		t.Fatal(err)
	}

	source := boundarySource{file: "mapa.osm.pbf", size: 10}
	if err := ingestBoundaries(ctx, pool, source, units, map[int64]string{11: "Q11"}, map[int64]string{106: "E 28"}); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `
		SELECT c.name, p.name, c.unit_id FROM osm_admin_units c JOIN osm_admin_units p ON p.unit_id = c.parent_id
		WHERE c.level_order >= 4`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	parents := map[string]string{}
	ids := map[string]int64{}
	for rows.Next() {
		var name, parent string
		var id int64
		if err := rows.Scan(&name, &parent, &id); err != nil {
			t.Fatal(err)
		}
		parents[name], ids[name] = parent, id
	}
	want := map[string]string{
		"Województwo": "Polska", "Powiat": "Województwo", "Gmina A": "Powiat", "Gmina B": "Powiat",
		"Miasto": "Gmina A", "Osiedle": "Gmina A", "Dzielnica": "Osiedle",
		"Wieś Pierwsza": "Gmina B", "Wieś Druga": "Gmina B",
	}
	if !reflect.DeepEqual(parents, want) {
		t.Fatalf("hierarchy = %v, want %v", parents, want)
	}
	if ids["Miasto"] >= ids["Osiedle"] || ids["Osiedle"] >= ids["Wieś Pierwsza"] {
		t.Fatalf("unit ids should follow the file order: %v", ids)
	}

	saved, refs, unfinished, err := loadBoundaryProgress(ctx, pool)
	if err != nil || unfinished || saved == nil || *saved != source || refs[106] != "E 28" {
		t.Fatalf("progress = %+v refs=%v unfinished=%v err=%v", saved, refs, unfinished, err)
	}

	// Stopped while saving units and started without the file: half-saved units must not be used.
	if _, err := pool.Exec(ctx, `UPDATE osm_boundaries_progress SET next_edge_id = $1`, unitsUnfinished); err != nil {
		t.Fatal(err)
	}
	if err := EnsureBoundariesIndexed(ctx, pool, "brak-pliku.osm.pbf"); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_admin_units WHERE osm_type <> 'synthetic'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d half-saved units were kept", left)
	}
}

func TestRunParallelStopsAfterError(t *testing.T) {
	var calls atomic.Int64
	failure := errors.New("stop")
	err := runParallel(context.Background(), 2, 1000, func(_ context.Context, i int) error {
		calls.Add(1)
		if i == 3 {
			return failure
		}
		return nil
	})
	if !errors.Is(err, failure) || calls.Load() == 1000 {
		t.Fatalf("err=%v after %d calls", err, calls.Load())
	}
}
