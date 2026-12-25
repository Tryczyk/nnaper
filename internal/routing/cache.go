package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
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
		log.Printf("[ROUTING] getTraversedGrid query error: %v", err)
		return map[int64]bool{}
	}
	defer rows.Close()

	for rows.Next() {
		var gx, gy int64
		if err := rows.Scan(&gx, &gy); err != nil {
			log.Printf("[ROUTING] getTraversedGrid scan error: %v", err)
			return map[int64]bool{}
		}
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				k := ((gx + dx) << 32) | ((gy + dy) & 0xffffffff)
				grid[k] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ROUTING] getTraversedGrid rows error: %v", err)
		return map[int64]bool{}
	}

	s.traversedCache.Set(cacheKey, grid)
	return grid
}

// getCoveredEdgeIDs ładuje dokładny zbiór edge_id odkrytych przez profil lub całe konto
// ze zmaterializowanych tabel profile_road_coverage / user_road_coverage.
func (s *Service) getCoveredEdgeIDs(ctx context.Context, userID, profileID string) map[int64]bool {
	if userID == "" || s.pool == nil {
		return map[int64]bool{}
	}
	normProfile := ""
	if httpx.IsValidUUID(profileID) {
		normProfile = profileID
	}
	cacheKey := userID + "|" + normProfile
	if s.coveredCache != nil {
		if cached, ok := s.coveredCache.Get(cacheKey); ok {
			return cached
		}
	}

	var rowsQuery string
	var args []any
	if normProfile != "" {
		rowsQuery = `
			SELECT prc.edge_id
			FROM profile_road_coverage prc
			JOIN profiles p ON p.profile_id = prc.profile_id
			WHERE prc.profile_id = $1::uuid AND p.user_id = $2::uuid
		`
		args = []any{normProfile, userID}
	} else {
		rowsQuery = `
			SELECT edge_id
			FROM user_road_coverage
			WHERE user_id = $1::uuid
		`
		args = []any{userID}
	}

	covered := make(map[int64]bool)
	rows, err := s.pool.Query(ctx, rowsQuery, args...)
	if err != nil {
		log.Printf("[ROUTING] getCoveredEdgeIDs query error: %v", err)
		return map[int64]bool{}
	}
	defer rows.Close()

	for rows.Next() {
		var eid int64
		if err := rows.Scan(&eid); err != nil {
			log.Printf("[ROUTING] getCoveredEdgeIDs scan error: %v", err)
			return map[int64]bool{}
		}
		covered[eid] = true
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ROUTING] getCoveredEdgeIDs rows error: %v", err)
		return map[int64]bool{}
	}

	if s.coveredCache != nil {
		s.coveredCache.Set(cacheKey, covered)
	}
	return covered
}

