package epochs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nnaper/internal/auth"
	"nnaper/internal/parser"
	"nnaper/internal/testdb"
)

// Atrapa OSRM: droga biegnie wzdłuż równoleżnika 54,5.
func fakeOSRM(t *testing.T, up *bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !*up {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		coords := strings.Split(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], ";")
		points := make([]map[string]any, 0, len(coords))
		for i, c := range coords {
			var lon, lat float64
			_, _ = fmt.Sscanf(c, "%f,%f", &lon, &lat)
			points = append(points, map[string]any{"location": []float64{lon, 54.5}, "distance": 10, "matchings_index": 0, "waypoint_index": i})
		}
		key := "tracepoints"
		if strings.HasPrefix(r.URL.Path, "/nearest") {
			key = "waypoints"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "Ok", key: points})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMobileRidesAreMatchedToRoads_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	var user, prof string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("snap_%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user).Scan(&prof); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user)
	})

	invalidated := 0
	svc := NewService(pool, nil, func(string) { invalidated++ })
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	// Dwie paczki po 10 punktów co 2 s, ok. 11 m obok drogi.
	send := func(batch int) {
		t.Helper()
		var pts []string
		for i := batch * 10; i < batch*10+10; i++ {
			pts = append(pts, fmt.Sprintf(`{"timestamp":%q,"lat":54.5001,"lon":%.6f,"speed_kmh":50}`, start.Add(time.Duration(i)*2*time.Second).Format(time.RFC3339), 18.5+float64(i)*0.0004))
		}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"b%d","points":[%s]}`, prof, batch, strings.Join(pts, ","))))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: user, Role: auth.RoleUser}))
		rec := httptest.NewRecorder()
		svc.HandleMobileTelemetryIngest(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body)
		}
	}
	send(0)
	send(1)
	// Punkt z importu z wyłączonym dopasowaniem ma zostać surowy.
	if _, err := pool.Exec(ctx, `INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, satellites) SELECT $1::uuid, $2, p, p, NULL FROM (SELECT ST_SetSRID(ST_MakePoint(18.5011, 54.5001), 4326) p) x`, prof, start.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT epochs_count FROM profiles WHERE profile_id = $1::uuid`, prof).Scan(&count); err != nil || count != 20 {
		t.Fatalf("epochs_count = %d, %v", count, err)
	}

	up := false
	osrm := parser.NewOSRMClient(fakeOSRM(t, &up).URL, 4)
	state := func() (snapped, lines, queued int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FILTER (WHERE abs(ST_Y(geom_snapped) - 54.5) < 1e-7 AND abs(ST_Y(geom) - 54.5001) < 1e-7), COUNT(geom_line),
			       (SELECT COUNT(*) FROM mobile_snap_queue WHERE profile_id = $1::uuid)
			FROM epochs WHERE profile_id = $1::uuid`, prof).Scan(&snapped, &lines, &queued); err != nil {
			t.Fatal(err)
		}
		return
	}

	statsFresh := func() (fresh bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT stats_updated_at IS NOT NULL FROM profiles WHERE profile_id = $1::uuid`, prof).Scan(&fresh); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := pool.Exec(ctx, `UPDATE profiles SET stats_updated_at = NOW() WHERE profile_id = $1::uuid`, prof); err != nil {
		t.Fatal(err)
	}

	invalidated = 0
	if err := svc.snapPendingRides(ctx, osrm, 4); err != nil {
		t.Fatal(err)
	}
	if s, _, q := state(); s != 0 || q != 2 {
		t.Fatalf("a ride in progress was matched: snapped=%d queued=%d", s, q)
	}
	if _, err := pool.Exec(ctx, `UPDATE mobile_snap_queue SET created_at = created_at - INTERVAL '5 minutes' WHERE profile_id = $1::uuid`, prof); err != nil {
		t.Fatal(err)
	}
	if err := svc.snapPendingRides(ctx, osrm, 4); err == nil {
		t.Fatal("expected an error while OSRM is down")
	}
	if s, _, q := state(); s != 0 || q != 2 {
		t.Fatalf("OSRM down: snapped=%d queued=%d", s, q)
	}

	// Mapa odkrywania zbudowana wcześniej ma dostać tylko zmieniony odcinek.
	if _, err := pool.Exec(ctx, `UPDATE profile_discovery_grid_sync SET needs_full_rebuild = FALSE WHERE profile_id = $1::uuid`, prof); err != nil {
		t.Fatal(err)
	}
	up = true
	if err := svc.snapPendingRides(ctx, osrm, 4); err != nil {
		t.Fatal(err)
	}
	// 20 punktów z telefonu to 19 odcinków, także na styku paczek.
	if s, l, q := state(); s != 20 || l != 19 || q != 0 || invalidated != 1 {
		t.Fatalf("snapped=%d lines=%d queued=%d invalidated=%d", s, l, q, invalidated)
	}
	if statsFresh() {
		t.Fatal("matching changes the distance, so cached statistics must be recalculated")
	}
	var full bool
	var deltas int
	if err := pool.QueryRow(ctx, `SELECT needs_full_rebuild, (SELECT COUNT(*) FROM profile_discovery_grid_deltas WHERE profile_id = $1::uuid) FROM profile_discovery_grid_sync WHERE profile_id = $1::uuid`, prof).Scan(&full, &deltas); err != nil {
		t.Fatal(err)
	}
	if full || deltas != 1 {
		t.Fatalf("fog: full rebuild=%t deltas=%d", full, deltas)
	}
	// Zwykła edycja nadal wymusza pełne przeliczenie.
	if _, err := pool.Exec(ctx, `UPDATE epochs SET speed_kmh = 1 WHERE profile_id = $1::uuid`, prof); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT needs_full_rebuild FROM profile_discovery_grid_sync WHERE profile_id = $1::uuid`, prof).Scan(&full); err != nil || !full {
		t.Fatalf("manual edit must force a full fog rebuild: %t %v", full, err)
	}
}
