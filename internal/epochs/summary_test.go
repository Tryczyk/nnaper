package epochs

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nnaper/internal/apptz"
	"nnaper/internal/testdb"
)

func useWarsaw(t *testing.T) *time.Location {
	t.Helper()
	if err := apptz.Set("Europe/Warsaw"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = apptz.Set("UTC") })
	return apptz.Location()
}

func TestBuildSummary(t *testing.T) {
	loc := useWarsaw(t)
	trip := func(month time.Month, day, hour int, km float64) summaryTrip {
		st := time.Date(2026, month, day, hour, 0, 0, 0, loc)
		return summaryTrip{StartTime: st.UTC(), EndTime: st.Add(time.Hour).UTC(), DistanceKM: km, NewKM: km / 2, MaxSpeedKMH: km}
	}
	trips := []summaryTrip{
		trip(5, 5, 12, 10), trip(5, 25, 12, 99),
		trip(6, 1, 0, 20), // 22:00 UTC w maju, ale czerwiec czasu polskiego
		trip(6, 1, 9, 5), trip(6, 9, 9, 30),
	}
	prev, start, end := summaryRange("month", time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC))

	done := buildSummary("month", prev, start, end, time.Date(2026, 8, 1, 0, 0, 0, 0, loc), trips)
	if done.Partial || done.From != "2026-06-01" || done.To != "2026-06-30" || len(done.Buckets) != 30 {
		t.Fatalf("range: %+v", done)
	}
	if done.Current.Trips != 3 || done.Current.DistanceKM != 55 || done.Current.NewKM != 27.5 || done.Current.ActiveDays != 2 || done.Current.DurationS != 3*3600 {
		t.Fatalf("current: %+v", done.Current)
	}
	if done.Previous.DistanceKM != 109 || done.LongestTrip.DistanceKM != 30 || done.Buckets[0].DistanceKM != 25 {
		t.Fatalf("previous/longest/buckets: %+v", done)
	}

	partial := buildSummary("month", prev, start, end, time.Date(2026, 6, 10, 12, 0, 0, 0, loc), trips)
	if !partial.Partial || partial.Previous.DistanceKM != 10 {
		t.Fatalf("a month in progress must be compared with the same part of the previous one: %+v", partial.Previous)
	}

	prev, start, end = summaryRange("year", start)
	year := buildSummary("year", prev, start, end, end, trips)
	if len(year.Buckets) != 12 || year.Buckets[4].DistanceKM != 109 || year.Buckets[5].DistanceKM != 55 || year.Current.Trips != 5 {
		t.Fatalf("year: %+v", year)
	}
}

func TestSummary_DB(t *testing.T) {
	useWarsaw(t)
	pool := testdb.OpenInZone(t, "Europe/Warsaw")
	ctx := context.Background()
	var user, other, prof string
	for i, dst := range []*string{&user, &other} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("sum_%d_%d", i, time.Now().UnixNano())).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id IN ($1::uuid, $2::uuid)`, user, other)
	})
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user).Scan(&prof); err != nil {
		t.Fatal(err)
	}
	// Przejazd: 101 punktów co 5 s i co 0,001° szerokości, czyli ok. 11,12 km.
	drive := func(at time.Time, fromLat, step float64) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO epochs (profile_id, timestamp, geom, speed_kmh)
			SELECT $1::uuid, $2::timestamptz + i * INTERVAL '5 seconds', ST_SetSRID(ST_MakePoint(18.6, $3 + i * $4::float8), 4326), 80
			FROM generate_series(0, 100) i`, prof, at, fromLat, step); err != nil {
			t.Fatal(err)
		}
	}
	drive(time.Date(2026, 4, 10, 8, 0, 0, 0, time.UTC), 54.0, 0.001) // dawno: droga A
	drive(time.Date(2026, 6, 5, 8, 0, 0, 0, time.UTC), 54.0, 0.001)  // droga A znowu
	drive(time.Date(2026, 6, 6, 8, 0, 0, 0, time.UTC), 54.5, 0.001)  // droga B, nowa
	drive(time.Date(2026, 6, 6, 9, 0, 0, 0, time.UTC), 54.6, -0.001) // powrót drogą B

	svc := NewService(pool, nil)
	get := func(userID, query string) (int, periodSummary) {
		rec := httptest.NewRecorder()
		svc.HandleSummary(rec, authTripReq(http.MethodGet, "/api/trips/summary?"+query, "", userID))
		var out periodSummary
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, june := get(user, "period=month&date=2026-06-15&profile_id="+prof)
	if code != 200 || june.Current.Trips != 3 || math.Abs(june.Current.DistanceKM-33.36) > 0.2 || june.Current.ActiveDays != 2 {
		t.Fatalf("june: %d %+v", code, june.Current)
	}
	if math.Abs(june.Current.NewKM-11.12) > 0.4 {
		t.Fatalf("only road B, one way, is new in June: %+v", june.Current)
	}
	if june.Previous.Trips != 0 || june.LongestTrip == nil || june.LongestTrip.ProfileName != "Auto" {
		t.Fatalf("june: %+v", june)
	}
	if _, year := get(user, "period=year&date=2026-01-01"); math.Abs(year.Current.NewKM-22.24) > 0.6 || year.Buckets[3].DistanceKM < 11 {
		t.Fatalf("year: %+v", year)
	}
	if code, foreign := get(other, "profile_id="+prof+"&date=2026-06-15"); code != 200 || foreign.Current.Trips != 0 {
		t.Fatalf("other user sees trips: %d %+v", code, foreign.Current)
	}
	for _, bad := range []string{"period=week", "date=zle", "profile_id=x"} {
		if code, _ := get(user, bad); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code, _ := get("", ""); code != 401 {
		t.Fatalf("guest: %d", code)
	}
}
