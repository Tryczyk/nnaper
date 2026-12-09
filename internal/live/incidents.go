package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

type autobahnEventsResp struct {
	Warning   []autobahnItem `json:"warning"`
	Roadworks []autobahnItem `json:"roadworks"`
}

type autobahnItem struct {
	Identifier  string   `json:"identifier"`
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle"`
	Description []string `json:"description"`
	Point       string   `json:"point"` // "lat,lon"
	IsBlocked   string   `json:"isBlocked"`
	DisplayType string   `json:"display_type"`
}

type digitrafficMsgResp struct {
	Features []struct {
		Geometry struct {
			Type        string          `json:"type"`
			Coordinates json.RawMessage `json:"coordinates"`
		} `json:"geometry"`
		Properties struct {
			SituationID   string `json:"situationId"`
			SituationType string `json:"situationType"`
			Announcements []struct {
				Language string `json:"language"`
				Title    string `json:"title"`
				Comment  string `json:"comment"`
				Location struct {
					Description string `json:"description"`
				} `json:"location"`
			} `json:"announcements"`
		} `json:"properties"`
	} `json:"features"`
}

type gdanskBskResp struct {
	Komunikaty []struct {
		ID      any    `json:"id"`
		Tytul   string `json:"tytul"`
		Tresc   string `json:"tresc"`
		DataOd  string `json:"data_rozpoczecia"`
		DataDo  string `json:"data_zakonczenia"`
	} `json:"komunikaty"`
}

type rainViewerResp struct {
	Version   string `json:"version"`
	Generated int64  `json:"generated"`
	Host      string `json:"host"`
	Radar     struct {
		Past    []rainViewerFrame `json:"past"`
		Nowcast []rainViewerFrame `json:"nowcast"`
	} `json:"radar"`
}

type rainViewerFrame struct {
	Time int64  `json:"time"`
	Path string `json:"path"`
}

// HandleIncidents returns live road incidents, roadworks, and warnings aggregated from
// free keyless open-data feeds (German Autobahn API, Fintraffic Digitraffic Traffic Messages, Gdańsk ZTM).
func (s *Service) HandleIncidents(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 5.0, MinLat: 47.0, MaxLon: 32.0, MaxLat: 70.0,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	allFeatures := s.getIncidents(ctx)
	filtered := make([]GeoJSONFeature, 0, len(allFeatures))
	for _, f := range allFeatures {
		if len(f.Geometry.Coordinates) >= 2 && bbox.Contains(f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]) {
			filtered = append(filtered, f)
		}
	}

	w.Header().Set("Cache-Control", "public, max-age=120")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Autobahn.de / Digitraffic / Gdańsk ZTM",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(filtered),
		Features: filtered,
	})
}

func (s *Service) getIncidents(ctx context.Context) []GeoJSONFeature {
	if cached, ok := s.incidentsCache.Get("all"); ok {
		var list []GeoJSONFeature
		if err := json.Unmarshal(cached, &list); err == nil {
			return list
		}
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		list []GeoJSONFeature
	)
	add := func(items []GeoJSONFeature) {
		if len(items) == 0 {
			return
		}
		mu.Lock()
		list = append(list, items...)
		mu.Unlock()
	}

	// Major transit corridors bordering Poland/Baltic + Finland Digitraffic + Gdańsk ZTM notices
	roads := []string{"A1", "A2", "A4", "A10", "A11", "A12", "A20"}
	for _, road := range roads {
		road := road
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(s.fetchAutobahnRoad(ctx, road))
		}()
	}

	wg.Add(2)
	go func() { defer wg.Done(); add(s.fetchDigitrafficMessages(ctx)) }()
	go func() { defer wg.Done(); add(s.fetchGdanskBskNotices(ctx)) }()
	wg.Wait()

	if len(list) > 0 {
		if encoded, err := json.Marshal(list); err == nil {
			s.incidentsCache.Set("all", encoded)
		}
	}
	return list
}

