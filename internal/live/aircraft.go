package live

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

const (
	maxAircraftResponse = 2500
	adsbMaxRadiusNM     = 250.0
	adsbGridLatStepDeg  = 5.0
	maxAdsbGridCells    = 9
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

type adsbCell struct {
	Lat    float64
	Lon    float64
	DistNM int
}

// HandleAircraft serves live ADS-B aircraft positions covering the entire viewport bbox
// (or legacy lat/lon/dist_nm circle). Uses deterministic multi-cell tiling across adsb.lol /
// adsb.fi for regional & country views, and a globally cached OpenSky snapshot for continental
// and worldwide views so the entire screen is covered corner-to-corner.
func (s *Service) HandleAircraft(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawBBox := strings.TrimSpace(q.Get("bbox"))

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	// Legacy point+radius mode when bbox is omitted
	if rawBBox == "" {
		s.handleAircraftPoint(w, r, ctx)
		return
	}

	bbox := parseBBoxParam(rawBBox, BBox{
		MinLon: 13.5, MinLat: 49.0, MaxLon: 24.5, MaxLat: 55.5,
	})

	// Determine whether bbox fits in a single 250 NM circle, a small deterministic ADS-B grid (<= 6 cells),
	// or a continental/global view best served from the cached OpenSky global snapshot.
	halfDiagNM := bboxHalfDiagonalNM(bbox)
	var (
		features []GeoJSONFeature
		source   string
		err      error
	)

	if halfDiagNM <= 240.0 {
		cLon, cLat := bbox.Center()
		radius := int(math.Ceil(halfDiagNM*1.08/25.0) * 25)
		if radius < 25 {
			radius = 25
		}
		if radius > int(adsbMaxRadiusNM) {
			radius = int(adsbMaxRadiusNM)
		}
		var fc GeoJSONFeatureCollection
		fc, err = s.fetchADSBCellCached(ctx, adsbCell{
			Lat:    math.Round(cLat*2) / 2,
			Lon:    math.Round(cLon*2) / 2,
			DistNM: radius,
		}, 0)
		if err == nil {
			features = filterFeaturesToBBox(fc.Features, bbox)
			source = fc.Source
		}
	} else {
		cells := buildADSBCoverageCells(bbox)
		if len(cells) <= maxAdsbGridCells {
			features, source, err = s.fetchADSBCellsMerged(ctx, cells, bbox)
			if err != nil {
				// Fallback to global OpenSky snapshot if regional ADS-B providers fail
				var gFeats []GeoJSONFeature
				if gFeats, err = s.getGlobalOpenSkyAircraft(ctx); err == nil {
					features = filterFeaturesToBBox(gFeats, bbox)
					source = "OpenSky Network"
				}
			}
		} else {
			// Continental / worldwide view: use globally cached OpenSky snapshot (12k+ aircraft worldwide)
			var gFeats []GeoJSONFeature
			gFeats, err = s.getGlobalOpenSkyAircraft(ctx)
			if err == nil {
				features = filterFeaturesToBBox(gFeats, bbox)
				source = "OpenSky Network"
			} else {
				// Fallback if OpenSky is rate-limited: tile up to 6 center-most 250 NM ADS-B cells
				if len(cells) > maxAdsbGridCells {
					cells = selectCenterCells(cells, bbox, maxAdsbGridCells)
				}
				features, source, err = s.fetchADSBCellsMerged(ctx, cells, bbox)
			}
		}
	}

	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródła ADS-B (samoloty na żywo) są chwilowo niedostępne.")
		return
	}

	features = sampleAircraftUniformly(features, maxAircraftResponse)
	s.recordAircraftPositions(features)

	w.Header().Set("Cache-Control", "public, max-age=10")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   source,
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	})
}

