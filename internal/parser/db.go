package parser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DBClient manages PostgreSQL bulk inserts for parsed telemetry batches.
type DBClient struct {
	pool    *pgxpool.Pool
	ownPool bool
}

func NewDBClient(dbURL string) (*DBClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	config, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return nil, fmt.Errorf("błąd parsowania URL bazy: %w", err)
	}

	config.MaxConns = 16
	config.MinConns = 2
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("błąd łączenia z PostgreSQL: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("błąd ping PostgreSQL: %w", err)
	}

	return &DBClient{pool: pool, ownPool: true}, nil
}

func NewDBClientFromPool(pool *pgxpool.Pool) *DBClient {
	return &DBClient{pool: pool, ownPool: false}
}

func (db *DBClient) Close() {
	if db != nil && db.ownPool && db.pool != nil {
		db.pool.Close()
	}
}

// GetLastPoint returns the most recent point of a profile (if any).
func (db *DBClient) GetLastPoint(ctx context.Context, profileID string) (*time.Time, float64, float64, error) {
	row := db.pool.QueryRow(ctx, `
		SELECT timestamp, ST_Y(geom), ST_X(geom)
		FROM epochs
		WHERE profile_id = $1::uuid
		ORDER BY timestamp DESC NULLS LAST
		LIMIT 1
	`, profileID)

	var ts *time.Time
	var lat, lon *float64
	if err := row.Scan(&ts, &lat, &lon); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, 0, nil
		}
		return nil, 0, 0, err
	}
	if lat == nil || lon == nil {
		return ts, 0, 0, nil
	}
	return ts, *lat, *lon, nil
}

