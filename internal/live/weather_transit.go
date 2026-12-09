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

type imgwStationCoord struct {
	Lon   float64
	Lat   float64
	Teryt string // 2-digit voivodeship TERYT prefix
}

// imgwStationCoords holds exact WGS-84 coordinates and voivodeship TERYT prefixes
// for all 62 official IMGW-PIB synoptic weather stations in Poland.
var imgwStationCoords = map[string]imgwStationCoord{
	"12001": {18.1800, 55.4800, "22"}, // Platforma Petrobaltic (Bałtyk)
	"12100": {15.5833, 54.1833, "32"}, // Kołobrzeg
	"12105": {16.1500, 54.2000, "32"}, // Koszalin
	"12115": {16.8667, 54.5833, "22"}, // Ustka
	"12120": {17.5333, 54.7500, "22"}, // Łeba
	"12125": {17.7500, 54.5500, "22"}, // Lębork
	"12135": {18.8167, 54.6000, "22"}, // Hel
	"12155": {18.9333, 54.3333, "22"}, // Gdańsk Świbno
	"12160": {19.4333, 54.1667, "28"}, // Elbląg
	"12185": {21.3667, 54.0667, "28"}, // Kętrzyn
	"12195": {22.9500, 54.1333, "20"}, // Suwałki
	"12200": {14.2333, 53.9167, "32"}, // Świnoujście
	"12205": {14.6167, 53.4000, "32"}, // Szczecin
	"12210": {15.4167, 53.7667, "32"}, // Resko
	"12215": {16.7000, 53.7167, "32"}, // Szczecinek
	"12230": {16.7500, 53.1333, "30"}, // Piła
	"12235": {17.5333, 53.7000, "22"}, // Chojnice
	"12250": {18.5833, 53.0500, "04"}, // Toruń
	"12270": {20.3500, 53.1000, "14"}, // Mława
	"12272": {20.4167, 53.7667, "28"}, // Olsztyn
	"12280": {21.5833, 53.7833, "28"}, // Mikołajki
	"12285": {21.5667, 53.0833, "14"}, // Ostrołęka
	"12295": {23.1667, 53.1000, "20"}, // Białystok
	"12300": {15.2667, 52.7500, "08"}, // Gorzów Wielkopolski
	"12310": {14.6167, 52.3500, "08"}, // Słubice
	"12330": {16.8333, 52.4167, "30"}, // Poznań
	"12345": {18.6667, 52.2000, "30"}, // Koło
	"12360": {19.7333, 52.5833, "14"}, // Płock
	"12375": {20.9667, 52.1667, "14"}, // Warszawa Okęcie
	"12385": {22.2500, 52.1833, "14"}, // Siedlce
	"12399": {23.6167, 52.0667, "06"}, // Terespol
	"12400": {15.5333, 51.9333, "08"}, // Zielona Góra
	"12415": {16.2000, 51.2000, "02"}, // Legnica
	"12418": {16.5333, 51.8333, "30"}, // Leszno
	"12424": {16.8833, 51.1000, "02"}, // Wrocław
	"12435": {18.0833, 51.7333, "30"}, // Kalisz
	"12455": {18.5667, 51.2167, "10"}, // Wieluń
	"12465": {19.4000, 51.7167, "10"}, // Łódź
	"12469": {19.8667, 51.3500, "10"}, // Sulejów
	"12488": {21.5500, 51.5667, "14"}, // Kozienice
	"12495": {22.4000, 51.2167, "06"}, // Lublin
	"12497": {23.5333, 51.5500, "06"}, // Włodawa
	"12500": {15.7833, 50.9000, "02"}, // Jelenia Góra
	"12510": {15.7333, 50.7333, "02"}, // Śnieżka
	"12520": {16.6167, 50.4333, "02"}, // Kłodzko
	"12530": {17.9667, 50.6333, "16"}, // Opole
	"12540": {18.2000, 50.0500, "24"}, // Racibórz
	"12550": {19.1000, 50.8167, "24"}, // Częstochowa
	"12560": {19.0333, 50.2333, "24"}, // Katowice
	"12566": {19.8000, 50.0833, "12"}, // Kraków Balice
	"12570": {20.7000, 50.8167, "26"}, // Kielce
	"12575": {20.9833, 50.0333, "12"}, // Tarnów
	"12580": {22.0500, 50.1000, "18"}, // Rzeszów Jasionka
	"12585": {21.7167, 50.7000, "26"}, // Sandomierz
	"12595": {23.2500, 50.7000, "06"}, // Zamość
	"12600": {19.0000, 49.8000, "24"}, // Bielsko-Biała
	"12625": {19.9500, 49.3000, "12"}, // Zakopane
	"12650": {19.9833, 49.2333, "12"}, // Kasprowy Wierch
	"12660": {20.7000, 49.6167, "12"}, // Nowy Sącz
	"12670": {21.7667, 49.6833, "18"}, // Krosno
	"12690": {22.3500, 49.4667, "18"}, // Lesko
	"12695": {22.7667, 49.8000, "18"}, // Przemyśl
}

