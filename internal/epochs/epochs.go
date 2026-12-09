package epochs

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/tiles"
)

const (
	maxBatchEpochIDs = 5000
	maxPlaybackLimit = 50000
)

type Service struct {
	pool              *pgxpool.Pool
	tiles             *tiles.Service
	onUserDataChanged func(userID string)
}

func NewService(pool *pgxpool.Pool, tilesService *tiles.Service, onUserDataChanged ...func(userID string)) *Service {
	var cb func(string)
	if len(onUserDataChanged) > 0 {
		cb = onUserDataChanged[0]
	}
	return &Service{
		pool:              pool,
		tiles:             tilesService,
		onUserDataChanged: cb,
	}
}

func (s *Service) invalidateCaches(userID string) {
	if s.tiles != nil {
		s.tiles.ClearUserCache(userID)
	}
	if s.onUserDataChanged != nil {
		s.onUserDataChanged(userID)
	}
}

func isFiniteCoord(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsInf(lat, 0) &&
		!math.IsNaN(lon) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func (s *Service) HandleGetEpoch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	epochID := strings.TrimSpace(chi.URLParam(r, "epoch_id"))
	if !httpx.IsValidUUID(epochID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator punktu.")
		return
	}

	query := `
		SELECT json_build_object(
			'epoch_id', e.epoch_id,
			'profile_id', e.profile_id,
			'timestamp', to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),
			'latitude', round(ST_Y(e.geom)::numeric, 6),
			'longitude', round(ST_X(e.geom)::numeric, 6),
			'snapped_latitude', CASE WHEN e.geom_snapped IS NOT NULL THEN round(ST_Y(e.geom_snapped)::numeric, 6) ELSE NULL END,
			'snapped_longitude', CASE WHEN e.geom_snapped IS NOT NULL THEN round(ST_X(e.geom_snapped)::numeric, 6) ELSE NULL END,
			'altitude', e.altitude_m,
			'speed_kmh', COALESCE(e.speed_kmh, 0),
			'g_x', e.g_x,
			'g_y', e.g_y,
			'g_z', e.g_z,
			'satellites', COALESCE(e.satellites, '[]'::jsonb)
		)::text
		FROM epochs e
		WHERE e.epoch_id = $1::uuid
		  AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid);
	`

	var epochJSON *string
	err := s.pool.QueryRow(ctx, query, epochID, userID).Scan(&epochJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono punktu.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania punktu.", err)
		return
	}
	if epochJSON == nil {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono punktu.")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(*epochJSON))
}

func (s *Service) HandleDeleteEpoch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	epochID := strings.TrimSpace(chi.URLParam(r, "epoch_id"))
	if !httpx.IsValidUUID(epochID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator punktu.")
		return
	}

	var deletedID, deletedProfileID string
	err := s.pool.QueryRow(ctx, `
		DELETE FROM epochs
		WHERE epoch_id = $1::uuid
		  AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid)
		RETURNING epoch_id::text, COALESCE(profile_id::text, '');
	`, epochID, userID).Scan(&deletedID, &deletedProfileID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Punkt nie istnieje lub brak uprawnień do jego usunięcia.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania punktu.", err)
		return
	}

	s.invalidateCaches(userID)
	if deletedProfileID != "" {
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET epochs_count = GREATEST(epochs_count - 1, 0), stats_updated_at = NULL WHERE profile_id = $1::uuid`, deletedProfileID)
		_ = discovery.MarkProfileCoverageDirty(ctx, s.pool, deletedProfileID)
	} else {
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET stats_updated_at = NULL WHERE user_id = $1::uuid`, userID)
		_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"message":  "Punkt został trwale usunięty z bazy.",
		"epoch_id": deletedID,
	})
}

func (s *Service) HandleDeleteEpochsDay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	day := strings.TrimSpace(r.URL.Query().Get("day"))
	if day == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Brak parametru day.")
		return
	}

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
		whereProfile = fmt.Sprintf("profile_id = $%d::uuid AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1)
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereProfile = fmt.Sprintf("profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg)
		args = append(args, userID)
		nextArg++
	}

	var whereTime string
	if day == "None" || day == "null" {
		whereTime = "timestamp IS NULL"
	} else {
		if _, ok := httpx.ParseDateYYYYMMDD(day); !ok {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format daty. Oczekiwano YYYY-MM-DD lub None.")
			return
		}
		whereTime = fmt.Sprintf("timestamp >= ($%d::date::timestamp AT TIME ZONE 'UTC') AND timestamp < (($%d::date + 1)::timestamp AT TIME ZONE 'UTC')", nextArg, nextArg)
		args = append(args, day)
		nextArg++
	}

	query := fmt.Sprintf(`DELETE FROM epochs WHERE %s AND %s;`, whereProfile, whereTime)
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania punktów z wybranego dnia.", err)
		return
	}

	if tag.RowsAffected() > 0 {
		s.invalidateCaches(userID)
		if profileID != "" {
			_, _ = s.pool.Exec(ctx, `UPDATE profiles SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = $1::uuid), stats_updated_at = NULL WHERE profile_id = $1::uuid`, profileID)
			_ = discovery.MarkProfileCoverageDirty(ctx, s.pool, profileID)
		} else {
			_, _ = s.pool.Exec(ctx, `UPDATE profiles p SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = p.profile_id), stats_updated_at = NULL WHERE p.user_id = $1::uuid`, userID)
			_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"deleted_count": tag.RowsAffected(),
		"day":           day,
	})
}

