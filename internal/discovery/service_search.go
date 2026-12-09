package discovery

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *Service) querySearch(
	ctx context.Context,
	userID, profileID, qRaw, qNorm, levelKey string,
	visitedOnly bool,
	limit, offset int,
) (*SearchResponse, error) {
	esc := escapeLikePattern(qNorm)
	args := []any{scopeArg(userID, profileID), "%" + esc + "%"}
	nextArg := 3

	var parts []string
	if levelKey == "all" || levelKey != LevelStreet {
		levelCond := ""
		if levelKey != "all" {
			levelCond = fmt.Sprintf(" AND u.level = $%d", nextArg)
			args = append(args, levelKey)
			nextArg++
		}
		parts = append(parts, fmt.Sprintf(`
			SELECT
				u.unit_id AS id,
				u.unit_id AS unit_id,
				NULL::bigint AS street_id,
				u.level,
				u.level_order,
				u.name,
				u.name_normalized,
				u.parent_id,
				pu.name AS parent_name,
				u.world_id, u.continent_id, u.country_id, u.voivodeship_id,
				u.county_id, u.commune_id, u.locality_id, NULL::bigint AS district_id,
				u.total_length_m,
				LEAST(u.total_length_m, COALESCE(uc.cov_m, 0)) AS covered_length_m,
				CASE WHEN u.total_length_m > 0
					THEN LEAST(100.0, GREATEST(0.0, (LEAST(u.total_length_m, COALESCE(uc.cov_m, 0)) / u.total_length_m) * 100.0))
					ELSE 0.0
				END AS coverage_percent,
				u.total_streets_count::bigint AS total_streets_count,
				COALESCE(uc.visited_streets_count, 0)::bigint AS visited_streets_count,
				u.child_units_count::bigint AS child_units_count,
				COALESCE((
					SELECT COUNT(*)::bigint
					FROM osm_admin_units c
					JOIN unit_cov vc ON vc.unit_id = c.unit_id
					WHERE c.parent_id = u.unit_id
				), 0) AS visited_child_units_count,
				u.is_synthetic,
				u.has_full_osm_data,
				COALESCE(u.wikidata, '') AS wikidata,
				''::text AS road_ref,
				u.centroid_lon, u.centroid_lat,
				u.bbox_min_lon, u.bbox_min_lat, u.bbox_max_lon, u.bbox_max_lat
			FROM osm_admin_units u
			LEFT JOIN osm_admin_units pu ON pu.unit_id = u.parent_id
			LEFT JOIN unit_cov uc ON uc.unit_id = u.unit_id
			WHERE u.name_normalized LIKE $2 ESCAPE '\'%s
		`, levelCond))
	}

	if levelKey == "all" || levelKey == LevelStreet {
		parts = append(parts, `
			SELECT
				s.street_id AS id,
				NULL::bigint AS unit_id,
				s.street_id AS street_id,
				'street'::varchar(24) AS level,
				9::smallint AS level_order,
				s.name,
				s.name_normalized,
				s.parent_unit_id AS parent_id,
				pu.name AS parent_name,
				s.world_id, s.continent_id, s.country_id, s.voivodeship_id,
				s.county_id, s.commune_id, s.locality_id, s.district_id,
				s.total_length_m,
				LEAST(s.total_length_m, COALESCE(sc.cov_m, 0)) AS covered_length_m,
				CASE WHEN s.total_length_m > 0
					THEN LEAST(100.0, GREATEST(0.0, (LEAST(s.total_length_m, COALESCE(sc.cov_m, 0)) / s.total_length_m) * 100.0))
					ELSE 0.0
				END AS coverage_percent,
				1::bigint AS total_streets_count,
				CASE WHEN LEAST(s.total_length_m, COALESCE(sc.cov_m, 0)) > 0 THEN 1::bigint ELSE 0::bigint END AS visited_streets_count,
				0::bigint AS child_units_count,
				0::bigint AS visited_child_units_count,
				FALSE AS is_synthetic,
				TRUE AS has_full_osm_data,
				''::text AS wikidata,
				COALESCE(s.road_ref, '') AS road_ref,
				s.centroid_lon, s.centroid_lat,
				s.bbox_min_lon, s.bbox_min_lat, s.bbox_max_lon, s.bbox_max_lat
			FROM osm_streets s
			LEFT JOIN osm_admin_units pu ON pu.unit_id = s.parent_unit_id
			LEFT JOIN street_cov sc ON sc.street_id = s.street_id
			WHERE s.name_normalized LIKE $2 ESCAPE '\'
		`)
	}

	cteParts := []string{fmt.Sprintf("user_edge_cov AS (%s)", userEdgeCovCTE(profileID))}
	if levelKey == "all" || levelKey != LevelStreet {
		cteParts = append(cteParts, `unit_cov AS (
			SELECT v.unit_id,
				SUM(uec.covered_m) AS cov_m,
				COUNT(DISTINCT a.street_id) FILTER (WHERE a.street_id IS NOT NULL)::bigint AS visited_streets_count
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
			CROSS JOIN LATERAL (
				VALUES (a.world_id),(a.continent_id),(a.country_id),(a.voivodeship_id),
				       (a.county_id),(a.commune_id),(a.locality_id),(a.district_id)
			) AS v(unit_id)
			WHERE v.unit_id IS NOT NULL
			GROUP BY v.unit_id
		)`)
	}
	if levelKey == "all" || levelKey == LevelStreet {
		cteParts = append(cteParts, `street_cov AS (
			SELECT a.street_id, SUM(uec.covered_m) AS cov_m
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
			WHERE a.street_id IS NOT NULL
			GROUP BY a.street_id
		)`)
	}
	cteParts = append(cteParts, fmt.Sprintf("candidates AS (%s)", strings.Join(parts, " UNION ALL ")))
	baseCTE := "WITH " + strings.Join(cteParts, ",\n") + "\n"

	visitedCond := "1=1"
	if visitedOnly {
		visitedCond = "covered_length_m > 0"
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	exactArg := nextArg
	prefixArg := nextArg + 1
	limitArg := nextArg + 2
	offsetArg := nextArg + 3
	pageArgs := append(append([]any{}, args...), qNorm, esc+"%", limit, offset)
	pageSQL := baseCTE + fmt.Sprintf(`
		SELECT
			COUNT(*) OVER()::bigint AS total_count,
			id, unit_id, street_id, level, name, parent_id, parent_name,
			world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id, district_id,
			total_length_m, covered_length_m, total_streets_count, visited_streets_count,
			child_units_count, visited_child_units_count, is_synthetic, has_full_osm_data, wikidata, road_ref,
			centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat
		FROM candidates
		WHERE %s
		ORDER BY
			CASE
				WHEN name_normalized = $%d THEN 0
				WHEN name_normalized LIKE $%d ESCAPE '\' THEN 1
				ELSE 2
			END ASC,
			level_order ASC,
			coverage_percent DESC,
			covered_length_m DESC,
			total_length_m DESC,
			name_normalized ASC,
			id ASC
		LIMIT $%d OFFSET $%d;
	`, visitedCond, exactArg, prefixArg, limitArg, offsetArg)

	rows, err := tx.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return nil, err
	}

	var total int64
	items := make([]DiscoveryItem, 0)
	chains := make([]ancestorChain, 0)
	neededIDs := make(map[int64]struct{})
	for rows.Next() {
		var it DiscoveryItem
		var ac ancestorChain
		var cLon, cLat, minLon, minLat, maxLon, maxLat *float64
		if err := rows.Scan(
			&total,
			&it.ID, &it.UnitID, &it.StreetID, &it.Level, &it.Name, &it.ParentID, &it.ParentName,
			&ac.WorldID, &ac.ContinentID, &ac.CountryID, &ac.VoivodeshipID, &ac.CountyID, &ac.CommuneID, &ac.LocalityID, &ac.DistrictID,
			&it.TotalLengthM, &it.CoveredLengthM, &it.TotalStreetsCount, &it.VisitedStreetsCount,
			&it.ChildUnitsCount, &it.VisitedChildUnitsCount, &it.IsSynthetic, &it.HasFullOSMData, &it.Wikidata, &it.RoadRef,
			&cLon, &cLat, &minLon, &minLat, &maxLon, &maxLat,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if li, ok := ParseLevel(it.Level); ok {
			it.LevelLabel = li.Label
		}
		finalizeItemMetrics(&it, cLon, cLat, minLon, minLat, maxLon, maxLat)
		items = append(items, it)
		chains = append(chains, ac)
		for _, id := range collectAncestorIDs(ac, nil) {
			neededIDs[id] = struct{}{}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(items) == 0 && offset > 0 {
		if err := tx.QueryRow(ctx, baseCTE+fmt.Sprintf(`SELECT COUNT(*)::bigint FROM candidates WHERE %s;`, visitedCond), args...).Scan(&total); err != nil {
			return nil, err
		}
	}

	if err := s.populateBreadcrumbsText(ctx, tx, items, chains, neededIDs); err != nil {
		return nil, err
	}
	_ = tx.Commit(ctx)

	return &SearchResponse{
		Q:      qRaw,
		Level:  levelKey,
		Total:  total,
		Limit:  limit,
		Offset: offset,
		Items:  items,
	}, nil
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Service) populateBreadcrumbsText(ctx context.Context, q queryer, items []DiscoveryItem, chains []ancestorChain, neededIDs map[int64]struct{}) error {
	if len(items) == 0 || len(neededIDs) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(neededIDs))
	for id := range neededIDs {
		ids = append(ids, id)
	}
	rows, err := q.Query(ctx, `SELECT unit_id, name FROM osm_admin_units WHERE unit_id = ANY($1::bigint[]);`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()

	names := make(map[int64]string, len(ids))
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		names[id] = name
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range items {
		items[i].BreadcrumbsText = buildBreadcrumbsText(items[i].Level, chains[i], names)
	}
	return nil
}

func buildBreadcrumbsText(level string, ac ancestorChain, names map[int64]string) string {
	var seq []*int64
	if level == LevelContinent || level == LevelCountry {
		seq = []*int64{ac.WorldID, ac.ContinentID}
	} else {
		if ac.CountryID != nil {
			seq = []*int64{ac.CountryID, ac.VoivodeshipID, ac.CountyID, ac.CommuneID, ac.LocalityID, ac.DistrictID}
		} else {
			seq = []*int64{ac.WorldID, ac.ContinentID, ac.VoivodeshipID, ac.CountyID, ac.CommuneID, ac.LocalityID, ac.DistrictID}
		}
	}

	var parts []string
	for _, ptr := range seq {
		if ptr == nil {
			continue
		}
		name := strings.TrimSpace(names[*ptr])
		if name == "" {
			continue
		}
		if len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], name) {
			continue
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, " › ")
}

func collectAncestorIDs(ac ancestorChain, selfID *int64) []int64 {
	var out []int64
	for _, ptr := range []*int64{ac.WorldID, ac.ContinentID, ac.CountryID, ac.VoivodeshipID, ac.CountyID, ac.CommuneID, ac.LocalityID, ac.DistrictID, selfID} {
		if ptr != nil {
			out = append(out, *ptr)
		}
	}
	return out
}

func finalizeItemMetrics(it *DiscoveryItem, cLon, cLat, minLon, minLat, maxLon, maxLat *float64) {
	rawTotal := it.TotalLengthM
	rawCovered := it.CoveredLengthM
	it.TotalLengthM = RoundMetric(rawTotal)
	it.CoveredLengthM = ClampCoveredLength(rawCovered, rawTotal)
	it.CoveragePercent = ClampCoveragePercent(it.CoveredLengthM, it.TotalLengthM)
	it.IsVisited = it.CoveredLengthM > 0
	if cLon != nil && cLat != nil {
		it.Centroid = &Centroid{Lon: *cLon, Lat: *cLat}
	}
	if minLon != nil && minLat != nil && maxLon != nil && maxLat != nil {
		it.BBox = []float64{*minLon, *minLat, *maxLon, *maxLat}
	}
}

func orderByUnitsSQL(sortMode, idCol string) string {
	switch sortMode {
	case "coverage_asc":
		return fmt.Sprintf("coverage_percent ASC, total_length_m DESC, name_normalized ASC, %s ASC", idCol)
	case "covered_desc":
		return fmt.Sprintf("covered_length_m DESC, coverage_percent DESC, name_normalized ASC, %s ASC", idCol)
	case "length_desc":
		return fmt.Sprintf("total_length_m DESC, name_normalized ASC, %s ASC", idCol)
	case "name_asc":
		return fmt.Sprintf("name_normalized ASC, name ASC, %s ASC", idCol)
	default:
		return fmt.Sprintf("coverage_percent DESC, covered_length_m DESC, total_length_m DESC, name_normalized ASC, %s ASC", idCol)
	}
}

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
