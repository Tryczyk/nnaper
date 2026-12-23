package share

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"nnaper/internal/auth"

	"nnaper/internal/testdb"
)

func TestFilterPointsOutsidePrivacyZones(t *testing.T) {
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	zones := []PrivacyZone{
		{Label: "Dom", Lat: 54.3520, Lon: 18.6466, RadiusM: 300},
	}
	pts := []ShareTrackPoint{
		{Timestamp: t0, Lat: 54.3521, Lon: 18.6467},                      // inside Dom -> redacted
		{Timestamp: t0.Add(1 * time.Minute), Lat: 54.3600, Lon: 18.6500}, // outside -> segment 1
		{Timestamp: t0.Add(2 * time.Minute), Lat: 54.3650, Lon: 18.6520}, // outside -> segment 1
		{Timestamp: t0.Add(3 * time.Minute), Lat: 54.3522, Lon: 18.6465}, // back inside Dom -> redacted & splits!
		{Timestamp: t0.Add(4 * time.Minute), Lat: 54.3750, Lon: 18.6600}, // outside -> segment 2
		{Timestamp: t0.Add(5 * time.Minute), Lat: 54.3800, Lon: 18.6650}, // outside -> segment 2
	}

	segs, visCnt, redCnt, distKM, _, bbox := FilterPointsOutsidePrivacyZones(pts, zones)
	if visCnt != 4 || redCnt != 2 || len(segs) != 2 || distKM <= 0 || bbox == nil {
		t.Fatalf("unexpected filter result: segs=%d vis=%d red=%d dist=%v bbox=%v", len(segs), visCnt, redCnt, distKM, bbox)
	}
}

func shareReq(method, target, body, userID string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		ctx := context.WithValue(req.Context(), auth.UserContextKey, &auth.User{
			UserID:   userID,
			Username: "sharetester",
			Role:     auth.RoleUser,
		})
		req = req.WithContext(ctx)
	}
	return req
}

