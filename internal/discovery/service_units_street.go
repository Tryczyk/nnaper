package discovery

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *Service) queryUnitsStreet(
	ctx context.Context,
	userID, profileID string,
	parent *parentScopeMeta,
	qNorm string,
	visitedOnly bool,
	sortMode string,
	limit, offset int,
) (*UnitsResponse, error) {
	args := []any{scopeArg(userID, profileID)}
	nextArg := 2

	var baseCTE string
	if parent != nil && parent.Order >= 5 {
		pCol, ok := LevelColumn(parent.Level)
		if !ok {
			return nil, fmt.Errorf("invalid parent level %q", parent.Level)
		}
		args = append(args, parent.UnitID, parent.Name)
		nextArg += 2
		baseCTE = fmt.Sprintf(`
			WITH user_edge_cov AS (%s),
			scoped AS (
				SELECT
					s.street_id,
					s.name,
					s.name_normalized,
					COALESCE(s.road_ref, '') AS road_ref,
					$2::bigint AS parent_id,
					$3::text AS parent_name,
					MIN(a.world_id) AS world_id,
					MIN(a.continent_id) AS continent_id,
					MIN(a.country_id) AS country_id,
					MIN(a.voivodeship_id) AS voivodeship_id,
					CASE WHEN COUNT(DISTINCT a.county_id) = 1 AND BOOL_AND(a.county_id IS NOT NULL) THEN MIN(a.county_id) END AS county_id,
					CASE WHEN COUNT(DISTINCT a.commune_id) = 1 AND BOOL_AND(a.commune_id IS NOT NULL) THEN MIN(a.commune_id) END AS commune_id,
					CASE WHEN COUNT(DISTINCT a.locality_id) = 1 AND BOOL_AND(a.locality_id IS NOT NULL) THEN MIN(a.locality_id) END AS locality_id,
					CASE WHEN COUNT(DISTINCT a.district_id) = 1 AND BOOL_AND(a.district_id IS NOT NULL) THEN MIN(a.district_id) END AS district_id,
					COALESCE(SUM(r.length_m), 0) AS total_length_m,
					LEAST(COALESCE(SUM(r.length_m), 0), COALESCE(SUM(uec.covered_m), 0)) AS covered_length_m,
					CASE WHEN COALESCE(SUM(r.length_m), 0) > 0
						THEN LEAST(100.0, GREATEST(0.0, (LEAST(COALESCE(SUM(r.length_m), 0), COALESCE(SUM(uec.covered_m), 0)) / SUM(r.length_m)) * 100.0))
						ELSE 0.0
					END AS coverage_percent,
					ST_X(ST_Centroid(ST_Collect(r.geom))) AS centroid_lon,
					ST_Y(ST_Centroid(ST_Collect(r.geom))) AS centroid_lat,
					MIN(ST_XMin(r.geom)) AS bbox_min_lon,
					MIN(ST_YMin(r.geom)) AS bbox_min_lat,
					MAX(ST_XMax(r.geom)) AS bbox_max_lon,
					MAX(ST_YMax(r.geom)) AS bbox_max_lat
				FROM osm_road_edge_admin a
				JOIN osm_road_edges r ON r.edge_id = a.edge_id
				JOIN osm_streets s ON s.street_id = a.street_id
				LEFT JOIN user_edge_cov uec ON uec.edge_id = a.edge_id
				WHERE a.%s = $2 AND a.street_id IS NOT NULL
				GROUP BY s.street_id, s.name, s.name_normalized, s.road_ref
			)
		`, userEdgeCovCTE(profileID), pCol)
	} else {
		edgeParentCond := ""
		streetParentCond := ""
		if parent != nil {
			pCol, ok := LevelColumn(parent.Level)
			if !ok {
				return nil, fmt.Errorf("invalid parent level %q", parent.Level)
			}
			edgeParentCond = fmt.Sprintf(" AND a.%s = $%d", pCol, nextArg)
			// Uwzględniamy również ulice/trasy przekraczające granice jednostek nadrzędnych
			streetParentCond = fmt.Sprintf(" AND (s.%s = $%d OR EXISTS (SELECT 1 FROM osm_road_edge_admin ea WHERE ea.street_id = s.street_id AND ea.%s = $%d))", pCol, nextArg, pCol, nextArg)
			args = append(args, parent.UnitID)
			nextArg++
		}
		baseCTE = fmt.Sprintf(`
			WITH user_edge_cov AS (%s),
			street_cov AS (
				SELECT a.street_id, SUM(uec.covered_m) AS cov_m
				FROM user_edge_cov uec
				JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
				WHERE a.street_id IS NOT NULL%s
				GROUP BY a.street_id
			),
			scoped AS (
				SELECT
					s.street_id,
					s.name,
					s.name_normalized,
					COALESCE(s.road_ref, '') AS road_ref,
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
					s.centroid_lon, s.centroid_lat,
					s.bbox_min_lon, s.bbox_min_lat, s.bbox_max_lon, s.bbox_max_lat
				FROM osm_streets s
				LEFT JOIN osm_admin_units pu ON pu.unit_id = s.parent_unit_id
				LEFT JOIN street_cov sc ON sc.street_id = s.street_id
				WHERE 1=1%s
			)
		`, userEdgeCovCTE(profileID), edgeParentCond, streetParentCond)
	}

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
			street_id, name, road_ref, parent_id, parent_name,
			world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id, district_id,
			total_length_m, covered_length_m,
			centroid_lon, centroid_lat, bbox_min_lon, bbox_min_lat, bbox_max_lon, bbox_max_lat
		FROM scoped
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d;
	`, whereFiltered, orderByUnitsSQL(sortMode, "street_id"), limitArg, offsetArg)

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
		var sID int64
		var ac ancestorChain
		var cLon, cLat, minLon, minLat, maxLon, maxLat *float64
		if err := rows.Scan(
			&totalFiltered,
			&sID, &it.Name, &it.RoadRef, &it.ParentID, &it.ParentName,
			&ac.WorldID, &ac.ContinentID, &ac.CountryID, &ac.VoivodeshipID, &ac.CountyID, &ac.CommuneID, &ac.LocalityID, &ac.DistrictID,
			&it.TotalLengthM, &it.CoveredLengthM,
			&cLon, &cLat, &minLon, &minLat, &maxLon, &maxLat,
		); err != nil {
			rows.Close()
			return nil, err
		}
		it.ID = sID
		it.StreetID = &sID
		it.Level = LevelStreet
		it.LevelLabel = "Ulica"
		it.TotalStreetsCount = 1
		it.HasFullOSMData = true
		finalizeItemMetrics(&it, cLon, cLat, minLon, minLat, maxLon, maxLat)
		if it.IsVisited {
			it.VisitedStreetsCount = 1
		}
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
