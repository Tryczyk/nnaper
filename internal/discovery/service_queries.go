package discovery

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *Service) queryUnitsAdmin(
	ctx context.Context,
	userID, profileID string,
	reqLevel LevelInfo,
	parent *parentScopeMeta,
	qNorm string,
	visitedOnly bool,
	sortMode string,
	limit, offset int,
) (*UnitsResponse, error) {
	targetCol, ok := LevelColumn(reqLevel.Level)
	if !ok {
		return nil, fmt.Errorf("invalid admin level %q", reqLevel.Level)
	}

	args := []any{scopeArg(userID, profileID), reqLevel.Level}
	nextArg := 3
	parentCond := ""
	if parent != nil {
		pCol, ok := LevelColumn(parent.Level)
		if !ok {
			return nil, fmt.Errorf("invalid parent level %q", parent.Level)
		}
		parentCond = fmt.Sprintf(" AND u.%s = $%d", pCol, nextArg)
		args = append(args, parent.UnitID)
		nextArg++
	}

	baseCTE := fmt.Sprintf(`
		WITH user_edge_cov AS (%s),
		edge_admin AS MATERIALIZED (
			SELECT a.edge_id, a.street_id, a.world_id, a.continent_id, a.country_id,
			       a.voivodeship_id, a.county_id, a.commune_id, a.locality_id, a.district_id,
			       uec.covered_m
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
		),
		unit_cov AS (
			SELECT ea.%s AS unit_id,
				SUM(ea.covered_m) AS cov_m,
				COUNT(DISTINCT ea.street_id) FILTER (WHERE ea.street_id IS NOT NULL)::bigint AS visited_streets_count
			FROM edge_admin ea
			WHERE ea.%s IS NOT NULL
			GROUP BY ea.%s
		),
		visited_units_set AS (
			SELECT DISTINCT v.unit_id
			FROM edge_admin ea
			CROSS JOIN LATERAL (
				VALUES (ea.world_id),(ea.continent_id),(ea.country_id),(ea.voivodeship_id),
				       (ea.county_id),(ea.commune_id),(ea.locality_id),(ea.district_id)
			) AS v(unit_id)
			WHERE v.unit_id IS NOT NULL
		),
		visited_children AS (
			SELECT c.parent_id, COUNT(*)::bigint AS cnt
			FROM osm_admin_units c
			JOIN visited_units_set vu ON vu.unit_id = c.unit_id
			WHERE c.parent_id IS NOT NULL
			GROUP BY c.parent_id
		),
		scoped AS (
			SELECT
				u.unit_id,
				u.level,
				u.name,
				u.name_normalized,
				u.parent_id,
				pu.name AS parent_name,
				u.world_id, u.continent_id, u.country_id, u.voivodeship_id,
				u.county_id, u.commune_id, u.locality_id,
				u.total_length_m,
				LEAST(u.total_length_m, COALESCE(uc.cov_m, 0)) AS covered_length_m,
				CASE WHEN u.total_length_m > 0
					THEN LEAST(100.0, GREATEST(0.0, (LEAST(u.total_length_m, COALESCE(uc.cov_m, 0)) / u.total_length_m) * 100.0))
					ELSE 0.0
				END AS coverage_percent,
				u.total_streets_count::bigint AS total_streets_count,
				COALESCE(uc.visited_streets_count, 0)::bigint AS visited_streets_count,
				u.child_units_count::bigint AS child_units_count,
				COALESCE(vc.cnt, 0)::bigint AS visited_child_units_count,
				u.is_synthetic,
				u.has_full_osm_data,
				COALESCE(u.wikidata, '') AS wikidata,
				u.centroid_lon, u.centroid_lat,
				u.bbox_min_lon, u.bbox_min_lat, u.bbox_max_lon, u.bbox_max_lat
			FROM osm_admin_units u
			LEFT JOIN osm_admin_units pu ON pu.unit_id = u.parent_id
			LEFT JOIN unit_cov uc ON uc.unit_id = u.unit_id
			LEFT JOIN visited_children vc ON vc.parent_id = u.unit_id
			WHERE u.level = $2%s
		)
	`, userEdgeCovCTE(profileID), targetCol, targetCol, targetCol, parentCond)

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var summary UnitsSummary
	if err := tx.QueryRow(ctx, baseCTE+`
		SELECT
			COUNT(*)::bigint,
			COUNT(*) FILTER (WHERE covered_length_m > 0)::bigint,
			COALESCE(SUM(total_length_m), 0),
			COALESCE(SUM(covered_length_m), 0)
		FROM scoped;
	`, args...).Scan(&summary.TotalUnits, &summary.VisitedUnits, &summary.TotalLengthM, &summary.CoveredLengthM); err != nil {
		return nil, err
	}
	summary.TotalLengthM = RoundMetric(summary.TotalLengthM)
	summary.CoveredLengthM = ClampCoveredLength(summary.CoveredLengthM, summary.TotalLengthM)
	summary.CoveragePercent = ClampCoveragePercent(summary.CoveredLengthM, summary.TotalLengthM)

	filterConds := []string{"1=1"}
	if qNorm != "" {
		filterConds = append(filterConds, fmt.Sprintf("name_normalized LIKE $%d ESCAPE '\\'", nextArg))
		args = append(args, "%"+escapeLikePattern(qNorm)+"%")
		nextArg++
	}
	if visitedOnly {
		filterConds = append(filterConds, "covered_length_m > 0")
	}
	whereFiltered := strings.Join(filterConds, " AND ")

	limitArg := nextArg
	offsetArg := nextArg + 1
	pageArgs := append(append([]any{}, args...), limit, offset)
	pageSQL := baseCTE + fmt.Sprintf(`
		SELECT
			COUNT(*) OVER()::bigint AS total_filtered,
			unit_id, level, name, parent_id, parent_name,
			world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id,
			total_length_m, covered_length_m, total_streets_count, visited_streets_count,
			child_units_count, visited_child_units_count, is_synthetic, has_full_osm_data, wikidata,
			centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat
		FROM scoped
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d;
	`, whereFiltered, orderByUnitsSQL(sortMode, "unit_id"), limitArg, offsetArg)

	rows, err := tx.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return nil, err
	}

	var totalFiltered int64
	items := make([]DiscoveryItem, 0)
	chains := make([]ancestorChain, 0)
	neededIDs := make(map[int64]struct{})
	for rows.Next() {
		var it DiscoveryItem
		var uID int64
		var ac ancestorChain
		var cLon, cLat, minLon, minLat, maxLon, maxLat *float64
		if err := rows.Scan(
			&totalFiltered,
			&uID, &it.Level, &it.Name, &it.ParentID, &it.ParentName,
			&ac.WorldID, &ac.ContinentID, &ac.CountryID, &ac.VoivodeshipID, &ac.CountyID, &ac.CommuneID, &ac.LocalityID,
			&it.TotalLengthM, &it.CoveredLengthM, &it.TotalStreetsCount, &it.VisitedStreetsCount,
			&it.ChildUnitsCount, &it.VisitedChildUnitsCount, &it.IsSynthetic, &it.HasFullOSMData, &it.Wikidata,
			&cLon, &cLat, &minLon, &minLat, &maxLon, &maxLat,
		); err != nil {
			rows.Close()
			return nil, err
		}
		it.ID = uID
		it.UnitID = &uID
		it.LevelLabel = reqLevel.Label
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
		if err := tx.QueryRow(ctx, baseCTE+fmt.Sprintf(`SELECT COUNT(*)::bigint FROM scoped WHERE %s;`, whereFiltered), args...).Scan(&totalFiltered); err != nil {
			return nil, err
		}
	}

	if err := s.populateBreadcrumbsText(ctx, tx, items, chains, neededIDs); err != nil {
		return nil, err
	}
	_ = tx.Commit(ctx)

	return &UnitsResponse{
		Summary: summary,
		Items:   items,
		Total:   totalFiltered,
	}, nil
}
