package discovery

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nnaper/internal/auth"
	"nnaper/internal/db"
)

func TestCanonicalLevelsAndHelpers(t *testing.T) {
	levels := AllLevels()
	if len(levels) != 9 {
		t.Fatalf("expected 9 levels, got %d", len(levels))
	}
	want := []struct {
		key   string
		label string
		order int
	}{
		{"world", "Ziemia", 1},
		{"continent", "Kontynent", 2},
		{"country", "Kraj", 3},
		{"voivodeship", "Województwo", 4},
		{"county", "Powiat", 5},
		{"commune", "Gmina", 6},
		{"locality", "Miejscowość", 7},
		{"district", "Dzielnica", 8},
		{"street", "Ulica", 9},
	}
	for i, w := range want {
		if levels[i].Level != w.key || levels[i].Label != w.label || levels[i].Order != w.order {
			t.Errorf("level[%d] = %+v, want %+v", i, levels[i], w)
		}
		parsed, ok := ParseLevel(" " + w.key + " ")
		if !ok || parsed != levels[i] {
			t.Errorf("ParseLevel(%q) = (%+v, %v)", w.key, parsed, ok)
		}
	}
	if _, ok := ParseLevel("unknown"); ok {
		t.Errorf("expected unknown level to fail")
	}
	if next, ok := NextLevel(8); !ok || next.Level != "street" {
		t.Errorf("NextLevel(8) = (%+v, %v), want street", next, ok)
	}
	if _, ok := NextLevel(9); ok {
		t.Errorf("NextLevel(9) should return false")
	}
	if col, ok := LevelColumn("district"); !ok || col != "district_id" {
		t.Errorf("LevelColumn(district) = (%q, %v)", col, ok)
	}
	if _, ok := LevelColumn("street"); ok {
		t.Errorf("LevelColumn(street) should return false")
	}
}

func TestNoiseGate(t *testing.T) {
	cases := []struct {
		raw  float64
		lenM float64
		want bool
	}{
		{4.9, 100.0, false},  // < 5.0 and < 25.0 -> perpendicular grazing rejected
		{5.0, 100.0, true},   // == 5.0 passes
		{2.5, 8.0, true},     // < 5.0 but >= 25% of 8m (2.0) passes
		{1.99, 8.0, false},   // < 5.0 and < 25% of 8m rejected
		{0.0, 10.0, false},   // zero rejected
		{-1.0, 10.0, false},  // negative rejected
		{math.NaN(), 10.0, false},
		{10.0, 0.0, false},
	}
	for _, tc := range cases {
		if got := PassesNoiseGate(tc.raw, tc.lenM); got != tc.want {
			t.Errorf("PassesNoiseGate(%v, %v) = %v, want %v", tc.raw, tc.lenM, got, tc.want)
		}
	}
}

func TestClampMetricsAndPercent(t *testing.T) {
	if got := ClampCoveragePercent(0, 0); got != 0 {
		t.Errorf("zero total percent = %v, want 0", got)
	}
	if got := ClampCoveragePercent(150, 100); got != 100 {
		t.Errorf("over-covered percent = %v, want 100", got)
	}
	if got := ClampCoveragePercent(-10, 100); got != 0 {
		t.Errorf("negative covered percent = %v, want 0", got)
	}
	if got := ClampCoveragePercent(math.NaN(), 100); got != 0 {
		t.Errorf("NaN percent = %v, want 0", got)
	}
	if got := ClampCoveredLength(120.5, 100.0); got != 100.0 {
		t.Errorf("ClampCoveredLength(120.5, 100) = %v, want 100", got)
	}
	if got := ClampCoveredLength(0.003, 10.0); got <= 0 {
		t.Errorf("ClampCoveredLength(0.003, 10.0) = %v, must remain > 0", got)
	}
	if got := ClampCoveragePercent(998.21, 33678001.03); got <= 0 || got >= 1 {
		t.Errorf("ClampCoveragePercent(998.21, 33678001.03) = %v, must remain > 0", got)
	}
}

