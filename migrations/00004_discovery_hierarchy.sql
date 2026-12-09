-- +goose Up
-- SQL in this section is executed when the migration is applied.

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TABLE IF NOT EXISTS osm_road_edges (
    edge_id         BIGSERIAL PRIMARY KEY,
    osm_way_id      BIGINT NOT NULL,
    source_node     BIGINT NOT NULL,
    target_node     BIGINT NOT NULL,
    oneway          SMALLINT NOT NULL DEFAULT 0,
    highway         VARCHAR(32) NOT NULL,
    name            TEXT,
    length_m        DOUBLE PRECISION NOT NULL,
    speed_kmh       DOUBLE PRECISION NOT NULL,
    duration_s      DOUBLE PRECISION NOT NULL,
    is_roundabout   BOOLEAN NOT NULL DEFAULT FALSE,
    speed_bumps     INT NOT NULL DEFAULT 0,
    crossings       INT NOT NULL DEFAULT 0,
    traffic_signals INT NOT NULL DEFAULT 0,
    is_intersection BOOLEAN NOT NULL DEFAULT FALSE,
    geom            GEOMETRY(LineString, 4326) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_osm_road_edges_geom ON osm_road_edges USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_osm_road_edges_nodes ON osm_road_edges (source_node, target_node);

CREATE TABLE IF NOT EXISTS osm_admin_units (
    unit_id             BIGSERIAL PRIMARY KEY,
    unit_key            VARCHAR(128) NOT NULL UNIQUE,
    osm_id              BIGINT,
    osm_type            VARCHAR(16) NOT NULL DEFAULT 'relation',
    level               VARCHAR(24) NOT NULL,
    level_order         SMALLINT NOT NULL,
    admin_level         SMALLINT,
    name                TEXT NOT NULL,
    name_normalized     TEXT NOT NULL,
    parent_id           BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    world_id            BIGINT,
    continent_id        BIGINT,
    country_id          BIGINT,
    voivodeship_id      BIGINT,
    county_id           BIGINT,
    commune_id          BIGINT,
    locality_id         BIGINT,
    is_synthetic        BOOLEAN NOT NULL DEFAULT FALSE,
    has_full_osm_data   BOOLEAN NOT NULL DEFAULT TRUE,
    total_length_m      DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_edges_count   INT NOT NULL DEFAULT 0,
    total_streets_count INT NOT NULL DEFAULT 0,
    child_units_count   INT NOT NULL DEFAULT 0,
    centroid_lon        DOUBLE PRECISION,
    centroid_lat        DOUBLE PRECISION,
    bbox_min_lon        DOUBLE PRECISION,
    bbox_min_lat        DOUBLE PRECISION,
    bbox_max_lon        DOUBLE PRECISION,
    bbox_max_lat        DOUBLE PRECISION,
    geom                GEOMETRY(MultiPolygon, 4326),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_osm_admin_units_level_parent ON osm_admin_units (level, parent_id);
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_parent ON osm_admin_units (parent_id);
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_name_norm ON osm_admin_units (name_normalized text_pattern_ops);
CREATE INDEX IF NOT EXISTS idx_osm_admin_units_geom ON osm_admin_units USING GIST (geom);

CREATE TABLE IF NOT EXISTS osm_streets (
    street_id       BIGSERIAL PRIMARY KEY,
    street_key      TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    name_normalized TEXT NOT NULL,
    world_id        BIGINT,
    continent_id    BIGINT,
    country_id      BIGINT,
    voivodeship_id  BIGINT,
    county_id       BIGINT,
    commune_id      BIGINT,
    locality_id     BIGINT,
    district_id     BIGINT,
    parent_unit_id  BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE CASCADE,
    total_length_m  DOUBLE PRECISION NOT NULL DEFAULT 0,
    segments_count  INT NOT NULL DEFAULT 0,
    centroid_lon    DOUBLE PRECISION,
    centroid_lat    DOUBLE PRECISION,
    bbox_min_lon    DOUBLE PRECISION,
    bbox_min_lat    DOUBLE PRECISION,
    bbox_max_lon    DOUBLE PRECISION,
    bbox_max_lat    DOUBLE PRECISION
);

CREATE INDEX IF NOT EXISTS idx_osm_streets_name_norm ON osm_streets (name_normalized text_pattern_ops);
CREATE INDEX IF NOT EXISTS idx_osm_streets_locality ON osm_streets (locality_id);
CREATE INDEX IF NOT EXISTS idx_osm_streets_commune ON osm_streets (commune_id);
CREATE INDEX IF NOT EXISTS idx_osm_streets_county ON osm_streets (county_id);
CREATE INDEX IF NOT EXISTS idx_osm_streets_voivodeship ON osm_streets (voivodeship_id);

CREATE TABLE IF NOT EXISTS osm_road_edge_admin (
    edge_id        BIGINT PRIMARY KEY REFERENCES osm_road_edges(edge_id) ON DELETE CASCADE,
    world_id       BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    continent_id   BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    country_id     BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    voivodeship_id BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    county_id      BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    commune_id     BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    locality_id    BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    district_id    BIGINT REFERENCES osm_admin_units(unit_id) ON DELETE SET NULL,
    street_id      BIGINT REFERENCES osm_streets(street_id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_district ON osm_road_edge_admin (district_id) WHERE district_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_locality ON osm_road_edge_admin (locality_id) WHERE locality_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_commune ON osm_road_edge_admin (commune_id) WHERE commune_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_county ON osm_road_edge_admin (county_id) WHERE county_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_voivodeship ON osm_road_edge_admin (voivodeship_id) WHERE voivodeship_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_osm_edge_admin_street ON osm_road_edge_admin (street_id) WHERE street_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS profile_road_coverage (
    profile_id UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    edge_id    BIGINT NOT NULL REFERENCES osm_road_edges(edge_id) ON DELETE CASCADE,
    covered_m  DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (profile_id, edge_id)
);

CREATE INDEX IF NOT EXISTS idx_profile_road_coverage_edge ON profile_road_coverage (edge_id, profile_id);

CREATE TABLE IF NOT EXISTS profile_discovery_sync (
    profile_id        UUID PRIMARY KEY REFERENCES profiles(profile_id) ON DELETE CASCADE,
    synced_epochs_cnt BIGINT NOT NULL DEFAULT 0,
    is_dirty          BOOLEAN NOT NULL DEFAULT TRUE,
    last_synced_at    TIMESTAMPTZ
);

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

DROP TABLE IF EXISTS profile_discovery_sync CASCADE;
DROP TABLE IF EXISTS profile_road_coverage CASCADE;
DROP TABLE IF EXISTS osm_road_edge_admin CASCADE;
DROP TABLE IF EXISTS osm_streets CASCADE;
DROP TABLE IF EXISTS osm_admin_units CASCADE;
