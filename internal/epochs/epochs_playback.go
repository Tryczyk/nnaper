package epochs

import (
	"fmt"
	"net/http"
	"nnaper/internal/auth"
	"nnaper/internal/httpx"
	"strconv"
	"strings"
	"time"
)

func (s *Service) HandlePlaybackDay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	if day == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Brak parametru day.")
		return
	}

	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	snapped := r.URL.Query().Get("snapped") == "true"
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	var whereProfile string
	var args []any
	nextArg := 1
	if profileID != "" {
		whereProfile = fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1)
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereProfile = fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg)
		args = append(args, userID)
		nextArg++
	}

	var whereTime, orderClauseCTE string
	switch {
	case day == "None" || day == "null":
		whereTime = "e.timestamp IS NULL"
		orderClauseCTE = "e.epoch_id ASC"
	case day == "all" || day == "0" || day == "all-history":
		whereTime = "1=1"
		orderClauseCTE = "e.timestamp ASC NULLS LAST, e.epoch_id ASC"
	default:
		if _, ok := httpx.ParseYear(day); ok {
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg)
			args = append(args, day+"-01-01")
			orderClauseCTE = "e.timestamp ASC, e.epoch_id ASC"
			nextArg++
		} else if _, _, ok := httpx.ParseYearMonth(day); ok {
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg)
			args = append(args, day+"-01")
			orderClauseCTE = "e.timestamp ASC, e.epoch_id ASC"
			nextArg++
		} else if _, ok := httpx.ParseDateYYYYMMDD(day); ok {
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg)
			args = append(args, day)
			orderClauseCTE = "e.timestamp ASC, e.epoch_id ASC"
			nextArg++
		} else {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format daty. Oczekiwano YYYY-MM-DD, YYYY-MM, YYYY, 0 lub None.")
			return
		}
	}

	if r.URL.Query().Get("meta_only") == "true" {
		metaQuery := fmt.Sprintf(`
			SELECT
				count(*),
				COALESCE(to_char(min(e.timestamp) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'), ''),
				COALESCE(to_char(max(e.timestamp) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'), '')
			FROM epochs e
			WHERE %s AND %s
		`, whereProfile, whereTime)
		var totalCount int64
		var minTime, maxTime string
		if err := s.pool.QueryRow(ctx, metaQuery, args...).Scan(&totalCount, &minTime, &maxTime); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania metadanych odtwarzania.", err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"total":    totalCount,
			"min_time": minTime,
			"max_time": maxTime,
		})
		return
	}

	limit := maxPlaybackLimit
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			if l > maxPlaybackLimit {
				limit = maxPlaybackLimit
			} else {
				limit = l
			}
		}
	} else if day == "all" || day == "0" || day == "all-history" {
		limit = 5000
	}

	offset := 0
	if oStr := r.URL.Query().Get("offset"); oStr != "" {
		if o, err := strconv.Atoi(oStr); err == nil && o >= 0 {
			offset = o
		}
	}

	afterTS := strings.TrimSpace(r.URL.Query().Get("after_ts"))
	afterID := strings.TrimSpace(r.URL.Query().Get("after_id"))
	if afterTS != "" {
		if _, err := time.Parse(time.RFC3339Nano, afterTS); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format parametru after_ts (oczekiwano RFC3339).")
			return
		}
		if afterID != "" && httpx.IsValidUUID(afterID) {
			whereTime += fmt.Sprintf(" AND (e.timestamp, e.epoch_id) > ($%d::timestamptz, $%d::uuid)", nextArg, nextArg+1)
			args = append(args, afterTS, afterID)
			nextArg += 2
		} else {
			whereTime += fmt.Sprintf(" AND e.timestamp > $%d::timestamptz", nextArg)
			args = append(args, afterTS)
			nextArg++
		}
		offset = 0
	}

	activeGeom := "e.geom"
	if snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	limitArg := nextArg
	offsetArg := nextArg + 1
	args = append(args, limit, offset)

	query := fmt.Sprintf(`
		WITH day_epochs AS (
			SELECT
				e.epoch_id,
				e.timestamp AS raw_ts,
				to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS timestamp,
				round(ST_Y(%s)::numeric, 6) AS lat,
				round(ST_X(%s)::numeric, 6) AS lon,
				e.altitude_m AS altitude,
				COALESCE(e.speed_kmh, 0) AS speed_kmh,
				e.g_x,
				e.g_y,
				e.g_z,
				e.satellites
			FROM epochs e
			WHERE %s
			  AND %s
			ORDER BY %s
			LIMIT $%d
			OFFSET $%d
		)
		SELECT COALESCE(json_agg(
			json_build_object(
				'epoch_id', de.epoch_id,
				'timestamp', de.timestamp,
				'lat', de.lat,
				'lon', de.lon,
				'altitude', de.altitude,
				'speed_kmh', de.speed_kmh,
				'g_x', de.g_x,
				'g_y', de.g_y,
				'g_z', de.g_z,
				'satellites', COALESCE(de.satellites, '[]'::jsonb)
			) ORDER BY de.raw_ts ASC NULLS LAST, de.epoch_id ASC
		)::text, '[]')
		FROM day_epochs de;
	`, activeGeom, activeGeom, whereProfile, whereTime, orderClauseCTE, limitArg, offsetArg)

	var resultJSON string
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&resultJSON); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania punktów odtwarzania.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Access-Control-Expose-Headers", "X-Limit, X-Offset")
	w.Header().Set("X-Limit", strconv.Itoa(limit))
	w.Header().Set("X-Offset", strconv.Itoa(offset))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(resultJSON))
}
