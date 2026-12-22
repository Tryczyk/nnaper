-- +goose Up

ALTER TABLE osm_road_edges ADD COLUMN IF NOT EXISTS access_restricted BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE osm_import_meta ADD COLUMN IF NOT EXISTS access_backfilled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS osm_discovery_grid_meta (
    id            SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    osm_signature TEXT NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS osm_discovery_grid_chunks (
    chunk_x            INT NOT NULL,
    chunk_y            INT NOT NULL,
    drivable_road_mask BYTEA NOT NULL,
    all_road_mask      BYTEA NOT NULL,
    drivable_cells     INT NOT NULL DEFAULT 0,
    PRIMARY KEY (chunk_x, chunk_y)
);

CREATE TABLE IF NOT EXISTS profile_discovery_grid_chunks (
    profile_id     UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    chunk_x        INT NOT NULL,
    chunk_y        INT NOT NULL,
    route_mask     BYTEA NOT NULL,
    enclosed_mask  BYTEA NOT NULL,
    summary_16x16  BYTEA NOT NULL,
    route_cells    INT NOT NULL DEFAULT 0,
    enclosed_cells INT NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (profile_id, chunk_x, chunk_y)
);

CREATE TABLE IF NOT EXISTS profile_discovery_grid_sync (
    profile_id           UUID PRIMARY KEY REFERENCES profiles(profile_id) ON DELETE CASCADE,
    needs_full_rebuild   BOOLEAN NOT NULL DEFAULT TRUE,
    sync_version         BIGINT NOT NULL DEFAULT 0,
    osm_signature        TEXT NOT NULL DEFAULT '',
    route_cells_total    BIGINT NOT NULL DEFAULT 0,
    enclosed_cells_total BIGINT NOT NULL DEFAULT 0,
    last_synced_at       TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS profile_discovery_grid_deltas (
    delta_id    BIGSERIAL PRIMARY KEY,
    profile_id  UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    min_ts      TIMESTAMPTZ,
    max_ts      TIMESTAMPTZ,
    has_null_ts BOOLEAN NOT NULL DEFAULT FALSE,
    min_lon     DOUBLE PRECISION NOT NULL,
    min_lat     DOUBLE PRECISION NOT NULL,
    max_lon     DOUBLE PRECISION NOT NULL,
    max_lat     DOUBLE PRECISION NOT NULL,
    points_cnt  INT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_profile_discovery_grid_deltas_profile
    ON profile_discovery_grid_deltas (profile_id, delta_id);

CREATE TABLE IF NOT EXISTS user_discovery_grid_chunks (
    user_id        UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    chunk_x        INT NOT NULL,
    chunk_y        INT NOT NULL,
    route_mask     BYTEA NOT NULL,
    enclosed_mask  BYTEA NOT NULL,
    summary_16x16  BYTEA NOT NULL,
    route_cells    INT NOT NULL DEFAULT 0,
    enclosed_cells INT NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, chunk_x, chunk_y)
);

CREATE TABLE IF NOT EXISTS user_discovery_grid_sync (
    user_id              UUID PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
    needs_full_rebuild   BOOLEAN NOT NULL DEFAULT TRUE,
    sync_version         BIGINT NOT NULL DEFAULT 0,
    osm_signature        TEXT NOT NULL DEFAULT '',
    route_cells_total    BIGINT NOT NULL DEFAULT 0,
    enclosed_cells_total BIGINT NOT NULL DEFAULT 0,
    last_synced_at       TIMESTAMPTZ
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_epochs_ins()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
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
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_epochs_del()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO profile_discovery_grid_sync (profile_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.profile_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    ON CONFLICT (profile_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = profile_discovery_grid_sync.sync_version + 1;

    DELETE FROM profile_discovery_grid_deltas d
    WHERE d.profile_id IN (SELECT DISTINCT profile_id FROM old_rows);

    INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT p.user_id, TRUE, 1
    FROM old_rows o
    JOIN profiles p ON p.profile_id = o.profile_id
    JOIN users u ON u.user_id = p.user_id
    WHERE p.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = user_discovery_grid_sync.sync_version + 1;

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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_profiles_del()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT o.user_id, TRUE, 1
    FROM old_rows o
    JOIN users u ON u.user_id = o.user_id
    WHERE o.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = user_discovery_grid_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_foggrid_profiles_upd()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    WITH changed AS (
        SELECT o.user_id AS old_uid, n.user_id AS new_uid
        FROM old_rows o
        JOIN new_rows n ON n.profile_id = o.profile_id
        WHERE o.user_id IS DISTINCT FROM n.user_id
    ),
    touched_users AS (
        SELECT old_uid AS user_id FROM changed WHERE old_uid IS NOT NULL
        UNION
        SELECT new_uid AS user_id FROM changed WHERE new_uid IS NOT NULL
    )
    INSERT INTO user_discovery_grid_sync (user_id, needs_full_rebuild, sync_version)
    SELECT DISTINCT tu.user_id, TRUE, 1
    FROM touched_users tu
    JOIN users u ON u.user_id = tu.user_id
    ON CONFLICT (user_id) DO UPDATE SET
        needs_full_rebuild = TRUE,
        sync_version = user_discovery_grid_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS trg_epochs_foggrid_ins ON epochs;
CREATE TRIGGER trg_epochs_foggrid_ins
    AFTER INSERT ON epochs
    REFERENCING NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_foggrid_epochs_ins();

DROP TRIGGER IF EXISTS trg_epochs_foggrid_del ON epochs;
CREATE TRIGGER trg_epochs_foggrid_del
    AFTER DELETE ON epochs
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_foggrid_epochs_del();

DROP TRIGGER IF EXISTS trg_epochs_foggrid_upd ON epochs;
CREATE TRIGGER trg_epochs_foggrid_upd
    AFTER UPDATE ON epochs
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_foggrid_epochs_upd();

DROP TRIGGER IF EXISTS trg_profiles_foggrid_del ON profiles;
CREATE TRIGGER trg_profiles_foggrid_del
    AFTER DELETE ON profiles
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_foggrid_profiles_del();

DROP TRIGGER IF EXISTS trg_profiles_foggrid_upd ON profiles;
CREATE TRIGGER trg_profiles_foggrid_upd
    AFTER UPDATE ON profiles
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_foggrid_profiles_upd();

-- +goose Down

DROP TRIGGER IF EXISTS trg_profiles_foggrid_upd ON profiles;
DROP TRIGGER IF EXISTS trg_profiles_foggrid_del ON profiles;
DROP TRIGGER IF EXISTS trg_epochs_foggrid_upd ON epochs;
DROP TRIGGER IF EXISTS trg_epochs_foggrid_del ON epochs;
DROP TRIGGER IF EXISTS trg_epochs_foggrid_ins ON epochs;

DROP FUNCTION IF EXISTS nnaper_foggrid_profiles_upd();
DROP FUNCTION IF EXISTS nnaper_foggrid_profiles_del();
DROP FUNCTION IF EXISTS nnaper_foggrid_epochs_upd();
DROP FUNCTION IF EXISTS nnaper_foggrid_epochs_del();
DROP FUNCTION IF EXISTS nnaper_foggrid_epochs_ins();

DROP TABLE IF EXISTS user_discovery_grid_sync CASCADE;
DROP TABLE IF EXISTS user_discovery_grid_chunks CASCADE;
DROP TABLE IF EXISTS profile_discovery_grid_deltas CASCADE;
DROP TABLE IF EXISTS profile_discovery_grid_sync CASCADE;
DROP TABLE IF EXISTS profile_discovery_grid_chunks CASCADE;
DROP TABLE IF EXISTS osm_discovery_grid_chunks CASCADE;
DROP TABLE IF EXISTS osm_discovery_grid_meta CASCADE;

ALTER TABLE osm_import_meta DROP COLUMN IF EXISTS access_backfilled;
ALTER TABLE osm_road_edges DROP COLUMN IF EXISTS access_restricted;
