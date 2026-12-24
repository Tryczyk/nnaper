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

	"nnaper/internal/apptz"
	"nnaper/internal/auth"

	"nnaper/internal/testdb"
)

func TestSegmentEpochsIntoTrips(t *testing.T) {
	t0 := time.Date(2026, 6, 15, 23, 50, 0, 0, time.UTC)

	// 1. Empty input
	if got := SegmentEpochsIntoTrips(nil, 15*time.Minute); len(got) != 0 {
		t.Fatalf("expected 0 trips for empty points, got %d", len(got))
	}

	// 2. Single epoch
	single := SegmentEpochsIntoTrips([]TripEpochPoint{
		{ProfileID: "p1", Timestamp: t0, Lat: 54.35, Lon: 18.64, SpeedKMH: 40},
	}, 15*time.Minute)
	if len(single) != 1 || single[0].EpochsCount != 1 || single[0].DurationS != 0 || single[0].AvgSpeedKMH != 40 {
		t.Fatalf("unexpected single epoch trip: %+v", single)
	}

	// 3. Midnight crossing (23:50 -> 00:04 continuous <15m gap) + 20-minute gap creates second trip
	pts := []TripEpochPoint{
		{ProfileID: "p1", ProfileName: "Auto", Timestamp: t0, Lat: 54.350, Lon: 18.640, SpeedKMH: 30},
		{ProfileID: "p1", ProfileName: "Auto", Timestamp: t0.Add(14 * time.Minute), Lat: 54.360, Lon: 18.650, SpeedKMH: 60}, // 00:04 next day
		// 20-minute gap -> split
		{ProfileID: "p1", ProfileName: "Auto", Timestamp: t0.Add(34 * time.Minute), Lat: 54.380, Lon: 18.660, SpeedKMH: 50},
		{ProfileID: "p1", ProfileName: "Auto", Timestamp: t0.Add(44 * time.Minute), Lat: 54.400, Lon: 18.670, SpeedKMH: 70},
	}
	trips := SegmentEpochsIntoTrips(pts, 15*time.Minute)
	if len(trips) != 2 {
		t.Fatalf("expected 2 trips after midnight-continuous + 20m gap, got %d: %+v", len(trips), trips)
	}
	if trips[0].EpochsCount != 2 || trips[0].StartTime.Day() != 15 || trips[0].EndTime.Day() != 16 {
		t.Errorf("trip[0] should cross midnight 15->16 cleanly: %+v", trips[0])
	}
	if trips[0].DistanceKM <= 0 || trips[0].MaxSpeedKMH != 60 {
		t.Errorf("unexpected trip[0] metrics: %+v", trips[0])
	}
	if trips[1].BBox[0] > 18.660 || trips[1].BBox[2] < 18.670 {
		t.Errorf("unexpected trip[1] bbox: %+v", trips[1].BBox)
	}
}

func authTripReq(method, path, body, userID string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		ctx := context.WithValue(req.Context(), auth.UserContextKey, &auth.User{
			UserID:   userID,
			Username: "triptester",
			Role:     auth.RoleUser,
		})
		req = req.WithContext(ctx)
	}
	return req
}

