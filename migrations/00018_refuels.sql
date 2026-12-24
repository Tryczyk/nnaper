-- +goose Up
CREATE TABLE IF NOT EXISTS profile_refuels (
    refuel_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id  UUID NOT NULL REFERENCES profiles(profile_id) ON DELETE CASCADE,
    refueled_at TIMESTAMPTZ NOT NULL,
    fuel_type   VARCHAR(16) NOT NULL,
    liters      DOUBLE PRECISION NOT NULL CHECK (liters > 0),
    cost_pln    DOUBLE PRECISION NOT NULL CHECK (cost_pln >= 0),
    odometer_km DOUBLE PRECISION CHECK (odometer_km >= 0),
    full_tank   BOOLEAN NOT NULL DEFAULT TRUE,
    note        VARCHAR(200) NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_profile_refuels_time UNIQUE (profile_id, refueled_at)
);

-- +goose Down
DROP TABLE IF EXISTS profile_refuels;
