package saved

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/db"
)

func reqWithUser(method, target, body, userID string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		ctx := context.WithValue(req.Context(), auth.UserContextKey, &auth.User{
			UserID:   userID,
			Username: "savedtester",
			Role:     auth.RoleUser,
		})
		req = req.WithContext(ctx)
	}
	return req
}

func TestValidateCreatePlaceAndRoute(t *testing.T) {
	if _, msg := ValidateCreatePlace(CreatePlaceRequest{Name: "", Lat: 54.35, Lon: 18.64}); msg == "" {
		t.Error("expected error for empty place name")
	}
	if _, msg := ValidateCreatePlace(CreatePlaceRequest{Name: "Bad", Icon: "spaceship", Lat: 54.35, Lon: 18.64}); msg == "" {
		t.Error("expected error for invalid icon")
	}
	if _, msg := ValidateCreatePlace(CreatePlaceRequest{Name: "Zero", Lat: 0, Lon: 0}); msg == "" {
		t.Error("expected error for null island")
	}
	clean, msg := ValidateCreatePlace(CreatePlaceRequest{Name: "  Dom  ", Icon: "HOME", Lat: 54.352, Lon: 18.646})
	if msg != "" || clean.Name != "Dom" || clean.Icon != "home" {
		t.Fatalf("expected valid normalized place, got %+v err=%q", clean, msg)
	}

	if _, _, _, _, rMsg := ValidateCreateRoute(CreateRouteRequest{
		Name:      "Za krótka",
		Waypoints: []RouteWaypoint{{Name: "A", Lat: 54.35, Lon: 18.64}},
	}); rMsg == "" {
		t.Error("expected error for route with <2 waypoints")
	}
	rt, wpB, prefB, avoidB, rMsg := ValidateCreateRoute(CreateRouteRequest{
		Name: "Gdańsk - Sopot",
		Waypoints: []RouteWaypoint{
			{Name: "Gdańsk", Lat: 54.352, Lon: 18.6466},
			{Name: "Sopot", Lat: 54.4419, Lon: 18.5601},
		},
		Preferences: map[string]any{"avoid_highways": true},
		AvoidPoints: []AvoidPointInput{{Lon: 18.60, Lat: 54.40, RadiusM: 300}},
		DistanceM:   12400,
		DurationS:   960,
	})
	if rMsg != "" || len(wpB) == 0 || len(prefB) == 0 || len(avoidB) == 0 || len(rt.Waypoints) != 2 {
		t.Fatalf("expected valid route serialization, got msg=%q", rMsg)
	}
}

func TestSavedAuthAndParamGuards(t *testing.T) {
	svc := NewService(nil)

	rec := httptest.NewRecorder()
	svc.HandleListPlaces(rec, httptest.NewRequest(http.MethodGet, "/api/saved/places", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth list places, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	svc.HandleDeletePlace(rec, reqWithUser(http.MethodDelete, "/api/saved/places/bad", "", "11111111-2222-3333-4444-555555555555"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid place_id, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	svc.HandleCreateRoute(rec, reqWithUser(http.MethodPost, "/api/saved/routes", `{"name":"x","waypoints":[]}`, "11111111-2222-3333-4444-555555555555"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid route waypoints, got %d", rec.Code)
	}
}

func openSavedTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("DB_URL")
	if dbURL == "" {
		dbURL = "postgresql://nnaper:nnaper@localhost:5432/nnaper_db"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Skipf("PostgreSQL unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("PostgreSQL ping failed: %v", err)
	}
	var exists *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.user_saved_places')::text`).Scan(&exists); err != nil || exists == nil {
		if mErr := (&db.DB{Pool: pool}).RunMigrations(ctx); mErr != nil {
			pool.Close()
			t.Fatalf("RunMigrations failed: %v", mErr)
		}
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestSavedPlacesAndRoutesCRUD_Isolation_DB(t *testing.T) {
	pool := openSavedTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userA, userB string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "saved_a_"+suffix).Scan(&userA); err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "saved_b_"+suffix).Scan(&userB); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id IN ($1::uuid, $2::uuid)`, userA, userB)
	})

	svc := NewService(pool)
	r := chi.NewRouter()
	r.Get("/api/saved/places", svc.HandleListPlaces)
	r.Post("/api/saved/places", svc.HandleCreatePlace)
	r.Delete("/api/saved/places/{place_id}", svc.HandleDeletePlace)
	r.Get("/api/saved/routes", svc.HandleListRoutes)
	r.Post("/api/saved/routes", svc.HandleCreateRoute)
	r.Delete("/api/saved/routes/{route_id}", svc.HandleDeleteRoute)

	// 1. User A creates a place
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodPost, "/api/saved/places", `{"name":"Dom","label":"Dom","icon":"home","address":"Gdańsk","lat":54.352,"lon":18.6466}`, userA))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create place status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createPlaceOut struct {
		Place SavedPlace `json:"place"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createPlaceOut); err != nil || createPlaceOut.Place.PlaceID == "" {
		t.Fatalf("decode created place failed: %v body=%s", err, rec.Body.String())
	}

	// 2. User B sees 0 places and cannot delete User A's place
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodGet, "/api/saved/places", "", userB))
	var listB struct {
		Places []SavedPlace `json:"places"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listB)
	if len(listB.Places) != 0 {
		t.Fatalf("expected 0 places for userB, got %d", len(listB.Places))
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodDelete, "/api/saved/places/"+createPlaceOut.Place.PlaceID, "", userB))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting other user's place, got %d", rec.Code)
	}

	// 3. User A creates & retrieves route
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodPost, "/api/saved/routes", `{"name":"Do pracy","waypoints":[{"name":"Dom","lat":54.352,"lon":18.6466},{"name":"Biuro","lat":54.4419,"lon":18.5601}],"preferences":{"avoid_highways":true},"distance_m":14200,"duration_s":1050}`, userA))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create route status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createRouteOut struct {
		Route SavedRoute `json:"route"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createRouteOut); err != nil || createRouteOut.Route.RouteID == "" {
		t.Fatalf("decode created route failed: %v", err)
	}

	// 4. User A deletes place and route cleanly
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodDelete, "/api/saved/places/"+createPlaceOut.Place.PlaceID, "", userA))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete place status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, reqWithUser(http.MethodDelete, "/api/saved/routes/"+createRouteOut.Route.RouteID, "", userA))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete route status=%d", rec.Code)
	}
}
