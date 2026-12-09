package discovery

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"nnaper/internal/osm"
)

type parentScopeMeta struct {
	UnitRef
	Order             int
	TotalStreetsCount int64
}

type ancestorChain struct {
	WorldID       *int64
	ContinentID   *int64
	CountryID     *int64
	VoivodeshipID *int64
	CountyID      *int64
	CommuneID     *int64
	LocalityID    *int64
	DistrictID    *int64
}

func userEdgeCovCTE(profileID string) string {
	if profileID != "" {
		return `SELECT prc.edge_id, LEAST(r.length_m, prc.covered_m) AS covered_m
			FROM profile_road_coverage prc
			JOIN osm_road_edges r ON r.edge_id = prc.edge_id
			WHERE prc.profile_id = $1::uuid`
	}
	return `SELECT prc.edge_id, LEAST(r.length_m, MAX(prc.covered_m)) AS covered_m
		FROM profile_road_coverage prc
		JOIN profiles p ON p.profile_id = prc.profile_id
		JOIN osm_road_edges r ON r.edge_id = prc.edge_id
		WHERE p.user_id = $1::uuid
		GROUP BY prc.edge_id, r.length_m`
}

func scopeArg(userID, profileID string) string {
	if profileID != "" {
		return profileID
	}
	return userID
}

func (s *Service) indexingOverviewResponse(profileLabel string) *OverviewResponse {
	fileName := ""
	if strings.TrimSpace(s.pbfPath) != "" {
		fileName = filepath.Base(s.pbfPath)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = "unknown"
	}
	levels := AllLevels()
	outLevels := make([]LevelOverview, len(levels))
	for i, li := range levels {
		outLevels[i] = LevelOverview{
			Level:      li.Level,
			Label:      li.Label,
			LevelOrder: li.Order,
		}
	}
	return &OverviewResponse{
		ProfileID: profileLabel,
		OSMDataset: OSMDatasetInfo{
			FileName:           fileName,
			Indexed:            false,
			IndexingInProgress: true,
		},
		Levels: outLevels,
	}
}

