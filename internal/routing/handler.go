package routing

import (
	"log"
	"math"
	"net/http"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

func isValidLonLat(lon, lat float64) bool {
	return !math.IsNaN(lon) && !math.IsNaN(lat) &&
		!math.IsInf(lon, 0) && !math.IsInf(lat, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

// HandlePlanRoute obsługuje wyznaczanie tras (zarówno klasycznych z punktami unikania, jak i automatycznych na km / minuty).
func (s *Service) HandlePlanRoute(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := ""
	if user := auth.UserFromContext(ctx); user != nil {
		userID = user.UserID
	}

	var req RoutePlanRequest
	if err := httpx.DecodeJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON lub zbyt duże żądanie")
		return
	}

	if len(req.Points) > 25 {
		httpx.WriteError(w, http.StatusBadRequest, "Maksymalnie 25 punktów trasy")
		return
	}
	if len(req.AvoidPoints) > 50 {
		httpx.WriteError(w, http.StatusBadRequest, "Maksymalnie 50 stref unikania")
		return
	}
	if req.TargetKM < 0 || req.TargetKM > 500 || math.IsNaN(req.TargetKM) || math.IsInf(req.TargetKM, 0) {
		httpx.WriteError(w, http.StatusBadRequest, "Parametr target_km musi mieścić się w zakresie 0..500")
		return
	}
	if req.TargetMinutes < 0 || req.TargetMinutes > 600 || math.IsNaN(req.TargetMinutes) || math.IsInf(req.TargetMinutes, 0) {
		httpx.WriteError(w, http.StatusBadRequest, "Parametr target_minutes musi mieścić się w zakresie 0..600")
		return
	}
	for _, pt := range req.Points {
		if !isValidLonLat(pt[0], pt[1]) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne punktu trasy")
			return
		}
	}
	for _, ap := range req.AvoidPoints {
		if !isValidLonLat(ap.Lon, ap.Lat) || math.IsNaN(ap.RadiusM) || math.IsInf(ap.RadiusM, 0) || ap.RadiusM < 0 || ap.RadiusM > 50000 {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe parametry strefy unikania")
			return
		}
	}

	if req.AvoidMode == "" {
		req.AvoidMode = "exclude"
	} else if req.AvoidMode != "exclude" && req.AvoidMode != "high_cost" {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy tryb avoid_mode (dozwolone: exclude, high_cost)")
		return
	}

	if !httpx.IsBlankParam(req.ProfileID) && !httpx.IsValidUUID(req.ProfileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profile_id")
		return
	}

	if req.AutoGenerate && len(req.Points) >= 1 {
		req.Preferences.AutoExploratory = true
		req.Preferences.preferNew = req.PreferNewRoads
		targetKM := req.TargetKM
		if targetKM <= 0 && req.TargetMinutes > 0 {
			targetKM = req.TargetMinutes * 0.72
		}
		if targetKM <= 0.5 {
			targetKM = 15.0
		}

		startPt := req.Points[0]
		cosLat := math.Max(0.15, math.Cos(startPt[1]*math.Pi/180.0))
		envRadiusKM := math.Max(10.0, math.Min(150.0, targetKM*0.65))
		dLat := envRadiusKM / 111.32
		dLon := envRadiusKM / (111.32 * cosLat)
		bboxPts := [][2]float64{
			{startPt[0] - dLon, startPt[1] - dLat},
			{startPt[0] + dLon, startPt[1] + dLat},
		}
		if len(req.Points) >= 2 && !req.ReturnToStart {
			bboxPts = append(bboxPts, req.Points[len(req.Points)-1])
		}

		if s.allPointsInLocalRegion(req.Points) {
			g, err := s.loadSubgraphFromDBWithScale(ctx, userID, req.ProfileID, bboxPts, req.AvoidPoints, 1.0)
			if err != nil {
				log.Printf("[ROUTING] AutoRoute loadSubgraphFromDB error: %v — fallback do waypointów OSRM", err)
			} else if len(g.Edges) == 0 {
				log.Printf("[ROUTING] AutoRoute pusty podgraf — fallback do waypointów OSRM")
			} else {
				if resp, ok := g.buildIntelligentAutoRoute(req, targetKM); ok {
					resp.Source = "local_graph"
					httpx.WriteJSON(w, http.StatusOK, resp)
					return
				}
				log.Printf("[ROUTING] AutoRoute buildIntelligentAutoRoute nie znalazł trasy (%d krawędzi) — fallback do OSRM", len(g.Edges))
			}
		}
		req.Points = s.generateAutoWaypointsFallback(req)
	}

	if len(req.Points) < 2 {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane co najmniej 2 punkty trasy (lub 1 punkt w trybie automatycznym)")
		return
	}

	if s.allPointsInLocalRegion(req.Points) {
		for _, scale := range []float64{1.0, 2.0, 4.0} {
			g, err := s.loadSubgraphFromDBWithScale(ctx, userID, req.ProfileID, req.Points, req.AvoidPoints, scale)
			if err != nil {
				log.Printf("[ROUTING] loadSubgraphFromDB (scale=%.0fx) error: %v", scale, err)
				break
			}
			if len(g.Edges) == 0 {
				log.Printf("[ROUTING] pusty podgraf (scale=%.0fx) — próba rozszerzenia lub fallback", scale)
				continue
			}
			if resp, ok := g.routeAllLegsContext(ctx, req.Points, req.AvoidPoints, req.AvoidMode, req.Preferences); ok {
				resp.Source = "local_graph"
				if req.Alternatives {
					resp.Alternatives = buildAlternativeRoutes(ctx, s.pool, g, req, userID, resp)
				}
				httpx.WriteJSON(w, http.StatusOK, resp)
				return
			}
			log.Printf("[ROUTING] brak ścieżki w podgrafie (scale=%.0fx, edges=%d, pts=%d)", scale, len(g.Edges), len(req.Points))
		}
	} else {
		log.Printf("[ROUTING] punkty poza lokalnym bboxem — kieruję bezpośrednio do globalnego fallbacku OSRM")
	}

	resp := s.planWithFallback(ctx, req)
	if req.AutoGenerate && req.PreferNewRoads {
		resp.Warnings = append(resp.Warnings, "Tryb „Zabierz mnie w nieznane” (pętla przez nowe drogi) wymaga trybu lokalnego/produkcyjnego z grafem OSM.")
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}
