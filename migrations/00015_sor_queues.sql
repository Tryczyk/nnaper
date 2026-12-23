-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS sor_queues (
    sor_key             VARCHAR(160) PRIMARY KEY,
    book_number         VARCHAR(64)  NOT NULL,
    name                TEXT         NOT NULL,
    department_name     TEXT         NOT NULL DEFAULT '',
    city                TEXT         NOT NULL DEFAULT '',
    street              TEXT         NOT NULL DEFAULT '',
    house_number        VARCHAR(64)  NOT NULL DEFAULT '',
    postal_code         VARCHAR(32)  NOT NULL DEFAULT '',
    voivodeship         TEXT         NOT NULL DEFAULT '',
    county              TEXT         NOT NULL DEFAULT '',
    phone               TEXT         NOT NULL DEFAULT '',
    website             TEXT         NOT NULL DEFAULT '',
    notes               TEXT         NOT NULL DEFAULT '',
    total_patients      INTEGER      NOT NULL DEFAULT 0,
    waiting_for_doctor  INTEGER      NOT NULL DEFAULT 0,
    max_wait_min        INTEGER      NOT NULL DEFAULT -1,
    wait_label          VARCHAR(128) NOT NULL DEFAULT 'Brak danych TOPSOR',
    wait_severity       VARCHAR(32)  NOT NULL DEFAULT 'unknown',
    wait_color          VARCHAR(16)  NOT NULL DEFAULT '#64748b',
    triage_stages       JSONB        NOT NULL DEFAULT '[]'::jsonb,
    data_available      BOOLEAN      NOT NULL DEFAULT FALSE,
    source_timestamp    TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP,
    geom                GEOMETRY(Point, 4326) NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sor_queues_geom
    ON sor_queues USING GIST (geom);

CREATE INDEX IF NOT EXISTS idx_sor_queues_book
    ON sor_queues (book_number);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS sor_queues;
-- +goose StatementEnd
