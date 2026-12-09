package live

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

type RouteBriefingRequest struct {
	Coordinates [][2]float64 `json:"coordinates"`
}

type RouteBriefingCamera struct {
	Category    string  `json:"category"`
	Label       string  `json:"label"`
	Name        string  `json:"name"`
	RoadRef     string  `json:"road_ref,omitempty"`
	Locality    string  `json:"locality,omitempty"`
	Maxspeed    string  `json:"maxspeed,omitempty"`
	DeviceModel string  `json:"device_model,omitempty"`
	Source      string  `json:"source"`
	Lon         float64 `json:"lon"`
	Lat         float64 `json:"lat"`
	KmFromStart float64 `json:"km_from_start"`
}

type RouteBriefingWeather struct {
	Label        string  `json:"label"`
	Station      string  `json:"station"`
	TempC        float64 `json:"temp_c"`
	HasTemp      bool    `json:"has_temp"`
	WindKmh      float64 `json:"wind_kmh"`
	PrecipMM     float64 `json:"precip_mm"`
	PressureHPa  float64 `json:"pressure_hpa"`
	WarningLevel int     `json:"warning_level"`
	WarningEvent string  `json:"warning_event,omitempty"`
	WarningText  string  `json:"warning_text,omitempty"`
	DistanceKm   float64 `json:"distance_km"`
}

type RouteBriefingWarning struct {
	Level   int    `json:"level"`
	Event   string `json:"event"`
	Text    string `json:"text"`
	Station string `json:"station"`
}

type RouteBriefingResponse struct {
	TotalKm           float64                `json:"total_km"`
	SpeedCamerasCount int                    `json:"speed_cameras_count"`
	OPPCount          int                    `json:"opp_count"`
	RedLightCount     int                    `json:"red_light_count"`
	Cameras           []RouteBriefingCamera  `json:"cameras"`
	WeatherPoints     []RouteBriefingWeather `json:"weather_points"`
	Warnings          []RouteBriefingWarning `json:"warnings"`
}

