package live

import (
	"context"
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
	out := make([]GeoJSONFeature, 0, len(resp.Vehicles))
	for _, v := range resp.Vehicles {
		if !validLonLat(v.Lon, v.Lat) {
			continue
		}
		vKind := "Autobus"
		if rNum, err := strconv.Atoi(strings.TrimSpace(v.RouteShortName)); err == nil && rNum >= 1 && rNum <= 15 {
			vKind = "Tramwaj"
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   "gdansk:" + v.VehicleCode,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{v.Lon, v.Lat},
			},
			Properties: map[string]any{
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
			},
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
		if loaded != nil {
			if tIdx, ok := loaded.TripByID[v.TripID]; ok {
				tr := loaded.Trips[tIdx]
				headsign = tr.Headsign
				rt := loaded.Routes[tr.RouteIdx]
				if rt.ShortName != "" {
					routeName = rt.ShortName
				}
				vKind = gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind)
			} else if rIdx, ok := loaded.RouteByID[v.RouteID]; ok {
				rt := loaded.Routes[rIdx]
				if rt.ShortName != "" {
					routeName = rt.ShortName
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

	// 1. Fetch live GPS feeds intersecting viewport in parallel (6 Polish cities)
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
				if len(tr.Stops) < 2 || nowSec < tr.FirstSec || nowSec > tr.LastSec {
					continue
				}
				if mode != "schedule" && seenGPSTrips[fid+":"+tr.ID] {
					continue
				}
				feat, ok := interpolateTripAt(loaded, int32(tIdx), nowSec, 0)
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
			if !strings.Contains(strings.ToLower(rt), lineQ) &&
				!strings.Contains(strings.ToLower(hs), lineQ) &&
				!strings.Contains(strings.ToLower(op), lineQ) {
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
	Line          string `json:"line"`
	Headsign      string `json:"headsign"`
	VehicleKind   string `json:"vehicle_kind"`
	ScheduledTime string `json:"scheduled_time"`
	EstimatedTime string `json:"estimated_time"`
	InMinutes     int    `json:"in_minutes"`
	DelayMin      int    `json:"delay_min"`
	IsRealtime    bool   `json:"is_realtime"`
	TripID        string `json:"trip_id,omitempty"`
	FeedID        string `json:"feed_id"`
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
				RouteShortName  string `json:"routeShortName"`
				Headsign        string `json:"headsign"`
				EstimatedTime   string `json:"estimatedTime"`
				TheoreticalTime string `json:"theoreticalTime"`
				DelayInSeconds  int    `json:"delayInSeconds"`
				Status          string `json:"status"`
				TripID          int    `json:"tripId"`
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
				rows = append(rows, departureRow{
					Line:          d.RouteShortName,
					Headsign:      d.Headsign,
					VehicleKind:   vKind,
					ScheduledTime: theoT.In(loc).Format("15:04"),
					EstimatedTime: estT.In(loc).Format("15:04"),
					InMinutes:     inMin,
					DelayMin:      int(math.Round(float64(d.DelayInSeconds) / 60.0)),
					IsRealtime:    strings.EqualFold(d.Status, "REALTIME"),
					TripID:        strconv.Itoa(d.TripID),
					FeedID:        "gdansk",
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

	// 2. Universal GTFS Departure Engine (PKP nationwide + all Polish cities + Kraków TripUpdates delays)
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
			if feedID == "krakow_t" || feedID == "krakow_a" {
				rtDelays = s.fetchKrakowTripDelays(ctx, feedID)
				if len(rtDelays) > 0 {
					boardSource = loaded.Spec.Name + " (GTFS + Opóźnienia RT)"
				}
			}
			nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
			deps := loaded.StopDepartures[sIdx]
			startIdx := sort.Search(len(deps), func(i int) bool {
				return deps[i].DepSec >= nowSec-120
			})
			for i := startIdx; i < len(deps) && len(rows) < 15; i++ {
				ref := deps[i]
				tr := loaded.Trips[ref.TripIdx]
				rt := loaded.Routes[tr.RouteIdx]
				delaySec := int32(0)
				isRT := false
				if rtDelays != nil {
					if d, hasD := rtDelays[tr.ID]; hasD {
						delaySec = d
						isRT = true
					}
				}
				estSec := ref.DepSec + delaySec
				inMin := int(estSec-nowSec) / 60
				if inMin < 0 {
					inMin = 0
				}
				rows = append(rows, departureRow{
					Line:          rt.ShortName,
					Headsign:      tr.Headsign,
					VehicleKind:   gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind),
					ScheduledTime: formatGTFSClock(ref.DepSec),
					EstimatedTime: formatGTFSClock(estSec),
					InMinutes:     inMin,
					DelayMin:      int(delaySec / 60),
					IsRealtime:    isRT,
					TripID:        tr.ID,
					FeedID:        feedID,
				})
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

// HandleTransitTrip returns the stop-by-stop route polyline and timetable for a GTFS trip.
func (s *Service) HandleTransitTrip(w http.ResponseWriter, r *http.Request) {
	feedID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("feed")))
	tripID := strings.TrimSpace(r.URL.Query().Get("trip_id"))
	if feedID == "" || tripID == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane parametry feed oraz trip_id.")
		return
	}
	loaded := s.gtfs.getLoaded(feedID)
	if loaded == nil {
		httpx.WriteError(w, http.StatusNotFound, "Rozkład GTFS dla tego operatora jest jeszcze ładowany.")
		return
	}
	tIdx, ok := loaded.TripByID[tripID]
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono kursu w dzisiejszym rozkładzie.")
		return
	}
	tr := loaded.Trips[tIdx]
	rt := loaded.Routes[tr.RouteIdx]

	coords := make([][]float64, 0, len(tr.Stops))
	stopsOut := make([]map[string]any, 0, len(tr.Stops))
	for _, st := range tr.Stops {
		sp := loaded.Stops[st.StopIdx]
		coords = append(coords, []float64{math.Round(sp.Lon*1e5) / 1e5, math.Round(sp.Lat*1e5) / 1e5})
		stopsOut = append(stopsOut, map[string]any{
			"stop_id": sp.ID,
			"name":    sp.Name,
			"lon":     sp.Lon,
			"lat":     sp.Lat,
			"time":    formatGTFSClock(st.DepSec),
		})
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"feed_id":      feedID,
		"trip_id":      tr.ID,
		"route":        rt.ShortName,
		"headsign":     tr.Headsign,
		"operator":     rt.AgencyName,
		"vehicle_kind": gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind),
		"coordinates":  coords,
		"stops":        stopsOut,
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