func (s *Service) loadEdgesInBBox(ctx context.Context, minLon, minLat, maxLon, maxLat float64) ([]GraphEdge, error) {
	qMinLon := math.Floor(minLon*20.0) / 20.0
	qMinLat := math.Floor(minLat*20.0) / 20.0
	qMaxLon := math.Ceil(maxLon*20.0) / 20.0
	qMaxLat := math.Ceil(maxLat*20.0) / 20.0
	bboxKey := fmt.Sprintf("%.2f:%.2f:%.2f:%.2f", qMinLon, qMinLat, qMaxLon, qMaxLat)

	if s.subgraphCache != nil {
		if edges, ok := s.subgraphCache.Get(bboxKey); ok {
			return edges, nil
		}
	}

	ch := s.sfGroup.DoChan(bboxKey, func() (interface{}, error) {
		if s.subgraphCache != nil {
			if edges, ok := s.subgraphCache.Get(bboxKey); ok {
				return edges, nil
			}
		}
		if s.pool == nil {
			return nil, fmt.Errorf("brak połączenia z bazą")
		}

		loadStart := time.Now()
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()

		rows, err := s.pool.Query(loadCtx, `
			SELECT
				r.edge_id,
				r.osm_way_id,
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
				ST_AsGeoJSON(r.geom, 6)::text
			FROM osm_road_edges r
			WHERE r.geom && ST_MakeEnvelope($1, $2, $3, $4, 4326)
		`, qMinLon, qMinLat, qMaxLon, qMaxLat)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		type geoLine struct {
			Coordinates [][2]float64 `json:"coordinates"`
		}

		var edges []GraphEdge
		for rows.Next() {
			var e GraphEdge
			var geoStr string
			if err := rows.Scan(
				&e.EdgeID, &e.WayID, &e.SourceNode, &e.TargetNode, &e.Oneway, &e.Highway, &e.Name,
				&e.LengthM, &e.SpeedKMH, &e.DurationS, &e.IsRoundabout,
				&e.SpeedBumps, &e.Crossings, &e.TrafficSignals, &e.IsIntersection,
				&geoStr,
			); err != nil {
				return nil, err
			}
			var gl geoLine
			if json.Unmarshal([]byte(geoStr), &gl) == nil && len(gl.Coordinates) >= 2 {
				e.Coords = gl.Coordinates
				edges = append(edges, e)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		if s.subgraphCache != nil {
			s.subgraphCache.Set(bboxKey, edges)
		}
		log.Printf("[ROUTING] Załadowano podgraf bbox=%s (%d krawędzi w %s)", bboxKey, len(edges), time.Since(loadStart).Round(time.Millisecond))
		return edges, nil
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
	return s.loadSubgraphFromDBWithScale(ctx, userID, profileID, points, nil, 1.0)
}

func (s *Service) loadSubgraphFromDBWithScale(
	ctx context.Context,
	userID, profileID string,
	points [][2]float64,
	avoidPoints []AvoidPoint,
	marginScale float64,
) (*Graph, error) {
	if len(points) == 0 {
		return nil, fmt.Errorf("brak punktów zakresu trasy")
	}
	if marginScale < 1.0 {
		marginScale = 1.0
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
	for _, ap := range avoidPoints {
		radM := ap.RadiusM
		if radM <= 0 {
			radM = 300.0
		}
		cosLat := math.Max(0.15, math.Cos(ap.Lat*math.Pi/180.0))
		dLat := (radM * 1.5) / 111320.0
		dLon := (radM * 1.5) / (111320.0 * cosLat)
		if ap.Lon-dLon < minLon {
			minLon = ap.Lon - dLon
		}
		if ap.Lon+dLon > maxLon {
			maxLon = ap.Lon + dLon
		}
		if ap.Lat-dLat < minLat {
			minLat = ap.Lat - dLat
		}
		if ap.Lat+dLat > maxLat {
			maxLat = ap.Lat + dLat
		}
	}

	padLon := math.Max(0.10, (maxLon-minLon)*0.40) * marginScale
	padLat := math.Max(0.07, (maxLat-minLat)*0.40) * marginScale
	minLon -= padLon
	maxLon += padLon
	minLat -= padLat
	maxLat += padLat

	allEdges, err := s.loadEdgesInBBox(ctx, minLon, minLat, maxLon, maxLat)
	if err != nil || len(allEdges) == 0 {
		return nil, fmt.Errorf("brak krawędzi drogowych w bazie")
	}

	travGrid := s.getTraversedGrid(ctx, userID, profileID)
	coveredEdges := s.getCoveredEdgeIDs(ctx, userID, profileID)

	g := newGraphSized(len(allEdges))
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
		e.Traversed = coveredEdges[e.EdgeID] ||
			travGrid[gridCellKey(c0[0], c0[1])] ||
			travGrid[gridCellKey(mid[0], mid[1])] ||
			travGrid[gridCellKey(c1[0], c1[1])]
		e.InitiallyTraversed = e.Traversed
		g.AddEdge(e)
	}
	g.applyTurnRules(s.getTurnRules(ctx))
	return g, nil
}
