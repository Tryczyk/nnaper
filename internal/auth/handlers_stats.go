package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/httpx"
	"nnaper/internal/profilestats"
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

		readProfile := func() error {
			return s.pool.QueryRow(ctx, `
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
		}
		rowErr := readProfile()
		if rowErr == nil && (force || statsUpdatedAt == nil) {
			if err := profilestats.Refresh(ctx, s.pool, profileID); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania statystyk profilu.", err)
				return
			}
			rowErr = readProfile()
		}
		if rowErr != nil {
			if errors.Is(rowErr, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono profilu.")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profilu.", rowErr)
			return
		}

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

	query := `
		WITH filtered AS (
			SELECT
				e.profile_id,
				e.timestamp,
				e.geom AS pt_raw,
				COALESCE(e.geom_snapped, e.geom) AS pt,
				e.geom_snapped,
				e.geom_line,
				COALESCE(e.speed_kmh, 0) AS speed_kmh
			FROM epochs e
			WHERE e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $1::uuid)
		),
		distance AS (` + profilestats.DistanceSQL + `),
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
			(SELECT km FROM distance) AS total_km,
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
	`

	var epochsCount, daysCount int64
	var maxSpeed, avgSpeed, totalKM, uniqueKM float64
	var minLat, maxLat, minLon, maxLon *float64
	var northPt, southPt, eastPt, westPt []float64

	if err := s.pool.QueryRow(ctx, query, user.UserID).Scan(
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

	if uniqueKM > totalKM && totalKM > 0 {
		totalKM = uniqueKM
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
