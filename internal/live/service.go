package live

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/cache"
)

const (
	maxUpstreamJSONBytes  = 12 << 20 // 12 MiB
	maxCameraImageBytes   = 4 << 20  // 4 MiB
	defaultUserAgent      = "NNaper/2.0 (https://github.com/Tryczyk/nnaper)"
	digitrafficUserHeader = "NNaper/2.0"
)

type shipTileEntry struct {
	Body    []byte
	Gzipped bool
	Empty   bool
}

type acTrailPoint struct {
	Lon float64
	Lat float64
	At  time.Time
}

// GeoJSONFeatureCollection is a standard RFC 7946 FeatureCollection response.
type GeoJSONFeatureCollection struct {
	Type     string           `json:"type"`
	Source   string           `json:"source,omitempty"`
	Updated  string           `json:"updated_at,omitempty"`
	Count    int              `json:"count"`
	Features []GeoJSONFeature `json:"features"`
}

type GeoJSONFeature struct {
	Type       string          `json:"type"`
	ID         string          `json:"id,omitempty"`
	Geometry   GeoJSONGeometry `json:"geometry"`
	Properties map[string]any  `json:"properties"`
}

type GeoJSONGeometry struct {
	Type        string    `json:"type"`
	Coordinates []float64 `json:"coordinates"`
}

type BBox struct {
	MinLon float64
	MinLat float64
	MaxLon float64
	MaxLat float64
}

func (b BBox) Contains(lon, lat float64) bool {
	return lon >= b.MinLon && lon <= b.MaxLon && lat >= b.MinLat && lat <= b.MaxLat
}

func (b BBox) Center() (lon, lat float64) {
	return (b.MinLon + b.MaxLon) / 2.0, (b.MinLat + b.MaxLat) / 2.0
}

type Options struct {
	WindyWebcamsAPIKey string
	CacheDir           string
	OSRMURL            string
}

type Service struct {
	pool       *pgxpool.Pool
	httpClient *http.Client
	opts       Options
	cacheDir   string

	// Upstream base URLs (overridable in unit tests)
	adsbLolBase        string
	adsbFiBase         string
	openSkyBase        string
	openSkyTrackURL    string
	adsbdbBase         string
	hexdbBase          string
	airportsCSVURL     string
	portsJSONURL       string
	giosBaseURL        string
	openWatersBase     string
	digitrafficAIS     string
	digitrafficRoad    string
	tristarGdynia      string
	eismoinfoURL       string
	vegagerdinURL      string
	autobahnBase       string
	gdanskBskURL       string
	ztmGdanskGPSURL    string
	gdanskStopsURL     string
	gdanskDepBase      string
	gdyniaStopsURL     string
	gdyniaDelaysBase   string
	gdyniaVPURL        string
	gdyniaTUURL        string
	gdyniaRoutesURL    string
	gdyniaFleetBaseURL string
	gdanskFleetURL     string
	szczecinVehURL     string
	szczecinStopsURL   string
	szczecinDepBase    string
	poznanRTURL        string
	krakowRTTramsURL   string
	krakowRTBusesURL   string
	krakowRTMobURL     string
	krakowTUTramsURL   string
	krakowTUBusesURL   string
	torunRTURL         string
	legnicaRTURL       string
	imgwSynopURL       string
	imgwWarningsURL    string
	rainviewerURL      string
	windyBase          string
	osrmURL            string
	osrmFallbackURL    string

	gtfs *gtfsEngine

	quickStopsMu sync.RWMutex
	quickStops   map[string][]simpleStopEntry
	quickStopsAt map[string]time.Time

	aircraftCache       *cache.LRU[[]byte]
	aircraftDetailCache *cache.LRU[[]byte]
	radarCache          *cache.LRU[[]byte]
	incidentsCache      *cache.LRU[[]byte]
	weatherCache        *cache.LRU[[]byte]
	airQualityCache     *cache.LRU[[]byte]
	transitCache        *cache.LRU[[]byte]
	tripRouteCache      *cache.LRU[[][]float64]
	shipTileCache       *cache.LRU[shipTileEntry]
	shipBBoxCache       *cache.LRU[[]byte]
	shipDetailCache     *cache.LRU[[]byte]
	shipTrackCache      *cache.LRU[[]byte]

	globalAcMu       sync.RWMutex
	globalAcCachedAt time.Time
	globalAcTTL      time.Duration
	globalAcFeatures []GeoJSONFeature

	airportsMu       sync.RWMutex
	airportsLoadMu   sync.Mutex
	airportsLoadedAt time.Time
	airportsList     []airportEntry
	airportsByICAO   map[string]airportEntry

	acTrailsMu       sync.RWMutex
	acTrails         map[string][]acTrailPoint
	acTrailsPrunedAt time.Time

	portsMu       sync.RWMutex
	portsLoadMu   sync.Mutex
	portsLoadedAt time.Time
	portsList     []portEntry
	portsByKey    map[string]portEntry

	shipsMu         sync.RWMutex
	shipsCachedAt   time.Time
	shipsLocations  []aisPosition
	vesselsCachedAt time.Time
	vesselsMeta     map[int64]aisVesselMeta

	camsMu       sync.RWMutex
	camsCachedAt time.Time
	camsList     []cameraEntry
	camsByID     map[string]cameraEntry

	fleetMu             sync.RWMutex
	gdyniaFleet         map[string]fleetVehicleMeta
	gdyniaFleetAt       time.Time
	gdyniaFleetLoading  bool
	gdyniaRoutes        map[string]gdyniaRouteInfo
	gdyniaRoutesAt      time.Time
	gdyniaRoutesLoading bool
	gdanskFleet         map[string]fleetVehicleMeta
	gdanskFleetAt       time.Time
	gdanskFleetLoading  bool

	gdyniaTUMu     sync.RWMutex
	gdyniaTUDelays map[string]int32
	gdyniaTUAt     time.Time

	sorPageURL             string
	sorDefaultDirectoryURL string
	sorAPIBaseURL          string
	sorCache               *cache.LRU[[]byte]
	sorDirMu               sync.RWMutex
	sorDirList             []sorHospitalMeta
	sorDirAt               time.Time

	fuelPricesURL string
	fuel          fuelPriceStore

	hydroURL          string
	hydro             feed[[]imgwHydroRow]
	celestrakBase     string
	satellites        feed[satelliteSet]
	cloudsURL         string
	clouds            feed[[]byte]
	swpcBase          string
	aurora            feed[auroraData]
	gfsURL            string
	wind              feed[windData]
	quakesBase        string
	quakes            feed[[]quake]
	openMeteoURL      string
	routeWeatherCache *cache.LRU[[]byte]
}

