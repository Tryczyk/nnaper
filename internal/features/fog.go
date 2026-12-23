package features

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

const (
	fogTileSize = 256
	fogGridRes  = 128
	fogMaxAlpha = 175.0
	fogColorR   = 6
	fogColorG   = 11
	fogColorB   = 23
)

var fogSolidTilePNG []byte

func init() {
	img := image.NewNRGBA(image.Rect(0, 0, fogTileSize, fogTileSize))
	col := color.NRGBA{R: fogColorR, G: fogColorG, B: fogColorB, A: uint8(fogMaxAlpha)}
	for y := 0; y < fogTileSize; y++ {
		for x := 0; x < fogTileSize; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	fogSolidTilePNG = buf.Bytes()
}

func fogBrushRadiusCells(z int) int {
	switch {
	case z >= 16:
		return 8
	case z >= 14:
		return 6
	case z >= 12:
		return 4
	case z >= 10:
		return 3
	default:
		return 2
	}
}

func renderFogTilePNG(clearedCenters [][2]int, brushCells int) ([]byte, error) {
	if len(clearedCenters) == 0 {
		return fogSolidTilePNG, nil
	}
	if brushCells < 1 {
		brushCells = 2
	}

	var clearGrid [fogGridRes][fogGridRes]float64
	rSq := float64(brushCells * brushCells)
	for _, c := range clearedCenters {
		cx, cy := c[0], c[1]
		yMin := max(0, cy-brushCells)
		yMax := min(fogGridRes-1, cy+brushCells)
		xMin := max(0, cx-brushCells)
		xMax := min(fogGridRes-1, cx+brushCells)
		for gy := yMin; gy <= yMax; gy++ {
			dy := float64(gy - cy)
			for gx := xMin; gx <= xMax; gx++ {
				dx := float64(gx - cx)
				dSq := dx*dx + dy*dy
				if dSq > rSq {
					continue
				}
				distRatio := math.Sqrt(dSq) / float64(brushCells)
				var factor float64
				if distRatio <= 0.55 {
					factor = 1.0
				} else {
					factor = 1.0 - (distRatio-0.55)/0.45
				}
				if factor > clearGrid[gy][gx] {
					clearGrid[gy][gx] = factor
				}
			}
		}
	}

	img := image.NewNRGBA(image.Rect(0, 0, fogTileSize, fogTileSize))
	ratio := float64(fogGridRes) / float64(fogTileSize)
	for py := 0; py < fogTileSize; py++ {
		gy := int(float64(fogTileSize-1-py) * ratio)
		if gy < 0 {
			gy = 0
		} else if gy >= fogGridRes {
			gy = fogGridRes - 1
		}
		for px := 0; px < fogTileSize; px++ {
			gx := int(float64(px) * ratio)
			if gx >= fogGridRes {
				gx = fogGridRes - 1
			}
			alpha := uint8(math.Round(fogMaxAlpha * (1.0 - clearGrid[gy][gx])))
			if alpha > 0 {
				img.SetNRGBA(px, py, color.NRGBA{R: fogColorR, G: fogColorG, B: fogColorB, A: alpha})
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// HandleGetFogVectorTile serwuje kafelek wektorowy MVT v2.1 (warstwa "fog") ze zagregowanymi
// poligonami nieodkrytych komórek 25x25 m po uwzględnieniu tras GPS i okrążeń (flood-fill).
func (s *Service) HandleGetFogVectorTile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))
	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka.")
		return
	}

	if s.fogGrid == nil || s.pool == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "Silnik siatki odkrywania jest niedostępny.")
		return
	}

	profileID, statusCode, errMsg := s.fogGrid.ValidateProfileOwnership(ctx, userID, r.URL.Query().Get("profile_id"))
	if statusCode != http.StatusOK {
		httpx.WriteError(w, statusCode, errMsg)
		return
	}

	daysRaw := strings.TrimSpace(r.URL.Query().Get("days"))
	tileBytes, err := s.fogGrid.GetTileMVT(ctx, userID, profileID, daysRaw, z, x, y)
	if err != nil {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("[FOG MVT ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd generowania kafelka Mgły Wojny.")
		return
	}

	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(tileBytes)
}

// HandleGetFogTile renderuje serwerowy kafelek 256x256 PNG (kompatybilność wsteczna)
// z tej samej siatki 25x25 m i algorytmu okrążenia co warstwa MVT.
func (s *Service) HandleGetFogTile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))
	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka.")
		return
	}

	if s.fogGrid == nil || s.pool == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "Baza danych niedostępna.")
		return
	}

	profileID, statusCode, errMsg := s.fogGrid.ValidateProfileOwnership(ctx, userID, r.URL.Query().Get("profile_id"))
	if statusCode != http.StatusOK {
		httpx.WriteError(w, statusCode, errMsg)
		return
	}

	daysRaw := strings.TrimSpace(r.URL.Query().Get("days"))
	pngBytes, err := s.fogGrid.GetTilePNG(ctx, userID, profileID, daysRaw, z, x, y)
	if err != nil {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("[FOG PNG ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fogSolidTilePNG)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

// HandleGetFogStats zwraca statystyki odkrytego obszaru (komórki i km² odkryte trasą oraz przez okrążenie).
func (s *Service) HandleGetFogStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}
	if s.fogGrid == nil || s.pool == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "Silnik siatki odkrywania jest niedostępny.")
		return
	}

	profileID, statusCode, errMsg := s.fogGrid.ValidateProfileOwnership(ctx, userID, r.URL.Query().Get("profile_id"))
	if statusCode != http.StatusOK {
		httpx.WriteError(w, statusCode, errMsg)
		return
	}

	daysRaw := strings.TrimSpace(r.URL.Query().Get("days"))
	stats, err := s.fogGrid.GetStats(ctx, userID, profileID, daysRaw)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania statystyk odkrycia mapy.", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, stats)
}
