package badges

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nnaper/internal/auth"
	"nnaper/internal/testdb"
)

func TestStreak(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }
	any := func(day) bool { return true }
	// Zmiana czasu 29 marca nie może przerwać serii.
	days := []day{{Date: at(1)}, {Date: at(2)}, {Date: at(3)}, {Date: at(28)}, {Date: at(29)}, {Date: at(30)}, {Date: at(31)}}
	if got := streak(days, at(31).AddDate(0, 0, 1), any); got != (Streak{Current: 4, Longest: 4, Until: "2026-03-31"}) {
		t.Errorf("running since yesterday: %+v", got)
	}
	if got := streak(days, at(31).AddDate(0, 0, 2), any); got.Current != 0 || got.Longest != 4 {
		t.Errorf("a day off ends the streak: %+v", got)
	}
	if got := streak(nil, at(1), any); got != (Streak{}) {
		t.Errorf("no days: %+v", got)
	}
}

func TestNewBadge(t *testing.T) {
	b := newBadge("communes", 25)
	if len(b.Reached) != 2 || b.Goal == nil || *b.Goal != 50 {
		t.Errorf("%+v", b)
	}
	if b = newBadge("voivodeships", 16); b.Goal != nil || len(b.Reached) != 5 {
		t.Errorf("complete: %+v", b)
	}
}

func TestBadges_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	one := func(sql string, args ...any) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	user := one(`INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "badge_"+suffix)
	prof := one(`INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user)
	unit := func(key, level string, order int, voivodeship any) string {
		return one(`INSERT INTO osm_admin_units (unit_key, level, level_order, name, name_normalized, voivodeship_id, total_length_m)
			VALUES ($1::text, $2, $3, $1::text, $1::text, $4::text::bigint, 1000) RETURNING unit_id::text`, key+suffix, level, order, voivodeship)
	}
	region := unit("woj", "voivodeship", 4, nil)
	county := unit("pow", "county", 5, region)
	other := unit("pow2", "county", 5, region)
	commune := unit("gm", "commune", 6, region)
	edge := one(`INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, highway, name, length_m, speed_kmh, duration_s, geom)
		VALUES (900100, 1, 2, 'residential', 'Odznakowa', 1112, 50, 80, ST_GeomFromText('LINESTRING(20 -70, 20 -69.99)', 4326)) RETURNING edge_id::text`)
	exec(`INSERT INTO osm_road_edge_admin (edge_id, voivodeship_id, county_id, commune_id) VALUES ($1::text::bigint, $2::text::bigint, $3::text::bigint, $4::text::bigint)`, edge, region, county, commune)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM users WHERE user_id = $1::uuid`, user)
		_, _ = pool.Exec(c, `DELETE FROM osm_road_edges WHERE edge_id = $1::text::bigint`, edge)
		_, _ = pool.Exec(c, `DELETE FROM osm_admin_units WHERE unit_id::text = ANY($1)`, []string{region, county, other, commune})
	})
	// Dwa dni z rzędu tą samą drogą (ok. 1,1 km): jazda trwa 2 dni, nowe drogi tylko pierwszego.
	for ago := range 2 {
		exec(`INSERT INTO epochs (profile_id, timestamp, geom, speed_kmh)
			SELECT $1::uuid, (date_trunc('day', NOW() AT TIME ZONE nnaper_tz()) AT TIME ZONE nnaper_tz()) - $2::int * INTERVAL '1 day' + i * INTERVAL '5 seconds',
			       ST_SetSRID(ST_MakePoint(20, -70 + i * 0.0002), 4326), 40
			FROM generate_series(0, 50) i`, prof, ago)
	}

	call := func(id string) (int, Response) {
		req := httptest.NewRequest(http.MethodGet, "/api/stats/badges", nil)
		if id != "" {
			req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: id}))
		}
		rec := httptest.NewRecorder()
		NewService(pool).HandleBadges(rec, req)
		var out Response
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, _ := call(""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", code)
	}
	code, got := call(user)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	value := map[string]float64{}
	for _, b := range got.Badges {
		value[b.Key] = b.Value
	}
	if value["distance_km"] < 2.1 || value["distance_km"] > 2.4 || value["roads_km"] < 1 || value["roads_km"] > 1.2 {
		t.Errorf("distances: %v", value)
	}
	if value["communes"] != 1 || value["counties"] != 1 || value["voivodeships"] != 1 {
		t.Errorf("areas: %v", value)
	}
	if got.DriveStreak.Current != 2 || got.NewRoadsStreak.Longest != 1 {
		t.Errorf("streaks: %+v %+v", got.DriveStreak, got.NewRoadsStreak)
	}
	if len(got.Regions) != 1 || got.Regions[0].Visited != 1 || got.Regions[0].Total != 2 {
		t.Errorf("regions: %+v", got.Regions)
	}
}
