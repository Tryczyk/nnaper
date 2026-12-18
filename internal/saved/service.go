package saved

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

func requireAuthUserID(w http.ResponseWriter, r *http.Request) (string, bool) {
	u := auth.UserFromContext(r.Context())
	if u == nil || u.UserID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return "", false
	}
	return u.UserID, true
}

func (s *Service) HandleListPlaces(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT place_id::text, name, label, icon, address, lat, lon, created_at, updated_at
		FROM user_saved_places
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, MaxSavedPlacesPerUser)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać zapisanych miejsc.", err)
		return
	}
	defer rows.Close()

	places := make([]SavedPlace, 0)
	for rows.Next() {
		var p SavedPlace
		if err := rows.Scan(&p.PlaceID, &p.Name, &p.Label, &p.Icon, &p.Address, &p.Lat, &p.Lon, &p.CreatedAt, &p.UpdatedAt); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu zapisanych miejsc.", err)
			return
		}
		places = append(places, p)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd strumienia zapisanych miejsc.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"places": places})
}

func (s *Service) HandleCreatePlace(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	var raw CreatePlaceRequest
	if err := httpx.DecodeJSON(w, r, &raw, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
		return
	}
	req, valErr := ValidateCreatePlace(raw)
	if valErr != "" {
		httpx.WriteError(w, http.StatusBadRequest, valErr)
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_saved_places WHERE user_id = $1::uuid`, userID).Scan(&cnt); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania limitu miejsc.", err)
		return
	}
	if cnt >= MaxSavedPlacesPerUser {
		httpx.WriteError(w, http.StatusConflict, "Osiągnięto maksymalny limit zapisanych miejsc.")
		return
	}

	var p SavedPlace
	err := s.pool.QueryRow(ctx, `
		INSERT INTO user_saved_places (user_id, name, label, icon, address, lat, lon, geom)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, ST_SetSRID(ST_MakePoint($7, $6), 4326))
		RETURNING place_id::text, name, label, icon, address, lat, lon, created_at, updated_at
	`, userID, req.Name, req.Label, req.Icon, req.Address, req.Lat, req.Lon).Scan(
		&p.PlaceID, &p.Name, &p.Label, &p.Icon, &p.Address, &p.Lat, &p.Lon, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się zapisać miejsca.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"place": p})
}

func (s *Service) HandleDeletePlace(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	placeID := strings.TrimSpace(chi.URLParam(r, "place_id"))
	if !httpx.IsValidUUID(placeID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator miejsca.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM user_saved_places
		WHERE place_id = $1::uuid AND user_id = $2::uuid
	`, placeID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się usunąć miejsca.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono zapisanego miejsca.")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "place_id": placeID})
}

func (s *Service) HandleListRoutes(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT route_id::text, name, waypoints_json, preferences_json, avoid_points_json,
		       distance_m, duration_s, created_at, updated_at
		FROM user_saved_routes
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, MaxSavedRoutesPerUser)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać zapisanych tras.", err)
		return
	}
	defer rows.Close()

	routes := make([]SavedRoute, 0)
	for rows.Next() {
		var rt SavedRoute
		var wpRaw, prefRaw, avoidRaw []byte
		if err := rows.Scan(
			&rt.RouteID, &rt.Name, &wpRaw, &prefRaw, &avoidRaw,
			&rt.DistanceM, &rt.DurationS, &rt.CreatedAt, &rt.UpdatedAt,
		); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu zapisanych tras.", err)
			return
		}
		_ = json.Unmarshal(wpRaw, &rt.Waypoints)
		if rt.Waypoints == nil {
			rt.Waypoints = []RouteWaypoint{}
		}
		_ = json.Unmarshal(prefRaw, &rt.Preferences)
		if rt.Preferences == nil {
			rt.Preferences = map[string]any{}
		}
		_ = json.Unmarshal(avoidRaw, &rt.AvoidPoints)
		if rt.AvoidPoints == nil {
			rt.AvoidPoints = []AvoidPointInput{}
		}
		routes = append(routes, rt)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd strumienia zapisanych tras.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"routes": routes})
}

func (s *Service) HandleCreateRoute(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	var raw CreateRouteRequest
	if err := httpx.DecodeJSON(w, r, &raw, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
		return
	}
	req, wpJSON, prefJSON, avoidJSON, valErr := ValidateCreateRoute(raw)
	if valErr != "" {
		httpx.WriteError(w, http.StatusBadRequest, valErr)
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_saved_routes WHERE user_id = $1::uuid`, userID).Scan(&cnt); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania limitu tras.", err)
		return
	}
	if cnt >= MaxSavedRoutesPerUser {
		httpx.WriteError(w, http.StatusConflict, "Osiągnięto maksymalny limit zapisanych tras.")
		return
	}

	var rt SavedRoute
	var outWp, outPref, outAvoid []byte
	err := s.pool.QueryRow(ctx, `
		INSERT INTO user_saved_routes (user_id, name, waypoints_json, preferences_json, avoid_points_json, distance_m, duration_s)
		VALUES ($1::uuid, $2, $3::jsonb, $4::jsonb, $5::jsonb, $6, $7)
		RETURNING route_id::text, name, waypoints_json, preferences_json, avoid_points_json, distance_m, duration_s, created_at, updated_at
	`, userID, req.Name, string(wpJSON), string(prefJSON), string(avoidJSON), req.DistanceM, req.DurationS).Scan(
		&rt.RouteID, &rt.Name, &outWp, &outPref, &outAvoid, &rt.DistanceM, &rt.DurationS, &rt.CreatedAt, &rt.UpdatedAt,
	)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się zapisać trasy.", err)
		return
	}
	_ = json.Unmarshal(outWp, &rt.Waypoints)
	_ = json.Unmarshal(outPref, &rt.Preferences)
	_ = json.Unmarshal(outAvoid, &rt.AvoidPoints)

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"route": rt})
}

func (s *Service) HandleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAuthUserID(w, r)
	if !ok {
		return
	}
	routeID := strings.TrimSpace(chi.URLParam(r, "route_id"))
	if !httpx.IsValidUUID(routeID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator trasy.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM user_saved_routes
		WHERE route_id = $1::uuid AND user_id = $2::uuid
	`, routeID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się usunąć zapisanej trasy.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono zapisanej trasy.")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "route_id": routeID})
}