func TestTripsAPIIsolationAndDirtySync_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userA, userB, profA string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "trip_a_"+suffix).Scan(&userA); err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "trip_b_"+suffix).Scan(&userB); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, userA).Scan(&profA); err != nil {
		t.Fatalf("insert profA: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id IN ($1::uuid, $2::uuid)`, userA, userB)
	})

	_, _ = pool.Exec(ctx, `INSERT INTO profile_discovery_sync (profile_id, is_dirty) VALUES ($1::uuid, FALSE) ON CONFLICT (profile_id) DO UPDATE SET is_dirty = FALSE`, profA)
	_, _ = pool.Exec(ctx, `INSERT INTO user_discovery_sync (user_id, is_dirty) VALUES ($1::uuid, FALSE) ON CONFLICT (user_id) DO UPDATE SET is_dirty = FALSE`, userA)

	baseT := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		ts := baseT.Add(time.Duration(i*3) * time.Minute)
		_, err := pool.Exec(ctx, `
			INSERT INTO epochs (profile_id, timestamp, geom, speed_kmh)
			VALUES ($1::uuid, $2, ST_SetSRID(ST_MakePoint($3, $4), 4326), 55)
		`, profA, ts, 18.64+float64(i)*0.01, 54.35+float64(i)*0.01)
		if err != nil {
			t.Fatalf("insert epoch %d: %v", i, err)
		}
	}

	svc := NewService(pool, nil)

	// User B must see 0 trips and cannot delete User A's trip
	rec := httptest.NewRecorder()
	svc.HandleListTrips(rec, authTripReq(http.MethodGet, "/api/trips", "", userB))
	var respB struct {
		Trips []TripSummary `json:"trips"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &respB)
	if rec.Code != http.StatusOK || len(respB.Trips) != 0 {
		t.Fatalf("expected 200 and 0 trips for userB, got %d (%d)", rec.Code, len(respB.Trips))
	}

	// User A sees 1 trip
	rec = httptest.NewRecorder()
	svc.HandleListTrips(rec, authTripReq(http.MethodGet, "/api/trips?profile_id="+profA, "", userA))
	var respA struct {
		Trips []TripSummary `json:"trips"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &respA)
	if rec.Code != http.StatusOK || len(respA.Trips) != 1 || respA.Trips[0].EpochsCount != 2 {
		t.Fatalf("expected 1 trip with 2 epochs for userA, got code=%d trips=%+v", rec.Code, respA.Trips)
	}

	// Najnowsze przejazdy ze wszystkich profili, z pełną liczbą i bez obcinania punktów.
	var profA2 string
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Rower') RETURNING profile_id::text`, userA).Scan(&profA2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom)
		SELECT $1::uuid, $2::timestamptz + make_interval(days => d, mins => m), ST_SetSRID(ST_MakePoint(18.6, 54.3 + m * 0.001), 4326)
		FROM generate_series(-1, 3) d, generate_series(0, 4) m
	`, profA2, baseT); err != nil {
		t.Fatal(err)
	}
	list := func(query string) (trips []TripSummary, total int) {
		t.Helper()
		rec := httptest.NewRecorder()
		svc.HandleListTrips(rec, authTripReq(http.MethodGet, "/api/trips?"+query, "", userA))
		var out struct {
			Trips []TripSummary `json:"trips"`
			Total int           `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list %s: %d %s", query, rec.Code, rec.Body)
		}
		return out.Trips, out.Total
	}
	trips, total := list("limit=2")
	if total != 6 || len(trips) != 2 || trips[0].StartTime.Day() != 18 || trips[1].StartTime.Day() != 17 || trips[1].EpochsCount != 5 || trips[0].EpochsCount != 5 {
		t.Fatalf("limit=2: total=%d %+v", total, trips)
	}
	if trips, total = list("from=2026-06-14&to=2026-06-15"); total != 3 || len(trips) != 3 || trips[2].ProfileID != profA2 || trips[2].StartTime.Day() != 14 {
		t.Fatalf("date range: total=%d %+v", total, trips)
	}

	// Delete trip for User A and verify discovery sync flags become dirty
	delBody := fmt.Sprintf(`{"profile_id":%q,"start_time":%q,"end_time":%q}`, profA, respA.Trips[0].StartTime.Format(time.RFC3339), respA.Trips[0].EndTime.Format(time.RFC3339))
	rec = httptest.NewRecorder()
	svc.HandleDeleteTrip(rec, authTripReq(http.MethodDelete, "/api/trips", delBody, userA))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete trip failed: %d %s", rec.Code, rec.Body.String())
	}

	var pDirty, uDirty bool
	_ = pool.QueryRow(ctx, `SELECT is_dirty FROM profile_discovery_sync WHERE profile_id = $1::uuid`, profA).Scan(&pDirty)
	_ = pool.QueryRow(ctx, `SELECT is_dirty FROM user_discovery_sync WHERE user_id = $1::uuid`, userA).Scan(&uDirty)
	if !pDirty || !uDirty {
		t.Fatalf("expected profile_discovery_sync and user_discovery_sync to be dirty, got p=%v u=%v", pDirty, uDirty)
	}
}

func TestDateOnlyTripBoundsUseAppTimezone(t *testing.T) {
	if err := apptz.Set("Europe/Warsaw"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = apptz.Set("UTC") })

	// 2026-03-29 has 23 hours in Poland (DST starts).
	from, ok1 := parseFlexibleTripTime("2026-03-29", false)
	to, ok2 := parseFlexibleTripTime("2026-03-29", true)
	if !ok1 || !ok2 {
		t.Fatal("date-only bounds rejected")
	}
	if want := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC); !from.Equal(want) {
		t.Errorf("from = %v, want %v", from, want)
	}
	if got := to.Sub(from) + time.Nanosecond; got != 23*time.Hour {
		t.Errorf("day length = %v, want 23h", got)
	}
}
