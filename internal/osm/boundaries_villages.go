package osm

import (
	"context"
	"fmt"
	"log"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
)

type communeMeta struct {
	UnitID        int64
	WorldID       *int64
	ContinentID   *int64
	CountryID     *int64
	VoivodeshipID *int64
	CountyID      *int64
}

type missingVillage struct {
	OSMID          int64
	Name           string
	NameNormalized string
	Wikidata       string
	EWKB           []byte
}

// synthesizeMissingLocalities creates locality polygons for villages/towns/cities
// inside communes that lack full administrative locality boundaries (e.g. rural communes like gmina Kosakowo).
// Uses address-seeded Voronoi tessellation clipped to the uncovered portion of each commune.
// Communes do not depend on each other, so several are processed at once.
func synthesizeMissingLocalities(ctx context.Context, pool *pgxpool.Pool, placeWikidata map[int64]string) error {
	var addrCount int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_addresses WHERE place_type IN ('city','town','village')`).Scan(&addrCount); err != nil || addrCount == 0 {
		return err
	}

	cRows, err := pool.Query(ctx, `
		SELECT unit_id, world_id, continent_id, country_id, voivodeship_id, county_id
		FROM osm_admin_units
		WHERE level_order = 6 AND geom IS NOT NULL
		ORDER BY unit_id;`)
	if err != nil {
		return fmt.Errorf("odczyt gmin dla syntezy miejscowości: %w", err)
	}
	var communes []communeMeta
	for cRows.Next() {
		var cm communeMeta
		if err := cRows.Scan(&cm.UnitID, &cm.WorldID, &cm.ContinentID, &cm.CountryID, &cm.VoivodeshipID, &cm.CountyID); err != nil {
			cRows.Close()
			return err
		}
		communes = append(communes, cm)
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return err
	}

	var inserted, done atomic.Int64
	if err := runParallel(ctx, importWorkers(pool), len(communes), func(ctx context.Context, i int) error {
		added, err := synthesizeCommuneLocalities(ctx, pool, communes[i], placeWikidata)
		if err != nil {
			return err
		}
		total := inserted.Add(added)
		if n := done.Add(1); n%250 == 0 && len(communes) > 250 {
			log.Printf("[OSM BOUNDARIES] Synteza miejscowości w gminach: %d / %d (dodano %d)...", n, len(communes), total)
		}
		return nil
	}); err != nil {
		return err
	}
	if n := inserted.Load(); n > 0 {
		log.Printf("[OSM BOUNDARIES] Uzupełniono %d brakujących miejscowości (wsi/miast) z punktów OSM.", n)
	}
	return nil
}

func synthesizeCommuneLocalities(ctx context.Context, pool *pgxpool.Pool, cm communeMeta, placeWikidata map[int64]string) (int64, error) {
	existing := make(map[string]struct{})
	eRows, err := pool.Query(ctx, `SELECT name_normalized FROM osm_admin_units WHERE parent_id = $1 AND level_order = 7`, cm.UnitID)
	if err != nil {
		return 0, err
	}
	for eRows.Next() {
		var norm string
		if err := eRows.Scan(&norm); err == nil && norm != "" {
			existing[norm] = struct{}{}
		}
	}
	eRows.Close()
	if err := eRows.Err(); err != nil {
		return 0, fmt.Errorf("odczyt istniejących miejscowości w gminie %d: %w", cm.UnitID, err)
	}

	// Wyznaczamy niepokryty obszar gminy (ST_Difference) jeden raz zamiast 2-3x
	var remEWKB []byte
	if err := pool.QueryRow(ctx, `
		SELECT ST_AsEWKB(COALESCE(
			ST_Multi(ST_CollectionExtract(ST_MakeValid(
				ST_Difference(c.geom, (
					SELECT ST_Union(l.geom) FROM osm_admin_units l
					WHERE l.parent_id = c.unit_id AND l.level_order = 7 AND l.geom IS NOT NULL
				))
			), 3)),
			c.geom
		))
		FROM osm_admin_units c
		WHERE c.unit_id = $1
	`, cm.UnitID).Scan(&remEWKB); err != nil {
		return 0, fmt.Errorf("wyznaczanie obszaru niepokrytego gminy %d: %w", cm.UnitID, err)
	}
	if len(remEWKB) == 0 {
		return 0, nil
	}

	vRows, err := pool.Query(ctx, `
		WITH comm AS (
			SELECT ST_GeomFromEWKB($1) AS rem_geom
		)
		SELECT DISTINCT ON (lower(TRIM(a.name))) a.osm_id, TRIM(a.name), ST_AsEWKB(a.geom)
		FROM osm_addresses a, comm c
		WHERE c.rem_geom IS NOT NULL AND NOT ST_IsEmpty(c.rem_geom) AND ST_Area(c.rem_geom) > 1e-6
		  AND a.place_type IN ('city', 'town', 'village')
		  AND NULLIF(TRIM(a.name), '') IS NOT NULL
		  AND c.rem_geom && a.geom AND ST_Covers(c.rem_geom, a.geom)
		ORDER BY lower(TRIM(a.name)), a.importance DESC, a.osm_id;`, remEWKB)
	if err != nil {
		return 0, fmt.Errorf("odczyt wsi w gminie %d: %w", cm.UnitID, err)
	}

	var villages []missingVillage
	seenNorm := make(map[string]struct{})
	for vRows.Next() {
		var osmID int64
		var name string
		var ewkb []byte
		if err := vRows.Scan(&osmID, &name, &ewkb); err != nil {
			vRows.Close()
			return 0, err
		}
		norm := FoldPolish(name)
		if norm == "" {
			continue
		}
		if _, dup := existing[norm]; dup {
			continue
		}
		if _, dup := seenNorm[norm]; dup {
			continue
		}
		seenNorm[norm] = struct{}{}
		wd := ""
		if placeWikidata != nil {
			wd = placeWikidata[osmID]
		}
		villages = append(villages, missingVillage{
			OSMID:          osmID,
			Name:           name,
			NameNormalized: norm,
			Wikidata:       wd,
			EWKB:           ewkb,
		})
	}
	vRows.Close()
	if err := vRows.Err(); err != nil {
		return 0, err
	}
	if len(villages) == 0 {
		return 0, nil
	}

	if len(villages) == 1 {
		v := villages[0]
		tag, err := pool.Exec(ctx, `
			WITH rem AS (
				SELECT ST_GeomFromEWKB($12) AS g
			)
			INSERT INTO osm_admin_units (
				unit_key, osm_id, osm_type, level, level_order, admin_level, name, name_normalized,
				parent_id, world_id, continent_id, country_id, voivodeship_id, county_id, commune_id,
				is_synthetic, has_full_osm_data, wikidata,
				bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat, centroid_lon, centroid_lat, geom
			)
			SELECT $2, $3, 'node', 'locality', 7, 8, $4, $5,
				$1, $6, $7, $8, $9, $10, $1,
				FALSE, TRUE, NULLIF($11, ''),
				ST_XMin(g), ST_YMin(g), ST_XMax(g), ST_YMax(g),
				ST_X(ST_PointOnSurface(g)), ST_Y(ST_PointOnSurface(g)), g
			FROM rem
			WHERE g IS NOT NULL AND NOT ST_IsEmpty(g) AND ST_Area(g) > 0
			ON CONFLICT (unit_key) DO NOTHING;`,
			cm.UnitID, fmt.Sprintf("place:%d:%d", cm.UnitID, v.OSMID), v.OSMID, v.Name, v.NameNormalized,
			cm.WorldID, cm.ContinentID, cm.CountryID, cm.VoivodeshipID, cm.CountyID, v.Wikidata, remEWKB)
		if err != nil {
			return 0, fmt.Errorf("synteza pojedynczej wsi w gminie %d: %w", cm.UnitID, err)
		}
		return tag.RowsAffected(), nil
	}

	osmIDs := make([]int64, len(villages))
	names := make([]string, len(villages))
	norms := make([]string, len(villages))
	wikis := make([]string, len(villages))
	keys := make([]string, len(villages))
	points := make([][]byte, len(villages))
	for i, v := range villages {
		osmIDs[i] = v.OSMID
		names[i] = v.Name
		norms[i] = v.NameNormalized
		wikis[i] = v.Wikidata
		points[i] = v.EWKB
		keys[i] = fmt.Sprintf("place:%d:%d", cm.UnitID, v.OSMID)
	}

	tag, err := pool.Exec(ctx, `
		WITH rem AS (
			SELECT ST_GeomFromEWKB($12) AS g
		),
		vlist AS (
			SELECT u.osm_id, u.name, u.name_norm, u.wikidata, u.unit_key, ST_GeomFromEWKB(u.ewkb) AS geom
			FROM unnest($2::bigint[], $3::text[], $4::text[], $5::text[], $6::text[], $13::bytea[])
				AS u(osm_id, name, name_norm, wikidata, unit_key, ewkb)
		),
		raw_seeds AS (
			SELECT v.osm_id, v.name, v.name_norm, v.wikidata, v.unit_key, v.geom, 0 AS prio, v.osm_id AS sort_id
			FROM vlist v
			UNION ALL
			(
				SELECT DISTINCT ON (v.osm_id, ST_SnapToGrid(h.geom, 0.0015))
					v.osm_id, v.name, v.name_norm, v.wikidata, v.unit_key, h.geom, 1 AS prio, h.osm_id AS sort_id
				FROM osm_addresses h
				JOIN vlist v ON lower(TRIM(h.city)) = lower(v.name)
				CROSS JOIN rem
				WHERE h.place_type = 'house' AND rem.g && h.geom AND ST_Covers(rem.g, h.geom)
				ORDER BY v.osm_id, ST_SnapToGrid(h.geom, 0.0015), h.osm_id
			)
		),
		seeds AS (
			SELECT DISTINCT ON (ST_X(geom), ST_Y(geom))
				osm_id, name, name_norm, wikidata, unit_key, geom
			FROM raw_seeds
			ORDER BY ST_X(geom), ST_Y(geom), prio ASC, sort_id ASC
		),
		vor AS (
			SELECT (ST_Dump(ST_VoronoiPolygons(ST_Collect(geom), 0.0, (SELECT g FROM rem)))).geom AS vgeom
			FROM seeds
			HAVING count(*) >= 2
		),
		polys AS (
			SELECT s.osm_id, s.name, s.name_norm, s.wikidata, s.unit_key,
				ST_Multi(ST_CollectionExtract(ST_MakeValid(ST_Intersection(ST_Union(v.vgeom), rem.g)), 3)) AS g
			FROM vor v
			JOIN LATERAL (
				SELECT osm_id, name, name_norm, wikidata, unit_key
				FROM seeds s
				WHERE v.vgeom && s.geom AND ST_Covers(v.vgeom, s.geom)
				ORDER BY s.osm_id ASC
				LIMIT 1
			) s ON TRUE
			CROSS JOIN rem
			GROUP BY s.osm_id, s.name, s.name_norm, s.wikidata, s.unit_key, rem.g
		)
		INSERT INTO osm_admin_units (
			unit_key, osm_id, osm_type, level, level_order, admin_level, name, name_normalized,
			parent_id, world_id, continent_id, country_id, voivodeship_id, county_id, commune_id,
			is_synthetic, has_full_osm_data, wikidata,
			bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat, centroid_lon, centroid_lat, geom
		)
		SELECT p.unit_key, p.osm_id, 'node', 'locality', 7, 8, p.name, p.name_norm,
			$1, $7, $8, $9, $10, $11, $1,
			FALSE, TRUE, NULLIF(p.wikidata, ''),
			ST_XMin(p.g), ST_YMin(p.g), ST_XMax(p.g), ST_YMax(p.g),
			ST_X(ST_PointOnSurface(p.g)), ST_Y(ST_PointOnSurface(p.g)), p.g
		FROM polys p
		WHERE p.g IS NOT NULL AND NOT ST_IsEmpty(p.g) AND ST_Area(p.g) > 0
		ON CONFLICT (unit_key) DO NOTHING;`,
		cm.UnitID, osmIDs, names, norms, wikis, keys,
		cm.WorldID, cm.ContinentID, cm.CountryID, cm.VoivodeshipID, cm.CountyID, remEWKB, points)
	if err != nil {
		return 0, fmt.Errorf("synteza miejscowości (Voronoi) w gminie %d: %w", cm.UnitID, err)
	}
	return tag.RowsAffected(), nil
}
