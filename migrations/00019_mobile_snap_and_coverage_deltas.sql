-- +goose Up

-- Kolejka przejazdów z telefonu czekających na dopasowanie do dróg (OSRM).
CREATE TABLE IF NOT EXISTS mobile_snap_queue (
    queue_id   BIGSERIAL PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    min_ts     TIMESTAMPTZ NOT NULL,
    max_ts     TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_mobile_snap_queue_profile ON mobile_snap_queue (profile_id, queue_id);

-- Przejazdy zapisane przed tą zmianą. Punkty z telefonu mają domyślne satellites = '[]', a z importu NULL lub listę.
INSERT INTO mobile_snap_queue (profile_id, min_ts, max_ts)
SELECT e.profile_id, MIN(e.timestamp), MAX(e.timestamp)
FROM epochs e
WHERE e.profile_id IN (SELECT profile_id FROM mobile_ingest_batches)
  AND e.timestamp IS NOT NULL
  AND e.satellites = '[]'::jsonb
GROUP BY e.profile_id;

-- Pokrycie dróg: zmienione komórki siatki 0,005 stopnia od ostatniego przeliczenia (tylko dopisywanie).
CREATE TABLE IF NOT EXISTS profile_coverage_deltas (
    delta_id   BIGSERIAL PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    cell_x     INT NOT NULL,
    cell_y     INT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_profile_coverage_deltas_profile ON profile_coverage_deltas (profile_id, delta_id);

-- track_deltas: wyzwalacze zapisują zmiany; needs_full: pokrycie trzeba policzyć od zera.
ALTER TABLE profile_discovery_sync ADD COLUMN IF NOT EXISTS track_deltas BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE profile_discovery_sync ADD COLUMN IF NOT EXISTS needs_full BOOLEAN NOT NULL DEFAULT TRUE;
UPDATE profile_discovery_sync SET track_deltas = TRUE, needs_full = FALSE
WHERE NOT is_dirty AND last_synced_at IS NOT NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_ins_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM new_rows nr
    JOIN profiles p ON p.profile_id = nr.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM new_rows nr
    JOIN profiles p ON p.profile_id = nr.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    INSERT INTO profile_coverage_deltas (profile_id, cell_x, cell_y)
    SELECT DISTINCT t.profile_id, FLOOR(ST_X(t.pt) / 0.005)::int, FLOOR(ST_Y(t.pt) / 0.005)::int
    FROM (SELECT profile_id, COALESCE(geom_snapped, geom) AS pt FROM new_rows) t
    JOIN profiles p ON p.profile_id = t.profile_id
    JOIN profile_discovery_sync s ON s.profile_id = t.profile_id
    WHERE s.track_deltas;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_del_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    INSERT INTO profile_coverage_deltas (profile_id, cell_x, cell_y)
    SELECT DISTINCT t.profile_id, FLOOR(ST_X(t.pt) / 0.005)::int, FLOOR(ST_Y(t.pt) / 0.005)::int
    FROM (SELECT profile_id, COALESCE(geom_snapped, geom) AS pt FROM old_rows) t
    JOIN profiles p ON p.profile_id = t.profile_id
    JOIN profile_discovery_sync s ON s.profile_id = t.profile_id
    WHERE s.track_deltas;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_upd_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    WITH touched_profiles AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM touched_profiles tp
    JOIN profiles p ON p.profile_id = tp.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    WITH touched_profiles AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM touched_profiles tp
    JOIN profiles p ON p.profile_id = tp.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    INSERT INTO profile_coverage_deltas (profile_id, cell_x, cell_y)
    SELECT DISTINCT t.profile_id, FLOOR(ST_X(t.pt) / 0.005)::int, FLOOR(ST_Y(t.pt) / 0.005)::int
    FROM (SELECT profile_id, COALESCE(geom_snapped, geom) AS pt FROM old_rows UNION ALL SELECT profile_id, COALESCE(geom_snapped, geom) AS pt FROM new_rows) t
    JOIN profiles p ON p.profile_id = t.profile_id
    JOIN profile_discovery_sync s ON s.profile_id = t.profile_id
    WHERE s.track_deltas;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_epochs_upd()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    -- Dopasowanie śladu do dróg przesuwa punkty o kilka-kilkanaście metrów: wystarczy dopisać zmieniony odcinek.
    IF current_setting('nnaper.snap_update', true) = 'on' THEN
        INSERT INTO profile_discovery_grid_sync (profile_id, needs_full_rebuild, sync_version)
        SELECT DISTINCT p.profile_id, TRUE, 1
        FROM new_rows nr
        JOIN profiles p ON p.profile_id = nr.profile_id
        ON CONFLICT (profile_id) DO UPDATE SET
            sync_version = profile_discovery_grid_sync.sync_version + 1;

        INSERT INTO profile_discovery_grid_deltas (
            profile_id, min_ts, max_ts, has_null_ts, min_lon, min_lat, max_lon, max_lat, points_cnt
        )
        SELECT
            nr.profile_id,
            MIN(nr.timestamp),
            MAX(nr.timestamp),
            BOOL_OR(nr.timestamp IS NULL),
            MIN(ST_X(COALESCE(nr.geom_snapped, nr.geom))),
            MIN(ST_Y(COALESCE(nr.geom_snapped, nr.geom))),
            MAX(ST_X(COALESCE(nr.geom_snapped, nr.geom))),
            MAX(ST_Y(COALESCE(nr.geom_snapped, nr.geom))),
            COUNT(*)::int
        FROM new_rows nr
        JOIN profile_discovery_grid_sync s ON s.profile_id = nr.profile_id
        WHERE s.needs_full_rebuild = FALSE
        GROUP BY nr.profile_id;

        INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
        SELECT DISTINCT p.user_id, TRUE, 1
        FROM new_rows nr
        JOIN profiles p ON p.profile_id = nr.profile_id
        JOIN users u ON u.user_id = p.user_id
        WHERE p.user_id IS NOT NULL
        ON CONFLICT (user_id) DO UPDATE SET
            needs_full_rebuild = TRUE,
            sync_version = user_discovery_grid_sync.sync_version + 1;

        RETURN NULL;
    END IF;

    WITH touched AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO profile_discovery_grid_sync (profile_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM touched t
    JOIN profiles p ON p.profile_id = t.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = profile_discovery_grid_sync.sync_version + 1;

    DELETE FROM profile_discovery_grid_deltas d
    WHERE d.profile_id IN (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    );

    WITH touched AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM touched t
    JOIN profiles p ON p.profile_id = t.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = user_discovery_grid_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_ins_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM new_rows nr
    JOIN profiles p ON p.profile_id = nr.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM new_rows nr
    JOIN profiles p ON p.profile_id = nr.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_del_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_epochs_upd_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    WITH touched_profiles AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO profile_discovery_sync (profile_id, is_dirty, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM touched_profiles tp
    JOIN profiles p ON p.profile_id = tp.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = profile_discovery_sync.sync_version + 1;

    WITH touched_profiles AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM touched_profiles tp
    JOIN profiles p ON p.profile_id = tp.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_epochs_upd()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    WITH touched AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO profile_discovery_grid_sync (profile_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM touched t
    JOIN profiles p ON p.profile_id = t.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = profile_discovery_grid_sync.sync_version + 1;

    DELETE FROM profile_discovery_grid_deltas d
    WHERE d.profile_id IN (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    );

    WITH touched AS (
        SELECT profile_id FROM old_rows
        UNION
        SELECT profile_id FROM new_rows
    )
    INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM touched t
    JOIN profiles p ON p.profile_id = t.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = user_discovery_grid_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

ALTER TABLE profile_discovery_sync DROP COLUMN IF EXISTS needs_full;
ALTER TABLE profile_discovery_sync DROP COLUMN IF EXISTS track_deltas;
DROP TABLE IF EXISTS profile_coverage_deltas;
DROP TABLE IF EXISTS mobile_snap_queue;