func (s *Service) queryOverview(ctx context.Context, userID, profileID, profileLabel string) (*OverviewResponse, error) {
	fileName := ""
	_ = s.pool.QueryRow(ctx, `SELECT file_name FROM osm_import_meta ORDER BY imported_at DESC LIMIT 1;`).Scan(&fileName)
	if strings.TrimSpace(fileName) == "" && strings.TrimSpace(s.pbfPath) != "" {
		fileName = filepath.Base(s.pbfPath)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = "unknown"
	}

	var adminUnitsCnt, streetsCnt, edgesCnt int64
	var hasRealUnits bool
	if err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM osm_admin_units),
			(SELECT count(*) FROM osm_streets),
			(SELECT count(*) FROM osm_road_edges),
			EXISTS(SELECT 1 FROM osm_admin_units WHERE is_synthetic = FALSE);
	`).Scan(&adminUnitsCnt, &streetsCnt, &edgesCnt, &hasRealUnits); err != nil {
		return nil, err
	}

	levels := AllLevels()
	overviewMap := make(map[int]*LevelOverview, len(levels))
	outLevels := make([]LevelOverview, len(levels))
	for i, li := range levels {
		outLevels[i] = LevelOverview{
			Level:      li.Level,
			Label:      li.Label,
			LevelOrder: li.Order,
		}
		overviewMap[li.Order] = &outLevels[i]
	}

	rows, err := s.pool.Query(ctx, `
		SELECT level_order, COUNT(*)::bigint, COALESCE(SUM(total_length_m), 0), COALESCE(BOOL_AND(has_full_osm_data), FALSE)
		FROM osm_admin_units
		GROUP BY level_order;
	`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var order int
		var totalUnits int64
		var totalLen float64
		var fullData bool
		if err := rows.Scan(&order, &totalUnits, &totalLen, &fullData); err != nil {
			rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
			return nil, err
		}
		if lo, ok := overviewMap[order]; ok {
			lo.TotalUnits = totalUnits
			lo.TotalLengthM = RoundMetric(totalLen)
			lo.HasData = totalUnits > 0
			lo.HasFullOSMData = totalUnits > 0 && fullData
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	arg := scopeArg(userID, profileID)
	covSQL := fmt.Sprintf(`
		WITH user_edge_cov AS (%s),
		unit_cov AS (
			SELECT v.level_order, v.unit_id, SUM(uec.covered_m) AS cov_m
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
			CROSS JOIN LATERAL (
				VALUES (1, a.world_id), (2, a.continent_id), (3, a.country_id), (4, a.voivodeship_id),
				       (5, a.county_id), (6, a.commune_id), (7, a.locality_id), (8, a.district_id)
			) AS v(level_order, unit_id)
			WHERE v.unit_id IS NOT NULL
			GROUP BY v.level_order, v.unit_id
		)
		SELECT uc.level_order,
			COUNT(*) FILTER (WHERE LEAST(u.total_length_m, uc.cov_m) > 0)::bigint,
			COALESCE(SUM(LEAST(u.total_length_m, uc.cov_m)), 0)
		FROM unit_cov uc
		JOIN osm_admin_units u ON u.unit_id = uc.unit_id
		GROUP BY uc.level_order;
	`, userEdgeCovCTE(profileID))
	covRows, err := s.pool.Query(ctx, covSQL, arg)
	if err != nil {
		return nil, err
	}
	for covRows.Next() {
		var order int
		var visited int64
		var covered float64
		if err := covRows.Scan(&order, &visited, &covered); err != nil {
			covRows.Close()
	if err := covRows.Err(); err != nil {
		return nil, err
	}
			return nil, err
		}
		if lo, ok := overviewMap[order]; ok {
			lo.VisitedUnits = visited
			lo.CoveredLengthM = ClampCoveredLength(covered, lo.TotalLengthM)
			lo.CoveragePercent = ClampCoveragePercent(lo.CoveredLengthM, lo.TotalLengthM)
		}
	}
	covRows.Close()
	if err := covRows.Err(); err != nil {
		return nil, err
	}

	var stTotalUnits, stVisited int64
	var stTotalLen, stCovered float64
	streetSQL := fmt.Sprintf(`
		WITH user_edge_cov AS (%s),
		street_cov AS (
			SELECT a.street_id, SUM(uec.covered_m) AS cov_m
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
			WHERE a.street_id IS NOT NULL
			GROUP BY a.street_id
		)
		SELECT
			(SELECT COUNT(*)::bigint FROM osm_streets),
			(SELECT COALESCE(SUM(total_length_m), 0) FROM osm_streets),
			COALESCE((SELECT COUNT(*) FILTER (WHERE LEAST(s.total_length_m, sc.cov_m) > 0)::bigint FROM street_cov sc JOIN osm_streets s ON s.street_id = sc.street_id), 0),
			COALESCE((SELECT SUM(LEAST(s.total_length_m, sc.cov_m)) FROM street_cov sc JOIN osm_streets s ON s.street_id = sc.street_id), 0);
	`, userEdgeCovCTE(profileID))
	if err := s.pool.QueryRow(ctx, streetSQL, arg).Scan(&stTotalUnits, &stTotalLen, &stVisited, &stCovered); err != nil {
		return nil, err
	}
	if lo := overviewMap[9]; lo != nil {
		lo.TotalUnits = stTotalUnits
		lo.VisitedUnits = stVisited
		lo.TotalLengthM = RoundMetric(stTotalLen)
		lo.CoveredLengthM = ClampCoveredLength(stCovered, lo.TotalLengthM)
		lo.CoveragePercent = ClampCoveragePercent(lo.CoveredLengthM, lo.TotalLengthM)
		lo.HasData = stTotalUnits > 0
		lo.HasFullOSMData = stTotalUnits > 0 && hasRealUnits
	}

	return &OverviewResponse{
		ProfileID: profileLabel,
		OSMDataset: OSMDatasetInfo{
			FileName:           fileName,
			Indexed:            adminUnitsCnt > 0,
			IndexingInProgress: osm.IsBoundariesIndexing(),
			AdminUnitsCount:    adminUnitsCnt,
			StreetsCount:       streetsCnt,
			EdgesCount:         edgesCnt,
		},
		Levels: outLevels,
	}, nil
}

func (s *Service) loadParentAndBreadcrumbs(ctx context.Context, unitID int64) (*parentScopeMeta, []UnitRef, bool, error) {
	var meta parentScopeMeta
	var ac ancestorChain
	err := s.pool.QueryRow(ctx, `
		SELECT unit_id, level, level_order, name, total_streets_count,
			world_id, continent_id, country_id, voivodeship_id, county_id, commune_id, locality_id
		FROM osm_admin_units
		WHERE unit_id = $1;
	`, unitID).Scan(
		&meta.UnitID, &meta.Level, &meta.Order, &meta.Name, &meta.TotalStreetsCount,
		&ac.WorldID, &ac.ContinentID, &ac.CountryID, &ac.VoivodeshipID, &ac.CountyID, &ac.CommuneID, &ac.LocalityID,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	if li, ok := ParseLevel(meta.Level); ok {
		meta.LevelLabel = li.Label
	}

	ids := collectAncestorIDs(ac, &unitID)
	rows, err := s.pool.Query(ctx, `
		SELECT unit_id, level, name
		FROM osm_admin_units
		WHERE unit_id = ANY($1::bigint[])
		ORDER BY level_order ASC, unit_id ASC;
	`, ids)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	breadcrumbs := make([]UnitRef, 0, len(ids))
	for rows.Next() {
		var ref UnitRef
		if err := rows.Scan(&ref.UnitID, &ref.Level, &ref.Name); err != nil {
			return nil, nil, false, err
		}
		if li, ok := ParseLevel(ref.Level); ok {
			ref.LevelLabel = li.Label
		}
		breadcrumbs = append(breadcrumbs, ref)
	}
	return &meta, breadcrumbs, true, rows.Err()
}
