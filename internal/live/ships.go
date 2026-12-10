package live

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"nnaper/internal/httpx"
)

const (
	maxShipsResponse      = 2500
	openWatersMaxAreaDeg2 = 96.0 // Public anonymous Open Waters limit is 100 sq deg
	maxShipTileZoom       = 14
)

type aisPosition struct {
	MMSI        int64
	Lon         float64
	Lat         float64
	SOG         float64
	COG         float64
	Heading     float64
	NavStat     int
	HasNavStat  bool
	UpdatedMs   int64
	Seen        string
	Name        string
	CallSign    string
	IMO         int64
	Flag        string
	ShipType    int
	Destination string
	ETA         string
	Near        string
	DraughtM    float64
	LengthM     float64
	BeamM       float64
	Source      string
}

type aisVesselMeta struct {
	Name        string
	CallSign    string
	ShipType    int
	Destination string
	Draught     float64
}

type digitrafficLocationsResp struct {
	Features []struct {
		MMSI     int64 `json:"mmsi"`
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
		Properties struct {
			MMSI              int64   `json:"mmsi"`
			SOG               float64 `json:"sog"`
			COG               float64 `json:"cog"`
			Heading           float64 `json:"heading"`
			NavStat           int     `json:"navStat"`
			TimestampExternal int64   `json:"timestampExternal"`
		} `json:"properties"`
	} `json:"features"`
}

type digitrafficVesselRow struct {
	MMSI        int64   `json:"mmsi"`
	Name        string  `json:"name"`
	CallSign    string  `json:"callSign"`
	ShipType    int     `json:"shipType"`
	Destination string  `json:"destination"`
	Draught     float64 `json:"draught"`
}

type openWatersFeature struct {
	ID       int64 `json:"id"`
	Geometry struct {
		Coordinates []float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		MMSI        int64    `json:"mmsi"`
		Name        string   `json:"name"`
		CallSign    string   `json:"callsign"`
		IMO         int64    `json:"imo"`
		Flag        string   `json:"flag"`
		Kind        string   `json:"kind"`
		Type        int      `json:"type"`
		SOG         *float64 `json:"sog"`
		COG         *float64 `json:"cog"`
		Heading     *float64 `json:"heading"`
		NavStatus   *int     `json:"nav_status"`
		Destination string   `json:"destination"`
		ETA         string   `json:"eta"`
		Near        string   `json:"near"`
		Draught     float64  `json:"draught"`
		Length      float64  `json:"length"`
		Beam        float64  `json:"beam"`
		Seen        string   `json:"seen"`
		Source      string   `json:"source"`
	} `json:"properties"`
}

type openWatersCollection struct {
	Features []openWatersFeature `json:"features"`
}

// HandleShipTile proxies global live AIS MVT vector tiles from Open Waters AIS
// (aggregating AISHub, Digitraffic, and community receivers) with a 15s LRU cache
// and valid User-Agent header.
func (s *Service) HandleShipTile(w http.ResponseWriter, r *http.Request) {
	z, err1 := strconv.Atoi(chi.URLParam(r, "z"))
	x, err2 := strconv.Atoi(chi.URLParam(r, "x"))
	y, err3 := strconv.Atoi(chi.URLParam(r, "y"))
	if err1 != nil || err2 != nil || err3 != nil || z < 0 || z > maxShipTileZoom {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka AIS.")
		return
	}
	maxCoord := 1 << uint(z)
	if x < 0 || x >= maxCoord || y < 0 || y >= maxCoord {
		httpx.WriteError(w, http.StatusBadRequest, "Współrzędne kafelka AIS poza zakresem.")
		return
	}

	if s.openWatersBase == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	cacheKey := fmt.Sprintf("%d/%d/%d", z, x, y)
	if entry, ok := s.shipTileCache.Get(cacheKey); ok {
		writeShipTileResponse(w, r, entry)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	tileURL := fmt.Sprintf("%s/v1/vessels/tiles/%d/%d/%d?kind=vessel&max_age=2h", s.openWatersBase, z, x, y)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tileURL, nil)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd budowania zapytania AIS.")
		return
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/vnd.mapbox-vector-tile")
	req.Header.Set("Accept-Encoding", "gzip")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródło kafelków AIS jest chwilowo niedostępne.")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		entry := shipTileEntry{Empty: true}
		s.shipTileCache.Set(cacheKey, entry)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		httpx.WriteError(w, http.StatusServiceUnavailable, "Źródło kafelków AIS jest przeciążone.")
		return
	}
	if resp.StatusCode != http.StatusOK {
		httpx.WriteError(w, http.StatusBadGateway, fmt.Sprintf("Błąd źródła kafelków AIS (HTTP %d).", resp.StatusCode))
		return
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamJSONBytes))
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się odczytać kafelka AIS.")
		return
	}

	entry := shipTileEntry{
		Body:    body,
		Gzipped: strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip"),
		Empty:   len(body) == 0,
	}
	s.shipTileCache.Set(cacheKey, entry)
	writeShipTileResponse(w, r, entry)
}