func (s *Service) handleAircraftPoint(w http.ResponseWriter, r *http.Request, ctx context.Context) {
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
	} else if distNM > adsbMaxRadiusNM {
		distNM = adsbMaxRadiusNM
	}
	distBucket := int(math.Round(distNM/25) * 25)
	if distBucket < 25 {
		distBucket = 25
	}

	fc, err := s.fetchADSBCellCached(ctx, adsbCell{
		Lat:    math.Round(lat*2) / 2,
		Lon:    math.Round(lon*2) / 2,
		DistNM: distBucket,
	}, 0)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródła ADS-B (samoloty na żywo) są chwilowo niedostępne.")
		return
	}

	s.recordAircraftPositions(fc.Features)
	w.Header().Set("Cache-Control", "public, max-age=8")
	httpx.WriteJSON(w, http.StatusOK, fc)
}

func bboxHalfDiagonalNM(b BBox) float64 {
	latSpan := math.Abs(b.MaxLat - b.MinLat)
	lonSpan := math.Abs(b.MaxLon - b.MinLon)
	// Use the latitude closest to the equator in bbox for conservative (worst-case) lon distance in NM
	minAbsLat := math.Min(math.Abs(b.MinLat), math.Abs(b.MaxLat))
	if b.MinLat <= 0 && b.MaxLat >= 0 {
		minAbsLat = 0
	}
	cosLat := math.Max(0.2, math.Cos(minAbsLat*math.Pi/180.0))
	dLatNM := latSpan * 60.0
	dLonNM := lonSpan * 60.0 * cosLat
	return math.Hypot(dLatNM, dLonNM) / 2.0
}

// buildADSBCoverageCells divides bbox into deterministic overlapping 250 NM cells
// snapped to a fixed global grid so small pans hit the in-memory cell cache.
func buildADSBCoverageCells(b BBox) []adsbCell {
	latStep := adsbGridLatStepDeg
	rowStart := int(math.Floor(b.MinLat / latStep))
	rowEnd := int(math.Floor((b.MaxLat - 1e-6) / latStep))
	if rowEnd < rowStart {
		rowEnd = rowStart
	}

	// Quick bound check before allocating a huge slice on world zoom
	if rowEnd-rowStart+1 > 8 {
		return make([]adsbCell, maxAdsbGridCells+1)
	}

	cells := make([]adsbCell, 0, maxAdsbGridCells)
	for rIdx := rowStart; rIdx <= rowEnd; rIdx++ {
		cellLat := (float64(rIdx) + 0.5) * latStep
		if cellLat < -85 || cellLat > 85 {
			continue
		}
		// Conservative cos at the equator-facing edge of this row
		edgeAbsLat := math.Max(0, math.Abs(cellLat)-latStep/2.0)
		cosLat := math.Max(0.25, math.Cos(edgeAbsLat*math.Pi/180.0))
		lonStep := math.Min(20.0, latStep/cosLat)

		colStart := int(math.Floor(b.MinLon / lonStep))
		colEnd := int(math.Floor((b.MaxLon - 1e-6) / lonStep))
		if colEnd < colStart {
			colEnd = colStart
		}
		if colEnd-colStart+1 > 8 {
			return make([]adsbCell, maxAdsbGridCells+1)
		}
		for cIdx := colStart; cIdx <= colEnd; cIdx++ {
			cellLon := (float64(cIdx) + 0.5) * lonStep
			if cellLon < -180 || cellLon > 180 {
				continue
			}
			cells = append(cells, adsbCell{
				Lat:    math.Round(cellLat*10) / 10,
				Lon:    math.Round(cellLon*10) / 10,
				DistNM: int(adsbMaxRadiusNM),
			})
			if len(cells) > maxAdsbGridCells*2 {
				return cells
			}
		}
	}
	return cells
}

