package live

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

func (s *Service) fetchGdanskGPS(ctx context.Context) []GeoJSONFeature {
	if s.ztmGdanskGPSURL == "" {
		return nil
	}
	var resp ztmGdanskGPSResp
	if err := s.fetchJSON(ctx, s.ztmGdanskGPSURL, nil, &resp); err != nil {
		return nil
	}
	s.ensureGdanskFleetAsync()
	out := make([]GeoJSONFeature, 0, len(resp.Vehicles))
	for _, v := range resp.Vehicles {
		if !validLonLat(v.Lon, v.Lat) {
			continue
		}
		vKind := "Autobus"
		if rNum, err := strconv.Atoi(strings.TrimSpace(v.RouteShortName)); err == nil && rNum >= 1 && rNum <= 15 {
			vKind = "Tramwaj"
		}
		meta := s.lookupGdanskFleet(v.VehicleCode)
		props := map[string]any{
			"feed_id":           "gdansk",
			"trip_id":           strconv.Itoa(v.TripID),
			"operator":          "ZTM Gdańsk",
			"city":              "Gdańsk",
			"route":             v.RouteShortName,
			"headsign":          v.Headsign,
			"vehicle_code":      v.VehicleCode,
			"vehicle_kind":      vKind,
			"speed_kmh":         v.Speed,
			"heading":           v.Direction,
			"delay_sec":         v.Delay,
			"delay_label":       formatDelaySecPL(v.Delay),
			"data_source":       "gps",
			"data_source_label": "GPS na żywo",
			"source":            "Otwarty Gdańsk (ZTM GPS)",
		}
		if meta.Carrier != "" {
			props["carrier"] = meta.Carrier
		}
		if meta.Model != "" {
			props["vehicle_model"] = meta.Model
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   "gdansk:" + v.VehicleCode,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{v.Lon, v.Lat},
			},
			Properties: props,
		})
	}
	return out
}

func (s *Service) fetchGdyniaTripDelays(ctx context.Context) map[string]int32 {
	if s.gdyniaTUURL == "" {
		return nil
	}
	s.gdyniaTUMu.RLock()
	if s.gdyniaTUDelays != nil && time.Since(s.gdyniaTUAt) < 15*time.Second {
		cached := s.gdyniaTUDelays
		s.gdyniaTUMu.RUnlock()
		return cached
	}
	s.gdyniaTUMu.RUnlock()

	tCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	var resp struct {
		Entity []struct {
			TripUpdate struct {
				Trip struct {
					TripID string `json:"trip_id"`
				} `json:"trip"`
				StopTimeUpdate []struct {
					Arrival *struct {
						Delay int32 `json:"delay"`
					} `json:"arrival"`
					Departure *struct {
						Delay int32 `json:"delay"`
					} `json:"departure"`
				} `json:"stop_time_update"`
			} `json:"trip_update"`
		} `json:"entity"`
	}
	if err := s.fetchJSON(tCtx, s.gdyniaTUURL, nil, &resp); err != nil || len(resp.Entity) == 0 {
		return nil
	}
	out := make(map[string]int32, len(resp.Entity))
	for _, ent := range resp.Entity {
		tid := strings.TrimSpace(ent.TripUpdate.Trip.TripID)
		if tid == "" || len(ent.TripUpdate.StopTimeUpdate) == 0 {
			continue
		}
		stu := ent.TripUpdate.StopTimeUpdate[0]
		if stu.Departure != nil {
			out[tid] = stu.Departure.Delay
		} else if stu.Arrival != nil {
			out[tid] = stu.Arrival.Delay
		}
	}
	s.gdyniaTUMu.Lock()
	s.gdyniaTUDelays = out
	s.gdyniaTUAt = time.Now()
	s.gdyniaTUMu.Unlock()
	return out
}