func (s *Service) fetchAutobahnRoad(ctx context.Context, road string) []GeoJSONFeature {
	var out []GeoJSONFeature
	for _, kind := range []string{"warning", "roadworks"} {
		var resp autobahnEventsResp
		if err := s.fetchJSON(ctx, fmt.Sprintf("%s/%s/services/%s", s.autobahnBase, road, kind), nil, &resp); err != nil {
			continue
		}
		items := resp.Warning
		cat := "warning"
		if kind == "roadworks" {
			items = resp.Roadworks
			cat = "roadworks"
		}
		for _, it := range items {
			lat, lon, ok := parseLatLonPair(it.Point)
			if !ok {
				continue
			}
			severity := "medium"
			if strings.EqualFold(it.IsBlocked, "true") {
				severity = "high"
			}
			desc := strings.TrimSpace(strings.Join(it.Description, "\n"))
			if len(desc) > 400 {
				desc = desc[:400] + "…"
			}
			out = append(out, GeoJSONFeature{
				Type: "Feature",
				ID:   "autobahn:" + it.Identifier,
				Geometry: GeoJSONGeometry{
					Type:        "Point",
					Coordinates: []float64{lon, lat},
				},
				Properties: map[string]any{
					"id":          "autobahn:" + it.Identifier,
					"road":        road,
					"category":    cat,
					"severity":    severity,
					"title":       strings.TrimSpace(it.Title),
					"subtitle":    strings.TrimSpace(it.Subtitle),
					"description": desc,
					"source":      "Autobahn.de (Open Data)",
				},
			})
		}
	}
	return out
}

func (s *Service) fetchDigitrafficMessages(ctx context.Context) []GeoJSONFeature {
	var resp digitrafficMsgResp
	headers := map[string]string{"Digitraffic-User": digitrafficUserHeader}
	u := s.digitrafficRoad + "/traffic-message/v1/messages?inactiveHours=0&includeAreaGeometry=false&situationType=TRAFFIC_ANNOUNCEMENT"
	if err := s.fetchJSON(ctx, u, headers, &resp); err != nil {
		return nil
	}

	out := make([]GeoJSONFeature, 0, len(resp.Features))
	for _, f := range resp.Features {
		lon, lat, ok := extractFirstPoint(f.Geometry.Type, f.Geometry.Coordinates)
		if !ok {
			continue
		}
		title := "Komunikat drogowy"
		desc := ""
		loc := ""
		for _, a := range f.Properties.Announcements {
			if strings.EqualFold(a.Language, "en") || title == "Komunikat drogowy" {
				if a.Title != "" {
					title = a.Title
				}
				if a.Comment != "" {
					desc = a.Comment
				}
				if a.Location.Description != "" {
					loc = a.Location.Description
				}
			}
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   "digitraffic-msg:" + f.Properties.SituationID,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{lon, lat},
			},
			Properties: map[string]any{
				"id":          "digitraffic-msg:" + f.Properties.SituationID,
				"road":        loc,
				"category":    "warning",
				"severity":    "medium",
				"title":       title,
				"subtitle":    loc,
				"description": desc,
				"source":      "Fintraffic Digitraffic",
			},
		})
	}
	return out
}