func writeShipTileResponse(w http.ResponseWriter, r *http.Request, entry shipTileEntry) {
	if entry.Empty || len(entry.Body) == 0 {
		w.Header().Set("Cache-Control", "public, max-age=15")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	acceptsGzip := strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
	payload := entry.Body
	sendGzip := entry.Gzipped

	if entry.Gzipped && !acceptsGzip {
		gz, err := gzip.NewReader(bytes.NewReader(entry.Body))
		if err == nil {
			if decoded, err := io.ReadAll(io.LimitReader(gz, maxUpstreamJSONBytes)); err == nil {
				payload = decoded
				sendGzip = false
			}
			_ = gz.Close()
		}
	}

	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Header().Set("Vary", "Accept-Encoding")
	if sendGzip {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

// HandleShipDetail returns enriched metadata (destination, ETA, IMO, callsign, draught, near)
// for a single MMSI from Open Waters AIS, falling back to cached Digitraffic metadata.
func (s *Service) HandleShipDetail(w http.ResponseWriter, r *http.Request) {
	rawMMSI := strings.TrimSpace(chi.URLParam(r, "mmsi"))
	mmsi, err := strconv.ParseInt(rawMMSI, 10, 64)
	if err != nil || mmsi < 1000000 || mmsi > 999999999 {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy numer MMSI.")
		return
	}

	cacheKey := strconv.FormatInt(mmsi, 10)
	if cached, ok := s.shipDetailCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=30")
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var result map[string]any
	var vesselLon, vesselLat float64
	if s.openWatersBase != "" {
		var feat openWatersFeature
		detailURL := fmt.Sprintf("%s/v1/vessels/%d", s.openWatersBase, mmsi)
		if err := s.fetchJSON(ctx, detailURL, nil, &feat); err == nil {
			pos := parseOpenWatersFeature(feat)
			if pos.MMSI == 0 {
				pos.MMSI = mmsi
			}
			vesselLon, vesselLat = pos.Lon, pos.Lat
			result = shipToProperties(pos, aisVesselMeta{})
		}
	}

	if result == nil {
		s.shipsMu.RLock()
		meta, hasMeta := s.vesselsMeta[mmsi]
		s.shipsMu.RUnlock()
		if hasMeta {
			result = shipToProperties(aisPosition{
				MMSI:   mmsi,
				Source: "Digitraffic Marine AIS",
			}, meta)
		}
	}

	if result == nil {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono szczegółów jednostki AIS.")
		return
	}

	// Enrich with resolved maritime destination port & projected route arc from WPI
	if destStr, ok := result["destination"].(string); ok && strings.TrimSpace(destStr) != "" {
		if port := s.ResolvePortDestination(ctx, destStr); port != nil {
			result["destination_port"] = map[string]any{
				"wpi_id":       port.WPIID,
				"name":         port.Name,
				"country":      port.Country,
				"port_size_pl": portSizePL(port.PortSize),
				"lon":          port.Lon,
				"lat":          port.Lat,
			}
			curLon, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lon")), 64)
			curLat, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lat")), 64)
			if !validLonLat(curLon, curLat) {
				curLon, curLat = vesselLon, vesselLat
			}
			if validLonLat(curLon, curLat) {
				result["destination_arc"] = greatCircleArc(curLon, curLat, port.Lon, port.Lat, 24)
			}
		}
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji szczegółów statku.")
		return
	}
	s.shipDetailCache.Set(cacheKey, encoded)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=30")
	_, _ = w.Write(encoded)
}

// HandleShipTrack proxies recent AIS voyage track GeoJSON for a single MMSI
// from Open Waters AIS (/v1/vessels/{mmsi}/track) with a 60s LRU cache.
func (s *Service) HandleShipTrack(w http.ResponseWriter, r *http.Request) {
	rawMMSI := strings.TrimSpace(chi.URLParam(r, "mmsi"))
	mmsi, err := strconv.ParseInt(rawMMSI, 10, 64)
	if err != nil || mmsi < 1000000 || mmsi > 999999999 {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy numer MMSI.")
		return
	}
	if s.openWatersBase == "" {
		httpx.WriteError(w, http.StatusNotFound, "Brak historii trasy dla tej jednostki.")
		return
	}

	cacheKey := strconv.FormatInt(mmsi, 10)
	if cached, ok := s.shipTrackCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var track map[string]any
	trackURL := fmt.Sprintf("%s/v1/vessels/%d/track", s.openWatersBase, mmsi)
	if err := s.fetchJSON(ctx, trackURL, nil, &track); err != nil {
		httpx.WriteError(w, http.StatusNotFound, "Brak zapisanego śladu rejsu dla tej jednostki.")
		return
	}
	geom, _ := track["geometry"].(map[string]any)
	if geom == nil {
		httpx.WriteError(w, http.StatusNotFound, "Brak geometrii śladu rejsu.")
		return
	}
	encoded, err := json.Marshal(track)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji śladu rejsu.")
		return
	}
	s.shipTrackCache.Set(cacheKey, encoded)
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	_, _ = w.Write(encoded)
}

// HandleShips serves live AIS vessel positions globally (including Gulf of Gdańsk, Southern Baltic,
// North Sea, and worldwide) from Open Waters AIS supplemented with Fintraffic Digitraffic Marine Open Data.
func (s *Service) HandleShips(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 13.5, MinLat: 53.5, MaxLon: 25.0, MaxLat: 61.0,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	byMMSI := make(map[int64]aisPosition, 512)
	var sources []string

	// 1. Primary: Open Waters AIS (global, covers Gulf of Gdańsk / Southern Baltic / Europe / world)
	owPositions, owErr := s.getOpenWatersShips(ctx, bbox)
	if owErr == nil && len(owPositions) > 0 {
		for _, p := range owPositions {
			byMMSI[p.MMSI] = p
		}
		sources = append(sources, "Open Waters AIS / AISHub")
	}

	// 2. Supplement / fallback: Fintraffic Digitraffic Marine AIS (Northern Baltic / Gulf of Finland)
	needDigitraffic := owErr != nil || len(byMMSI) == 0 || (bbox.MaxLat >= 57.0 && bbox.MaxLon >= 16.0 && bbox.MinLon <= 33.0)
	var dtMeta map[int64]aisVesselMeta
	if needDigitraffic && s.digitrafficAIS != "" {
		dtPositions, meta, dtErr := s.getDigitrafficData(ctx)
		if dtErr == nil {
			dtMeta = meta
			added := 0
			for _, p := range dtPositions {
				if !bbox.Contains(p.Lon, p.Lat) {
					continue
				}
				if existing, exists := byMMSI[p.MMSI]; !exists || existing.Name == "" {
					if exists && existing.Flag != "" {
						p.Flag = existing.Flag
					}
					byMMSI[p.MMSI] = p
					added++
				}
			}
			if added > 0 || len(sources) == 0 {
				sources = append(sources, "Fintraffic Digitraffic Marine AIS (CC BY 4.0)")
			}
		} else if owErr != nil {
			httpx.WriteError(w, http.StatusBadGateway, "Źródło AIS (statki na żywo) jest chwilowo niedostępne.")
			return
		}
	} else if owErr != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródło AIS (statki na żywo) jest chwilowo niedostępne.")
		return
	}

	cLon, cLat := bbox.Center()
	type scoredShip struct {
		pos  aisPosition
		dist float64
	}
	matched := make([]scoredShip, 0, len(byMMSI))
	for _, p := range byMMSI {
		if !bbox.Contains(p.Lon, p.Lat) {
			continue
		}
		d := (p.Lon-cLon)*(p.Lon-cLon) + (p.Lat-cLat)*(p.Lat-cLat)
		matched = append(matched, scoredShip{pos: p, dist: d})
	}

	if len(matched) > maxShipsResponse {
		sort.Slice(matched, func(i, j int) bool { return matched[i].dist < matched[j].dist })
		matched = matched[:maxShipsResponse]
	}

	features := make([]GeoJSONFeature, 0, len(matched))
	for _, item := range matched {
		p := item.pos
		var m aisVesselMeta
		if dtMeta != nil {
			m = dtMeta[p.MMSI]
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   strconv.FormatInt(p.MMSI, 10),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{p.Lon, p.Lat},
			},
			Properties: shipToProperties(p, m),
		})
	}

	sourceLabel := strings.Join(sources, " + ")
	if sourceLabel == "" {
		sourceLabel = "Open Waters AIS + Fintraffic Digitraffic (CC BY 4.0)"
	}

	w.Header().Set("Cache-Control", "public, max-age=20")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   sourceLabel,
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	})
}

