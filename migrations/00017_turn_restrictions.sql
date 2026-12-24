-- +goose Up
CREATE TABLE IF NOT EXISTS osm_turn_restrictions (
    from_way  BIGINT  NOT NULL,
    via_node  BIGINT  NOT NULL,
    to_way    BIGINT  NOT NULL,
    only_turn BOOLEAN NOT NULL,
    PRIMARY KEY (from_way, via_node, to_way, only_turn)
);

ALTER TABLE osm_import_meta ADD COLUMN IF NOT EXISTS turns_backfilled BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE osm_import_meta DROP COLUMN IF EXISTS turns_backfilled;
DROP TABLE IF EXISTS osm_turn_restrictions;
