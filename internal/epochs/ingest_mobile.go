package epochs

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"nnaper/internal/auth"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"

	"github.com/jackc/pgx/v5"
)

const (
	maxMobileIngestBytes  = 5 << 20
	maxMobileBatchPoints  = 5000
	maxMobileBatchIDBytes = 128
)

type MobileTelemetryPoint struct {
	Timestamp     string   `json:"timestamp"`
	Lat           float64  `json:"lat"`
	Lon           float64  `json:"lon"`
	SpeedKMH      *float64 `json:"speed_kmh,omitempty"`
	AltitudeM     *float64 `json:"altitude_m,omitempty"`
	HDOP          *float64 `json:"hdop,omitempty"`
	NumSatellites *int     `json:"num_satellites,omitempty"`
}

type mobileTelemetryIngestRequest struct {
	ProfileID     string                 `json:"profile_id"`
	ClientBatchID string                 `json:"client_batch_id"`
	Points        []MobileTelemetryPoint `json:"points"`
}

type validatedMobilePoint struct {
	ts            time.Time
	lat           float64
	lon           float64
	speedKMH      float64
	altitudeM     *float64
	hdop          *float64
	numSatellites *int16
}

func isFiniteInRange(v, minV, maxV float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= minV && v <= maxV
}

func validateMobilePoints(raw []MobileTelemetryPoint) ([]validatedMobilePoint, string) {
	out, _, msg := validateMobilePointsAll(raw)
	if msg != "" {
		return nil, msg
	}
	return out, ""
}

// validateMobilePointsAll returns the valid points, the indexes of every invalid point and the first error message,
// so offline clients can drop only the broken points instead of losing a whole batch.
func validateMobilePointsAll(raw []MobileTelemetryPoint) (out []validatedMobilePoint, invalid []int, firstMsg string) {
	out = make([]validatedMobilePoint, 0, len(raw))
	for i, p := range raw {
		vp, msg := validateMobilePoint(i, p)
		if msg != "" {
			invalid = append(invalid, i)
			if firstMsg == "" {
				firstMsg = msg
			}
			continue
		}
		out = append(out, vp)
	}
	return out, invalid, firstMsg
}

func validateMobilePoint(i int, p MobileTelemetryPoint) (validatedMobilePoint, string) {
	tsStr := strings.TrimSpace(p.Timestamp)
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: nieprawidłowy znacznik czasu (wymagany format RFC3339).", i)
	}
	if !isFiniteCoord(p.Lat, p.Lon) || (p.Lat == 0 && p.Lon == 0) {
		return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: nieprawidłowe współrzędne geograficzne.", i)
	}

	speed := 0.0
	if p.SpeedKMH != nil {
		if !isFiniteInRange(*p.SpeedKMH, 0, 2000) {
			return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: prędkość poza zakresem (0..2000 km/h).", i)
		}
		speed = *p.SpeedKMH
	}

	var altPtr *float64
	if p.AltitudeM != nil {
		if !isFiniteInRange(*p.AltitudeM, -1000, 90000) {
			return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: wysokość poza zakresem (-1000..90000 m).", i)
		}
		v := *p.AltitudeM
		altPtr = &v
	}

	var hdopPtr *float64
	if p.HDOP != nil {
		if !isFiniteInRange(*p.HDOP, 0, 999) {
			return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: wartość HDOP poza zakresem (0..999).", i)
		}
		v := *p.HDOP
		hdopPtr = &v
	}

	var satPtr *int16
	if p.NumSatellites != nil {
		if *p.NumSatellites < 0 || *p.NumSatellites > 255 {
			return validatedMobilePoint{}, fmt.Sprintf("Punkt %d: liczba satelitów poza zakresem (0..255).", i)
		}
		v := int16(*p.NumSatellites)
		satPtr = &v
	}

	return validatedMobilePoint{
		ts:            ts.UTC(),
		lat:           p.Lat,
		lon:           p.Lon,
		speedKMH:      speed,
		altitudeM:     altPtr,
		hdop:          hdopPtr,
		numSatellites: satPtr,
	}, ""
}

