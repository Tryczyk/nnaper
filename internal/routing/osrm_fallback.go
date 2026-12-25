package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strings"
	"time"
)

func countRouteAvoidViolations(coords [][2]float64, avoid []AvoidPoint) (int, *AvoidPoint) {
	violations := 0
	var firstHit *AvoidPoint
	for i := range avoid {
		ap := avoid[i]
		rad := ap.RadiusM
		if rad <= 0 {
			rad = 300.0
		}
		if minDistPolylineToPointM(coords, ap.Lat, ap.Lon) <= rad {
			violations++
			if firstHit == nil {
				firstHit = &avoid[i]
			}
		}
	}
	return violations, firstHit
}

func findClosestLegIndex(points [][2]float64, ap AvoidPoint) int {
	bestLeg := 0
	bestDist := math.MaxFloat64
	for i := 0; i < len(points)-1; i++ {
		d := minDistPolylineToPointM([][2]float64{points[i], points[i+1]}, ap.Lat, ap.Lon)
		if d < bestDist {
			bestDist = d
			bestLeg = i
		}
	}
	return bestLeg
}

func (s *Service) allPointsInLocalRegion(pts [][2]float64) bool {
	if len(pts) == 0 {
		return true
	}
	if !s.hasGlobalBbox {
		// Gdy globalny OSRM jest skonfigurowany bez lokalnego bboxa (tryb API-only),
		// wszystkie zapytania kierujemy bezpośrednio do globalnego API.
		return s.globalOSRMURL == ""
	}
	for _, p := range pts {
		if p[0] < s.globalBbox[0] || p[0] > s.globalBbox[2] || p[1] < s.globalBbox[1] || p[1] > s.globalBbox[3] {
			return false
		}
	}
	return true
}

func (s *Service) planOSRMWithAvoid(ctx context.Context, req RoutePlanRequest, queryFn func(context.Context, [][2]float64) (RoutePlanResponse, bool)) (RoutePlanResponse, bool) {
	budgetCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	resp, ok := queryFn(budgetCtx, req.Points)
	if !ok {
		return RoutePlanResponse{}, false
	}
	finalViolations := 0
	if len(req.AvoidPoints) > 0 {
		violations, hitAP := countRouteAvoidViolations(resp.Coordinates, req.AvoidPoints)
		finalViolations = violations
		if violations > 0 && hitAP != nil {
			bestResp := resp
			bestViolations := violations
			bestDist := resp.DistanceM

			legIdx := findClosestLegIndex(req.Points, *hitAP)
			pStart := req.Points[legIdx]
			pEnd := req.Points[legIdx+1]
			cosLat := math.Max(0.15, math.Cos(hitAP.Lat*math.Pi/180.0))
			dx := (pEnd[0] - pStart[0]) * cosLat
			dy := pEnd[1] - pStart[1]
			norm := math.Hypot(dx, dy)
			nx, ny := 1.0, 0.0
			if norm > 1e-6 {
				nx = -dy / norm
				ny = dx / norm
			}
			rad := hitAP.RadiusM
			if rad <= 0 {
				rad = 300.0
			}

			multipliers := []float64{1.8, 2.8, 4.2}
			signs := []float64{1.0, -1.0}
			for _, mult := range multipliers {
				if budgetCtx.Err() != nil {
					break
				}
				for _, sg := range signs {
					if budgetCtx.Err() != nil {
						break
					}
					offsetM := rad * mult * sg
					detourLon := hitAP.Lon + (nx*offsetM)/(111320.0*cosLat)
					detourLat := hitAP.Lat + (ny*offsetM)/111320.0
					candPts := make([][2]float64, 0, len(req.Points)+1)
					candPts = append(candPts, req.Points[:legIdx+1]...)
					candPts = append(candPts, [2]float64{detourLon, detourLat})
					candPts = append(candPts, req.Points[legIdx+1:]...)
					if candResp, okCand := queryFn(budgetCtx, candPts); okCand {
						vCnt, _ := countRouteAvoidViolations(candResp.Coordinates, req.AvoidPoints)
						if vCnt < bestViolations || (vCnt == bestViolations && candResp.DistanceM < bestDist) {
							bestViolations = vCnt
							bestDist = candResp.DistanceM
							bestResp = candResp
						}
					}
				}
				if bestViolations == 0 {
					break
				}
			}
			resp = bestResp
			finalViolations = bestViolations
		}
	}
	resp.Waypoints = req.Points
	avoided := len(req.AvoidPoints) - finalViolations
	if avoided < 0 {
		avoided = 0
	}
	resp.AvoidedCount = avoided
	resp.ViolatedAvoidCount = finalViolations
	resp.Obstacles.NewRoadsPercent = 100.0
	if finalViolations > 0 {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("Trasa OSRM narusza %d stref(y) unikania.", finalViolations))
	}
	if req.Preferences.AvoidHighways || req.Preferences.AvoidTraversed || req.Preferences.AversionTraversed > 0 ||
		req.Preferences.AversionSpeedBumps > 0 || req.Preferences.AversionIntersections > 0 ||
		req.Preferences.AversionCrossings > 0 || req.Preferences.AversionRoundabouts > 0 ||
		req.Preferences.AversionTrafficSignals > 0 || req.Preferences.AvoidBelowSpeed ||
		req.Preferences.AvoidAboveSpeed || req.Preferences.AversionBelowSpeed > 0 ||
		req.Preferences.AversionAboveSpeed > 0 {
		resp.Warnings = append(resp.Warnings, "Tryb API-only (OSRM): wagi krawędzi, przeszkody, zakazy skrętu i unikanie przebytych dróg wymagają trybu lokalnego/produkcyjnego.")
	}
	return resp, true
}