func shipToProperties(p aisPosition, fallbackMeta aisVesselMeta) map[string]any {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = strings.TrimSpace(fallbackMeta.Name)
	}
	if name == "" {
		name = fmt.Sprintf("MMSI %d", p.MMSI)
	}

	callsign := strings.TrimSpace(p.CallSign)
	if callsign == "" {
		callsign = strings.TrimSpace(fallbackMeta.CallSign)
	}

	shipType := p.ShipType
	if shipType == 0 {
		shipType = fallbackMeta.ShipType
	}

	destination := strings.TrimSpace(p.Destination)
	if destination == "" {
		destination = strings.TrimSpace(fallbackMeta.Destination)
	}

	draughtM := p.DraughtM
	if draughtM <= 0 && fallbackMeta.Draught > 0 {
		draughtM = math.Round(fallbackMeta.Draught) / 10.0
	} else if draughtM > 0 {
		draughtM = math.Round(draughtM*10) / 10.0
	}

	heading := p.Heading
	if heading < 0 || heading >= 360 || heading == 511 {
		heading = p.COG
	}
	heading = math.Mod(heading+360, 360)

	navStatus := ""
	if p.HasNavStat {
		navStatus = translateNavStatusPL(p.NavStat)
	}

	src := strings.TrimSpace(p.Source)
	if src == "" {
		src = "AIS"
	}

	props := map[string]any{
		"mmsi":            p.MMSI,
		"name":            name,
		"callsign":        callsign,
		"imo":             p.IMO,
		"flag":            strings.TrimSpace(p.Flag),
		"ship_type":       shipType,
		"ship_type_label": translateAISShipTypePL(shipType),
		"speed_kt":        math.Round(p.SOG*10) / 10,
		"speed_kmh":       math.Round(p.SOG*1.852*10) / 10,
		"heading":         math.Round(heading),
		"cog":             math.Round(p.COG*10) / 10,
		"destination":     destination,
		"eta":             strings.TrimSpace(p.ETA),
		"near":            strings.TrimSpace(p.Near),
		"draught_m":       draughtM,
		"length_m":        math.Round(p.LengthM*10) / 10,
		"beam_m":          math.Round(p.BeamM*10) / 10,
		"nav_status":      navStatus,
		"seen":            strings.TrimSpace(p.Seen),
		"source":          src,
	}
	return props
}

