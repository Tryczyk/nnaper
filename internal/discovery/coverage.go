package discovery

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

var (
	rebuildSF     singleflight.Group
	userRebuildSF singleflight.Group
)

// MarkProfileCoverageDirty flags a single profile for coverage recomputation on next discovery read.
func MarkProfileCoverageDirty(ctx context.Context, pool *pgxpool.Pool, profileID string) error {
	if pool == nil {
		return nil
	}
	pID := strings.TrimSpace(profileID)
	if !isValidUUID(pID) {
		return nil
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
		SELECT p.profile_id, TRUE, 1
		FROM profiles p
		WHERE p.profile_id = $1::uuid
		ON CONFLICT (profile_id) DO UPDATE SET
			is_dirty = TRUE,
			sync_version = profile_discovery_sync.sync_version + 1;
	`, pID)
	if err != nil {
		return fmt.Errorf("mark profile coverage dirty (%s): %w", pID, err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
		SELECT p.user_id, TRUE, 1
		FROM profiles p
		JOIN users u ON u.user_id = p.user_id
		WHERE p.profile_id = $1::uuid AND p.user_id IS NOT NULL
		ON CONFLICT (user_id) DO UPDATE SET
			is_dirty = TRUE,
			sync_version = user_discovery_sync.sync_version + 1;
	`, pID)
	if err != nil {
		return fmt.Errorf("mark user sync dirty for profile (%s): %w", pID, err)
	}
	return nil
}

// MarkUserCoverageDirty flags all profiles belonging to userID for coverage recomputation.
func MarkUserCoverageDirty(ctx context.Context, pool *pgxpool.Pool, userID string) error {
	if pool == nil {
		return nil
	}
	uID := strings.TrimSpace(userID)
	if !isValidUUID(uID) {
		return nil
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
		SELECT p.profile_id, TRUE, 1
		FROM profiles p
		WHERE p.user_id = $1::uuid
		ON CONFLICT (profile_id) DO UPDATE SET
			is_dirty = TRUE,
			sync_version = profile_discovery_sync.sync_version + 1;
	`, uID)
	if err != nil {
		return fmt.Errorf("mark user coverage dirty (%s): %w", uID, err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
		SELECT u.user_id, TRUE, 1
		FROM users u
		WHERE u.user_id = $1::uuid
		ON CONFLICT (user_id) DO UPDATE SET
			is_dirty = TRUE,
			sync_version = user_discovery_sync.sync_version + 1;
	`, uID)
	if err != nil {
		return fmt.Errorf("mark user discovery sync dirty (%s): %w", uID, err)
	}
	return nil
}