func TestBuildMergedLineGeoJSONAndGPX(t *testing.T) {
	lineGeom := `{"type":"LineString","coordinates":[[18.53,54.51],[18.56,54.44],[18.64,54.35]]}`
	gj := buildMergedLineGeoJSON("Auto", 3, 21500.4, 21500.4, lineGeom)
	var fc struct {
		Type     string `json:"type"`
		Features []struct {
			Geometry   map[string]any `json:"geometry"`
			Properties map[string]any `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(gj, &fc); err != nil {
		t.Fatalf("invalid merged geojson: %v", err)
	}
	if fc.Type != "FeatureCollection" || len(fc.Features) != 1 {
		t.Fatalf("expected 1 merged feature, got %+v", fc)
	}
	if fc.Features[0].Geometry["type"] != "LineString" || fc.Features[0].Properties["merged"] != true {
		t.Fatalf("unexpected merged feature: %+v", fc.Features[0])
	}

	gpx := buildMergedLineGPX("Auto", lineGeom)
	if !strings.Contains(gpx, "<trkseg>") || !strings.Contains(gpx, `lat="54.510000" lon="18.530000"`) {
		t.Fatalf("unexpected merged GPX: %s", gpx)
	}

	empty := buildMergedLineGeoJSON("Auto", 0, 0, 0, "")
	if string(empty) != `{"type":"FeatureCollection","features":[]}` {
		t.Fatalf("expected empty feature collection, got %s", string(empty))
	}
}

func TestHTTPAuthAndValidationWithoutDB(t *testing.T) {
	svc := NewService(nil, "")
	r := chi.NewRouter()
	r.Group(func(protected chi.Router) {
		protected.Use(auth.RequireAuth(nil))
		protected.Get("/api/discovery/overview", svc.HandleOverview)
		protected.Get("/api/discovery/units", svc.HandleUnits)
		protected.Get("/api/discovery/search", svc.HandleSearch)
		protected.Get("/api/discovery/export-segments", svc.HandleExportVisitedSegments)
		protected.Post("/api/discovery/refresh", svc.HandleRefresh)
	})

	// 1. Unauthenticated requests must receive 401.
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/discovery/overview"},
		{http.MethodGet, "/api/discovery/units"},
		{http.MethodGet, "/api/discovery/search?q=gdansk"},
		{http.MethodGet, "/api/discovery/export-segments?format=csv"},
		{http.MethodPost, "/api/discovery/refresh"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	// 2. Authenticated context validation tests (without needing DB).
	authUser := &auth.User{UserID: "00000000-0000-0000-0000-000000000001", Username: "tester"}
	withUser := func(req *http.Request) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, authUser))
	}

	// Invalid level -> 400
	rec := httptest.NewRecorder()
	svc.HandleUnits(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/units?level=galaxy", nil)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid level status = %d, want 400", rec.Code)
	}

	// Invalid export format -> 400
	recFmt := httptest.NewRecorder()
	svc.HandleExportVisitedSegments(recFmt, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/export-segments?format=xml", nil)))
	if recFmt.Code != http.StatusBadRequest {
		t.Errorf("invalid export format status = %d, want 400", recFmt.Code)
	}

	// Non-numeric parent_id -> 400
	rec = httptest.NewRecorder()
	svc.HandleUnits(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/units?level=county&parent_id=abc", nil)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("non-numeric parent_id status = %d, want 400", rec.Code)
	}

	// Invalid profile_id UUID -> 404
	rec = httptest.NewRecorder()
	svc.HandleUnits(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/units?level=world&profile_id=bad-uuid", nil)))
	if rec.Code != http.StatusNotFound {
		t.Errorf("invalid profile_id status = %d, want 404", rec.Code)
	}

	// Search invalid level -> 400
	rec = httptest.NewRecorder()
	svc.HandleSearch(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/search?q=a&level=invalid", nil)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("search invalid level status = %d, want 400", rec.Code)
	}

	// Empty search q -> 200 with empty items
	rec = httptest.NewRecorder()
	svc.HandleSearch(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/discovery/search?q=%20%20", nil)))
	if rec.Code != http.StatusOK {
		t.Errorf("empty search status = %d, want 200", rec.Code)
	}
	var sResp SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sResp); err != nil {
		t.Fatalf("decode empty search response: %v", err)
	}
	if len(sResp.Items) != 0 || sResp.Total != 0 {
		t.Errorf("expected empty search results, got total=%d items=%d", sResp.Total, len(sResp.Items))
	}
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("DB_URL")
	if dbURL == "" {
		dbURL = "postgresql://nnaper:nnaper@localhost:5432/nnaper_db"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Skipf("PostgreSQL unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("PostgreSQL ping failed: %v", err)
	}
	if err := db.EnsureDiscoverySchema(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("EnsureDiscoverySchema failed: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestDiscoveryCoverageAndAPI_DB(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	// Create two isolated test users (A with 2 profiles, B with 0 tracks).
	var userAID, userBID, profA1, profA2, profB1 string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text;`, "disc_test_a_"+suffix).Scan(&userAID); err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text;`, "disc_test_b_"+suffix).Scan(&userBID); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'p1') RETURNING profile_id::text;`, userAID).Scan(&profA1); err != nil {
		t.Fatalf("insert profA1: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'p2') RETURNING profile_id::text;`, userAID).Scan(&profA2); err != nil {
		t.Fatalf("insert profA2: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'pb') RETURNING profile_id::text;`, userBID).Scan(&profB1); err != nil {
		t.Fatalf("insert profB1: %v", err)
	}

	// Create isolated synthetic admin hierarchy + street + 3 edges in Antarctica (no collision with Pomorskie).
	var commID, locWithDistID, locNoDistID, dist1ID, dist2ID, streetID, streetNoDistID int64
	var edge1ID, edge2ID, edgeGrazeID int64

	t.Cleanup(func() {
		cCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_road_edges WHERE edge_id = ANY($1::bigint[]);`, []int64{edge1ID, edge2ID, edgeGrazeID})
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_streets WHERE street_id = ANY($1::bigint[]);`, []int64{streetID, streetNoDistID})
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_admin_units WHERE unit_id = ANY($1::bigint[]);`, []int64{dist1ID, dist2ID, locWithDistID, locNoDistID, commID})
		_, _ = pool.Exec(cCtx, `DELETE FROM users WHERE user_id = ANY($1::uuid[]);`, []string{userAID, userBID})
	})

	mustInsertUnit := func(key, level string, order int, name, norm string, parentID *int64, childCnt, streetCnt int, totalLen float64) int64 {
		var id int64
		err := pool.QueryRow(ctx, `
			INSERT INTO osm_admin_units (
				unit_key, osm_type, level, level_order, name, name_normalized, parent_id,
				is_synthetic, has_full_osm_data, total_length_m, total_edges_count, total_streets_count, child_units_count,
				centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat
			) VALUES ($1, 'synthetic', $2, $3, $4, $5, $6, FALSE, TRUE, $7, 1, $8, $9, 10.0, -70.0, 9.99, -70.01, 10.01, -69.99)
			RETURNING unit_id;
		`, key, level, order, name, norm, parentID, totalLen, streetCnt, childCnt).Scan(&id)
		if err != nil {
			t.Fatalf("insert unit %s: %v", key, err)
		}
		return id
	}

	commID = mustInsertUnit("test_comm_"+suffix, "commune", 6, "TestGmina_"+suffix, "testgmina_"+suffix, nil, 2, 2, 250.0)
	locWithDistID = mustInsertUnit("test_loc1_"+suffix, "locality", 7, "TestMiasto_"+suffix, "testmiasto_"+suffix, &commID, 2, 1, 200.0)
	locNoDistID = mustInsertUnit("test_loc2_"+suffix, "locality", 7, "TestWieś_"+suffix, "testwies_"+suffix, &commID, 0, 1, 50.0)
	dist1ID = mustInsertUnit("test_dist1_"+suffix, "district", 8, "TestDzielnicaA_"+suffix, "testdzielnicaa_"+suffix, &locWithDistID, 0, 1, 100.0)
	dist2ID = mustInsertUnit("test_dist2_"+suffix, "district", 8, "TestDzielnicaB_"+suffix, "testdzielnicab_"+suffix, &locWithDistID, 0, 1, 100.0)

	if _, err := pool.Exec(ctx, `UPDATE osm_admin_units SET commune_id = $1 WHERE unit_id = ANY($2::bigint[]);`, commID, []int64{locWithDistID, locNoDistID, dist1ID, dist2ID}); err != nil {
		t.Fatalf("update commune_id: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE osm_admin_units SET locality_id = $1 WHERE unit_id = ANY($2::bigint[]);`, locWithDistID, []int64{dist1ID, dist2ID}); err != nil {
		t.Fatalf("update locality_id: %v", err)
	}

	// Edge 1 (100m along lon 10.0000..10.00263 at lat -70.00) in dist1; Edge 2 (100m continuing east) in dist2.
	// EdgeGraze (50m north-south at lon 10.0050) in locNoDist.
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (900001, 1, 2, 'residential', $1, 100.0, 50, 7.2, ST_GeomFromText('LINESTRING(10.0000 -70.0000, 10.00263 -70.0000)', 4326))
		RETURNING edge_id;
	`, "Aleja Testowa "+suffix).Scan(&edge1ID); err != nil {
		t.Fatalf("insert edge1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (900002, 2, 3, 'residential', $1, 100.0, 50, 7.2, ST_GeomFromText('LINESTRING(10.00263 -70.0000, 10.00526 -70.0000)', 4326))
		RETURNING edge_id;
	`, "Aleja Testowa "+suffix).Scan(&edge2ID); err != nil {
		t.Fatalf("insert edge2: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (900003, 4, 5, 'residential', $1, 50.0, 50, 3.6, ST_GeomFromText('LINESTRING(10.0100 -70.0000, 10.0100 -69.99955)', 4326))
		RETURNING edge_id;
	`, "Boczna Testowa "+suffix).Scan(&edgeGrazeID); err != nil {
		t.Fatalf("insert edgeGraze: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_streets (street_key, name, name_normalized, commune_id, locality_id, parent_unit_id, total_length_m, segments_count, centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat)
		VALUES ($1, $2, $3, $4, $5, $5, 200.0, 2, 10.0026, -70.0, 10.0, -70.0, 10.00526, -70.0)
		RETURNING street_id;
	`, "test_st1_"+suffix, "Aleja Testowa "+suffix, "aleja testowa "+suffix, commID, locWithDistID).Scan(&streetID); err != nil {
		t.Fatalf("insert street1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_streets (street_key, name, name_normalized, commune_id, locality_id, parent_unit_id, total_length_m, segments_count, centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat)
		VALUES ($1, $2, $3, $4, $5, $5, 50.0, 1, 10.01, -69.9997, 10.01, -70.0, 10.01, -69.99955)
		RETURNING street_id;
	`, "test_st2_"+suffix, "Boczna Testowa "+suffix, "boczna testowa "+suffix, commID, locNoDistID).Scan(&streetNoDistID); err != nil {
		t.Fatalf("insert street2: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO osm_road_edge_admin (edge_id, commune_id, locality_id, district_id, street_id) VALUES
		($1, $4, $5, $6, $8),
		($2, $4, $5, $7, $8),
		($3, $4, $9, NULL, $10);
	`, edge1ID, edge2ID, edgeGrazeID, commID, locWithDistID, dist1ID, dist2ID, streetID, locNoDistID, streetNoDistID); err != nil {
		t.Fatalf("insert osm_road_edge_admin: %v", err)
	}

	// Profile A1: covers edge1 partially (~60m via segment) + grazes edgeGraze slightly (<5m).
	// Profile A2: covers edge1 fully (100m) -> multi-profile MAX must yield 100m, NOT 160m!
	// For edgeGraze (lon=10.0100, lat=-70.0000..-69.99955): a point 20m away laterally (at lon=10.01053, lat=-69.99977)
	// has 22m buffer chord ~ 2*sqrt(22^2 - 20^2) ~= 18m; let's put point at ~21.8m away so chord < 5m!
	// Wait: at lat=-70, cos(-70)=0.34202, 1 deg lon ~= 38.07 km. 21.85m east = 0.000574 deg lon.
	// Chord = 2*sqrt(22^2 - 21.85^2) ~= 5.1m -> use 21.92m = 0.000576 deg lon -> chord ~= 3.7m (<5m and <25% of 50m=12.5m)!
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, geom_line) VALUES
		($1::uuid, NOW() - INTERVAL '10 seconds', ST_SetSRID(ST_MakePoint(10.0000, -70.0000), 4326), ST_SetSRID(ST_MakePoint(10.0000, -70.0000), 4326), ST_GeomFromText('LINESTRING(10.0000 -70.0000, 10.0008 -70.0000)', 4326)),
		($1::uuid, NOW() - INTERVAL '5 seconds', ST_SetSRID(ST_MakePoint(10.010576, -69.99977), 4326), ST_SetSRID(ST_MakePoint(10.010576, -69.99977), 4326), NULL),
		($2::uuid, NOW() - INTERVAL '3 seconds', ST_SetSRID(ST_MakePoint(10.0000, -70.0000), 4326), ST_SetSRID(ST_MakePoint(10.0000, -70.0000), 4326), ST_GeomFromText('LINESTRING(10.0000 -70.0000, 10.0008 -70.0000)', 4326)),
		($2::uuid, NOW() - INTERVAL '2 seconds', ST_SetSRID(ST_MakePoint(10.0008, -70.0000), 4326), ST_SetSRID(ST_MakePoint(10.0016, -70.0000), 4326), ST_GeomFromText('LINESTRING(10.0008 -70.0000, 10.0016 -70.0000)', 4326)),
		($2::uuid, NOW() - INTERVAL '1 second', ST_SetSRID(ST_MakePoint(10.0020, -70.0000), 4326), ST_SetSRID(ST_MakePoint(10.0020, -70.0000), 4326), ST_GeomFromText('LINESTRING(10.0016 -70.0000, 10.0020 -70.0000)', 4326));
	`, profA1, profA2); err != nil {
		t.Fatalf("insert epochs: %v", err)
	}

	// Test concurrent RebuildProfileCoverage (singleflight + advisory lock).
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := RebuildProfileCoverage(ctx, pool, profA1); err != nil {
				t.Errorf("concurrent RebuildProfileCoverage: %v", err)
			}
		}()
	}
	wg.Wait()

	svc := NewService(pool, "osm_data/pomorskie.osm.pbf")
	reqAs := func(userID, method, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: userID, Username: "test"}))
		rec := httptest.NewRecorder()
		switch {
		case target == "/api/discovery/overview" || len(target) >= 23 && target[:23] == "/api/discovery/overview":
			svc.HandleOverview(rec, req)
		case len(target) >= 20 && target[:20] == "/api/discovery/units":
			svc.HandleUnits(rec, req)
		case len(target) >= 21 && target[:21] == "/api/discovery/search":
			svc.HandleSearch(rec, req)
		case len(target) >= 30 && target[:30] == "/api/discovery/export-segments":
			svc.HandleExportVisitedSegments(rec, req)
		case len(target) >= 22 && target[:22] == "/api/discovery/refresh":
			svc.HandleRefresh(rec, req)
		}
		return rec
	}

	// 1. Overview for User A vs User B (strict isolation).
	recA := reqAs(userAID, http.MethodGet, "/api/discovery/overview")
	if recA.Code != http.StatusOK {
		t.Fatalf("overview userA = %d: %s", recA.Code, recA.Body.String())
	}
	var ovA OverviewResponse
	if err := json.Unmarshal(recA.Body.Bytes(), &ovA); err != nil {
		t.Fatalf("decode ovA: %v", err)
	}
	if len(ovA.Levels) != 9 {
		t.Fatalf("expected 9 levels in overview, got %d", len(ovA.Levels))
	}
	for i, lvl := range ovA.Levels {
		if lvl.LevelOrder != i+1 {
			t.Errorf("overview level[%d] order = %d, want %d", i, lvl.LevelOrder, i+1)
		}
	}

	recB := reqAs(userBID, http.MethodGet, "/api/discovery/overview")
	if recB.Code != http.StatusOK {
		t.Fatalf("overview userB = %d: %s", recB.Code, recB.Body.String())
	}
	var ovB OverviewResponse
	_ = json.Unmarshal(recB.Body.Bytes(), &ovB)
	for _, lvl := range ovB.Levels {
		if lvl.CoveredLengthM != 0 || lvl.CoveragePercent != 0 || lvl.VisitedUnits != 0 {
			t.Errorf("userB leaked coverage on level %s: %+v", lvl.Level, lvl)
		}
	}

	// User A trying to query User B's profile_id -> 404!
	recLeak := reqAs(userAID, http.MethodGet, "/api/discovery/overview?profile_id="+profB1)
	if recLeak.Code != http.StatusNotFound {
		t.Errorf("cross-user profile_id status = %d, want 404", recLeak.Code)
	}

	// 2. Noise gate verification: edgeGraze must NOT be persisted for profA1.
	var grazeCnt int64
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM profile_road_coverage WHERE profile_id = $1::uuid AND edge_id = $2;`, profA1, edgeGrazeID).Scan(&grazeCnt)
	if grazeCnt != 0 {
		t.Errorf("expected edgeGraze to be filtered by noise gate, found %d rows", grazeCnt)
	}

	// 3. Multi-profile MAX verification & visited_only vs summary invariant on districts of locWithDistID.
	recDists := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/units?level=district&parent_id=%d&visited_only=true", locWithDistID))
	if recDists.Code != http.StatusOK {
		t.Fatalf("units district = %d: %s", recDists.Code, recDists.Body.String())
	}
	var uDists UnitsResponse
	_ = json.Unmarshal(recDists.Body.Bytes(), &uDists)
	if uDists.Summary.TotalUnits != 2 || uDists.Summary.VisitedUnits != 1 {
		t.Errorf("district summary = %+v, want TotalUnits=2 VisitedUnits=1", uDists.Summary)
	}
	if uDists.Total != 1 || len(uDists.Items) != 1 {
		t.Fatalf("district visited_only filtered = total=%d len=%d, want 1", uDists.Total, len(uDists.Items))
	}
	if uDists.Items[0].CoveredLengthM > 100.0 || uDists.Items[0].CoveredLengthM < 90.0 {
		t.Errorf("expected dist1 covered length ~100m (multi-profile MAX), got %v", uDists.Items[0].CoveredLengthM)
	}
	if uDists.Items[0].CoveragePercent < 0 || uDists.Items[0].CoveragePercent > 100 {
		t.Errorf("coverage_percent out of bounds: %v", uDists.Items[0].CoveragePercent)
	}

	// 4. District-scoped street query vs locality-scoped street query.
	recStDist := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/units?level=street&parent_id=%d", dist1ID))
	if recStDist.Code != http.StatusOK {
		t.Fatalf("district streets = %d: %s", recStDist.Code, recStDist.Body.String())
	}
	var stDist UnitsResponse
	_ = json.Unmarshal(recStDist.Body.Bytes(), &stDist)
	if len(stDist.Items) != 1 || stDist.Items[0].TotalLengthM != 100.0 {
		t.Errorf("district-scoped street total_length_m = %+v, want 1 item with 100.0m", stDist.Items)
	}

	recStLoc := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/units?level=street&parent_id=%d", locWithDistID))
	if recStLoc.Code != http.StatusOK {
		t.Fatalf("locality streets = %d: %s", recStLoc.Code, recStLoc.Body.String())
	}
	var stLoc UnitsResponse
	_ = json.Unmarshal(recStLoc.Body.Bytes(), &stLoc)
	if len(stLoc.Items) != 1 || stLoc.Items[0].TotalLengthM != 200.0 {
		t.Errorf("locality-scoped canonical street = %+v, want 1 item with 200.0m", stLoc.Items)
	}

	// 5. District-less locality fallback_street_available & empty_reason.
	recNoDist := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/units?level=district&parent_id=%d", locNoDistID))
	if recNoDist.Code != http.StatusOK {
		t.Fatalf("districtless locality = %d: %s", recNoDist.Code, recNoDist.Body.String())
	}
	var noDist UnitsResponse
	_ = json.Unmarshal(recNoDist.Body.Bytes(), &noDist)
	if !noDist.FallbackStreetAvailable || noDist.EmptyReason == nil || *noDist.EmptyReason != "no_districts_in_locality" {
		t.Errorf("expected fallback_street_available=true & empty_reason=no_districts_in_locality, got %+v", noDist)
	}

	// 6. Parent level >= requested level -> 400; unknown parent -> 404.
	if recBad := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/units?level=county&parent_id=%d", locWithDistID)); recBad.Code != http.StatusBadRequest {
		t.Errorf("upward drill status = %d, want 400", recBad.Code)
	}
	if recMiss := reqAs(userAID, http.MethodGet, "/api/discovery/units?level=street&parent_id=9999999999"); recMiss.Code != http.StatusNotFound {
		t.Errorf("missing parent status = %d, want 404", recMiss.Code)
	}

	// 7. Search with Polish diacritics folded.
	recSearch := reqAs(userAID, http.MethodGet, "/api/discovery/search?q=TestWies_"+suffix)
	if recSearch.Code != http.StatusOK {
		t.Fatalf("search status = %d: %s", recSearch.Code, recSearch.Body.String())
	}
	var sRes SearchResponse
	_ = json.Unmarshal(recSearch.Body.Bytes(), &sRes)
	if sRes.Total < 1 || len(sRes.Items) < 1 || sRes.Items[0].UnitID == nil || *sRes.Items[0].UnitID != locNoDistID {
		t.Errorf("search foldPolish failed: %+v", sRes)
	}

	// 8. Dirty invalidation & synchronous refresh.
	if err := MarkProfileCoverageDirty(ctx, pool, profA1); err != nil {
		t.Fatalf("MarkProfileCoverageDirty: %v", err)
	}
	var isDirty bool
	_ = pool.QueryRow(ctx, `SELECT is_dirty FROM profile_discovery_sync WHERE profile_id = $1::uuid;`, profA1).Scan(&isDirty)
	if !isDirty {
		t.Errorf("expected profA1 is_dirty = true after MarkProfileCoverageDirty")
	}
	recRef := reqAs(userAID, http.MethodPost, "/api/discovery/refresh")
	if recRef.Code != http.StatusOK {
		t.Fatalf("refresh status = %d: %s", recRef.Code, recRef.Body.String())
	}
	var refResp RefreshResponse
	_ = json.Unmarshal(recRef.Body.Bytes(), &refResp)
	if refResp.Status != "ok" || refResp.RefreshedProfiles != 2 {
		t.Errorf("refresh response = %+v, want status=ok refreshed_profiles=2", refResp)
	}
	_ = pool.QueryRow(ctx, `SELECT is_dirty FROM profile_discovery_sync WHERE profile_id = $1::uuid;`, profA1).Scan(&isDirty)
	if isDirty {
		t.Errorf("expected profA1 is_dirty = false after refresh")
	}

	if err := MarkUserCoverageDirty(ctx, pool, userAID); err != nil {
		t.Fatalf("MarkUserCoverageDirty: %v", err)
	}
	_ = pool.QueryRow(ctx, `SELECT is_dirty FROM profile_discovery_sync WHERE profile_id = $1::uuid;`, profA2).Scan(&isDirty)
	if !isDirty {
		t.Errorf("expected profA2 is_dirty = true after MarkUserCoverageDirty")
	}

	// 9. Visited OSM segments export (csv, json, geojson, unit_id scope, user isolation).
	recExpCSV := reqAs(userAID, http.MethodGet, "/api/discovery/export-segments?format=csv")
	if recExpCSV.Code != http.StatusOK {
		t.Fatalf("export csv status = %d: %s", recExpCSV.Code, recExpCSV.Body.String())
	}
	csvRows, err := csv.NewReader(strings.NewReader(recExpCSV.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse export csv: %v", err)
	}
	if len(csvRows) != 2 {
		t.Fatalf("expected 1 header + 1 visited edge in CSV for userA, got %d rows: %v", len(csvRows), csvRows)
	}
	if csvRows[1][0] != fmt.Sprintf("%d", edge1ID) {
		t.Errorf("CSV first data edge_id = %s, want %d", csvRows[1][0], edge1ID)
	}

	recExpJSON := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/export-segments?format=json&unit_id=%d", dist1ID))
	if recExpJSON.Code != http.StatusOK {
		t.Fatalf("export json status = %d: %s", recExpJSON.Code, recExpJSON.Body.String())
	}
	var jsonOut struct {
		Profile  string                     `json:"profile"`
		Segments []VisitedSegmentExportItem `json:"segments"`
	}
	if err := json.Unmarshal(recExpJSON.Body.Bytes(), &jsonOut); err != nil {
		t.Fatalf("unmarshal export json: %v", err)
	}
	if len(jsonOut.Segments) != 1 || jsonOut.Segments[0].EdgeID != edge1ID {
		t.Errorf("unit-scoped export json = %+v, want 1 segment with edge_id=%d", jsonOut.Segments, edge1ID)
	}

	recExpEmptyScope := reqAs(userAID, http.MethodGet, fmt.Sprintf("/api/discovery/export-segments?format=json&unit_id=%d", dist2ID))
	if recExpEmptyScope.Code != http.StatusOK {
		t.Fatalf("export empty unit scope status = %d", recExpEmptyScope.Code)
	}
	var emptyScopeOut struct {
		Segments []VisitedSegmentExportItem `json:"segments"`
	}
	_ = json.Unmarshal(recExpEmptyScope.Body.Bytes(), &emptyScopeOut)
	if len(emptyScopeOut.Segments) != 0 {
		t.Errorf("dist2ID unit scope should have 0 visited segments, got %d", len(emptyScopeOut.Segments))
	}

	recExpGeo := reqAs(userAID, http.MethodGet, "/api/discovery/export-segments?format=geojson")
	if recExpGeo.Code != http.StatusOK {
		t.Fatalf("export geojson status = %d: %s", recExpGeo.Code, recExpGeo.Body.String())
	}
	var geoOut struct {
		Type     string `json:"type"`
		Features []struct {
			Type       string                   `json:"type"`
			Properties VisitedSegmentExportItem `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(recExpGeo.Body.Bytes(), &geoOut); err != nil {
		t.Fatalf("unmarshal export geojson: %v", err)
	}
	if geoOut.Type != "FeatureCollection" || len(geoOut.Features) != 1 || geoOut.Features[0].Properties.EdgeID != edge1ID {
		t.Errorf("export geojson = type=%s len=%d features=%+v, want FeatureCollection len=1 edge1ID=%d", geoOut.Type, len(geoOut.Features), geoOut.Features, edge1ID)
	}

	recExpB := reqAs(userBID, http.MethodGet, "/api/discovery/export-segments?format=json")
	if recExpB.Code != http.StatusOK {
		t.Fatalf("export userB status = %d", recExpB.Code)
	}
	var jsonOutB struct {
		Segments []VisitedSegmentExportItem `json:"segments"`
	}
	_ = json.Unmarshal(recExpB.Body.Bytes(), &jsonOutB)
	if len(jsonOutB.Segments) != 0 {
		t.Errorf("userB export must contain 0 segments, got %d", len(jsonOutB.Segments))
	}
}

func TestDiscoveryMultiProfileUserRoadCoverageSync_DB(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("mp_%d", time.Now().UnixNano())

	var userAID, userBID, profA1, profA2, profB1 string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text;`, "disc_"+suffix+"_a").Scan(&userAID); err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text;`, "disc_"+suffix+"_b").Scan(&userBID); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'p1') RETURNING profile_id::text;`, userAID).Scan(&profA1); err != nil {
		t.Fatalf("insert profA1: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'p2') RETURNING profile_id::text;`, userAID).Scan(&profA2); err != nil {
		t.Fatalf("insert profA2: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'pb') RETURNING profile_id::text;`, userBID).Scan(&profB1); err != nil {
		t.Fatalf("insert profB1: %v", err)
	}

	var commID, streetID, edge1ID, edge2ID int64
	t.Cleanup(func() {
		cCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_road_edges WHERE edge_id = ANY($1::bigint[]);`, []int64{edge1ID, edge2ID})
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_streets WHERE street_id = $1;`, streetID)
		_, _ = pool.Exec(cCtx, `DELETE FROM osm_admin_units WHERE unit_id = $1;`, commID)
		_, _ = pool.Exec(cCtx, `DELETE FROM users WHERE user_id = ANY($1::uuid[]);`, []string{userAID, userBID})
	})

	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_admin_units (
			unit_key, osm_type, level, level_order, name, name_normalized, parent_id,
			is_synthetic, has_full_osm_data, total_length_m, total_edges_count, total_streets_count, child_units_count
		) VALUES ($1, 'synthetic', 'commune', 6, $2, $2, NULL, FALSE, TRUE, 200.0, 2, 1, 0)
		RETURNING unit_id;
	`, "mp_comm_"+suffix, "mpcomm_"+suffix).Scan(&commID); err != nil {
		t.Fatalf("insert comm: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (910001, 10, 11, 'residential', $1, 100.0, 50, 7.2, ST_GeomFromText('LINESTRING(11.0000 -70.0000, 11.00263 -70.0000)', 4326))
		RETURNING edge_id;
	`, "Ul. Multi "+suffix).Scan(&edge1ID); err != nil {
		t.Fatalf("insert edge1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (910002, 11, 12, 'residential', $1, 100.0, 50, 7.2, ST_GeomFromText('LINESTRING(11.00263 -70.0000, 11.00526 -70.0000)', 4326))
		RETURNING edge_id;
	`, "Ul. Multi "+suffix).Scan(&edge2ID); err != nil {
		t.Fatalf("insert edge2: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO osm_streets (street_key, name, name_normalized, commune_id, parent_unit_id, total_length_m, segments_count)
		VALUES ($1, $2, $3, $4, $4, 200.0, 2)
		RETURNING street_id;
	`, "mp_st_"+suffix, "Ul. Multi "+suffix, "ul. multi "+suffix, commID).Scan(&streetID); err != nil {
		t.Fatalf("insert street: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO osm_road_edge_admin (edge_id, commune_id, street_id) VALUES ($1, $3, $4), ($2, $3, $4);
	`, edge1ID, edge2ID, commID, streetID); err != nil {
		t.Fatalf("insert edge admin: %v", err)
	}

	// Prof A1 covers edge1 (~98m); Prof B1 (other user) has epochs on edge2.
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, geom_line) VALUES
		($1::uuid, NOW() - INTERVAL '23 seconds', ST_SetSRID(ST_MakePoint(11.0000, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0000, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0000 -70.0000, 11.0008 -70.0000)', 4326)),
		($1::uuid, NOW() - INTERVAL '22 seconds', ST_SetSRID(ST_MakePoint(11.0008, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0016, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0008 -70.0000, 11.0016 -70.0000)', 4326)),
		($1::uuid, NOW() - INTERVAL '21 seconds', ST_SetSRID(ST_MakePoint(11.0020, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0020, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0016 -70.0000, 11.0020 -70.0000)', 4326)),
		($2::uuid, NOW() - INTERVAL '15 seconds', ST_SetSRID(ST_MakePoint(11.00263, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.00263, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.00263 -70.0000, 11.0034 -70.0000)', 4326)),
		($2::uuid, NOW() - INTERVAL '14 seconds', ST_SetSRID(ST_MakePoint(11.0046, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0046, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0034 -70.0000, 11.0046 -70.0000)', 4326));
	`, profA1, profB1); err != nil {
		t.Fatalf("insert initial epochs: %v", err)
	}

	svc := NewService(pool, "")
	callUnits := func(userID, scope string) UnitsResponse {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/discovery/units?level=commune&q=%s&profile_id=%s", "mpcomm_"+suffix, scope), nil)
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: userID, Username: "u"}))
		rec := httptest.NewRecorder()
		svc.HandleUnits(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HandleUnits(%s) = %d: %s", scope, rec.Code, rec.Body.String())
		}
		var resp UnitsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode units: %v", err)
		}
		return resp
	}

	// Verify initial all-profile coverage reflects only profA1 (~100m), completely isolated from userB (~100m on edge2).
	uAll1 := callUnits(userAID, "all")
	if len(uAll1.Items) != 1 || uAll1.Items[0].CoveredLengthM < 90 || uAll1.Items[0].CoveredLengthM > 100.5 {
		t.Fatalf("expected userA initial all-profile coverage ~100m, got %+v", uAll1.Items)
	}

	// Insert epochs directly via SQL on profA2 covering edge2 -> DB trigger must mark user_discovery_sync dirty!
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, geom_line) VALUES
		($1::uuid, NOW() - INTERVAL '10 seconds', ST_SetSRID(ST_MakePoint(11.00263, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.00263, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.00263 -70.0000, 11.0034 -70.0000)', 4326)),
		($1::uuid, NOW() - INTERVAL '9 seconds', ST_SetSRID(ST_MakePoint(11.0034, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0042, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0034 -70.0000, 11.0042 -70.0000)', 4326)),
		($1::uuid, NOW() - INTERVAL '8 seconds', ST_SetSRID(ST_MakePoint(11.0046, -70.0000), 4326), ST_SetSRID(ST_MakePoint(11.0046, -70.0000), 4326), ST_GeomFromText('LINESTRING(11.0042 -70.0000, 11.0046 -70.0000)', 4326));
	`, profA2); err != nil {
		t.Fatalf("insert profA2 epochs: %v", err)
	}
	var userDirty bool
	if err := pool.QueryRow(ctx, `SELECT is_dirty FROM user_discovery_sync WHERE user_id = $1::uuid;`, userAID).Scan(&userDirty); err != nil || !userDirty {
		t.Fatalf("expected trigger to set user_discovery_sync.is_dirty=true after epoch insert, err=%v dirty=%v", err, userDirty)
	}

	uAll2 := callUnits(userAID, "all")
	if len(uAll2.Items) != 1 || uAll2.Items[0].CoveredLengthM < 190 || uAll2.Items[0].CoveredLengthM > 200.5 {
		t.Fatalf("expected userA all-profile coverage ~200m after profA2 insert, got %+v", uAll2.Items)
	}
	// Verify equivalence with raw MAX(covered_m) union over profile_road_coverage.
	var expectedUnionM float64
	_ = pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(m), 0) FROM (
			SELECT MAX(prc.covered_m) AS m
			FROM profile_road_coverage prc
			JOIN profiles p ON p.profile_id = prc.profile_id
			WHERE p.user_id = $1::uuid
			GROUP BY prc.edge_id
		) q;
	`, userAID).Scan(&expectedUnionM)
	if math.Abs(uAll2.Items[0].CoveredLengthM-RoundMetric(expectedUnionM)) > 0.2 {
		t.Fatalf("all-profile mismatch: got %v, want %v", uAll2.Items[0].CoveredLengthM, RoundMetric(expectedUnionM))
	}

	// Delete profA2 directly -> trigger on profiles must invalidate user_discovery_sync, shrinking all-profile back to ~100m.
	if _, err := pool.Exec(ctx, `DELETE FROM profiles WHERE profile_id = $1::uuid;`, profA2); err != nil {
		t.Fatalf("delete profA2: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT is_dirty FROM user_discovery_sync WHERE user_id = $1::uuid;`, userAID).Scan(&userDirty); err != nil || !userDirty {
		t.Fatalf("expected trigger to set user_discovery_sync.is_dirty=true after profile delete, err=%v dirty=%v", err, userDirty)
	}
	uAll3 := callUnits(userAID, "all")
	if len(uAll3.Items) != 1 || uAll3.Items[0].CoveredLengthM < 90 || uAll3.Items[0].CoveredLengthM > 100.5 {
		t.Fatalf("expected userA all-profile coverage ~100m after profA2 delete, got %+v", uAll3.Items)
	}

	// Verify strict user isolation in user_road_coverage (userA has 1 row: edge1ID; userB still untouched with 0 user_road_coverage rows until queried).
	var userACovRows, userBCovRows int64
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_road_coverage WHERE user_id = $1::uuid;`, userAID).Scan(&userACovRows)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_road_coverage WHERE user_id = $1::uuid;`, userBID).Scan(&userBCovRows)
	if userACovRows != 1 || userBCovRows != 0 {
		t.Fatalf("isolation check: userACovRows=%d (want 1), userBCovRows=%d (want 0)", userACovRows, userBCovRows)
	}
}
