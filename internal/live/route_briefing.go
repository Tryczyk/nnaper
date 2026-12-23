package live

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

type RouteBriefingRequest struct {
	Coordinates [][2]float64 `json:"coordinates"`
}

type RouteBriefingCamera struct {
	Category        string  `json:"category"`
	MeasurementType string  `json:"measurement_type"` // "sectional" | "point"
	Label           string  `json:"label"`
	Name            string  `json:"name"`
	RoadRef         string  `json:"road_ref,omitempty"`
	Locality        string  `json:"locality,omitempty"`
	Maxspeed        string  `json:"maxspeed,omitempty"`
	SectionLengthM  int     `json:"section_length_m,omitempty"`
	DeviceModel     string  `json:"device_model,omitempty"`
	Source          string  `json:"source"`
	Lon             float64 `json:"lon"`
	Lat             float64 `json:"lat"`
	KmFromStart     float64 `json:"km_from_start"`
	DistanceM       float64 `json:"distance_m"`
	OnRoute         bool    `json:"on_route"`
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
	TotalKm            float64                `json:"total_km"`
	TotalCamerasCount  int                    `json:"total_cameras_count"`
	PointCamerasCount  int                    `json:"point_cameras_count"`
	SpeedCamerasCount  int                    `json:"speed_cameras_count"`
	OPPCount           int                    `json:"opp_count"`
	RedLightCount      int                    `json:"red_light_count"`
	NearbyCamerasCount int                    `json:"nearby_cameras_count"`
	Cameras            []RouteBriefingCamera  `json:"cameras"`
	NearbyCameras      []RouteBriefingCamera  `json:"nearby_cameras,omitempty"`
	WeatherPoints      []RouteBriefingWeather `json:"weather_points"`
	Warnings           []RouteBriefingWarning `json:"warnings"`
}

type rawBriefingHit struct {
	groupKey    string
	category    string
	name        string
	roadRef     string
	locality    string
	maxspeed    string
	deviceModel string
	direction   string
	canardRef   string
	operator    string
	manMade     string
	enforcement string
	hasSign     bool
	source      string
	geomType    string
	lon         float64
	lat         float64
	frac        float64
	distM       float64
	overlapM    float64
	sectionLenM float64
}

var oppWaySuffixRe = regexp.MustCompile(`:w\d+$`)

var nonEnforcementOperatorRe = regexp.MustCompile(`(?i)\b(tristar|gddkia|zdiz|zarz[aą]d dr[oó]g|utrzymanie|via ?toll|e-?toll)\b`)
var canardAuthorityRe = regexp.MustCompile(`(?i)\b(canard|gitd|g[łl][oó]wny inspektorat transportu)\b`)