// RebuildProfileCoverage recomputes profile_road_coverage for profileID with singleflight + advisory lock
// and TOCTOU-safe epoch count verification.
func RebuildProfileCoverage(ctx context.Context, pool *pgxpool.Pool, profileID string) error {
	if pool == nil {
		return fmt.Errorf("rebuild profile coverage: pool is nil")
	}
	pID := strings.TrimSpace(profileID)
	if !isValidUUID(pID) {
		return fmt.Errorf("rebuild profile coverage: invalid profile_id %q", profileID)
	}

	ch := rebuildSF.DoChan(pID, func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		return nil, rebuildProfileCoverageTx(runCtx, pool, pID)
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}

func rebuildProfileCoverageTx(ctx context.Context, pool *pgxpool.Pool, profileID string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin coverage rebuild tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1));`, profileID); err != nil {
		return fmt.Errorf("advisory lock for profile %s: %w", profileID, err)
	}

	var profileExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid);`, profileID).Scan(&profileExists); err != nil {
		return fmt.Errorf("check profile existence %s: %w", profileID, err)
	}
	if !profileExists {
		return tx.Commit(ctx)
	}

	var versionBefore int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM profile_discovery_sync WHERE profile_id = $1::uuid;`, profileID).Scan(&versionBefore)

	var epochsCountBefore int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM epochs WHERE profile_id = $1::uuid;`, profileID).Scan(&epochsCountBefore); err != nil {
		return fmt.Errorf("count epochs before (%s): %w", profileID, err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM profile_road_coverage WHERE profile_id = $1::uuid;`, profileID); err != nil {
		return fmt.Errorf("delete old coverage (%s): %w", profileID, err)
	}

	if epochsCountBefore > 0 {
		const coverageInsertSQL = `
			WITH pts AS (
				SELECT DISTINCT ON (ST_SnapToGrid(COALESCE(e.geom_snapped, e.geom), 0.0001))
					COALESCE(e.geom_snapped, e.geom) AS pt
				FROM epochs e
				WHERE e.profile_id = $1::uuid
				ORDER BY ST_SnapToGrid(COALESCE(e.geom_snapped, e.geom), 0.0001), e.epoch_id
			),
			segs AS (
				SELECT DISTINCT ON (
					ST_SnapToGrid(ST_StartPoint(e.geom_line), 0.0001),
					ST_SnapToGrid(ST_EndPoint(e.geom_line), 0.0001)
				)
					e.geom_line AS ln
				FROM epochs e
				WHERE e.profile_id = $1::uuid
				  AND e.geom_line IS NOT NULL
				  AND NOT ST_IsEmpty(e.geom_line)
				  AND ST_Length(e.geom_line::geography) <= 150.0
				ORDER BY
					ST_SnapToGrid(ST_StartPoint(e.geom_line), 0.0001),
					ST_SnapToGrid(ST_EndPoint(e.geom_line), 0.0001),
					e.epoch_id
			),
			track_geoms AS (
				SELECT pt AS g FROM pts
				UNION ALL
				SELECT ln AS g FROM segs
			),
			edge_buffers AS (
				SELECT
					r.edge_id,
					r.length_m,
					r.geom AS edge_geom,
					ST_Union(
						ST_Buffer(
							ST_Transform(tg.g, 3857),
							22.0 / GREATEST(0.2, COS(RADIANS(ST_Y(ST_Centroid(r.geom))))),
							'quad_segs=3'
						)
					) AS buf_3857
				FROM track_geoms tg
				JOIN osm_road_edges r
				  ON r.geom && ST_Expand(tg.g, 0.00025 / GREATEST(0.15, COS(RADIANS(ST_Y(ST_Centroid(tg.g))))))
				 AND ST_DWithin(r.geom::geography, tg.g::geography, 22.0)
				GROUP BY r.edge_id, r.length_m, r.geom
			),
			computed AS (
				SELECT
					edge_id,
					length_m,
					LEAST(
						length_m,
						GREATEST(
							0.0,
							length_m * COALESCE(
								ST_Length(
									ST_CollectionExtract(
										ST_Intersection(ST_Transform(edge_geom, 3857), buf_3857),
										2
									)
								) / NULLIF(ST_Length(ST_Transform(edge_geom, 3857)), 0),
								0.0
							)
						)
					) AS raw_covered_m
				FROM edge_buffers
			)
			INSERT INTO profile_road_coverage (profile_id, edge_id, covered_m)
			SELECT $1::uuid, edge_id, raw_covered_m
			FROM computed
			WHERE raw_covered_m > 0
			  AND NOT (raw_covered_m < 5.0 AND raw_covered_m < length_m * 0.25);
		`
		if _, err := tx.Exec(ctx, coverageInsertSQL, profileID); err != nil {
			return fmt.Errorf("compute road coverage (%s): %w", profileID, err)
		}
	}

	var epochsCountAfter int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM epochs WHERE profile_id = $1::uuid;`, profileID).Scan(&epochsCountAfter); err != nil {
		return fmt.Errorf("count epochs after (%s): %w", profileID, err)
	}
	var versionAfter int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM profile_discovery_sync WHERE profile_id = $1::uuid;`, profileID).Scan(&versionAfter)

	stillDirty := epochsCountAfter != epochsCountBefore || versionAfter != versionBefore
	if _, err := tx.Exec(ctx, `
		INSERT INTO profile_discovery_sync (profile_id, synced_epochs_cnt, is_dirty, sync_version, last_synced_at)
		VALUES ($1::uuid, $2, $3, $4, CURRENT_TIMESTAMP)
		ON CONFLICT (profile_id) DO UPDATE SET
			synced_epochs_cnt = EXCLUDED.synced_epochs_cnt,
			is_dirty = CASE
				WHEN profile_discovery_sync.sync_version != $4 THEN TRUE
				ELSE EXCLUDED.is_dirty
			END,
			last_synced_at = EXCLUDED.last_synced_at;
	`, profileID, epochsCountBefore, stillDirty, versionBefore); err != nil {
		return fmt.Errorf("update profile_discovery_sync (%s): %w", profileID, err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
		SELECT p.user_id, TRUE, 1
		FROM profiles p
		JOIN users u ON u.user_id = p.user_id
		WHERE p.profile_id = $1::uuid AND p.user_id IS NOT NULL
		ON CONFLICT (user_id) DO UPDATE SET
			is_dirty = TRUE,
			sync_version = user_discovery_sync.sync_version + 1;
	`, profileID); err != nil {
		return fmt.Errorf("mark user_discovery_sync dirty after profile rebuild (%s): %w", profileID, err)
	}

	return tx.Commit(ctx)
}

