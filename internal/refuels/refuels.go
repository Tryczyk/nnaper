// Package refuels keeps the refuelling log of a profile (vehicle) and derives real fuel consumption from it.
package refuels

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

const (
	maxRefuelsPerProfile = 3000
	// Krótszy odcinek daje przypadkowy wynik (dolewka, brak nagranych przejazdów).
	minMeasuredKM = 20.0
)

var fuelTypes = map[string]bool{"pb95": true, "pb98": true, "diesel": true, "lpg": true}

type Refuel struct {
	RefuelID   string    `json:"refuel_id"`
	ProfileID  string    `json:"profile_id"`
	RefueledAt time.Time `json:"refueled_at"`
	FuelType   string    `json:"fuel_type"`
	Liters     float64   `json:"liters"`
	CostPLN    float64   `json:"cost_pln"`
	OdometerKM *float64  `json:"odometer_km"`
	FullTank   bool      `json:"full_tank"`
	Note       string    `json:"note"`

	// Measured since the previous full tank; nil when it cannot be computed.
	Measured *Measurement `json:"measured"`
}

type Measurement struct {
	DistanceKM     float64 `json:"distance_km"`
	DistanceSource string  `json:"distance_source"` // "odometer" | "gps"
	Liters         float64 `json:"liters"`
	CostPLN        float64 `json:"cost_pln"`
	LitersPer100KM float64 `json:"liters_per_100km"`
	CostPerKM      float64 `json:"cost_per_km"`
}

type saveRequest struct {
	ProfileID  string    `json:"profile_id"`
	RefueledAt time.Time `json:"refueled_at"`
	FuelType   string    `json:"fuel_type"`
	Liters     float64   `json:"liters"`
	CostPLN    float64   `json:"cost_pln"`
	OdometerKM *float64  `json:"odometer_km"`
	FullTank   *bool     `json:"full_tank"`
	Note       string    `json:"note"`
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

func measurement(km float64, source string, liters, cost float64) *Measurement {
	return &Measurement{
		DistanceKM: round(km, 1), DistanceSource: source, Liters: round(liters, 2), CostPLN: round(cost, 2),
		LitersPer100KM: round(liters/km*100, 2), CostPerKM: round(cost/km, 3),
	}
}

// measure fills Measured by the full-to-full method and returns the total over all measured intervals.
// list is sorted by time; gpsKM[i] is the distance recorded between list[i] and list[i+1].
func measure(list []Refuel, gpsKM []float64) *Measurement {
	var total Measurement
	base := -1
	var km, liters, cost float64
	for i := range list {
		if base >= 0 {
			km += gpsKM[i-1]
			liters += list[i].Liters
			cost += list[i].CostPLN
		}
		if !list[i].FullTank {
			continue
		}
		if base >= 0 {
			dist, source := km, "gps"
			if a, b := list[base].OdometerKM, list[i].OdometerKM; a != nil && b != nil && *b > *a {
				dist, source = *b-*a, "odometer"
			}
			if dist >= minMeasuredKM {
				list[i].Measured = measurement(dist, source, liters, cost)
				total.DistanceKM += dist
				total.Liters += liters
				total.CostPLN += cost
				if total.DistanceSource != "" && total.DistanceSource != source {
					source = "mixed"
				}
				total.DistanceSource = source
			}
		}
		base, km, liters, cost = i, 0, 0, 0
	}
	if total.DistanceKM == 0 {
		return nil
	}
	return measurement(total.DistanceKM, total.DistanceSource, total.Liters, total.CostPLN)
}

func validate(req *saveRequest, now time.Time) string {
	req.FuelType = strings.ToLower(strings.TrimSpace(req.FuelType))
	req.Note = strings.TrimSpace(req.Note)
	inRange := func(v, lo, hi float64) bool { return v >= lo && v <= hi } // false także dla NaN
	switch {
	case !httpx.IsValidUUID(req.ProfileID):
		return "Wybierz profil."
	case req.RefueledAt.Year() < 1990 || req.RefueledAt.After(now.Add(24*time.Hour)):
		return "Nieprawidłowa data tankowania."
	case !fuelTypes[req.FuelType]:
		return "Nieprawidłowy rodzaj paliwa."
	case !inRange(req.Liters, 0.1, 2000):
		return "Podaj liczbę litrów od 0,1 do 2000."
	case !inRange(req.CostPLN, 0, 50000):
		return "Podaj koszt od 0 do 50 000 zł."
	case req.OdometerKM != nil && !inRange(*req.OdometerKM, 0, 5_000_000):
		return "Nieprawidłowy stan licznika."
	case utf8.RuneCountInString(req.Note) > 200:
		return "Notatka może mieć najwyżej 200 znaków."
	}
	return ""
}

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

func (s *Service) begin(w http.ResponseWriter, r *http.Request) (string, bool) {
	u := auth.UserFromContext(r.Context())
	if u == nil || u.UserID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return "", false
	}
	return u.UserID, true
}

