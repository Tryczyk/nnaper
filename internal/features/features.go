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
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/cache"
	"nnaper/internal/foggrid"
	"nnaper/internal/httpx"
)

const (
	maxHeatmapZoom       = 22
	maxHeatmapDateTokens = 366
)

type Service struct {
	pool    *pgxpool.Pool
	cache   *cache.LRU[[]byte]
	fogGrid *foggrid.Service
}

func (s *Service) SetFogGrid(fg *foggrid.Service) {
	if s == nil {
		return
	}
	s.fogGrid = fg
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{
		pool: pool,
		cache: cache.NewLRU[[]byte](4096, 64<<20, 0, func(b []byte) int64 {
			return int64(len(b))
		}),
	}
}

func (s *Service) ClearCache() {
	if s == nil {
		return
	}
	if s.cache != nil {
		s.cache.Clear()
	}
	if s.fogGrid != nil {
		s.fogGrid.InvalidateOSM()
	}
}

func (s *Service) ClearUserCache(userID string) {
	if s == nil || userID == "" {
		return
	}
	if s.cache != nil {
		s.cache.InvalidatePrefix("u:" + userID + "|")
	}
	if s.fogGrid != nil {
		s.fogGrid.InvalidateUser(userID)
	}
}

// CacheStats zwraca liczbę wpisów oraz szacowane zużycie pamięci cache heatmapy/Fog of War.
func (s *Service) CacheStats() (int, int64) {
	if s == nil || s.cache == nil {
		return 0, 0
	}
	return s.cache.Len(), s.cache.Bytes()
}

func validTileCoords(z, x, y int) bool {
	if z < 0 || z > maxHeatmapZoom || x < 0 || y < 0 {
		return false
	}
	limit := 1 << z
	return x < limit && y < limit
}

// normalizedEffectiveMax skaluje próg nasycenia heatmapy logarytmicznie wg zoomu,
// zapobiegając przepalaniu gęsto odwiedzanych węzłów przy niskich i średnich powiększeniach,
// przy zachowaniu wyraźnej widoczności pojedynczych przejazdów.
func normalizedEffectiveMax(z int, userMax float64) float64 {
	if userMax > 0 {
		return userMax
	}
	if z <= 8 {
		return 48.0
	}
	if z >= 16 {
		return 12.0
	}
	scaled := 48.0 * math.Pow(0.84, float64(z-8))
	if scaled < 12.0 {
		return 12.0
	}
	return math.Round(scaled*10) / 10
}

// heatmapColorForDensity maps smoothed density values onto a logarithmic thermal palette
// starting at pure green (#10b981) for single-pass tracks (no blue edge halo) up to red (#ef4444).
func heatmapColorForDensity(val, maxVal float64) color.NRGBA {
	if val <= 0.22 {
		return color.NRGBA{R: 0, G: 0, B: 0, A: 0}
	}
	if maxVal <= 1.0 {
		return color.NRGBA{R: 16, G: 185, B: 129, A: 185}
	}
	if val >= maxVal {
		return color.NRGBA{R: 239, G: 68, B: 68, A: 240}
	}

	t := math.Log(1.0+val) / math.Log(1.0+maxVal)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}

	var r, g, b uint8
	switch {
	case t < 0.35:
		u := t / 0.35
		r = uint8(16.0 + u*(34.0-16.0))
		g = uint8(185.0 + u*(197.0-185.0))
		b = uint8(129.0 + u*(94.0-129.0))
	case t < 0.62:
		u := (t - 0.35) / 0.27
		r = uint8(34.0 + u*(234.0-34.0))
		g = uint8(197.0 + u*(179.0-197.0))
		b = uint8(94.0 + u*(8.0-94.0))
	case t < 0.84:
		u := (t - 0.62) / 0.22
		r = uint8(234.0 + u*(249.0-234.0))
		g = uint8(179.0 + u*(115.0-179.0))
		b = uint8(8.0 + u*(22.0-8.0))
	default:
		u := (t - 0.84) / 0.16
		r = uint8(249.0 + u*(239.0-249.0))
		g = uint8(115.0 + u*(68.0-115.0))
		b = uint8(22.0 + u*(68.0-22.0))
	}

	alpha := uint8(math.Min(240.0, 120.0+t*120.0))
	return color.NRGBA{R: r, G: g, B: b, A: alpha}
}

