CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS btree_gist;

-- ============================================================================
-- 1. UŻYTKOWNICY I PROFILE
-- ============================================================================

CREATE TABLE IF NOT EXISTS users (
    user_id       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username      VARCHAR(64) NOT NULL UNIQUE,
    email         VARCHAR(255) NOT NULL UNIQUE,
    password_hash VARCHAR(255) NOT NULL,
    avatar_url    TEXT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS profiles (
    profile_id       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID REFERENCES users(user_id) ON DELETE CASCADE,
    name             VARCHAR(64) NOT NULL,
    avatar_url       TEXT,
    epochs_count     BIGINT NOT NULL DEFAULT 0,
    days_count       BIGINT NOT NULL DEFAULT 0,
    max_speed_kmh    DOUBLE PRECISION NOT NULL DEFAULT 0,
    avg_speed_kmh    DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_km         DOUBLE PRECISION NOT NULL DEFAULT 0,
    unique_km        DOUBLE PRECISION NOT NULL DEFAULT 0,
    min_lat          DOUBLE PRECISION,
    max_lat          DOUBLE PRECISION,
    min_lon          DOUBLE PRECISION,
    max_lon          DOUBLE PRECISION,
    north_lat        DOUBLE PRECISION,
    north_lon        DOUBLE PRECISION,
    south_lat        DOUBLE PRECISION,
    south_lon        DOUBLE PRECISION,
    east_lat         DOUBLE PRECISION,
    east_lon         DOUBLE PRECISION,
    west_lat         DOUBLE PRECISION,
    west_lon         DOUBLE PRECISION,
    stats_updated_at TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_user_profile_name UNIQUE (user_id, name)
);

CREATE INDEX IF NOT EXISTS idx_profiles_user_id ON profiles (user_id);
ALTER TABLE profiles ALTER COLUMN user_id DROP NOT NULL;

-- ============================================================================
-- 2. EPOKI TELEMETRYCZNE
-- ============================================================================

CREATE TABLE IF NOT EXISTS epochs (
    epoch_id      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id    UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    timestamp     TIMESTAMPTZ,
    geom          GEOMETRY(Point, 4326) NOT NULL,
    geom_snapped  GEOMETRY(Point, 4326),
    geom_line     GEOMETRY(LineString, 4326),
    speed_kmh     NUMERIC(7, 2) NOT NULL DEFAULT 0,
    altitude_m    NUMERIC(7, 2),
    hdop          NUMERIC(5, 2),
    num_satellites SMALLINT,
    fix_quality   SMALLINT,
    satellites    JSONB DEFAULT '[]'::jsonb,
    g_x           NUMERIC(6, 3),
    g_y           NUMERIC(6, 3),
    g_z           NUMERIC(6, 3),
    CONSTRAINT uq_profile_timestamp UNIQUE (profile_id, timestamp)
);

ALTER TABLE epochs ADD COLUMN IF NOT EXISTS satellites JSONB DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS idx_epochs_geom ON epochs USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_epochs_geom_profile ON epochs USING GIST (geom, profile_id);
CREATE INDEX IF NOT EXISTS idx_epochs_geom_snapped ON epochs USING GIST (geom_snapped);
CREATE INDEX IF NOT EXISTS idx_epochs_geom_active ON epochs USING GIST (COALESCE(geom_snapped, geom));
CREATE INDEX IF NOT EXISTS idx_epochs_geom_line ON epochs USING GIST (geom_line);
CREATE INDEX IF NOT EXISTS idx_epochs_timestamp ON epochs (timestamp ASC);
CREATE INDEX IF NOT EXISTS idx_epochs_profile_ts ON epochs (profile_id, timestamp DESC NULLS LAST);

DROP TABLE IF EXISTS satellite CASCADE;

-- ============================================================================
-- 3. USTAWIENIA UŻYTKOWNIKA, PRESETY WARSTW I RYSUNKI NA MAPIE
-- ============================================================================

ALTER TABLE users ADD COLUMN IF NOT EXISTS ui_settings JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS user_sessions (
    token      VARCHAR(128) PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMPTZ NOT NULL DEFAULT (CURRENT_TIMESTAMP + INTERVAL '30 days')
);
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NOT NULL DEFAULT (CURRENT_TIMESTAMP + INTERVAL '30 days');
CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions (user_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at ON user_sessions (expires_at);

CREATE TABLE IF NOT EXISTS parser_jobs (
    job_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    profile_id     UUID REFERENCES profiles(profile_id) ON DELETE SET NULL,
    profile_name   VARCHAR(64),
    filename       TEXT NOT NULL,
    file_size      BIGINT NOT NULL DEFAULT 0,
    stage          VARCHAR(64) NOT NULL DEFAULT 'queued',
    status         VARCHAR(32) NOT NULL DEFAULT 'queued',
    percent        INTEGER NOT NULL DEFAULT 0,
    epochs         BIGINT NOT NULL DEFAULT 0,
    satellites     BIGINT NOT NULL DEFAULT 0,
    eta_str        VARCHAR(32),
    eta_seconds    BIGINT NOT NULL DEFAULT 0,
    speed_mb_s     NUMERIC(8, 2) NOT NULL DEFAULT 0,
    message        TEXT,
    error          TEXT,
    abort_requested BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_parser_jobs_user_id ON parser_jobs (user_id);
CREATE INDEX IF NOT EXISTS idx_parser_jobs_status ON parser_jobs (status);

CREATE TABLE IF NOT EXISTS layer_presets (
    preset_id  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name       VARCHAR(128) NOT NULL,
    config     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_user_preset_name UNIQUE (user_id, name)
);
CREATE INDEX IF NOT EXISTS idx_layer_presets_user_id ON layer_presets (user_id);

CREATE TABLE IF NOT EXISTS map_drawings (
    drawing_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    profile_id   UUID REFERENCES profiles(profile_id) ON DELETE SET NULL,
    name         VARCHAR(128) NOT NULL DEFAULT 'Rysunek',
    drawing_type VARCHAR(32) NOT NULL DEFAULT 'polygon',
    color        VARCHAR(32) NOT NULL DEFAULT '#38bdf8',
    show_metrics BOOLEAN NOT NULL DEFAULT TRUE,
    area_m2      DOUBLE PRECISION NOT NULL DEFAULT 0,
    perimeter_m  DOUBLE PRECISION NOT NULL DEFAULT 0,
    length_m     DOUBLE PRECISION NOT NULL DEFAULT 0,
    coordinates  JSONB NOT NULL DEFAULT '[]'::jsonb,
    geom         GEOMETRY(Geometry, 4326),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_map_drawings_user_id ON map_drawings (user_id);
CREATE INDEX IF NOT EXISTS idx_map_drawings_geom ON map_drawings USING GIST (geom);

-- ============================================================================
-- 4. DANE Z PLIKU .OSM.PBF (INFRASTRUKTURA, POI, ADRESY, GRAF DRÓG, MGŁA WOJNY)
-- ============================================================================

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
    consecutive_failures   INT DEFAULT 0,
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
    state        TEXT NOT NULL DEFAULT 'Pomorskie',
    country      TEXT NOT NULL DEFAULT 'Polska',
    country_code VARCHAR(4) NOT NULL DEFAULT 'PL',
    search_text  TEXT NOT NULL,
    importance   SMALLINT NOT NULL DEFAULT 1,
    geom         GEOMETRY(Point, 4326) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_geom ON osm_addresses USING GIST (geom);
CREATE INDEX IF NOT EXISTS idx_osm_addresses_importance ON osm_addresses (importance DESC);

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

CREATE TABLE IF NOT EXISTS fog_parcels (
    parcel_id   INT PRIMARY KEY,
    road_geom   GEOMETRY(LineString, 4326) NOT NULL,
    parcel_geom GEOMETRY(Polygon, 4326) NOT NULL,
    area_m2     DOUBLE PRECISION NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_fog_parcels_road_geom ON fog_parcels USING GIST (road_geom);
CREATE INDEX IF NOT EXISTS idx_fog_parcels_parcel_geom ON fog_parcels USING GIST (parcel_geom);

-- Procedura generowania działek mgły wojny z kwartałów otoczonych ulicami
-- Każdy kwartał (działka) otoczony ulicami dzielony jest na trójkąty przypisane do poszczególnych ulic.
-- W przypadku działek wklęsłych lub w kształcie litery U stosowany jest wierzchołek normalny wewnętrzny
-- przycięty do granic kwartału, zapobiegając wychodzeniu trójkątów poza obręb działki.
CREATE OR REPLACE PROCEDURE rebuild_fog_parcels()
LANGUAGE plpgsql
AS $$
DECLARE
  cell_rec RECORD;
  buf_box geometry;
  cell_box geometry;
BEGIN
  CREATE TEMP TABLE temp_new_fog_parcels (
    road_geom   geometry(LineString, 4326),
    parcel_geom geometry(Polygon, 4326),
    area_m2     double precision
  ) ON COMMIT DROP;

  FOR cell_rec IN (
    SELECT DISTINCT 
      floor(ST_X(ST_Centroid(geom))::numeric / 0.05) as gx,
      floor(ST_Y(ST_Centroid(geom))::numeric / 0.05) as gy
    FROM osm_road_edges
  ) LOOP
    cell_box := ST_MakeEnvelope(cell_rec.gx * 0.05, cell_rec.gy * 0.05, (cell_rec.gx + 1) * 0.05, (cell_rec.gy + 1) * 0.05, 4326);
    buf_box := ST_Expand(cell_box, 0.003);

    INSERT INTO temp_new_fog_parcels (road_geom, parcel_geom, area_m2)
    WITH lines AS (
      SELECT geom FROM osm_road_edges 
      WHERE geom && buf_box
        AND highway IN ('motorway', 'motorway_link', 'trunk', 'trunk_link', 'primary', 'primary_link', 'secondary', 'secondary_link', 'tertiary', 'tertiary_link', 'unclassified', 'residential', 'living_street')
    ),
    noded AS (
      SELECT ST_Node(ST_Collect(geom)) AS g FROM lines
    ),
    raw_blocks AS (
      SELECT ST_ForcePolygonCCW(ST_SimplifyPreserveTopology((ST_Dump(ST_Polygonize(g))).geom, 0.00006)) AS poly
      FROM noded
    ),
    valid_blocks AS (
      SELECT poly, ST_PointOnSurface(poly) AS center
      FROM raw_blocks
      WHERE ST_Area(poly::geography) BETWEEN 100 AND 1500000
        AND ST_Contains(cell_box, ST_PointOnSurface(poly))
    ),
    boundary_segs AS (
      SELECT b.poly, b.center,
             ST_PointN(ST_ExteriorRing(b.poly), s.n) AS p1,
             ST_PointN(ST_ExteriorRing(b.poly), s.n+1) AS p2
      FROM valid_blocks b,
      LATERAL generate_series(1, ST_NPoints(ST_ExteriorRing(b.poly))-1) AS s(n)
      WHERE ST_Distance(ST_PointN(ST_ExteriorRing(b.poly), s.n), ST_PointN(ST_ExteriorRing(b.poly), s.n+1)) > 0.00005
    ),
    triangles AS (
      SELECT ST_MakeLine(bs.p1, bs.p2) AS road_geom,
             CASE 
               WHEN ST_CoveredBy(ST_MakePolygon(ST_MakeLine(ARRAY[bs.p1, bs.p2, bs.center, bs.p1])), bs.poly)
                 THEN ST_MakePolygon(ST_MakeLine(ARRAY[bs.p1, bs.p2, bs.center, bs.p1]))
               ELSE 
                 COALESCE(
                   (SELECT (ST_Dump(ST_CollectionExtract(ST_Intersection(
                     ST_MakePolygon(ST_MakeLine(ARRAY[
                       bs.p1, bs.p2,
                       ST_SetSRID(ST_MakePoint(
                         (ST_X(bs.p1)+ST_X(bs.p2))/2.0 - (ST_Y(bs.p2)-ST_Y(bs.p1))*0.4,
                         (ST_Y(bs.p1)+ST_Y(bs.p2))/2.0 + (ST_X(bs.p2)-ST_X(bs.p1))*0.4
                       ), 4326),
                       bs.p1
                     ])), bs.poly), 3))).geom LIMIT 1),
                   ST_MakePolygon(ST_MakeLine(ARRAY[bs.p1, bs.p2, bs.center, bs.p1]))
                 )
             END AS parcel_geom
      FROM boundary_segs bs
    )
    SELECT road_geom, parcel_geom, ST_Area(parcel_geom::geography)
    FROM triangles
    WHERE ST_GeometryType(parcel_geom) = 'ST_Polygon' AND ST_Area(parcel_geom::geography) > 5;

  END LOOP;

  TRUNCATE TABLE fog_parcels RESTART IDENTITY;

  INSERT INTO fog_parcels (parcel_id, road_geom, parcel_geom, area_m2)
  SELECT ROW_NUMBER() OVER () AS parcel_id, road_geom, parcel_geom, area_m2
  FROM temp_new_fog_parcels;

END;
$$;

-- ============================================================================
-- 5. STATYSTYKI ODKRYCIA (HIERARCHIA ADMINISTRACYJNA I POKRYCIE DRÓG)
-- ============================================================================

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
