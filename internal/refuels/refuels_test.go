package refuels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"nnaper/internal/auth"
	"nnaper/internal/testdb"
)

func odo(v float64) *float64 { return &v }

func TestMeasureFullToFull(t *testing.T) {
	list := []Refuel{
		{Liters: 40, CostPLN: 240, FullTank: true, OdometerKM: odo(1000)},
		{Liters: 10, CostPLN: 60, FullTank: false},                        // dolewka
		{Liters: 25, CostPLN: 150, FullTank: true, OdometerKM: odo(1500)}, // 35 l na 500 km z licznika
		{Liters: 20, CostPLN: 130, FullTank: true},                        // 250 km z GPS
		{Liters: 3, CostPLN: 20, FullTank: true},                          // za krótki odcinek
	}
	total := measure(list, []float64{100, 200, 250, 5})
	if list[0].Measured != nil || list[1].Measured != nil || list[4].Measured != nil {
		t.Fatalf("unexpected measurements: %+v", list)
	}
	if m := list[2].Measured; m == nil || m.LitersPer100KM != 7 || m.CostPerKM != 0.42 || m.DistanceSource != "odometer" {
		t.Fatalf("odometer interval: %+v", m)
	}
	if m := list[3].Measured; m == nil || m.LitersPer100KM != 8 || m.DistanceSource != "gps" {
		t.Fatalf("gps interval: %+v", m)
	}
	if total == nil || total.DistanceKM != 750 || total.Liters != 55 || total.DistanceSource != "mixed" {
		t.Fatalf("total: %+v", total)
	}
	if measure(nil, []float64{0}) != nil {
		t.Fatal("empty log must have no total")
	}
}

func TestRefuelsCRUD_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	var users, profiles [2]string
	for i := range users {
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("fuel_%d_%d", i, suffix)).Scan(&users[i]); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, users[i]).Scan(&profiles[i]); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = ANY($1::uuid[])`, users[:])
	})

	// 61 punktów co 0,01° szerokości i co minutę: ok. 1,112 km każdy odcinek, razem ok. 66,7 km.
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, speed_kmh)
		SELECT $1::uuid, $2::timestamptz + i * INTERVAL '1 minute', ST_SetSRID(ST_MakePoint(18.6, 53 + i * 0.01), 4326), 60
		FROM generate_series(0, 60) i`, profiles[0], start); err != nil {
		t.Fatal(err)
	}

	svc := NewService(pool)
	router := chi.NewRouter()
	router.Get("/r", svc.HandleList)
	router.Post("/r", svc.HandleCreate)
	router.Put("/r/{refuel_id}", svc.HandleUpdate)
	router.Delete("/r/{refuel_id}", svc.HandleDelete)
	call := func(user int, method, target, body string) (int, map[string]json.RawMessage) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if user >= 0 {
			req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{UserID: users[user], Role: auth.RoleUser}))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	body := func(at time.Time, liters float64) string {
		return fmt.Sprintf(`{"profile_id":%q,"refueled_at":%q,"fuel_type":"pb95","liters":%g,"cost_pln":%g}`, profiles[0], at.Format(time.RFC3339), liters, liters*6)
	}

	first, second := body(start.Add(-time.Minute), 40), body(start.Add(2*time.Hour), 4)
	for _, c := range []struct {
		name       string
		user, want int
		body       string
	}{
		{"guest", -1, 401, first},
		{"foreign profile", 1, 404, first},
		{"no litres", 0, 400, body(start, 0)},
		{"first", 0, 201, first},
		{"duplicate", 0, 409, first},
		{"second", 0, 201, second},
	} {
		if code, out := call(c.user, http.MethodPost, "/r", c.body); code != c.want {
			t.Fatalf("%s: got %d %s, want %d", c.name, code, out, c.want)
		}
	}

	if code, out := call(1, http.MethodGet, "/r?profile_id="+profiles[0], ""); code != 200 || string(out["refuels"]) != "[]" {
		t.Fatalf("other user sees the log: %d %s", code, out["refuels"])
	}
	_, out := call(0, http.MethodGet, "/r?profile_id="+profiles[0], "")
	var list []Refuel
	if err := json.Unmarshal(out["refuels"], &list); err != nil || len(list) != 2 {
		t.Fatalf("list: %v %s", err, out["refuels"])
	}
	m := list[0].Measured
	if m == nil || m.DistanceSource != "gps" || m.DistanceKM < 66 || m.DistanceKM > 67.5 || m.LitersPer100KM < 5.9 || m.LitersPer100KM > 6.1 {
		t.Fatalf("measured: %+v", m)
	}

	target := "/r/" + list[0].RefuelID
	for _, c := range []struct {
		name       string
		user, want int
		body       string
	}{
		{"other user", 1, 404, second},
		{"time taken by another refuel", 0, 409, first},
		{"no litres", 0, 400, body(start.Add(2*time.Hour), 0)},
		{"corrected litres", 0, 200, body(start.Add(2*time.Hour), 8)},
	} {
		if code, out := call(c.user, http.MethodPut, target, c.body); code != c.want {
			t.Fatalf("update, %s: got %d %s, want %d", c.name, code, out, c.want)
		}
	}
	_, out = call(0, http.MethodGet, "/r?profile_id="+profiles[0], "")
	if err := json.Unmarshal(out["refuels"], &list); err != nil || len(list) != 2 || list[0].Liters != 8 || list[0].Measured.LitersPer100KM < 11.8 {
		t.Fatalf("after update: %v %s", err, out["refuels"])
	}
	if code, _ := call(1, http.MethodDelete, target, ""); code != 404 {
		t.Fatalf("other user deleted a refuel: %d", code)
	}
	if code, _ := call(0, http.MethodDelete, target, ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}