func (s *Service) buildHeatmapQueryConditions(r *http.Request, userID string, startArg int) (string, []any, error) {
	var whereClauses []string
	var args []any

	q := r.URL.Query()
	profileID := strings.TrimSpace(q.Get("profile_id"))
	days := strings.TrimSpace(q.Get("days"))
	filterStops := q.Get("filter_stops") != "false" && q.Get("mode") != "dwell"

	nextArg := startArg
	if !httpx.IsBlankParam(profileID) {
		if !httpx.IsValidUUID(profileID) {
			return "", nil, fmt.Errorf("nieprawidłowy identyfikator profilu")
		}
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1))
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg))
		args = append(args, userID)
		nextArg++
	}

	if filterStops {
		whereClauses = append(whereClauses, "(e.speed_kmh IS NULL OR e.speed_kmh >= 2.0 OR e.timestamp IS NULL)")
	}

	if days != "" && days != "all" && days != "0" && days != "all-history" && days != "__all__" && days != "__none__" && days != "none" && days != "empty" && days != "false" {
		rawParts := strings.Split(days, ",")
		if len(rawParts) > maxHeatmapDateTokens {
			return "", nil, fmt.Errorf("zbyt wiele filtrów dat")
		}
		var validDates, yearList, monthList []string
		hasNullDate := false
		for _, d := range rawParts {
			d = strings.TrimSpace(d)
			if d == "" || d == "none" || d == "__none__" {
				continue
			}
			if d == "None" || d == "null" {
				hasNullDate = true
			} else if _, ok := httpx.ParseYear(d); ok {
				if len(yearList) < 25 {
					yearList = append(yearList, d)
				}
			} else if _, _, ok := httpx.ParseYearMonth(d); ok {
				if len(monthList) < 60 {
					monthList = append(monthList, d)
				}
			} else if _, ok := httpx.ParseDateYYYYMMDD(d); ok {
				validDates = append(validDates, d)
			} else {
				return "", nil, fmt.Errorf("nieprawidłowy format daty w parametrze days")
			}
		}

		var dateConds []string
		if len(validDates) > 0 {
			dateConds = append(dateConds, fmt.Sprintf("((e.timestamp AT TIME ZONE nnaper_tz())::date = ANY($%d::date[]))", nextArg))
			args = append(args, validDates)
			nextArg++
		}
		for _, yr := range yearList {
			dateConds = append(dateConds, fmt.Sprintf(
				"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE nnaper_tz()))",
				nextArg, nextArg,
			))
			args = append(args, yr+"-01-01")
			nextArg++
		}
		for _, mo := range monthList {
			dateConds = append(dateConds, fmt.Sprintf(
				"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE nnaper_tz()))",
				nextArg, nextArg,
			))
			args = append(args, mo+"-01")
			nextArg++
		}
		if hasNullDate {
			dateConds = append(dateConds, "(e.timestamp IS NULL)")
		}
		if len(dateConds) > 0 {
			whereClauses = append(whereClauses, fmt.Sprintf("(%s)", strings.Join(dateConds, " OR ")))
		}
	}

	return strings.Join(whereClauses, " AND "), args, nil
}

