package live

import (
	"context"
	"net/http"
	"sort"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultQuakesBase = "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary"
	quakesTTL         = 5 * time.Minute
)

type quake struct {
	ID      string    `json:"id"`
	Lon     float64   `json:"lon"`
	Lat     float64   `json:"lat"`
	DepthKm float64   `json:"depth_km"`
	Mag     float64   `json:"mag"`
	Place   string    `json:"place"`
	Time    time.Time `json:"time"`
	Tsunami bool      `json:"tsunami"`
}

type usgsFeed struct {
	Features []struct {
		ID         string `json:"id"`
		Properties struct {
			Mag     *float64 `json:"mag"`
			Place   string   `json:"place"`
			Time    int64    `json:"time"`
			Type    string   `json:"type"`
			Tsunami int      `json:"tsunami"`
		} `json:"properties"`
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
	} `json:"features"`
}

// loadQuakes joins the last day of earthquakes from magnitude 2.5 with the last week from 4.5, newest first.
func (s *Service) loadQuakes(ctx context.Context) ([]quake, error) {
	seen := make(map[string]bool)
	out := []quake{}
	for _, feed := range []string{"2.5_day", "4.5_week"} {
		var raw usgsFeed
		if err := s.fetchJSON(ctx, s.quakesBase+"/"+feed+".geojson", nil, &raw); err != nil {
			return nil, err
		}
		for _, f := range raw.Features {
			p, c := f.Properties, f.Geometry.Coordinates
			if p.Type != "earthquake" || p.Mag == nil || len(c) < 3 || seen[f.ID] || !validLonLat(c[0], c[1]) {
				continue
			}
			seen[f.ID] = true
			out = append(out, quake{
				ID: f.ID, Lon: c[0], Lat: c[1], DepthKm: c[2], Mag: *p.Mag, Place: p.Place,
				Time: time.UnixMilli(p.Time).UTC(), Tsunami: p.Tsunami == 1,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// HandleQuakes returns recent earthquakes of the world (USGS).
func (s *Service) HandleQuakes(w http.ResponseWriter, r *http.Request) {
	list, err := s.quakes.get(r.Context(), quakesTTL, s.loadQuakes)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Dane USGS o trzęsieniach ziemi są chwilowo niedostępne.", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=120")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"source": "USGS", "quakes": list})
}