// RebuildUserCoverage materializes user_road_coverage as the union MAX(covered_m) across user profiles.
func RebuildUserCoverage(ctx context.Context, pool *pgxpool.Pool, userID string) error {
	if pool == nil {
		return fmt.Errorf("rebuild user coverage: pool is nil")
	}
	uID := strings.TrimSpace(userID)
	if !isValidUUID(uID) {
		return fmt.Errorf("rebuild user coverage: invalid user_id %q", userID)
	}

	ch := userRebuildSF.DoChan(uID, func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		return nil, rebuildUserCoverageTx(runCtx, pool, uID)
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}

func rebuildUserCoverageTx(ctx context.Context, pool *pgxpool.Pool, userID string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin user coverage rebuild tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('user_cov:' || $1));`, userID); err != nil {
		return fmt.Errorf("advisory lock for user %s: %w", userID, err)
	}

	var userExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1::uuid);`, userID).Scan(&userExists); err != nil {
		return fmt.Errorf("check user existence %s: %w", userID, err)
	}
	if !userExists {
		return tx.Commit(ctx)
	}

	var versionBefore int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM user_discovery_sync WHERE user_id = $1::uuid;`, userID).Scan(&versionBefore)

	if _, err := tx.Exec(ctx, `DELETE FROM user_road_coverage WHERE user_id = $1::uuid;`, userID); err != nil {
		return fmt.Errorf("delete old user coverage (%s): %w", userID, err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_road_coverage (user_id, edge_id, covered_m)
		SELECT $1::uuid, prc.edge_id, MAX(prc.covered_m)
		FROM profile_road_coverage prc
		JOIN profiles p ON p.profile_id = prc.profile_id
		WHERE p.user_id = $1::uuid
		GROUP BY prc.edge_id;
	`, userID); err != nil {
		return fmt.Errorf("insert user_road_coverage (%s): %w", userID, err)
	}

	var versionAfter int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM user_discovery_sync WHERE user_id = $1::uuid;`, userID).Scan(&versionAfter)

	stillDirty := versionAfter != versionBefore
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version, last_synced_at)
		VALUES ($1::uuid, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE SET
			is_dirty = CASE
				WHEN user_discovery_sync.sync_version != $3 THEN TRUE
				ELSE EXCLUDED.is_dirty
			END,
			last_synced_at = EXCLUDED.last_synced_at;
	`, userID, stillDirty, versionBefore); err != nil {
		return fmt.Errorf("update user_discovery_sync (%s): %w", userID, err)
	}

	return tx.Commit(ctx)
}

// EnsureUserCoverageFresh rebuilds any missing or dirty profile coverage (and user union when profileID == "").
func EnsureUserCoverageFresh(ctx context.Context, pool *pgxpool.Pool, userID, profileID string) error {
	if pool == nil {
		return fmt.Errorf("ensure coverage fresh: pool is nil")
	}

	var query string
	var args []any
	if profileID != "" {
		query = `
			SELECT p.profile_id::text,
				COALESCE(s.is_dirty, TRUE) AS is_dirty
			FROM profiles p
			LEFT JOIN profile_discovery_sync s ON s.profile_id = p.profile_id
			WHERE p.user_id = $1::uuid AND p.profile_id = $2::uuid;
		`
		args = []any{userID, profileID}
	} else {
		query = `
			SELECT p.profile_id::text,
				COALESCE(s.is_dirty, TRUE) AS is_dirty
			FROM profiles p
			LEFT JOIN profile_discovery_sync s ON s.profile_id = p.profile_id
			WHERE p.user_id = $1::uuid
			ORDER BY p.created_at ASC;
		`
		args = []any{userID}
	}

	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query profile sync states: %w", err)
	}
	defer rows.Close()

	var staleProfiles []string
	for rows.Next() {
		var pID string
		var isDirty bool
		if err := rows.Scan(&pID, &isDirty); err != nil {
			return fmt.Errorf("scan profile sync state: %w", err)
		}
		if isDirty {
			staleProfiles = append(staleProfiles, pID)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate profile sync states: %w", err)
	}

	for _, pID := range staleProfiles {
		if err := RebuildProfileCoverage(ctx, pool, pID); err != nil {
			return err
		}
	}

	if profileID == "" {
		var userDirty bool
		err := pool.QueryRow(ctx, `SELECT COALESCE(is_dirty, TRUE) FROM user_discovery_sync WHERE user_id = $1::uuid;`, userID).Scan(&userDirty)
		if err != nil || userDirty || len(staleProfiles) > 0 {
			if err := RebuildUserCoverage(ctx, pool, userID); err != nil {
				return err
			}
		}
	}
	return nil
}

// RefreshUserCoverage forces a synchronous rebuild of all matching user profiles.
func RefreshUserCoverage(ctx context.Context, pool *pgxpool.Pool, userID, profileID string) (int, error) {
	if pool == nil {
		return 0, fmt.Errorf("refresh coverage: pool is nil")
	}

	var query string
	var args []any
	if profileID != "" {
		query = `SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid AND profile_id = $2::uuid;`
		args = []any{userID, profileID}
	} else {
		query = `SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid ORDER BY created_at ASC;`
		args = []any{userID}
	}

	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("list profiles for refresh: %w", err)
	}
	defer rows.Close()

	var profileIDs []string
	for rows.Next() {
		var pID string
		if err := rows.Scan(&pID); err != nil {
			return 0, err
		}
		profileIDs = append(profileIDs, pID)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, pID := range profileIDs {
		if err := RebuildProfileCoverage(ctx, pool, pID); err != nil {
			return 0, err
		}
	}
	if profileID == "" {
		if err := RebuildUserCoverage(ctx, pool, userID); err != nil {
			return 0, err
		}
	}
	return len(profileIDs), nil
}

func isValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}
