package epochs

import (
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"math"
	"net/http"
	"nnaper/internal/auth"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"strings"
	"time"
)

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
		whereTime = fmt.Sprintf("timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg)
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
