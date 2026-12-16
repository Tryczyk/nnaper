package live

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultAirportsCSVURL = "https://raw.githubusercontent.com/davidmegginson/ourairports-data/main/airports.csv"
	defaultPortsJSONURL   = "https://raw.githubusercontent.com/tayljordan/ports/master/ports.json"
	defaultAdsbdbBase     = "https://api.adsbdb.com/v0"
	defaultHexdbBase      = "https://hexdb.io/api/v1"
	defaultOpenSkyTrack   = "https://opensky-network.org/api/tracks/all"

	maxAirportsResponse = 750
	maxPortsResponse    = 750
	staticDatasetTTL    = 7 * 24 * time.Hour
)

type airportEntry struct {
	ICAO         string
	IATA         string
	Name         string
	Type         string // large_airport, medium_airport, small_airport, heliport, seaplane_base
	Lat          float64
	Lon          float64
	ElevationFt  int
	Country      string
	Municipality string
	WikipediaURL string
	HomeURL      string
	Priority     int // 0=large, 1=medium, 2=small, 3=heliport/other
}

type portEntry struct {
	WPIID              int     `json:"wpi_port_id"`
	Name               string  `json:"wpi_port_name"`
	State              string  `json:"state"`
	Country            string  `json:"country"`
	Lat                float64 `json:"latitude"`
	Lon                float64 `json:"longitude"`
	ChannelDepthMinM   float64 `json:"channel_depth_min_m"`
	ChannelDepthMaxM   float64 `json:"channel_depth_max_m"`
	AnchorageDepthMinM float64 `json:"anchorage_depth_min_m"`
	AnchorageDepthMaxM float64 `json:"anchorage_depth_max_m"`
	CargoPierDepthMinM float64 `json:"cargo_pier_depth_min_m"`
	CargoPierDepthMaxM float64 `json:"cargo_pier_depth_max_m"`
	OilTermDepthMinM   float64 `json:"oil_terminal_depth_min_m"`
	OilTermDepthMaxM   float64 `json:"oil_terminal_depth_max_m"`
	MeanTidalRangeM    float64 `json:"mean_tidal_range_m"`
	MaxVesselSize      string  `json:"max_vessel_size"`
	PointOfInterest    string  `json:"point_of_interest"`
	PortSize           string  `json:"port_size"`
	Priority           int     `json:"-"`
}

var unlocodeToPortName = map[string]string{
	"PLGDN": "GDANSK",
	"PLGDY": "GDYNIA",
	"PLSWI": "SWINOUJSCIE",
	"PLSZZ": "SZCZECIN",
	"PLKOL": "KOLOBRZEG",
	"PLUST": "USTKA",
	"PLHEL": "HEL",
	"PLPOL": "POLICE",
	"PLDAR": "DARLOWO",
	"PLWLA": "WLADYSLAWOWO",
	"DEHAM": "HAMBURG",
	"DEBRV": "BREMERHAVEN",
	"DEROS": "ROSTOCK",
	"DELBC": "LUBECK",
	"DEKEL": "KIEL",
	"NLRTM": "ROTTERDAM",
	"NLAMS": "AMSTERDAM",
	"BEANR": "ANTWERPEN",
	"BEZEE": "ZEEBRUGGE",
	"SEGOT": "GOTEBORG",
	"SESTO": "STOCKHOLM",
	"SEMMA": "MALMO",
	"SEKAA": "KARLSKRONA",
	"SETRG": "TRELLEBORG",
	"SEYST": "YSTAD",
	"SENYN": "NYNASHAMN",
	"DKCPH": "KOBENHAVN",
	"DKAAR": "AARHUS",
	"DKRNN": "RONNE",
	"FIHEL": "HELSINKI",
	"FITKU": "TURKU",
	"FIKTK": "KOTKA",
	"EETLL": "TALLINN",
	"LVRIX": "RIGA",
	"LVLPX": "LIEPAJA",
	"LVVNT": "VENTSPILS",
	"LTKLJ": "KLAIPEDA",
	"NOOSL": "OSLO",
	"NOBGO": "BERGEN",
	"NOSVG": "STAVANGER",
	"RUKGD": "KALININGRAD",
	"RULED": "SANKT-PETERBURG",
	"GBFXT": "FELIXSTOWE",
	"GBSOU": "SOUTHAMPTON",
	"GBLON": "LONDON",
	"FRLEH": "LE HAVRE",
	"FRMRS": "MARSEILLE",
	"ESBCN": "BARCELONA",
	"ESALG": "ALGECIRAS",
	"ESVLC": "VALENCIA",
	"SGSIN": "SINGAPORE",
	"CNSHA": "SHANGHAI",
	"AEJEA": "JEBEL ALI",
}