func (s *Service) planWithFallback(ctx context.Context, req RoutePlanRequest) RoutePlanResponse {
	if len(req.Points) >= 2 {
		inLocal := s.allPointsInLocalRegion(req.Points)
		if inLocal {
			if s.osrmURL != "" {
				if resp, ok := s.planOSRMWithAvoid(ctx, req, s.queryOSRM); ok {
					return resp
				}
			}
			if s.globalOSRMURL != "" {
				if resp, ok := s.planOSRMWithAvoid(ctx, req, s.queryGlobalOSRM); ok {
					return resp
				}
			}
		} else {
			if s.globalOSRMURL != "" {
				if resp, ok := s.planOSRMWithAvoid(ctx, req, s.queryGlobalOSRM); ok {
					return resp
				}
			}
			if s.osrmURL != "" {
				if resp, ok := s.planOSRMWithAvoid(ctx, req, s.queryOSRM); ok {
					return resp
				}
			}
		}
	}

	adjustedPoints := adjustWaypointsAroundAvoidPoints(req.Points, req.AvoidPoints)

	var allCoords [][2]float64
	var legs []RouteLegSummary
	var totalDist, totalDur float64

	for i := 0; i < len(adjustedPoints)-1; i++ {
		p1 := adjustedPoints[i]
		p2 := adjustedPoints[i+1]
		d := haversineM(p1[1], p1[0], p2[1], p2[0]) * 1.18
		dur := (d / 1000.0) / 45.0 * 3600.0
		legCoords := [][2]float64{p1, p2}
		if i == 0 {
			allCoords = append(allCoords, p1)
		}
		allCoords = append(allCoords, p2)
		legs = append(legs, RouteLegSummary{
			DistanceM:   math.Round(d*10) / 10,
			DurationS:   math.Round(dur*10) / 10,
			Coordinates: legCoords,
		})
		totalDist += d
		totalDur += dur
	}

	violations, _ := countRouteAvoidViolations(allCoords, req.AvoidPoints)
	avoided := len(req.AvoidPoints) - violations
	if avoided < 0 {
		avoided = 0
	}

	var fallbackSteps []RouteStep
	if len(allCoords) >= 2 {
		fallbackSteps = []RouteStep{
			{
				Maneuver:    "depart",
				Instruction: formatPolishInstruction("depart", ""),
				DistanceM:   math.Round(totalDist*10) / 10,
				DurationS:   math.Round(totalDur*10) / 10,
				Location:    allCoords[0],
				CoordIndex:  0,
			},
			{
				Maneuver:    "arrive",
				Instruction: formatPolishInstruction("arrive", ""),
				DistanceM:   0,
				DurationS:   0,
				Location:    allCoords[len(allCoords)-1],
				CoordIndex:  len(allCoords) - 1,
			},
		}
	}

	log.Printf("[ROUTING WARNING] Wszystkie silniki trasowania zawiodły (pts=%d) — zwracam awaryjną linię prostą (straight_line)", len(req.Points))
	return RoutePlanResponse{
		Status:             "ok",
		Source:             "straight_line",
		Warnings:           []string{"Awaryjna linia prosta: graf dróg oraz OSRM były niedostępne lub nie znalazły połączenia."},
		ViolatedAvoidCount: violations,
		DistanceM:          math.Round(totalDist*10) / 10,
		DurationS:          math.Round(totalDur*10) / 10,
		Coordinates:        allCoords,
		Waypoints:          req.Points,
		Legs:               legs,
		Steps:              fallbackSteps,
		Obstacles:          RouteObstacleSummary{NewRoadsPercent: 100.0},
		AvoidedCount:       avoided,
	}
}