func (s *Service) fetchGdanskBskNotices(ctx context.Context) []GeoJSONFeature {
	var resp gdanskBskResp
	if err := s.fetchJSON(ctx, s.gdanskBskURL, nil, &resp); err != nil || len(resp.Komunikaty) == 0 {
		return nil
	}
	// Gdańsk ZTM live transit disruption bulletins (placed around Gdańsk Śródmieście with small offset if multiple)
	out := make([]GeoJSONFeature, 0, min(len(resp.Komunikaty), 10))
	for i, k := range resp.Komunikaty {
		if i >= 10 {
			break
		}
		title := strings.TrimSpace(k.Tytul)
		if title == "" {
			continue
		}
		desc := strings.TrimSpace(k.Tresc)
		if len(desc) > 350 {
			desc = desc[:350] + "…"
		}
		out = append(out, GeoJSONFeature{
			Type: "Feature",
			ID:   fmt.Sprintf("gdansk-bsk:%v", k.ID),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{18.6466 + float64(i%5)*0.0025, 54.3520 + float64(i/5)*0.0020},
			},
			Properties: map[string]any{
				"id":          fmt.Sprintf("gdansk-bsk:%v", k.ID),
				"road":        "Gdańsk ZTM / TRISTAR",
				"category":    "transit",
				"severity":    "low",
				"title":       title,
				"subtitle":    strings.TrimSpace(k.DataOd),
				"description": desc,
				"source":      "Otwarte Dane Gdańsk (ZTM)",
			},
		})
	}
	return out
}

// HandleRadar proxies the RainViewer public precipitation radar metadata (free, no API key).
func (s *Service) HandleRadar(w http.ResponseWriter, r *http.Request) {
	if cached, ok := s.radarCache.Get("radar"); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=180")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var rv rainViewerResp
	if err := s.fetchJSON(ctx, s.rainviewerURL, nil, &rv); err != nil || rv.Host == "" || len(rv.Radar.Past) == 0 {
		httpx.WriteError(w, http.StatusBadGateway, "Radar pogodowy RainViewer jest chwilowo niedostępny.")
		return
	}

	latest := rv.Radar.Past[len(rv.Radar.Past)-1]
	frames := make([]map[string]any, 0, len(rv.Radar.Past)+len(rv.Radar.Nowcast))
	for _, f := range rv.Radar.Past {
		frames = append(frames, map[string]any{
			"time":     f.Time,
			"path":     f.Path,
			"tile_url": fmt.Sprintf("%s%s/512/{z}/{x}/{y}/2/1_1.png", rv.Host, f.Path),
			"kind":     "past",
		})
	}
	for _, f := range rv.Radar.Nowcast {
		frames = append(frames, map[string]any{
			"time":     f.Time,
			"path":     f.Path,
			"tile_url": fmt.Sprintf("%s%s/512/{z}/{x}/{y}/2/1_1.png", rv.Host, f.Path),
			"kind":     "nowcast",
		})
	}

	payload, err := json.Marshal(map[string]any{
		"source":          "RainViewer",
		"generated":       rv.Generated,
		"host":            rv.Host,
		"maxzoom":         7,
		"tile_size":       512,
		"latest_time":     latest.Time,
		"latest_tile_url": fmt.Sprintf("%s%s/512/{z}/{x}/{y}/2/1_1.png", rv.Host, latest.Path),
		"frames":          frames,
	})
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji danych radaru")
		return
	}
	s.radarCache.Set("radar", payload)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=180")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func parseLatLonPair(raw string) (lat, lon float64, ok bool) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	la, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lo, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || !validLonLat(lo, la) {
		return 0, 0, false
	}
	return la, lo, true
}

func extractFirstPoint(geomType string, raw json.RawMessage) (lon, lat float64, ok bool) {
	switch geomType {
	case "Point":
		var pt []float64
		if json.Unmarshal(raw, &pt) == nil && len(pt) >= 2 && validLonLat(pt[0], pt[1]) {
			return pt[0], pt[1], true
		}
	case "LineString", "MultiPoint":
		var pts [][]float64
		if json.Unmarshal(raw, &pts) == nil && len(pts) > 0 && len(pts[0]) >= 2 && validLonLat(pts[0][0], pts[0][1]) {
			return pts[0][0], pts[0][1], true
		}
	case "MultiLineString", "Polygon":
		var rings [][][]float64
		if json.Unmarshal(raw, &rings) == nil && len(rings) > 0 && len(rings[0]) > 0 && len(rings[0][0]) >= 2 && validLonLat(rings[0][0][0], rings[0][0][1]) {
			return rings[0][0][0], rings[0][0][1], true
		}
	}
	return 0, 0, false
}