func airportPriority(t string) int {
	switch t {
	case "large_airport":
		return 0
	case "medium_airport":
		return 1
	case "small_airport":
		return 2
	default:
		return 3
	}
}

func airportTypePL(t string) string {
	switch t {
	case "large_airport":
		return "Duże lotnisko międzynarodowe"
	case "medium_airport":
		return "Średnie lotnisko"
	case "small_airport":
		return "Małe lotnisko / aeroklub"
	case "heliport":
		return "Lądowisko śmigłowcowe"
	case "seaplane_base":
		return "Baza wodnosamolotów"
	default:
		return "Lotnisko"
	}
}

func portPriority(size string) int {
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "major", "large":
		return 0
	case "medium":
		return 1
	case "small":
		return 2
	default:
		return 3
	}
}

func portSizePL(size string) string {
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "major", "large":
		return "Duży port morski"
	case "medium":
		return "Średni port morski"
	case "small":
		return "Mały port"
	case "very small":
		return "Przystań / mały port"
	default:
		return "Port morski"
	}
}

func (s *Service) cacheFilePath(name string) string {
	if s.cacheDir == "" {
		return ""
	}
	return filepath.Join(s.cacheDir, name)
}

func (s *Service) loadOrDownloadFile(ctx context.Context, cacheName, remoteURL string, ttl time.Duration, maxBytes int64) ([]byte, error) {
	path := s.cacheFilePath(cacheName)
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 && time.Since(st.ModTime()) < ttl {
			if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
				return data, nil
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, remoteURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	client := &http.Client{Timeout: 35 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		// Fall back to stale disk cache if available
		if path != "" {
			if data, rerr := os.ReadFile(path); rerr == nil && len(data) > 0 {
				return data, nil
			}
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if path != "" {
			if data, rerr := os.ReadFile(path); rerr == nil && len(data) > 0 {
				return data, nil
			}
		}
		return nil, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, err
	}

	if path != "" && len(data) > 0 {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		tmp := path + ".tmp"
		if werr := os.WriteFile(tmp, data, 0o644); werr == nil {
			_ = os.Rename(tmp, path)
		}
	}
	return data, nil
}

func parseOurAirportsCSV(r io.Reader) ([]airportEntry, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	get := func(row []string, col string) string {
		i, ok := idx[col]
		if !ok || i < 0 || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}

	var out []airportEntry
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		aType := get(row, "type")
		if aType == "" || aType == "closed" || aType == "balloonport" {
			continue
		}
		lat, err1 := strconv.ParseFloat(get(row, "latitude_deg"), 64)
		lon, err2 := strconv.ParseFloat(get(row, "longitude_deg"), 64)
		if err1 != nil || err2 != nil || !validLonLat(lon, lat) {
			continue
		}
		elev, _ := strconv.Atoi(get(row, "elevation_ft"))
		icao := strings.ToUpper(get(row, "icao_code"))
		if icao == "" {
			icao = strings.ToUpper(get(row, "ident"))
		}
		iata := strings.ToUpper(get(row, "iata_code"))
		name := get(row, "name")
		if name == "" {
			continue
		}
		out = append(out, airportEntry{
			ICAO:         icao,
			IATA:         iata,
			Name:         name,
			Type:         aType,
			Lat:          lat,
			Lon:          lon,
			ElevationFt:  elev,
			Country:      get(row, "iso_country"),
			Municipality: get(row, "municipality"),
			WikipediaURL: get(row, "wikipedia_link"),
			HomeURL:      get(row, "home_link"),
			Priority:     airportPriority(aType),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].ICAO < out[j].ICAO
	})
	return out, nil
}

func (s *Service) ensureAirports(ctx context.Context) ([]airportEntry, error) {
	s.airportsMu.RLock()
	if len(s.airportsList) > 0 && time.Since(s.airportsLoadedAt) < staticDatasetTTL {
		list := s.airportsList
		s.airportsMu.RUnlock()
		return list, nil
	}
	s.airportsMu.RUnlock()

	s.airportsLoadMu.Lock()
	defer s.airportsLoadMu.Unlock()

	s.airportsMu.RLock()
	if len(s.airportsList) > 0 && time.Since(s.airportsLoadedAt) < staticDatasetTTL {
		list := s.airportsList
		s.airportsMu.RUnlock()
		return list, nil
	}
	s.airportsMu.RUnlock()

	data, err := s.loadOrDownloadFile(ctx, "ourairports.csv", s.airportsCSVURL, staticDatasetTTL, 24<<20)
	if err != nil {
		return nil, err
	}
	parsed, err := parseOurAirportsCSV(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}

	byICAO := make(map[string]airportEntry, len(parsed))
	for _, a := range parsed {
		if a.ICAO != "" {
			byICAO[strings.ToUpper(a.ICAO)] = a
		}
	}
	s.airportsMu.Lock()
	s.airportsList = parsed
	s.airportsByICAO = byICAO
	s.airportsLoadedAt = time.Now()
	s.airportsMu.Unlock()
	return parsed, nil
}

func (s *Service) lookupAirportByICAO(ctx context.Context, icao string) (airportEntry, bool) {
	key := strings.ToUpper(strings.TrimSpace(icao))
	if key == "" {
		return airportEntry{}, false
	}
	s.airportsMu.RLock()
	if len(s.airportsByICAO) > 0 {
		a, ok := s.airportsByICAO[key]
		s.airportsMu.RUnlock()
		return a, ok
	}
	s.airportsMu.RUnlock()

	if s.airportsCSVURL == "" {
		return airportEntry{}, false
	}
	tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := s.ensureAirports(tCtx); err != nil {
		return airportEntry{}, false
	}
	s.airportsMu.RLock()
	a, ok := s.airportsByICAO[key]
	s.airportsMu.RUnlock()
	return a, ok
}

// HandleAirports serves global/Polish airports from OurAirports (public domain)
// filtered by viewport bbox, airport category (large/medium/small/heliport), or search query.
func (s *Service) HandleAirports(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 13.5, MinLat: 48.8, MaxLon: 24.5, MaxLat: 55.2,
	})
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	typesRaw := strings.TrimSpace(r.URL.Query().Get("types"))

	allowedTypes := map[string]bool{
		"large_airport":  true,
		"medium_airport": true,
		"small_airport":  true,
		"heliport":       false,
		"seaplane_base":  false,
	}
	if typesRaw != "" {
		allowedTypes = map[string]bool{}
		for _, part := range strings.Split(typesRaw, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "large", "large_airport":
				allowedTypes["large_airport"] = true
			case "medium", "medium_airport":
				allowedTypes["medium_airport"] = true
			case "small", "small_airport":
				allowedTypes["small_airport"] = true
			case "heliport":
				allowedTypes["heliport"] = true
				allowedTypes["seaplane_base"] = true
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	list, err := s.ensureAirports(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się pobrać bazy lotnisk OurAirports.")
		return
	}

	span := math.Max(bbox.MaxLon-bbox.MinLon, bbox.MaxLat-bbox.MinLat)
	features := make([]GeoJSONFeature, 0, 256)
	for _, a := range list {
		if q == "" {
			if !bbox.Contains(a.Lon, a.Lat) {
				continue
			}
			if !allowedTypes[a.Type] {
				continue
			}
			// Keep map crisp on continent/world zoom
			if span > 18 && a.Priority > 1 {
				continue
			}
			if span > 45 && a.Priority > 0 {
				continue
			}
		} else {
			if !strings.Contains(strings.ToLower(a.ICAO), q) &&
				!strings.Contains(strings.ToLower(a.IATA), q) &&
				!strings.Contains(strings.ToLower(a.Name), q) &&
				!strings.Contains(strings.ToLower(a.Municipality), q) {
				continue
			}
		}

		label := a.IATA
		if label == "" {
			label = a.ICAO
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   a.ICAO,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{a.Lon, a.Lat},
			},
			Properties: map[string]any{
				"icao":          a.ICAO,
				"iata":          a.IATA,
				"label":         label,
				"name":          a.Name,
				"airport_type":  a.Type,
				"type_pl":       airportTypePL(a.Type),
				"priority":      a.Priority,
				"elevation_ft":  a.ElevationFt,
				"elevation_m":   int(math.Round(float64(a.ElevationFt) * 0.3048)),
				"country":       a.Country,
				"municipality":  a.Municipality,
				"wikipedia_url": a.WikipediaURL,
				"home_url":      a.HomeURL,
				"source":        "OurAirports (Public Domain)",
			},
		})
		if len(features) >= maxAirportsResponse {
			break
		}
	}

	resp := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "OurAirports (Public Domain)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func normalizePortKey(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Service) ensurePorts(ctx context.Context) ([]portEntry, map[string]portEntry, error) {
	s.portsMu.RLock()
	if len(s.portsList) > 0 && time.Since(s.portsLoadedAt) < staticDatasetTTL {
		list, byKey := s.portsList, s.portsByKey
		s.portsMu.RUnlock()
		return list, byKey, nil
	}
	s.portsMu.RUnlock()

	s.portsLoadMu.Lock()
	defer s.portsLoadMu.Unlock()

	s.portsMu.RLock()
	if len(s.portsList) > 0 && time.Since(s.portsLoadedAt) < staticDatasetTTL {
		list, byKey := s.portsList, s.portsByKey
		s.portsMu.RUnlock()
		return list, byKey, nil
	}
	s.portsMu.RUnlock()

	data, err := s.loadOrDownloadFile(ctx, "world_ports_wpi.json", s.portsJSONURL, staticDatasetTTL, 12<<20)
	if err != nil {
		return nil, nil, err
	}

	var payload struct {
		Ports []portEntry `json:"ports"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, nil, err
	}

	list := make([]portEntry, 0, len(payload.Ports))
	byKey := make(map[string]portEntry, len(payload.Ports)*2)
	for _, p := range payload.Ports {
		if !validLonLat(p.Lon, p.Lat) || strings.TrimSpace(p.Name) == "" {
			continue
		}
		p.Priority = portPriority(p.PortSize)
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority < list[j].Priority
		}
		return list[i].Name < list[j].Name
	})
	for _, p := range list {
		k1 := normalizePortKey(p.Name)
		if k1 != "" {
			if _, exists := byKey[k1]; !exists {
				byKey[k1] = p
			}
		}
		k2 := normalizePortKey(p.PointOfInterest)
		if k2 != "" {
			if _, exists := byKey[k2]; !exists {
				byKey[k2] = p
			}
		}
	}

	s.portsMu.Lock()
	s.portsList = list
	s.portsByKey = byKey
	s.portsLoadedAt = time.Now()
	s.portsMu.Unlock()
	return list, byKey, nil
}

// ResolvePortDestination tries to match a raw AIS destination string (e.g. "PLGDN", "GDANSK", "DE HAM")
// to a real port from the 5,410-port NGA World Port Index.
func (s *Service) ResolvePortDestination(ctx context.Context, rawDest string) *portEntry {
	dest := strings.TrimSpace(rawDest)
	if len(dest) < 3 {
		return nil
	}
	_, byKey, err := s.ensurePorts(ctx)
	if err != nil || len(byKey) == 0 {
		return nil
	}

	// Clean common AIS prefixes/separators (e.g. "PL GDN", "PL>GDN", "FOR ORDERS", "GDANSK POLAND")
	norm := normalizePortKey(dest)
	if mapped, ok := unlocodeToPortName[norm]; ok {
		if p, found := byKey[normalizePortKey(mapped)]; found {
			cp := p
			return &cp
		}
	}
	if p, found := byKey[norm]; found {
		cp := p
		return &cp
	}

	// Try individual tokens (e.g. "PL GDANSK" or "GDYNIA ANCH")
	tokens := strings.FieldsFunc(strings.ToUpper(dest), func(r rune) bool {
		return r == ' ' || r == ',' || r == '/' || r == '-' || r == '>' || r == ';' || r == '.'
	})
	if len(tokens) >= 2 && len(tokens[0]) == 2 && len(tokens[1]) == 3 {
		code := tokens[0] + tokens[1]
		if mapped, ok := unlocodeToPortName[code]; ok {
			if p, found := byKey[normalizePortKey(mapped)]; found {
				cp := p
				return &cp
			}
		}
	}
	for _, tok := range tokens {
		k := normalizePortKey(tok)
		if len(k) < 4 {
			continue
		}
		if mapped, ok := unlocodeToPortName[k]; ok {
			if p, found := byKey[normalizePortKey(mapped)]; found {
				cp := p
				return &cp
			}
		}
		if p, found := byKey[k]; found {
			cp := p
			return &cp
		}
	}
	return nil
}

// HandlePorts serves global maritime ports from the NGA World Port Index (5,410 ports).
func (s *Service) HandlePorts(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 13.5, MinLat: 53.0, MaxLon: 25.0, MaxLat: 61.0,
	})
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	sizesRaw := strings.TrimSpace(r.URL.Query().Get("sizes"))
	allowedSizes := map[string]bool{}
	if sizesRaw != "" {
		for _, part := range strings.Split(sizesRaw, ",") {
			p := strings.ToLower(strings.TrimSpace(part))
			if p != "" {
				allowedSizes[p] = true
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	list, _, err := s.ensurePorts(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się pobrać bazy portów morskich WPI.")
		return
	}

	span := math.Max(bbox.MaxLon-bbox.MinLon, bbox.MaxLat-bbox.MinLat)
	features := make([]GeoJSONFeature, 0, 256)
	for _, p := range list {
		if q == "" {
			if !bbox.Contains(p.Lon, p.Lat) {
				continue
			}
			if len(allowedSizes) > 0 && !allowedSizes[strings.ToLower(p.PortSize)] {
				continue
			}
			if span > 35 && p.Priority > 1 {
				continue
			}
		} else {
			if !strings.Contains(strings.ToLower(p.Name), q) &&
				!strings.Contains(strings.ToLower(p.Country), q) &&
				!strings.Contains(strings.ToLower(p.PointOfInterest), q) {
				continue
			}
		}

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   strconv.Itoa(p.WPIID),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{p.Lon, p.Lat},
			},
			Properties: map[string]any{
				"wpi_id":               p.WPIID,
				"name":                 p.Name,
				"country":              p.Country,
				"state":                p.State,
				"port_size":            p.PortSize,
				"port_size_pl":         portSizePL(p.PortSize),
				"priority":             p.Priority,
				"max_vessel_size":      p.MaxVesselSize,
				"channel_depth_m":      p.ChannelDepthMaxM,
				"cargo_pier_depth_m":   p.CargoPierDepthMaxM,
				"oil_terminal_depth_m": p.OilTermDepthMaxM,
				"anchorage_depth_m":    p.AnchorageDepthMaxM,
				"tidal_range_m":        p.MeanTidalRangeM,
				"source":               "NGA World Port Index",
			},
		})
		if len(features) >= maxPortsResponse {
			break
		}
	}

	resp := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "NGA World Port Index (Pub 150)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	}
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// greatCircleArc generates an interpolated great-circle path [[lon, lat], ...] between two coordinates.
func greatCircleArc(lon1, lat1, lon2, lat2 float64, steps int) [][]float64 {
	if steps < 2 {
		steps = 2
	}
	if !validLonLat(lon1, lat1) || !validLonLat(lon2, lat2) {
		return nil
	}
	phi1, lam1 := lat1*math.Pi/180, lon1*math.Pi/180
	phi2, lam2 := lat2*math.Pi/180, lon2*math.Pi/180

	sinPhi1, cosPhi1 := math.Sin(phi1), math.Cos(phi1)
	sinPhi2, cosPhi2 := math.Sin(phi2), math.Cos(phi2)
	cosD := sinPhi1*sinPhi2 + cosPhi1*cosPhi2*math.Cos(lam2-lam1)
	if cosD > 1 {
		cosD = 1
	} else if cosD < -1 {
		cosD = -1
	}
	d := math.Acos(cosD)
	if d < 1e-6 {
		return [][]float64{{lon1, lat1}, {lon2, lat2}}
	}

	sinD := math.Sin(d)
	coords := make([][]float64, 0, steps+1)
	for i := 0; i <= steps; i++ {
		f := float64(i) / float64(steps)
		a := math.Sin((1-f)*d) / sinD
		b := math.Sin(f*d) / sinD
		x := a*cosPhi1*math.Cos(lam1) + b*cosPhi2*math.Cos(lam2)
		y := a*cosPhi1*math.Sin(lam1) + b*cosPhi2*math.Sin(lam2)
		z := a*sinPhi1 + b*sinPhi2
		lat := math.Atan2(z, math.Sqrt(x*x+y*y)) * 180 / math.Pi
		lon := math.Atan2(y, x) * 180 / math.Pi
		coords = append(coords, []float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5})
	}
	return coords
}

type adsbdbRouteResp struct {
	Response struct {
		FlightRoute *struct {
			Callsign     string `json:"callsign"`
			CallsignIATA string `json:"callsign_iata"`
			Airline      *struct {
				Name    string `json:"name"`
				ICAO    string `json:"icao"`
				IATA    string `json:"iata"`
				Country string `json:"country"`
			} `json:"airline"`
			Origin *struct {
				ICAO         string  `json:"icao_code"`
				IATA         string  `json:"iata_code"`
				Name         string  `json:"name"`
				Municipality string  `json:"municipality"`
				Country      string  `json:"country_iso_name"`
				Lat          float64 `json:"latitude"`
				Lon          float64 `json:"longitude"`
			} `json:"origin"`
			Destination *struct {
				ICAO         string  `json:"icao_code"`
				IATA         string  `json:"iata_code"`
				Name         string  `json:"name"`
				Municipality string  `json:"municipality"`
				Country      string  `json:"country_iso_name"`
				Lat          float64 `json:"latitude"`
				Lon          float64 `json:"longitude"`
			} `json:"destination"`
		} `json:"flightroute"`
	} `json:"response"`
}

type adsbdbAircraftResp struct {
	Response struct {
		Aircraft *struct {
			Type              string `json:"type"`
			ICAOType          string `json:"icao_type"`
			Manufacturer      string `json:"manufacturer"`
			Registration      string `json:"registration"`
			Owner             string `json:"registered_owner"`
			OwnerCountry      string `json:"registered_owner_country_name"`
			URLPhoto          string `json:"url_photo"`
			URLPhotoThumbnail string `json:"url_photo_thumbnail"`
		} `json:"aircraft"`
	} `json:"response"`
}

type hexdbAircraftResp struct {
	Registration string `json:"Registration"`
	Manufacturer string `json:"Manufacturer"`
	ICAOTypeCode string `json:"ICAOTypeCode"`
	Type         string `json:"Type"`
	Owners       string `json:"RegisteredOwners"`
}

type openSkyTrackResp struct {
	ICAO24    string  `json:"icao24"`
	Callsign  string  `json:"callsign"`
	StartTime float64 `json:"startTime"`
	EndTime   float64 `json:"endTime"`
	Path      [][]any `json:"path"`
}

// HandleAircraftDetails aggregates flight route (adsbdb), aircraft metadata & photo (adsbdb/hexdb),
// and real flown ADS-B trajectory (OpenSky /tracks/all) for a selected aircraft.
func (s *Service) HandleAircraftDetails(w http.ResponseWriter, r *http.Request) {
	icao24 := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("icao24")), "~"))
	if icao24 == "" {
		icao24 = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("hex")), "~"))
	}
	callsign := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("callsign")))
	curLon, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lon")), 64)
	curLat, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lat")), 64)

	if icao24 == "" && callsign == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany parametr icao24 lub callsign.")
		return
	}

	cacheKey := icao24 + "|" + callsign
	if cached, ok := s.aircraftDetailCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=120")
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		routeInfo   map[string]any
		originCoord [2]float64
		hasOrigin   bool
		destCoord   [2]float64
		hasDest     bool
		acInfo      map[string]any
		flownTrack  [][]float64
	)

	// 1. Flight Route (Origin -> Destination) via adsbdb.com (fallback hexdb.io + OurAirports)
	if callsign != "" && (s.adsbdbBase != "" || s.hexdbBase != "") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.adsbdbBase != "" {
				var resp adsbdbRouteResp
				u := fmt.Sprintf("%s/callsign/%s", s.adsbdbBase, url.PathEscape(callsign))
				if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && resp.Response.FlightRoute != nil {
					fr := resp.Response.FlightRoute
					info := map[string]any{
						"callsign":      fr.Callsign,
						"callsign_iata": fr.CallsignIATA,
					}
					if fr.Airline != nil {
						info["airline"] = fr.Airline.Name
						info["airline_iata"] = fr.Airline.IATA
					}
					if fr.Origin != nil && validLonLat(fr.Origin.Lon, fr.Origin.Lat) {
						info["origin"] = map[string]any{
							"icao":         fr.Origin.ICAO,
							"iata":         fr.Origin.IATA,
							"name":         fr.Origin.Name,
							"municipality": fr.Origin.Municipality,
							"country":      fr.Origin.Country,
							"lon":          fr.Origin.Lon,
							"lat":          fr.Origin.Lat,
						}
						mu.Lock()
						originCoord = [2]float64{fr.Origin.Lon, fr.Origin.Lat}
						hasOrigin = true
						mu.Unlock()
					}
					if fr.Destination != nil && validLonLat(fr.Destination.Lon, fr.Destination.Lat) {
						info["destination"] = map[string]any{
							"icao":         fr.Destination.ICAO,
							"iata":         fr.Destination.IATA,
							"name":         fr.Destination.Name,
							"municipality": fr.Destination.Municipality,
							"country":      fr.Destination.Country,
							"lon":          fr.Destination.Lon,
							"lat":          fr.Destination.Lat,
						}
						mu.Lock()
						destCoord = [2]float64{fr.Destination.Lon, fr.Destination.Lat}
						hasDest = true
						mu.Unlock()
					}
					mu.Lock()
					routeInfo = info
					mu.Unlock()
					return
				}
			}

			if s.hexdbBase != "" {
				var hr struct {
					Flight string `json:"flight"`
					Route  string `json:"route"`
				}
				u := fmt.Sprintf("%s/route/icao/%s", s.hexdbBase, url.PathEscape(callsign))
				if err := s.fetchJSON(ctx, u, nil, &hr); err == nil && strings.Contains(hr.Route, "-") {
					parts := strings.Split(strings.TrimSpace(hr.Route), "-")
					if len(parts) >= 2 {
						origICAO := strings.TrimSpace(parts[0])
						destICAO := strings.TrimSpace(parts[len(parts)-1])
						origApt, okO := s.lookupAirportByICAO(ctx, origICAO)
						destApt, okD := s.lookupAirportByICAO(ctx, destICAO)
						if okO || okD {
							info := map[string]any{
								"callsign": callsign,
							}
							if okO && validLonLat(origApt.Lon, origApt.Lat) {
								info["origin"] = map[string]any{
									"icao":         origApt.ICAO,
									"iata":         origApt.IATA,
									"name":         origApt.Name,
									"municipality": origApt.Municipality,
									"country":      origApt.Country,
									"lon":          origApt.Lon,
									"lat":          origApt.Lat,
								}
								mu.Lock()
								originCoord = [2]float64{origApt.Lon, origApt.Lat}
								hasOrigin = true
								mu.Unlock()
							}
							if okD && validLonLat(destApt.Lon, destApt.Lat) {
								info["destination"] = map[string]any{
									"icao":         destApt.ICAO,
									"iata":         destApt.IATA,
									"name":         destApt.Name,
									"municipality": destApt.Municipality,
									"country":      destApt.Country,
									"lon":          destApt.Lon,
									"lat":          destApt.Lat,
								}
								mu.Lock()
								destCoord = [2]float64{destApt.Lon, destApt.Lat}
								hasDest = true
								mu.Unlock()
							}
							mu.Lock()
							routeInfo = info
							mu.Unlock()
						}
					}
				}
			}
		}()
	}

	// 2. Aircraft Metadata & Photo via adsbdb.com (fallback hexdb.io)
	if icao24 != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			info := map[string]any{}
			if s.adsbdbBase != "" {
				var resp adsbdbAircraftResp
				u := fmt.Sprintf("%s/aircraft/%s", s.adsbdbBase, url.PathEscape(strings.ToUpper(icao24)))
				if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && resp.Response.Aircraft != nil {
					a := resp.Response.Aircraft
					info["registration"] = a.Registration
					info["manufacturer"] = a.Manufacturer
					info["type"] = a.Type
					info["icao_type"] = a.ICAOType
					info["owner"] = a.Owner
					info["owner_country"] = a.OwnerCountry
					photo := strings.TrimSpace(a.URLPhotoThumbnail)
					if photo == "" {
						photo = strings.TrimSpace(a.URLPhoto)
					}
					if isAllowedAircraftPhotoURL(photo) {
						info["photo_proxy_url"] = "/api/live/aircraft-photo?url=" + url.QueryEscape(photo)
					}
				}
			}
			if len(info) == 0 && s.hexdbBase != "" {
				var h hexdbAircraftResp
				u := fmt.Sprintf("%s/aircraft/%s", s.hexdbBase, url.PathEscape(strings.ToUpper(icao24)))
				if err := s.fetchJSON(ctx, u, nil, &h); err == nil && (h.Registration != "" || h.Type != "") {
					info["registration"] = h.Registration
					info["manufacturer"] = h.Manufacturer
					info["type"] = h.Type
					info["icao_type"] = h.ICAOTypeCode
					info["owner"] = h.Owners
				}
			}
			if len(info) > 0 {
				mu.Lock()
				acInfo = info
				mu.Unlock()
			}
		}()
	}

	// 3. Actual Flown ADS-B Trajectory via OpenSky Network /tracks/all
	if icao24 != "" && s.openSkyTrackURL != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var tr openSkyTrackResp
			u := fmt.Sprintf("%s?icao24=%s&time=0", s.openSkyTrackURL, url.QueryEscape(icao24))
			if err := s.fetchJSON(ctx, u, nil, &tr); err == nil && len(tr.Path) >= 1 {
				pts := make([][]float64, 0, len(tr.Path))
				for _, wp := range tr.Path {
					if len(wp) < 3 {
						continue
					}
					lat, ok1 := wp[1].(float64)
					lon, ok2 := wp[2].(float64)
					if !ok1 || !ok2 || !validLonLat(lon, lat) {
						continue
					}
					pts = append(pts, []float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5})
				}
				if len(pts) >= 1 {
					mu.Lock()
					flownTrack = pts
					mu.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	// Fallback to server-recorded live ADS-B trail when OpenSky track is unavailable
	if len(flownTrack) < 2 && icao24 != "" {
		if rec := s.getRecordedAircraftTrail(icao24); len(rec) > len(flownTrack) {
			flownTrack = rec
		}
	}

	// Append current live coordinate to flown track if available
	if len(flownTrack) > 0 && validLonLat(curLon, curLat) {
		last := flownTrack[len(flownTrack)-1]
		if math.Abs(last[0]-curLon) > 0.002 || math.Abs(last[1]-curLat) > 0.002 {
			flownTrack = append(flownTrack, []float64{curLon, curLat})
		}
	}
	if len(flownTrack) < 2 {
		flownTrack = nil
	}

	// Build geodesic arcs for planned route
	var plannedArc [][]float64
	var originArc [][]float64
	if hasOrigin && hasDest {
		if validLonLat(curLon, curLat) {
			plannedArc = greatCircleArc(curLon, curLat, destCoord[0], destCoord[1], 32)
			if len(flownTrack) < 2 {
				originArc = greatCircleArc(originCoord[0], originCoord[1], curLon, curLat, 32)
			}
		} else {
			plannedArc = greatCircleArc(originCoord[0], originCoord[1], destCoord[0], destCoord[1], 40)
		}
	} else if hasDest && validLonLat(curLon, curLat) {
		plannedArc = greatCircleArc(curLon, curLat, destCoord[0], destCoord[1], 32)
	}

	payload := map[string]any{
		"icao24":        icao24,
		"callsign":      callsign,
		"route":         routeInfo,
		"aircraft":      acInfo,
		"flown_track":   flownTrack,
		"origin_arc":    originArc,
		"planned_arc":   plannedArc,
		"track_points":  len(flownTrack),
		"has_route":     routeInfo != nil,
		"has_live_path": len(flownTrack) >= 2,
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji szczegółów lotu.")
		return
	}
	if routeInfo != nil || len(flownTrack) >= 2 || acInfo != nil {
		s.aircraftDetailCache.Set(cacheKey, encoded)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=120")
	_, _ = w.Write(encoded)
}

var allowedAircraftPhotoHosts = map[string]bool{
	"image.airport-data.com": true,
	"airport-data.com":       true,
	"www.airport-data.com":   true,
}

func isAllowedAircraftPhotoURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	return allowedAircraftPhotoHosts[strings.ToLower(u.Hostname())]
}

// HandleAircraftPhoto safely proxies allowlisted aircraft thumbnails from airport-data.com
// so they render under strict img-src 'self' CSP without leaking user IPs.
func (s *Service) HandleAircraftPhoto(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if !isAllowedAircraftPhotoURL(rawURL) {
		httpx.WriteError(w, http.StatusForbidden, "Niedozwolony adres zdjęcia samolotu.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy URL zdjęcia.")
		return
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := s.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		httpx.WriteError(w, http.StatusNotFound, "Zdjęcie niedostępne.")
		return
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		httpx.WriteError(w, http.StatusBadGateway, "Nieprawidłowy format zdjęcia.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || len(data) == 0 {
		httpx.WriteError(w, http.StatusBadGateway, "Błąd odczytu zdjęcia.")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}