func selectCenterCells(cells []adsbCell, b BBox, limit int) []adsbCell {
	cLon, cLat := b.Center()
	type scored struct {
		c    adsbCell
		dist float64
	}
	list := make([]scored, 0, len(cells))
	for _, c := range cells {
		if c.DistNM == 0 {
			continue
		}
		d := (c.Lon-cLon)*(c.Lon-cLon) + (c.Lat-cLat)*(c.Lat-cLat)
		list = append(list, scored{c: c, dist: d})
	}
	if len(list) == 0 {
		return []adsbCell{{Lat: math.Round(cLat*2) / 2, Lon: math.Round(cLon*2) / 2, DistNM: int(adsbMaxRadiusNM)}}
	}
	// Partial selection sort for tiny slice
	for i := 0; i < len(list) && i < limit; i++ {
		best := i
		for j := i + 1; j < len(list); j++ {
			if list[j].dist < list[best].dist {
				best = j
			}
		}
		list[i], list[best] = list[best], list[i]
	}
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]adsbCell, len(list))
	for i, s := range list {
		out[i] = s.c
	}
	return out
}

func (s *Service) fetchADSBCellsMerged(ctx context.Context, cells []adsbCell, bbox BBox) ([]GeoJSONFeature, string, error) {
	type cellRes struct {
		fc  GeoJSONFeatureCollection
		err error
	}
	results := make([]cellRes, len(cells))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for i, c := range cells {
		wg.Add(1)
		go func(idx int, cell adsbCell) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			fc, err := s.fetchADSBCellCached(ctx, cell, idx)
			results[idx] = cellRes{fc: fc, err: err}
		}(i, c)
	}
	wg.Wait()

	byICAO := make(map[string]GeoJSONFeature, 512)
	sourceSet := make(map[string]struct{})
	succeeded := 0
	var lastErr error

	for _, res := range results {
		if res.err != nil {
			lastErr = res.err
			continue
		}
		succeeded++
		if res.fc.Source != "" {
			sourceSet[res.fc.Source] = struct{}{}
		}
		for _, f := range res.fc.Features {
			if len(f.Geometry.Coordinates) < 2 {
				continue
			}
			if !bbox.Contains(f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]) {
				continue
			}
			key := f.ID
			if key == "" {
				key = fmt.Sprintf("%.4f,%.4f", f.Geometry.Coordinates[0], f.Geometry.Coordinates[1])
			}
			if _, exists := byICAO[key]; !exists {
				byICAO[key] = f
			}
		}
	}

	if succeeded == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("no ADS-B cell succeeded")
		}
		return nil, "", lastErr
	}

	out := make([]GeoJSONFeature, 0, len(byICAO))
	for _, f := range byICAO {
		out = append(out, f)
	}

	srcs := make([]string, 0, len(sourceSet))
	for k := range sourceSet {
		srcs = append(srcs, k)
	}
	sourceLabel := strings.Join(srcs, " + ")
	if sourceLabel == "" {
		sourceLabel = "adsb.lol / adsb.fi"
	}
	return out, sourceLabel, nil
}

func (s *Service) fetchADSBCellCached(ctx context.Context, cell adsbCell, slotIdx int) (GeoJSONFeatureCollection, error) {
	cacheKey := fmt.Sprintf("ac:%.1f:%.1f:%d", cell.Lat, cell.Lon, cell.DistNM)
	if cached, ok := s.aircraftCache.Get(cacheKey); ok {
		var fc GeoJSONFeatureCollection
		if err := json.Unmarshal(cached, &fc); err == nil {
			return fc, nil
		}
	}

	// Load-balance evenly across adsb.lol and adsb.fi when querying multiple cells,
	// with automatic failover to the other provider and OpenSky.
	type provider struct {
		base string
		name string
	}
	providers := []provider{
		{base: s.adsbLolBase, name: "adsb.lol"},
		{base: s.adsbFiBase, name: "adsb.fi"},
	}
	if slotIdx%2 == 1 {
		providers[0], providers[1] = providers[1], providers[0]
	}

	var (
		fc  GeoJSONFeatureCollection
		err error
	)
	for _, p := range providers {
		if p.base == "" {
			continue
		}
		fc, err = s.fetchAircraftFromADSB(ctx, fmt.Sprintf("%s/lat/%.4f/lon/%.4f/dist/%d", p.base, cell.Lat, cell.Lon, cell.DistNM), p.name)
		if err == nil {
			break
		}
	}
	if err != nil && s.openSkyBase != "" {
		fc, err = s.fetchAircraftFromOpenSky(ctx, cell.Lat, cell.Lon, float64(cell.DistNM))
	}
	if err != nil {
		return GeoJSONFeatureCollection{}, err
	}

	if payload, mErr := json.Marshal(fc); mErr == nil {
		s.aircraftCache.Set(cacheKey, payload)
	}
	return fc, nil
}

