-- +goose Up
-- Remove orphaned Fog of War and Map Drawings features completely from DB
DROP PROCEDURE IF EXISTS rebuild_fog_parcels();
DROP TABLE IF EXISTS fog_parcels CASCADE;
DROP TABLE IF EXISTS map_drawings CASCADE;

-- Remove hardcoded Polish/Pomorskie defaults so any world region works cleanly
ALTER TABLE osm_addresses ALTER COLUMN state SET DEFAULT '';
ALTER TABLE osm_addresses ALTER COLUMN country SET DEFAULT '';
ALTER TABLE osm_addresses ALTER COLUMN country_code SET DEFAULT '';

-- +goose Down
-- Recreating removed tables is intentionally a no-op; use earlier migrations if rolling back fully.
SELECT 1;