// HandleMobileTelemetryIngest implements idempotent offline-first batch ingestion
// for native Android/iOS mobile clients (`POST /api/v1/telemetry/ingest`).
func (s *Service) HandleMobileTelemetryIngest(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	var req mobileTelemetryIngestRequest
	if err := httpx.DecodeJSON(w, r, &req, maxMobileIngestBytes); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Pakiet telemetrii przekracza limit 5 MB.")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	batchID := strings.TrimSpace(req.ClientBatchID)
	if batchID == "" || len(batchID) > maxMobileBatchIDBytes {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany jest poprawny identyfikator paczki client_batch_id (1..128 znaków).")
		return
	}
	profileID := strings.TrimSpace(req.ProfileID)
	if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu profile_id.")
		return
	}
	if len(req.Points) == 0 || len(req.Points) > maxMobileBatchPoints {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("Liczba punktów musi wynosić od 1 do %d.", maxMobileBatchPoints))
		return
	}

	cleanPoints, invalid, errMsg := validateMobilePointsAll(req.Points)
	if errMsg != "" {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"detail":         errMsg,
			"invalid_points": invalid,
		})
		return
	}

	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	var owned int
	err = s.pool.QueryRow(ctx, `
		SELECT 1
		FROM profiles
		WHERE profile_id = $1::uuid AND user_id = $2::uuid
	`, profileID, user.UserID).Scan(&owned)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanego profilu.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji profilu.", err)
		return
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd otwarcia transakcji bazy danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	var recordedBatchID string
	err = tx.QueryRow(ctx, `
		INSERT INTO mobile_ingest_batches (user_id, batch_id, profile_id, points_count)
		VALUES ($1::uuid, $2, $3::uuid, $4)
		ON CONFLICT (user_id, batch_id) DO NOTHING
		RETURNING batch_id
	`, user.UserID, batchID, profileID, len(cleanPoints)).Scan(&recordedBatchID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"status":    "ok",
				"duplicate": true,
				"inserted":  0,
				"batch_id":  batchID,
			})
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd rejestracji paczki telemetrii.", err)
		return
	}

	batch := &pgx.Batch{}
	for _, p := range cleanPoints {
		batch.Queue(`
			INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, speed_kmh, altitude_m, hdop, num_satellites)
			VALUES (
				$1::uuid,
				$2::timestamptz,
				ST_SetSRID(ST_MakePoint($3, $4), 4326),
				ST_SetSRID(ST_MakePoint($3, $4), 4326),
				$5, $6, $7, $8
			)
			ON CONFLICT (profile_id, timestamp) DO NOTHING
		`, profileID, p.ts, p.lon, p.lat, p.speedKMH, p.altitudeM, p.hdop, p.numSatellites)
	}

	br := tx.SendBatch(ctx, batch)
	var inserted int64
	for i := 0; i < len(cleanPoints); i++ {
		tag, bErr := br.Exec()
		if bErr != nil {
			br.Close()
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu punktów telemetrii.", bErr)
			return
		}
		inserted += tag.RowsAffected()
	}
	if err := br.Close(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zamknięcia paczki zapisu telemetrii.", err)
		return
	}

	if _, err := tx.Exec(ctx, `
		UPDATE profiles
		SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = $1::uuid),
		    stats_updated_at = NULL
		WHERE profile_id = $1::uuid
	`, profileID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji licznika profilu.", err)
		return
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zatwierdzania transakcji telemetrii.", err)
		return
	}

	if err := discovery.MarkProfileCoverageDirty(ctx, s.pool, profileID); err != nil {
		// Non-fatal: coverage recalculates lazily when missing/dirty, log not strictly required
		_ = err
	}
	s.invalidateCaches(user.UserID)

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"status":    "ok",
		"duplicate": false,
		"inserted":  inserted,
		"batch_id":  batchID,
	})
}