func (s *Service) getGlobalOpenSkyAircraft(ctx context.Context) ([]GeoJSONFeature, error) {
	if s.openSkyBase == "" {
		return nil, fmt.Errorf("opensky disabled")
	}

	now := time.Now()
	s.globalAcMu.RLock()
	ttl := s.globalAcTTL
	if ttl <= 0 {
		ttl = 45 * time.Second
	}
	if len(s.globalAcFeatures) > 0 && now.Sub(s.globalAcCachedAt) < ttl {
		feats := s.globalAcFeatures
		s.globalAcMu.RUnlock()
		return feats, nil
	}
	stale := s.globalAcFeatures
	staleAge := now.Sub(s.globalAcCachedAt)
	s.globalAcMu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.openSkyBase, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		if len(stale) > 0 && staleAge < 10*time.Minute {
			return stale, nil
		}
		return nil, err
	}
	defer resp.Body.Close()

	// Adapt cache TTL conservatively if OpenSky anonymous daily credit budget runs low
	nextTTL := 45 * time.Second
	if remStr := resp.Header.Get("X-Rate-Limit-Remaining"); remStr != "" {
		if rem, err := strconv.Atoi(strings.TrimSpace(remStr)); err == nil {
			if rem < 30 {
				nextTTL = 5 * time.Minute
			} else if rem < 100 {
				nextTTL = 2 * time.Minute
			}
		}
	}

	if resp.StatusCode != http.StatusOK {
		if len(stale) > 0 && staleAge < 10*time.Minute {
			return stale, nil
		}
		return nil, fmt.Errorf("opensky global HTTP %d", resp.StatusCode)
	}

	var reader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		reader = gz
	}

	data, err := io.ReadAll(io.LimitReader(reader, maxUpstreamJSONBytes))
	if err != nil {
		return nil, err
	}
	var parsed openSkyResp
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}

	feats := decodeOpenSkyStates(parsed.States)
	s.globalAcMu.Lock()
	s.globalAcFeatures = feats
	s.globalAcCachedAt = time.Now()
	s.globalAcTTL = nextTTL
	s.globalAcMu.Unlock()
	return feats, nil
}

func filterFeaturesToBBox(features []GeoJSONFeature, b BBox) []GeoJSONFeature {
	out := make([]GeoJSONFeature, 0, len(features))
	for _, f := range features {
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		if b.Contains(f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]) {
			out = append(out, f)
		}
	}
	return out
}

// sampleAircraftUniformly preserves even spatial distribution across the entire viewport
// (never collapsing to a circle around the center) when count exceeds maxCount.
func sampleAircraftUniformly(features []GeoJSONFeature, maxCount int) []GeoJSONFeature {
	if len(features) <= maxCount || maxCount <= 0 {
		return features
	}
	out := make([]GeoJSONFeature, 0, maxCount)
	step := float64(len(features)) / float64(maxCount)
	for i := 0; i < maxCount; i++ {
		idx := int(float64(i) * step)
		if idx >= len(features) {
			idx = len(features) - 1
		}
		out = append(out, features[idx])
	}
	return out
}

