package auth

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/httpx"
)

func (s *Service) HandleGetStats(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	ctx := r.Context()
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("refresh") == "true"

	specificProfile := !httpx.IsBlankParam(profileID)
	if specificProfile {
		if !httpx.IsValidUUID(profileID) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
			return
		}
		// Ownership verification prevents cross-user IDOR stats corruption!
		var nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon *float64
		var statsUpdatedAt *time.Time
		var pEpochs, pDays int64
		var pMaxSpeed, pAvgSpeed, pTotalKM, pUniqueKM float64
		var pMinLat, pMaxLat, pMinLon, pMaxLon *float64

		rowErr := s.pool.QueryRow(ctx, `
			SELECT epochs_count, days_count, max_speed_kmh, avg_speed_kmh, total_km, unique_km,
			       min_lat, max_lat, min_lon, max_lon,
			       north_lat, north_lon, south_lat, south_lon, east_lat, east_lon, west_lat, west_lon,
			       stats_updated_at
			FROM profiles
			WHERE profile_id = $1::uuid AND user_id = $2::uuid
		`, profileID, user.UserID).Scan(
			&pEpochs, &pDays, &pMaxSpeed, &pAvgSpeed, &pTotalKM, &pUniqueKM,
			&pMinLat, &pMaxLat, &pMinLon, &pMaxLon,
			&nLat, &nLon, &sLat, &sLon, &eLat, &eLon, &wLat, &wLon,
			&statsUpdatedAt,
		)
		if rowErr != nil {
			if errors.Is(rowErr, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono profilu.")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profilu.", rowErr)
			return
		}

		if !force && statsUpdatedAt != nil {
			resp := map[string]any{
				"epochs_count":  pEpochs,
				"days_count":    pDays,
				"max_speed_kmh": pMaxSpeed,
				"avg_speed_kmh": pAvgSpeed,
				"total_km":      pTotalKM,
				"unique_km":     pUniqueKM,
				"min_lat":       pMinLat,
				"max_lat":       pMaxLat,
				"min_lon":       pMinLon,
				"max_lon":       pMaxLon,
			}
			if nLat != nil && nLon != nil {
				resp["north_point"] = map[string]float64{"lat": *nLat, "lon": *nLon}
			}
			if sLat != nil && sLon != nil {
				resp["south_point"] = map[string]float64{"lat": *sLat, "lon": *sLon}
			}
			if eLat != nil && eLon != nil {
				resp["east_point"] = map[string]float64{"lat": *eLat, "lon": *eLon}
			}
			if wLat != nil && wLon != nil {
				resp["west_point"] = map[string]float64{"lat": *wLat, "lon": *wLon}
			}
			httpx.WriteJSON(w, http.StatusOK, resp)
			return
		}
	}

	var whereProfile string
	var args []any
	if specificProfile {
		whereProfile = "e.profile_id = $1::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid)"
		args = []any{profileID, user.UserID}
	} else {
		whereProfile = "e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $1::uuid)"
		args = []any{user.UserID}
	}

	// Global geodesic calculations: ST_Length(geom_line::geography) and latitude-normalized ~25m cells,
	// with UTC day grouping matching internal/dates.
	query := fmt.Sprintf(`
		WITH filtered AS (
			SELECT
				e.timestamp,
				e.geom AS pt_raw,
				COALESCE(e.geom_snapped, e.geom) AS pt,
				e.geom_snapped,
				e.geom_line,
				COALESCE(e.speed_kmh, 0) AS speed_kmh
			FROM epochs e
			WHERE %s
		),
		unique_cells AS (
			SELECT DISTINCT
				floor(ST_X(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cx,
				floor(ST_Y(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cy,
				cos(radians(ST_Y(geom_snapped))) AS lat_cos
			FROM filtered
			WHERE geom_snapped IS NOT NULL
			  AND ST_Y(geom_snapped) BETWEEN -85.0 AND 85.0
		)
		SELECT
			count(*) AS epochs_count,
			count(DISTINCT (timestamp AT TIME ZONE nnaper_tz())::date) AS days_count,
			COALESCE(round(max(speed_kmh)::numeric, 2), 0) AS max_speed_kmh,
			COALESCE(round(avg(speed_kmh)::numeric, 2), 0) AS avg_speed_kmh,
			COALESCE(round((sum(ST_Length(geom_line::geography)) / 1000.0)::numeric, 2), 0) AS snapped_total_km,
			COALESCE((SELECT round((sum(0.025 * GREATEST(lat_cos, 0.1)))::numeric, 2) FROM unique_cells), 0) AS unique_km,
			round(min(ST_Y(pt_raw))::numeric, 6) AS min_lat,
			round(max(ST_Y(pt_raw))::numeric, 6) AS max_lat,
			round(min(ST_X(pt_raw))::numeric, 6) AS min_lon,
			round(max(ST_X(pt_raw))::numeric, 6) AS max_lon,
			max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]) AS north_pt,
			min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]) AS south_pt,
			max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]) AS east_pt,
			min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]) AS west_pt
		FROM filtered;
	`, whereProfile)

	var epochsCount, daysCount int64
	var maxSpeed, avgSpeed, totalKM, uniqueKM float64
	var minLat, maxLat, minLon, maxLon *float64
	var northPt, southPt, eastPt, westPt []float64

	if err := s.pool.QueryRow(ctx, query, args...).Scan(
		&epochsCount,
		&daysCount,
		&maxSpeed,
		&avgSpeed,
		&totalKM,
		&uniqueKM,
		&minLat,
		&maxLat,
		&minLon,
		&maxLon,
		&northPt,
		&southPt,
		&eastPt,
		&westPt,
	); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania statystyk konta.", err)
		return
	}

	if totalKM == 0 && epochsCount > 1 {
		fallbackDistQuery := fmt.Sprintf(`
			WITH ordered AS (
				SELECT
					COALESCE(e.geom_snapped, e.geom) AS pt,
					LAG(COALESCE(e.geom_snapped, e.geom)) OVER (PARTITION BY e.profile_id, (e.timestamp AT TIME ZONE nnaper_tz())::date ORDER BY e.timestamp ASC) AS prev_pt
				FROM epochs e
				WHERE %s
			)
			SELECT COALESCE(round((sum(ST_Distance(pt::geography, prev_pt::geography)) / 1000.0)::numeric, 2), 0)
			FROM ordered
			WHERE prev_pt IS NOT NULL AND ST_Distance(pt::geography, prev_pt::geography) < 2000;
		`, whereProfile)
		if err := s.pool.QueryRow(ctx, fallbackDistQuery, args...).Scan(&totalKM); err != nil {
			log.Printf("[AUTH STATS WARNING] Fallback distance query failed: %v", err)
		}
	}

	if uniqueKM > totalKM && totalKM > 0 {
		totalKM = uniqueKM
	}

	if specificProfile {
		var nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon *float64
		if len(northPt) == 2 {
			nLat, nLon = &northPt[0], &northPt[1]
		}
		if len(southPt) == 2 {
			sLat, sLon = &southPt[0], &southPt[1]
		}
		if len(eastPt) == 2 {
			eLat, eLon = &eastPt[1], &eastPt[0]
		}
		if len(westPt) == 2 {
			wLat, wLon = &westPt[1], &westPt[0]
		}
		if _, err := s.pool.Exec(ctx, `
			UPDATE profiles
			SET epochs_count = $1, days_count = $2, max_speed_kmh = $3, avg_speed_kmh = $4,
			    total_km = $5, unique_km = $6, min_lat = $7, max_lat = $8, min_lon = $9, max_lon = $10,
			    north_lat = $11, north_lon = $12, south_lat = $13, south_lon = $14,
			    east_lat = $15, east_lon = $16, west_lat = $17, west_lon = $18,
			    stats_updated_at = NOW()
			WHERE profile_id = $19::uuid AND user_id = $20::uuid
		`, epochsCount, daysCount, maxSpeed, avgSpeed, totalKM, uniqueKM,
			minLat, maxLat, minLon, maxLon,
			nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon,
			profileID, user.UserID,
		); err != nil {
			log.Printf("[AUTH STATS WARNING] Failed caching stats for profile %s: %v", profileID, err)
		}
	}

	resp := map[string]any{
		"epochs_count":  epochsCount,
		"days_count":    daysCount,
		"max_speed_kmh": maxSpeed,
		"avg_speed_kmh": avgSpeed,
		"total_km":      totalKM,
		"unique_km":     uniqueKM,
		"min_lat":       minLat,
		"max_lat":       maxLat,
		"min_lon":       minLon,
		"max_lon":       maxLon,
	}
	if len(northPt) == 2 {
		resp["north_point"] = map[string]float64{"lat": northPt[0], "lon": northPt[1]}
	}
	if len(southPt) == 2 {
		resp["south_point"] = map[string]float64{"lat": southPt[0], "lon": southPt[1]}
	}
	if len(eastPt) == 2 {
		resp["east_point"] = map[string]float64{"lat": eastPt[1], "lon": eastPt[0]}
	}
	if len(westPt) == 2 {
		resp["west_point"] = map[string]float64{"lat": westPt[1], "lon": westPt[0]}
	}

	httpx.WriteJSON(w, http.StatusOK, resp)
}
