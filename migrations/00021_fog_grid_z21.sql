-- +goose Up
-- Invalidate cached ZCell=20 (25m) discovery grid chunks so the server rebuilds
-- consistent ZCell=21 (~11m) chunks without touching any user GPS tracks (epochs).
TRUNCATE TABLE
    osm_discovery_grid_chunks,
    user_discovery_grid_chunks,
    profile_discovery_grid_chunks;

DELETE FROM osm_discovery_grid_meta;

UPDATE profile_discovery_grid_sync
SET needs_full_rebuild = TRUE, osm_signature = '';

UPDATE user_discovery_grid_sync
SET needs_full_rebuild = TRUE, osm_signature = '';

-- +goose Down
-- Cache invalidation is non-destructive and reversible only by recomputing chunks.
SELECT 1;