func headingFromShapeNearPoint(pts []gtfsShapePt, lon, lat float64) (float64, bool) {
	if len(pts) < 2 {
		return 0, false
	}
	bestIdx := -1
	bestD2 := math.MaxFloat64
	for i, pt := range pts {
		dLon := float64(pt.Lon) - lon
		dLat := float64(pt.Lat) - lat
		d2 := dLon*dLon*0.378 + dLat*dLat
		if d2 < bestD2 {
			bestD2 = d2
			bestIdx = i
		}
	}
	if bestIdx < 0 || bestD2 > 0.0045*0.0045 {
		return 0, false
	}
	j := bestIdx + 1
	if j >= len(pts) {
		j = bestIdx
		bestIdx = j - 1
	}
	if math.Hypot(float64(pts[j].Lon-pts[bestIdx].Lon), float64(pts[j].Lat-pts[bestIdx].Lat)) < 1e-6 {
		return 0, false
	}
	return math.Round(bearingDeg(float64(pts[bestIdx].Lon), float64(pts[bestIdx].Lat), float64(pts[j].Lon), float64(pts[j].Lat))), true
}

func (s *Service) fetchGdyniaGPS(ctx context.Context) []GeoJSONFeature {
	if s.gdyniaVPURL == "" {
		return nil
	}
	s.ensureGdyniaFleetAsync()
	s.ensureGdyniaRoutesAsync()

	var resp struct {
		Entity []struct {
			ID      string `json:"id"`
			Vehicle struct {
				Trip struct {
					TripID  string `json:"trip_id"`
					RouteID string `json:"route_id"`
				} `json:"trip"`
				Position struct {
					Latitude  float64 `json:"latitude"`
					Longitude float64 `json:"longitude"`
					Bearing   float64 `json:"bearing"`
					Speed     float64 `json:"speed"`
				} `json:"position"`
				CurrentStopSequence int    `json:"current_stop_sequence"`
				StopID              string `json:"stop_id"`
				Vehicle             struct {
					ID    string `json:"id"`
					Label string `json:"label"`
				} `json:"vehicle"`
			} `json:"vehicle"`
		} `json:"entity"`
	}
	if err := s.fetchJSON(ctx, s.gdyniaVPURL, nil, &resp); err != nil || len(resp.Entity) == 0 {
		return nil
	}

	delayByTrip := s.fetchGdyniaTripDelays(ctx)
	loaded := s.gtfs.getLoaded("gdynia")
	out := make([]GeoJSONFeature, 0, len(resp.Entity))

	for _, ent := range resp.Entity {
		v := ent.Vehicle
		lat, lon := v.Position.Latitude, v.Position.Longitude
		if !validLonLat(lon, lat) {
			continue
		}
		vCode := strings.TrimSpace(v.Vehicle.Label)
		if vCode == "" {
			vCode = strings.TrimSpace(v.Vehicle.ID)
		}
		tripID := strings.TrimSpace(v.Trip.TripID)
		routeID := strings.TrimSpace(v.Trip.RouteID)
		stopID := strings.TrimSpace(v.StopID)

		routeName := ""
		headsign := ""
		vKind := "Autobus"
		if strings.HasPrefix(vCode, "3") && len(vCode) == 4 {
			vKind = "Trolejbus"
		}
		prevStop := ""
		nextStop := ""
		nextArrival := ""
		hdg := math.Round(v.Position.Bearing)

		var delaySec int32
		hasDelay := false
		if delayByTrip != nil && tripID != "" {
			delaySec, hasDelay = delayByTrip[tripID]
		}

		if loaded != nil {
			var tr *gtfsTrip
			if tripID != "" {
				if tIdx, ok := loaded.TripByID[tripID]; ok {
					tr = &loaded.Trips[tIdx]
				}
			}
			if tr != nil {
				headsign = tr.Headsign
				rt := loaded.Routes[tr.RouteIdx]
				if rt.ShortName != "" {
					routeName = rt.ShortName
				}
				vKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
				if strings.HasPrefix(vCode, "3") && len(vCode) == 4 {
					vKind = "Trolejbus"
				}
				// Locate current/next stop along the trip
				matchIdx := -1
				if stopID != "" {
					for i, st := range tr.Stops {
						if loaded.Stops[st.StopIdx].ID == stopID {
							matchIdx = i
							break
						}
					}
				}
				if matchIdx < 0 && v.CurrentStopSequence > 0 && v.CurrentStopSequence <= len(tr.Stops) {
					matchIdx = v.CurrentStopSequence - 1
				}
				if matchIdx >= 0 && matchIdx < len(tr.Stops) {
					stNext := tr.Stops[matchIdx]
					spNext := loaded.Stops[stNext.StopIdx]
					nextStop = spNext.Name
					nextArrival = formatGTFSClock(stNext.ArrSec + delaySec)
					if matchIdx > 0 {
						prevStop = loaded.Stops[tr.Stops[matchIdx-1].StopIdx].Name
					}
					if hdg == 0 {
						if tr.ShapeIdx >= 0 && int(tr.ShapeIdx) < len(loaded.Shapes) {
							if shHdg, ok := headingFromShapeNearPoint(loaded.Shapes[tr.ShapeIdx], lon, lat); ok {
								hdg = shHdg
							}
						}
						if hdg == 0 && math.Hypot(spNext.Lon-lon, spNext.Lat-lat) > 0.00015 {
							hdg = math.Round(bearingDeg(lon, lat, spNext.Lon, spNext.Lat))
						}
					}
				} else if hdg == 0 && tr.ShapeIdx >= 0 && int(tr.ShapeIdx) < len(loaded.Shapes) {
					if shHdg, ok := headingFromShapeNearPoint(loaded.Shapes[tr.ShapeIdx], lon, lat); ok {
						hdg = shHdg
					}
				}
			} else if routeID != "" {
				if rIdx, ok := loaded.RouteByID[routeID]; ok {
					rt := loaded.Routes[rIdx]
					routeName = rt.ShortName
					vKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
				}
			}
			if nextStop == "" && stopID != "" {
				if sIdx, ok := loaded.StopByID[stopID]; ok {
					nextStop = loaded.Stops[sIdx].Name
				}
			}
		}

		if routeName == "" && routeID != "" {
			if info, ok := s.lookupGdyniaRouteInfo(routeID); ok && info.ShortName != "" {
				routeName = info.ShortName
			} else {
				routeName = routeID
			}
		}

		meta := s.lookupGdyniaFleet(vCode)
		delayLabel := "GPS na żywo"
		if hasDelay {
			delayLabel = formatDelaySecPL(int(delaySec))
		}
		featID := "gdynia:" + vCode
		if vCode == "" {
			featID = "gdynia:" + tripID
		}
		props := map[string]any{
			"feed_id":           "gdynia",
			"trip_id":           tripID,
			"operator":          "ZKM Gdynia",
			"city":              "Gdynia / Sopot / Okolice",
			"route":             routeName,
			"headsign":          headsign,
			"vehicle_code":      vCode,
			"vehicle_kind":      vKind,
			"speed_kmh":         math.Round(v.Position.Speed*3.6*10) / 10,
			"heading":           hdg,
			"prev_stop":         prevStop,
			"next_stop":         nextStop,
			"next_arrival":      nextArrival,
			"delay_sec":         delaySec,
			"delay_label":       delayLabel,
			"data_source":       "gps",
			"data_source_label": "GPS na żywo",
			"source":            "ZDiZ / ZKM Gdynia (GPS na żywo)",
		}
		if meta.Carrier != "" {
			props["carrier"] = meta.Carrier
		}
		if meta.Model != "" {
			props["vehicle_model"] = meta.Model
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   featID,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{roundCoord5(lon), roundCoord5(lat)},
			},
			Properties: props,
		})
	}
	return out
}
