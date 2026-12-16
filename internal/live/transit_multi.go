package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultSzczecinVehURL    = "https://www.zditm.szczecin.pl/api/v1/vehicles"
	defaultSzczecinStopsURL  = "https://www.zditm.szczecin.pl/api/v1/stops"
	defaultSzczecinDepBase   = "https://www.zditm.szczecin.pl/api/v1/displays"
	defaultGdanskStopsURL    = "https://ckan.multimediagdansk.pl/dataset/c24aa637-3619-4dc2-a171-a23eec8f2172/resource/4c4025f0-01bf-41f7-a39f-d156d201b82b/download/stops.json"
	defaultGdanskDepBase     = "https://ckan2.multimediagdansk.pl/departures"
	defaultGdyniaStopsURL    = "http://api.zdiz.gdynia.pl/pt/stops"
	defaultGdyniaDelaysBase  = "https://api.zdiz.gdynia.pl/pt/delays"
	defaultPoznanRTURL       = "https://www.ztm.poznan.pl/pl/dla-deweloperow/getGtfsRtFile?file=vehicle_positions.pb"
	defaultKrakowRTTramsURL  = "https://gtfs.ztp.krakow.pl/VehiclePositions_T.pb"
	defaultKrakowRTBusesURL  = "https://gtfs.ztp.krakow.pl/VehiclePositions_A.pb"
	defaultKrakowRTMobURL    = "https://gtfs.ztp.krakow.pl/VehiclePositions_M.pb"
	defaultKrakowTUTramsURL  = "https://gtfs.ztp.krakow.pl/TripUpdates_T.pb"
	defaultKrakowTUBusesURL  = "https://gtfs.ztp.krakow.pl/TripUpdates_A.pb"
	defaultTorunRTURL        = "https://gtfs.um.torun.pl/gtfs-rt/vehicle-positions.pb"
	defaultLegnicaRTURL      = "https://gtfs.legnica.eu/realtime/vehicle_positions_RG.bin"
	maxTransitResponse       = 2500
	maxTransitStopsResponse  = 900
)

var (
	bboxGdansk   = BBox{18.30, 54.20, 19.00, 54.52}
	bboxGdynia   = BBox{18.18, 54.32, 18.62, 54.65}
	bboxSzczecin = BBox{14.30, 53.28, 14.85, 53.60}
	bboxPoznan   = BBox{16.45, 52.14, 17.30, 52.60}
	bboxKrakow   = BBox{19.55, 49.85, 20.38, 50.25}
	bboxTorun    = BBox{18.46, 52.92, 18.92, 53.14}
	bboxLegnica  = BBox{16.05, 51.14, 16.30, 51.28}
)

type ztmGdanskGPSResp struct {
	LastUpdate string `json:"lastUpdate"`
	Vehicles   []struct {
		RouteShortName string  `json:"routeShortName"`
		Headsign       string  `json:"headsign"`
		VehicleCode    string  `json:"vehicleCode"`
		TripID         int     `json:"tripId"`
		Speed          float64 `json:"speed"`
		Delay          int     `json:"delay"`
		Lat            float64 `json:"lat"`
		Lon            float64 `json:"lon"`
		Direction      float64 `json:"direction"`
	} `json:"vehicles"`
}

type szczecinVehiclesResp struct {
	Data []struct {
		LineNumber      string  `json:"line_number"`
		VehicleType     string  `json:"vehicle_type"`
		VehicleNumber   string  `json:"vehicle_number"`
		VehicleModel    string  `json:"vehicle_model"`
		VehicleOperator string  `json:"vehicle_operator"`
		LowFloor        bool    `json:"vehicle_low_floor"`
		Direction       string  `json:"direction"`
		PreviousStop    string  `json:"previous_stop"`
		NextStop        string  `json:"next_stop"`
		Lat             float64 `json:"latitude"`
		Lon             float64 `json:"longitude"`
		Bearing         float64 `json:"bearing"`
		Velocity        float64 `json:"velocity"`
		Punctuality     int     `json:"punctuality"` // minutes (- = delayed, + = early in ZDiTM)
	} `json:"data"`
}

type simpleStopEntry struct {
	FeedID string
	StopID string
	Code   string
	Name   string
	City   string
	Lat    float64
	Lon    float64
	IsRail bool
}

