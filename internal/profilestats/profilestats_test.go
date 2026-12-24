package profilestats

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"nnaper/internal/testdb"
)

func TestRidesWithoutRoadMatchingCount_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	var user, prof string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("km_%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user) })
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user).Scan(&prof); err != nil {
		t.Fatal(err)
	}
	// 101 punktów co 0,001° szerokości to ok. 11,1 km; przejazd dopasowany ma odcinek do następnego punktu.
	ride := func(day int, lon float64, matched bool) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO epochs (profile_id, timestamp, geom, geom_snapped, geom_line)
			SELECT $1::uuid, '2026-05-01 10:00+00'::timestamptz + make_interval(days => $2, secs => 5 * i), p, p,
			       CASE WHEN $4 AND i < 100 THEN ST_MakeLine(p, ST_Translate(p, 0, 0.001)) END
			FROM generate_series(0, 100) i, LATERAL (SELECT ST_SetSRID(ST_MakePoint($3, 54 + i * 0.001), 4326) p) x
		`, prof, day, lon, matched); err != nil {
			t.Fatal(err)
		}
	}
	total := func() (km float64) {
		t.Helper()
		if err := Refresh(ctx, pool, prof); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT total_km::float8 FROM profiles WHERE profile_id = $1::uuid`, prof).Scan(&km); err != nil {
			t.Fatal(err)
		}
		return
	}
	ride(0, 18.1, true)
	matched := total()
	ride(1, 18.3, false)
	if both := total(); math.Abs(matched-11.13) > 0.05 || math.Abs(both-2*matched) > 0.05 {
		t.Fatalf("matched ride %.2f km, both %.2f km", matched, both)
	}
}
