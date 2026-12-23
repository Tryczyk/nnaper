package epochs

import (
	"fmt"
	"net/http"
	"nnaper/internal/auth"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"strings"
)

type BoxSelectPayload struct {
	MinLat    float64  `json:"min_lat"`
	MinLon    float64  `json:"min_lon"`
	MaxLat    float64  `json:"max_lat"`
	MaxLon    float64  `json:"max_lon"`
	ProfileID string   `json:"profile_id"`
	Snapped   bool     `json:"snapped"`
	Days      []string `json:"days"`
}

func (s *Service) HandleBoxSelectEpochs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	var payload BoxSelectPayload
	if err := httpx.DecodeJSON(w, r, &payload, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Niepoprawny JSON.")
		return
	}
	if !isFiniteCoord(payload.MinLat, payload.MinLon) || !isFiniteCoord(payload.MaxLat, payload.MaxLon) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe granice zaznaczenia.")
		return
	}
	if payload.MinLat > payload.MaxLat {
		payload.MinLat, payload.MaxLat = payload.MaxLat, payload.MinLat
	}
	if payload.MinLon > payload.MaxLon {
		payload.MinLon, payload.MaxLon = payload.MaxLon, payload.MinLon
	}

	activeGeom := "e.geom"
	if payload.Snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	var conds []string
	args := []any{payload.MinLon, payload.MinLat, payload.MaxLon, payload.MaxLat}
	nextArg := 5
	conds = append(conds, fmt.Sprintf("%s && ST_MakeEnvelope($1, $2, $3, $4, 4326)", activeGeom))

	pID := strings.TrimSpace(payload.ProfileID)
	if !httpx.IsBlankParam(pID) {
		if !httpx.IsValidUUID(pID) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
			return
		}
		conds = append(conds, fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1))
		args = append(args, pID, userID)
		nextArg += 2
	} else {
		conds = append(conds, fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg))
		args = append(args, userID)
		nextArg++
	}

	if len(payload.Days) > 0 {
		if len(payload.Days) > 366 {
			httpx.WriteError(w, http.StatusBadRequest, "Zbyt wiele dni w filtrze.")
			return
		}
		var validDates []string
		hasNull := false
		for _, d := range payload.Days {
			d = strings.TrimSpace(d)
			if d == "None" || d == "null" {
				hasNull = true
			} else if _, ok := httpx.ParseDateYYYYMMDD(d); ok {
				validDates = append(validDates, d)
			} else if d != "" {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format daty w filtrze.")
				return
			}
		}
		var dateOr []string
		if len(validDates) > 0 {
			dateOr = append(dateOr, fmt.Sprintf("(e.timestamp AT TIME ZONE nnaper_tz())::date = ANY($%d::date[])", nextArg))
			args = append(args, validDates)
			nextArg++
		}
		if hasNull {
			dateOr = append(dateOr, "e.timestamp IS NULL")
		}
		if len(dateOr) > 0 {
			conds = append(conds, "("+strings.Join(dateOr, " OR ")+")")
		}
	}

	query := fmt.Sprintf(`
		SELECT
			e.epoch_id::text,
			round(ST_Y(%s)::numeric, 6) AS lat,
			round(ST_X(%s)::numeric, 6) AS lon,
			COALESCE(e.speed_kmh, 0) AS speed_kmh,
			COALESCE(to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '') AS ts
		FROM epochs e
		WHERE %s
		ORDER BY e.timestamp ASC NULLS LAST
		LIMIT 25000;
	`, activeGeom, activeGeom, strings.Join(conds, " AND "))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zaznaczania punktów.", err)
		return
	}
	defer rows.Close()

	type selectedPoint struct {
		EpochID   string  `json:"epoch_id"`
		Lat       float64 `json:"lat"`
		Lon       float64 `json:"lon"`
		SpeedKMH  float64 `json:"speed_kmh"`
		Timestamp string  `json:"timestamp"`
	}
	points := make([]selectedPoint, 0)
	for rows.Next() {
		var pt selectedPoint
		if err := rows.Scan(&pt.EpochID, &pt.Lat, &pt.Lon, &pt.SpeedKMH, &pt.Timestamp); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu zaznaczonych punktów.", err)
			return
		}
		points = append(points, pt)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji zaznaczonych punktów.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"count":  len(points),
		"points": points,
	})
}

type BatchTranslatePayload struct {
	EpochIDs []string `json:"epoch_ids"`
	DeltaLat float64  `json:"delta_lat"`
	DeltaLon float64  `json:"delta_lon"`
}

func (s *Service) HandleTranslateEpochsBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	var payload BatchTranslatePayload
	if err := httpx.DecodeJSON(w, r, &payload, 1<<20); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Niepoprawny JSON.")
		return
	}
	if len(payload.EpochIDs) == 0 {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "updated_count": 0})
		return
	}
	if len(payload.EpochIDs) > maxBatchEpochIDs {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("Zbyt wiele punktów w jednym żądaniu (maks. %d).", maxBatchEpochIDs))
		return
	}
	for _, id := range payload.EpochIDs {
		if !httpx.IsValidUUID(id) {
			httpx.WriteError(w, http.StatusBadRequest, "Lista zawiera nieprawidłowy identyfikator UUID.")
			return
		}
	}
	if !isFiniteCoord(payload.DeltaLat, payload.DeltaLon) {
		httpx.WriteError(w, http.StatusBadRequest, "Wektor przesunięcia poza dopuszczalnym zakresem.")
		return
	}

	// Ensure resulting coordinates stay strictly inside valid WGS84 bounds [-90,90] x [-180,180].
	var outOfBounds bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM epochs
			WHERE epoch_id = ANY($3::uuid[])
			  AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $4::uuid)
			  AND (
				ST_Y(geom) + $2 < -90 OR ST_Y(geom) + $2 > 90 OR
				ST_X(geom) + $1 < -180 OR ST_X(geom) + $1 > 180 OR
				(geom_snapped IS NOT NULL AND (
					ST_Y(geom_snapped) + $2 < -90 OR ST_Y(geom_snapped) + $2 > 90 OR
					ST_X(geom_snapped) + $1 < -180 OR ST_X(geom_snapped) + $1 > 180
				))
			  )
		)
	`, payload.DeltaLon, payload.DeltaLat, payload.EpochIDs, userID).Scan(&outOfBounds)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji zakresu współrzędnych.", err)
		return
	}
	if outOfBounds {
		httpx.WriteError(w, http.StatusBadRequest, "Przesunięcie spowodowałoby wyjście punktów poza dopuszczalny zakres WGS84 (-90..90, -180..180).")
		return
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE epochs
		SET geom = ST_Translate(geom, $1, $2),
		    geom_snapped = CASE WHEN geom_snapped IS NOT NULL THEN ST_Translate(geom_snapped, $1, $2) ELSE NULL END,
		    geom_line = CASE WHEN geom_line IS NOT NULL THEN ST_Translate(geom_line, $1, $2) ELSE NULL END
		WHERE epoch_id = ANY($3::uuid[])
		  AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $4::uuid);
	`, payload.DeltaLon, payload.DeltaLat, payload.EpochIDs, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd przesuwania punktów.", err)
		return
	}

	if tag.RowsAffected() > 0 {
		s.invalidateCaches(userID)
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET stats_updated_at = NULL WHERE user_id = $1::uuid`, userID)
		_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"updated_count": tag.RowsAffected(),
		"delta_lat":     payload.DeltaLat,
		"delta_lon":     payload.DeltaLon,
	})
}
