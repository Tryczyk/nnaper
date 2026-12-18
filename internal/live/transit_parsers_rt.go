package live

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
)

func (s *Service) fetchSzczecinGPS(ctx context.Context) []GeoJSONFeature {
	if s.szczecinVehURL == "" {
		return nil
	}
	var resp szczecinVehiclesResp
	if err := s.fetchJSON(ctx, s.szczecinVehURL, nil, &resp); err != nil {
		return nil
	}
	out := make([]GeoJSONFeature, 0, len(resp.Data))
	for _, v := range resp.Data {
		if !validLonLat(v.Lon, v.Lat) {
			continue
		}
		vKind := "Autobus"
		if strings.EqualFold(v.VehicleType, "tram") {
			vKind = "Tramwaj"
		}
		// In ZDiTM Szczecin punctuality < 0 means delayed by abs(punctuality) minutes
		delaySec := -v.Punctuality * 60
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   "szczecin:" + v.VehicleNumber,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{v.Lon, v.Lat},
			},
			Properties: map[string]any{
				"feed_id":           "szczecin",
				"operator":          "ZDiTM Szczecin",
				"carrier":           strings.TrimSpace(v.VehicleOperator),
				"city":              "Szczecin",
				"route":             v.LineNumber,
				"headsign":          v.Direction,
				"vehicle_code":      v.VehicleNumber,
				"vehicle_model":     v.VehicleModel,
				"vehicle_kind":      vKind,
				"speed_kmh":         v.Velocity,
				"heading":           v.Bearing,
				"prev_stop":         v.PreviousStop,
				"next_stop":         v.NextStop,
				"delay_sec":         delaySec,
				"delay_label":       formatDelaySecPL(delaySec),
				"data_source":       "gps",
				"data_source_label": "GPS na żywo",
				"source":            "ZDiTM Szczecin (API v1 GPS)",
			},
		})
	}
	return out
}

func (s *Service) fetchGTFSRTVehicles(ctx context.Context, rawURL, feedID, operator, city, defaultKind string) []GeoJSONFeature {
	if rawURL == "" {
		return nil
	}
	raw, err := s.fetchBinary(ctx, rawURL, 4<<20)
	if err != nil {
		return nil
	}
	vehs, _, err := decodeGTFSRTFeed(raw)
	if err != nil || len(vehs) == 0 {
		return nil
	}

	// Enrich route short name & headsign from loaded GTFS schedule if available
	loaded := s.gtfs.getLoaded(feedID)
	out := make([]GeoJSONFeature, 0, len(vehs))
	for _, v := range vehs {
		if !validLonLat(v.Lon, v.Lat) {
			continue
		}
		routeName := v.RouteID
		headsign := ""
		vKind := defaultKind
		carrier := ""
		if feedID == "krakow_t" || feedID == "krakow_a" {
			carrier = "MPK Kraków"
		} else if feedID == "krakow_m" {
			carrier = "Mobilis"
		}
		if loaded != nil {
			if tIdx, ok := loaded.TripByID[v.TripID]; ok {
				tr := loaded.Trips[tIdx]
				headsign = tr.Headsign
				rt := loaded.Routes[tr.RouteIdx]
				if rt.ShortName != "" {
					routeName = rt.ShortName
				}
				if carrier == "" && rt.AgencyName != "" && !strings.EqualFold(rt.AgencyName, operator) {
					carrier = rt.AgencyName
				}
				vKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
			} else if rIdx, ok := loaded.RouteByID[v.RouteID]; ok {
				rt := loaded.Routes[rIdx]
				if rt.ShortName != "" {
					routeName = rt.ShortName
				}
				if carrier == "" && rt.AgencyName != "" && !strings.EqualFold(rt.AgencyName, operator) {
					carrier = rt.AgencyName
				}
				vKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
			}
		}
		if routeName == "" {
			if parts := strings.Split(v.VehicleLabel, " "); len(parts) > 0 && parts[0] != "" {
				routeName = parts[0]
			}
		}
		if vKind == "" {
			if rNum, err := strconv.Atoi(strings.TrimSpace(routeName)); err == nil && rNum >= 1 && rNum <= 39 {
				vKind = "Tramwaj"
			} else {
				vKind = "Autobus"
			}
		}
		vCode := v.VehicleLabel
		if vCode == "" {
			vCode = v.VehicleID
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   fmt.Sprintf("%s:%s", feedID, v.EntityID),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{math.Round(v.Lon*1e5) / 1e5, math.Round(v.Lat*1e5) / 1e5},
			},
			Properties: map[string]any{
				"feed_id":           feedID,
				"trip_id":           v.TripID,
				"operator":          operator,
				"carrier":           carrier,
				"city":              city,
				"route":             routeName,
				"headsign":          headsign,
				"vehicle_code":      vCode,
				"vehicle_kind":      vKind,
				"speed_kmh":         math.Round(v.SpeedMS*3.6*10) / 10,
				"heading":           math.Round(v.Bearing),
				"delay_label":       "GPS na żywo",
				"data_source":       "gps",
				"data_source_label": "GPS na żywo",
				"source":            operator + " (GTFS-RT GPS)",
			},
		})
	}
	return out
}

func (s *Service) fetchLiveVehiclesForFeed(ctx context.Context, feedID string) []GeoJSONFeature {
	switch feedID {
	case "gdansk":
		return s.fetchGdanskGPS(ctx)
	case "gdynia":
		return s.fetchGdyniaGPS(ctx)
	case "szczecin":
		return s.fetchSzczecinGPS(ctx)
	case "poznan":
		return s.fetchGTFSRTVehicles(ctx, s.poznanRTURL, "poznan", "ZTM Poznań", "Poznań", "")
	case "torun":
		return s.fetchGTFSRTVehicles(ctx, s.torunRTURL, "torun", "MZK Toruń", "Toruń", "")
	case "legnica":
		return s.fetchGTFSRTVehicles(ctx, s.legnicaRTURL, "legnica", "MPK Legnica", "Legnica", "Autobus")
	case "krakow_t":
		return s.fetchGTFSRTVehicles(ctx, s.krakowRTTramsURL, "krakow_t", "ZTP Kraków (MPK)", "Kraków", "Tramwaj")
	case "krakow_a":
		return s.fetchGTFSRTVehicles(ctx, s.krakowRTBusesURL, "krakow_a", "ZTP Kraków (MPK)", "Kraków", "Autobus")
	case "krakow_m":
		return s.fetchGTFSRTVehicles(ctx, s.krakowRTMobURL, "krakow_m", "ZTP Kraków (Mobilis)", "Kraków", "Autobus")
	default:
		return nil
	}
}

func (s *Service) fetchKrakowTripDelays(ctx context.Context, feedID string) map[string]int32 {
	var rawURL string
	if feedID == "krakow_t" {
		rawURL = s.krakowTUTramsURL
	} else if feedID == "krakow_a" {
		rawURL = s.krakowTUBusesURL
	}
	if rawURL == "" {
		return nil
	}
	data, err := s.fetchBinary(ctx, rawURL, 4<<20)
	if err != nil {
		return nil
	}
	_, updates, err := decodeGTFSRTFeed(data)
	if err != nil {
		return nil
	}
	delays := make(map[string]int32, len(updates))
	for _, u := range updates {
		if u.HasDelay {
			delays[u.TripID] = u.DelaySec
		}
	}
	return delays
}