type imgwSynopRow struct {
	StationID     string `json:"id_stacji"`
	Station       string `json:"stacja"`
	Date          string `json:"data_pomiaru"`
	Hour          string `json:"godzina_pomiaru"`
	Temperature   string `json:"temperatura"`
	WindSpeedMS   string `json:"predkosc_wiatru"`
	WindDirDeg    string `json:"kierunek_wiatru"`
	Humidity      string `json:"wilgotnosc_wzgledna"`
	Precipitation string `json:"suma_opadu"`
	Pressure      string `json:"cisnienie"`
}

// IMGWWarning represents an official IMGW-PIB meteorological alert.
type IMGWWarning struct {
	ID          string   `json:"id"`
	Event       string   `json:"nazwa_zdarzenia"`
	Level       string   `json:"stopien"`
	Probability string   `json:"prawdopodobienstwo"`
	ValidFrom   string   `json:"obowiazuje_od"`
	ValidTo     string   `json:"obowiazuje_do"`
	Content     string   `json:"tresc"`
	Bureau      string   `json:"biuro"`
	Teryt       []string `json:"teryt"`
}

// WeatherStation is a normalized live synoptic weather observation with optional IMGW alert.
type WeatherStation struct {
	StationID     string  `json:"station_id"`
	Station       string  `json:"station"`
	Lon           float64 `json:"lon"`
	Lat           float64 `json:"lat"`
	Teryt         string  `json:"teryt"`
	MeasuredAt    string  `json:"measured_at"`
	TempC         float64 `json:"temp_c"`
	HasTemp       bool    `json:"has_temp"`
	WindKmh       float64 `json:"wind_kmh"`
	WindMS        float64 `json:"wind_ms"`
	WindDirDeg    float64 `json:"wind_dir_deg"`
	HumidityPct   float64 `json:"humidity_pct"`
	PrecipMM      float64 `json:"precip_mm"`
	PressureHPa   float64 `json:"pressure_hpa"`
	WarningLevel  int     `json:"warning_level"`
	WarningEvent  string  `json:"warning_event,omitempty"`
	WarningText   string  `json:"warning_text,omitempty"`
	WarningUntil  string  `json:"warning_until,omitempty"`
	DistanceKm    float64 `json:"distance_km,omitempty"`
}

type weatherSnapshot struct {
	Stations []WeatherStation `json:"stations"`
	Warnings []IMGWWarning    `json:"warnings"`
}

