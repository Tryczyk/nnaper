package live

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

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

	var (
		wg            sync.WaitGroup
		mu            sync.Mutex
		allFeatures   = make([]GeoJSONFeature, 0, 512)
		loadingFeeds  []string
		loadedFeeds   []string
		gpsCount      int
		scheduleCount int
		railCount     int
		urbanCount    int
	)

	recordGPS := func(_ string, f GeoJSONFeature) {
		allFeatures = append(allFeatures, f)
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
				feat, ok := interpolateTripAt(loaded, int32(tIdx), effNowSec, 0)
				if !ok {
					continue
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

	// 3. Apply bbox, kind, and line filters cleanly with fair per-source quotas
	gpsFiltered := make([]GeoJSONFeature, 0, len(allFeatures)/2+1)
	schedFiltered := make([]GeoJSONFeature, 0, len(allFeatures)/2+1)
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
			gpsFiltered = append(gpsFiltered, f)
		} else {
			schedFiltered = append(schedFiltered, f)
		}
	}

	gpsCap := maxTransitResponse
	schedCap := maxTransitResponse
	if len(gpsFiltered) > 0 && len(schedFiltered) > 0 && len(gpsFiltered)+len(schedFiltered) > maxTransitResponse {
		half := maxTransitResponse / 2
		gpsCap = half
		schedCap = maxTransitResponse - half
		if len(gpsFiltered) < gpsCap {
			schedCap += gpsCap - len(gpsFiltered)
			gpsCap = len(gpsFiltered)
		} else if len(schedFiltered) < schedCap {
			gpsCap += schedCap - len(schedFiltered)
			schedCap = len(schedFiltered)
		}
	}
	if len(gpsFiltered) > gpsCap {
		gpsFiltered = gpsFiltered[:gpsCap]
	}
	if len(schedFiltered) > schedCap {
		schedFiltered = schedFiltered[:schedCap]
	}

	filtered := make([]GeoJSONFeature, 0, len(gpsFiltered)+len(schedFiltered))
	filtered = append(filtered, gpsFiltered...)
	filtered = append(filtered, schedFiltered...)
	gpsCount = len(gpsFiltered)
	scheduleCount = len(schedFiltered)
	for _, f := range filtered {
		vk, _ := f.Properties["vehicle_kind"].(string)
		if strings.EqualFold(vk, "Pociąg") {
			railCount++
		} else {
			urbanCount++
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
