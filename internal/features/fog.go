package features

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	fogTileSize   = 256
	fogGridRes    = 128
	fogMaxAlpha   = 175.0
	fogColorR     = 6
	fogColorG     = 11
	fogColorB     = 23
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

// HandleGetFogTile renderuje serwerowy kafelek 256x256 PNG (EPSG:3857) z maską Mgły Wojny
// wycinającą odkryte przez użytkownika ślady GPS bez obciążania głównego wątku UI.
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

	whereSQL, queryArgs, err := s.buildHeatmapQueryConditions(r, userID, 6)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	brushCells := fogBrushRadiusCells(z)
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	days := strings.TrimSpace(r.URL.Query().Get("days"))
	cacheKey := fmt.Sprintf("u:%s|fog_png|%s|%d/%d/%d|%s|%d", userID, profileID, z, x, y, days, brushCells)

	if cached, ok := s.cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	if s.pool == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "Baza danych niedostępna.")
		return
	}

	paddedRes := fogGridRes + 2*brushCells
	args := append([]any{z, x, y, fogGridRes, paddedRes}, queryArgs...)
	query := fmt.Sprintf(`
		WITH bounds AS (
			SELECT ST_TileEnvelope($1, $2, $3) AS geom
		),
		expanded AS (
			SELECT
				ST_XMin(geom) - ((ST_XMax(geom) - ST_XMin(geom)) * %d::double precision) / $4::double precision AS min_x,
				ST_XMax(geom) + ((ST_XMax(geom) - ST_XMin(geom)) * %d::double precision) / $4::double precision AS max_x,
				ST_YMin(geom) - ((ST_YMax(geom) - ST_YMin(geom)) * %d::double precision) / $4::double precision AS min_y,
				ST_YMax(geom) + ((ST_YMax(geom) - ST_YMin(geom)) * %d::double precision) / $4::double precision AS max_y
			FROM bounds
		),
		exp_env AS (
			SELECT min_x, max_x, min_y, max_y,
			       ST_Transform(ST_MakeEnvelope(min_x, min_y, max_x, max_y, 3857), 4326) AS env4326
			FROM expanded
		)
		SELECT DISTINCT
			width_bucket(ST_X(ST_Transform(COALESCE(e.geom_snapped, e.geom), 3857)), exp_env.min_x, exp_env.max_x, $5) AS bx,
			width_bucket(ST_Y(ST_Transform(COALESCE(e.geom_snapped, e.geom), 3857)), exp_env.min_y, exp_env.max_y, $5) AS by
		FROM epochs e, exp_env
		WHERE %s
		  AND COALESCE(e.geom_snapped, e.geom) && exp_env.env4326;
	`, brushCells, brushCells, brushCells, brushCells, whereSQL)

	rows, err := s.pool.Query(ctx, query, args...)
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
	defer rows.Close()

	centers := make([][2]int, 0, 64)
	for rows.Next() {
		var bx, by int
		if scanErr := rows.Scan(&bx, &by); scanErr == nil {
			gx := (bx - 1) - brushCells
			gy := (by - 1) - brushCells
			if gx >= -brushCells && gx < fogGridRes+brushCells && gy >= -brushCells && gy < fogGridRes+brushCells {
				centers = append(centers, [2]int{gx, gy})
			}
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[FOG PNG ROWS ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fogSolidTilePNG)
		return
	}

	pngBytes, err := renderFogTilePNG(centers, brushCells)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd kodowania kafelka Mgły Wojny.", err)
		return
	}
	s.cache.Set(cacheKey, pngBytes)

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}
