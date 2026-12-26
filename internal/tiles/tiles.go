package tiles

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/cache"
	"nnaper/internal/httpx"
)

const (
	maxTileZoom       = 22
	maxAtomicFeatures = 50000
	maxTileDateTokens = 366
)

type Service struct {
	pool  *pgxpool.Pool
	cache *cache.LRU[[]byte]
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{
		pool: pool,
		cache: cache.NewLRU[[]byte](8192, 64<<20, 0, func(b []byte) int64 {
			return int64(len(b))
		}),
	}
}

func (s *Service) ClearCache() {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.Clear()
}

func (s *Service) ClearUserCache(userID string) {
	if s == nil || s.cache == nil || userID == "" {
		return
	}
	s.cache.InvalidatePrefix("u:" + userID + "|")
}

// CacheStats zwraca liczbę wpisów oraz szacowane zużycie pamięci cache kafelków tras.
func (s *Service) CacheStats() (int, int64) {
	if s == nil || s.cache == nil {
		return 0, 0
	}
	return s.cache.Len(), s.cache.Bytes()
}

func (s *Service) HandleClearCache(w http.ResponseWriter, r *http.Request) {
	userID := auth.GetAuthUserID(r.Context(), s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagana autoryzacja.")
		return
	}

	s.ClearUserCache(userID)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": "Pamięć podręczna kafelków użytkownika została wyczyszczona.",
	})
}

func validTileCoords(z, x, y int) bool {
	if z < 0 || z > maxTileZoom || x < 0 || y < 0 {
		return false
	}
	limit := 1 << z
	return x < limit && y < limit
}

