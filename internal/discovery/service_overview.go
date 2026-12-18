package discovery

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
		return `SELECT prc.edge_id, prc.covered_m
			FROM profile_road_coverage prc
			WHERE prc.profile_id = $1::uuid`
	}
	return `SELECT urc.edge_id, urc.covered_m
		FROM user_road_coverage urc
		WHERE urc.user_id = $1::uuid`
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

func (s *Service) getOSMDatasetStats(ctx context.Context) (*osmDatasetStats, error) {
	var fileName, importedAt string
	var maxUnitID, maxStreetID, maxEdgeID int64
	if err := s.pool.QueryRow(ctx, `
		SELECT
			COALESCE((SELECT file_name FROM osm_import_meta ORDER BY imported_at DESC LIMIT 1), ''),
			COALESCE((SELECT imported_at::text FROM osm_import_meta ORDER BY imported_at DESC LIMIT 1), ''),
			COALESCE((SELECT MAX(unit_id) FROM osm_admin_units), 0),
			COALESCE((SELECT MAX(street_id) FROM osm_streets), 0),
			COALESCE((SELECT MAX(edge_id) FROM osm_road_edges), 0);
	`).Scan(&fileName, &importedAt, &maxUnitID, &maxStreetID, &maxEdgeID); err != nil {
		return nil, err
	}
	sig := fmt.Sprintf("%s|%s|%d|%d|%d", fileName, importedAt, maxUnitID, maxStreetID, maxEdgeID)

	s.osmStatsMu.RLock()
	cached := s.osmStats
	s.osmStatsMu.RUnlock()
	if cached != nil && cached.Signature == sig && time.Since(cached.CachedAt) < 2*time.Minute {
		return cached, nil
	}

	if strings.TrimSpace(fileName) == "" && strings.TrimSpace(s.pbfPath) != "" {
		fileName = filepath.Base(s.pbfPath)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = "unknown"
	}

	var adminUnitsCnt, streetsCnt, edgesCnt int64
	var streetsTotalLen float64
	var hasRealUnits bool
	if err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM osm_admin_units),
			(SELECT count(*) FROM osm_streets),
			(SELECT COALESCE(SUM(total_length_m), 0) FROM osm_streets),
			(SELECT count(*) FROM osm_road_edges),
			EXISTS(SELECT 1 FROM osm_admin_units WHERE is_synthetic = FALSE);
	`).Scan(&adminUnitsCnt, &streetsCnt, &streetsTotalLen, &edgesCnt, &hasRealUnits); err != nil {
		return nil, err
	}

	levelTotals := make(map[int]osmLevelTotals, 8)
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
		if scanErr := rows.Scan(&order, &totalUnits, &totalLen, &fullData); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		levelTotals[order] = osmLevelTotals{
			TotalUnits:     totalUnits,
			TotalLengthM:   totalLen,
			HasFullOSMData: fullData,
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	next := &osmDatasetStats{
		Signature:       sig,
		FileName:        fileName,
		AdminUnitsCount: adminUnitsCnt,
		StreetsCount:    streetsCnt,
		EdgesCount:      edgesCnt,
		HasRealUnits:    hasRealUnits,
		StreetsTotalLen: streetsTotalLen,
		LevelTotals:     levelTotals,
		CachedAt:        time.Now(),
	}
	s.osmStatsMu.Lock()
	s.osmStats = next
	s.osmStatsMu.Unlock()
	return next, nil
}

func (s *Service) queryOverview(ctx context.Context, userID, profileID, profileLabel string) (*OverviewResponse, error) {
	ds, err := s.getOSMDatasetStats(ctx)
	if err != nil {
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
		if lt, ok := ds.LevelTotals[li.Order]; ok {
			outLevels[i].TotalUnits = lt.TotalUnits
			outLevels[i].TotalLengthM = RoundMetric(lt.TotalLengthM)
			outLevels[i].HasData = lt.TotalUnits > 0
			outLevels[i].HasFullOSMData = lt.TotalUnits > 0 && lt.HasFullOSMData
		}
		overviewMap[li.Order] = &outLevels[i]
	}

	arg := scopeArg(userID, profileID)
	covSQL := fmt.Sprintf(`
		WITH user_edge_cov AS (%s),
		edge_admin AS MATERIALIZED (
			SELECT a.world_id, a.continent_id, a.country_id, a.voivodeship_id,
			       a.county_id, a.commune_id, a.locality_id, a.district_id, a.street_id,
			       uec.covered_m
			FROM user_edge_cov uec
			JOIN osm_road_edge_admin a ON a.edge_id = uec.edge_id
		),
		unit_cov AS (
			SELECT v.level_order, v.unit_id, SUM(ea.covered_m) AS cov_m
			FROM edge_admin ea
			CROSS JOIN LATERAL (
				VALUES (1, ea.world_id), (2, ea.continent_id), (3, ea.country_id), (4, ea.voivodeship_id),
				       (5, ea.county_id), (6, ea.commune_id), (7, ea.locality_id), (8, ea.district_id)
			) AS v(level_order, unit_id)
			WHERE v.unit_id IS NOT NULL
			GROUP BY v.level_order, v.unit_id
		),
		street_cov AS (
			SELECT ea.street_id, SUM(ea.covered_m) AS cov_m
			FROM edge_admin ea
			WHERE ea.street_id IS NOT NULL
			GROUP BY ea.street_id
		)
		SELECT uc.level_order,
			COUNT(*) FILTER (WHERE LEAST(u.total_length_m, uc.cov_m) > 0)::bigint,
			COALESCE(SUM(LEAST(u.total_length_m, uc.cov_m)), 0)
		FROM unit_cov uc
		JOIN osm_admin_units u ON u.unit_id = uc.unit_id
		GROUP BY uc.level_order
		UNION ALL
		SELECT 9,
			COALESCE(COUNT(*) FILTER (WHERE LEAST(st.total_length_m, sc.cov_m) > 0)::bigint, 0),
			COALESCE(SUM(LEAST(st.total_length_m, sc.cov_m)), 0)
		FROM street_cov sc
		JOIN osm_streets st ON st.street_id = sc.street_id;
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
			return nil, err
		}
		if lo, ok := overviewMap[order]; ok {
			lo.VisitedUnits = visited
			if order == 9 {
				lo.TotalUnits = ds.StreetsCount
				lo.TotalLengthM = RoundMetric(ds.StreetsTotalLen)
				lo.HasData = ds.StreetsCount > 0
				lo.HasFullOSMData = ds.StreetsCount > 0 && ds.HasRealUnits
			}
			lo.CoveredLengthM = ClampCoveredLength(covered, lo.TotalLengthM)
			lo.CoveragePercent = ClampCoveragePercent(lo.CoveredLengthM, lo.TotalLengthM)
		}
	}
	covRows.Close()
	if err := covRows.Err(); err != nil {
		return nil, err
	}

	if lo := overviewMap[9]; lo != nil && lo.TotalUnits == 0 && ds.StreetsCount > 0 {
		lo.TotalUnits = ds.StreetsCount
		lo.TotalLengthM = RoundMetric(ds.StreetsTotalLen)
		lo.HasData = true
		lo.HasFullOSMData = ds.HasRealUnits
	}

	return &OverviewResponse{
		ProfileID: profileLabel,
		OSMDataset: OSMDatasetInfo{
			FileName:           ds.FileName,
			Indexed:            ds.AdminUnitsCount > 0,
			IndexingInProgress: osm.IsBoundariesIndexing(),
			AdminUnitsCount:    ds.AdminUnitsCount,
			StreetsCount:       ds.StreetsCount,
			EdgesCount:         ds.EdgesCount,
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