func (s *Service) requirePool(w http.ResponseWriter) bool {
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return false
	}
	return true
}

func (s *Service) HandleList(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.begin(w, r)
	if !ok {
		return
	}
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	rows, err := s.pool.Query(ctx, `
		SELECT f.refuel_id::text, f.profile_id::text, f.refueled_at, f.fuel_type, f.liters, f.cost_pln,
		       f.odometer_km, f.full_tank, f.note
		FROM profile_refuels f
		JOIN profiles p ON p.profile_id = f.profile_id
		WHERE f.profile_id = $1::uuid AND p.user_id = $2::uuid
		ORDER BY f.refueled_at
	`, profileID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać tankowań.", err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Refuel, error) {
		var f Refuel
		err := row.Scan(&f.RefuelID, &f.ProfileID, &f.RefueledAt, &f.FuelType, &f.Liters, &f.CostPLN, &f.OdometerKM, &f.FullTank, &f.Note)
		return f, err
	})
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu tankowań.", err)
		return
	}
	gpsKM, err := s.gpsDistances(ctx, profileID, list)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania dystansu.", err)
		return
	}
	total := measure(list, gpsKM)

	var liters, cost float64
	for _, f := range list {
		liters += f.Liters
		cost += f.CostPLN
	}
	newestFirst := make([]Refuel, len(list))
	for i, f := range list {
		newestFirst[len(list)-1-i] = f
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"refuels":      newestFirst,
		"total_liters": round(liters, 2),
		"total_cost":   round(cost, 2),
		"measured":     total,
	})
}

// gpsDistances sums recorded movement between consecutive refuels. Gaps and jumps are skipped
// by the same rules as in the trips journal (epochs.SegmentEpochsIntoTrips).
func (s *Service) gpsDistances(ctx context.Context, profileID string, list []Refuel) ([]float64, error) {
	out := make([]float64, max(1, len(list)))
	if len(list) < 2 {
		return out, nil
	}
	times := make([]time.Time, len(list))
	for i, f := range list {
		times[i] = f.RefueledAt
	}
	rows, err := s.pool.Query(ctx, `
		WITH pts AS (
			SELECT timestamp AS ts, COALESCE(geom_snapped, geom) AS pt,
			       LAG(timestamp) OVER w AS prev_ts, LAG(COALESCE(geom_snapped, geom)) OVER w AS prev_pt
			FROM epochs
			WHERE profile_id = $1::uuid AND timestamp >= $2 AND timestamp < $3
			WINDOW w AS (ORDER BY timestamp)
		), seg AS (
			SELECT ts, ST_DistanceSphere(prev_pt, pt) AS m
			FROM pts
			WHERE ts - prev_ts < INTERVAL '15 minutes'
		)
		SELECT width_bucket(ts, $4::timestamptz[]), SUM(m) / 1000.0
		FROM seg
		WHERE m <= 50000
		GROUP BY 1
	`, profileID, times[0], times[len(times)-1], times)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket int
		var km float64
		if err := rows.Scan(&bucket, &km); err != nil {
			return nil, err
		}
		if bucket < 1 || bucket > len(out) {
			return nil, fmt.Errorf("unexpected bucket %d", bucket)
		}
		out[bucket-1] = km
	}
	return out, rows.Err()
}

