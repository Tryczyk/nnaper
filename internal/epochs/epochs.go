package epochs

import (
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"math"
	"net/http"
	"nnaper/internal/auth"
	"nnaper/internal/cache"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/tiles"
	"strings"
	"time"
)

const (
	maxBatchEpochIDs = 5000
	maxPlaybackLimit = 50000
)

type Service struct {
	pool              *pgxpool.Pool
	tiles             *tiles.Service
	onUserDataChanged func(userID string)
	summaryCache      *cache.LRU[periodSummary]
}

func NewService(pool *pgxpool.Pool, tilesService *tiles.Service, onUserDataChanged ...func(userID string)) *Service {
	var cb func(string)
	if len(onUserDataChanged) > 0 {
		cb = onUserDataChanged[0]
	}
	return &Service{
		pool:              pool,
		summaryCache: cache.NewLRU[periodSummary](128, 4<<20, 2*time.Minute, func(_ periodSummary) int64 {
			return 2048
		}),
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
