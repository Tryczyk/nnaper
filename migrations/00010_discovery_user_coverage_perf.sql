-- +goose Up

CREATE TABLE IF NOT EXISTS user_road_coverage (
    user_id   UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    edge_id   BIGINT NOT NULL REFERENCES osm_road_edges(edge_id) ON DELETE CASCADE,
    covered_m DOUBLE PRECISION NOT NULL CHECK (covered_m >= 0),
    PRIMARY KEY (user_id, edge_id)
);

CREATE TABLE IF NOT EXISTS user_discovery_sync (
    user_id        UUID PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
    is_dirty       BOOLEAN NOT NULL DEFAULT TRUE,
    sync_version   BIGINT NOT NULL DEFAULT 0,
    last_synced_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_user_road_coverage_user_inc
    ON user_road_coverage (user_id, edge_id) INCLUDE (covered_m);

CREATE INDEX IF NOT EXISTS idx_profile_road_coverage_profile_inc
    ON profile_road_coverage (profile_id, edge_id) INCLUDE (covered_m);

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
CREATE OR REPLACE FUNCTION nnaper_mark_profiles_del_dirty()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT o.user_id, TRUE, 1
    FROM old_rows o
    JOIN users u ON u.user_id = o.user_id
    WHERE o.user_id IS NOT NULL
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_mark_profiles_upd_dirty()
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
    INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version)
    SELECT DISTINCT tu.user_id, TRUE, 1
    FROM touched_users tu
    JOIN users u ON u.user_id = tu.user_id
    ON CONFLICT (user_id) DO UPDATE SET
        is_dirty = TRUE,
        sync_version = user_discovery_sync.sync_version + 1;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_ins ON epochs;
CREATE TRIGGER trg_epochs_discovery_dirty_ins
    AFTER INSERT ON epochs
    REFERENCING NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_mark_epochs_ins_dirty();

DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_del ON epochs;
CREATE TRIGGER trg_epochs_discovery_dirty_del
    AFTER DELETE ON epochs
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_mark_epochs_del_dirty();

DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_upd ON epochs;
CREATE TRIGGER trg_epochs_discovery_dirty_upd
    AFTER UPDATE ON epochs
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_mark_epochs_upd_dirty();

DROP TRIGGER IF EXISTS trg_profiles_discovery_dirty_del ON profiles;
CREATE TRIGGER trg_profiles_discovery_dirty_del
    AFTER DELETE ON profiles
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_mark_profiles_del_dirty();

DROP TRIGGER IF EXISTS trg_profiles_discovery_dirty_upd ON profiles;
CREATE TRIGGER trg_profiles_discovery_dirty_upd
    AFTER UPDATE ON profiles
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION nnaper_mark_profiles_upd_dirty();

INSERT INTO user_road_coverage (user_id, edge_id, covered_m)
SELECT p.user_id, prc.edge_id, MAX(prc.covered_m)
FROM profile_road_coverage prc
JOIN profiles p ON p.profile_id = prc.profile_id
WHERE p.user_id IS NOT NULL
GROUP BY p.user_id, prc.edge_id
ON CONFLICT (user_id, edge_id) DO UPDATE SET
    covered_m = EXCLUDED.covered_m;

INSERT INTO user_discovery_sync (user_id, is_dirty, sync_version, last_synced_at)
SELECT u.user_id,
    BOOL_OR(COALESCE(pds.is_dirty, TRUE)) FILTER (WHERE p.profile_id IS NOT NULL) IS TRUE,
    1,
    CURRENT_TIMESTAMP
FROM users u
LEFT JOIN profiles p ON p.user_id = u.user_id
LEFT JOIN profile_discovery_sync pds ON pds.profile_id = p.profile_id
GROUP BY u.user_id
ON CONFLICT (user_id) DO NOTHING;

-- +goose Down

DROP TRIGGER IF EXISTS trg_profiles_discovery_dirty_upd ON profiles;
DROP TRIGGER IF EXISTS trg_profiles_discovery_dirty_del ON profiles;
DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_upd ON epochs;
DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_del ON epochs;
DROP TRIGGER IF EXISTS trg_epochs_discovery_dirty_ins ON epochs;

DROP FUNCTION IF EXISTS nnaper_mark_profiles_upd_dirty();
DROP FUNCTION IF EXISTS nnaper_mark_profiles_del_dirty();
DROP FUNCTION IF EXISTS nnaper_mark_epochs_upd_dirty();
DROP FUNCTION IF EXISTS nnaper_mark_epochs_del_dirty();
DROP FUNCTION IF EXISTS nnaper_mark_epochs_ins_dirty();

DROP INDEX IF EXISTS idx_profile_road_coverage_profile_inc;
DROP INDEX IF EXISTS idx_user_road_coverage_user_inc;
DROP TABLE IF EXISTS user_discovery_sync CASCADE;
DROP TABLE IF EXISTS user_road_coverage CASCADE;