func clampBBoxToArea(b BBox, maxAreaDeg2 float64) BBox {
	lonSpan := math.Max(0.05, b.MaxLon-b.MinLon)
	latSpan := math.Max(0.05, b.MaxLat-b.MinLat)
	area := lonSpan * latSpan
	if area <= maxAreaDeg2 {
		return b
	}
	scale := math.Sqrt(maxAreaDeg2 / area)
	cLon, cLat := b.Center()
	halfLon := (lonSpan * scale) / 2.0
	halfLat := (latSpan * scale) / 2.0
	return BBox{
		MinLon: math.Max(-180, cLon-halfLon),
		MaxLon: math.Min(180, cLon+halfLon),
		MinLat: math.Max(-85, cLat-halfLat),
		MaxLat: math.Min(85, cLat+halfLat),
	}
}

func parseOpenWatersFeature(f openWatersFeature) aisPosition {
	mmsi := f.Properties.MMSI
	if mmsi == 0 {
		mmsi = f.ID
	}
	var lon, lat float64
	if len(f.Geometry.Coordinates) >= 2 {
		lon, lat = f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
	}
	var sog, cog, heading float64
	if f.Properties.SOG != nil {
		sog = *f.Properties.SOG
	}
	if f.Properties.COG != nil {
		cog = *f.Properties.COG
	}
	if f.Properties.Heading != nil {
		heading = *f.Properties.Heading
	} else {
		heading = 511
	}
	navStat := -1
	hasNav := false
	if f.Properties.NavStatus != nil {
		navStat = *f.Properties.NavStatus
		hasNav = true
	}
	src := "Open Waters AIS"
	if s := strings.TrimSpace(f.Properties.Source); s != "" {
		src = fmt.Sprintf("Open Waters AIS (%s)", s)
	}
	return aisPosition{
		MMSI:        mmsi,
		Lon:         lon,
		Lat:         lat,
		SOG:         sog,
		COG:         cog,
		Heading:     heading,
		NavStat:     navStat,
		HasNavStat:  hasNav,
		Seen:        f.Properties.Seen,
		Name:        f.Properties.Name,
		CallSign:    f.Properties.CallSign,
		IMO:         f.Properties.IMO,
		Flag:        f.Properties.Flag,
		ShipType:    f.Properties.Type,
		Destination: f.Properties.Destination,
		ETA:         f.Properties.ETA,
		Near:        f.Properties.Near,
		DraughtM:    f.Properties.Draught,
		LengthM:     f.Properties.Length,
		BeamM:       f.Properties.Beam,
		Source:      src,
	}
}

