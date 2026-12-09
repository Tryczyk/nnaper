-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
-- +goose StatementEnd

-- Ensure core OSM tables exist (previously only in init_db.sql / db.go)
CREATE TABLE IF NOT EXISTS osm_import_meta (
    file_name   VARCHAR(255) PRIMARY KEY,
    file_size   BIGINT NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS osm_update_schedule (
    id                     SERIAL PRIMARY KEY,
    file_name              VARCHAR(255) NOT NULL UNIQUE,
    last_successful_update TIMESTAMPTZ,
    last_attempt_at        TIMESTAMPTZ,
    last_status            VARCHAR(32) NOT NULL DEFAULT 'IDLE',
    last_error             TEXT,
    consecutive_failures   INT NOT NULL DEFAULT 0,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS osm_infrastructure (
    id          BIGSERIAL PRIMARY KEY,
    osm_id      BIGINT NOT NULL,
    osm_type    VARCHAR(16) NOT NULL,
    category    VARCHAR(64) NOT NULL,
    subtype     VARCHAR(64),
    name        TEXT,
    maxspeed    VARCHAR(32),
    tags        JSONB NOT NULL DEFAULT '{}'::jsonb,
    geom        GEOMETRY(Geometry, 4326) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_osm_infra_geom ON osm_infrastructure USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_osm_infra_category ON osm_infrastructure (category);

CREATE TABLE IF NOT EXISTS osm_pois (
    id            BIGSERIAL PRIMARY KEY,
    osm_id        BIGINT NOT NULL,
    osm_type      VARCHAR(16) NOT NULL,
    category      VARCHAR(64) NOT NULL,
    subclass      VARCHAR(64),
    name          TEXT,
    opening_hours TEXT,
    street        TEXT,
    housenumber   TEXT,
    city          TEXT,
    postcode      TEXT,
    phone         TEXT,
    website       TEXT,
    cuisine       TEXT,
    operator      TEXT,
    brand         TEXT,
    tags          JSONB NOT NULL DEFAULT '{}'::jsonb,
    geom          GEOMETRY(Point, 4326) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_osm_pois_geom ON osm_pois USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_osm_pois_category ON osm_pois (category);
CREATE INDEX IF NOT EXISTS idx_osm_pois_osm_id ON osm_pois (osm_id);

CREATE TABLE IF NOT EXISTS osm_addresses (
    id           BIGSERIAL PRIMARY KEY,
    osm_id       BIGINT NOT NULL,
    osm_type     VARCHAR(16) NOT NULL,
    place_type   VARCHAR(64) NOT NULL,
    name         TEXT,
    street       TEXT,
    housenumber  TEXT,
    city         TEXT,
    postcode     TEXT,
    state        TEXT NOT NULL DEFAULT '',
    country      TEXT NOT NULL DEFAULT '',
    country_code VARCHAR(4) NOT NULL DEFAULT '',
    search_text  TEXT NOT NULL,
    importance   SMALLINT NOT NULL DEFAULT 1,
    geom         GEOMETRY(Point, 4326) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_geom ON osm_addresses USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_importance ON osm_addresses (importance DESC);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_place_type ON osm_addresses (place_type);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_search_trgm ON osm_addresses USING GIN (search_text gin_trgm_ops);

-- Columns added in later discovery commits
ALTER TABLE osm_road_edges ADD COLUMN IF NOT EXISTS road_ref TEXT;
ALTER TABLE osm_admin_units ADD COLUMN IF NOT EXISTS wikidata TEXT;
ALTER TABLE osm_streets ADD COLUMN IF NOT EXISTS road_ref TEXT;

-- Explicit RBAC role column & case-insensitive unique constraints on users
ALTER TABLE users ALTER COLUMN email DROP NOT NULL;
UPDATE users SET email = NULL WHERE email = '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS role VARCHAR(16) NOT NULL DEFAULT 'user';
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_users_role'
    ) THEN
        ALTER TABLE users ADD CONSTRAINT chk_users_role CHECK (role IN ('user', 'admin'));
    END IF;
END $$;
-- +goose StatementEnd
CREATE UNIQUE INDEX IF NOT EXISTS uq_users_username_lower ON users (LOWER(username));
CREATE UNIQUE INDEX IF NOT EXISTS uq_users_email_lower ON users (LOWER(email)) WHERE email IS NOT NULL AND email <> '';

-- Hash session tokens (SHA-256) and bind per-session CSRF token
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS token_hash VARCHAR(64);
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS csrf_token VARCHAR(64);
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
UPDATE user_sessions SET expires_at = CURRENT_TIMESTAMP + INTERVAL '30 days' WHERE expires_at IS NULL;
ALTER TABLE user_sessions ALTER COLUMN expires_at SET DEFAULT (CURRENT_TIMESTAMP + INTERVAL '30 days');
ALTER TABLE user_sessions ALTER COLUMN expires_at SET NOT NULL;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'user_sessions' AND column_name = 'token'
    ) THEN
        -- Force re-login once so no plaintext tokens remain in DB
        DELETE FROM user_sessions WHERE token_hash IS NULL;
        ALTER TABLE user_sessions DROP CONSTRAINT IF EXISTS user_sessions_pkey;
        ALTER TABLE user_sessions DROP COLUMN token;
        ALTER TABLE user_sessions ALTER COLUMN token_hash SET NOT NULL;
        ALTER TABLE user_sessions ALTER COLUMN csrf_token SET NOT NULL;
        ALTER TABLE user_sessions ADD PRIMARY KEY (token_hash);
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions (user_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at ON user_sessions (expires_at);

-- Normalize profiles nullable user_id & partial unique index
ALTER TABLE profiles ALTER COLUMN user_id DROP NOT NULL;
CREATE INDEX IF NOT EXISTS idx_profiles_user_id ON profiles (user_id);
CREATE UNIQUE INDEX IF NOT EXISTS uq_profiles_user_name_active ON profiles (user_id, name) WHERE user_id IS NOT NULL;

-- Normalize parser_jobs columns and UUID job_id
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS profile_name VARCHAR(64);
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS filename TEXT NOT NULL DEFAULT '';
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS percent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS error TEXT;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS epochs BIGINT NOT NULL DEFAULT 0;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS satellites BIGINT NOT NULL DEFAULT 0;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS eta_str VARCHAR(32);
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS eta_seconds BIGINT NOT NULL DEFAULT 0;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS speed_mb_s NUMERIC(8, 2) NOT NULL DEFAULT 0;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS message TEXT;
ALTER TABLE parser_jobs ADD COLUMN IF NOT EXISTS abort_requested BOOLEAN NOT NULL DEFAULT FALSE;
-- +goose StatementBegin
DO $$
DECLARE
    col_type TEXT;
BEGIN
    SELECT data_type INTO col_type
    FROM information_schema.columns
    WHERE table_schema = current_schema() AND table_name = 'parser_jobs' AND column_name = 'job_id';

    IF col_type IS NOT NULL AND col_type <> 'uuid' THEN
        DELETE FROM parser_jobs WHERE job_id::text !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
        ALTER TABLE parser_jobs ALTER COLUMN job_id TYPE UUID USING job_id::uuid;
        ALTER TABLE parser_jobs ALTER COLUMN job_id SET DEFAULT gen_random_uuid();
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX IF NOT EXISTS idx_parser_jobs_updated ON parser_jobs (updated_at DESC);

-- Discovery sync version counter (eliminates dirty-flag TOCTOU) & missing indexes
ALTER TABLE profile_discovery_sync ADD COLUMN IF NOT EXISTS sync_version BIGINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_osm_admin_units_name_trgm ON osm_admin_units USING GIN (name_normalized gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_voivodeship ON osm_admin_units (voivodeship_id) WHERE voivodeship_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_county ON osm_admin_units (county_id) WHERE county_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_commune ON osm_admin_units (commune_id) WHERE commune_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_locality ON osm_admin_units (locality_id) WHERE locality_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_osm_streets_name_trgm ON osm_streets USING GIN (name_normalized gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_osm_streets_parent_unit ON osm_streets (parent_unit_id);
CREATE INDEX IF NOT EXISTS idx_osm_streets_district ON osm_streets (district_id) WHERE district_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_world ON osm_road_edge_admin (world_id) WHERE world_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_continent ON osm_road_edge_admin (continent_id) WHERE continent_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_country ON osm_road_edge_admin (country_id) WHERE country_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_osm_edge_admin_country;
DROP INDEX IF EXISTS idx_osm_edge_admin_continent;
DROP INDEX IF EXISTS idx_osm_edge_admin_world;
DROP INDEX IF EXISTS idx_osm_streets_district;
DROP INDEX IF EXISTS idx_osm_streets_parent_unit;
DROP INDEX IF EXISTS idx_osm_streets_name_trgm;
DROP INDEX IF EXISTS idx_osm_admin_units_locality;
DROP INDEX IF EXISTS idx_osm_admin_units_commune;
DROP INDEX IF EXISTS idx_osm_admin_units_county;
DROP INDEX IF EXISTS idx_osm_admin_units_voivodeship;
DROP INDEX IF EXISTS idx_osm_admin_units_name_trgm;
DROP INDEX IF EXISTS idx_osm_addresses_search_trgm;
DROP INDEX IF EXISTS idx_osm_addresses_place_type;
DROP INDEX IF EXISTS idx_osm_pois_osm_id;
DROP INDEX IF EXISTS uq_profiles_user_name_active;
DROP INDEX IF EXISTS uq_users_email_lower;
DROP INDEX IF EXISTS uq_users_username_lower;