// HandleRouteBriefing analyzes a planned route polyline and returns a muszejechac.pl-style
// driver briefing: speed cameras, OPP sections, RedLight intersections along the corridor (PostGIS),
// plus live IMGW-PIB weather conditions and active severe weather alerts along the route.
func (s *Service) HandleRouteBriefing(w http.ResponseWriter, r *http.Request) {
	var req RouteBriefingRequest
	if err := httpx.DecodeJSON(w, r, &req, 1<<20); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON dla raportu trasy.")
		return
	}
	if len(req.Coordinates) < 2 || len(req.Coordinates) > 25000 {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane od 2 do 25000 współrzędnych trasy.")
		return
	}

	valid := make([][2]float64, 0, len(req.Coordinates))
	for _, pt := range req.Coordinates {
		if validLonLat(pt[0], pt[1]) {
			valid = append(valid, pt)
		}
	}
	if len(valid) < 2 {
		httpx.WriteError(w, http.StatusBadRequest, "Za mało poprawnych współrzędnych trasy.")
		return
	}

	totalKm := computePolylineKm(valid)
	sampled := downsampleRouteCoords(valid, 400)

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	resp := RouteBriefingResponse{
		TotalKm:       math.Round(totalKm*10) / 10,
		Cameras:       []RouteBriefingCamera{},
		WeatherPoints: []RouteBriefingWeather{},
		Warnings:      []RouteBriefingWarning{},
	}

	// 1. PostGIS corridor scan for CANARD + OSM speed cameras, OPP, and RedLight cameras
	if s.pool != nil {
		cams, err := s.queryRouteEnforcementCameras(ctx, sampled, totalKm)
		if err == nil {
			resp.Cameras = cams
			for _, c := range cams {
				switch c.Category {
				case "speed_camera":
					resp.SpeedCamerasCount++
				case "average_speed":
					resp.OPPCount++
				case "red_light":
					resp.RedLightCount++
				}
			}
		}
	}

	// 2. Live IMGW-PIB weather & warnings at Start, Midpoint (>= 25 km), and Destination
	type samplePt struct {
		label string
		pt    [2]float64
	}
	weatherTargets := []samplePt{
		{label: "Start", pt: valid[0]},
	}
	if totalKm >= 25.0 && len(valid) >= 3 {
		weatherTargets = append(weatherTargets, samplePt{label: "Środek trasy", pt: valid[len(valid)/2]})
	}
	weatherTargets = append(weatherTargets, samplePt{label: "Cel", pt: valid[len(valid)-1]})

	seenStation := make(map[string]bool)
	seenWarn := make(map[string]bool)
	for _, tgt := range weatherTargets {
		st, err := s.NearestWeather(ctx, tgt.pt[0], tgt.pt[1])
		if err != nil || st == nil || st.DistanceKm > 250 {
			continue
		}
		if seenStation[st.StationID] {
			continue
		}
		seenStation[st.StationID] = true
		resp.WeatherPoints = append(resp.WeatherPoints, RouteBriefingWeather{
			Label:        tgt.label,
			Station:      st.Station,
			TempC:        st.TempC,
			HasTemp:      st.HasTemp,
			WindKmh:      st.WindKmh,
			PrecipMM:     st.PrecipMM,
			PressureHPa:  st.PressureHPa,
			WarningLevel: st.WarningLevel,
			WarningEvent: st.WarningEvent,
			WarningText:  st.WarningText,
			DistanceKm:   st.DistanceKm,
		})
		if st.WarningLevel > 0 && st.WarningEvent != "" {
			wKey := fmt.Sprintf("%d:%s", st.WarningLevel, st.WarningEvent)
			if !seenWarn[wKey] {
				seenWarn[wKey] = true
				resp.Warnings = append(resp.Warnings, RouteBriefingWarning{
					Level:   st.WarningLevel,
					Event:   st.WarningEvent,
					Text:    st.WarningText,
					Station: st.Station,
				})
			}
		}
	}

	w.Header().Set("Cache-Control", "private, max-age=30")
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Service) queryRouteEnforcementCameras(ctx context.Context, coords [][2]float64, totalKm float64) ([]RouteBriefingCamera, error) {
	var b strings.Builder
	b.Grow(len(coords) * 24)
	b.WriteString("LINESTRING(")
	for i, c := range coords {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%.6f %.6f", c[0], c[1])
	}
	b.WriteByte(')')
	wkt := b.String()

	const sqlQuery = `
		WITH route AS (
			SELECT ST_GeomFromText($1, 4326) AS g
		),
		canard_hits AS (
			SELECT
				c.category,
				COALESCE(c.name, '') AS name,
				COALESCE(c.road_ref, '') AS road_ref,
				COALESCE(c.locality, '') AS locality,
				COALESCE(c.maxspeed, '') AS maxspeed,
				COALESCE(c.device_model, '') AS device_model,
				'CANARD GITD'::text AS source,
				ST_X(ST_Centroid(c.geom)) AS lon,
				ST_Y(ST_Centroid(c.geom)) AS lat,
				ST_LineLocatePoint(r.g, ST_Centroid(c.geom)) AS frac
			FROM canard_devices c
			CROSS JOIN route r
			WHERE c.is_active = TRUE
			  AND c.category IN ('speed_camera', 'average_speed', 'red_light')
			  AND c.geom && ST_Expand(r.g, 0.002)
			  AND ST_DWithin(c.geom::geography, r.g::geography, 75)
		),
		osm_hits AS (
			SELECT
				i.category,
				COALESCE(i.name, '') AS name,
				COALESCE(i.tags->>'ref', i.tags->>'road_ref', '') AS road_ref,
				COALESCE(i.tags->>'addr:city', i.tags->>'is_in:city', '') AS locality,
				COALESCE(i.maxspeed, '') AS maxspeed,
				COALESCE(i.tags->>'device:model', i.tags->>'camera:type', '') AS device_model,
				CASE
					WHEN COALESCE(i.tags->>'ref:canard', '') <> '' OR COALESCE(i.tags->>'operator', '') ~* 'canard|gitd|inspekcja'
						THEN 'CANARD (OSM)'
					ELSE 'OpenStreetMap'
				END AS source,
				ST_X(ST_Centroid(i.geom)) AS lon,
				ST_Y(ST_Centroid(i.geom)) AS lat,
				ST_LineLocatePoint(r.g, ST_Centroid(i.geom)) AS frac
			FROM osm_infrastructure i
			CROSS JOIN route r
			WHERE i.category IN ('speed_camera', 'average_speed', 'red_light')
			  AND i.geom && ST_Expand(r.g, 0.002)
			  AND ST_DWithin(i.geom::geography, r.g::geography, 75)
			  AND NOT EXISTS (
				SELECT 1 FROM canard_devices cd
				WHERE cd.is_active = TRUE
				  AND cd.category = i.category
				  AND ST_DWithin(cd.geom, i.geom, 0.0015)
				  AND ST_DWithin(cd.geom::geography, i.geom::geography, 100)
			  )
		),
		combined AS (
			SELECT * FROM canard_hits
			UNION ALL
			SELECT * FROM osm_hits
		)
		SELECT category, name, road_ref, locality, maxspeed, device_model, source, lon, lat, frac
		FROM combined
		ORDER BY frac ASC
		LIMIT 100;
	`

	rows, err := s.pool.Query(ctx, sqlQuery, wkt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RouteBriefingCamera
	for rows.Next() {
		var c RouteBriefingCamera
		var frac float64
		if err := rows.Scan(&c.Category, &c.Name, &c.RoadRef, &c.Locality, &c.Maxspeed, &c.DeviceModel, &c.Source, &c.Lon, &c.Lat, &frac); err != nil {
			continue
		}
		c.KmFromStart = math.Round(frac*totalKm*10) / 10
		switch c.Category {
		case "speed_camera":
			c.Label = "Fotoradar"
			if c.Name == "" {
				c.Name = "Fotoradar"
			}
		case "average_speed":
			c.Label = "OPP"
			if c.Name == "" {
				c.Name = "Odcinkowy pomiar prędkości"
			}
		case "red_light":
			c.Label = "RedLight"
			if c.Name == "" {
				c.Name = "Kamera RedLight"
			}
		}
		// Deduplicate nearby identical category entries along overlapping OSM/CANARD ways
		dup := false
		for _, prev := range out {
			if prev.Category == c.Category && haversineKm(prev.Lat, prev.Lon, c.Lat, c.Lon) < 0.12 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].KmFromStart < out[j].KmFromStart })
	return out, nil
}

func computePolylineKm(coords [][2]float64) float64 {
	total := 0.0
	for i := 1; i < len(coords); i++ {
		total += haversineKm(coords[i-1][1], coords[i-1][0], coords[i][1], coords[i][0])
	}
	return total
}

func downsampleRouteCoords(coords [][2]float64, maxPts int) [][2]float64 {
	if len(coords) <= maxPts || maxPts < 2 {
		return coords
	}
	out := make([][2]float64, 0, maxPts)
	step := float64(len(coords)-1) / float64(maxPts-1)
	for i := 0; i < maxPts-1; i++ {
		out = append(out, coords[int(math.Round(float64(i)*step))])
	}
	out = append(out, coords[len(coords)-1])
	return out
}
