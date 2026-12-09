package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"nnaper/internal/httpx"
)

func gridCellKey(lon, lat float64) int64 {
	gx := int64(math.Floor(lon * 2500.0))
	gy := int64(math.Floor(lat * 2500.0))
	return (gx << 32) | (gy & 0xffffffff)
}

// getTraversedGrid zwraca zbiór komórek siatki przejechanych przez zalogowanego użytkownika (lub konkretny profil).
// Goście (userID == "") oraz użytkownicy bez własnych śladów otrzymują pustą mapę (ścisła izolacja danych).
func (s *Service) getTraversedGrid(ctx context.Context, userID, profileID string) map[int64]bool {
	if userID == "" || s.pool == nil {
		return map[int64]bool{}
	}

	normProfile := ""
	if httpx.IsValidUUID(profileID) {
		normProfile = profileID
	}
	cacheKey := userID + "|" + normProfile
	if cached, ok := s.traversedCache.Get(cacheKey); ok {
		return cached
	}

	var rowsQuery string
	var args []interface{}
	if normProfile != "" {
		rowsQuery = `
			SELECT DISTINCT
				floor(ST_X(COALESCE(ep.geom_snapped, ep.geom)) * 2500.0)::bigint,
				floor(ST_Y(COALESCE(ep.geom_snapped, ep.geom)) * 2500.0)::bigint
			FROM epochs ep
			WHERE ep.profile_id = $1::uuid
			  AND ep.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid)
		`
		args = []interface{}{normProfile, userID}
	} else {
		rowsQuery = `
			SELECT DISTINCT
				floor(ST_X(COALESCE(ep.geom_snapped, ep.geom)) * 2500.0)::bigint,
				floor(ST_Y(COALESCE(ep.geom_snapped, ep.geom)) * 2500.0)::bigint
			FROM epochs ep
			WHERE ep.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $1::uuid)
		`
		args = []interface{}{userID}
	}

	grid := make(map[int64]bool)
	rows, err := s.pool.Query(ctx, rowsQuery, args...)
	if err != nil {
		return grid
	}
	defer rows.Close()

	for rows.Next() {
		var gx, gy int64
		if err := rows.Scan(&gx, &gy); err != nil {
			return grid
		}
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				k := ((gx + dx) << 32) | ((gy + dy) & 0xffffffff)
				grid[k] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return grid
	}

	s.traversedCache.Set(cacheKey, grid)
	return grid
}

func (s *Service) ensureCachedEdges(ctx context.Context) ([]GraphEdge, error) {
	s.mu.RLock()
	if len(s.cachedEdges) > 0 && time.Since(s.cachedAt) < 15*time.Minute {
		edges := s.cachedEdges
		s.mu.RUnlock()
		return edges, nil
	}
	s.mu.RUnlock()

	ch := s.sfGroup.DoChan("ensureCachedEdges", func() (interface{}, error) {
		s.mu.RLock()
		if len(s.cachedEdges) > 0 && time.Since(s.cachedAt) < 15*time.Minute {
			edges := s.cachedEdges
			s.mu.RUnlock()
			return edges, nil
		}
		s.mu.RUnlock()

		if s.pool == nil {
			return nil, fmt.Errorf("brak połączenia z bazą")
		}

		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()

		rows, err := s.pool.Query(loadCtx, `
			SELECT
				r.edge_id,
				r.source_node,
				r.target_node,
				r.oneway,
				r.highway,
				COALESCE(r.name, ''),
				r.length_m,
				r.speed_kmh,
				r.duration_s,
				r.is_roundabout,
				r.speed_bumps,
				r.crossings,
				r.traffic_signals,
				r.is_intersection,
				ST_AsGeoJSON(r.geom)::text
			FROM osm_road_edges r
		`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		type geoLine struct {
			Coordinates [][2]float64 `json:"coordinates"`
		}

		var allEdges []GraphEdge
		for rows.Next() {
			var e GraphEdge
			var geoStr string
			if err := rows.Scan(
				&e.EdgeID, &e.SourceNode, &e.TargetNode, &e.Oneway, &e.Highway, &e.Name,
				&e.LengthM, &e.SpeedKMH, &e.DurationS, &e.IsRoundabout,
				&e.SpeedBumps, &e.Crossings, &e.TrafficSignals, &e.IsIntersection,
				&geoStr,
			); err != nil {
				return nil, err
			}
			var gl geoLine
			if json.Unmarshal([]byte(geoStr), &gl) == nil && len(gl.Coordinates) >= 2 {
				e.Coords = gl.Coordinates
				allEdges = append(allEdges, e)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		s.mu.Lock()
		s.cachedEdges = allEdges
		s.cachedAt = time.Now()
		s.mu.Unlock()

		return allEdges, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.([]GraphEdge), nil
	}
}

func (s *Service) loadSubgraphFromDB(
	ctx context.Context,
	userID, profileID string,
	points [][2]float64,
) (*Graph, error) {
	if len(points) == 0 {
		return nil, fmt.Errorf("brak punktów zakresu trasy")
	}

	allEdges, err := s.ensureCachedEdges(ctx)
	if err != nil || len(allEdges) == 0 {
		return nil, fmt.Errorf("brak krawędzi drogowych w bazie")
	}

	minLon, maxLon := points[0][0], points[0][0]
	minLat, maxLat := points[0][1], points[0][1]
	for _, p := range points {
		if p[0] < minLon {
			minLon = p[0]
		}
		if p[0] > maxLon {
			maxLon = p[0]
		}
		if p[1] < minLat {
			minLat = p[1]
		}
		if p[1] > maxLat {
			maxLat = p[1]
		}
	}

	padLon := math.Max(0.10, (maxLon-minLon)*0.40)
	padLat := math.Max(0.07, (maxLat-minLat)*0.40)
	minLon -= padLon
	maxLon += padLon
	minLat -= padLat
	maxLat += padLat

	travGrid := s.getTraversedGrid(ctx, userID, profileID)

	g := NewGraph()
	for _, e := range allEdges {
		c0 := e.Coords[0]
		c1 := e.Coords[len(e.Coords)-1]
		if (c0[0] < minLon && c1[0] < minLon) ||
			(c0[0] > maxLon && c1[0] > maxLon) ||
			(c0[1] < minLat && c1[1] < minLat) ||
			(c0[1] > maxLat && c1[1] > maxLat) {
			continue
		}

		mid := e.Coords[len(e.Coords)/2]
		e.Traversed = travGrid[gridCellKey(c0[0], c0[1])] ||
			travGrid[gridCellKey(mid[0], mid[1])] ||
			travGrid[gridCellKey(c1[0], c1[1])]
		e.InitiallyTraversed = e.Traversed
		g.AddEdge(e)
	}
	return g, nil
}