func (s *Service) HandleGetTrackTile(w http.ResponseWriter, r *http.Request) {
	userID := auth.GetAuthUserID(r.Context(), s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		// Guest mode: empty track tile, no private user data exposed.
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

	query := r.URL.Query()
	daysRaw := strings.TrimSpace(query.Get("days"))
	snapped := query.Get("snapped") == "true"
	mode := strings.TrimSpace(query.Get("mode"))
	switch mode {
	case "", "raw":
		if snapped {
			mode = "snapped"
		} else {
			mode = "raw"
		}
	case "snapped", "osm":
	default:
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy tryb kafelka.")
		return
	}

	profileID := strings.TrimSpace(query.Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	// Prevent global zoom=0 atomic=true DoS: atomic mode is only allowed at z >= 13.
	isAtomic := z >= 14 || (query.Get("atomic") == "true" && z >= 13)

	// Parse & validate date tokens before constructing cache key (prevents cache eviction pollution).
	var validDates, yearList, monthList []string
	hasNullDate := false
	daysMode := "all"
	switch daysRaw {
	case "", "all", "0", "all-history":
		daysMode = "all"
	case "__none__", "none", "empty", "false":
		daysMode = "none"
	default:
		daysMode = "filtered"
		parts := strings.Split(daysRaw, ",")
		if len(parts) > maxTileDateTokens {
			httpx.WriteError(w, http.StatusBadRequest, "Zbyt wiele filtrów dat w jednym żądaniu.")
			return
		}
		for _, d := range parts {
			d = strings.TrimSpace(d)
			if d == "" {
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
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format daty w parametrze days.")
				return
			}
		}
	}

	cacheKey := fmt.Sprintf("u:%s|p:%s|%d/%d/%d|%s|%s|%t", userID, profileID, z, x, y, mode, daysRaw, isAtomic)
	if cached, ok := s.cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "private, max-age=1800, stale-while-revalidate=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	if daysMode == "none" {
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.WriteHeader(http.StatusOK)
		return
	}

	args := []any{z, x, y}
	nextArg := 4

	var activeGeom, latLonFields string
	var whereClauses []string

	switch mode {
	case "osm":
		activeGeom = "e.geom_line"
		whereClauses = append(whereClauses,
			"e.geom_line IS NOT NULL",
			"e.geom_snapped IS NOT NULL",
			"(COALESCE(e.speed_kmh, 10) >= 3.5 OR e.timestamp IS NULL)",
			"ST_DWithin(e.geom::geography, e.geom_snapped::geography, 20.0)",
			"ST_Length(e.geom_line::geography) BETWEEN 1.5 AND 50.0",
			"e.geom_line && ST_Transform(ST_TileEnvelope($1, $2, $3), 4326)",
		)
		latLonFields = "NULL::numeric AS latitude, NULL::numeric AS longitude,"
	case "snapped":
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
		whereClauses = append(whereClauses,
			fmt.Sprintf("%s && ST_Transform(ST_TileEnvelope($1, $2, $3), 4326)", activeGeom),
		)
		latLonFields = fmt.Sprintf("round(ST_Y(%s)::numeric, 6) AS latitude, round(ST_X(%s)::numeric, 6) AS longitude,", activeGeom, activeGeom)
	default:
		activeGeom = "e.geom"
		whereClauses = append(whereClauses,
			fmt.Sprintf("%s && ST_Transform(ST_TileEnvelope($1, $2, $3), 4326)", activeGeom),
		)
		latLonFields = fmt.Sprintf("round(ST_Y(%s)::numeric, 6) AS latitude, round(ST_X(%s)::numeric, 6) AS longitude,", activeGeom, activeGeom)
	}

	if profileID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1))
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg))
		args = append(args, userID)
		nextArg++
	}

	if daysMode == "filtered" {
		var dateConditions []string
		if len(validDates) > 0 {
			minDate, maxDate := validDates[0], validDates[0]
			for _, vd := range validDates {
				if vd < minDate {
					minDate = vd
				}
				if vd > maxDate {
					maxDate = vd
				}
			}
			dateConditions = append(dateConditions, fmt.Sprintf(
				"((e.timestamp AT TIME ZONE nnaper_tz())::date = ANY($%d::date[]) AND e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz()))",
				nextArg, nextArg+1, nextArg+2,
			))
			args = append(args, validDates, minDate, maxDate)
			nextArg += 3
		}
		for _, yr := range yearList {
			dateConditions = append(dateConditions, fmt.Sprintf(
				"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE nnaper_tz()))",
				nextArg, nextArg,
			))
			args = append(args, yr+"-01-01")
			nextArg++
		}
		for _, mo := range monthList {
			dateConditions = append(dateConditions, fmt.Sprintf(
				"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE nnaper_tz()))",
				nextArg, nextArg,
			))
			args = append(args, mo+"-01")
			nextArg++
		}
		if hasNullDate {
			dateConditions = append(dateConditions, "(e.timestamp IS NULL)")
		}
		if len(dateConditions) > 0 {
			whereClauses = append(whereClauses, fmt.Sprintf("(%s)", strings.Join(dateConditions, " OR ")))
		} else {
			whereClauses = append(whereClauses, "FALSE")
		}
	}

	whereSQL := strings.Join(whereClauses, " AND ")

	var sqlQuery string
	if mode == "osm" {
		// Higher zoom = finer precision (fixed inverted snapGrid).
		snapGrid := "0.00003"
		if z >= 15 {
			snapGrid = "0.000005"
		} else if z >= 12 {
			snapGrid = "0.000015"
		}
		sqlQuery = fmt.Sprintf(`
			WITH bounds AS (
				SELECT ST_TileEnvelope($1, $2, $3) AS geom
			),
			grouped_lines AS (
				SELECT
					min(e.epoch_id::text) AS epoch_id,
					COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None') AS day,
					min(to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')) AS timestamp,
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24'), 'None') AS h,
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24:MI'), 'None') AS m,
					min(COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24:MI:SS'), 'None')) AS s,
					NULL::numeric AS latitude,
					NULL::numeric AS longitude,
					ST_LineMerge(ST_SnapToGrid(ST_Collect(e.geom_line), %s)) AS continuous_geom
				FROM epochs e
				WHERE %s
				GROUP BY
					COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None'),
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24'), 'None'),
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24:MI'), 'None')
			),
			tile_features AS (
				SELECT
					epoch_id, day, timestamp, h, m, s, latitude, longitude,
					ST_AsMVTGeom(
						ST_Transform(continuous_geom, 3857),
						bounds.geom,
						4096,
						256,
						TRUE
					) AS geom
				FROM grouped_lines
				CROSS JOIN bounds
				WHERE continuous_geom IS NOT NULL AND NOT ST_IsEmpty(continuous_geom)
			)
			SELECT COALESCE(ST_AsMVT(tile_features, 'gps-track', 4096, 'geom'), ''::bytea)
			FROM tile_features
			WHERE geom IS NOT NULL;
		`, snapGrid, whereSQL)
	} else if !isAtomic {
		gridSize := 360.0 / (float64(uint64(1)<<z) * 1024.0)
		if z <= 7 {
			gridSize = 360.0 / (float64(uint64(1)<<z) * 512.0)
		}
		gridArg := nextArg
		args = append(args, gridSize)
		nextArg++

		if daysMode == "all" {
			sqlQuery = fmt.Sprintf(`
				WITH bounds AS (
					SELECT ST_TileEnvelope($1, $2, $3) AS geom
				),
				decimated AS (
					SELECT DISTINCT ON (ST_SnapToGrid(%s, $%d))
						COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None') AS day,
						%s AS geom_pt
					FROM epochs e
					WHERE %s
					ORDER BY ST_SnapToGrid(%s, $%d), e.timestamp ASC
				),
				tile_features AS (
					SELECT
						NULL::text AS epoch_id,
						day,
						NULL::text AS timestamp,
						NULL::text AS h,
						NULL::text AS m,
						NULL::text AS s,
						NULL::numeric AS latitude,
						NULL::numeric AS longitude,
						ST_AsMVTGeom(
							ST_Transform(geom_pt, 3857),
							bounds.geom,
							4096,
							256,
							TRUE
						) AS geom
					FROM decimated
					CROSS JOIN bounds
				)
				SELECT COALESCE(ST_AsMVT(tile_features, 'gps-track', 4096, 'geom'), ''::bytea)
				FROM tile_features
				WHERE geom IS NOT NULL;
			`, activeGeom, gridArg, activeGeom, whereSQL, activeGeom, gridArg)
		} else {
			sqlQuery = fmt.Sprintf(`
				WITH bounds AS (
					SELECT ST_TileEnvelope($1, $2, $3) AS geom
				),
				decimated AS (
					SELECT DISTINCT ON (
						ST_SnapToGrid(%s, $%d),
						COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None')
					)
						COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None') AS day,
						%s AS geom_pt
					FROM epochs e
					WHERE %s
					ORDER BY ST_SnapToGrid(%s, $%d), COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None'), e.timestamp ASC
				),
				tile_features AS (
					SELECT
						NULL::text AS epoch_id,
						day,
						NULL::text AS timestamp,
						NULL::text AS h,
						NULL::text AS m,
						NULL::text AS s,
						NULL::numeric AS latitude,
						NULL::numeric AS longitude,
						ST_AsMVTGeom(
							ST_Transform(geom_pt, 3857),
							bounds.geom,
							4096,
							256,
							TRUE
						) AS geom
					FROM decimated
					CROSS JOIN bounds
				)
				SELECT COALESCE(ST_AsMVT(tile_features, 'gps-track', 4096, 'geom'), ''::bytea)
				FROM tile_features
				WHERE geom IS NOT NULL;
			`, activeGeom, gridArg, activeGeom, whereSQL, activeGeom, gridArg)
		}
	} else {
		sqlQuery = fmt.Sprintf(`
			WITH bounds AS (
				SELECT ST_TileEnvelope($1, $2, $3) AS geom
			),
			limited AS (
				SELECT
					e.epoch_id::text AS epoch_id,
					COALESCE((e.timestamp AT TIME ZONE nnaper_tz())::date::text, 'None') AS day,
					to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS timestamp,
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24'), 'None') AS h,
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24:MI'), 'None') AS m,
					COALESCE(to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'YYYY-MM-DD"T"HH24:MI:SS'), 'None') AS s,
					%s
					%s AS raw_geom
				FROM epochs e
				WHERE %s
				LIMIT %d
			),
			tile_features AS (
				SELECT
					epoch_id, day, timestamp, h, m, s, latitude, longitude,
					ST_AsMVTGeom(
						ST_Transform(raw_geom, 3857),
						bounds.geom,
						4096,
						256,
						TRUE
					) AS geom
				FROM limited
				CROSS JOIN bounds
			)
			SELECT COALESCE(ST_AsMVT(tile_features, 'gps-track', 4096, 'geom'), ''::bytea)
			FROM tile_features
			WHERE geom IS NOT NULL;
		`, latLonFields, activeGeom, whereSQL, maxAtomicFeatures)
	}

	ctx := r.Context()
	var tileBytes []byte
	if err := s.pool.QueryRow(ctx, sqlQuery, args...).Scan(&tileBytes); err != nil {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("[TILES ERROR] z=%d x=%d y=%d mode=%s: %v", z, x, y, mode, err)
		}
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if tileBytes == nil {
		tileBytes = []byte{}
	}
	if len(tileBytes) > 0 {
		s.cache.Set(cacheKey, tileBytes)
	}

	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "private, max-age=1800, stale-while-revalidate=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(tileBytes)
}
