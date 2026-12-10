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

const (
	defaultGiosBaseURL = "https://api.gios.gov.pl/pjp-api/v1/rest"
	giosCacheTTL       = 20 * time.Minute
)

type giosStationRaw struct {
	ID          int    `json:"Identyfikator stacji"`
	Code        string `json:"Kod stacji"`
	Name        string `json:"Nazwa stacji"`
	LatStr      string `json:"WGS84 φ N"`
	LonStr      string `json:"WGS84 λ E"`
	City        string `json:"Nazwa miasta"`
	Commune     string `json:"Gmina"`
	District    string `json:"Powiat"`
	Voivodeship string `json:"Województwo"`
	Street      string `json:"Ulica"`
}

type giosStationsPageResp struct {
	List       []giosStationRaw `json:"Lista stacji pomiarowych"`
	TotalPages int              `json:"totalPages"`
}

type giosIndexResp struct {
	AqIndex map[string]any `json:"AqIndex"`
}

func giosIndexColor(level int) string {
	switch level {
	case 0:
		return "#22c55e" // Bardzo dobry
	case 1:
		return "#84cc16" // Dobry
	case 2:
		return "#facc15" // Umiarkowany
	case 3:
		return "#f97316" // Dostateczny
	case 4:
		return "#ef4444" // Zły
	case 5:
		return "#991b1b" // Bardzo zły
	default:
		return "#64748b" // Brak indeksu
	}
}

func giosStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

func giosInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return -1
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err == nil {
			return n
		}
	}
	return -1
}

func (s *Service) fetchGiosStations(ctx context.Context) ([]giosStationRaw, error) {
	headers := map[string]string{"Accept": "application/ld+json, */*"}
	var all []giosStationRaw
	for page := 0; page < 10; page++ {
		var resp giosStationsPageResp
		u := fmt.Sprintf("%s/station/findAll?size=200&page=%d", s.giosBaseURL, page)
		if err := s.fetchJSON(ctx, u, headers, &resp); err != nil {
			if len(all) > 0 {
				break
			}
			return nil, err
		}
		all = append(all, resp.List...)
		if len(resp.List) == 0 || page+1 >= resp.TotalPages {
			break
		}
	}
	return all, nil
}

func (s *Service) fetchAllAirQuality(ctx context.Context) ([]GeoJSONFeature, error) {
	stations, err := s.fetchGiosStations(ctx)
	if err != nil {
		return nil, err
	}

	type workItem struct {
		st  giosStationRaw
		lon float64
		lat float64
	}
	items := make([]workItem, 0, len(stations))
	for _, st := range stations {
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(st.LatStr), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(st.LonStr), 64)
		if err1 != nil || err2 != nil || !validLonLat(lon, lat) {
			continue
		}
		items = append(items, workItem{st: st, lon: lon, lat: lat})
	}

	jobs := make(chan workItem, len(items))
	for _, it := range items {
		jobs <- it
	}
	close(jobs)

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		features = make([]GeoJSONFeature, 0, len(items))
	)

	workers := 14
	if len(items) < workers {
		workers = len(items)
	}
	if workers < 1 {
		workers = 1
	}

	for wIdx := 0; wIdx < workers; wIdx++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				if ctx.Err() != nil {
					return
				}
				var idxResp giosIndexResp
				u := fmt.Sprintf("%s/aqindex/getIndex/%d", s.giosBaseURL, it.st.ID)
				err := s.fetchJSON(ctx, u, map[string]string{"Accept": "application/ld+json, */*"}, &idxResp)

				level := -1
				label := "Brak danych"
				calcDate := ""
				pm10 := ""
				pm25 := ""
				no2 := ""
				o3 := ""
				so2 := ""
				if err == nil && idxResp.AqIndex != nil {
					m := idxResp.AqIndex
					level = giosInt(m, "Wartość indeksu")
					if lbl := giosStr(m, "Nazwa kategorii indeksu"); lbl != "" {
						label = lbl
					}
					calcDate = giosStr(m, "Data wykonania obliczeń indeksu")
					pm10 = giosStr(m, "Nazwa kategorii indeksu dla wskażnika PM10")
					if pm10 == "" {
						pm10 = giosStr(m, "Nazwa kategorii indeksu dla wskaźnika PM10")
					}
					pm25 = giosStr(m, "Nazwa kategorii indeksu dla wskażnika PM2.5")
					if pm25 == "" {
						pm25 = giosStr(m, "Nazwa kategorii indeksu dla wskaźnika PM2.5")
					}
					no2 = giosStr(m, "Nazwa kategorii indeksu dla wskażnika NO2")
					if no2 == "" {
						no2 = giosStr(m, "Nazwa kategorii indeksu dla wskaźnika NO2")
					}
					o3 = giosStr(m, "Nazwa kategorii indeksu dla wskażnika O3")
					if o3 == "" {
						o3 = giosStr(m, "Nazwa kategorii indeksu dla wskaźnika O3")
					}
					so2 = giosStr(m, "Nazwa kategorii indeksu dla wskażnika SO2")
					if so2 == "" {
						so2 = giosStr(m, "Nazwa kategorii indeksu dla wskaźnika SO2")
					}
				}

				feat := GeoJSONFeature{
					Type: "Feature",
					ID:   fmt.Sprintf("gios:%d", it.st.ID),
					Geometry: GeoJSONGeometry{
						Type:        "Point",
						Coordinates: []float64{it.lon, it.lat},
					},
					Properties: map[string]any{
						"station_id":  it.st.ID,
						"code":        it.st.Code,
						"name":        it.st.Name,
						"city":        it.st.City,
						"voivodeship": it.st.Voivodeship,
						"street":      it.st.Street,
						"index_level": level,
						"index_label": label,
						"index_color": giosIndexColor(level),
						"pm10_label":  pm10,
						"pm25_label":  pm25,
						"no2_label":   no2,
						"o3_label":    o3,
						"so2_label":   so2,
						"measured_at": calcDate,
						"source":      "GIOŚ — Główny Inspektorat Ochrony Środowiska",
					},
				}
				mu.Lock()
				features = append(features, feat)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return features, nil
}

// HandleAirQuality serves live Polish Air Quality Index (AQI) stations from GIOŚ (20-min cache).
func (s *Service) HandleAirQuality(w http.ResponseWriter, r *http.Request) {
	if cached, ok := s.airQualityCache.Get("all"); ok {
		w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	features, err := s.fetchAllAirQuality(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się pobrać danych jakości powietrza z GIOŚ.")
		return
	}

	payload := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "GIOŚ — Główny Inspektorat Ochrony Środowiska",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji jakości powietrza.")
		return
	}
	s.airQualityCache.Set("all", encoded)
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(encoded)
}
