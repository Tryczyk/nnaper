package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"nnaper/internal/httpx"
)

func TestGlobalHybridRoutingStepsCacheAndRateLimit(t *testing.T) {
	var hits int32
	osrmMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if ua := r.Header.Get("User-Agent"); ua != "NNAPER/1.0" {
			t.Fatalf("expected NNAPER/1.0 User-Agent, got %q", ua)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": "Ok",
			"routes": []map[string]interface{}{
				{
					"distance": 335000.0,
					"duration": 12600.0,
					"geometry": map[string]interface{}{
						"type": "LineString",
						"coordinates": [][2]float64{
							{16.3738, 48.2082},
							{15.5000, 49.1000},
							{14.4378, 50.0755},
						},
					},
					"legs": []map[string]interface{}{
						{
							"steps": []map[string]interface{}{
								{
									"distance": 160000.0,
									"duration": 6000.0,
									"name":     "A22",
									"maneuver": map[string]interface{}{
										"type":     "depart",
										"location": [2]float64{16.3738, 48.2082},
									},
								},
								{
									"distance": 175000.0,
									"duration": 6600.0,
									"name":     "D1",
									"maneuver": map[string]interface{}{
										"type":     "turn",
										"modifier": "slight left",
										"location": [2]float64{15.5000, 49.1000},
									},
								},
								{
									"distance": 0.0,
									"duration": 0.0,
									"name":     "",
									"maneuver": map[string]interface{}{
										"type":     "arrive",
										"location": [2]float64{14.4378, 50.0755},
									},
								},
							},
						},
					},
				},
			},
		})
	}))
	defer osrmMock.Close()

	svc := NewService(nil, "")
	svc.ConfigureGlobalFallback(osrmMock.URL, [4]float64{14.05, 48.95, 24.20, 54.90})

	reqBody := RoutePlanRequest{
		Points: [][2]float64{
			{16.3738, 48.2082}, // Vienna (outside Poland bbox)
			{14.4378, 50.0755}, // Prague
		},
	}
	payload, _ := json.Marshal(reqBody)

	// First request through HandlePlanRoute
	req1 := httptest.NewRequest(http.MethodPost, "/api/route/plan", bytes.NewReader(payload))
	rec1 := httptest.NewRecorder()
	svc.HandlePlanRoute(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}

	var resp1 RoutePlanResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if resp1.Source != "global_osrm" {
		t.Fatalf("expected source global_osrm, got %q", resp1.Source)
	}
	if len(resp1.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(resp1.Steps))
	}
	for i, s := range resp1.Steps {
		if s.CoordIndex < 0 || s.CoordIndex >= len(resp1.Coordinates) {
			t.Fatalf("step %d invalid CoordIndex %d (coords len %d)", i, s.CoordIndex, len(resp1.Coordinates))
		}
	}

	// Second request hits globalCache (no new upstream HTTP hit)
	req2 := httptest.NewRequest(http.MethodPost, "/api/route/plan", bytes.NewReader(payload))
	rec2 := httptest.NewRecorder()
	svc.HandlePlanRoute(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached route, got %d", rec2.Code)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 OSRM HTTP call due to cache, got %d", got)
	}

	// Verify cross-border detection: Szczecin -> Berlin (one point inside, one outside)
	if svc.allPointsInLocalRegion([][2]float64{{14.55, 53.42}, {13.40, 52.52}}) {
		t.Fatal("expected Szczecin -> Berlin to be classified outside local bbox")
	}
	if !svc.allPointsInLocalRegion([][2]float64{{18.64, 54.35}, {18.56, 54.44}}) {
		t.Fatal("expected Gdansk -> Sopot to be classified inside local bbox")
	}

	// Verify rate limiter blocks excessive uncached calls gracefully
	svc.globalCache.Clear()
	svc.globalLimiter = httpx.NewRateLimiter(1, 1)
	if _, ok := svc.queryGlobalOSRM(context.Background(), [][2]float64{{2.35, 48.85}, {4.83, 45.76}}); !ok {
		t.Fatal("first uncached request should pass rate limiter")
	}
	if _, ok := svc.queryGlobalOSRM(context.Background(), [][2]float64{{12.49, 41.90}, {9.19, 45.46}}); ok {
		t.Fatal("second immediate uncached request should be rate-limited")
	}
}
