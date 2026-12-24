package live

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func getJSON(t *testing.T, h http.HandlerFunc, method, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return rec.Code, out
}

func TestHydroStatusAndOutage(t *testing.T) {
	now := time.Now().UTC()
	fail, calls := true, 0
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		station := func(id, level, warning, alarm string, at time.Time) map[string]any {
			m := map[string]any{"id_stacji": id, "stacja": id, "rzeka": "Wisła", "lon": "18.9", "lat": "54.1", "stan_wody": level, "stan_wody_data_pomiaru": at.Format(time.DateTime)}
			if warning != "" {
				m["stan_ostrzegawczy"], m["stan_alarmowy"] = warning, alarm
			}
			return m
		}
		_ = json.NewEncoder(w).Encode([]any{
			station("alarm", "700", "500", "700", now), station("warning", "500", "500", "700", now), station("normal", "499", "500", "700", now),
			station("unrated", "100", "", "", now), station("none", "900", "500", "700", now.Add(-48*time.Hour)),
			map[string]any{"id_stacji": "bez pozycji", "stan_wody": "1", "lon": nil, "lat": nil},
		})
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.hydroURL = src.URL

	for range 3 {
		if code, _ := getJSON(t, s.HandleHydro, http.MethodGet, ""); code != http.StatusBadGateway {
			t.Fatalf("outage without data: %d", code)
		}
	}
	if calls != 1 {
		t.Fatalf("%d requests during an outage, want 1", calls)
	}
	fail, s.hydro.next = false, time.Time{}
	code, out := getJSON(t, s.HandleHydro, http.MethodGet, "")
	features := out["features"].([]any)
	if code != http.StatusOK || len(features) != 5 || out["high_count"].(float64) != 2 {
		t.Fatalf("%d %v", code, out)
	}
	for _, f := range features {
		p := f.(map[string]any)["properties"].(map[string]any)
		if p["status"] != p["station_id"] {
			t.Errorf("station %v has status %v", p["station_id"], p["status"])
		}
	}
	fail, s.hydro.next = true, time.Time{}
	if code, out = getJSON(t, s.HandleHydro, http.MethodGet, ""); code != http.StatusOK || out["count"].(float64) != 5 {
		t.Fatalf("last good data must survive an outage: %d", code)
	}
}

func TestSatellitesAreCachedOnDisk(t *testing.T) {
	calls := 0
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("GROUP") == "stations" {
			_, _ = w.Write([]byte(`[{"NORAD_CAT_ID":25544,"OBJECT_NAME":"ISS (ZARYA)"},{"NORAD_CAT_ID":36086,"OBJECT_NAME":"POISK"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"NORAD_CAT_ID":25544},{"NORAD_CAT_ID":20580,"OBJECT_NAME":"HST"}]`))
	}))
	defer src.Close()
	dir := t.TempDir()
	for range 2 { // drugi obieg to restart serwera
		s := NewService(nil, Options{CacheDir: dir})
		s.celestrakBase = src.URL
		if code, out := getJSON(t, s.HandleSatellites, http.MethodGet, ""); code != http.StatusOK || out["count"].(float64) != 2 {
			t.Fatalf("%d %v", code, out)
		}
	}
	if calls != 2 {
		t.Fatalf("%d requests, want one per group", calls)
	}
}

func TestSampleRouteInterpolates(t *testing.T) {
	pts := sampleRoute([][2]float64{{18, 53}, {18, 54}}) // jeden odcinek, ok. 111 km
	if len(pts) != 6 || pts[0].Lat != 53 || pts[5].Lat != 54 || pts[2].Lat != 53.4 {
		t.Fatalf("%+v", pts)
	}
}

func TestRouteWeatherUsesTheHourOfArrival(t *testing.T) {
	var asked string
	depart := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Hour)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		asked = q.Get("latitude")
		var out []any
		for range strings.Split(asked, ",") {
			var times, values []any
			for h := range 5 {
				times, values = append(times, depart.Add(time.Duration(h)*time.Hour).Unix()), append(values, h)
			}
			out = append(out, map[string]any{"hourly": map[string]any{"time": times, "temperature_2m": values, "precipitation": values, "wind_speed_10m": values, "weather_code": []any{nil}}})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.openMeteoURL = src.URL

	// Ok. 100 km na północ w 2 godziny: 5 punktów co pół godziny.
	body := func(at time.Time) string {
		return `{"coordinates":[[18.12345,53.12345],[18.12345,53.35],[18.12345,53.6],[18.12345,53.8],[18.12345,54.02345]],"duration_s":7200,"depart_at":"` + at.Format(time.RFC3339) + `"}`
	}
	code, out := getJSON(t, s.HandleRouteWeather, http.MethodPost, body(depart))
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	pts := out["points"].([]any)
	first, last := pts[0].(map[string]any), pts[len(pts)-1].(map[string]any)
	if len(pts) != 6 && len(pts) != 5 || first["temp_c"].(float64) != 0 || last["temp_c"].(float64) != 2 || last["precip_mm"].(float64) != 2 {
		t.Fatalf("points: %v", pts)
	}
	if eta, _ := time.Parse(time.RFC3339, last["eta"].(string)); !eta.Equal(depart.Add(2 * time.Hour)) {
		t.Fatalf("eta %v", last["eta"])
	}
	if last["weather_code"] != nil || strings.Contains(asked, "53.123") || math.Abs(last["km"].(float64)-100) > 1 {
		t.Fatalf("missing value, rounding or distance: %v %s", last, asked)
	}
	if code, _ = getJSON(t, s.HandleRouteWeather, http.MethodPost, body(depart.Add(10*24*time.Hour))); code != http.StatusBadRequest {
		t.Fatalf("beyond the forecast: %d", code)
	}
}
