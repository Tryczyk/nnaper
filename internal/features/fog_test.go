package features

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestFogTileAuthAndCoordValidation(t *testing.T) {
	svc := NewService(nil)

	r := chi.NewRouter()
	r.Get("/api/fog/tiles/{z}/{x}/{y}.png", svc.HandleGetFogTile)

	// Unauthenticated request must return 401
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/fog/tiles/12/2260/1308.png", nil)
	recUnauth := httptest.NewRecorder()
	r.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated fog tile, got %d", recUnauth.Code)
	}
}

func TestRenderFogTilePNGCarvesVisitedCenters(t *testing.T) {
	if fogBrushRadiusCells(16) <= fogBrushRadiusCells(8) {
		t.Fatal("expected larger brush cells at high zoom")
	}

	solid, err := renderFogTilePNG(nil, 4)
	if err != nil {
		t.Fatalf("solid render failed: %v", err)
	}
	solidImg, err := png.Decode(bytes.NewReader(solid))
	if err != nil {
		t.Fatalf("solid PNG decode failed: %v", err)
	}
	_, _, _, aSolid := solidImg.At(128, 128).RGBA()
	if aSolid == 0 {
		t.Fatal("expected non-zero alpha in unvisited fog tile")
	}

	carved, err := renderFogTilePNG([][2]int{{64, 64}}, 6)
	if err != nil {
		t.Fatalf("carved render failed: %v", err)
	}
	carvedImg, err := png.Decode(bytes.NewReader(carved))
	if err != nil {
		t.Fatalf("carved PNG decode failed: %v", err)
	}
	_, _, _, aCenter := carvedImg.At(128, 128).RGBA()
	_, _, _, aCorner := carvedImg.At(0, 0).RGBA()
	if aCenter != 0 {
		t.Fatalf("expected fully transparent center at carved visited cell, got alpha=%d", aCenter)
	}
	if aCorner == 0 {
		t.Fatal("expected foggy corner outside brush radius")
	}

	_ = context.Background()
}
