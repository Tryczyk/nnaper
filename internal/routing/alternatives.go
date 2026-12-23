package routing

import (
	"context"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"
)

type speedCameraCoord struct {
	lon float64
	lat float64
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
	pad := 0.002
	rows, err := pool.Query(ctx, `
		SELECT ST_X(ST_Centroid(geom)), ST_Y(ST_Centroid(geom))
		FROM osm_infrastructure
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
	`, minLon-pad, minLat-pad, maxLon+pad, maxLat+pad)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := make([]speedCameraCoord, 0, 16)
	for rows.Next() {
		var cam speedCameraCoord
		if err := rows.Scan(&cam.lon, &cam.lat); err == nil {
			out = append(out, cam)
		}
	}
	return out
}

func countCamerasNearRoute(coords [][2]float64, cams []speedCameraCoord) int {
	if len(coords) < 2 || len(cams) == 0 {
		return 0
	}
	var matched []speedCameraCoord
	for _, cam := range cams {
		if minDistPolylineToPointM(coords, cam.lat, cam.lon) <= 18.0 {
			dup := false
			for _, m := range matched {
				if haversineM(m.lat, m.lon, cam.lat, cam.lon) < 150.0 {
					dup = true
					break
				}
			}
			if !dup {
				matched = append(matched, cam)
			}
		}
	}
	return len(matched)
}

func alternativeSignature(resp RoutePlanResponse) string {
	return fmt.Sprintf("%d:%d", int(math.Round(resp.DistanceM/25.0)), int(math.Round(resp.DurationS/15.0)))
}

func toAlternativeVariant(id, label string, resp RoutePlanResponse, cams []speedCameraCoord) RouteAlternative {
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
		SpeedCamerasCount: countCamerasNearRoute(resp.Coordinates, cams),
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