type BatchDeletePayload struct {
	EpochIDs []string `json:"epoch_ids"`
}

func (s *Service) HandleDeleteEpochsBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	var payload BatchDeletePayload
	if err := httpx.DecodeJSON(w, r, &payload, 1<<20); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Niepoprawne dane JSON.")
		return
	}
	if len(payload.EpochIDs) == 0 {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "deleted_count": 0})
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

	tag, err := s.pool.Exec(ctx, `
		DELETE FROM epochs
		WHERE epoch_id = ANY($1::uuid[])
		  AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid);
	`, payload.EpochIDs, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania zaznaczonych punktów.", err)
		return
	}

	if tag.RowsAffected() > 0 {
		s.invalidateCaches(userID)
		_, _ = s.pool.Exec(ctx, `UPDATE profiles p SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = p.profile_id), stats_updated_at = NULL WHERE p.user_id = $1::uuid`, userID)
		_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"deleted_count": tag.RowsAffected(),
	})
}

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
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE 'UTC') AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE 'UTC')", nextArg, nextArg)
			args = append(args, day+"-01-01")
			orderClauseCTE = "e.timestamp ASC, e.epoch_id ASC"
			nextArg++
		} else if _, _, ok := httpx.ParseYearMonth(day); ok {
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE 'UTC') AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE 'UTC')", nextArg, nextArg)
			args = append(args, day+"-01")
			orderClauseCTE = "e.timestamp ASC, e.epoch_id ASC"
			nextArg++
		} else if _, ok := httpx.ParseDateYYYYMMDD(day); ok {
			whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE 'UTC') AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE 'UTC')", nextArg, nextArg)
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

type UpdateEpochPayload struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	SpeedKMH  *float64 `json:"speed_kmh"`
	Timestamp *string  `json:"timestamp"`
	GX        *float64 `json:"g_x"`
	GY        *float64 `json:"g_y"`
	GZ        *float64 `json:"g_z"`
}

func (s *Service) HandleUpdateEpoch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	epochID := strings.TrimSpace(chi.URLParam(r, "epoch_id"))
	if !httpx.IsValidUUID(epochID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator punktu.")
		return
	}

	var payload UpdateEpochPayload
	if err := httpx.DecodeJSON(w, r, &payload, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Niepoprawny format JSON.")
		return
	}

	if (payload.Latitude != nil) != (payload.Longitude != nil) {
		httpx.WriteError(w, http.StatusBadRequest, "Należy podać jednocześnie latitude i longitude.")
		return
	}

	var sets []string
	var args []any
	nextArg := 1

	if payload.Latitude != nil && payload.Longitude != nil {
		lat := *payload.Latitude
		lon := *payload.Longitude
		if !isFiniteCoord(lat, lon) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne geograficzne.")
			return
		}
		sets = append(sets,
			fmt.Sprintf("geom = ST_SetSRID(ST_MakePoint($%d, $%d), 4326)", nextArg, nextArg+1),
			fmt.Sprintf("geom_snapped = ST_SetSRID(ST_MakePoint($%d, $%d), 4326)", nextArg, nextArg+1),
			"geom_line = NULL",
		)
		args = append(args, lon, lat)
		nextArg += 2
	}

	if payload.SpeedKMH != nil {
		v := *payload.SpeedKMH
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 5000 {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowa prędkość.")
			return
		}
		sets = append(sets, fmt.Sprintf("speed_kmh = $%d", nextArg))
		args = append(args, v)
		nextArg++
	}

	if payload.Timestamp != nil {
		tsStr := strings.TrimSpace(*payload.Timestamp)
		if tsStr == "" {
			sets = append(sets, "timestamp = NULL")
		} else {
			if _, err := time.Parse(time.RFC3339Nano, tsStr); err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format znacznika czasu (RFC3339).")
				return
			}
			sets = append(sets, fmt.Sprintf("timestamp = $%d::timestamptz", nextArg))
			args = append(args, tsStr)
			nextArg++
		}
	}

	for _, gField := range []struct {
		col string
		val *float64
	}{
		{"g_x", payload.GX},
		{"g_y", payload.GY},
		{"g_z", payload.GZ},
	} {
		if gField.val != nil {
			v := *gField.val
			if math.IsNaN(v) || math.IsInf(v, 0) || v < -99 || v > 99 {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowa wartość przeciążenia G.")
				return
			}
			sets = append(sets, fmt.Sprintf("%s = $%d", gField.col, nextArg))
			args = append(args, v)
			nextArg++
		}
	}

	if len(sets) == 0 {
		httpx.WriteError(w, http.StatusBadRequest, "Brak pól do aktualizacji.")
		return
	}

	args = append(args, epochID, userID)
	query := fmt.Sprintf(`
		UPDATE epochs
		SET %s
		WHERE epoch_id = $%d::uuid
		  AND profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)
		RETURNING epoch_id::text, COALESCE(profile_id::text, '');
	`, strings.Join(sets, ", "), nextArg, nextArg+1)

	var updatedID, updatedProfileID string
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&updatedID, &updatedProfileID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono punktu lub brak uprawnień.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji punktu.", err)
		return
	}

	s.invalidateCaches(userID)
	if updatedProfileID != "" {
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET stats_updated_at = NULL WHERE profile_id = $1::uuid`, updatedProfileID)
		_ = discovery.MarkProfileCoverageDirty(ctx, s.pool, updatedProfileID)
	} else {
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET stats_updated_at = NULL WHERE user_id = $1::uuid`, userID)
		_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"epoch_id": updatedID,
		"message":  "Punkt GPS został zaktualizowany.",
	})
}