// HandleGetHeatmapVectorTile serves WebGL MVT tiles for the MapLibre heatmap layer.
func (s *Service) HandleGetHeatmapVectorTile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}

	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))
	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka.")
		return
	}

	snapped := r.URL.Query().Get("snapped") == "true"
	activeGeom := "e.geom"
	if snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	whereSQL, queryArgs, err := s.buildHeatmapQueryConditions(r, userID, 4)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	days := strings.TrimSpace(r.URL.Query().Get("days"))
	filterStops := r.URL.Query().Get("filter_stops") != "false" && r.URL.Query().Get("mode") != "dwell"
	cacheKey := fmt.Sprintf("u:%s|heat_mvt|%s|%d/%d/%d|%s|%t|%t", userID, profileID, z, x, y, days, filterStops, snapped)

	if cached, ok := s.cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "private, max-age=600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	args := append([]any{z, x, y}, queryArgs...)
	gridDiv := 64.0
	if z >= 14 {
		gridDiv = 128.0
	}

	sqlQuery := fmt.Sprintf(`
		WITH bounds AS (
			SELECT ST_TileEnvelope($1, $2, $3) AS geom
		),
		grid AS (
			SELECT (ST_XMax(bounds.geom) - ST_XMin(bounds.geom)) / %f AS sz
			FROM bounds
		),
		agg AS (
			SELECT
				ST_Centroid(ST_Collect(ST_Transform(%s, 3857))) AS geom_pt,
				COUNT(*)::int AS cnt,
				COUNT(DISTINCT date_trunc('hour', COALESCE(e.timestamp, '2000-01-01'::timestamptz)))::int AS weight
			FROM epochs e, bounds, grid
			WHERE %s
			  AND %s && ST_Transform(bounds.geom, 4326)
			GROUP BY ST_SnapToGrid(ST_Transform(%s, 3857), grid.sz)
		),
		tile_features AS (
			SELECT
				cnt AS count,
				weight,
				ST_AsMVTGeom(geom_pt, bounds.geom, 4096, 256, TRUE) AS geom
			FROM agg, bounds
			WHERE geom_pt IS NOT NULL
		)
		SELECT COALESCE(ST_AsMVT(tile_features, 'heatmap', 4096, 'geom'), ''::bytea)
		FROM tile_features
		WHERE geom IS NOT NULL;
	`, gridDiv, activeGeom, whereSQL, activeGeom, activeGeom)

	var tileBytes []byte
	if err := s.pool.QueryRow(ctx, sqlQuery, args...).Scan(&tileBytes); err != nil {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("[HEATMAP MVT ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		}
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if len(tileBytes) > 0 {
		s.cache.Set(cacheKey, tileBytes)
	}
	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "private, max-age=600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(tileBytes)
}

// HandleGetHeatmapTile renders a 256x256 PNG heatmap tile aligned in Web Mercator (EPSG:3857)
// with a 1-cell border margin around the tile to prevent visible tile-edge seams during 3x3 Gaussian blur.
func (s *Service) HandleGetHeatmapTile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))

	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))
	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka.")
		return
	}

	const tileSize = 256
	const gridRes = 128
	const pad = 4
	const paddedRes = gridRes + 2*pad

	img := image.NewNRGBA(image.Rect(0, 0, tileSize, tileSize))
	if userID == "" {
		writePNG(w, img, "no-store")
		return
	}

	whereSQL, queryArgs, err := s.buildHeatmapQueryConditions(r, userID, 7)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	snapped := r.URL.Query().Get("snapped") == "true"
	activeGeom := "e.geom"
	if snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	var userMax float64
	if gMaxStr := r.URL.Query().Get("max_count"); gMaxStr != "" {
		if gm, parseErr := strconv.ParseFloat(gMaxStr, 64); parseErr == nil && !math.IsNaN(gm) && !math.IsInf(gm, 0) && gm > 0 && gm <= 100000 {
			userMax = gm
		}
	}
	effectiveMax := normalizedEffectiveMax(z, userMax)

	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	days := strings.TrimSpace(r.URL.Query().Get("days"))
	filterStops := r.URL.Query().Get("filter_stops") != "false" && r.URL.Query().Get("mode") != "dwell"
	cacheKey := fmt.Sprintf("u:%s|heat_png|%s|%d/%d/%d|%s|%t|%t|%.2f", userID, profileID, z, x, y, days, filterStops, snapped, effectiveMax)

	if cached, ok := s.cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	// Bin directly in EPSG:3857 (Web Mercator) with a 4-cell margin for seamless radial Gaussian splatting.
	args := append([]any{z, x, y, gridRes, paddedRes, pad}, queryArgs...)
	query := fmt.Sprintf(`
		WITH bounds AS (
			SELECT ST_TileEnvelope($1, $2, $3) AS geom
		),
		expanded AS (
			SELECT
				ST_XMin(geom) - (ST_XMax(geom) - ST_XMin(geom)) * ($6::double precision / $4::double precision) AS min_x,
				ST_XMax(geom) + (ST_XMax(geom) - ST_XMin(geom)) * ($6::double precision / $4::double precision) AS max_x,
				ST_YMin(geom) - (ST_YMax(geom) - ST_YMin(geom)) * ($6::double precision / $4::double precision) AS min_y,
				ST_YMax(geom) + (ST_YMax(geom) - ST_YMin(geom)) * ($6::double precision / $4::double precision) AS max_y
			FROM bounds
		),
		exp_env AS (
			SELECT min_x, max_x, min_y, max_y,
			       ST_Transform(ST_MakeEnvelope(min_x, min_y, max_x, max_y, 3857), 4326) AS env4326
			FROM expanded
		)
		SELECT
			width_bucket(ST_X(ST_Transform(%s, 3857)), exp_env.min_x, exp_env.max_x, $5) AS bx,
			width_bucket(ST_Y(ST_Transform(%s, 3857)), exp_env.min_y, exp_env.max_y, $5) AS by,
			GREATEST(
				COUNT(DISTINCT date_trunc('hour', COALESCE(e.timestamp, '2000-01-01'::timestamptz))),
				LEAST(COUNT(*), 3)
			)::int AS cnt
		FROM epochs e, exp_env
		WHERE %s
		  AND %s && exp_env.env4326
		GROUP BY bx, by;
	`, activeGeom, activeGeom, whereSQL, activeGeom)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("[HEATMAP PNG ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		}
		writePNG(w, img, "no-store")
		return
	}
	defer rows.Close()

	var grid [paddedRes][paddedRes]float64
	var peakCell float64
	hasData := false
	for rows.Next() {
		var bx, by int
		var cnt int64
		if err := rows.Scan(&bx, &by, &cnt); err == nil {
			if bx >= 1 && bx <= paddedRes && by >= 1 && by <= paddedRes && cnt > 0 {
				v := float64(cnt)
				grid[by-1][bx-1] = v
				if v > peakCell {
					peakCell = v
				}
				hasData = true
			}
		}
	}
	if userMax <= 0 && peakCell > effectiveMax {
		effectiveMax = math.Sqrt(effectiveMax * peakCell)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[HEATMAP PNG ROWS ERROR] z=%d x=%d y=%d: %v", z, x, y, err)
		writePNG(w, img, "no-store")
		return
	}

	if hasData {
		// Tight peak-preserving radial Gaussian splatting (sigma=1.05, r<=2.1 cells) so single-pass
		// tracks stay crisp green along the road core without a wide blurry halo.
		const sigma = 1.05
		const twoSigmaSq = 2.0 * sigma * sigma
		var kernel [2*pad + 1][2*pad + 1]float64
		for dy := -pad; dy <= pad; dy++ {
			for dx := -pad; dx <= pad; dx++ {
				d2 := float64(dx*dx + dy*dy)
				if d2 <= 4.5 {
					kernel[dy+pad][dx+pad] = math.Exp(-d2 / twoSigmaSq)
				}
			}
		}
		var smoothed [gridRes][gridRes]float64
		for py := 0; py < paddedRes; py++ {
			for px := 0; px < paddedRes; px++ {
				v := grid[py][px]
				if v <= 0 {
					continue
				}
				for dy := -pad; dy <= pad; dy++ {
					gy := py + dy - pad
					if gy < 0 || gy >= gridRes {
						continue
					}
					for dx := -pad; dx <= pad; dx++ {
						gx := px + dx - pad
						if gx < 0 || gx >= gridRes {
							continue
						}
						w := kernel[dy+pad][dx+pad]
						if w > 0 {
							// Combine using peak-preserving smooth accumulation so single passes stay bright
							// while dense intersections still ramp up cleanly.
							contrib := v * w
							if contrib > smoothed[gy][gx] {
								smoothed[gy][gx] = contrib + 0.25*smoothed[gy][gx]
							} else {
								smoothed[gy][gx] += 0.25 * contrib
							}
						}
					}
				}
			}
		}

		ratio := float64(gridRes) / float64(tileSize)
		for py := 0; py < tileSize; py++ {
			gyFloat := float64(tileSize-1-py) * ratio
			gy0 := int(gyFloat)
			gy1 := gy0 + 1
			if gy1 >= gridRes {
				gy1 = gridRes - 1
			}
			fy := gyFloat - float64(gy0)

			for px := 0; px < tileSize; px++ {
				gxFloat := float64(px) * ratio
				gx0 := int(gxFloat)
				gx1 := gx0 + 1
				if gx1 >= gridRes {
					gx1 = gridRes - 1
				}
				fx := gxFloat - float64(gx0)

				val := (1-fx)*(1-fy)*smoothed[gy0][gx0] +
					fx*(1-fy)*smoothed[gy0][gx1] +
					(1-fx)*fy*smoothed[gy1][gx0] +
					fx*fy*smoothed[gy1][gx1]

				if val > 0.22 {
					col := heatmapColorForDensity(val, effectiveMax)
					if col.A > 0 {
						img.SetNRGBA(px, py, col)
					}
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd kodowania kafelka heatmapy.", err)
		return
	}
	bytesData := buf.Bytes()
	if hasData {
		s.cache.Set(cacheKey, bytesData)
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bytesData)
}

func writePNG(w http.ResponseWriter, img image.Image, cacheControl string) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// HandleGetHeatmapGrid returns aggregated heatmap cell counts for a requested geographic bounding box.
func (s *Service) HandleGetHeatmapGrid(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"max_count":    0,
			"total_points": 0,
			"cells":        []any{},
		})
		return
	}

	q := r.URL.Query()
	minLat, e1 := strconv.ParseFloat(q.Get("min_lat"), 64)
	minLon, e2 := strconv.ParseFloat(q.Get("min_lon"), 64)
	maxLat, e3 := strconv.ParseFloat(q.Get("max_lat"), 64)
	maxLon, e4 := strconv.ParseFloat(q.Get("max_lon"), 64)
	validBBox := e1 == nil && e2 == nil && e3 == nil && e4 == nil &&
		!math.IsNaN(minLat) && !math.IsNaN(minLon) && !math.IsNaN(maxLat) && !math.IsNaN(maxLon) &&
		minLat >= -90 && maxLat <= 90 && minLon >= -180 && maxLon <= 180 &&
		minLat < maxLat && minLon < maxLon
	if !validBBox {
		// Global fallback instead of hardcoded Pomorskie bbox.
		minLon, minLat, maxLon, maxLat = -180.0, -85.0, 180.0, 85.0
	}

	cols := 160
	rowsCount := 120
	if cStr := q.Get("cols"); cStr != "" {
		if v, err := strconv.Atoi(cStr); err == nil && v >= 16 && v <= 512 {
			cols = v
		}
	}
	if rStr := q.Get("rows"); rStr != "" {
		if v, err := strconv.Atoi(rStr); err == nil && v >= 16 && v <= 512 {
			rowsCount = v
		}
	}

	snapped := q.Get("snapped") == "true"
	activeGeom := "e.geom"
	if snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	whereSQL, queryArgs, err := s.buildHeatmapQueryConditions(r, userID, 7)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	args := append([]any{minLon, maxLon, minLat, maxLat, cols, rowsCount}, queryArgs...)

	query := fmt.Sprintf(`
		SELECT
			width_bucket(ST_X(%s), $1, $2, $5) AS bx,
			width_bucket(ST_Y(%s), $3, $4, $6) AS by,
			count(*) AS cnt
		FROM epochs e
		WHERE %s
		  AND %s && ST_MakeEnvelope($1, $3, $2, $4, 4326)
		GROUP BY bx, by;
	`, activeGeom, activeGeom, whereSQL, activeGeom)

	dbRows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania heatmapy.", err)
		return
	}
	defer dbRows.Close()

	type gridCell struct {
		X      int     `json:"x"`
		Y      int     `json:"y"`
		MinLon float64 `json:"min_lon"`
		MinLat float64 `json:"min_lat"`
		MaxLon float64 `json:"max_lon"`
		MaxLat float64 `json:"max_lat"`
		Count  int64   `json:"count"`
	}

	stepLon := (maxLon - minLon) / float64(cols)
	stepLat := (maxLat - minLat) / float64(rowsCount)

	cells := make([]gridCell, 0)
	var maxCnt, totalPts int64
	for dbRows.Next() {
		var bx, by int
		var cnt int64
		if err := dbRows.Scan(&bx, &by, &cnt); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu komórek heatmapy.", err)
			return
		}
		if bx >= 1 && bx <= cols && by >= 1 && by <= rowsCount && cnt > 0 {
			cMinLon := minLon + float64(bx-1)*stepLon
			cMinLat := minLat + float64(by-1)*stepLat
			cells = append(cells, gridCell{
				X:      bx - 1,
				Y:      by - 1,
				MinLon: cMinLon,
				MinLat: cMinLat,
				MaxLon: cMinLon + stepLon,
				MaxLat: cMinLat + stepLat,
				Count:  cnt,
			})
			totalPts += cnt
			if cnt > maxCnt {
				maxCnt = cnt
			}
		}
	}
	if err := dbRows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji komórek heatmapy.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"cols":         cols,
		"rows":         rowsCount,
		"max_count":    maxCnt,
		"total_points": totalPts,
		"cells":        cells,
	})
}
