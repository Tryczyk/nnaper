-- +goose Up
-- +goose StatementBegin

-- 1. Guarantee UNIQUE index on epochs (profile_id, timestamp) even on pre-goose databases
DELETE FROM epochs a
USING epochs b
WHERE a.epoch_id < b.epoch_id
  AND a.profile_id = b.profile_id
  AND a.timestamp IS NOT NULL
  AND a.timestamp = b.timestamp;

CREATE UNIQUE INDEX IF NOT EXISTS uq_epochs_profile_timestamp
    ON epochs (profile_id, timestamp);

-- 2. Track OSM indexer parser version so upgraded enforcement/OPP/RedLight extraction re-indexes cleanly once
ALTER TABLE osm_import_meta
    ADD COLUMN IF NOT EXISTS parser_version INTEGER NOT NULL DEFAULT 1;

-- 3. Dedicated CANARD (GITD) + Overpass speed camera, OPP, and RedLight registry
CREATE TABLE IF NOT EXISTS canard_devices (
    id           BIGSERIAL PRIMARY KEY,
    external_id  VARCHAR(128) NOT NULL UNIQUE,
    source       VARCHAR(32)  NOT NULL DEFAULT 'canard_osm',
    category     VARCHAR(32)  NOT NULL,
    subtype      VARCHAR(64)  NOT NULL DEFAULT '',
    name         TEXT         NOT NULL DEFAULT '',
    locality     TEXT         NOT NULL DEFAULT '',
    voivodeship  TEXT         NOT NULL DEFAULT '',
    road_ref     VARCHAR(64)  NOT NULL DEFAULT '',
    maxspeed     VARCHAR(32)  NOT NULL DEFAULT '',
    device_model VARCHAR(128) NOT NULL DEFAULT '',
    direction    VARCHAR(64)  NOT NULL DEFAULT '',
    canard_ref   VARCHAR(64)  NOT NULL DEFAULT '',
    is_active    BOOLEAN      NOT NULL DEFAULT TRUE,
    tags         JSONB        NOT NULL DEFAULT '{}'::jsonb,
    geom         GEOMETRY(Geometry, 4326) NOT NULL,
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_canard_devices_geom
    ON canard_devices USING GIST (geom);

CREATE INDEX IF NOT EXISTS idx_canard_devices_category
    ON canard_devices (category) WHERE is_active = TRUE;

CREATE TABLE IF NOT EXISTS canard_sync_meta (
    id                 INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    last_synced_at     TIMESTAMPTZ,
    last_source        VARCHAR(64) NOT NULL DEFAULT '',
    last_error         TEXT        NOT NULL DEFAULT '',
    speed_cameras_cnt  INTEGER     NOT NULL DEFAULT 0,
    opp_sections_cnt   INTEGER     NOT NULL DEFAULT 0,
    opp_gates_cnt      INTEGER     NOT NULL DEFAULT 0,
    red_light_cnt      INTEGER     NOT NULL DEFAULT 0
);

INSERT INTO canard_sync_meta (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS canard_sync_meta;
DROP TABLE IF EXISTS canard_devices;
-- +goose StatementEnd
