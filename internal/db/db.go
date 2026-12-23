package db

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"nnaper/internal/apptz"
	"nnaper/migrations"
)

type DB struct {
	Pool *pgxpool.Pool
}

var gooseMu sync.Mutex

// Connect initializes a pgxpool connection pool and applies all embedded SQL migrations.
func Connect(ctx context.Context, connString string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("błąd parsowania DB_URL: %w", err)
	}

	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["nnaper.tz"] = apptz.Location().String()
	cfg.MaxConns = 32
	cfg.MinConns = 4
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("błąd łączenia z PostgreSQL: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("błąd pingowania bazy danych: %w", err)
	}

	database := &DB{Pool: pool}
	if err := database.RunMigrations(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("błąd migracji schematu bazy danych: %w", err)
	}

	return database, nil
}

func (d *DB) Close() {
	if d != nil && d.Pool != nil {
		d.Pool.Close()
	}
}

// RunMigrations applies all embedded goose migrations against d.Pool.
func (d *DB) RunMigrations(ctx context.Context) error {
	if d == nil || d.Pool == nil {
		return fmt.Errorf("db migrations: database pool is nil")
	}
	return RunMigrations(ctx, d.Pool)
}

// RunMigrations executes embedded SQL migrations idempotently via goose.
func RunMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("db migrations: pool is nil")
	}

	gooseMu.Lock()
	defer gooseMu.Unlock()

	// Blokada w bazie: kilka procesów (repliki, równoległe pakiety testów) nie migruje schematu naraz.
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("db migrations: %w", err)
	}
	defer lockConn.Release()
	const migrationLockKey = 0x6e6e61706572 // "nnaper"
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(migrationLockKey)); err != nil {
		return fmt.Errorf("db migrations lock: %w", err)
	}
	defer func() {
		if _, err := lockConn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, int64(migrationLockKey)); err != nil {
			log.Printf("[DB WARNING] Failed releasing migration lock: %v", err)
		}
	}()

	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() {
		if err := sqlDB.Close(); err != nil {
			log.Printf("[DB WARNING] Failed closing stdlib wrapper: %v", err)
		}
	}()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("goose set dialect: %w", err)
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	return nil
}

// EnsureDiscoverySchema is a backwards-compatible helper delegating to embedded migrations.
func (d *DB) EnsureDiscoverySchema(ctx context.Context) error {
	if d == nil || d.Pool == nil {
		return fmt.Errorf("discovery schema: database pool is nil")
	}
	return RunMigrations(ctx, d.Pool)
}

// EnsureDiscoverySchema is a backwards-compatible helper delegating to embedded migrations.
func EnsureDiscoverySchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("discovery schema: pool is nil")
	}
	return RunMigrations(ctx, pool)
}