// decode reads and validates the body shared by create and update.
func (s *Service) decode(w http.ResponseWriter, r *http.Request) (Refuel, bool) {
	var req saveRequest
	if err := httpx.DecodeJSON(w, r, &req, 16<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
		return Refuel{}, false
	}
	if msg := validate(&req, time.Now()); msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, msg)
		return Refuel{}, false
	}
	return Refuel{
		ProfileID: req.ProfileID, RefueledAt: req.RefueledAt.UTC().Truncate(time.Second), FuelType: req.FuelType,
		Liters: req.Liters, CostPLN: req.CostPLN, OdometerKM: req.OdometerKM,
		FullTank: req.FullTank == nil || *req.FullTank, Note: req.Note,
	}, s.requirePool(w)
}

func writeSaveError(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		httpx.WriteError(w, http.StatusConflict, "Tankowanie o tej godzinie jest już zapisane.")
		return
	}
	httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się zapisać tankowania.", err)
}

func (s *Service) HandleCreate(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.begin(w, r)
	if !ok {
		return
	}
	f, ok := s.decode(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM profile_refuels f WHERE f.profile_id = p.profile_id)
		FROM profiles p WHERE p.profile_id = $1::uuid AND p.user_id = $2::uuid
	`, f.ProfileID, userID).Scan(&count)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono profilu.")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania profilu.", err)
		return
	}
	if count >= maxRefuelsPerProfile {
		httpx.WriteError(w, http.StatusConflict, "Osiągnięto maksymalną liczbę tankowań w profilu.")
		return
	}

	err = s.pool.QueryRow(ctx, `
		INSERT INTO profile_refuels (profile_id, refueled_at, fuel_type, liters, cost_pln, odometer_km, full_tank, note)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
		RETURNING refuel_id::text
	`, f.ProfileID, f.RefueledAt, f.FuelType, f.Liters, f.CostPLN, f.OdometerKM, f.FullTank, f.Note).Scan(&f.RefuelID)
	if err != nil {
		writeSaveError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"refuel": f})
}

// HandleUpdate replaces all fields of a refuel; it stays in the same profile.
func (s *Service) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.begin(w, r)
	if !ok {
		return
	}
	refuelID := chi.URLParam(r, "refuel_id")
	if !httpx.IsValidUUID(refuelID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator tankowania.")
		return
	}
	f, ok := s.decode(w, r)
	if !ok {
		return
	}
	f.RefuelID = refuelID
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE profile_refuels f
		SET refueled_at = $4, fuel_type = $5, liters = $6, cost_pln = $7, odometer_km = $8, full_tank = $9, note = $10
		FROM profiles p
		WHERE f.refuel_id = $1::uuid AND f.profile_id = $2::uuid AND p.profile_id = f.profile_id AND p.user_id = $3::uuid
	`, f.RefuelID, f.ProfileID, userID, f.RefueledAt, f.FuelType, f.Liters, f.CostPLN, f.OdometerKM, f.FullTank, f.Note)
	if err != nil {
		writeSaveError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono tankowania.")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"refuel": f})
}

func (s *Service) HandleDelete(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.begin(w, r)
	if !ok {
		return
	}
	refuelID := chi.URLParam(r, "refuel_id")
	if !httpx.IsValidUUID(refuelID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator tankowania.")
		return
	}
	if !s.requirePool(w) {
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM profile_refuels f USING profiles p
		WHERE f.refuel_id = $1::uuid AND p.profile_id = f.profile_id AND p.user_id = $2::uuid
	`, refuelID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się usunąć tankowania.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono tankowania.")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}
