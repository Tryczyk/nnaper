package live

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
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
