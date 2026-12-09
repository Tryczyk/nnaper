package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

type adsbExchangeResp struct {
	AC []adsbAircraft `json:"ac"`
}

type adsbAircraft struct {
	Hex       string  `json:"hex"`
	Flight    string  `json:"flight"`
	Reg       string  `json:"r"`
	Type      string  `json:"t"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	AltBaro   any     `json:"alt_baro"` // int, float, or "ground"
	AltGeom   float64 `json:"alt_geom"`
	GS        float64 `json:"gs"`
	Track     float64 `json:"track"`
	BaroRate  float64 `json:"baro_rate"`
	Squawk    string  `json:"squawk"`
	Category  string  `json:"category"`
	Emergency string  `json:"emergency"`
}

type openSkyResp struct {
	Time   int64   `json:"time"`
	States [][]any `json:"states"`
}

// HandleAircraft proxies live ADS-B aircraft positions around (lat, lon, dist_nm).
// Primary: api.adsb.lol, fallbacks: opendata.adsb.fi -> opensky-network.org.
func (s *Service) HandleAircraft(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lat, errLat := strconv.ParseFloat(q.Get("lat"), 64)
	lon, errLon := strconv.ParseFloat(q.Get("lon"), 64)
	if errLat != nil || errLon != nil || !validLonLat(lon, lat) {
		lat, lon = 54.352, 18.6466
	}

	distNM := 120.0
	if dStr := q.Get("dist_nm"); dStr != "" {
		if d, err := strconv.ParseFloat(dStr, 64); err == nil && !math.IsNaN(d) && !math.IsInf(d, 0) {
			distNM = d
		}
	}
	if distNM < 15 {
		distNM = 15
	} else if distNM > 250 {
		distNM = 250
	}

	gridLat := math.Round(lat*2) / 2
	gridLon := math.Round(lon*2) / 2
	distBucket := int(math.Round(distNM/25) * 25)
	if distBucket < 25 {
		distBucket = 25
	}
	cacheKey := fmt.Sprintf("ac:%.1f:%.1f:%d", gridLat, gridLon, distBucket)
	if cached, ok := s.aircraftCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	fc, err := s.fetchAircraftFromADSB(ctx, fmt.Sprintf("%s/lat/%.4f/lon/%.4f/dist/%d", s.adsbLolBase, lat, lon, distBucket), "adsb.lol")
	if err != nil {
		fc, err = s.fetchAircraftFromADSB(ctx, fmt.Sprintf("%s/lat/%.4f/lon/%.4f/dist/%d", s.adsbFiBase, lat, lon, distBucket), "adsb.fi")
	}
	if err != nil {
		fc, err = s.fetchAircraftFromOpenSky(ctx, lat, lon, float64(distBucket))
	}
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródła ADS-B (samoloty na żywo) są chwilowo niedostępne.")
		return
	}

	payload, err := json.Marshal(fc)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji danych ADS-B")
		return
	}
	s.aircraftCache.Set(cacheKey, payload)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (s *Service) fetchAircraftFromADSB(ctx context.Context, rawURL, source string) (GeoJSONFeatureCollection, error) {
	var parsed adsbExchangeResp
	if err := s.fetchJSON(ctx, rawURL, nil, &parsed); err != nil {
		return GeoJSONFeatureCollection{}, err
	}

	features := make([]GeoJSONFeature, 0, len(parsed.AC))
	for _, ac := range parsed.AC {
		if !validLonLat(ac.Lon, ac.Lat) {
			continue
		}
		altFt, onGround := parseAltBaro(ac.AltBaro, ac.AltGeom)
		callsign := strings.TrimSpace(ac.Flight)
		if callsign == "" {
			callsign = strings.TrimSpace(ac.Reg)
		}
		if callsign == "" {
			callsign = strings.ToUpper(strings.TrimSpace(ac.Hex))
		}
		speedKmh := math.Round(ac.GS*1.852*10) / 10
		altM := math.Round(altFt * 0.3048)

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   ac.Hex,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{ac.Lon, ac.Lat},
			},
			Properties: map[string]any{
				"icao":              strings.ToUpper(strings.TrimSpace(ac.Hex)),
				"callsign":          callsign,
				"registration":      strings.TrimSpace(ac.Reg),
				"aircraft_type":     strings.TrimSpace(ac.Type),
				"altitude_ft":       math.Round(altFt),
				"altitude_m":        altM,
				"speed_kt":          math.Round(ac.GS*10) / 10,
				"speed_kmh":         speedKmh,
				"heading":           math.Mod(ac.Track+360, 360),
				"vertical_rate_fpm": math.Round(ac.BaroRate),
				"squawk":            strings.TrimSpace(ac.Squawk),
				"category":          strings.TrimSpace(ac.Category),
				"on_ground":         onGround,
				"source":            source,
			},
		})
	}

	return GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   source,
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}, nil
}

func (s *Service) fetchAircraftFromOpenSky(ctx context.Context, lat, lon, distNM float64) (GeoJSONFeatureCollection, error) {
	dLat := distNM / 60.0
	dLon := dLat / math.Max(0.2, math.Cos(lat*math.Pi/180.0))
	rawURL := fmt.Sprintf("%s?lamin=%.4f&lomin=%.4f&lamax=%.4f&lomax=%.4f",
		s.openSkyBase,
		math.Max(-85, lat-dLat),
		math.Max(-180, lon-dLon),
		math.Min(85, lat+dLat),
		math.Min(180, lon+dLon),
	)

	var parsed openSkyResp
	if err := s.fetchJSON(ctx, rawURL, nil, &parsed); err != nil {
		return GeoJSONFeatureCollection{}, err
	}

	features := make([]GeoJSONFeature, 0, len(parsed.States))
	for _, st := range parsed.States {
		if len(st) < 12 {
			continue
		}
		stLon, okLon := asFloat64(st[5])
		stLat, okLat := asFloat64(st[6])
		if !okLon || !okLat || !validLonLat(stLon, stLat) {
			continue
		}
		icao := strings.ToUpper(strings.TrimSpace(asString(st[0])))
		callsign := strings.TrimSpace(asString(st[1]))
		if callsign == "" {
			callsign = icao
		}
		altM, _ := asFloat64(st[7])
		onGround, _ := st[8].(bool)
		velMS, _ := asFloat64(st[9])
		heading, _ := asFloat64(st[10])
		vRateMS, _ := asFloat64(st[11])

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   icao,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{stLon, stLat},
			},
			Properties: map[string]any{
				"icao":              icao,
				"callsign":          callsign,
				"registration":      "",
				"aircraft_type":     "",
				"altitude_ft":       math.Round(altM * 3.28084),
				"altitude_m":        math.Round(altM),
				"speed_kt":          math.Round(velMS*1.94384*10) / 10,
				"speed_kmh":         math.Round(velMS*3.6*10) / 10,
				"heading":           math.Mod(heading+360, 360),
				"vertical_rate_fpm": math.Round(vRateMS * 196.85),
				"squawk":            "",
				"category":          "",
				"on_ground":         onGround,
				"source":            "OpenSky Network",
			},
		})
	}

	return GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "OpenSky Network",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}, nil
}

func parseAltBaro(raw any, fallbackGeom float64) (altFt float64, onGround bool) {
	switch v := raw.(type) {
	case string:
		if strings.EqualFold(strings.TrimSpace(v), "ground") {
			return 0, true
		}
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, false
		}
	case float64:
		return v, false
	}
	if fallbackGeom > 0 {
		return fallbackGeom, false
	}
	return 0, false
}

func asFloat64(v any) (float64, bool) {
	if f, ok := v.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	return 0, false
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
