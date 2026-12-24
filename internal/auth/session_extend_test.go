package auth

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nnaper/internal/testdb"
)

func TestSessionIsExtendedByUse_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	svc := NewService(pool, ServiceOptions{SessionTTL: 30 * 24 * time.Hour})
	var user string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("sess_%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user) })
	token, _, err := svc.createSessionWithMeta(ctx, user, "", "web")
	if err != nil {
		t.Fatal(err)
	}
	age := func(days float64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE user_sessions SET created_at = created_at - $2 * INTERVAL '1 day', last_seen_at = last_seen_at - $2 * INTERVAL '1 day', expires_at = expires_at - $2 * INTERVAL '1 day' WHERE user_id = $1::uuid`, user, days); err != nil {
			t.Fatal(err)
		}
	}
	use := func() (alive bool, daysLeft, idleDays float64) {
		t.Helper()
		u, err := GetUserFromToken(ctx, pool, token)
		if err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM expires_at - CURRENT_TIMESTAMP) / 86400, EXTRACT(EPOCH FROM CURRENT_TIMESTAMP - last_seen_at) / 86400 FROM user_sessions WHERE user_id = $1::uuid`, user).Scan(&daysLeft, &idleDays); err != nil {
			t.Fatal(err)
		}
		return u != nil, daysLeft, idleDays
	}
	for i := 0; i < 3; i++ { // używana co 25 dni żyje dłużej niż 30 dni
		age(25)
		if alive, left, idle := use(); !alive || math.Abs(left-30) > 0.01 || idle > 0.01 {
			t.Fatalf("round %d: alive=%t left=%.2f idle=%.2f", i, alive, left, idle)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	rec := httptest.NewRecorder()
	AuthMiddleware(pool, false)(http.HandlerFunc(svc.HandleMe)).ServeHTTP(rec, req)
	var renewed bool
	for _, c := range rec.Result().Cookies() {
		renewed = renewed || (c.Name == SessionCookieName && c.Value == token && c.MaxAge > 29*24*3600)
	}
	if !renewed {
		t.Fatalf("session cookie not renewed: %v", rec.Header())
	}

	if _, err := pool.Exec(ctx, `UPDATE user_sessions SET created_at = CURRENT_TIMESTAMP - INTERVAL '360 days', last_seen_at = last_seen_at - INTERVAL '1 day' WHERE user_id = $1::uuid`, user); err != nil {
		t.Fatal(err)
	}
	if alive, left, _ := use(); !alive || left > 30.01 {
		t.Fatalf("near the yearly limit: alive=%t left=%.2f", alive, left)
	}
	age(31)
	if alive, _, _ := use(); alive {
		t.Fatal("an unused session must expire")
	}
}
