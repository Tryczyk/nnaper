package live

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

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