// isNonAircraftSurfaceEmitter filters out airport ground vehicles (ICAO emitter categories C0-C7),
// static control tower beacons (TWR/GND/TEST), and untyped TIS-B surface transponders (~hex on ground).
func isNonAircraftSurfaceEmitter(ac adsbAircraft, onGround bool) bool {
	cat := strings.ToUpper(strings.TrimSpace(ac.Category))
	if strings.HasPrefix(cat, "C") {
		return true
	}
	typ := strings.ToUpper(strings.TrimSpace(ac.Type))
	if typ == "TWR" || typ == "GND" || typ == "TEST" {
		return true
	}
	if strings.HasPrefix(strings.TrimSpace(ac.Hex), "~") && onGround && typ == "" {
		return true
	}
	return false
}

func (s *Service) recordAircraftPositions(features []GeoJSONFeature) {
	if len(features) == 0 {
		return
	}
	now := time.Now()
	s.acTrailsMu.Lock()
	defer s.acTrailsMu.Unlock()

	if s.acTrails == nil {
		s.acTrails = make(map[string][]acTrailPoint)
	}
	if now.Sub(s.acTrailsPrunedAt) > 5*time.Minute || len(s.acTrails) > 10000 {
		cutoff := now.Add(-45 * time.Minute)
		for k, pts := range s.acTrails {
			if len(pts) == 0 || pts[len(pts)-1].At.Before(cutoff) {
				delete(s.acTrails, k)
			}
		}
		s.acTrailsPrunedAt = now
	}
	for _, f := range features {
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		icao24, _ := f.Properties["icao24"].(string)
		if icao24 == "" {
			if raw, _ := f.Properties["icao"].(string); raw != "" {
				icao24 = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "~"))
			}
		}
		if icao24 == "" {
			continue
		}
		lon := math.Round(f.Geometry.Coordinates[0]*1e5) / 1e5
		lat := math.Round(f.Geometry.Coordinates[1]*1e5) / 1e5
		if !validLonLat(lon, lat) {
			continue
		}
		pts := s.acTrails[icao24]
		if len(pts) > 0 {
			last := pts[len(pts)-1]
			if math.Abs(last.Lon-lon) < 0.002 && math.Abs(last.Lat-lat) < 0.002 {
				continue
			}
		}
		pts = append(pts, acTrailPoint{Lon: lon, Lat: lat, At: now})
		if len(pts) > 45 {
			pts = pts[len(pts)-45:]
		}
		s.acTrails[icao24] = pts
	}
}

func (s *Service) getRecordedAircraftTrail(icao24 string) [][]float64 {
	key := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(icao24), "~"))
	if key == "" {
		return nil
	}
	cutoff := time.Now().Add(-45 * time.Minute)
	s.acTrailsMu.RLock()
	pts := s.acTrails[key]
	if len(pts) == 0 {
		s.acTrailsMu.RUnlock()
		return nil
	}
	out := make([][]float64, 0, len(pts))
	for _, p := range pts {
		if !p.At.Before(cutoff) {
			out = append(out, []float64{p.Lon, p.Lat})
		}
	}
	s.acTrailsMu.RUnlock()
	return out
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
		if isNonAircraftSurfaceEmitter(ac, onGround) {
			continue
		}
		icao := strings.ToUpper(strings.TrimSpace(ac.Hex))
		icao24 := strings.ToLower(strings.TrimPrefix(icao, "~"))
		callsign := strings.TrimSpace(ac.Flight)
		if callsign == "" {
			callsign = strings.TrimSpace(ac.Reg)
		}
		if callsign == "" {
			callsign = icao
		}
		speedKmh := math.Round(ac.GS*1.852*10) / 10
		altM := math.Round(altFt * 0.3048)

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   icao,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{ac.Lon, ac.Lat},
			},
			Properties: map[string]any{
				"icao":              icao,
				"icao24":            icao24,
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

	features := decodeOpenSkyStates(parsed.States)
	return GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "OpenSky Network",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}, nil
}

func decodeOpenSkyStates(states [][]any) []GeoJSONFeature {
	features := make([]GeoJSONFeature, 0, len(states))
	for _, st := range states {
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
				"icao24":            strings.ToLower(strings.TrimPrefix(icao, "~")),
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
	return features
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
