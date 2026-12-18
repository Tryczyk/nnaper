package live

import (
	"context"
	"math"
	"net/http"
	"nnaper/internal/httpx"
	"strings"
	"time"
)

func (s *Service) ensureAirports(ctx context.Context) ([]airportEntry, error) {
	s.airportsMu.RLock()
	if len(s.airportsList) > 0 && time.Since(s.airportsLoadedAt) < staticDatasetTTL {
		list := s.airportsList
		s.airportsMu.RUnlock()
		return list, nil
	}
	s.airportsMu.RUnlock()

	s.airportsLoadMu.Lock()
	defer s.airportsLoadMu.Unlock()

	s.airportsMu.RLock()
	if len(s.airportsList) > 0 && time.Since(s.airportsLoadedAt) < staticDatasetTTL {
		list := s.airportsList
		s.airportsMu.RUnlock()
		return list, nil
	}
	s.airportsMu.RUnlock()

	data, err := s.loadOrDownloadFile(ctx, "ourairports.csv", s.airportsCSVURL, staticDatasetTTL, 24<<20)
	if err != nil {
		return nil, err
	}
	parsed, err := parseOurAirportsCSV(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}

	byICAO := make(map[string]airportEntry, len(parsed))
	for _, a := range parsed {
		if a.ICAO != "" {
			byICAO[strings.ToUpper(a.ICAO)] = a
		}
	}
	s.airportsMu.Lock()
	s.airportsList = parsed
	s.airportsByICAO = byICAO
	s.airportsLoadedAt = time.Now()
	s.airportsMu.Unlock()
	return parsed, nil
}

func (s *Service) lookupAirportByICAO(ctx context.Context, icao string) (airportEntry, bool) {
	key := strings.ToUpper(strings.TrimSpace(icao))
	if key == "" {
		return airportEntry{}, false
	}
	s.airportsMu.RLock()
	if len(s.airportsByICAO) > 0 {
		a, ok := s.airportsByICAO[key]
		s.airportsMu.RUnlock()
		return a, ok
	}
	s.airportsMu.RUnlock()

	if s.airportsCSVURL == "" {
		return airportEntry{}, false
	}
	tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := s.ensureAirports(tCtx); err != nil {
		return airportEntry{}, false
	}
	s.airportsMu.RLock()
	a, ok := s.airportsByICAO[key]
	s.airportsMu.RUnlock()
	return a, ok
}

// HandleAirports serves global/Polish airports from OurAirports (public domain)
// filtered by viewport bbox, airport category (large/medium/small/heliport), or search query.
func (s *Service) HandleAirports(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 13.5, MinLat: 48.8, MaxLon: 24.5, MaxLat: 55.2,
	})
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	typesRaw := strings.TrimSpace(r.URL.Query().Get("types"))

	allowedTypes := map[string]bool{
		"large_airport":  true,
		"medium_airport": true,
		"small_airport":  true,
		"heliport":       false,
		"seaplane_base":  false,
	}
	if typesRaw != "" {
		allowedTypes = map[string]bool{}
		for _, part := range strings.Split(typesRaw, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "large", "large_airport":
				allowedTypes["large_airport"] = true
			case "medium", "medium_airport":
				allowedTypes["medium_airport"] = true
			case "small", "small_airport":
				allowedTypes["small_airport"] = true
			case "heliport":
				allowedTypes["heliport"] = true
				allowedTypes["seaplane_base"] = true
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	list, err := s.ensureAirports(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się pobrać bazy lotnisk OurAirports.")
		return
	}

	span := math.Max(bbox.MaxLon-bbox.MinLon, bbox.MaxLat-bbox.MinLat)
	features := make([]GeoJSONFeature, 0, 256)
	for _, a := range list {
		if q == "" {
			if !bbox.Contains(a.Lon, a.Lat) {
				continue
			}
			if !allowedTypes[a.Type] {
				continue
			}
			// Keep map crisp on continent/world zoom
			if span > 18 && a.Priority > 1 {
				continue
			}
			if span > 45 && a.Priority > 0 {
				continue
			}
		} else {
			if !strings.Contains(strings.ToLower(a.ICAO), q) &&
				!strings.Contains(strings.ToLower(a.IATA), q) &&
				!strings.Contains(strings.ToLower(a.Name), q) &&
				!strings.Contains(strings.ToLower(a.Municipality), q) {
				continue
			}
		}

		label := a.IATA
		if label == "" {
			label = a.ICAO
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   a.ICAO,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{a.Lon, a.Lat},
			},
			Properties: map[string]any{
				"icao":          a.ICAO,
				"iata":          a.IATA,
				"label":         label,
				"name":          a.Name,
				"airport_type":  a.Type,
				"type_pl":       airportTypePL(a.Type),
				"priority":      a.Priority,
				"elevation_ft":  a.ElevationFt,
				"elevation_m":   int(math.Round(float64(a.ElevationFt) * 0.3048)),
				"country":       a.Country,
				"municipality":  a.Municipality,
				"wikipedia_url": a.WikipediaURL,
				"home_url":      a.HomeURL,
				"source":        "OurAirports (Public Domain)",
			},
		})
		if len(features) >= maxAirportsResponse {
			break
		}
	}

	resp := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "OurAirports (Public Domain)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, resp)
}
