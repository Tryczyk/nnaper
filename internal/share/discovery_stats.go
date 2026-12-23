package share

import (
	"context"
	"math"
	"time"
)

// discoveryStats returns coverage totals for a public discovery link, cached per user or profile.
func (s *Service) discoveryStats(ctx context.Context, userID string, profileID *string) (map[string]any, error) {
	column, table, id := "user_id", "user_road_coverage", userID
	if profileID != nil && *profileID != "" {
		column, table, id = "profile_id", "profile_road_coverage", *profileID
	}
	key := column + "|" + id
	if v, ok := s.discoveryCache.Get(key); ok {
		return v, nil
	}

	v, err, _ := s.sf.Do(key, func() (any, error) {
		// Detached from the first caller, so its disconnect does not fail the others.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()

		totalMeters, err := s.networkMeters(ctx)
		if err != nil {
			return nil, err
		}
		var visitedEdges int64
		var visitedMeters float64
		if err := s.pool.QueryRow(ctx, `
			SELECT COUNT(*), COALESCE(SUM(e.length_m), 0)
			FROM `+table+` c
			JOIN osm_road_edges e ON e.edge_id = c.edge_id
			WHERE c.`+column+` = $1::uuid
		`, id).Scan(&visitedEdges, &visitedMeters); err != nil {
			return nil, err
		}

		pct := 0.0
		if totalMeters > 0 {
			pct = math.Round((visitedMeters/totalMeters)*10000) / 100
		}
		stats := map[string]any{
			"visited_edges": visitedEdges,
			"visited_km":    math.Round((visitedMeters/1000.0)*100) / 100,
			"total_km":      math.Round((totalMeters/1000.0)*100) / 100,
			"coverage_pct":  pct,
		}
		s.discoveryCache.Set(key, stats)
		return stats, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(map[string]any), nil
}

// networkMeters is the length of the whole road network (a full scan of osm_road_edges).
func (s *Service) networkMeters(ctx context.Context) (float64, error) {
	const key = "total"
	if v, ok := s.networkCache.Get(key); ok {
		return v, nil
	}
	v, err, _ := s.sf.Do(key, func() (any, error) {
		var meters float64
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(length_m), 0) FROM osm_road_edges`).Scan(&meters); err != nil {
			return nil, err
		}
		if meters > 0 { // 0 = trwa pierwsze indeksowanie OSM
			s.networkCache.Set(key, meters)
		}
		return meters, nil
	})
	if err != nil {
		return 0, err
	}
	return v.(float64), nil
}
