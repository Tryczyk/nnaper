package live

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultCloudsURL = "https://view.eumetsat.int/geoserver/wms"
	defaultSWPCBase  = "https://services.swpc.noaa.gov"
	// Mozaika chmur powstaje co 3 h.
	cloudsTTL    = time.Hour
	cloudsMaxLen = 4 << 20
	auroraTTL    = 10 * time.Minute

	auroraCols = 360
	auroraRows = 181
)

func (s *Service) fetchCloudImage(ctx context.Context) ([]byte, error) {
	q := url.Values{
		"service": {"WMS"}, "version": {"1.3.0"}, "request": {"GetMap"},
		"layers": {"mumi:worldcloudmap_ir108"}, "styles": {""},
		"crs": {"CRS:84"}, "bbox": {"-180,-90,180,90"}, "width": {"2048"}, "height": {"1024"},
		// Czarne tło: obszary bez danych mają wyglądać jak bezchmurne.
		"format": {"image/jpeg"}, "bgcolor": {"0x000000"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cloudsURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	// Serwer EUMETSAT rysuje obraz do kilkunastu sekund, dłużej niż pozwala wspólny klient; limit daje ctx.
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, cloudsMaxLen+1))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK || len(body) > cloudsMaxLen || !bytes.HasPrefix(body, []byte{0xff, 0xd8, 0xff}) {
		return nil, fmt.Errorf("chmury EUMETSAT: status %d, %d B, to nie jest JPEG", res.StatusCode, len(body))
	}
	return body, nil
}

func (s *Service) loadClouds(ctx context.Context) ([]byte, error) {
	path := filepath.Join(s.cacheDir, "clouds.jpg")
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < cloudsTTL {
		if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	img, err := s.fetchCloudImage(ctx)
	if err != nil {
		return nil, err
	}
	if os.MkdirAll(s.cacheDir, 0o755) == nil {
		_ = os.WriteFile(path, img, 0o644)
	}
	return img, nil
}

// HandleClouds returns the latest global infrared cloud mosaic (EUMETSAT) in an equirectangular projection.
func (s *Service) HandleClouds(w http.ResponseWriter, r *http.Request) {
	img, err := s.clouds.get(r.Context(), cloudsTTL, s.loadClouds)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Zdjęcia chmur EUMETSAT są chwilowo niedostępne.", err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=1800")
	_, _ = w.Write(img)
}

type auroraData struct {
	ForecastAt time.Time `json:"forecast_at"`
	// Grid holds one byte (0-100 %) per degree: rows from 90°N to 90°S, columns from 0° to 359°E.
	Grid     string   `json:"grid"`
	MaxKp    *float64 `json:"max_kp_24h"`
	InPoland string   `json:"in_poland"`
}

// auroraInPoland: from Kp 5 the glow can show low over the northern horizon at the Baltic coast,
// from Kp 7 it reaches the whole country.
func auroraInPoland(kp *float64) string {
	switch {
	case kp == nil:
		return "unknown"
	case *kp >= 7:
		return "country"
	case *kp >= 5:
		return "north"
	default:
		return "none"
	}
}

type kpRow struct {
	Time string  `json:"time_tag"`
	Kp   float64 `json:"kp"`
}

func maxKp(rows []kpRow, now time.Time) *float64 {
	var best *float64
	for _, row := range rows {
		t, err := time.Parse("2006-01-02T15:04:05", row.Time)
		if err != nil || !t.Add(3*time.Hour).After(now) || t.After(now.Add(24*time.Hour)) {
			continue
		}
		if best == nil || row.Kp > *best {
			v := row.Kp
			best = &v
		}
	}
	return best
}

func auroraGrid(points [][3]float64) (string, error) {
	grid := make([]byte, auroraCols*auroraRows)
	seen := 0
	for _, p := range points {
		col, row := int(p[0]), 90-int(p[1])
		if col < 0 || col >= auroraCols || row < 0 || row >= auroraRows {
			continue
		}
		grid[row*auroraCols+col] = byte(math.Max(0, math.Min(100, p[2])))
		seen++
	}
	if seen < len(grid)/2 {
		return "", errors.New("niepełna prognoza zorzy")
	}
	return base64.StdEncoding.EncodeToString(grid), nil
}

func (s *Service) loadAurora(ctx context.Context) (auroraData, error) {
	var raw struct {
		Forecast    string       `json:"Forecast Time"`
		Coordinates [][3]float64 `json:"coordinates"`
	}
	if err := s.fetchJSON(ctx, s.swpcBase+"/json/ovation_aurora_latest.json", nil, &raw); err != nil {
		return auroraData{}, err
	}
	grid, err := auroraGrid(raw.Coordinates)
	if err != nil {
		return auroraData{}, err
	}
	out := auroraData{Grid: grid}
	out.ForecastAt, _ = time.Parse(time.RFC3339, raw.Forecast)
	var rows []kpRow
	// Bez prognozy Kp zorza na globie nadal działa, tylko nie wiadomo, czy dotrze do Polski.
	if err := s.fetchJSON(ctx, s.swpcBase+"/products/noaa-planetary-k-index-forecast.json", nil, &rows); err == nil {
		out.MaxKp = maxKp(rows, time.Now().UTC())
	}
	out.InPoland = auroraInPoland(out.MaxKp)
	return out, nil
}

// HandleAurora returns the NOAA aurora forecast for the next hour and the highest Kp of the next 24 hours.
func (s *Service) HandleAurora(w http.ResponseWriter, r *http.Request) {
	data, err := s.aurora.get(r.Context(), auroraTTL, s.loadAurora)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Prognoza zorzy NOAA jest chwilowo niedostępna.", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, data)
}

// HandlePointWeather returns today's and tomorrow's hourly weather for the map centre, rounded to 0.1° (about 10 km).
func (s *Service) HandlePointWeather(w http.ResponseWriter, r *http.Request) {
	lat, errLat := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, errLon := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if errLat != nil || errLon != nil || !validLonLat(lon, lat) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane poprawne lat i lon.")
		return
	}
	q := url.Values{
		"latitude":  {strconv.FormatFloat(lat, 'f', 1, 64)},
		"longitude": {strconv.FormatFloat(lon, 'f', 1, 64)},
		"hourly": {"temperature_2m,precipitation,snowfall,snow_depth,weather_code,cloud_cover,visibility," +
			"wind_speed_10m,wind_direction_10m"},
		"timeformat":    {"unixtime"},
		"timezone":      {"UTC"},
		"past_days":     {"1"},
		"forecast_days": {"3"},
	}
	key := q.Encode()
	raw, ok := s.routeWeatherCache.Get(key)
	if !ok {
		var body struct {
			Hourly json.RawMessage `json:"hourly"`
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		err := s.fetchJSON(ctx, s.openMeteoURL+"?"+key, nil, &body)
		if err == nil && len(body.Hourly) == 0 {
			err = errors.New("prognoza bez godzin")
		}
		if err != nil {
			httpx.WriteError(w, http.StatusBadGateway, "Pogoda Open-Meteo jest chwilowo niedostępna.", err)
			return
		}
		raw = body.Hourly
		s.routeWeatherCache.Set(key, raw)
	}
	w.Header().Set("Cache-Control", "public, max-age=900")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"source": "Open-Meteo (CC BY 4.0)", "hourly": json.RawMessage(raw)})
}
