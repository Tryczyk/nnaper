package export

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nnaper/internal/auth"

	"nnaper/internal/testdb"
)

func TestBuildScopeFilterValidation(t *testing.T) {
	// Anonymous user gets FALSE predicate (tenant isolation).
	sfAnon, err := buildScopeFilter("all", "", 0, 0, "", "", "")
	if err != nil {
		t.Fatalf("unexpected error for empty user: %v", err)
	}
	if len(sfAnon.whereClauses) != 1 || sfAnon.whereClauses[0] != "FALSE" {
		t.Fatalf("expected FALSE clause for anonymous user, got %+v", sfAnon)
	}

	uid := "11111111-1111-1111-1111-111111111111"

	// Invalid profile UUID
	if _, err := buildScopeFilter("day", "2026-05-01", 0, 0, "", uid, "bad-uuid"); err == nil {
		t.Fatal("expected error for invalid profile UUID")
	}
	// Invalid day format
	if _, err := buildScopeFilter("day", "2026/05/01", 0, 0, "", uid, ""); err == nil {
		t.Fatal("expected error for invalid day format")
	}
	// Invalid month
	if _, err := buildScopeFilter("month", "", 2026, 13, "", uid, ""); err == nil {
		t.Fatal("expected error for month=13")
	}
	// Invalid year
	if _, err := buildScopeFilter("year", "", 1900, 0, "", uid, ""); err == nil {
		t.Fatal("expected error for year=1900")
	}
	// Valid multi-day filter including None
	sfDays, err := buildScopeFilter("days", "", 0, 0, "2026-05-01,None", uid, "")
	if err != nil {
		t.Fatalf("valid days filter failed: %v", err)
	}
	if len(sfDays.params) != 2 {
		t.Fatalf("expected 2 SQL params for user+dates, got %d", len(sfDays.params))
	}
	// Too many days (> maxDaysInFilter)
	many := strings.Repeat("2026-01-01,", maxDaysInFilter+2)
	if _, err := buildScopeFilter("days", "", 0, 0, many, uid, ""); err == nil {
		t.Fatal("expected error when exceeding maxDaysInFilter")
	}
}

func TestHandleExportDataAuthAndValidation(t *testing.T) {
	svc := NewService(nil)

	// Unauthenticated -> 401
	recUnauth := httptest.NewRecorder()
	svc.HandleExportData(recUnauth, httptest.NewRequest(http.MethodGet, "/api/export-data", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when unauthenticated, got %d", recUnauth.Code)
	}

	// Authenticated with invalid scope param -> 400
	reqBad := httptest.NewRequest(http.MethodGet, "/api/export-data?scope=day&day=bad-date", nil)
	reqBad = reqBad.WithContext(context.WithValue(reqBad.Context(), auth.UserContextKey, &auth.User{
		UserID: "11111111-1111-1111-1111-111111111111",
		Role:   auth.RoleUser,
	}))
	recBad := httptest.NewRecorder()
	svc.HandleExportData(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad date param, got %d", recBad.Code)
	}
}

func TestHandleExportDataEmptyAndIsolation_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userA, profA string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "exp_"+suffix).Scan(&userA); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, userA)
	})
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'car') RETURNING profile_id::text`, userA).Scan(&profA); err != nil {
		t.Fatalf("insert profile: %v", err)
	}

	svc := NewService(pool)

	// Empty date range returns 200 []
	reqEmpty := httptest.NewRequest(http.MethodGet, "/api/export-data?scope=day&day=2025-01-01&profile_id="+profA, nil)
	reqEmpty = reqEmpty.WithContext(context.WithValue(reqEmpty.Context(), auth.UserContextKey, &auth.User{
		UserID: userA,
		Role:   auth.RoleUser,
	}))
	recEmpty := httptest.NewRecorder()
	svc.HandleExportData(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusOK || strings.TrimSpace(recEmpty.Body.String()) != "[]" {
		t.Fatalf("expected 200 [] for empty range, got %d %s", recEmpty.Code, recEmpty.Body.String())
	}

	// Insert sample point and verify exported payload
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, speed_kmh, geom)
		VALUES ($1::uuid, '2026-06-01T10:00:00Z', 42.5, ST_SetSRID(ST_MakePoint(14.5528, 53.4285), 4326))
	`, profA); err != nil {
		t.Fatalf("insert epoch: %v", err)
	}

	reqDay := httptest.NewRequest(http.MethodGet, "/api/export-data?scope=day&day=2026-06-01&profile_id="+profA, nil)
	reqDay = reqDay.WithContext(context.WithValue(reqDay.Context(), auth.UserContextKey, &auth.User{
		UserID: userA,
		Role:   auth.RoleUser,
	}))
	recDay := httptest.NewRecorder()
	svc.HandleExportData(recDay, reqDay)
	if recDay.Code != http.StatusOK {
		t.Fatalf("export failed: %d %s", recDay.Code, recDay.Body.String())
	}
	var pts []exportDataPoint
	if err := json.Unmarshal(recDay.Body.Bytes(), &pts); err != nil {
		t.Fatalf("unmarshal exported points: %v", err)
	}
	if len(pts) != 1 || pts[0].SpeedKmh != 42.5 {
		t.Fatalf("expected 1 point with speed 42.5, got %+v", pts)
	}
}

func TestExportStepCoversWholePeriod(t *testing.T) {
	for _, c := range []struct {
		total            int64
		requested, limit int
		want             int
	}{{0, 1, 10, 1}, {10, 1, 10, 1}, {11, 1, 10, 2}, {95, 1, 10, 10}, {95, 20, 10, 20}} {
		if got := exportStep(c.total, c.requested, c.limit); got != c.want {
			t.Errorf("exportStep(%d, %d, %d) = %d, want %d", c.total, c.requested, c.limit, got, c.want)
		}
	}
}