type CreateEpochPayload struct {
	ProfileID string   `json:"profile_id"`
	Latitude  float64  `json:"latitude"`
	Longitude float64  `json:"longitude"`
	SpeedKMH  float64  `json:"speed_kmh"`
	Timestamp *string  `json:"timestamp"`
	GX        *float64 `json:"g_x"`
	GY        *float64 `json:"g_y"`
	GZ        *float64 `json:"g_z"`
}

func (s *Service) HandleCreateEpoch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	var payload CreateEpochPayload
	if err := httpx.DecodeJSON(w, r, &payload, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Niepoprawny format JSON.")
		return
	}
	if !isFiniteCoord(payload.Latitude, payload.Longitude) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne geograficzne.")
		return
	}
	if math.IsNaN(payload.SpeedKMH) || math.IsInf(payload.SpeedKMH, 0) || payload.SpeedKMH < 0 || payload.SpeedKMH > 5000 {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowa prędkość.")
		return
	}

	targetProfileID := strings.TrimSpace(payload.ProfileID)
	var validProfileID string
	if !httpx.IsBlankParam(targetProfileID) {
		if !httpx.IsValidUUID(targetProfileID) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
			return
		}
		err := s.pool.QueryRow(ctx, `SELECT profile_id::text FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid`, targetProfileID, userID).Scan(&validProfileID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanego profilu.")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji profilu.", err)
			return
		}
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid ORDER BY created_at ASC LIMIT 1`, userID).Scan(&validProfileID)
	}
	if validProfileID == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Brak profilu użytkownika.")
		return
	}

	var tsVal string
	if payload.Timestamp != nil && strings.TrimSpace(*payload.Timestamp) != "" {
		tsVal = strings.TrimSpace(*payload.Timestamp)
		if _, err := time.Parse(time.RFC3339Nano, tsVal); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format znacznika czasu (RFC3339).")
			return
		}
	} else {
		tsVal = time.Now().UTC().Format(time.RFC3339Nano)
	}

	var newEpochID string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, speed_kmh, g_x, g_y, g_z)
		VALUES (
			$1::uuid,
			$2::timestamptz,
			ST_SetSRID(ST_MakePoint($3, $4), 4326),
			ST_SetSRID(ST_MakePoint($3, $4), 4326),
			$5, $6, $7, $8
		)
		ON CONFLICT (profile_id, timestamp) DO UPDATE
		SET geom = EXCLUDED.geom,
		    geom_snapped = EXCLUDED.geom_snapped,
		    geom_line = NULL,
		    speed_kmh = EXCLUDED.speed_kmh,
		    g_x = EXCLUDED.g_x,
		    g_y = EXCLUDED.g_y,
		    g_z = EXCLUDED.g_z
		RETURNING epoch_id::text
	`, validProfileID, tsVal, payload.Longitude, payload.Latitude, payload.SpeedKMH, payload.GX, payload.GY, payload.GZ).Scan(&newEpochID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd tworzenia punktu.", err)
		return
	}

	s.invalidateCaches(userID)
	_, _ = s.pool.Exec(ctx, `UPDATE profiles SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = $1::uuid), stats_updated_at = NULL WHERE profile_id = $1::uuid`, validProfileID)
	_ = discovery.MarkProfileCoverageDirty(ctx, s.pool, validProfileID)

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"success":  true,
		"epoch_id": newEpochID,
	})
}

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
			dateOr = append(dateOr, fmt.Sprintf("(e.timestamp AT TIME ZONE 'UTC')::date = ANY($%d::date[])", nextArg))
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
