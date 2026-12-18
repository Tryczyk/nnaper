package live

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

func (s *Service) HandleTransitTrip(w http.ResponseWriter, r *http.Request) {
	feedID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("feed")))
	tripID := strings.TrimSpace(r.URL.Query().Get("trip_id"))
	vehicleCode := strings.TrimSpace(r.URL.Query().Get("vehicle_code"))
	lineQ := strings.TrimSpace(r.URL.Query().Get("line"))
	headsignQ := strings.TrimSpace(r.URL.Query().Get("headsign"))
	delaySecInt, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("delay_sec")))
	delaySec := int32(delaySecInt)
	stopLon, errStopLon := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("stop_lon")), 64)
	stopLat, errStopLat := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("stop_lat")), 64)
	hasStopCoords := errStopLon == nil && errStopLat == nil && validLonLat(stopLon, stopLat)

	if feedID == "" || (tripID == "" && vehicleCode == "" && lineQ == "") {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane parametry feed oraz trip_id, vehicle_code lub line.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()

	var (
		vehicle       *GeoJSONFeature
		vehicleStatus string
		focusCoords   []float64
		originStop    string
		departureTime string
		startsInMin   int
	)

	// 1. Check live GPS feeds first (exact match by vehicle_code, trip_id, or line+headsign)
	if liveList := s.fetchLiveVehiclesForFeed(ctx, feedID); len(liveList) > 0 {
		var matched *GeoJSONFeature
		if vehicleCode != "" {
			for i := range liveList {
				vc, _ := liveList[i].Properties["vehicle_code"].(string)
				if strings.EqualFold(strings.TrimSpace(vc), vehicleCode) {
					matched = &liveList[i]
					break
				}
			}
		}
		if matched == nil && tripID != "" {
			for i := range liveList {
				tid, _ := liveList[i].Properties["trip_id"].(string)
				if tid == tripID {
					matched = &liveList[i]
					break
				}
			}
		}
		if matched == nil && lineQ != "" {
			bestDist := math.MaxFloat64
			for i := range liveList {
				rt, _ := liveList[i].Properties["route"].(string)
				if !strings.EqualFold(strings.TrimSpace(rt), lineQ) {
					continue
				}
				hs, _ := liveList[i].Properties["headsign"].(string)
				if headsignQ != "" && hs != "" && !strings.Contains(strings.ToLower(hs), strings.ToLower(headsignQ)) && !strings.Contains(strings.ToLower(headsignQ), strings.ToLower(hs)) {
					continue
				}
				if hasStopCoords && len(liveList[i].Geometry.Coordinates) >= 2 {
					d := haversineKmGo(stopLat, stopLon, liveList[i].Geometry.Coordinates[1], liveList[i].Geometry.Coordinates[0])
					if d < bestDist {
						bestDist = d
						matched = &liveList[i]
					}
				} else if matched == nil {
					matched = &liveList[i]
				}
			}
		}
		if matched != nil {
			vehicle = matched
			vehicleStatus = "gps"
			focusCoords = matched.Geometry.Coordinates
			if vc, _ := matched.Properties["vehicle_code"].(string); vc != "" {
				vehicleCode = vc
			}
		}
	}

	// 2. Resolve GTFS trip for route polyline, stops, and virtual interpolation (when no GPS)
	loaded := s.gtfs.getLoaded(feedID)
	var tr *gtfsTrip
	var tIdx int32 = -1
	if loaded != nil {
		if tripID != "" {
			if idx, ok := loaded.TripByID[tripID]; ok {
				tIdx = idx
				tr = &loaded.Trips[idx]
			}
		}
		if tr == nil {
			targetLine := lineQ
			targetHeadsign := headsignQ
			if vehicle != nil {
				if targetLine == "" {
					targetLine, _ = vehicle.Properties["route"].(string)
				}
				if targetHeadsign == "" {
					targetHeadsign, _ = vehicle.Properties["headsign"].(string)
				}
			}
			if targetLine != "" {
				nowW := warsawNow()
				nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
				bestScore := -1
				for i := range loaded.Trips {
					cand := &loaded.Trips[i]
					if len(cand.Stops) < 2 {
						continue
					}
					rt := loaded.Routes[cand.RouteIdx]
					if !strings.EqualFold(strings.TrimSpace(rt.ShortName), strings.TrimSpace(targetLine)) {
						continue
					}
					score := 1
					if targetHeadsign != "" && (strings.EqualFold(cand.Headsign, targetHeadsign) || strings.Contains(strings.ToLower(cand.Headsign), strings.ToLower(targetHeadsign))) {
						score += 4
					}
					if nowSec >= cand.FirstSec && nowSec <= cand.LastSec {
						score += 2
					}
					if score > bestScore {
						bestScore = score
						tIdx = int32(i)
						tr = cand
						if score >= 7 {
							break
						}
					}
				}
			}
		}
	}

	if vehicle == nil && tr == nil {
		if loaded == nil {
			httpx.WriteError(w, http.StatusNotFound, "Rozkład GTFS dla tego operatora jest jeszcze ładowany.")
		} else {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono pojazdu ani kursu w dzisiejszym rozkładzie.")
		}
		return
	}

	var (
		routeName   = lineQ
		headsign    = headsignQ
		operator    = ""
		carrier     = ""
		vehicleKind = "Autobus"
		coords      [][]float64
		stopsOut    []map[string]any
	)

	if vehicle != nil {
		if v, _ := vehicle.Properties["route"].(string); v != "" {
			routeName = v
		}
		if v, _ := vehicle.Properties["headsign"].(string); v != "" {
			headsign = v
		}
		if v, _ := vehicle.Properties["operator"].(string); v != "" {
			operator = v
		}
		if v, _ := vehicle.Properties["carrier"].(string); v != "" {
			carrier = v
		}
		if v, _ := vehicle.Properties["vehicle_kind"].(string); v != "" {
			vehicleKind = v
		}
	}

	if tr != nil && loaded != nil {
		rt := loaded.Routes[tr.RouteIdx]
		if routeName == "" {
			routeName = rt.ShortName
		}
		if headsign == "" {
			headsign = tr.Headsign
		}
		if operator == "" {
			operator = rt.AgencyName
		}
		vehicleKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
		if tripID == "" {
			tripID = tr.ID
		}

		stopsOut = make([]map[string]any, 0, len(tr.Stops))
		for _, st := range tr.Stops {
			sp := loaded.Stops[st.StopIdx]
			stopsOut = append(stopsOut, map[string]any{
				"stop_id": sp.ID,
				"name":    sp.Name,
				"lon":     sp.Lon,
				"lat":     sp.Lat,
				"time":    formatGTFSClock(st.DepSec),
			})
		}

		if tr.ShapeIdx >= 0 && int(tr.ShapeIdx) < len(loaded.Shapes) && len(loaded.Shapes[tr.ShapeIdx]) >= 2 {
			pts := loaded.Shapes[tr.ShapeIdx]
			coords = make([][]float64, 0, len(pts))
			for _, pt := range pts {
				coords = append(coords, []float64{roundCoord5(float64(pt.Lon)), roundCoord5(float64(pt.Lat))})
			}
		} else {
			stopCoords := make([][]float64, 0, len(tr.Stops))
			for _, st := range tr.Stops {
				sp := loaded.Stops[st.StopIdx]
				stopCoords = append(stopCoords, []float64{roundCoord5(sp.Lon), roundCoord5(sp.Lat)})
			}
			coords = stopCoords
			if isRoadTransitKind(vehicleKind) && len(stopCoords) >= 2 {
				if roadCoords, ok := s.routeStopsAlongRoads(ctx, feedID+":"+tr.ID, stopCoords); ok {
					coords = roadCoords
				}
			}
		}

		// Compute virtual bus location if no live GPS was matched
		if vehicle == nil && len(tr.Stops) >= 2 {
			nowW := warsawNow()
			nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
			effNowSec := nowSec
			if nowSec < 4*3600 && tr.LastSec >= 86400 && nowSec+86400 >= tr.FirstSec-3600 {
				effNowSec = nowSec + 86400
			}
			effSec := effNowSec - delaySec
			if effSec >= tr.FirstSec && effSec <= tr.LastSec {
				if feat, ok := interpolateTripAt(loaded, tIdx, effNowSec, delaySec); ok {
					if vehicleCode != "" {
						feat.Properties["vehicle_code"] = vehicleCode
					}
					if c, m := s.enrichTransitVehicleMeta(feedID, vehicleCode, rt.ID); c != "" || m != "" {
						if c != "" {
							feat.Properties["carrier"] = c
							carrier = c
						}
						if m != "" {
							feat.Properties["vehicle_model"] = m
						}
					}
					vehicle = &feat
					vehicleStatus = "virtual"
					focusCoords = feat.Geometry.Coordinates
				}
			} else if effSec < tr.FirstSec {
				origin := loaded.Stops[tr.Stops[0].StopIdx]
				vehicleStatus = "not_started"
				focusCoords = []float64{roundCoord5(origin.Lon), roundCoord5(origin.Lat)}
				originStop = origin.Name
				departureTime = formatGTFSClock(tr.FirstSec + delaySec)
				startsInMin = int(math.Ceil(float64(tr.FirstSec-effSec) / 60.0))
			} else {
				term := loaded.Stops[tr.Stops[len(tr.Stops)-1].StopIdx]
				vehicleStatus = "finished"
				focusCoords = []float64{roundCoord5(term.Lon), roundCoord5(term.Lat)}
			}
		}
	}

	if carrier == "" {
		routeID := ""
		if tr != nil && loaded != nil {
			routeID = loaded.Routes[tr.RouteIdx].ID
		}
		if c, _ := s.enrichTransitVehicleMeta(feedID, vehicleCode, routeID); c != "" {
			carrier = c
		} else if tr != nil && loaded != nil && loaded.Routes[tr.RouteIdx].AgencyName != "" {
			carrier = loaded.Routes[tr.RouteIdx].AgencyName
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"feed_id":        feedID,
		"trip_id":        tripID,
		"route":          routeName,
		"headsign":       headsign,
		"operator":       operator,
		"carrier":        carrier,
		"vehicle_kind":   vehicleKind,
		"vehicle_code":   vehicleCode,
		"vehicle_status": vehicleStatus,
		"vehicle":        vehicle,
		"focus_coords":   focusCoords,
		"origin_stop":    originStop,
		"departure_time": departureTime,
		"starts_in_min":  startsInMin,
		"coordinates":    coords,
		"stops":          stopsOut,
	})
}
