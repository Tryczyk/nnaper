package dates

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
)

func openDatesTestPool(t *testing.T) *pgxpool.Pool {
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
	t.Cleanup(pool.Close)
	return pool
}

func authReq(method, target, userID string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	if userID != "" {
		ctx := context.WithValue(req.Context(), auth.UserContextKey, &auth.User{
			UserID:   userID,
			Username: "dates-tester",
			Role:     auth.RoleUser,
		})
		req = req.WithContext(ctx)
	}
	return req
}

func TestHandleDatesAndTimeTreeGuards(t *testing.T) {
	svc := NewService(nil)

	// Guest mode returns empty JSON object safely without DB query.
	rec := httptest.NewRecorder()
	svc.HandleDatesTree(rec, authReq(http.MethodGet, "/api/dates-tree", ""))
	if rec.Code != http.StatusOK || rec.Body.String() != "{}\n" {
		t.Fatalf("expected 200 {} for guest HandleDatesTree, got %d %q", rec.Code, rec.Body.String())
	}

	// Invalid profile_id returns 400 when authenticated.
	rec2 := httptest.NewRecorder()
	svc.HandleDatesTree(rec2, authReq(http.MethodGet, "/api/dates-tree?profile_id=not-uuid", "11111111-1111-1111-1111-111111111111"))
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid profile_id, got %d", rec2.Code)
	}

	// HandleTimeTree requires day and validates YYYY-MM-DD.
	rec3 := httptest.NewRecorder()
	svc.HandleTimeTree(rec3, authReq(http.MethodGet, "/api/time-tree", "11111111-1111-1111-1111-111111111111"))
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when missing day, got %d", rec3.Code)
	}

	rec4 := httptest.NewRecorder()
	svc.HandleTimeTree(rec4, authReq(http.MethodGet, "/api/time-tree?day=2026-13-45", "11111111-1111-1111-1111-111111111111"))
	if rec4.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid day format, got %d", rec4.Code)
	}

	rec5 := httptest.NewRecorder()
	svc.HandleTimeTree(rec5, authReq(http.MethodGet, "/api/time-tree?day=2026-05-10&profile_id=bad", "11111111-1111-1111-1111-111111111111"))
	if rec5.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid time-tree profile_id, got %d", rec5.Code)
	}
}

func TestDatesAndTimeTreeIsolation_DB(t *testing.T) {
	pool := openDatesTestPool(t)
	ctx := context.Background()
	svc := NewService(pool)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userA, userB, profA, profB string
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text
	`, "dates_a_"+suffix).Scan(&userA)
	if err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id IN ($1::uuid, $2::uuid)`, userA, userB)
	})
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text
	`, "dates_b_"+suffix).Scan(&userB); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'car') RETURNING profile_id::text`, userA).Scan(&profA); err != nil {
		t.Fatalf("insert profA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'car') RETURNING profile_id::text`, userB).Scan(&profB); err != nil {
		t.Fatalf("insert profB: %v", err)
	}

	// Insert two timestamps for userA (one with NULL timestamp too) and one different date for userB.
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom) VALUES
		($1::uuid, '2026-04-15T14:25:36Z', ST_SetSRID(ST_MakePoint(14.5, 53.4), 4326)),
		($1::uuid, NULL, ST_SetSRID(ST_MakePoint(14.51, 53.41), 4326)),
		($2::uuid, '2026-09-01T08:00:00Z', ST_SetSRID(ST_MakePoint(21.0, 52.2), 4326))
	`, profA, profB); err != nil {
		t.Fatalf("insert epochs: %v", err)
	}

	// Dates tree for userA
	rec := httptest.NewRecorder()
	svc.HandleDatesTree(rec, authReq(http.MethodGet, "/api/dates-tree?profile_id="+profA, userA))
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleDatesTree failed: %d %s", rec.Code, rec.Body.String())
	}
	var tree map[string]map[string][]string
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil {
		t.Fatalf("unmarshal dates tree: %v", err)
	}
	days := tree["2026"]["04"]
	if len(days) != 1 || days[0] != "15" {
		t.Fatalf("expected [15] under 2026/04, got %+v", tree)
	}
	if len(tree["None"]["None"]) != 1 || tree["None"]["None"][0] != "None" {
		t.Fatalf("expected None branch in dates tree, got %+v", tree)
	}
	if _, leaked := tree["2026"]["09"]; leaked {
		t.Fatal("userB date leaked into userA dates tree")
	}

	// Cross-user profile query must return empty tree
	recCross := httptest.NewRecorder()
	svc.HandleDatesTree(recCross, authReq(http.MethodGet, "/api/dates-tree?profile_id="+profB, userA))
	if recCross.Code != http.StatusOK || recCross.Body.String() != "{}\n" {
		t.Fatalf("cross-user profile dates-tree should be empty {}, got %d %s", recCross.Code, recCross.Body.String())
	}

	// Time tree for userA day 2026-04-15
	recTime := httptest.NewRecorder()
	svc.HandleTimeTree(recTime, authReq(http.MethodGet, "/api/time-tree?day=2026-04-15&profile_id="+profA, userA))
	if recTime.Code != http.StatusOK {
		t.Fatalf("HandleTimeTree failed: %d %s", recTime.Code, recTime.Body.String())
	}
	var timeTree map[string]map[string][]string
	_ = json.Unmarshal(recTime.Body.Bytes(), &timeTree)
	if secs := timeTree["14"]["25"]; len(secs) != 1 || secs[0] != "36" {
		t.Fatalf("expected 14:25:[36] in time tree, got %+v", timeTree)
	}
}