func (s *Service) getOpenWatersShips(ctx context.Context, bbox BBox) ([]aisPosition, error) {
	if s.openWatersBase == "" {
		return nil, fmt.Errorf("open waters disabled")
	}
	clamped := clampBBoxToArea(bbox, openWatersMaxAreaDeg2)
	// Quantize cache key to 0.25 deg to share snapshots across small pans
	key := fmt.Sprintf("%.2f,%.2f,%.2f,%.2f",
		math.Floor(clamped.MinLat*4)/4,
		math.Floor(clamped.MinLon*4)/4,
		math.Ceil(clamped.MaxLat*4)/4,
		math.Ceil(clamped.MaxLon*4)/4,
	)

	var resp openWatersCollection
	if cached, ok := s.shipBBoxCache.Get(key); ok {
		if err := json.Unmarshal(cached, &resp); err == nil {
			return decodeOpenWatersCollection(&resp), nil
		}
	}

	// Note: Open Waters expects bbox=minLat,minLon,maxLat,maxLon
	u := fmt.Sprintf("%s/v1/vessels?bbox=%.4f,%.4f,%.4f,%.4f&kind=vessel&max_age=2h",
		s.openWatersBase, clamped.MinLat, clamped.MinLon, clamped.MaxLat, clamped.MaxLon)
	if err := s.fetchJSON(ctx, u, nil, &resp); err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(&resp); err == nil {
		s.shipBBoxCache.Set(key, raw)
	}
	return decodeOpenWatersCollection(&resp), nil
}

func decodeOpenWatersCollection(resp *openWatersCollection) []aisPosition {
	out := make([]aisPosition, 0, len(resp.Features))
	for _, f := range resp.Features {
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
		if !validLonLat(lon, lat) {
			continue
		}
		pos := parseOpenWatersFeature(f)
		if pos.MMSI == 0 {
			continue
		}
		out = append(out, pos)
	}
	return out
}

