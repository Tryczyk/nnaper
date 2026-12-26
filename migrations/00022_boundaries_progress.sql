-- +goose Up
-- Wiersz istnieje tylko w trakcie przypisywania krawędzi do granic; po restarcie import rusza od next_edge_id.
CREATE TABLE IF NOT EXISTS osm_boundaries_progress (
    singleton    BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    file_name    TEXT NOT NULL,
    file_size    BIGINT NOT NULL,
    next_edge_id BIGINT NOT NULL DEFAULT 0,
    way_e_refs   JSONB NOT NULL DEFAULT '{}'::jsonb
);

-- +goose Down
DROP TABLE IF EXISTS osm_boundaries_progress;
