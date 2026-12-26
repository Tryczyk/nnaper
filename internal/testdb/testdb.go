// Package testdb opens the PostgreSQL/PostGIS database used by integration tests.
package testdb

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/db"
)

const defaultURL = "postgresql://nnaper:nnaper@localhost:5432/nnaper_db"

// Open returns a pool with all migrations applied. Without a reachable database the test is skipped,
// unless NNAPER_REQUIRE_DB=1 (CI), where a missing database is a failure.
func Open(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return OpenInZone(t, "UTC")
}

// OpenInZone is Open with nnaper_tz() returning the given IANA zone, as set by APP_TIMEZONE in production.
func OpenInZone(t testing.TB, zone string) *pgxpool.Pool {
	t.Helper()
	dsn := defaultURL
	for _, k := range []string{"TEST_DATABASE_URL", "DB_URL", "DATABASE_URL"} {
		if v := os.Getenv(k); v != "" {
			dsn = v
			break
		}
	}
	unavailable := t.Skipf
	if os.Getenv("NNAPER_REQUIRE_DB") == "1" {
		unavailable = t.Fatalf
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("invalid database URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["nnaper.tz"] = zone
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		unavailable("PostgreSQL unavailable: %v", err)
	}
	t.Cleanup(pool.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		unavailable("PostgreSQL ping failed: %v", err)
	}
	migCtx, migCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migCancel()
	if err := db.RunMigrations(migCtx, pool); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}
	return pool
}

// OpenIsolated returns a pool to a new, empty database that is dropped after the test. It is for tests that wipe
// tables other packages use at the same time, and it never touches the data of the configured database.
func OpenIsolated(t testing.TB) *pgxpool.Pool {
	t.Helper()
	base := Open(t)
	name := fmt.Sprintf("nnaper_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := base.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE template0"); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := base.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	cfg := base.Config()
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}
	return pool
}
