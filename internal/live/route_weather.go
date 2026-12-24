package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultOpenMeteoURL  = "https://api.open-meteo.com/v1/forecast"
	routeWeatherMaxAhead = 6 * 24 * time.Hour
	routeWeatherMaxPts   = 9
)

type routeWeatherRequest struct {
	Coordinates [][2]float64 `json:"coordinates"`
	DurationS   float64      `json:"duration_s"`
	DepartAt    *time.Time   `json:"depart_at"` // brak = teraz
}

type RouteWeatherPoint struct {
	Lon         float64   `json:"lon"`
	Lat         float64   `json:"lat"`
	Km          float64   `json:"km"`
	ETA         time.Time `json:"eta"`
	TempC       *float64  `json:"temp_c"`
	PrecipMM    *float64  `json:"precip_mm"`
	PrecipProb  *float64  `json:"precip_probability"`
	WindKmh     *float64  `json:"wind_kmh"`
	GustKmh     *float64  `json:"gust_kmh"`
	WeatherCode *float64  `json:"weather_code"`
}

// sampleRoute returns evenly spaced points: about one per 25 km, always with the start and the end.
func sampleRoute(coords [][2]float64) []RouteWeatherPoint {
	cum := make([]float64, len(coords))
	for i := 1; i < len(coords); i++ {
		cum[i] = cum[i-1] + haversineKm(coords[i-1][1], coords[i-1][0], coords[i][1], coords[i][0])
	}
	total := cum[len(cum)-1]
	n := max(2, min(routeWeatherMaxPts, int(math.Ceil(total/25))+1))
	out := make([]RouteWeatherPoint, 0, n)
	j := 0
	for i := range n {
		target := total * float64(i) / float64(n-1)
		for j < len(cum)-1 && cum[j] < target {
			j++
		}
		lon, lat := coords[j][0], coords[j][1]
		if j > 0 && cum[j] > cum[j-1] {
			f := (target - cum[j-1]) / (cum[j] - cum[j-1])
			lon = coords[j-1][0] + (lon-coords[j-1][0])*f
			lat = coords[j-1][1] + (lat-coords[j-1][1])*f
		}
		// Do usługi pogodowej trafia pozycja zaokrąglona do ok. 1 km, nie dokładny adres.
		out = append(out, RouteWeatherPoint{
			Lon: math.Round(lon*100) / 100, Lat: math.Round(lat*100) / 100,
			Km: math.Round(target*10) / 10,
		})
	}
	return out
}

type openMeteoHourly struct {
	Hourly struct {
		Time   []int64    `json:"time"`
		Temp   []*float64 `json:"temperature_2m"`
		Precip []*float64 `json:"precipitation"`
		Prob   []*float64 `json:"precipitation_probability"`
		Code   []*float64 `json:"weather_code"`
		Wind   []*float64 `json:"wind_speed_10m"`
		Gust   []*float64 `json:"wind_gusts_10m"`
	} `json:"hourly"`
}

func (s *Service) fetchForecast(ctx context.Context, pts []RouteWeatherPoint, from, to time.Time) ([]openMeteoHourly, error) {
	lats, lons := make([]string, len(pts)), make([]string, len(pts))
	for i, p := range pts {
		lats[i] = strconv.FormatFloat(p.Lat, 'f', 2, 64)
		lons[i] = strconv.FormatFloat(p.Lon, 'f', 2, 64)
	}
	const hour = "2006-01-02T15:04"
	q := url.Values{
		"latitude":   {strings.Join(lats, ",")},
		"longitude":  {strings.Join(lons, ",")},
		"hourly":     {"temperature_2m,precipitation,precipitation_probability,weather_code,wind_speed_10m,wind_gusts_10m"},
		"timeformat": {"unixtime"},
		"timezone":   {"UTC"},
		// Opad jest sumą z poprzedniej godziny, więc godzina po przyjeździe też jest potrzebna.
		"start_hour": {from.UTC().Truncate(time.Hour).Format(hour)},
		"end_hour":   {to.UTC().Truncate(time.Hour).Add(time.Hour).Format(hour)},
	}
	key := q.Encode()
	raw, ok := s.routeWeatherCache.Get(key)
	if !ok {
		var body json.RawMessage
		if err := s.fetchJSON(ctx, s.openMeteoURL+"?"+key, nil, &body); err != nil {
			return nil, err
		}
		raw = body
		s.routeWeatherCache.Set(key, raw)
	}
	var out []openMeteoHourly
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out) != len(pts) {
		return nil, fmt.Errorf("prognoza dla %d z %d punktów", len(out), len(pts))
	}
	return out, nil
}

func fillForecast(p *RouteWeatherPoint, f openMeteoHourly) {
	at := func(v []*float64, i int) *float64 {
		if i < 0 || i >= len(v) {
			return nil
		}
		return v[i]
	}
	nearest, during := -1, -1
	for i, t := range f.Hourly.Time {
		if nearest < 0 || math.Abs(float64(t-p.ETA.Unix())) < math.Abs(float64(f.Hourly.Time[nearest]-p.ETA.Unix())) {
			nearest = i
		}
		if during < 0 && t >= p.ETA.Unix() {
			during = i
		}
	}
	h := f.Hourly
	p.TempC, p.WeatherCode, p.WindKmh = at(h.Temp, nearest), at(h.Code, nearest), at(h.Wind, nearest)
	p.PrecipMM, p.PrecipProb, p.GustKmh = at(h.Precip, during), at(h.Prob, during), at(h.Gust, during)
}

// HandleRouteWeather returns the forecast along a route for the hour the driver gets to each place.
func (s *Service) HandleRouteWeather(w http.ResponseWriter, r *http.Request) {
	var req routeWeatherRequest
	if err := httpx.DecodeJSON(w, r, &req, 2<<20); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON lub zbyt duże żądanie")
		return
	}
	if len(req.Coordinates) < 2 || req.DurationS < 0 || req.DurationS > (3*24*time.Hour).Seconds() || math.IsNaN(req.DurationS) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagana trasa z co najmniej 2 punktami i czasem przejazdu do 3 dni.")
		return
	}
	for _, c := range req.Coordinates {
		if !validLonLat(c[0], c[1]) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne trasy.")
			return
		}
	}
	now := time.Now().UTC()
	depart := now
	if req.DepartAt != nil && req.DepartAt.After(now) {
		depart = req.DepartAt.UTC()
	}
	duration := time.Duration(req.DurationS * float64(time.Second))
	if depart.Add(duration).After(now.Add(routeWeatherMaxAhead)) {
		httpx.WriteError(w, http.StatusBadRequest, "Prognoza na trasie sięga 6 dni naprzód.")
		return
	}

	pts := sampleRoute(req.Coordinates)
	total := pts[len(pts)-1].Km
	for i := range pts {
		part := float64(i) / float64(len(pts)-1)
		if total > 0 {
			part = pts[i].Km / total
		}
		pts[i].ETA = depart.Add(time.Duration(part * float64(duration))).Truncate(time.Second)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	forecast, err := s.fetchForecast(ctx, pts, depart, depart.Add(duration))
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Prognoza Open-Meteo jest chwilowo niedostępna.", err)
		return
	}
	for i := range pts {
		fillForecast(&pts[i], forecast[i])
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"source":    "Open-Meteo (CC BY 4.0)",
		"depart_at": depart.Truncate(time.Second),
		"points":    pts,
	})
}