func TestPrivacyZonesAndShareLifecycle_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userA, userB, profA string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, email) VALUES ($1, 'secret_hash', 'private@example.com') RETURNING user_id::text`, "sh_a_"+suffix).Scan(&userA); err != nil {
		t.Fatalf("insert userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, "sh_b_"+suffix).Scan(&userB); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, userA).Scan(&profA); err != nil {
		t.Fatalf("insert profA: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id IN ($1::uuid, $2::uuid)`, userA, userB)
	})

	svc := NewService(pool)
	r := chi.NewRouter()
	r.Get("/api/auth/privacy-zones", svc.HandleListPrivacyZones)
	r.Post("/api/auth/privacy-zones", svc.HandleCreatePrivacyZone)
	r.Delete("/api/auth/privacy-zones/{zone_id}", svc.HandleDeletePrivacyZone)
	r.Post("/api/share", svc.HandleCreateShare)
	r.Delete("/api/share/{share_id}", svc.HandleRevokeShare)
	r.Get("/api/public/share/{token}", svc.HandleGetPublicShare)

	// Insert epochs (one inside privacy zone near 54.352, 18.6466, two outside)
	tDay := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	pts := [][2]float64{{54.3520, 18.6466}, {54.3620, 18.6500}, {54.3680, 18.6550}}
	for i, p := range pts {
		_, err := pool.Exec(ctx, `INSERT INTO epochs (profile_id, timestamp, geom) VALUES ($1::uuid, $2, ST_SetSRID(ST_MakePoint($3, $4), 4326))`,
			profA, tDay.Add(time.Duration(i)*time.Minute), p[1], p[0])
		if err != nil {
			t.Fatalf("insert epoch: %v", err)
		}
	}

	// 1. Add privacy zone covering first point
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodPost, "/api/auth/privacy-zones", `{"label":"Dom","lat":54.3520,"lon":18.6466,"radius_m":500}`, userA))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create privacy zone failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Create share for 2026-06-15
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodPost, "/api/share", fmt.Sprintf(`{"profile_id":%q,"scope":"day","label":"Przejazd czerwcowy","params":{"day":"2026-06-15"},"ttl_hours":24}`, profA), userA))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create share failed: %d %s", rec.Code, rec.Body.String())
	}
	var createOut struct {
		Share SharedLink `json:"share"`
		Token string     `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createOut)
	if createOut.Token == "" || createOut.Share.ShareID == "" {
		t.Fatalf("missing token/share_id: %s", rec.Body.String())
	}

	// 3. Public fetch without auth -> redacted 1 point, returns 2 visible points, zero secrets
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodGet, "/api/public/share/"+createOut.Token, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("public share fetch failed: %d %s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	if strings.Contains(bodyStr, "private@example.com") || strings.Contains(bodyStr, "secret_hash") || strings.Contains(bodyStr, userA) {
		t.Fatalf("sensitive account data leaked in public share: %s", bodyStr)
	}
	var pubOut PublicSharePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &pubOut)
	if pubOut.RedactedCount != 1 || pubOut.PointsCount != 2 {
		t.Fatalf("expected redacted=1 points=2, got redacted=%d points=%d", pubOut.RedactedCount, pubOut.PointsCount)
	}

	// 4. User B cannot revoke User A's share
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodDelete, "/api/share/"+createOut.Share.ShareID, "", userB))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-user revoke, got %d", rec.Code)
	}

	// 5. User A revokes share -> public endpoint returns 410 Gone
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodDelete, "/api/share/"+createOut.Share.ShareID, "", userA))
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodGet, "/api/public/share/"+createOut.Token, "", ""))
	if rec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone after revoke, got %d", rec.Code)
	}

	// 6. Expired token directly in DB -> 410 Gone
	expToken := auth.GenerateToken()
	_, _ = pool.Exec(ctx, `INSERT INTO shared_links (token_hash, user_id, scope, label, expires_at) VALUES ($1, $2::uuid, 'discovery', 'Old', $3)`,
		auth.HashToken(expToken), userA, time.Now().UTC().Add(-1*time.Hour))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodGet, "/api/public/share/"+expToken, "", ""))
	if rec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired token, got %d", rec.Code)
	}

	// 7. Discovery totals are cached: the public link must not rescan the road network on every request
	discToken := auth.GenerateToken()
	if _, err := pool.Exec(ctx, `INSERT INTO shared_links (token_hash, user_id, scope, label, expires_at) VALUES ($1, $2::uuid, 'discovery', 'D', $3)`,
		auth.HashToken(discToken), userA, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("insert discovery share: %v", err)
	}
	for range 2 {
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, shareReq(http.MethodGet, "/api/public/share/"+discToken, "", ""))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "coverage_pct") {
			t.Fatalf("discovery share failed: %d %s", rec.Code, rec.Body.String())
		}
	}
	if svc.discoveryCache.Len() != 1 {
		t.Fatalf("expected 1 cached discovery result, got %d", svc.discoveryCache.Len())
	}
}

func TestLongShareIsMarkedTruncated_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)
	var userID, profileID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`,
		fmt.Sprintf("sh_long_%d", time.Now().UnixNano())).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, userID) })
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, userID).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom)
		SELECT $1::uuid, '2026-06-15T00:00:00Z'::timestamptz + i * interval '1 second', ST_SetSRID(ST_MakePoint(18 + i / 1e5, 54), 4326)
		FROM generate_series(0, $2::int) i`, profileID, maxSharePoints); err != nil {
		t.Fatal(err)
	}
	token := auth.GenerateToken()
	if _, err := pool.Exec(ctx, `INSERT INTO shared_links (token_hash, user_id, profile_id, scope, label, params_json, expires_at)
		VALUES ($1, $2::uuid, $3::uuid, 'day', 'Long', '{"day":"2026-06-15"}', $4)`,
		auth.HashToken(token), userID, profileID, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Get("/api/public/share/{token}", NewService(pool).HandleGetPublicShare)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, shareReq(http.MethodGet, "/api/public/share/"+token, "", ""))
	var out PublicSharePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || !out.Truncated || out.PointsCount != maxSharePoints {
		t.Fatalf("status=%d truncated=%v points=%d", rec.Code, out.Truncated, out.PointsCount)
	}
}
