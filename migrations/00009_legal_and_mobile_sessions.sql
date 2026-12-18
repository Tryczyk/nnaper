-- +goose Up
ALTER TABLE users ADD COLUMN IF NOT EXISTS terms_accepted_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS terms_version VARCHAR(32);

ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS session_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS device_name VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS platform VARCHAR(32) NOT NULL DEFAULT 'web';
ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP;
CREATE UNIQUE INDEX IF NOT EXISTS uq_user_sessions_session_id ON user_sessions (session_id);

CREATE TABLE IF NOT EXISTS mobile_ingest_batches (
    user_id      UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    batch_id     VARCHAR(128) NOT NULL,
    profile_id   UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    points_count INT NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, batch_id)
);

-- +goose Down
DROP TABLE IF EXISTS mobile_ingest_batches CASCADE;
DROP INDEX IF EXISTS uq_user_sessions_session_id;
ALTER TABLE user_sessions DROP COLUMN IF EXISTS last_seen_at;
ALTER TABLE user_sessions DROP COLUMN IF EXISTS platform;
ALTER TABLE user_sessions DROP COLUMN IF EXISTS device_name;
ALTER TABLE user_sessions DROP COLUMN IF EXISTS session_id;
ALTER TABLE users DROP COLUMN IF EXISTS terms_version;
ALTER TABLE users DROP COLUMN IF EXISTS terms_accepted_at;
