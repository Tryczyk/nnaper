package osm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"nnaper/internal/httpx"
)

func TestGlobalGeocoderSearchCacheAndDedup(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if ua := r.Header.Get("User-Agent"); ua != "NNAPER/1.0" {
			t.Fatalf("expected User-Agent NNAPER/1.0, got %q", ua)
		}
		if r.URL.Path != "/api" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"type": "FeatureCollection",
			"features": []map[string]interface{}{
				{
					"type": "Feature",
					"geometry": map[string]interface{}{
						"type":        "Point",
						"coordinates": []float64{13.40495, 52.52001},
					},
					"properties": map[string]interface{}{
						"osm_id":      1001,
						"osm_type":    "N",
						"osm_value":   "city",
						"name":        "Berlin",
						"country":     "Germany",
						"countrycode": "DE",
					},
				},
				{
					"type": "Feature",
					"geometry": map[string]interface{}{
						"type":        "Point",
						"coordinates": []float64{13.4050, 52.5200},
					},
					"properties": map[string]interface{}{
						"osm_id":   1002,
						"osm_type": "N",
						"name":     "Berlin",
						"country":  "Germany",
					},
				},
			},
		})
	}))
	defer srv.Close()

	gc := newGlobalGeocoder(srv.URL)
	ctx := context.Background()

	res1, ok := gc.search(ctx, "Berlin", 10)
	if !ok || len(res1) != 2 {
		t.Fatalf("expected 2 features, got ok=%v len=%d", ok, len(res1))
	}

	// Second call should hit cache without hitting HTTP server again
	res2, ok := gc.search(ctx, "  berlin  ", 10)
	if !ok || len(res2) != 2 {
		t.Fatalf("expected cached response, got ok=%v len=%d", ok, len(res2))
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 upstream hit due to cache, got %d", got)
	}

	local := []map[string]interface{}{
		{
			"type": "Feature",
			"geometry": map[string]interface{}{
				"type":        "Point",
				"coordinates": []float64{13.40497, 52.52002},
			},
			"properties": map[string]interface{}{
				"name": "Berlin",
			},
		},
	}
	merged := mergeAndDeduplicateFeatures(local, res2, 10)
	if len(merged) != 1 {
		t.Fatalf("expected deduplicated merge len=1, got %d", len(merged))
	}
}

func TestGlobalGeocoderReverseAndResilience(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reverse" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"type": "FeatureCollection",
				"features": []map[string]interface{}{
					{
						"type": "Feature",
						"geometry": map[string]interface{}{
							"type":        "Point",
							"coordinates": []float64{16.3738, 48.2082},
						},
						"properties": map[string]interface{}{
							"name":        "Wien",
							"city":        "Wien",
							"country":     "Austria",
							"countrycode": "AT",
						},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	gc := newGlobalGeocoder(srv.URL)
	ctx := context.Background()

	rev, ok := gc.reverse(ctx, 48.2082, 16.3738)
	if !ok || len(rev) != 1 {
		t.Fatalf("expected reverse feature, got ok=%v len=%d", ok, len(rev))
	}
	props := rev[0]["properties"].(map[string]interface{})
	if props["name"] != "Wien" || props["countrycode"] != "AT" {
		t.Fatalf("unexpected normalized reverse props: %+v", props)
	}

	// Search returns 503 -> should degrade gracefully (ok=false, no panic)
	if _, ok := gc.search(ctx, "FailCity", 5); ok {
		t.Fatal("expected ok=false on 503")
	}

	// Rate limit exhaustion -> should degrade gracefully
	gc.limiter = httpx.NewRateLimiter(1, 1)
	_, _ = gc.search(ctx, "Q1", 5)
	if _, ok := gc.search(ctx, "Q2", 5); ok {
		t.Fatal("expected ok=false when rate limiter denies")
	}
}
