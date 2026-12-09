package live

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

type aisPosition struct {
	MMSI      int64
	Lon       float64
	Lat       float64
	SOG       float64
	COG       float64
	Heading   float64
	NavStat   int
	UpdatedMs int64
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

// HandleShips serves live AIS vessel positions (Baltic Sea / Gulf of Gdańsk / Nordic)
// from Fintraffic Digitraffic Marine Open Data (CC BY 4.0, zero API key).
func (s *Service) HandleShips(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 13.5, MinLat: 53.5, MaxLon: 25.0, MaxLat: 61.0,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	positions, meta, err := s.getAISData(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Źródło AIS (statki na żywo) jest chwilowo niedostępne.")
		return
	}

	cLon, cLat := bbox.Center()
	type scoredShip struct {
		pos  aisPosition
		dist float64
	}
	matched := make([]scoredShip, 0, 256)
	for _, p := range positions {
		if !bbox.Contains(p.Lon, p.Lat) {
			continue
		}
		d := (p.Lon-cLon)*(p.Lon-cLon) + (p.Lat-cLat)*(p.Lat-cLat)
		matched = append(matched, scoredShip{pos: p, dist: d})
	}

	const maxShips = 400
	if len(matched) > maxShips {
		sort.Slice(matched, func(i, j int) bool { return matched[i].dist < matched[j].dist })
		matched = matched[:maxShips]
	}

	features := make([]GeoJSONFeature, 0, len(matched))
	for _, item := range matched {
		p := item.pos
		m := meta[p.MMSI]
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = fmt.Sprintf("MMSI %d", p.MMSI)
		}
		heading := p.Heading
		if heading < 0 || heading >= 360 || heading == 511 {
			heading = p.COG
		}
		heading = math.Mod(heading+360, 360)

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   strconv.FormatInt(p.MMSI, 10),
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{p.Lon, p.Lat},
			},
			Properties: map[string]any{
				"mmsi":            p.MMSI,
				"name":            name,
				"callsign":        strings.TrimSpace(m.CallSign),
				"ship_type":       m.ShipType,
				"ship_type_label": translateAISShipTypePL(m.ShipType),
				"speed_kt":        math.Round(p.SOG*10) / 10,
				"speed_kmh":       math.Round(p.SOG*1.852*10) / 10,
				"heading":         math.Round(heading),
				"cog":             math.Round(p.COG*10) / 10,
				"destination":     strings.TrimSpace(m.Destination),
				"draught_m":       math.Round(m.Draught) / 10.0,
				"nav_status":      translateNavStatusPL(p.NavStat),
				"source":          "Digitraffic Marine AIS",
			},
		})
	}

	w.Header().Set("Cache-Control", "public, max-age=20")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Fintraffic Digitraffic Marine AIS (CC BY 4.0)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	})
}

func (s *Service) getAISData(ctx context.Context) ([]aisPosition, map[int64]aisVesselMeta, error) {
	now := time.Now()
	s.shipsMu.RLock()
	needLoc := len(s.shipsLocations) == 0 || now.Sub(s.shipsCachedAt) > 25*time.Second
	needMeta := len(s.vesselsMeta) == 0 || now.Sub(s.vesselsCachedAt) > 20*time.Minute
	locs := s.shipsLocations
	meta := s.vesselsMeta
	s.shipsMu.RUnlock()

	headers := map[string]string{"Digitraffic-User": digitrafficUserHeader}

	if needLoc {
		fromMs := now.Add(-30 * time.Minute).UnixMilli()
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
					MMSI:      mmsi,
					Lon:       lon,
					Lat:       lat,
					SOG:       f.Properties.SOG,
					COG:       f.Properties.COG,
					Heading:   f.Properties.Heading,
					NavStat:   f.Properties.NavStat,
					UpdatedMs: f.Properties.TimestampExternal,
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
	case code == 36:
		return "Żaglowiec"
	case code == 37:
		return "Jacht / Rekreacyjny"
	case code == 50:
		return "Pilotówka"
	case code == 51:
		return "Jednostka ratownicza (SAR)"
	case code == 55:
		return "Jednostka służb / wojskowa"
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
