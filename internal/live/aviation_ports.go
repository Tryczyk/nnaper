package live

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"nnaper/internal/httpx"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
