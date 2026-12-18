-- +goose Up
CREATE TABLE IF NOT EXISTS user_saved_places (
    place_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name       VARCHAR(120) NOT NULL,
    label      VARCHAR(64) NOT NULL DEFAULT '',
    icon       VARCHAR(32) NOT NULL DEFAULT 'pin',
    address    VARCHAR(255) NOT NULL DEFAULT '',
    lat        DOUBLE PRECISION NOT NULL,
    lon        DOUBLE PRECISION NOT NULL,
    geom       GEOMETRY(Point, 4326) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_user_saved_places_user_created
    ON user_saved_places (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_saved_places_geom
    ON user_saved_places USING GIST (geom);

CREATE TABLE IF NOT EXISTS user_saved_routes (
    route_id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name              VARCHAR(120) NOT NULL,
    waypoints_json    JSONB NOT NULL,
    preferences_json  JSONB NOT NULL DEFAULT '{}'::jsonb,
    avoid_points_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    distance_m        DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_s        DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_user_saved_routes_user_created
    ON user_saved_routes (user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS user_saved_routes CASCADE;
DROP TABLE IF EXISTS user_saved_places CASCADE;
