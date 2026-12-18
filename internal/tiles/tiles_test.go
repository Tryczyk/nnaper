package tiles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"nnaper/internal/auth"
)

func TestValidTileCoords(t *testing.T) {
	cases := []struct {
		z, x, y int
		want    bool
	}{
		{0, 0, 0, true},
		{0, 1, 0, false},
		{1, 1, 1, true},
		{14, 8850, 5200, true},
		{maxTileZoom, 0, 0, true},
		{maxTileZoom + 1, 0, 0, false},
		{-1, 0, 0, false},
		{5, -1, 0, false},
		{5, 0, 32, false},
		{5, 31, 31, true},
	}
	for _, tc := range cases {
		if got := validTileCoords(tc.z, tc.x, tc.y); got != tc.want {
			t.Errorf("validTileCoords(%d,%d,%d) = %v, want %v", tc.z, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestTileCacheStatsAndUserInvalidation(t *testing.T) {
	svc := NewService(nil)
	entries, bytes := svc.CacheStats()
	if entries != 0 || bytes != 0 {
		t.Fatalf("expected empty cache on init, got entries=%d bytes=%d", entries, bytes)
	}

	svc.cache.Set("u:user-1|z:10|x:1|y:2", []byte{1, 2, 3, 4})
	svc.cache.Set("u:user-2|z:10|x:1|y:2", []byte{5, 6})
	entries, bytes = svc.CacheStats()
	if entries != 2 || bytes != 6 {
		t.Fatalf("expected 2 entries / 6 bytes, got entries=%d bytes=%d", entries, bytes)
	}

	svc.ClearUserCache("user-1")
	entries, _ = svc.CacheStats()
	if entries != 1 {
		t.Fatalf("expected 1 entry remaining after ClearUserCache, got %d", entries)
	}
	if _, ok := svc.cache.Get("u:user-2|z:10|x:1|y:2"); !ok {
		t.Fatal("user-2 cache entry should not have been evicted")
	}

	svc.ClearCache()
	entries, bytes = svc.CacheStats()
	if entries != 0 || bytes != 0 {
		t.Fatalf("expected empty cache after ClearCache, got entries=%d bytes=%d", entries, bytes)
	}
}

func TestHandleGetTrackTileGuestAndInvalidCoords(t *testing.T) {
	svc := NewService(nil)
	r := chi.NewRouter()
	r.Get("/api/track/{z}/{x}/{y}.pbf", svc.HandleGetTrackTile)

	// Guest mode returns 200 empty MVT tile.
	reqGuest := httptest.NewRequest(http.MethodGet, "/api/track/10/500/300.pbf", nil)
	recGuest := httptest.NewRecorder()
	r.ServeHTTP(recGuest, reqGuest)
	if recGuest.Code != http.StatusOK || recGuest.Body.Len() != 0 {
		t.Fatalf("expected 200 empty tile for guest, got %d len=%d", recGuest.Code, recGuest.Body.Len())
	}

	// Authenticated request with out-of-range coords returns 400.
	reqBad := httptest.NewRequest(http.MethodGet, "/api/track/2/9/0.pbf", nil)
	reqBad = reqBad.WithContext(context.WithValue(reqBad.Context(), auth.UserContextKey, &auth.User{
		UserID: "11111111-1111-1111-1111-111111111111",
		Role:   auth.RoleUser,
	}))
	recBad := httptest.NewRecorder()
	r.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range tile coords, got %d", recBad.Code)
	}
}