// GetWeatherSnapshot returns cached live IMGW-PIB synoptic observations and active meteorological warnings.
func (s *Service) GetWeatherSnapshot(ctx context.Context) ([]WeatherStation, []IMGWWarning, error) {
	if cached, ok := s.weatherCache.Get("imgw"); ok {
		var snap weatherSnapshot
		if err := json.Unmarshal(cached, &snap); err == nil {
			return snap.Stations, snap.Warnings, nil
		}
	}

	var rows []imgwSynopRow
	if err := s.fetchJSON(ctx, s.imgwSynopURL, nil, &rows); err != nil {
		return nil, nil, err
	}

	var warnings []IMGWWarning
	if s.imgwWarningsURL != "" {
		// warningsmeteo may return an object {"status":false} when there are no active warnings, so decode leniently
		var raw json.RawMessage
		if err := s.fetchJSON(ctx, s.imgwWarningsURL, nil, &raw); err == nil {
			_ = json.Unmarshal(raw, &warnings)
		}
	}

	// Index highest warning level per 2-digit voivodeship TERYT prefix
	warnByVoiv := make(map[string]IMGWWarning)
	for _, w := range warnings {
		lvl, _ := strconv.Atoi(strings.TrimSpace(w.Level))
		for _, t := range w.Teryt {
			if len(t) < 2 {
				continue
			}
			prefix := t[:2]
			prev, exists := warnByVoiv[prefix]
			prevLvl, _ := strconv.Atoi(strings.TrimSpace(prev.Level))
			if !exists || lvl > prevLvl {
				warnByVoiv[prefix] = w
			}
		}
	}

	stations := make([]WeatherStation, 0, len(rows))
	for _, r := range rows {
		coord, ok := imgwStationCoords[strings.TrimSpace(r.StationID)]
		if !ok {
			continue
		}
		tempC, hasTemp := parseOptionalFloat(r.Temperature)
		windMS, _ := parseOptionalFloat(r.WindSpeedMS)
		windDir, _ := parseOptionalFloat(r.WindDirDeg)
		hum, _ := parseOptionalFloat(r.Humidity)
		precip, _ := parseOptionalFloat(r.Precipitation)
		press, _ := parseOptionalFloat(r.Pressure)

		measured := strings.TrimSpace(r.Date)
		if r.Hour != "" {
			measured = fmt.Sprintf("%s %02s:00", measured, strings.TrimSpace(r.Hour))
		}

		ws := WeatherStation{
			StationID:   strings.TrimSpace(r.StationID),
			Station:     strings.TrimSpace(r.Station),
			Lon:         coord.Lon,
			Lat:         coord.Lat,
			Teryt:       coord.Teryt,
			MeasuredAt:  measured,
			TempC:       math.Round(tempC*10) / 10,
			HasTemp:     hasTemp,
			WindMS:      math.Round(windMS*10) / 10,
			WindKmh:     math.Round(windMS*3.6*10) / 10,
			WindDirDeg:  math.Round(windDir),
			HumidityPct: math.Round(hum*10) / 10,
			PrecipMM:    math.Round(precip*10) / 10,
			PressureHPa: math.Round(press*10) / 10,
		}
		if w, hasWarn := warnByVoiv[coord.Teryt]; hasWarn {
			lvl, _ := strconv.Atoi(strings.TrimSpace(w.Level))
			ws.WarningLevel = lvl
			ws.WarningEvent = strings.TrimSpace(w.Event)
			ws.WarningText = strings.TrimSpace(w.Content)
			ws.WarningUntil = strings.TrimSpace(w.ValidTo)
		}
		stations = append(stations, ws)
	}

	if encoded, err := json.Marshal(weatherSnapshot{Stations: stations, Warnings: warnings}); err == nil {
		s.weatherCache.Set("imgw", encoded)
	}
	return stations, warnings, nil
}

// NearestWeather finds the closest IMGW-PIB synoptic station to (lon, lat).
func (s *Service) NearestWeather(ctx context.Context, lon, lat float64) (*WeatherStation, error) {
	stations, _, err := s.GetWeatherSnapshot(ctx)
	if err != nil || len(stations) == 0 {
		return nil, fmt.Errorf("brak danych IMGW")
	}
	bestIdx := -1
	bestDist := math.MaxFloat64
	for i, st := range stations {
		d := haversineKm(lat, lon, st.Lat, st.Lon)
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil, fmt.Errorf("brak stacji IMGW")
	}
	res := stations[bestIdx]
	res.DistanceKm = math.Round(bestDist*10) / 10
	return &res, nil
}

// HandleWeather serves live Polish IMGW-PIB synoptic weather stations and active meteorological alerts as GeoJSON.
func (s *Service) HandleWeather(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	stations, warnings, err := s.GetWeatherSnapshot(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Dane pogodowe IMGW-PIB są chwilowo niedostępne.")
		return
	}

	features := make([]GeoJSONFeature, 0, len(stations))
	for _, st := range stations {
		tempLabel := "--"
		if st.HasTemp {
			tempLabel = fmt.Sprintf("%.1f°C", st.TempC)
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   "imgw:" + st.StationID,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{st.Lon, st.Lat},
			},
			Properties: map[string]any{
				"station_id":    st.StationID,
				"station":       st.Station,
				"measured_at":   st.MeasuredAt,
				"temp_c":        st.TempC,
				"temp_label":    tempLabel,
				"wind_kmh":      st.WindKmh,
				"wind_ms":       st.WindMS,
				"wind_dir_deg":  st.WindDirDeg,
				"humidity_pct":  st.HumidityPct,
				"precip_mm":     st.PrecipMM,
				"pressure_hpa":  st.PressureHPa,
				"warning_level": st.WarningLevel,
				"warning_event": st.WarningEvent,
				"warning_text":  st.WarningText,
				"warning_until": st.WarningUntil,
				"source":        "IMGW-PIB (Otwarte Dane)",
			},
		})
	}

	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"type":            "FeatureCollection",
		"source":          "IMGW-PIB (danepubliczne.imgw.pl)",
		"updated_at":      time.Now().UTC().Format(time.RFC3339),
		"count":           len(features),
		"warnings_count":  len(warnings),
		"active_warnings": warnings,
		"features":        features,
	})
}

