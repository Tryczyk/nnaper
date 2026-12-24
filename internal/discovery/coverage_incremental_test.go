package discovery

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"nnaper/internal/testdb"
)

// Po każdej zmianie śladu przeliczenie przyrostowe musi dać to samo, co liczenie od zera.
func TestIncrementalCoverageEqualsFullRebuild_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var user, prof string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("inc_%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user).Scan(&prof); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user)
		_, _ = pool.Exec(context.Background(), `DELETE FROM osm_road_edges WHERE osm_way_id = 910001`)
	})

	// Siatka ulic ok. 6 x 6 km koło 30°E, -54°N (poza danymi innych testów) i jedna długa ukośna droga.
	exec(`
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		SELECT 910001, 1, 2, 'residential', '', ST_Length(g::geography), 50, 10, g
		FROM (
			SELECT ST_SetSRID(ST_MakeLine(ST_MakePoint(30 + i * 0.004, -54 + j * 0.003), ST_MakePoint(30 + (i + 1) * 0.004, -54 + j * 0.003)), 4326) AS g FROM generate_series(0, 20) i, generate_series(0, 20) j
			UNION ALL
			SELECT ST_SetSRID(ST_MakeLine(ST_MakePoint(30 + i * 0.004, -54 + j * 0.003), ST_MakePoint(30 + i * 0.004, -54 + (j + 1) * 0.003)), 4326) FROM generate_series(0, 20) i, generate_series(0, 20) j
			UNION ALL
			SELECT ST_SetSRID(ST_MakeLine(ST_MakePoint(30.0005, -53.9995), ST_MakePoint(30.08, -53.94)), 4326)
		) x`)

	rng := rand.New(rand.NewSource(1))
	base := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	ride := 0
	addRide := func() {
		ride++
		horizontal := rng.Intn(2) == 0
		line, start := rng.Intn(20), rng.Float64()*0.03
		noise := (rng.Float64() - 0.5) * 0.0004
		lon0, lat0, dLon, dLat := 30+start, -54+float64(line)*0.003+noise, 0.0007, 0.0
		if !horizontal {
			lon0, lat0, dLon, dLat = 30+float64(line)*0.004+noise, -54+start, 0.0, 0.0005
		}
		exec(`
			INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, geom_line)
			SELECT $1::uuid, $2::timestamptz + k * INTERVAL '3 seconds', p, p,
			       CASE WHEN k % 3 > 0 THEN ST_SetSRID(ST_MakeLine(p, ST_Translate(p, $5::float8, $6::float8)), 4326) END
			FROM (SELECT k, ST_SetSRID(ST_MakePoint($3::float8 + k * $5::float8, $4::float8 + k * $6::float8), 4326) AS p FROM generate_series(0, 40) k) x
		`, prof, base.Add(time.Duration(ride)*time.Hour), lon0, lat0, dLon, dLat)
	}
	coverage := func() map[int64]float64 {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT edge_id, covered_m FROM profile_road_coverage WHERE profile_id = $1::uuid`, prof)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[int64]float64{}
		for rows.Next() {
			var id int64
			var m float64
			if err := rows.Scan(&id, &m); err != nil {
				t.Fatal(err)
			}
			out[id] = m
		}
		return out
	}

	for i := 0; i < 12; i++ {
		addRide()
	}
	if err := UpdateProfileCoverage(ctx, pool, prof); err != nil { // pierwszy raz: od zera
		t.Fatal(err)
	}

	hour := func(n int) (time.Time, time.Time) {
		a := base.Add(time.Duration(n) * time.Hour)
		return a, a.Add(time.Hour)
	}
	steps := []struct {
		name string
		run  func()
	}{
		{"new rides", func() { addRide(); addRide() }},
		{"deleted ride", func() {
			a, b := hour(3)
			exec(`DELETE FROM epochs WHERE profile_id = $1::uuid AND timestamp >= $2 AND timestamp < $3`, prof, a, b)
		}},
		{"moved ride", func() {
			a, b := hour(5)
			exec(`UPDATE epochs SET geom_snapped = ST_Translate(geom_snapped, 0.004, 0.003), geom_line = ST_Translate(geom_line, 0.004, 0.003) WHERE profile_id = $1::uuid AND timestamp >= $2 AND timestamp < $3`, prof, a, b)
		}},
		{"nothing changed", func() {
			exec(`UPDATE profile_discovery_sync SET is_dirty = TRUE, sync_version = sync_version + 1 WHERE profile_id = $1::uuid`, prof)
		}},
		{"everything deleted", func() { exec(`DELETE FROM epochs WHERE profile_id = $1::uuid`, prof) }},
	}
	for _, step := range steps {
		before := coverage()
		step.run()
		// Znacznik na wierszu spoza zmian: zniknąłby przy pełnym przeliczeniu.
		if err := UpdateProfileCoverage(ctx, pool, prof); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		got := coverage()
		var dirty bool
		var left int
		if err := pool.QueryRow(ctx, `SELECT is_dirty, (SELECT COUNT(*) FROM profile_coverage_deltas WHERE profile_id = $1::uuid) FROM profile_discovery_sync WHERE profile_id = $1::uuid`, prof).Scan(&dirty, &left); err != nil {
			t.Fatal(err)
		}
		if dirty || left != 0 {
			t.Fatalf("%s: dirty=%t deltas=%d", step.name, dirty, left)
		}
		if err := RebuildProfileCoverage(ctx, pool, prof); err != nil {
			t.Fatal(err)
		}
		want := coverage()
		if len(got) != len(want) {
			t.Fatalf("%s: %d edges, full rebuild %d (before %d)", step.name, len(got), len(want), len(before))
		}
		for id, m := range want {
			if math.Abs(got[id]-m) > 0.01 {
				t.Fatalf("%s: edge %d = %.3f m, full rebuild %.3f m", step.name, id, got[id], m)
			}
		}
		t.Logf("%s: %d -> %d edges", step.name, len(before), len(got))
	}
}

// Zwykła zmiana śladu nie może uruchamiać liczenia od zera.
func TestIncrementalCoverageLeavesOtherRoadsAlone_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	var user, prof string
	var near, far int64
	scan := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	scan(&user, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("incf_%d", time.Now().UnixNano()))
	scan(&prof, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user)
		_, _ = pool.Exec(context.Background(), `DELETE FROM osm_road_edges WHERE osm_way_id = 910002`)
	})
	const edge = `INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (910002, 1, 2, 'residential', '', 130, 50, 10, ST_SetSRID(ST_MakeLine(ST_MakePoint($1::float8, -55), ST_MakePoint($1::float8 + 0.002, -55)), 4326)) RETURNING edge_id`
	scan(&near, edge, 31.0)
	scan(&far, edge, 31.5)
	point := func(lon float64, at string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO epochs (profile_id, timestamp, geom) VALUES ($1::uuid, $2::timestamptz, ST_SetSRID(ST_MakePoint($3, -55), 4326))`, prof, at, lon); err != nil {
			t.Fatal(err)
		}
	}
	point(31.501, "2026-05-01T10:00:00Z")
	if err := UpdateProfileCoverage(ctx, pool, prof); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE profile_road_coverage SET covered_m = 7 WHERE profile_id = $1::uuid AND edge_id = $2`, prof, far); err != nil {
		t.Fatal(err)
	}
	point(31.001, "2026-05-01T11:00:00Z")
	if err := UpdateProfileCoverage(ctx, pool, prof); err != nil {
		t.Fatal(err)
	}
	var nearM, farM float64
	scan(&nearM, `SELECT covered_m FROM profile_road_coverage WHERE profile_id = $1::uuid AND edge_id = $2`, prof, near)
	scan(&farM, `SELECT covered_m FROM profile_road_coverage WHERE profile_id = $1::uuid AND edge_id = $2`, prof, far)
	if nearM < 30 || farM != 7 {
		t.Fatalf("near=%.1f far=%.1f, want near > 30 and far untouched (7)", nearM, farM)
	}
	if err := RebuildProfileCoverage(ctx, pool, prof); err != nil {
		t.Fatal(err)
	}
	scan(&farM, `SELECT covered_m FROM profile_road_coverage WHERE profile_id = $1::uuid AND edge_id = $2`, prof, far)
	if farM < 30 {
		t.Fatalf("full rebuild did not repair the far road: %.1f", farM)
	}
}