// HandleRouteBriefing analyzes a planned route polyline and returns a driver briefing:
// verified speed cameras, OPP sections, and RedLight intersections split into on-route vs nearby,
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
	sampled := downsampleRouteCoords(valid, 2500)

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	resp := RouteBriefingResponse{
		TotalKm:       math.Round(totalKm*10) / 10,
		Cameras:       []RouteBriefingCamera{},
		NearbyCameras: []RouteBriefingCamera{},
		WeatherPoints: []RouteBriefingWeather{},
		Warnings:      []RouteBriefingWarning{},
	}

	// 1. PostGIS route-geometry scan for CANARD + OSM point cameras (speed_camera, red_light) and sectional OPP (average_speed)
	if s.pool != nil {
		onRoute, err := s.queryRouteEnforcementCameras(ctx, sampled, totalKm)
		if err == nil {
			resp.Cameras = onRoute
			resp.TotalCamerasCount = len(onRoute)
			for _, c := range onRoute {
				switch c.Category {
				case "speed_camera":
					resp.SpeedCamerasCount++
					resp.PointCamerasCount++
				case "average_speed":
					resp.OPPCount++
				case "red_light":
					resp.RedLightCount++
					resp.PointCamerasCount++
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

func (s *Service) queryRouteEnforcementCameras(
	ctx context.Context,
	coords [][2]float64,
	totalKm float64,
) ([]RouteBriefingCamera, error) {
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
			SELECT
				ST_GeomFromText($1, 4326) AS g,
				ST_Buffer(ST_GeomFromText($1, 4326)::geography, 12) AS corridor12
		),
		canard_hits AS (
			SELECT
				COALESCE(c.external_id, '') AS ext_id,
				c.category,
				COALESCE(c.name, '') AS name,
				COALESCE(c.road_ref, '') AS road_ref,
				COALESCE(c.locality, '') AS locality,
				COALESCE(c.maxspeed, '') AS maxspeed,
				COALESCE(c.device_model, '') AS device_model,
				COALESCE(c.direction, COALESCE(c.tags->>'direction', '')) AS direction,
				COALESCE(c.canard_ref, COALESCE(c.tags->>'ref:canard', c.tags->>'ref:gitd', COALESCE(c.tags->>'ref', ''))) AS canard_ref,
				COALESCE(c.tags->>'operator', '') AS operator,
				COALESCE(c.tags->>'man_made', '') AS man_made,
				COALESCE(c.tags->>'enforcement', '') AS enforcement,
				(COALESCE(c.maxspeed, '') <> '' OR COALESCE(c.tags->>'maxspeed', '') <> '' OR COALESCE(c.tags->>'relation_id', '') <> '' OR c.source = 'canard_seed' OR c.source = 'canard_import') AS has_sign,
				CASE
					WHEN c.source IN ('canard_seed', 'canard_import') THEN 'CANARD GITD'
					WHEN COALESCE(c.canard_ref, '') <> '' OR COALESCE(c.tags->>'operator', '') ~* 'canard|gitd|inspekcja' THEN 'CANARD (OSM)'
					ELSE 'OpenStreetMap'
				END AS source,
				GeometryType(c.geom) AS geom_type,
				ST_X(ST_ClosestPoint(c.geom, r.g)) AS lon,
				ST_Y(ST_ClosestPoint(c.geom, r.g)) AS lat,
				ST_LineLocatePoint(r.g, ST_ClosestPoint(c.geom, r.g)) AS frac,
				ST_Distance(c.geom::geography, r.g::geography) AS dist_m,
				CASE
					WHEN GeometryType(c.geom) LIKE '%LINESTRING%'
						THEN ST_Length(ST_Intersection(c.geom::geography, r.corridor12))
					ELSE 0
				END AS overlap_m,
				COALESCE(NULLIF(regexp_replace(COALESCE(c.tags->>'length', ''), '[^0-9.]', '', 'g'), '')::double precision, ST_Length(c.geom::geography)) AS section_len_m
			FROM canard_devices c
			CROSS JOIN route r
			WHERE c.is_active = TRUE
			  AND c.category IN ('speed_camera', 'average_speed', 'red_light')
			  AND c.geom && ST_Expand(r.g, 0.00035)
			  AND ST_DWithin(c.geom::geography, r.g::geography, 20)
		),
		osm_hits AS (
			SELECT
				COALESCE(
					CASE WHEN COALESCE(i.tags->>'relation_id', '') <> '' THEN 'osm:rel:' || (i.tags->>'relation_id') ELSE 'osm:' || i.osm_type || ':' || i.osm_id::text END,
					''
				) AS ext_id,
				i.category,
				COALESCE(i.name, '') AS name,
				COALESCE(i.tags->>'ref', i.tags->>'road_ref', '') AS road_ref,
				COALESCE(i.tags->>'addr:city', i.tags->>'is_in:city', '') AS locality,
				COALESCE(i.maxspeed, COALESCE(i.tags->>'maxspeed', '')) AS maxspeed,
				COALESCE(i.tags->>'device:model', i.tags->>'camera:type', '') AS device_model,
				COALESCE(i.tags->>'direction', '') AS direction,
				COALESCE(i.tags->>'ref:canard', i.tags->>'ref:gitd', COALESCE(i.tags->>'ref', '')) AS canard_ref,
				COALESCE(i.tags->>'operator', '') AS operator,
				COALESCE(i.tags->>'man_made', '') AS man_made,
				COALESCE(i.tags->>'enforcement', '') AS enforcement,
				(COALESCE(i.maxspeed, '') <> '' OR COALESCE(i.tags->>'maxspeed', '') <> '' OR COALESCE(i.tags->>'relation_id', '') <> '') AS has_sign,
				CASE
					WHEN COALESCE(i.tags->>'ref:canard', '') <> '' OR COALESCE(i.tags->>'operator', '') ~* 'canard|gitd|inspekcja'
						THEN 'CANARD (OSM)'
					ELSE 'OpenStreetMap'
				END AS source,
				GeometryType(i.geom) AS geom_type,
				ST_X(ST_ClosestPoint(i.geom, r.g)) AS lon,
				ST_Y(ST_ClosestPoint(i.geom, r.g)) AS lat,
				ST_LineLocatePoint(r.g, ST_ClosestPoint(i.geom, r.g)) AS frac,
				ST_Distance(i.geom::geography, r.g::geography) AS dist_m,
				CASE
					WHEN GeometryType(i.geom) LIKE '%LINESTRING%'
						THEN ST_Length(ST_Intersection(i.geom::geography, r.corridor12))
					ELSE 0
				END AS overlap_m,
				COALESCE(NULLIF(regexp_replace(COALESCE(i.tags->>'length', ''), '[^0-9.]', '', 'g'), '')::double precision, ST_Length(i.geom::geography)) AS section_len_m
			FROM osm_infrastructure i
			CROSS JOIN route r
			WHERE i.category IN ('speed_camera', 'average_speed', 'red_light')
			  AND i.geom && ST_Expand(r.g, 0.00035)
			  AND ST_DWithin(i.geom::geography, r.g::geography, 20)
			  AND NOT EXISTS (
				SELECT 1 FROM canard_devices cd
				WHERE cd.is_active = TRUE
				  AND cd.category = i.category
				  AND ST_DWithin(cd.geom, i.geom, 0.0018)
				  AND ST_DWithin(cd.geom::geography, i.geom::geography, 120)
			  )
		),
		combined AS (
			SELECT * FROM canard_hits
			UNION ALL
			SELECT * FROM osm_hits
		)
		SELECT ext_id, category, name, road_ref, locality, maxspeed, device_model, direction,
		       canard_ref, operator, man_made, enforcement, has_sign, source, geom_type,
		       lon, lat, frac, dist_m, overlap_m, section_len_m
		FROM combined
		ORDER BY frac ASC, dist_m ASC
		LIMIT 150;
	`

	rows, err := s.pool.Query(ctx, sqlQuery, wkt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hits := make([]rawBriefingHit, 0, 16)
	for rows.Next() {
		var h rawBriefingHit
		var extID string
		if err := rows.Scan(
			&extID, &h.category, &h.name, &h.roadRef, &h.locality, &h.maxspeed,
			&h.deviceModel, &h.direction, &h.canardRef, &h.operator, &h.manMade,
			&h.enforcement, &h.hasSign, &h.source, &h.geomType,
			&h.lon, &h.lat, &h.frac, &h.distM, &h.overlapM, &h.sectionLenM,
		); err != nil {
			continue
		}
		h.groupKey = normalizeEnforcementGroupKey(extID, h.category, h.name, h.roadRef, h.canardRef)
		hits = append(hits, h)
	}

	onRoute := classifyAndDeduplicateBriefingHits(hits, coords, totalKm)
	return onRoute, nil
}

func normalizeEnforcementGroupKey(extID, category, name, roadRef, canardRef string) string {
	base := oppWaySuffixRe.ReplaceAllString(strings.TrimSpace(extID), "")
	if category == "average_speed" {
		// Group dual-carriageway or multi-way CANARD OPP sections sharing an official CANARD ref (e.g. PLN.O.2.014)
		for _, code := range []string{canardRef, roadRef} {
			trimmed := strings.ToUpper(strings.TrimSpace(code))
			if strings.HasPrefix(trimmed, "PLN.") {
				return category + "|canard:" + trimmed
			}
		}
		if strings.HasPrefix(base, "osm:rel:") || strings.HasPrefix(base, "canard-seed:") {
			return category + "|" + base
		}
		cleanName := strings.ToLower(strings.TrimSpace(name))
		if cleanName != "" && cleanName != "odcinkowy pomiar prędkości" {
			return category + "|name:" + cleanName + "|" + strings.ToLower(strings.TrimSpace(roadRef))
		}
	}
	if base != "" {
		return category + "|" + base
	}
	return ""
}

func isEligibleEnforcementCamera(h rawBriefingHit) bool {
	if nonEnforcementOperatorRe.MatchString(h.operator) || nonEnforcementOperatorRe.MatchString(h.deviceModel) || nonEnforcementOperatorRe.MatchString(h.name) {
		return false
	}
	isVerifiedCanard := h.source == "CANARD GITD" || h.canardRef != "" || canardAuthorityRe.MatchString(h.operator)
	if strings.EqualFold(h.manMade, "monitoring_station") && !isVerifiedCanard && h.enforcement == "" {
		return false
	}
	// Reject unverified side speed-camera nodes that lack both a speed-limit sign (maxspeed / enforcement relation)
	// and any CANARD/GITD attribution (typical ANPR/telemetry/municipal portals tagged bare highway=speed_camera).
	if h.category == "speed_camera" && !isVerifiedCanard && !h.hasSign && strings.TrimSpace(h.maxspeed) == "" && h.enforcement != "maxspeed" {
		return false
	}
	return true
}

func isCameraOnRouteGeometry(h rawBriefingHit, coords [][2]float64) bool {
	isLine := strings.Contains(strings.ToUpper(h.geomType), "LINESTRING")
	switch h.category {
	case "average_speed":
		if isLine {
			return h.distM <= 12.0 && h.overlapM >= 50.0
		}
		return h.distM <= 15.0 && cameraAxisAlignedWithRoute(coords, h.frac, h.direction)

	case "red_light":
		return h.distM <= 20.0 && cameraAxisAlignedWithRoute(coords, h.frac, h.direction)

	default: // speed_camera
		return h.distM <= 15.0 && cameraAxisAlignedWithRoute(coords, h.frac, h.direction)
	}
}

func classifyAndDeduplicateBriefingHits(
	hits []rawBriefingHit,
	coords [][2]float64,
	totalKm float64,
) []RouteBriefingCamera {
	// Merge multi-segment records sharing a groupKey (e.g. multi-way OPP relations or CANARD PLN.O.* code):
	// sum overlapM on close segments (<= 12m), keep minimum distM and earliest frac along the route.
	merged := make([]rawBriefingHit, 0, len(hits))
	groupIdx := make(map[string]int, len(hits))

	for _, h := range hits {
		if !isEligibleEnforcementCamera(h) {
			continue
		}
		if h.groupKey != "" {
			if idx, exists := groupIdx[h.groupKey]; exists {
				prev := &merged[idx]
				if h.distM <= 12.0 {
					prev.overlapM += h.overlapM
				}
				if h.sectionLenM > prev.sectionLenM {
					prev.sectionLenM = h.sectionLenM
				}
				if h.distM < prev.distM {
					prev.distM = h.distM
					prev.lon = h.lon
					prev.lat = h.lat
				}
				if h.distM <= 12.0 && h.frac < prev.frac {
					prev.frac = h.frac
				}
				if prev.maxspeed == "" && h.maxspeed != "" {
					prev.maxspeed = h.maxspeed
				}
				if prev.roadRef == "" && h.roadRef != "" {
					prev.roadRef = h.roadRef
				}
				continue
			}
			groupIdx[h.groupKey] = len(merged)
		}
		merged = append(merged, h)
	}

	onRoute := make([]RouteBriefingCamera, 0, len(merged))

	toCam := func(h rawBriefingHit) RouteBriefingCamera {
		c := RouteBriefingCamera{
			Category:        h.category,
			MeasurementType: "point",
			Name:            h.name,
			RoadRef:         h.roadRef,
			Locality:        h.locality,
			Maxspeed:        h.maxspeed,
			DeviceModel:     h.deviceModel,
			Source:          h.source,
			Lon:             h.lon,
			Lat:             h.lat,
			KmFromStart:     math.Round(h.frac*totalKm*10) / 10,
			DistanceM:       math.Round(h.distM),
			OnRoute:         true,
		}
		switch c.Category {
		case "speed_camera":
			c.Label = "Fotoradar punktowy"
			if c.Name == "" {
				c.Name = "Fotoradar punktowy"
			}
		case "average_speed":
			c.MeasurementType = "sectional"
			c.Label = "Odcinkowy (OPP)"
			if c.Name == "" {
				c.Name = "Odcinkowy pomiar prędkości"
			}
			secLen := h.sectionLenM
			if secLen <= 0 {
				secLen = h.overlapM
			}
			if secLen >= 50 {
				c.SectionLengthM = int(math.Round(secLen))
			}
		case "red_light":
			c.Label = "RedLight (punktowy)"
			if c.Name == "" {
				c.Name = "Kamera RedLight"
			}
		}
		return c
	}

	isSpatialDup := func(list []RouteBriefingCamera, cand RouteBriefingCamera, radiusKm float64) bool {
		for _, prev := range list {
			if prev.Category == cand.Category && haversineKm(prev.Lat, prev.Lon, cand.Lat, cand.Lon) < radiusKm {
				return true
			}
			if cand.Category == "average_speed" && prev.Category == "average_speed" &&
				cand.RoadRef != "" && strings.EqualFold(prev.RoadRef, cand.RoadRef) &&
				strings.HasPrefix(strings.ToUpper(cand.RoadRef), "PLN.") {
				return true
			}
		}
		return false
	}

	for _, h := range merged {
		if isCameraOnRouteGeometry(h, coords) {
			cam := toCam(h)
			if !isSpatialDup(onRoute, cam, 0.16) {
				onRoute = append(onRoute, cam)
			}
		}
	}

	sort.Slice(onRoute, func(i, j int) bool { return onRoute[i].KmFromStart < onRoute[j].KmFromStart })
	return onRoute
}

// cameraAxisAlignedWithRoute checks whether an OSM `direction` tag (if numeric compass degrees)
// aligns with the route's travel axis (either front-facing or rear-facing, <= 48° off axis).
// Cameras pointing perpendicularly (cross-street enforcement at an intersection) return false.
func cameraAxisAlignedWithRoute(coords [][2]float64, frac float64, rawDir string) bool {
	s := strings.TrimSpace(rawDir)
	if s == "" || len(coords) < 2 {
		return true
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' || r == '/' })
	var azimuths []float64
	for _, p := range parts {
		p = strings.TrimSpace(p)
		switch strings.ToUpper(p) {
		case "N":
			azimuths = append(azimuths, 0)
		case "NE":
			azimuths = append(azimuths, 45)
		case "E":
			azimuths = append(azimuths, 90)
		case "SE":
			azimuths = append(azimuths, 135)
		case "S":
			azimuths = append(azimuths, 180)
		case "SW":
			azimuths = append(azimuths, 225)
		case "W":
			azimuths = append(azimuths, 270)
		case "NW":
			azimuths = append(azimuths, 315)
		default:
			if deg, err := strconv.ParseFloat(strings.TrimSuffix(p, "°"), 64); err == nil && deg >= 0 && deg <= 360 {
				azimuths = append(azimuths, deg)
			}
		}
	}
	if len(azimuths) == 0 {
		return true
	}

	routeBearing := routeBearingAtFraction(coords, frac)
	for _, az := range azimuths {
		diff := math.Mod(math.Abs(az-routeBearing), 360)
		if diff > 180 {
			diff = 360 - diff
		}
		// Front-facing (~180° from travel) or rear-facing (~0° from travel) are both <= 48° from the road axis
		axisDiff := math.Min(diff, math.Abs(180-diff))
		if axisDiff <= 48.0 {
			return true
		}
	}
	return false
}

func routeBearingAtFraction(coords [][2]float64, frac float64) float64 {
	if len(coords) < 2 {
		return 0
	}
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	idx := int(math.Round(frac * float64(len(coords)-1)))
	i0 := idx - 1
	i1 := idx + 1
	if i0 < 0 {
		i0 = 0
	}
	if i1 >= len(coords) {
		i1 = len(coords) - 1
	}
	if i0 == i1 {
		if i0 > 0 {
			i0--
		} else if i1+1 < len(coords) {
			i1++
		}
	}
	return compassBearingDeg(coords[i0][1], coords[i0][0], coords[i1][1], coords[i1][0])
}

func compassBearingDeg(lat1, lon1, lat2, lon2 float64) float64 {
	phi1 := lat1 * math.Pi / 180.0
	phi2 := lat2 * math.Pi / 180.0
	dLam := (lon2 - lon1) * math.Pi / 180.0
	y := math.Sin(dLam) * math.Cos(phi2)
	x := math.Cos(phi1)*math.Sin(phi2) - math.Sin(phi1)*math.Cos(phi2)*math.Cos(dLam)
	brng := math.Atan2(y, x) * 180.0 / math.Pi
	return math.Mod(brng+360.0, 360.0)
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
