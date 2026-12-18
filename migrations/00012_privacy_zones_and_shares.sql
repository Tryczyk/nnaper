-- +goose Up
CREATE TABLE IF NOT EXISTS user_privacy_zones (
    zone_id    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    label      VARCHAR(80) NOT NULL,
    lat        DOUBLE PRECISION NOT NULL,
    lon        DOUBLE PRECISION NOT NULL,
    radius_m   INT NOT NULL CHECK (radius_m BETWEEN 100 AND 5000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_user_privacy_zones_user
    ON user_privacy_zones (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS shared_links (
    share_id    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash  VARCHAR(64) NOT NULL UNIQUE,
    user_id     UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    profile_id  UUID REFERENCES profiles(profile_id) ON DELETE CASCADE,
    scope       VARCHAR(32) NOT NULL,
    label       VARCHAR(120) NOT NULL DEFAULT '',
    params_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at  TIMESTAMPTZ,
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_shared_links_user
    ON shared_links (user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS shared_links CASCADE;
DROP TABLE IF EXISTS user_privacy_zones CASCADE;