// SaveBatch persists a batch of epochs (both timestamped and timestamp-less) atomically inside a transaction.
func (db *DBClient) SaveBatch(ctx context.Context, epochs []*Epoch) error {
	if len(epochs) == 0 {
		return nil
	}

	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SET LOCAL synchronous_commit = 'OFF';"); err != nil {
		return fmt.Errorf("błąd ustawienia synchronous_commit: %w", err)
	}

	_, err = tx.Exec(ctx, `
		CREATE TEMP TABLE staging_epochs (
			epoch_id       UUID,
			profile_id     UUID,
			timestamp      TIMESTAMPTZ,
			geom           TEXT,
			speed_kmh      NUMERIC,
			altitude_m     NUMERIC,
			hdop           NUMERIC,
			num_satellites SMALLINT,
			fix_quality    SMALLINT,
			g_x            NUMERIC,
			g_y            NUMERIC,
			g_z            NUMERIC,
			geom_snapped   TEXT,
			geom_line      TEXT,
			satellites     JSONB
		) ON COMMIT DROP;
	`)
	if err != nil {
		return fmt.Errorf("błąd create temp staging_epochs: %w", err)
	}

	rows := make([][]any, 0, len(epochs))
	for _, ep := range epochs {
		if ep == nil || !IsValidLatLon(ep.Lat, ep.Lon) {
			continue
		}
		if len(ep.ID) != 36 {
			ep.ID = NewUUID()
		}
		var snappedGeom any
		if ep.GeomSnapped != "" {
			snappedGeom = ep.GeomSnapped
		}
		var lineGeom any
		if ep.GeomLine != "" {
			lineGeom = ep.GeomLine
		}
		var satJSON any
		if len(ep.Satellites) > 0 {
			if b, err := json.Marshal(ep.Satellites); err == nil {
				satJSON = string(b)
			}
		}

		rows = append(rows, []any{
			ep.ID,
			ep.ProfileID,
			ep.Timestamp,
			ep.GeomWKT,
			ep.SpeedKmh,
			ep.AltitudeM,
			ep.HDOP,
			ep.NumSatellites,
			ep.FixQuality,
			ep.GX,
			ep.GY,
			ep.GZ,
			snappedGeom,
			lineGeom,
			satJSON,
		})
	}
	if len(rows) == 0 {
		return tx.Commit(ctx)
	}

	copyCols := []string{
		"epoch_id", "profile_id", "timestamp", "geom", "speed_kmh", "altitude_m",
		"hdop", "num_satellites", "fix_quality", "g_x", "g_y", "g_z",
		"geom_snapped", "geom_line", "satellites",
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"staging_epochs"}, copyCols, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("błąd CopyFrom staging_epochs: %w", err)
	}

	// Deterministic update of existing timestamped epochs using deduplicated staging rows.
	_, err = tx.Exec(ctx, `
		WITH dedup AS (
			SELECT DISTINCT ON (s.profile_id, s.timestamp)
				s.*
			FROM staging_epochs s
			WHERE s.timestamp IS NOT NULL
			ORDER BY s.profile_id, s.timestamp, (s.geom_snapped IS NOT NULL AND s.geom_snapped != '') DESC, s.epoch_id
		)
		UPDATE epochs e
		SET
			geom_snapped = COALESCE(
				CASE WHEN s.geom_snapped IS NOT NULL AND s.geom_snapped != '' THEN ST_GeomFromEWKT(s.geom_snapped) ELSE NULL END,
				e.geom_snapped
			),
			geom_line = COALESCE(
				CASE WHEN s.geom_line IS NOT NULL AND s.geom_line != '' THEN ST_GeomFromEWKT(s.geom_line) ELSE NULL END,
				e.geom_line
			),
			altitude_m = COALESCE(s.altitude_m, e.altitude_m),
			hdop = COALESCE(s.hdop, e.hdop),
			num_satellites = COALESCE(s.num_satellites, e.num_satellites),
			fix_quality = COALESCE(s.fix_quality, e.fix_quality),
			satellites = COALESCE(s.satellites, e.satellites)
		FROM dedup s
		WHERE e.profile_id = s.profile_id
		  AND e.timestamp = s.timestamp
		  AND (
			(s.geom_snapped IS NOT NULL AND s.geom_snapped != '') OR
			(s.geom_line IS NOT NULL AND s.geom_line != '') OR
			s.altitude_m IS NOT NULL OR
			s.hdop IS NOT NULL OR
			s.num_satellites IS NOT NULL OR
			s.fix_quality IS NOT NULL OR
			s.satellites IS NOT NULL
		  );
	`)
	if err != nil {
		return fmt.Errorf("błąd UPDATE epochs z staging_epochs: %w", err)
	}

	// 1. Insert new timestamped epochs (deduplicated by profile_id + timestamp).
	_, err = tx.Exec(ctx, `
		INSERT INTO epochs (
			epoch_id, profile_id, timestamp, geom, speed_kmh, altitude_m, hdop, num_satellites, fix_quality, g_x, g_y, g_z, geom_snapped, geom_line, satellites
		)
		SELECT DISTINCT ON (s.profile_id, s.timestamp)
			s.epoch_id,
			s.profile_id,
			s.timestamp,
			ST_GeomFromEWKT(s.geom),
			s.speed_kmh,
			s.altitude_m,
			s.hdop,
			s.num_satellites,
			s.fix_quality,
			s.g_x,
			s.g_y,
			s.g_z,
			CASE WHEN s.geom_snapped IS NOT NULL AND s.geom_snapped != '' THEN ST_GeomFromEWKT(s.geom_snapped) ELSE NULL END,
			CASE WHEN s.geom_line IS NOT NULL AND s.geom_line != '' THEN ST_GeomFromEWKT(s.geom_line) ELSE NULL END,
			s.satellites
		FROM staging_epochs s
		WHERE s.timestamp IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM epochs e
			WHERE e.profile_id = s.profile_id AND e.timestamp = s.timestamp
		  )
		ORDER BY s.profile_id, s.timestamp, (s.geom_snapped IS NOT NULL AND s.geom_snapped != '') DESC, s.epoch_id
		ON CONFLICT (epoch_id) DO NOTHING;
	`)
	if err != nil {
		return fmt.Errorf("błąd INSERT INTO epochs (timestamped): %w", err)
	}

	// 2. Insert timestamp-less epochs (CSV / GPX / GGA-only NMEA) instead of silently dropping them!
	_, err = tx.Exec(ctx, `
		INSERT INTO epochs (
			epoch_id, profile_id, timestamp, geom, speed_kmh, altitude_m, hdop, num_satellites, fix_quality, g_x, g_y, g_z, geom_snapped, geom_line, satellites
		)
		SELECT
			s.epoch_id,
			s.profile_id,
			NULL,
			ST_GeomFromEWKT(s.geom),
			s.speed_kmh,
			s.altitude_m,
			s.hdop,
			s.num_satellites,
			s.fix_quality,
			s.g_x,
			s.g_y,
			s.g_z,
			CASE WHEN s.geom_snapped IS NOT NULL AND s.geom_snapped != '' THEN ST_GeomFromEWKT(s.geom_snapped) ELSE NULL END,
			CASE WHEN s.geom_line IS NOT NULL AND s.geom_line != '' THEN ST_GeomFromEWKT(s.geom_line) ELSE NULL END,
			s.satellites
		FROM staging_epochs s
		WHERE s.timestamp IS NULL
		ON CONFLICT (epoch_id) DO NOTHING;
	`)
	if err != nil {
		return fmt.Errorf("błąd INSERT INTO epochs (timestamp-less): %w", err)
	}

	return tx.Commit(ctx)
}