func NewService(pool *pgxpool.Pool, opts Options) *Service {
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir = "data/live_cache"
	}
	return &Service{
		pool: pool,
		httpClient: &http.Client{
			Timeout: 12 * time.Second,
		},
		opts:               opts,
		cacheDir:           cacheDir,
		adsbLolBase:        "https://api.adsb.lol/v2",
		adsbFiBase:         "https://opendata.adsb.fi/api/v2",
		openSkyBase:        "https://opensky-network.org/api/states/all",
		openSkyTrackURL:    defaultOpenSkyTrack,
		adsbdbBase:         defaultAdsbdbBase,
		hexdbBase:          defaultHexdbBase,
		airportsCSVURL:     defaultAirportsCSVURL,
		portsJSONURL:       defaultPortsJSONURL,
		giosBaseURL:        defaultGiosBaseURL,
		openWatersBase:     "https://ais.openwaters.io",
		digitrafficAIS:     "https://meri.digitraffic.fi/api/ais/v1",
		digitrafficRoad:    "https://tie.digitraffic.fi/api",
		tristarGdynia:      "https://api.zdiz.gdynia.pl/ri",
		eismoinfoURL:       "https://eismoinfo.lt/eismoinfo-backend/camera-info-table",
		vegagerdinURL:      "https://gagnaveita.vegagerdin.is/api/vefmyndavelar2014_1",
		autobahnBase:       "https://verkehr.autobahn.de/o/autobahn",
		gdanskBskURL:       "https://files.cloudgdansk.pl/d/otwarte-dane/ztm/bsk.json",
		ztmGdanskGPSURL:    "https://ckan2.multimediagdansk.pl/gpsPositions?v=2",
		gdanskStopsURL:     defaultGdanskStopsURL,
		gdanskDepBase:      defaultGdanskDepBase,
		gdyniaStopsURL:     defaultGdyniaStopsURL,
		gdyniaDelaysBase:   defaultGdyniaDelaysBase,
		gdyniaVPURL:        defaultGdyniaVPURL,
		gdyniaTUURL:        defaultGdyniaTUURL,
		gdyniaRoutesURL:    defaultGdyniaRoutesURL,
		gdyniaFleetBaseURL: defaultGdyniaFleetBaseURL,
		gdanskFleetURL:     defaultGdanskFleetURL,
		szczecinVehURL:     defaultSzczecinVehURL,
		szczecinStopsURL:   defaultSzczecinStopsURL,
		szczecinDepBase:    defaultSzczecinDepBase,
		poznanRTURL:        defaultPoznanRTURL,
		krakowRTTramsURL:   defaultKrakowRTTramsURL,
		krakowRTBusesURL:   defaultKrakowRTBusesURL,
		krakowRTMobURL:     defaultKrakowRTMobURL,
		krakowTUTramsURL:   defaultKrakowTUTramsURL,
		krakowTUBusesURL:   defaultKrakowTUBusesURL,
		torunRTURL:         defaultTorunRTURL,
		legnicaRTURL:       defaultLegnicaRTURL,
		imgwSynopURL:       "https://danepubliczne.imgw.pl/api/data/synop",
		imgwWarningsURL:    "https://danepubliczne.imgw.pl/api/data/warningsmeteo",
		rainviewerURL:      "https://api.rainviewer.com/public/weather-maps.json",
		windyBase:          "https://api.windy.com/webcams/api/v3",
		osrmURL:            strings.TrimRight(strings.TrimSpace(opts.OSRMURL), "/"),
		osrmFallbackURL:    "https://router.project-osrm.org",
		gtfs:               newGTFSEngine(cacheDir, nil),
		quickStops:         make(map[string][]simpleStopEntry),
		quickStopsAt:       make(map[string]time.Time),
		acTrails:           make(map[string][]acTrailPoint),
		aircraftCache: cache.NewLRU[[]byte](256, 16<<20, 12*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		aircraftDetailCache: cache.NewLRU[[]byte](512, 8<<20, 5*time.Minute, func(b []byte) int64 {
			return int64(len(b))
		}),
		globalAcTTL: 45 * time.Second,
		radarCache: cache.NewLRU[[]byte](4, 1<<20, 3*time.Minute, func(b []byte) int64 {
			return int64(len(b))
		}),
		incidentsCache: cache.NewLRU[[]byte](16, 4<<20, 3*time.Minute, func(b []byte) int64 {
			return int64(len(b))
		}),
		weatherCache: cache.NewLRU[[]byte](4, 2<<20, 8*time.Minute, func(b []byte) int64 {
			return int64(len(b))
		}),
		airQualityCache: cache.NewLRU[[]byte](4, 4<<20, giosCacheTTL, func(b []byte) int64 {
			return int64(len(b))
		}),
		transitCache: cache.NewLRU[[]byte](4, 4<<20, 12*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		tripRouteCache: cache.NewLRU[[][]float64](256, 8<<20, 6*time.Hour, func(pts [][]float64) int64 {
			return int64(len(pts)*32 + 64)
		}),
		shipTileCache: cache.NewLRU[shipTileEntry](512, 32<<20, 15*time.Second, func(e shipTileEntry) int64 {
			return int64(len(e.Body)) + 64
		}),
		shipBBoxCache: cache.NewLRU[[]byte](64, 16<<20, 20*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		sorPageURL:             defaultSORPageURL,
		sorDefaultDirectoryURL: defaultSORDirectoryURL,
		sorAPIBaseURL:          defaultSORAPIBaseURL,
		sorCache: cache.NewLRU[[]byte](64, 8<<20, 60*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		shipDetailCache: cache.NewLRU[[]byte](256, 4<<20, 30*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		shipTrackCache: cache.NewLRU[[]byte](128, 8<<20, 60*time.Second, func(b []byte) int64 {
			return int64(len(b))
		}),
		fuelPricesURL: defaultFuelPricesURL,
		hydroURL:      defaultHydroURL,
		celestrakBase: defaultCelestrakBase,
		cloudsURL:     defaultCloudsURL,
		swpcBase:      defaultSWPCBase,
		gfsURL:        defaultGFSURL,
		quakesBase:    defaultQuakesBase,
		openMeteoURL:  defaultOpenMeteoURL,
		routeWeatherCache: cache.NewLRU[[]byte](128, 8<<20, 20*time.Minute, func(b []byte) int64 {
			return int64(len(b))
		}),
		vesselsMeta: make(map[int64]aisVesselMeta),
		camsByID:    make(map[string]cameraEntry),
	}
}

func parseBBoxParam(raw string, fallback BBox) BBox {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return fallback
	}
	var v [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fallback
		}
		v[i] = f
	}
	minLon, minLat, maxLon, maxLat := v[0], v[1], v[2], v[3]
	if minLon > maxLon {
		minLon, maxLon = maxLon, minLon
	}
	if minLat > maxLat {
		minLat, maxLat = maxLat, minLat
	}
	minLon = math.Max(-180, math.Min(180, minLon))
	maxLon = math.Max(-180, math.Min(180, maxLon))
	minLat = math.Max(-85, math.Min(85, minLat))
	maxLat = math.Max(-85, math.Min(85, maxLat))
	return BBox{MinLon: minLon, MinLat: minLat, MaxLon: maxLon, MaxLat: maxLat}
}

func validLonLat(lon, lat float64) bool {
	return !math.IsNaN(lon) && !math.IsNaN(lat) &&
		!math.IsInf(lon, 0) && !math.IsInf(lat, 0) &&
		lon >= -180 && lon <= 180 && lat >= -90 && lat <= 90 &&
		!(lon == 0 && lat == 0)
}

func (s *Service) fetchJSON(ctx context.Context, rawURL string, extraHeaders map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}

	var reader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return fmt.Errorf("gzip decode: %w", err)
		}
		defer gz.Close()
		reader = gz
	}

	data, err := io.ReadAll(io.LimitReader(reader, maxUpstreamJSONBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

var allowedCameraImageHosts = map[string]bool{
	"api.zdiz.gdynia.pl":        true,
	"weathercam.digitraffic.fi": true,
	"eismoinfo.lt":              true,
	"www.vegagerdin.is":         true,
	"images-webcams.windy.com":  true,
	"static.webcamera.pl":       true,
	"g0.ipcamlive.com":          true,
}

// isAllowedCameraImageURL enforces a strict SSRF allowlist for proxied live camera snapshots.
func isAllowedCameraImageURL(rawURL string, extraAllowedHosts map[string]bool) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	if allowedCameraImageHosts[host] {
		return true
	}
	if extraAllowedHosts != nil && extraAllowedHosts[host] {
		return true
	}
	return false
}
