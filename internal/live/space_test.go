package live

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCloudsRejectNonImagesAndSurviveRestart(t *testing.T) {
	calls, body := 0, "<ServiceException/>"
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(body))
	}))
	defer src.Close()
	dir := t.TempDir()
	get := func(s *Service) *httptest.ResponseRecorder {
		s.cloudsURL = src.URL
		rec := httptest.NewRecorder()
		s.HandleClouds(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec
	}
	if rec := get(NewService(nil, Options{CacheDir: dir})); rec.Code != http.StatusBadGateway {
		t.Fatalf("XML instead of an image: %d", rec.Code)
	}
	body = "\xff\xd8\xff\xe0jpeg"
	for range 2 {
		rec := get(NewService(nil, Options{CacheDir: dir}))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.String() != body {
			t.Fatalf("%d %v", rec.Code, rec.Header())
		}
	}
	if calls != 2 {
		t.Fatalf("%d requests, want 2: a restart reads the image from disk", calls)
	}
	// Nieaktualny obraz pobieramy ponownie.
	old := time.Now().Add(-2 * cloudsTTL)
	if err := os.Chtimes(filepath.Join(dir, "clouds.jpg"), old, old); err != nil {
		t.Fatal(err)
	}
	get(NewService(nil, Options{CacheDir: dir}))
	if calls != 3 {
		t.Fatalf("%d requests, want 3", calls)
	}
}

func TestAuroraGridAndPoland(t *testing.T) {
	kp := 6.33
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "k-index") {
			at := func(d time.Duration) string { return time.Now().UTC().Add(d).Format("2006-01-02T15:04:05") }
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"time_tag": at(-30 * time.Hour), "kp": 9}, {"time_tag": at(-time.Hour), "kp": 2},
				{"time_tag": at(5 * time.Hour), "kp": kp}, {"time_tag": at(40 * time.Hour), "kp": 8},
			})
			return
		}
		var pts [][3]int
		for lon := range 360 {
			for lat := -90; lat <= 90; lat++ {
				v := 0
				if lat == 65 && lon == 20 {
					v = 77
				}
				pts = append(pts, [3]int{lon, lat, v})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Forecast Time": "2026-12-26T00:50:00Z", "coordinates": pts})
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.swpcBase = src.URL
	code, out := getJSON(t, s.HandleAurora, http.MethodGet, "")
	if code != http.StatusOK || out["max_kp_24h"] != kp || out["in_poland"] != "north" {
		t.Fatalf("%d %v %v", code, out["max_kp_24h"], out["in_poland"])
	}
	grid, err := base64.StdEncoding.DecodeString(out["grid"].(string))
	if err != nil || len(grid) != auroraCols*auroraRows || grid[(90-65)*auroraCols+20] != 77 {
		t.Fatalf("grid: %v, %d bytes", err, len(grid))
	}
	for v, want := range map[float64]string{4.67: "none", 5: "north", 7: "country"} {
		if got := auroraInPoland(&v); got != want {
			t.Errorf("Kp %v: %s, want %s", v, got, want)
		}
	}
	if auroraInPoland(nil) != "unknown" {
		t.Error("missing Kp must not claim anything")
	}
}

func TestPointWeatherIsRoundedAndCached(t *testing.T) {
	var queries []string
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("latitude")+","+r.URL.Query().Get("longitude"))
		_, _ = w.Write([]byte(`{"latitude":54.4,"hourly":{"time":[1],"snowfall":[0.5]}}`))
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.openMeteoURL = src.URL
	get := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.HandlePointWeather(rec, httptest.NewRequest(http.MethodGet, "/?"+query, nil))
		return rec
	}
	for _, q := range []string{"lat=54.3521&lon=18.6466", "lat=54.3712&lon=18.6189"} {
		if rec := get(q); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"snowfall":[0.5]`) {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	if len(queries) != 1 || queries[0] != "54.4,18.6" {
		t.Fatalf("queries: %v", queries)
	}
	for _, q := range []string{"", "lat=54", "lat=abc&lon=1", "lat=95&lon=18"} {
		if rec := get(q); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", q, rec.Code)
		}
	}
}
