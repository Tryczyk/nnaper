package routing

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type speedCameraCoord struct {
	lon      float64
	lat      float64
	category string
	groupKey string
}

func loadCamerasInRouteBBox(ctx context.Context, pool *pgxpool.Pool, coords [][2]float64) []speedCameraCoord {
	if pool == nil || len(coords) < 2 {
		return nil
	}
	minLon, maxLon := coords[0][0], coords[0][0]
	minLat, maxLat := coords[0][1], coords[0][1]
	for _, c := range coords {
		if c[0] < minLon {
			minLon = c[0]
		}
		if c[0] > maxLon {
			maxLon = c[0]
		}
		if c[1] < minLat {
			minLat = c[1]
		}
		if c[1] > maxLat {
			maxLat = c[1]
		}
	}
	pad := 0.0004
	rows, err := pool.Query(ctx, `
		SELECT
			ST_X(CASE WHEN GeometryType(geom) = 'LINESTRING' THEN ST_LineInterpolatePoint(geom, sample.frac) ELSE ST_PointOnSurface(geom) END),
			ST_Y(CASE WHEN GeometryType(geom) = 'LINESTRING' THEN ST_LineInterpolatePoint(geom, sample.frac) ELSE ST_PointOnSurface(geom) END),
			category,
			COALESCE(
				NULLIF(canard_ref, ''),
				CASE WHEN COALESCE(road_ref, '') LIKE 'PLN.%' THEN road_ref ELSE NULL END,
				CASE WHEN COALESCE(tags->>'ref', '') LIKE 'PLN.%' THEN tags->>'ref' ELSE NULL END,
				regexp_replace(COALESCE(external_id, ''), ':w[0-9]+$', '')
			) AS grp
		FROM canard_devices
		CROSS JOIN LATERAL (VALUES (0.15), (0.5), (0.85)) AS sample(frac)
		WHERE is_active = TRUE
		  AND category IN ('speed_camera', 'average_speed', 'red_light')
		  AND geom && ST_MakeEnvelope($1, $2, $3, $4, 4326)
		UNION ALL
		SELECT
			ST_X(ST_PointOnSurface(geom)),
			ST_Y(ST_PointOnSurface(geom)),
			category,
			COALESCE(
				NULLIF(tags->>'ref:canard', ''),
				CASE WHEN COALESCE(tags->>'ref', '') LIKE 'PLN.%' THEN tags->>'ref' ELSE NULL END,
				NULLIF(tags->>'relation_id', ''),
				osm_type || ':' || osm_id::text
			) AS grp
		FROM osm_infrastructure i
		WHERE category IN ('speed_camera', 'average_speed', 'red_light')
		  AND COALESCE(tags->>'man_made', '') <> 'monitoring_station'
		  AND COALESCE(tags->>'operator', '') !~* 'tristar|gddkia|zdiz'
		  AND (
		    category <> 'speed_camera'
		    OR COALESCE(maxspeed, '') <> ''
		    OR COALESCE(tags->>'maxspeed', '') <> ''
		    OR COALESCE(tags->>'ref:canard', '') <> ''
		    OR COALESCE(tags->>'relation_id', '') <> ''
		  )
		  AND geom && ST_MakeEnvelope($1, $2, $3, $4, 4326)
		  AND NOT EXISTS (
		    SELECT 1 FROM canard_devices cd
		    WHERE cd.is_active = TRUE
		      AND cd.category = i.category
		      AND ST_DWithin(cd.geom, i.geom, 0.0018)
		  )
	`, minLon-pad, minLat-pad, maxLon+pad, maxLat+pad)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := make([]speedCameraCoord, 0, 16)
	for rows.Next() {
		var cam speedCameraCoord
		if err := rows.Scan(&cam.lon, &cam.lat, &cam.category, &cam.groupKey); err == nil {
			out = append(out, cam)
		}
	}
	return out
}

func countCamerasNearRoute(coords [][2]float64, cams []speedCameraCoord) (pointCount int, oppCount int) {
	if len(coords) < 2 || len(cams) == 0 {
		return 0, 0
	}
	var matchedPoints []speedCameraCoord
	seenOPPGroups := make(map[string]bool)
	var matchedOPP []speedCameraCoord

	for _, cam := range cams {
		maxDist := 15.0
		if cam.category == "red_light" {
			maxDist = 20.0
		} else if cam.category == "average_speed" {
			maxDist = 16.0
		}
		if minDistPolylineToPointM(coords, cam.lat, cam.lon) > maxDist {
			continue
		}
		if cam.category == "average_speed" {
			gk := strings.ToUpper(strings.TrimSpace(cam.groupKey))
			if gk != "" {
				if seenOPPGroups[gk] {
					continue
				}
				seenOPPGroups[gk] = true
				matchedOPP = append(matchedOPP, cam)
				continue
			}
			dup := false
			for _, m := range matchedOPP {
				if haversineM(m.lat, m.lon, cam.lat, cam.lon) < 500.0 {
					dup = true
					break
				}
			}
			if !dup {
				matchedOPP = append(matchedOPP, cam)
			}
			continue
		}
		dup := false
		for _, m := range matchedPoints {
			if haversineM(m.lat, m.lon, cam.lat, cam.lon) < 150.0 {
				dup = true
				break
			}
		}
		if !dup {
			matchedPoints = append(matchedPoints, cam)
		}
	}
	return len(matchedPoints), len(matchedOPP)
}

