package features

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeatmapColorForDensity(t *testing.T) {
	c0 := heatmapColorForDensity(0.0, 20.0)
	if c0.A != 0 {
		t.Fatalf("expected transparent for 0 density, got alpha=%d", c0.A)
	}
	cLow := heatmapColorForDensity(1.0, 20.0)
	if cLow.A == 0 {
		t.Fatal("expected visible pixel for density=1")
	}
	cMax := heatmapColorForDensity(25.0, 20.0)
	if cMax.R != 239 || cMax.G != 68 || cMax.B != 68 {
		t.Fatalf("expected red at max density, got %+v", cMax)
	}
}

func TestValidTileCoords(t *testing.T) {
	if !validTileCoords(0, 0, 0) {
		t.Fatal("0/0/0 should be valid")
	}
	if validTileCoords(0, 1, 0) {
		t.Fatal("0/1/0 should be invalid")
	}
	if validTileCoords(23, 0, 0) {
		t.Fatal("z=23 should exceed maxHeatmapZoom")
	}
	if validTileCoords(-1, 0, 0) {
		t.Fatal("negative zoom should be invalid")
	}
}

func TestBuildHeatmapQueryConditionsValidation(t *testing.T) {
	svc := NewService(nil)

	// Invalid profile UUID rejected
	reqBadProfile := httptest.NewRequest(http.MethodGet, "/api/heatmap/grid?profile_id=not-a-uuid", nil)
	if _, _, err := svc.buildHeatmapQueryConditions(reqBadProfile, "550e8400-e29b-41d4-a716-446655440000", 1); err == nil {
		t.Fatal("expected error on invalid profile_id")
	}

	// Invalid date rejected
	reqBadDate := httptest.NewRequest(http.MethodGet, "/api/heatmap/grid?days=2026-99-99", nil)
	if _, _, err := svc.buildHeatmapQueryConditions(reqBadDate, "550e8400-e29b-41d4-a716-446655440000", 1); err == nil {
		t.Fatal("expected error on invalid date")
	}

	// Valid profile + dates use UTC
	reqOK := httptest.NewRequest(http.MethodGet, "/api/heatmap/grid?profile_id=550e8400-e29b-41d4-a716-446655440000&days=2026-05-01,2026-06", nil)
	where, args, err := svc.buildHeatmapQueryConditions(reqOK, "550e8400-e29b-41d4-a716-446655440001", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(where, "AT TIME ZONE nnaper_tz()") {
		t.Fatalf("expected UTC timezone normalization in WHERE, got: %s", where)
	}
	if len(args) != 4 {
		t.Fatalf("expected 4 args, got %d", len(args))
	}
}

func TestHeatmapCacheUserInvalidation(t *testing.T) {
	svc := NewService(nil)
	svc.cache.Set("u:u1|heat_png|p1", []byte{1, 2, 3})
	svc.cache.Set("u:u2|heat_png|p2", []byte{4, 5, 6})

	svc.ClearUserCache("u1")
	if _, ok := svc.cache.Get("u:u1|heat_png|p1"); ok {
		t.Fatal("u1 cache entry should be invalidated")
	}
	if _, ok := svc.cache.Get("u:u2|heat_png|p2"); !ok {
		t.Fatal("u2 cache entry should remain intact")
	}
}

func TestNormalizedEffectiveMaxByZoom(t *testing.T) {
	if got := normalizedEffectiveMax(12, 42.0); got != 42.0 {
		t.Fatalf("explicit userMax must be preserved, got %v", got)
	}
	lowZ := normalizedEffectiveMax(7, 0)
	midZ := normalizedEffectiveMax(12, 0)
	highZ := normalizedEffectiveMax(17, 0)
	if !(lowZ > midZ && midZ > highZ) {
		t.Fatalf("expected strictly decreasing effectiveMax with zoom: z7=%v z12=%v z17=%v", lowZ, midZ, highZ)
	}
	if highZ < 10.0 {
		t.Fatalf("high zoom effectiveMax too small: %v", highZ)
	}
}