func (s *Service) getDigitrafficData(ctx context.Context) ([]aisPosition, map[int64]aisVesselMeta, error) {
	now := time.Now()
	s.shipsMu.RLock()
	needLoc := len(s.shipsLocations) == 0 || now.Sub(s.shipsCachedAt) > 25*time.Second
	needMeta := len(s.vesselsMeta) == 0 || now.Sub(s.vesselsCachedAt) > 20*time.Minute
	locs := s.shipsLocations
	meta := s.vesselsMeta
	s.shipsMu.RUnlock()

	headers := map[string]string{"Digitraffic-User": digitrafficUserHeader}

	if needLoc {
		fromMs := now.Add(-60 * time.Minute).UnixMilli()
		var locResp digitrafficLocationsResp
		locURL := fmt.Sprintf("%s/locations?from=%d", s.digitrafficAIS, fromMs)
		if err := s.fetchJSON(ctx, locURL, headers, &locResp); err != nil {
			if len(locs) == 0 {
				return nil, nil, err
			}
		} else {
			parsed := make([]aisPosition, 0, len(locResp.Features))
			for _, f := range locResp.Features {
				if len(f.Geometry.Coordinates) < 2 {
					continue
				}
				lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
				if !validLonLat(lon, lat) {
					continue
				}
				mmsi := f.Properties.MMSI
				if mmsi == 0 {
					mmsi = f.MMSI
				}
				parsed = append(parsed, aisPosition{
					MMSI:       mmsi,
					Lon:        lon,
					Lat:        lat,
					SOG:        f.Properties.SOG,
					COG:        f.Properties.COG,
					Heading:    f.Properties.Heading,
					NavStat:    f.Properties.NavStat,
					HasNavStat: true,
					UpdatedMs:  f.Properties.TimestampExternal,
					Source:     "Digitraffic Marine AIS",
				})
			}
			s.shipsMu.Lock()
			s.shipsLocations = parsed
			s.shipsCachedAt = time.Now()
			locs = parsed
			s.shipsMu.Unlock()
		}
	}

	if needMeta {
		var rows []digitrafficVesselRow
		metaURL := fmt.Sprintf("%s/vessels", s.digitrafficAIS)
		if err := s.fetchJSON(ctx, metaURL, headers, &rows); err == nil && len(rows) > 0 {
			m := make(map[int64]aisVesselMeta, len(rows))
			for _, r := range rows {
				m[r.MMSI] = aisVesselMeta{
					Name:        r.Name,
					CallSign:    r.CallSign,
					ShipType:    r.ShipType,
					Destination: r.Destination,
					Draught:     r.Draught,
				}
			}
			s.shipsMu.Lock()
			s.vesselsMeta = m
			s.vesselsCachedAt = time.Now()
			meta = m
			s.shipsMu.Unlock()
		}
	}

	return locs, meta, nil
}

func translateAISShipTypePL(code int) string {
	switch {
	case code >= 80 && code <= 89:
		return "Tankowiec"
	case code >= 70 && code <= 79:
		return "Statek towarowy (Cargo)"
	case code >= 60 && code <= 69:
		return "Statek pasażerski / Prom"
	case code == 30:
		return "Statek rybacki"
	case code == 31 || code == 32 || code == 52:
		return "Holownik"
	case code == 33:
		return "Pogłębiarka"
	case code == 35:
		return "Jednostka wojskowa"
	case code == 36:
		return "Żaglowiec"
	case code == 37:
		return "Jacht / Rekreacyjny"
	case code == 50:
		return "Pilotówka"
	case code == 51:
		return "Jednostka ratownicza (SAR)"
	case code == 55:
		return "Jednostka służb / straż przybrzeżna"
	case code >= 40 && code <= 49:
		return "Jednostka szybkobieżna (HSC)"
	default:
		return "Jednostka morska"
	}
}

func translateNavStatusPL(code int) string {
	switch code {
	case 0:
		return "W drodze (napęd silnikowy)"
	case 1:
		return "Na kotwicy"
	case 2:
		return "Nie odpowiada za swoje ruchy"
	case 3:
		return "Ograniczona zdolność manewrowa"
	case 4:
		return "Ograniczona zanurzeniem"
	case 5:
		return "Zacumowany w porcie"
	case 6:
		return "Na mieliźnie"
	case 7:
		return "Zajęty połowem"
	case 8:
		return "Pod żaglami"
	default:
		return "Status nieokreślony"
	}
}