type ztmGdanskGPSResp struct {
	LastUpdate string `json:"lastUpdate"`
	Vehicles   []struct {
		Generated      string  `json:"generated"`
		RouteShortName string  `json:"routeShortName"`
		RouteID        int     `json:"routeId"`
		Headsign       string  `json:"headsign"`
		VehicleCode    string  `json:"vehicleCode"`
		VehicleID      int64   `json:"vehicleId"`
		Speed          float64 `json:"speed"`
		Direction      float64 `json:"direction"`
		Delay          int     `json:"delay"`
		Lat            float64 `json:"lat"`
		Lon            float64 `json:"lon"`
	} `json:"vehicles"`
}

// HandleTransit serves live public transit GPS vehicles (buses & trams) from Otwarty Gdańsk ZTM (CC0).
func (s *Service) HandleTransit(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 18.2, MinLat: 54.15, MaxLon: 19.1, MaxLat: 54.65,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var resp ztmGdanskGPSResp
	if cached, ok := s.transitCache.Get("ztm-gdansk"); ok {
		_ = json.Unmarshal(cached, &resp)
	}
	if len(resp.Vehicles) == 0 {
		if err := s.fetchJSON(ctx, s.ztmGdanskGPSURL, nil, &resp); err != nil {
			httpx.WriteError(w, http.StatusBadGateway, "Dane ZTM Gdańsk (komunikacja na żywo) są chwilowo niedostępne.")
			return
		}
		if encoded, err := json.Marshal(&resp); err == nil {
			s.transitCache.Set("ztm-gdansk", encoded)
		}
	}

	features := make([]GeoJSONFeature, 0, len(resp.Vehicles))
	for _, v := range resp.Vehicles {
		if !validLonLat(v.Lon, v.Lat) || !bbox.Contains(v.Lon, v.Lat) {
			continue
		}
		route := strings.TrimSpace(v.RouteShortName)
		kind := "Autobus"
		if isGdanskTramLine(route, v.RouteID) {
			kind = "Tramwaj"
		}
		heading := math.Mod(v.Direction+360, 360)
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   fmt.Sprintf("ztm-gda:%d", v.VehicleID),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{v.Lon, v.Lat},
			},
			Properties: map[string]any{
				"vehicle_id":   v.VehicleID,
				"vehicle_code": strings.TrimSpace(v.VehicleCode),
				"vehicle_kind": kind,
				"route":        route,
				"headsign":     strings.TrimSpace(v.Headsign),
				"speed_kmh":    math.Round(v.Speed*10) / 10,
				"heading":      math.Round(heading),
				"delay_sec":    v.Delay,
				"delay_label":  formatTransitDelayPL(v.Delay),
				"updated_at":   strings.TrimSpace(v.Generated),
				"source":       "Otwarty Gdańsk (ZTM)",
			},
		})
	}

	w.Header().Set("Cache-Control", "public, max-age=10")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Otwarty Gdańsk ZTM (CC0)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	})
}

func isGdanskTramLine(routeShort string, routeID int) bool {
	if routeID >= 2 && routeID <= 12 {
		return true
	}
	if n, err := strconv.Atoi(routeShort); err == nil && n >= 2 && n <= 12 {
		return true
	}
	return false
}

func formatTransitDelayPL(delaySec int) string {
	if delaySec >= -30 && delaySec <= 30 {
		return "Punktualnie"
	}
	if delaySec > 30 {
		mins := int(math.Round(float64(delaySec) / 60.0))
		if mins < 1 {
			return fmt.Sprintf("+%d s opóźnienia", delaySec)
		}
		return fmt.Sprintf("+%d min opóźnienia", mins)
	}
	mins := int(math.Round(float64(-delaySec) / 60.0))
	if mins < 1 {
		return fmt.Sprintf("%d s przed czasem", -delaySec)
	}
	return fmt.Sprintf("%d min przed czasem", mins)
}

func parseOptionalFloat(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "null") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const rKm = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * rKm * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