func alternativeSignature(resp RoutePlanResponse) string {
	return fmt.Sprintf("%d:%d", int(math.Round(resp.DistanceM/25.0)), int(math.Round(resp.DurationS/15.0)))
}

func toAlternativeVariant(id, label string, resp RoutePlanResponse, cams []speedCameraCoord) RouteAlternative {
	pointCams, oppCams := countCamerasNearRoute(resp.Coordinates, cams)
	return RouteAlternative{
		ID:                id,
		Label:             label,
		DistanceM:         resp.DistanceM,
		DurationS:         resp.DurationS,
		Coordinates:       resp.Coordinates,
		Legs:              resp.Legs,
		Steps:             resp.Steps,
		Obstacles:         resp.Obstacles,
		NewRoadsM:         resp.NewRoadsM,
		NewRoadsPercent:   resp.Obstacles.NewRoadsPercent,
		SpeedCamerasCount: pointCams,
		OPPCount:          oppCams,
	}
}

// buildAlternativeRoutes computes up to 3 distinct route variants on the loaded subgraph
// (fastest, obstacle-avoiding calm route, and discovery route favoring unvisited roads).
func buildAlternativeRoutes(
	ctx context.Context,
	pool *pgxpool.Pool,
	g *Graph,
	req RoutePlanRequest,
	userID string,
	primary RoutePlanResponse,
) []RouteAlternative {
	if g == nil || len(req.Points) < 2 {
		return nil
	}

	cams := loadCamerasInRouteBBox(ctx, pool, primary.Coordinates)
	seen := make(map[string]bool)
	variants := make([]RouteAlternative, 0, 3)

	obstaclesChecked := hasObstacleSelections(req)
	discoveryChecked := req.Preferences.PreferUnvisited || req.Preferences.AvoidTraversed || req.Preferences.AversionTraversed > 0

	primaryID := "fastest"
	primaryLabel := "Najszybsza"
	if discoveryChecked {
		primaryID = "discovery"
		primaryLabel = "Odkrywcza"
	} else if obstaclesChecked {
		primaryID = "calm"
		primaryLabel = "Bez przeszkód"
	}
	seen[alternativeSignature(primary)] = true
	variants = append(variants, toAlternativeVariant(primaryID, primaryLabel, primary, cams))

	type candidateSpec struct {
		id         string
		label      string
		prefs      RoutePreferences
		avoidPts   []AvoidPoint
	}
	candidates := []candidateSpec{
		{
			id:       "fastest",
			label:    "Najszybsza",
			prefs:    RoutePreferences{},
			avoidPts: nil,
		},
	}
	if obstaclesChecked {
		calmPrefs := req.Preferences
		calmPrefs.PreferUnvisited = false
		calmPrefs.AvoidTraversed = false
		calmPrefs.AversionTraversed = 0
		candidates = append(candidates, candidateSpec{
			id:       "calm",
			label:    "Bez przeszkód",
			prefs:    calmPrefs,
			avoidPts: req.AvoidPoints,
		})
	}
	if userID != "" {
		disc := req.Preferences
		disc.PreferUnvisited = true
		if disc.DiscoveryBias <= 0 {
			disc.DiscoveryBias = 0.55
		}
		candidates = append(candidates, candidateSpec{
			id:       "discovery",
			label:    "Odkrywcza",
			prefs:    disc,
			avoidPts: req.AvoidPoints,
		})
	}

	for _, cand := range candidates {
		if len(variants) >= 3 {
			break
		}
		if cand.id == primaryID {
			continue
		}
		altResp, ok := g.routeAllLegs(req.Points, cand.avoidPts, req.AvoidMode, cand.prefs)
		if !ok || len(altResp.Coordinates) < 2 {
			continue
		}
		sig := alternativeSignature(altResp)
		if seen[sig] {
			continue
		}
		seen[sig] = true
		allCams := cams
		if len(allCams) == 0 && pool != nil {
			allCams = loadCamerasInRouteBBox(ctx, pool, altResp.Coordinates)
		}
		variants = append(variants, toAlternativeVariant(cand.id, cand.label, altResp, allCams))
	}

	return variants
}

func hasObstacleSelections(req RoutePlanRequest) bool {
	p := req.Preferences
	return len(req.AvoidPoints) > 0 ||
		p.AversionSpeedBumps > 0 || p.AversionCrossings > 0 || p.AversionTrafficSignals > 0 ||
		p.AversionRoundabouts > 0 || p.AversionIntersections > 0 ||
		p.AvoidHighways || p.AversionHighways > 0 ||
		p.AvoidBelowSpeed || p.AversionBelowSpeed > 0 ||
		p.AvoidAboveSpeed || p.AversionAboveSpeed > 0
}
