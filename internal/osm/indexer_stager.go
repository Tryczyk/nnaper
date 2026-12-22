package osm

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const stagerBatchLimit = 25_000

// osmBatchStager streams parsed OSM records into PostgreSQL via ON COMMIT DROP
// temporary staging tables and batched COPY, bounding Go and DB memory during
// country-scale imports.
type osmBatchStager struct {
	ctx      context.Context
	tx       pgx.Tx
	infraBuf []infraRecord
	poiBuf   []poiRecord
	addrBuf  []addressRecord
	edgeBuf  []roadEdgeRecord
	infraCnt int64
	poiCnt   int64
	addrCnt  int64
	edgeCnt  int64
}

func newOSMBatchStager(ctx context.Context, tx pgx.Tx) (*osmBatchStager, error) {
	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE _stg_infra (
			osm_id BIGINT, osm_type TEXT, category TEXT, subtype TEXT,
			name TEXT, maxspeed TEXT, tags TEXT, wkt TEXT
		) ON COMMIT DROP;
		CREATE TEMP TABLE _stg_poi (
			osm_id BIGINT, osm_type TEXT, category TEXT, subclass TEXT,
			name TEXT, opening_hours TEXT, street TEXT, housenumber TEXT,
			city TEXT, postcode TEXT, phone TEXT, website TEXT,
			cuisine TEXT, operator TEXT, brand TEXT, tags TEXT,
			lon DOUBLE PRECISION, lat DOUBLE PRECISION
		) ON COMMIT DROP;
		CREATE TEMP TABLE _stg_addr (
			osm_id BIGINT, osm_type TEXT, place_type TEXT, name TEXT,
			street TEXT, housenumber TEXT, city TEXT, postcode TEXT,
			search_text TEXT, importance SMALLINT,
			lon DOUBLE PRECISION, lat DOUBLE PRECISION
		) ON COMMIT DROP;
		CREATE TEMP TABLE _stg_edges (
			osm_way_id BIGINT, source_node BIGINT, target_node BIGINT,
			oneway SMALLINT, highway TEXT, name TEXT, road_ref TEXT,
			length_m DOUBLE PRECISION, speed_kmh DOUBLE PRECISION, duration_s DOUBLE PRECISION,
			is_roundabout BOOLEAN, speed_bumps INT, crossings INT,
			traffic_signals INT, is_intersection BOOLEAN, access_restricted BOOLEAN, wkt TEXT
		) ON COMMIT DROP;
	`); err != nil {
		return nil, fmt.Errorf("tworzenie tabel tymczasowych OSM: %w", err)
	}

	return &osmBatchStager{
		ctx:      ctx,
		tx:       tx,
		infraBuf: make([]infraRecord, 0, 4096),
		poiBuf:   make([]poiRecord, 0, 4096),
		addrBuf:  make([]addressRecord, 0, 8192),
		edgeBuf:  make([]roadEdgeRecord, 0, 8192),
	}, nil
}

func (s *osmBatchStager) addInfra(r infraRecord) error {
	s.infraBuf = append(s.infraBuf, r)
	if len(s.infraBuf) >= stagerBatchLimit {
		return s.flushInfra()
	}
	return nil
}

func (s *osmBatchStager) addPOI(r poiRecord) error {
	s.poiBuf = append(s.poiBuf, r)
	if len(s.poiBuf) >= stagerBatchLimit {
		return s.flushPOI()
	}
	return nil
}

func (s *osmBatchStager) addAddr(r addressRecord) error {
	s.addrBuf = append(s.addrBuf, r)
	if len(s.addrBuf) >= stagerBatchLimit {
		return s.flushAddr()
	}
	return nil
}

func (s *osmBatchStager) addEdge(r roadEdgeRecord) error {
	s.edgeBuf = append(s.edgeBuf, r)
	if len(s.edgeBuf) >= stagerBatchLimit {
		return s.flushEdges()
	}
	return nil
}

func (s *osmBatchStager) flushAll() error {
	if err := s.flushInfra(); err != nil {
		return err
	}
	if err := s.flushPOI(); err != nil {
		return err
	}
	if err := s.flushAddr(); err != nil {
		return err
	}
	return s.flushEdges()
}

func (s *osmBatchStager) flushInfra() error {
	if len(s.infraBuf) == 0 {
		return nil
	}
	cols := []string{"osm_id", "osm_type", "category", "subtype", "name", "maxspeed", "tags", "wkt"}
	if _, err := s.tx.CopyFrom(s.ctx, pgx.Identifier{"_stg_infra"}, cols, pgx.CopyFromSlice(len(s.infraBuf), func(i int) ([]any, error) {
		r := s.infraBuf[i]
		return []any{r.osmID, r.osmType, r.category, r.subtype, r.name, r.maxspeed, r.tagsJSON, r.wkt}, nil
	})); err != nil {
		return fmt.Errorf("COPY _stg_infra: %w", err)
	}
	if _, err := s.tx.Exec(s.ctx, `
		INSERT INTO osm_infrastructure (osm_id, osm_type, category, subtype, name, maxspeed, tags, geom)
		SELECT osm_id, LEFT(osm_type, 16), LEFT(category, 64), LEFT(subtype, 64), name, LEFT(maxspeed, 32), tags::jsonb, ST_GeomFromText(wkt, 4326)
		FROM _stg_infra;
		TRUNCATE _stg_infra;
	`); err != nil {
		return fmt.Errorf("zapis osm_infrastructure: %w", err)
	}
	s.infraCnt += int64(len(s.infraBuf))
	s.infraBuf = s.infraBuf[:0]
	return nil
}

func (s *osmBatchStager) flushPOI() error {
	if len(s.poiBuf) == 0 {
		return nil
	}
	cols := []string{
		"osm_id", "osm_type", "category", "subclass", "name", "opening_hours",
		"street", "housenumber", "city", "postcode", "phone", "website",
		"cuisine", "operator", "brand", "tags", "lon", "lat",
	}
	if _, err := s.tx.CopyFrom(s.ctx, pgx.Identifier{"_stg_poi"}, cols, pgx.CopyFromSlice(len(s.poiBuf), func(i int) ([]any, error) {
		r := s.poiBuf[i]
		return []any{
			r.osmID, r.osmType, r.category, r.subclass, r.name, r.openingHours,
			r.street, r.housenumber, r.city, r.postcode, r.phone, r.website,
			r.cuisine, r.operator, r.brand, r.tagsJSON, r.lon, r.lat,
		}, nil
	})); err != nil {
		return fmt.Errorf("COPY _stg_poi: %w", err)
	}
	if _, err := s.tx.Exec(s.ctx, `
		INSERT INTO osm_pois (osm_id, osm_type, category, subclass, name, opening_hours, street, housenumber, city, postcode, phone, website, cuisine, operator, brand, tags, geom)
		SELECT osm_id, LEFT(osm_type, 16), LEFT(category, 64), LEFT(subclass, 64), name, opening_hours, street, housenumber, city, postcode, phone, website, cuisine, operator, brand, tags::jsonb, ST_SetSRID(ST_MakePoint(lon, lat), 4326)
		FROM _stg_poi;
		TRUNCATE _stg_poi;
	`); err != nil {
		return fmt.Errorf("zapis osm_pois: %w", err)
	}
	s.poiCnt += int64(len(s.poiBuf))
	s.poiBuf = s.poiBuf[:0]
	return nil
}

func (s *osmBatchStager) flushAddr() error {
	if len(s.addrBuf) == 0 {
		return nil
	}
	cols := []string{
		"osm_id", "osm_type", "place_type", "name", "street", "housenumber",
		"city", "postcode", "search_text", "importance", "lon", "lat",
	}
	if _, err := s.tx.CopyFrom(s.ctx, pgx.Identifier{"_stg_addr"}, cols, pgx.CopyFromSlice(len(s.addrBuf), func(i int) ([]any, error) {
		r := s.addrBuf[i]
		return []any{
			r.osmID, r.osmType, r.placeType, r.name, r.street, r.housenum,
			r.city, r.postcode, r.searchText, r.importance, r.lon, r.lat,
		}, nil
	})); err != nil {
		return fmt.Errorf("COPY _stg_addr: %w", err)
	}
	if _, err := s.tx.Exec(s.ctx, `
		INSERT INTO osm_addresses (osm_id, osm_type, place_type, name, street, housenumber, city, postcode, search_text, importance, geom)
		SELECT osm_id, LEFT(osm_type, 16), LEFT(place_type, 64), name, street, housenumber, city, postcode, search_text, importance, ST_SetSRID(ST_MakePoint(lon, lat), 4326)
		FROM _stg_addr;
		TRUNCATE _stg_addr;
	`); err != nil {
		return fmt.Errorf("zapis osm_addresses: %w", err)
	}
	s.addrCnt += int64(len(s.addrBuf))
	s.addrBuf = s.addrBuf[:0]
	return nil
}

func (s *osmBatchStager) flushEdges() error {
	if len(s.edgeBuf) == 0 {
		return nil
	}
	cols := []string{
		"osm_way_id", "source_node", "target_node", "oneway", "highway", "name",
		"road_ref", "length_m", "speed_kmh", "duration_s", "is_roundabout",
		"speed_bumps", "crossings", "traffic_signals", "is_intersection", "access_restricted", "wkt",
	}
	if _, err := s.tx.CopyFrom(s.ctx, pgx.Identifier{"_stg_edges"}, cols, pgx.CopyFromSlice(len(s.edgeBuf), func(i int) ([]any, error) {
		r := s.edgeBuf[i]
		return []any{
			r.osmWayID, r.sourceNode, r.targetNode, r.oneway, r.highway, r.name,
			r.roadRef, r.lengthM, r.speedKMH, r.durationS, r.isRoundabout,
			r.speedBumps, r.crossings, r.trafficSignals, r.isIntersection, r.accessRestricted, r.wkt,
		}, nil
	})); err != nil {
		return fmt.Errorf("COPY _stg_edges: %w", err)
	}
	if _, err := s.tx.Exec(s.ctx, `
		INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, oneway, highway, name, road_ref, length_m, speed_kmh, duration_s, is_roundabout, speed_bumps, crossings, traffic_signals, is_intersection, access_restricted, geom)
		SELECT osm_way_id, source_node, target_node, oneway, LEFT(highway, 32), name, NULLIF(road_ref, ''), length_m, speed_kmh, duration_s, is_roundabout, speed_bumps, crossings, traffic_signals, is_intersection, access_restricted, ST_GeomFromText(wkt, 4326)
		FROM _stg_edges;
		TRUNCATE _stg_edges;
	`); err != nil {
		return fmt.Errorf("zapis osm_road_edges: %w", err)
	}
	s.edgeCnt += int64(len(s.edgeBuf))
	s.edgeBuf = s.edgeBuf[:0]
	return nil
}

func postProcessIndexedInfraTx(ctx context.Context, tx pgx.Tx) error {
	// Deduplikacja przestrzenna sygnalizacji świetlnej (65m), progów (10m) oraz przejść (12m)
	if _, err := tx.Exec(ctx, `
		WITH clustered AS (
			SELECT
				id,
				category,
				geom,
				CASE
					WHEN category = 'traffic_signals' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 65, minpoints := 1) OVER (PARTITION BY category)
					WHEN category = 'speed_bump' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 10, minpoints := 1) OVER (PARTITION BY category)
					WHEN category = 'crossing' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 12, minpoints := 1) OVER (PARTITION BY category)
					ELSE id::int
				END AS cid
			FROM osm_infrastructure
			WHERE category IN ('traffic_signals', 'speed_bump', 'crossing')
		),
		dedup AS (
			SELECT
				MIN(id) AS keep_id,
				category,
				cid,
				ST_SetSRID(ST_Centroid(ST_Collect(geom)), 4326) AS center_geom
			FROM clustered
			GROUP BY category, cid
		),
		upd AS (
			UPDATE osm_infrastructure i
			SET geom = d.center_geom
			FROM dedup d
			WHERE i.id = d.keep_id
		)
		DELETE FROM osm_infrastructure i
		WHERE i.category IN ('traffic_signals', 'speed_bump', 'crossing')
		  AND NOT EXISTS (SELECT 1 FROM dedup d WHERE d.keep_id = i.id);
	`); err != nil {
		return fmt.Errorf("błąd deduplikacji osm_infrastructure: %w", err)
	}

	// Generowanie bramek początkowych i końcowych dla odcinkowych pomiarów prędkości (grupowane po relacji/odcinku)
	if _, err := tx.Exec(ctx, `
		DELETE FROM osm_infrastructure WHERE category = 'average_speed_point' AND subtype IN ('start', 'end');

		WITH merged_sections AS (
			SELECT
				MIN(osm_id) AS osm_id,
				COALESCE(NULLIF(MAX(name), ''), 'OPP') AS name,
				COALESCE(MAX(NULLIF(maxspeed, '')), '') AS maxspeed,
				ST_LineMerge(ST_Collect(geom)) AS merged_geom
			FROM osm_infrastructure
			WHERE category = 'average_speed'
			  AND GeometryType(geom) IN ('LINESTRING', 'MULTILINESTRING')
			GROUP BY COALESCE(NULLIF(tags->>'relation_id', ''), osm_id::text)
		),
		linestrings AS (
			SELECT
				osm_id,
				name,
				maxspeed,
				(ST_Dump(merged_geom)).geom AS line_geom
			FROM merged_sections
			WHERE merged_geom IS NOT NULL
		),
		sections AS (
			SELECT
				osm_id,
				name,
				maxspeed,
				ST_StartPoint(line_geom) AS pt_start,
				ST_EndPoint(line_geom) AS pt_end
			FROM linestrings
			WHERE GeometryType(line_geom) = 'LINESTRING'
		),
		gates AS (
			SELECT osm_id, name, maxspeed, pt_start AS geom, 'start' AS subtype FROM sections WHERE pt_start IS NOT NULL
			UNION ALL
			SELECT osm_id, name, maxspeed, pt_end AS geom, 'end' AS subtype FROM sections WHERE pt_end IS NOT NULL
		)
		INSERT INTO osm_infrastructure (osm_id, osm_type, category, subtype, name, maxspeed, tags, geom)
		SELECT
			9910000 + ROW_NUMBER() OVER (ORDER BY osm_id, subtype) AS osm_id,
			'node' AS osm_type,
			'average_speed_point' AS category,
			subtype,
			'Początek/koniec OPP (' || name || ')' AS name,
			maxspeed,
			jsonb_build_object('enforcement', 'average_speed_point', 'maxspeed', maxspeed, 'name', name),
			geom
		FROM gates;
	`); err != nil {
		return fmt.Errorf("błąd generowania bramek OPP: %w", err)
	}

	return nil
}
