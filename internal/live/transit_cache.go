package live

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultSzczecinVehURL   = "https://www.zditm.szczecin.pl/api/v1/vehicles"
	defaultSzczecinStopsURL = "https://www.zditm.szczecin.pl/api/v1/stops"
	defaultSzczecinDepBase  = "https://www.zditm.szczecin.pl/api/v1/displays"
	defaultGdanskStopsURL   = "https://ckan.multimediagdansk.pl/dataset/c24aa637-3619-4dc2-a171-a23eec8f2172/resource/4c4025f0-01bf-41f7-a39f-d156d201b82b/download/stops.json"
	defaultGdanskDepBase    = "https://ckan2.multimediagdansk.pl/departures"
	defaultGdyniaStopsURL   = "http://api.zdiz.gdynia.pl/pt/stops"
	defaultGdyniaDelaysBase = "https://api.zdiz.gdynia.pl/pt/delays"
	defaultPoznanRTURL      = "https://www.ztm.poznan.pl/pl/dla-deweloperow/getGtfsRtFile?file=vehicle_positions.pb"
	defaultKrakowRTTramsURL = "https://gtfs.ztp.krakow.pl/VehiclePositions_T.pb"
	defaultKrakowRTBusesURL = "https://gtfs.ztp.krakow.pl/VehiclePositions_A.pb"
	defaultKrakowRTMobURL   = "https://gtfs.ztp.krakow.pl/VehiclePositions_M.pb"
	defaultKrakowTUTramsURL = "https://gtfs.ztp.krakow.pl/TripUpdates_T.pb"
	defaultKrakowTUBusesURL = "https://gtfs.ztp.krakow.pl/TripUpdates_A.pb"
	defaultTorunRTURL       = "https://gtfs.um.torun.pl/gtfs-rt/vehicle-positions.pb"
	defaultLegnicaRTURL     = "https://gtfs.legnica.eu/realtime/vehicle_positions_RG.bin"
	maxTransitResponse      = 6000
	maxTransitStopsResponse = 900
)

var (
	bboxGdansk   = BBox{18.30, 54.20, 19.00, 54.52}
	bboxGdynia   = BBox{18.18, 54.32, 18.62, 54.65}
	bboxSzczecin = BBox{14.30, 53.28, 14.85, 53.60}
	bboxPoznan   = BBox{16.45, 52.14, 17.30, 52.60}
	bboxKrakow   = BBox{19.55, 49.85, 20.38, 50.25}
	bboxTorun    = BBox{18.46, 52.92, 18.92, 53.14}
	bboxLegnica  = BBox{16.05, 51.14, 16.30, 51.28}
)

type ztmGdanskGPSResp struct {
	LastUpdate string `json:"lastUpdate"`
	Vehicles   []struct {
		RouteShortName string  `json:"routeShortName"`
		Headsign       string  `json:"headsign"`
		VehicleCode    string  `json:"vehicleCode"`
		TripID         int     `json:"tripId"`
		Speed          float64 `json:"speed"`
		Delay          int     `json:"delay"`
		Lat            float64 `json:"lat"`
		Lon            float64 `json:"lon"`
		Direction      float64 `json:"direction"`
	} `json:"vehicles"`
}

type szczecinVehiclesResp struct {
	Data []struct {
		LineNumber      string  `json:"line_number"`
		VehicleType     string  `json:"vehicle_type"`
		VehicleNumber   string  `json:"vehicle_number"`
		VehicleModel    string  `json:"vehicle_model"`
		VehicleOperator string  `json:"vehicle_operator"`
		LowFloor        bool    `json:"vehicle_low_floor"`
		Direction       string  `json:"direction"`
		PreviousStop    string  `json:"previous_stop"`
		NextStop        string  `json:"next_stop"`
		Lat             float64 `json:"latitude"`
		Lon             float64 `json:"longitude"`
		Bearing         float64 `json:"bearing"`
		Velocity        float64 `json:"velocity"`
		Punctuality     int     `json:"punctuality"` // minutes (- = delayed, + = early in ZDiTM)
	} `json:"data"`
}

type simpleStopEntry struct {
	FeedID string
	StopID string
	Code   string
	Name   string
	City   string
	Lat    float64
	Lon    float64
	IsRail bool
}

func (s *Service) fetchBinary(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func formatDelaySecPL(delaySec int) string {
	if delaySec >= 60 {
		return fmt.Sprintf("+%d min opóźnienia", delaySec/60)
	}
	if delaySec <= -60 {
		return fmt.Sprintf("%d min przed czasem", delaySec/60)
	}
	return "Punktualnie"
}

func isRoadTransitKind(vKind string) bool {
	vk := strings.ToLower(strings.TrimSpace(vKind))
	return vk != "pociąg" && vk != "tramwaj" && vk != "metro" && vk != "prom"
}

func (s *Service) fetchOSRMChunk(ctx context.Context, baseURL string, stops [][]float64) ([][]float64, bool) {
	if baseURL == "" || len(stops) < 2 {
		return nil, false
	}
	parts := make([]string, len(stops))
	for i, pt := range stops {
		parts[i] = fmt.Sprintf("%.5f,%.5f", pt[0], pt[1])
	}
	u := fmt.Sprintf("%s/route/v1/driving/%s?overview=full&geometries=geojson&continue_straight=false",
		strings.TrimRight(baseURL, "/"), strings.Join(parts, ";"))
	var resp struct {
		Code      string `json:"code"`
		Waypoints []struct {
			Distance float64 `json:"distance"`
		} `json:"waypoints"`
		Routes []struct {
			Geometry struct {
				Coordinates [][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"routes"`
	}
	if err := s.fetchJSON(ctx, u, nil, &resp); err != nil {
		return nil, false
	}
	if resp.Code != "Ok" || len(resp.Routes) == 0 || len(resp.Routes[0].Geometry.Coordinates) < 2 {
		return nil, false
	}
	for _, wp := range resp.Waypoints {
		if wp.Distance > 450 {
			return nil, false
		}
	}
	raw := resp.Routes[0].Geometry.Coordinates
	out := make([][]float64, 0, len(raw))
	for _, pt := range raw {
		if len(pt) >= 2 {
			out = append(out, []float64{roundCoord5(pt[0]), roundCoord5(pt[1])})
		}
	}
	return out, len(out) >= 2
}

func (s *Service) routeStopsAlongRoads(ctx context.Context, cacheKey string, stopCoords [][]float64) ([][]float64, bool) {
	if len(stopCoords) < 2 {
		return nil, false
	}
	if s.tripRouteCache != nil && cacheKey != "" {
		if cached, ok := s.tripRouteCache.Get(cacheKey); ok && len(cached) >= 2 {
			return cached, true
		}
	}
	const maxChunk = 40
	for _, base := range []string{s.osrmURL, s.osrmFallbackURL} {
		if base == "" {
			continue
		}
		rCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		var full [][]float64
		allOK := true
		for start := 0; start < len(stopCoords)-1; start += maxChunk - 1 {
			end := start + maxChunk
			if end > len(stopCoords) {
				end = len(stopCoords)
			}
			chunk, ok := s.fetchOSRMChunk(rCtx, base, stopCoords[start:end])
			if !ok {
				allOK = false
				break
			}
			if len(full) > 0 && len(chunk) > 0 {
				chunk = chunk[1:]
			}
			full = append(full, chunk...)
		}
		cancel()
		if allOK && len(full) >= 2 {
			if s.tripRouteCache != nil && cacheKey != "" {
				s.tripRouteCache.Set(cacheKey, full)
			}
			return full, true
		}
	}
	return nil, false
}