func adjustWaypointsAroundAvoidPoints(points [][2]float64, avoid []AvoidPoint) [][2]float64 {
	if len(avoid) == 0 || len(points) < 2 {
		return points
	}
	var out [][2]float64
	out = append(out, points[0])

	for i := 0; i < len(points)-1; i++ {
		p1 := points[i]
		p2 := points[i+1]
		segCoords := [][2]float64{p1, p2}
		for _, ap := range avoid {
			rad := ap.RadiusM
			if rad <= 0 {
				rad = 300.0
			}
			d := minDistPolylineToPointM(segCoords, ap.Lat, ap.Lon)
			if d <= rad*1.8 {
				cosLat := math.Max(0.15, math.Cos(ap.Lat*math.Pi/180.0))
				dx := (p2[0] - p1[0]) * cosLat
				dy := p2[1] - p1[1]
				norm := math.Hypot(dx, dy)
				if norm > 1e-6 {
					nx := -dy / norm
					ny := dx / norm
					offsetM := rad * 2.2
					detourLon := ap.Lon + (nx*offsetM)/(111320.0*cosLat)
					detourLat := ap.Lat + (ny*offsetM)/111320.0
					out = append(out, [2]float64{detourLon, detourLat})
				}
			}
		}
		out = append(out, p2)
	}
	return out
}

func (s *Service) queryOSRM(ctx context.Context, pts [][2]float64) (RoutePlanResponse, bool) {
	return queryOSRMURL(ctx, s.httpClient, 3500*time.Millisecond, s.osrmURL, pts, "local_osrm")
}

func (s *Service) queryGlobalOSRM(ctx context.Context, pts [][2]float64) (RoutePlanResponse, bool) {
	if s.globalOSRMURL == "" || len(pts) < 2 {
		return RoutePlanResponse{}, false
	}
	var keyParts []string
	for _, p := range pts {
		keyParts = append(keyParts, fmt.Sprintf("%.5f,%.5f", p[0], p[1]))
	}
	cacheKey := strings.Join(keyParts, ";")
	if s.globalCache != nil {
		if cached, ok := s.globalCache.Get(cacheKey); ok {
			return cached, true
		}
	}
	if s.globalLimiter != nil {
		if allowed, _ := s.globalLimiter.Allow("global_osrm"); !allowed {
			return RoutePlanResponse{}, false
		}
	}
	client := s.globalHTTPClient
	if client == nil {
		client = s.httpClient
	}
	resp, ok := queryOSRMURL(ctx, client, 8*time.Second, s.globalOSRMURL, pts, "global_osrm")
	if !ok {
		return RoutePlanResponse{}, false
	}
	if s.globalCache != nil {
		s.globalCache.Set(cacheKey, resp)
	}
	return resp, true
}

func queryOSRMURL(ctx context.Context, client *http.Client, timeout time.Duration, baseURL string, pts [][2]float64, sourceLabel string) (RoutePlanResponse, bool) {
	if baseURL == "" || len(pts) < 2 || client == nil {
		return RoutePlanResponse{}, false
	}
	var coordStrs []string
	for _, p := range pts {
		coordStrs = append(coordStrs, fmt.Sprintf("%.6f,%.6f", p[0], p[1]))
	}
	url := fmt.Sprintf("%s/route/v1/driving/%s?overview=full&geometries=geojson&steps=true", baseURL, strings.Join(coordStrs, ";"))

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return RoutePlanResponse{}, false
	}
	httpReq.Header.Set("User-Agent", "NNAPER/1.0")
	res, err := client.Do(httpReq)
	if err != nil {
		log.Printf("[ROUTING] OSRM (%s) request error: %v", sourceLabel, err)
		return RoutePlanResponse{}, false
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		log.Printf("[ROUTING] OSRM (%s) HTTP %d", sourceLabel, res.StatusCode)
		return RoutePlanResponse{}, false
	}

	var osrmData struct {
		Code   string `json:"code"`
		Routes []struct {
			Distance float64 `json:"distance"`
			Duration float64 `json:"duration"`
			Geometry struct {
				Coordinates [][2]float64 `json:"coordinates"`
			} `json:"geometry"`
			Legs []struct {
				Steps []osrmRawStep `json:"steps"`
			} `json:"legs"`
		} `json:"routes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 10<<20)).Decode(&osrmData); err != nil {
		log.Printf("[ROUTING] OSRM (%s) JSON decode error: %v", sourceLabel, err)
		return RoutePlanResponse{}, false
	}
	if osrmData.Code != "Ok" || len(osrmData.Routes) == 0 {
		log.Printf("[ROUTING] OSRM (%s) code=%q routes=%d", sourceLabel, osrmData.Code, len(osrmData.Routes))
		return RoutePlanResponse{}, false
	}
	r0 := osrmData.Routes[0]
	var rawSteps []osrmRawStep
	for _, leg := range r0.Legs {
		rawSteps = append(rawSteps, leg.Steps...)
	}
	return RoutePlanResponse{
		Status:      "ok",
		Source:      sourceLabel,
		DistanceM:   math.Round(r0.Distance*10) / 10,
		DurationS:   math.Round(r0.Duration*10) / 10,
		Coordinates: r0.Geometry.Coordinates,
		Legs: []RouteLegSummary{
			{
				DistanceM:   math.Round(r0.Distance*10) / 10,
				DurationS:   math.Round(r0.Duration*10) / 10,
				Coordinates: r0.Geometry.Coordinates,
			},
		},
		Steps: buildOSRMRouteSteps(rawSteps, r0.Geometry.Coordinates),
	}, true
}