func (s *Service) fetchBinary(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func formatDelaySecPL(delaySec int) string {
	if delaySec >= 60 {
		return fmt.Sprintf("+%d min opóźnienia", delaySec/60)
	}
	if delaySec <= -60 {
		return fmt.Sprintf("%d min przed czasem", delaySec/60)
	}
	return "Punktualnie"
}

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
					Arrival   *struct{ Delay int32 `json:"delay"` } `json:"arrival"`
					Departure *struct{ Delay int32 `json:"delay"` } `json:"departure"`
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

func matchesKindFilter(vehicleKind, filter string) bool {
	if filter == "" || filter == "all" {
		return true
	}
	vk := strings.ToLower(vehicleKind)
	switch filter {
	case "rail":
		return vk == "pociąg"
	case "urban":
		return vk != "pociąg"
	case "bus":
		return vk == "autobus" || vk == "trolejbus" || strings.Contains(vk, "autokar") || strings.Contains(vk, "pks")
	case "coach":
		return strings.Contains(vk, "autokar") || strings.Contains(vk, "pks")
	case "tram":
		return vk == "tramwaj"
	case "metro":
		return vk == "metro"
	default:
		return true
	}
}

// HandleTransit serves nationwide Polish live public transport & PKP rail vehicles:
// - Live GPS feeds (Gdańsk ZTM, Szczecin ZDiTM, Kraków ZTP GTFS-RT, Poznań ZTM GTFS-RT)
// - Live GTFS schedule-interpolated vehicles (PKP Intercity/Polregio/SKM/KM/Regionalne + Warsaw, GZM, Bydgoszcz, Toruń, Lublin, Rzeszów, Kielce, Radom, Elbląg, Wejherowo, Gorzów, Białystok, WKD, Koleje Śląskie)
func (s *Service) HandleTransit(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 18.2, MinLat: 54.2, MaxLon: 19.1, MaxLat: 54.6,
	})
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))         // all | gps | schedule
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))         // all | rail | urban | bus | tram | metro
	operator := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("operator"))) // all | gdansk | warsaw | krakow | poznan | szczecin | gzm | polish_trains ...
	lineQ := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("line")))

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	type gpsPt struct {
		lon float64
		lat float64
	}
	var (
		wg            sync.WaitGroup
		mu            sync.Mutex
		allFeatures   = make([]GeoJSONFeature, 0, 512)
		seenGPSTrips  = make(map[string]bool)
		gpsByFeedLine = make(map[string][]gpsPt)
		loadingFeeds  []string
		loadedFeeds   []string
		gpsCount      int
		scheduleCount int
		railCount     int
		urbanCount    int
	)

	recordGPS := func(fid string, f GeoJSONFeature) {
		allFeatures = append(allFeatures, f)
		if tid, _ := f.Properties["trip_id"].(string); tid != "" {
			seenGPSTrips[fid+":"+tid] = true
		}
		if rt, _ := f.Properties["route"].(string); rt != "" && len(f.Geometry.Coordinates) >= 2 {
			key := fid + ":" + strings.ToUpper(strings.TrimSpace(rt))
			gpsByFeedLine[key] = append(gpsByFeedLine[key], gpsPt{
				lon: f.Geometry.Coordinates[0],
				lat: f.Geometry.Coordinates[1],
			})
		}
	}

	allowGPS := mode != "schedule" && kind != "rail"
	allowSchedule := mode != "gps"

	wantOp := func(id string) bool {
		if operator == "" || operator == "all" {
			return true
		}
		return id == operator || strings.HasPrefix(id, operator)
	}

	// 1. Fetch live GPS feeds intersecting viewport in parallel (7 Polish cities)
	if allowGPS {
		if bboxIntersects(bbox, bboxGdansk) && wantOp("gdansk") {
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchGdanskGPS(ctx)
				mu.Lock()
				for _, f := range list {
					recordGPS("gdansk", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxGdynia) && wantOp("gdynia") {
			s.gtfs.triggerLoadAsync("gdynia")
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchGdyniaGPS(ctx)
				mu.Lock()
				for _, f := range list {
					recordGPS("gdynia", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxSzczecin) && wantOp("szczecin") {
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchSzczecinGPS(ctx)
				mu.Lock()
				for _, f := range list {
					recordGPS("szczecin", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxPoznan) && wantOp("poznan") {
			s.gtfs.triggerLoadAsync("poznan")
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchGTFSRTVehicles(ctx, s.poznanRTURL, "poznan", "ZTM Poznań", "Poznań", "")
				mu.Lock()
				for _, f := range list {
					recordGPS("poznan", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxTorun) && wantOp("torun") {
			s.gtfs.triggerLoadAsync("torun")
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchGTFSRTVehicles(ctx, s.torunRTURL, "torun", "MZK Toruń", "Toruń", "")
				mu.Lock()
				for _, f := range list {
					recordGPS("torun", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxLegnica) && wantOp("legnica") {
			s.gtfs.triggerLoadAsync("legnica")
			wg.Add(1)
			go func() {
				defer wg.Done()
				list := s.fetchGTFSRTVehicles(ctx, s.legnicaRTURL, "legnica", "MPK Legnica", "Legnica", "Autobus")
				mu.Lock()
				for _, f := range list {
					recordGPS("legnica", f)
				}
				mu.Unlock()
			}()
		}
		if bboxIntersects(bbox, bboxKrakow) && wantOp("krakow") {
			s.gtfs.triggerLoadAsync("krakow_t")
			s.gtfs.triggerLoadAsync("krakow_a")
			s.gtfs.triggerLoadAsync("krakow_m")
			for _, stream := range []struct {
				url, fid, op, defKind string
			}{
				{s.krakowRTTramsURL, "krakow_t", "ZTP Kraków (MPK)", "Tramwaj"},
				{s.krakowRTBusesURL, "krakow_a", "ZTP Kraków (MPK)", "Autobus"},
				{s.krakowRTMobURL, "krakow_m", "ZTP Kraków (Mobilis)", "Autobus"},
			} {
				st := stream
				wg.Add(1)
				go func() {
					defer wg.Done()
					list := s.fetchGTFSRTVehicles(ctx, st.url, st.fid, st.op, "Kraków", st.defKind)
					mu.Lock()
					for _, f := range list {
						recordGPS(st.fid, f)
					}
					mu.Unlock()
				}()
			}
		}
	}

	wg.Wait()

	// 2. Schedule-interpolated GTFS vehicles (PKP trains + FlixBus/PKS + ALL cities,
	// including non-GPS vehicles in cities that also have partial live GPS!)
	if allowSchedule {
		nowW := warsawNow()
		nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
		feedIDs := s.gtfs.matchingFeedIDs(bbox, kind, operator)

		for _, fid := range feedIDs {
			loaded := s.gtfs.getLoaded(fid)
			if loaded == nil {
				s.gtfs.triggerLoadAsync(fid)
				loadingFeeds = append(loadingFeeds, fid)
				continue
			}
			loadedFeeds = append(loadedFeeds, fid)
			for tIdx := range loaded.Trips {
				tr := loaded.Trips[tIdx]
				if len(tr.Stops) < 2 {
					continue
				}
				effNowSec := nowSec
				if nowSec < tr.FirstSec || nowSec > tr.LastSec {
					if nowSec < 4*3600 && tr.LastSec >= 86400 && nowSec+86400 >= tr.FirstSec && nowSec+86400 <= tr.LastSec {
						effNowSec = nowSec + 86400
					} else {
						continue
					}
				}
				if mode != "schedule" && seenGPSTrips[fid+":"+tr.ID] {
					continue
				}
				feat, ok := interpolateTripAt(loaded, int32(tIdx), effNowSec, 0)
				if !ok {
					continue
				}
				// Spatial same-route deduplication against live GPS (prevents double markers
				// when GPS trip_id format differs from GTFS, while keeping ALL non-GPS trips visible!)
				if mode != "schedule" && len(feat.Geometry.Coordinates) >= 2 {
					rt, _ := feat.Properties["route"].(string)
					if nearList := gpsByFeedLine[fid+":"+strings.ToUpper(strings.TrimSpace(rt))]; len(nearList) > 0 {
						fLon, fLat := feat.Geometry.Coordinates[0], feat.Geometry.Coordinates[1]
						dup := false
						for _, gp := range nearList {
							if math.Abs(gp.lat-fLat) < 0.012 && math.Abs(gp.lon-fLon) < 0.018 &&
								haversineKmGo(fLat, fLon, gp.lat, gp.lon) < 0.9 {
								dup = true
								break
							}
						}
						if dup {
							continue
						}
					}
				}
				if fid == "gdynia" {
					if info, ok := s.lookupGdyniaRouteInfo(loaded.Routes[tr.RouteIdx].ID); ok {
						if fb := gdyniaFallbackCarrierByAgency(info.AgencyID); fb != "" {
							feat.Properties["carrier"] = fb
						}
					}
				}
				allFeatures = append(allFeatures, feat)
			}
		}
	}

	// 3. Apply bbox, kind, and line filters cleanly
	filtered := make([]GeoJSONFeature, 0, len(allFeatures))
	for _, f := range allFeatures {
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		if !bbox.Contains(f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]) {
			continue
		}
		vk, _ := f.Properties["vehicle_kind"].(string)
		if !matchesKindFilter(vk, kind) {
			continue
		}
		if lineQ != "" {
			rt, _ := f.Properties["route"].(string)
			hs, _ := f.Properties["headsign"].(string)
			op, _ := f.Properties["operator"].(string)
			car, _ := f.Properties["carrier"].(string)
			vc, _ := f.Properties["vehicle_code"].(string)
			if !strings.Contains(strings.ToLower(rt), lineQ) &&
				!strings.Contains(strings.ToLower(hs), lineQ) &&
				!strings.Contains(strings.ToLower(op), lineQ) &&
				!strings.Contains(strings.ToLower(car), lineQ) &&
				!strings.Contains(strings.ToLower(vc), lineQ) {
				continue
			}
		}
		if ds, _ := f.Properties["data_source"].(string); ds == "gps" {
			gpsCount++
		} else {
			scheduleCount++
		}
		if strings.EqualFold(vk, "Pociąg") {
			railCount++
		} else {
			urbanCount++
		}
		filtered = append(filtered, f)
		if len(filtered) >= maxTransitResponse {
			break
		}
	}

	resp := map[string]any{
		"type":           "FeatureCollection",
		"source":         "Polska Komunikacja & PKP (GPS + GTFS)",
		"updated_at":     time.Now().UTC().Format(time.RFC3339),
		"count":          len(filtered),
		"gps_count":      gpsCount,
		"schedule_count": scheduleCount,
		"rail_count":     railCount,
		"urban_count":    urbanCount,
		"loading_feeds":  loadingFeeds,
		"loaded_feeds":   loadedFeeds,
		"features":       filtered,
	}
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Service) ensureQuickCityStops(ctx context.Context, city string) []simpleStopEntry {
	s.quickStopsMu.RLock()
	if list, ok := s.quickStops[city]; ok && time.Since(s.quickStopsAt[city]) < 12*time.Hour {
		s.quickStopsMu.RUnlock()
		return list
	}
	s.quickStopsMu.RUnlock()

	var parsed []simpleStopEntry
	switch city {
	case "gdansk":
		if s.gdanskStopsURL == "" {
			return nil
		}
		var raw map[string]struct {
			Stops []struct {
				StopID   int     `json:"stopId"`
				StopCode string  `json:"stopCode"`
				StopName string  `json:"stopName"`
				StopDesc string  `json:"stopDesc"`
				Lat      float64 `json:"stopLat"`
				Lon      float64 `json:"stopLon"`
			} `json:"stops"`
		}
		if err := s.fetchJSON(ctx, s.gdanskStopsURL, nil, &raw); err == nil {
			for _, day := range raw {
				for _, st := range day.Stops {
					if !validLonLat(st.Lon, st.Lat) {
						continue
					}
					name := strings.TrimSpace(st.StopDesc)
					if name == "" {
						name = strings.TrimSpace(st.StopName)
					}
					if name == "" {
						continue
					}
					parsed = append(parsed, simpleStopEntry{
						FeedID: "gdansk",
						StopID: strconv.Itoa(st.StopID),
						Code:   st.StopCode,
						Name:   name,
						City:   "Gdańsk (ZTM)",
						Lat:    st.Lat,
						Lon:    st.Lon,
					})
				}
				break
			}
		}
	case "szczecin":
		if s.szczecinStopsURL == "" {
			return nil
		}
		var raw struct {
			Data []struct {
				ID     int     `json:"id"`
				Number string  `json:"number"`
				Name   string  `json:"name"`
				Lat    float64 `json:"latitude"`
				Lon    float64 `json:"longitude"`
			} `json:"data"`
		}
		if err := s.fetchJSON(ctx, s.szczecinStopsURL, nil, &raw); err == nil {
			for _, st := range raw.Data {
				if !validLonLat(st.Lon, st.Lat) || st.Name == "" {
					continue
				}
				parsed = append(parsed, simpleStopEntry{
					FeedID: "szczecin",
					StopID: strconv.Itoa(st.ID),
					Code:   st.Number,
					Name:   st.Name,
					City:   "Szczecin (ZDiTM)",
					Lat:    st.Lat,
					Lon:    st.Lon,
				})
			}
		}
	case "gdynia":
		if s.gdyniaStopsURL == "" {
			return nil
		}
		var raw []struct {
			StopID   int    `json:"stopId"`
			StopCode string `json:"stopCode"`
			StopName string `json:"stopName"`
			LatStr   string `json:"stopLat"`
			LonStr   string `json:"stopLon"`
		}
		if err := s.fetchJSON(ctx, s.gdyniaStopsURL, nil, &raw); err == nil {
			for _, st := range raw {
				lat, err1 := strconv.ParseFloat(st.LatStr, 64)
				lon, err2 := strconv.ParseFloat(st.LonStr, 64)
				if err1 != nil || err2 != nil || !validLonLat(lon, lat) || st.StopName == "" {
					continue
				}
				parsed = append(parsed, simpleStopEntry{
					FeedID: "gdynia",
					StopID: strconv.Itoa(st.StopID),
					Code:   st.StopCode,
					Name:   st.StopName,
					City:   "Gdynia (ZKM)",
					Lat:    lat,
					Lon:    lon,
				})
			}
		}
	}

	if len(parsed) > 0 {
		s.quickStopsMu.Lock()
		s.quickStops[city] = parsed
		s.quickStopsAt[city] = time.Now()
		s.quickStopsMu.Unlock()
	}
	return parsed
}

// HandleTransitStops serves railway stations (PKP) and public transit stops across Poland.
func (s *Service) HandleTransitStops(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 18.2, MinLat: 54.2, MaxLon: 19.1, MaxLat: 54.6,
	})
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind"))) // all | rail | urban
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	span := math.Max(bbox.MaxLon-bbox.MinLon, bbox.MaxLat-bbox.MinLat)

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// Always trigger polish_trains for nationwide railway stations
	if kind != "urban" {
		s.gtfs.triggerLoadAsync("polish_trains")
	}
	if kind != "rail" {
		for _, fid := range s.gtfs.matchingFeedIDs(bbox, "urban", "all") {
			s.gtfs.triggerLoadAsync(fid)
		}
	}

	features := make([]GeoJSONFeature, 0, 256)
	seen := make(map[string]bool)

	addStop := func(feedID, stopID, code, name, city string, lon, lat float64, isRail bool) bool {
		if q == "" {
			if !bbox.Contains(lon, lat) {
				return false
			}
			// On wide national zoom, show railway stations only so the map stays clean
			if span > 0.7 && !isRail {
				return false
			}
		} else {
			if !strings.Contains(strings.ToLower(name), q) && !strings.Contains(strings.ToLower(code), q) {
				return false
			}
		}
		if kind == "rail" && !isRail {
			return false
		}
		if kind == "urban" && isRail {
			return false
		}
		key := fmt.Sprintf("%s:%s", feedID, stopID)
		if seen[key] {
			return false
		}
		seen[key] = true
		stopType := "Przystanek"
		if isRail {
			stopType = "Dworzec / Stacja PKP"
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   key,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5},
			},
			Properties: map[string]any{
				"feed_id":   feedID,
				"stop_id":   stopID,
				"stop_code": code,
				"name":      name,
				"city":      city,
				"is_rail":   isRail,
				"stop_type": stopType,
				"has_live":  feedID == "gdansk" || feedID == "szczecin" || feedID == "krakow_t" || feedID == "krakow_a",
			},
		})
		return len(features) >= maxTransitStopsResponse
	}

	// 1. Railway stations first (all Polish rail feeds)
	if kind != "urban" {
		for _, fid := range []string{"polish_trains", "skm_trojmiasto", "wkd", "koleje_slaskie", "koleje_dolnoslaskie", "koleje_malopolskie"} {
			if loaded := s.gtfs.getLoaded(fid); loaded != nil {
				for idx, st := range loaded.Stops {
					if st.ParentStation != "" {
						if _, hasParent := loaded.StopByID[st.ParentStation]; hasParent {
							continue
						}
					}
					if len(loaded.StopDepartures[int32(idx)]) == 0 {
						continue
					}
					if addStop(fid, st.ID, st.Code, st.Name, loaded.Spec.City, st.Lon, st.Lat, true) {
						goto doneStops
					}
				}
			}
		}
	}

	// 2. Quick JSON city stops (instant fallback before GTFS schedule loads)
	if kind != "rail" && (span <= 0.7 || q != "") {
		if bboxIntersects(bbox, bboxGdansk) && s.gtfs.getLoaded("gdansk") == nil {
			for _, st := range s.ensureQuickCityStops(ctx, "gdansk") {
				if addStop(st.FeedID, st.StopID, st.Code, st.Name, st.City, st.Lon, st.Lat, false) {
					goto doneStops
				}
			}
		}
		if bboxIntersects(bbox, bboxSzczecin) && s.gtfs.getLoaded("szczecin") == nil {
			for _, st := range s.ensureQuickCityStops(ctx, "szczecin") {
				if addStop(st.FeedID, st.StopID, st.Code, st.Name, st.City, st.Lon, st.Lat, false) {
					goto doneStops
				}
			}
		}
		if bboxIntersects(bbox, bboxGdynia) && s.gtfs.getLoaded("gdynia") == nil {
			for _, st := range s.ensureQuickCityStops(ctx, "gdynia") {
				if addStop(st.FeedID, st.StopID, st.Code, st.Name, st.City, st.Lon, st.Lat, false) {
					goto doneStops
				}
			}
		}
	}

	// 3. All loaded urban & regional/PKS/coach GTFS feeds (only stops with real departures today!)
	if kind != "rail" && (span <= 0.7 || q != "") {
		s.gtfs.mu.RLock()
		loadedCopy := make([]*gtfsLoadedFeed, 0, len(s.gtfs.feeds))
		for _, lf := range s.gtfs.feeds {
			if lf.Spec.Kind == "urban" || lf.Spec.Kind == "coach" {
				loadedCopy = append(loadedCopy, lf)
			}
		}
		s.gtfs.mu.RUnlock()

		for _, lf := range loadedCopy {
			for idx, st := range lf.Stops {
				if st.ParentStation != "" {
					if _, hasParent := lf.StopByID[st.ParentStation]; hasParent {
						continue
					}
				}
				if len(lf.StopDepartures[int32(idx)]) == 0 {
					continue
				}
				if addStop(lf.Spec.ID, st.ID, st.Code, st.Name, lf.Spec.City, st.Lon, st.Lat, st.IsRail) {
					goto doneStops
				}
			}
		}
	}

doneStops:
	resp := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Przystanki i Dworce PKP (GTFS + Open Data)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	httpx.WriteJSON(w, http.StatusOK, resp)
}

type departureRow struct {
	Line           string `json:"line"`
	Headsign       string `json:"headsign"`
	VehicleKind    string `json:"vehicle_kind"`
	ScheduledTime  string `json:"scheduled_time"`
	EstimatedTime  string `json:"estimated_time"`
	InMinutes      int    `json:"in_minutes"`
	DelayMin       int    `json:"delay_min"`
	DelaySec       int    `json:"delay_sec,omitempty"`
	IsRealtime     bool   `json:"is_realtime"`
	TripID         string `json:"trip_id,omitempty"`
	FeedID         string `json:"feed_id"`
	VehicleCode    string `json:"vehicle_code,omitempty"`
	VehicleService string `json:"vehicle_service,omitempty"`
	Carrier        string `json:"carrier,omitempty"`
	estSortSec     int32
}

func parseJSONCode(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, `"`)
	s = strings.TrimSpace(s)
	if s == "" || s == "null" || s == "0" {
		return ""
	}
	return s
}

type gdyniaDelayInfo struct {
	DelaySec    int32
	IsRealtime  bool
	VehicleCode string
}

func (s *Service) fetchGdyniaStopDelays(ctx context.Context, stopID string) map[string]gdyniaDelayInfo {
	if s.gdyniaDelaysBase == "" || stopID == "" {
		return nil
	}
	var resp struct {
		Delay []struct {
			DelayInSeconds  int             `json:"delayInSeconds"`
			EstimatedTime   string          `json:"estimatedTime"`
			TheoreticalTime string          `json:"theoreticalTime"`
			Status          string          `json:"status"`
			RouteID         int             `json:"routeId"`
			TripID          int             `json:"tripId"`
			VehicleCode     json.RawMessage `json:"vehicleCode"`
		} `json:"delay"`
	}
	u := fmt.Sprintf("%s?stopId=%s", s.gdyniaDelaysBase, url.QueryEscape(stopID))
	if err := s.fetchJSON(ctx, u, nil, &resp); err != nil || len(resp.Delay) == 0 {
		return nil
	}
	out := make(map[string]gdyniaDelayInfo, len(resp.Delay)*2)
	for _, d := range resp.Delay {
		info := gdyniaDelayInfo{
			DelaySec:    int32(d.DelayInSeconds),
			IsRealtime:  strings.EqualFold(d.Status, "REALTIME"),
			VehicleCode: parseJSONCode(d.VehicleCode),
		}
		theo := strings.TrimSpace(d.TheoreticalTime)
		if theo == "" {
			continue
		}
		kExact := fmt.Sprintf("%d_%d_%s", d.RouteID, d.TripID, theo)
		out[kExact] = info
		kFallback := fmt.Sprintf("%d_%s", d.RouteID, theo)
		if _, exists := out[kFallback]; !exists {
			out[kFallback] = info
		}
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

// HandleTransitDepartures serves live LED departure boards for any Polish stop or PKP station.
func (s *Service) HandleTransitDepartures(w http.ResponseWriter, r *http.Request) {
	feedID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("feed")))
	stopID := strings.TrimSpace(r.URL.Query().Get("stop_id"))
	stopCode := strings.TrimSpace(r.URL.Query().Get("stop_code"))
	stopName := strings.TrimSpace(r.URL.Query().Get("name"))

	if feedID == "" || (stopID == "" && stopCode == "") {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane parametry feed oraz stop_id.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows := make([]departureRow, 0, 15)
	boardSource := "Rozkład GTFS"
	nowW := warsawNow()

	// 1. Native Real-Time APIs (Gdańsk ZTM & Szczecin ZDiTM)
	if feedID == "gdansk" && s.gdanskDepBase != "" && stopID != "" {
		var resp struct {
			Departures []struct {
				RouteShortName  string          `json:"routeShortName"`
				Headsign        string          `json:"headsign"`
				EstimatedTime   string          `json:"estimatedTime"`
				TheoreticalTime string          `json:"theoreticalTime"`
				DelayInSeconds  int             `json:"delayInSeconds"`
				Status          string          `json:"status"`
				TripID          int             `json:"tripId"`
				VehicleCode     json.RawMessage `json:"vehicleCode"`
				VehicleService  string          `json:"vehicleService"`
			} `json:"departures"`
		}
		u := fmt.Sprintf("%s?stopId=%s", s.gdanskDepBase, url.QueryEscape(stopID))
		if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && len(resp.Departures) > 0 {
			boardSource = "ZTM Gdańsk (Tablica na żywo)"
			loc := nowW.Location()
			for _, d := range resp.Departures {
				estT, err1 := time.Parse(time.RFC3339, d.EstimatedTime)
				theoT, err2 := time.Parse(time.RFC3339, d.TheoreticalTime)
				if err1 != nil {
					estT = theoT
				}
				if err2 != nil {
					theoT = estT
				}
				inMin := int(math.Round(time.Until(estT).Minutes()))
				if inMin < -1 {
					continue
				}
				if inMin < 0 {
					inMin = 0
				}
				vKind := "Autobus"
				if rn, err := strconv.Atoi(strings.TrimSpace(d.RouteShortName)); err == nil && rn >= 1 && rn <= 15 {
					vKind = "Tramwaj"
				}
				vCode := parseJSONCode(d.VehicleCode)
				carrier, _ := s.enrichTransitVehicleMeta("gdansk", vCode, "")
				rows = append(rows, departureRow{
					Line:           d.RouteShortName,
					Headsign:       d.Headsign,
					VehicleKind:    vKind,
					ScheduledTime:  theoT.In(loc).Format("15:04"),
					EstimatedTime:  estT.In(loc).Format("15:04"),
					InMinutes:      inMin,
					DelayMin:       int(math.Round(float64(d.DelayInSeconds) / 60.0)),
					DelaySec:       d.DelayInSeconds,
					IsRealtime:     strings.EqualFold(d.Status, "REALTIME"),
					TripID:         strconv.Itoa(d.TripID),
					FeedID:         "gdansk",
					VehicleCode:    vCode,
					VehicleService: strings.TrimSpace(d.VehicleService),
					Carrier:        carrier,
				})
				if len(rows) >= 15 {
					break
				}
			}
		}
	} else if feedID == "szczecin" && s.szczecinDepBase != "" && stopCode != "" {
		var resp struct {
			StopName   string `json:"stop_name"`
			Departures []struct {
				LineNumber    string  `json:"line_number"`
				Direction     string  `json:"direction"`
				TimeReal      *int    `json:"time_real"`
				TimeScheduled *string `json:"time_scheduled"`
			} `json:"departures"`
		}
		u := fmt.Sprintf("%s/%s", s.szczecinDepBase, url.PathEscape(stopCode))
		if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && len(resp.Departures) > 0 {
			boardSource = "ZDiTM Szczecin (Tablica na żywo)"
			if resp.StopName != "" {
				stopName = resp.StopName
			}
			for _, d := range resp.Departures {
				inMin := 0
				isRT := false
				estClock := ""
				schedClock := ""
				if d.TimeReal != nil {
					inMin = *d.TimeReal
					isRT = true
					estClock = nowW.Add(time.Duration(inMin) * time.Minute).Format("15:04")
					schedClock = estClock
				} else if d.TimeScheduled != nil {
					schedClock = *d.TimeScheduled
					estClock = schedClock
					if sec, ok := parseGTFSSeconds(schedClock); ok {
						nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
						diff := int(sec-nowSec) / 60
						if diff < 0 {
							diff += 1440
						}
						inMin = diff
					}
				}
				vKind := "Autobus"
				if rn, err := strconv.Atoi(strings.TrimSpace(d.LineNumber)); err == nil && rn >= 1 && rn <= 12 {
					vKind = "Tramwaj"
				}
				rows = append(rows, departureRow{
					Line:          d.LineNumber,
					Headsign:      d.Direction,
					VehicleKind:   vKind,
					ScheduledTime: schedClock,
					EstimatedTime: estClock,
					InMinutes:     inMin,
					IsRealtime:    isRT,
					FeedID:        "szczecin",
				})
				if len(rows) >= 15 {
					break
				}
			}
		}
	}

	// 2. Universal GTFS Departure Engine (PKP nationwide + all Polish cities + Gdynia ZDiZ / Kraków RT delays + GTFS-RT fleet numbers)
	if len(rows) == 0 {
		loaded := s.gtfs.getLoaded(feedID)
		if loaded == nil {
			s.gtfs.triggerLoadAsync(feedID)
		} else if sIdx, ok := loaded.StopByID[stopID]; ok {
			if stopName == "" {
				stopName = loaded.Stops[sIdx].Name
			}
			boardSource = loaded.Spec.Name + " (Rozkład GTFS)"
			var rtDelays map[string]int32
			var gdyniaDelays map[string]gdyniaDelayInfo
			var liveFleetByTrip map[string]string

			rtCtx, rtCancel := context.WithTimeout(ctx, 3*time.Second)
			if feedID == "gdynia" {
				gdyniaDelays = s.fetchGdyniaStopDelays(rtCtx, stopID)
				if len(gdyniaDelays) > 0 {
					boardSource = "ZKM Gdynia (GTFS + ZDiZ na żywo)"
				}
			} else if feedID == "krakow_t" || feedID == "krakow_a" {
				rtDelays = s.fetchKrakowTripDelays(rtCtx, feedID)
				if len(rtDelays) > 0 {
					boardSource = loaded.Spec.Name + " (GTFS + Opóźnienia RT)"
				}
			}
			if feedID == "gdynia" || feedID == "krakow_t" || feedID == "krakow_a" || feedID == "krakow_m" || feedID == "poznan" || feedID == "torun" || feedID == "legnica" {
				if liveList := s.fetchLiveVehiclesForFeed(rtCtx, feedID); len(liveList) > 0 {
					liveFleetByTrip = make(map[string]string, len(liveList))
					for _, vf := range liveList {
						tid, _ := vf.Properties["trip_id"].(string)
						vc, _ := vf.Properties["vehicle_code"].(string)
						if tid != "" && vc != "" {
							liveFleetByTrip[tid] = vc
						}
					}
				}
			}
			rtCancel()

			nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
			lookback := int32(120)
			if len(gdyniaDelays) > 0 || len(rtDelays) > 0 {
				lookback = 900 // 15-min lookback so delayed buses still appear until they arrive
			}
			deps := loaded.StopDepartures[sIdx]
			startIdx := sort.Search(len(deps), func(i int) bool {
				return deps[i].DepSec >= nowSec-lookback
			})
			for i := startIdx; i < len(deps) && len(rows) < 25; i++ {
				ref := deps[i]
				tr := loaded.Trips[ref.TripIdx]
				rt := loaded.Routes[tr.RouteIdx]
				schedClock := formatGTFSClock(ref.DepSec)
				delaySec := int32(0)
				isRT := false
				vehicleCode := ""
				if rtDelays != nil {
					if d, hasD := rtDelays[tr.ID]; hasD {
						delaySec = d
						isRT = true
					}
				}
				if gdyniaDelays != nil {
					parts := strings.Split(tr.ID, "_")
					var matched gdyniaDelayInfo
					var okM bool
					if len(parts) >= 2 {
						matched, okM = gdyniaDelays[rt.ID+"_"+parts[1]+"_"+schedClock]
					}
					if !okM {
						matched, okM = gdyniaDelays[rt.ID+"_"+schedClock]
					}
					if okM {
						delaySec = matched.DelaySec
						isRT = matched.IsRealtime
						vehicleCode = matched.VehicleCode
					}
				}
				if vehicleCode == "" && liveFleetByTrip != nil {
					vehicleCode = liveFleetByTrip[tr.ID]
				}
				estSec := ref.DepSec + delaySec
				if estSec < nowSec-60 {
					continue
				}
				inMin := int(estSec-nowSec) / 60
				if inMin < 0 {
					inMin = 0
				}
				carrier, _ := s.enrichTransitVehicleMeta(feedID, vehicleCode, rt.ID)
				if carrier == "" && rt.AgencyName != "" && !strings.EqualFold(rt.AgencyName, loaded.Spec.Name) {
					carrier = rt.AgencyName
				}
				rows = append(rows, departureRow{
					Line:          rt.ShortName,
					Headsign:      tr.Headsign,
					VehicleKind:   gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind),
					ScheduledTime: schedClock,
					EstimatedTime: formatGTFSClock(estSec),
					InMinutes:     inMin,
					DelayMin:      int(math.Round(float64(delaySec) / 60.0)),
					DelaySec:      int(delaySec),
					IsRealtime:    isRT,
					TripID:        tr.ID,
					FeedID:        feedID,
					VehicleCode:   vehicleCode,
					Carrier:       carrier,
					estSortSec:    estSec,
				})
			}
			sort.SliceStable(rows, func(i, j int) bool {
				return rows[i].estSortSec < rows[j].estSortSec
			})
			if len(rows) > 15 {
				rows = rows[:15]
			}
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"feed_id":    feedID,
		"stop_id":    stopID,
		"stop_code":  stopCode,
		"stop_name":  stopName,
		"source":     boardSource,
		"updated_at": nowW.Format("15:04:05"),
		"count":      len(rows),
		"departures": rows,
	})
}

func isRoadTransitKind(vKind string) bool {
	vk := strings.ToLower(strings.TrimSpace(vKind))
	return vk != "pociąg" && vk != "tramwaj" && vk != "metro" && vk != "prom"
}

func (s *Service) fetchOSRMChunk(ctx context.Context, baseURL string, stops [][]float64) ([][]float64, bool) {
	if baseURL == "" || len(stops) < 2 {
		return nil, false
	}
	parts := make([]string, len(stops))
	for i, pt := range stops {
		parts[i] = fmt.Sprintf("%.5f,%.5f", pt[0], pt[1])
	}
	u := fmt.Sprintf("%s/route/v1/driving/%s?overview=full&geometries=geojson&continue_straight=false",
		strings.TrimRight(baseURL, "/"), strings.Join(parts, ";"))
	var resp struct {
		Code      string `json:"code"`
		Waypoints []struct {
			Distance float64 `json:"distance"`
		} `json:"waypoints"`
		Routes []struct {
			Geometry struct {
				Coordinates [][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"routes"`
	}
	if err := s.fetchJSON(ctx, u, nil, &resp); err != nil {
		return nil, false
	}
	if resp.Code != "Ok" || len(resp.Routes) == 0 || len(resp.Routes[0].Geometry.Coordinates) < 2 {
		return nil, false
	}
	for _, wp := range resp.Waypoints {
		if wp.Distance > 450 {
			return nil, false
		}
	}
	raw := resp.Routes[0].Geometry.Coordinates
	out := make([][]float64, 0, len(raw))
	for _, pt := range raw {
		if len(pt) >= 2 {
			out = append(out, []float64{roundCoord5(pt[0]), roundCoord5(pt[1])})
		}
	}
	return out, len(out) >= 2
}

func (s *Service) routeStopsAlongRoads(ctx context.Context, cacheKey string, stopCoords [][]float64) ([][]float64, bool) {
	if len(stopCoords) < 2 {
		return nil, false
	}
	if s.tripRouteCache != nil && cacheKey != "" {
		if cached, ok := s.tripRouteCache.Get(cacheKey); ok && len(cached) >= 2 {
			return cached, true
		}
	}
	const maxChunk = 40
	for _, base := range []string{s.osrmURL, s.osrmFallbackURL} {
		if base == "" {
			continue
		}
		rCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		var full [][]float64
		allOK := true
		for start := 0; start < len(stopCoords)-1; start += maxChunk - 1 {
			end := start + maxChunk
			if end > len(stopCoords) {
				end = len(stopCoords)
			}
			chunk, ok := s.fetchOSRMChunk(rCtx, base, stopCoords[start:end])
			if !ok {
				allOK = false
				break
			}
			if len(full) > 0 && len(chunk) > 0 {
				chunk = chunk[1:]
			}
			full = append(full, chunk...)
		}
		cancel()
		if allOK && len(full) >= 2 {
			if s.tripRouteCache != nil && cacheKey != "" {
				s.tripRouteCache.Set(cacheKey, full)
			}
			return full, true
		}
	}
	return nil, false
}

// HandleTransitTrip returns the route polyline, stops, and current live GPS or virtual GTFS
// position of a selected transit vehicle so the map can teleport directly to it.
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

// HandleTransitCatalog returns all Polish cities & rail operators supported by NNAPER Live Transit.
func (s *Service) HandleTransitCatalog(w http.ResponseWriter, r *http.Request) {
	s.gtfs.mu.RLock()
	items := make([]map[string]any, 0, len(s.gtfs.specs)+1)
	for _, sp := range s.gtfs.specs {
		status := "idle"
		stopsCount := 0
		tripsCount := 0
		if lf, ok := s.gtfs.feeds[sp.ID]; ok {
			status = "ready"
			stopsCount = len(lf.Stops)
			tripsCount = len(lf.Trips)
		} else if s.gtfs.loading[sp.ID] {
			status = "loading"
		}
		items = append(items, map[string]any{
			"id":          sp.ID,
			"name":        sp.Name,
			"city":        sp.City,
			"kind":        sp.Kind,
			"has_gps":     sp.HasGPS,
			"status":      status,
			"stops_count": stopsCount,
			"trips_count": tripsCount,
			"center":      []float64{(sp.MinLon + sp.MaxLon) / 2, (sp.MinLat + sp.MaxLat) / 2},
		})
	}
	s.gtfs.mu.RUnlock()

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"count":     len(items),
		"operators": items,
	})
}
