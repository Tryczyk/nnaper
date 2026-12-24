package routing

import (
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
	"nnaper/internal/cache"
	"nnaper/internal/httpx"
)

type Service struct {
	pool             *pgxpool.Pool
	osrmURL          string
	httpClient       *http.Client
	globalOSRMURL    string
	globalBbox       [4]float64
	hasGlobalBbox    bool
	globalLimiter    *httpx.RateLimiter
	globalCache      *cache.LRU[RoutePlanResponse]
	globalHTTPClient *http.Client
	subgraphCache    *cache.LRU[[]GraphEdge]
	traversedCache   *cache.LRU[map[int64]bool]
	coveredCache     *cache.LRU[map[int64]bool]
	turnCache        *cache.LRU[map[int64][]turnRule]
	sfGroup          singleflight.Group
}

func NewService(pool *pgxpool.Pool, osrmURL string) *Service {
	return &Service{
		pool:    pool,
		osrmURL: strings.TrimRight(osrmURL, "/"),
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		subgraphCache: cache.NewLRU[[]GraphEdge](16, 64*1024*1024, 10*time.Minute, func(edges []GraphEdge) int64 {
			return int64(len(edges))*256 + 64
		}),
		traversedCache: cache.NewLRU[map[int64]bool](128, 32*1024*1024, 2*time.Minute, func(m map[int64]bool) int64 {
			return int64(len(m))*24 + 64
		}),
		turnCache: cache.NewLRU[map[int64][]turnRule](1, 256*1024*1024, 10*time.Minute, func(m map[int64][]turnRule) int64 {
			return int64(len(m))*96 + 64
		}),
		coveredCache: cache.NewLRU[map[int64]bool](128, 32*1024*1024, 2*time.Minute, func(m map[int64]bool) int64 {
			return int64(len(m))*24 + 64
		}),
	}
}

// InvalidateGraphCache clears cached road edges (e.g., after OSM PBF re-indexing).
func (s *Service) InvalidateGraphCache() {
	if s.subgraphCache != nil {
		s.subgraphCache.Clear()
	}
	if s.turnCache != nil {
		s.turnCache.Clear()
	}
}

// InvalidateUserTraversed clears cached traversed-grid entries for a given user.
func (s *Service) InvalidateUserTraversed(userID string) {
	if userID == "" {
		if s.traversedCache != nil {
			s.traversedCache.Clear()
		}
		if s.coveredCache != nil {
			s.coveredCache.Clear()
		}
		return
	}
	if s.traversedCache != nil {
		s.traversedCache.InvalidatePrefix(userID + "|")
	}
	if s.coveredCache != nil {
		s.coveredCache.InvalidatePrefix(userID + "|")
	}
}

// CacheMetrics przechowuje statystyki rozmiaru pojedynczej pamięci podręcznej LRU.
type CacheMetrics struct {
	Entries int   `json:"entries"`
	Bytes   int64 `json:"bytes"`
}

// CacheStats zwraca aktualne metryki pamięci podręcznych serwisu trasowania.
func (s *Service) CacheStats() map[string]CacheMetrics {
	out := make(map[string]CacheMetrics, 3)
	if s == nil {
		return out
	}
	if s.subgraphCache != nil {
		out["subgraph"] = CacheMetrics{Entries: s.subgraphCache.Len(), Bytes: s.subgraphCache.Bytes()}
	}
	if s.traversedCache != nil {
		out["traversed"] = CacheMetrics{Entries: s.traversedCache.Len(), Bytes: s.traversedCache.Bytes()}
	}
	if s.globalCache != nil {
		out["global"] = CacheMetrics{Entries: s.globalCache.Len(), Bytes: s.globalCache.Bytes()}
	}
	return out
}

// ConfigureGlobalFallback konfiguruje globalny routing OSRM poza lokalnym regionem.
func (s *Service) ConfigureGlobalFallback(globalOSRMURL string, localBbox [4]float64) {
	cleaned := strings.TrimRight(strings.TrimSpace(globalOSRMURL), "/")
	s.globalOSRMURL = cleaned
	s.globalBbox = localBbox
	s.hasGlobalBbox = cleaned != "" && localBbox[2] > localBbox[0] && localBbox[3] > localBbox[1]
	if cleaned == "" {
		s.globalLimiter = nil
		s.globalCache = nil
		s.globalHTTPClient = nil
		return
	}
	s.globalLimiter = httpx.NewRateLimiter(15, 5)
	s.globalCache = cache.NewLRU[RoutePlanResponse](128, 16*1024*1024, 15*time.Minute, func(r RoutePlanResponse) int64 {
		return int64(len(r.Coordinates)*16+len(r.Steps)*128) + 256
	})
	s.globalHTTPClient = &http.Client{
		Timeout: 8 * time.Second,
	}
}

type AvoidPoint struct {
	Lon     float64 `json:"lon"`
	Lat     float64 `json:"lat"`
	RadiusM float64 `json:"radius_m"`
}

type RoutePreferences struct {
	AversionSpeedBumps     float64 `json:"aversion_speed_bumps"`
	AversionIntersections  float64 `json:"aversion_intersections"`
	AversionCrossings      float64 `json:"aversion_crossings"`
	AversionRoundabouts    float64 `json:"aversion_roundabouts"`
	AversionTrafficSignals float64 `json:"aversion_traffic_signals"`
	AversionHighways       float64 `json:"aversion_highways"`
	AversionTraversed      float64 `json:"aversion_traversed"`
	AversionBelowSpeed     float64 `json:"aversion_below_speed"`
	AvoidBelowSpeedKMH     float64 `json:"avoid_below_speed_kmh"`
	AvoidBelowSpeed        bool    `json:"avoid_below_speed"`
	AversionAboveSpeed     float64 `json:"aversion_above_speed"`
	AvoidAboveSpeedKMH     float64 `json:"avoid_above_speed_kmh"`
	AvoidAboveSpeed        bool    `json:"avoid_above_speed"`
	AvoidTraversed         bool    `json:"avoid_traversed"`
	AvoidHighways          bool    `json:"avoid_highways"`
	AutoExploratory        bool    `json:"auto_exploratory"`
	preferNew              bool    // ustawiane przez PreferNewRoads
}

type RoutePlanRequest struct {
	Points        [][2]float64     `json:"points"` // [lon, lat]
	AvoidPoints   []AvoidPoint     `json:"avoid_points"`
	AvoidMode     string           `json:"avoid_mode"` // "high_cost" | "exclude"
	Preferences   RoutePreferences `json:"preferences"`
	AutoGenerate  bool             `json:"auto_generate"`
	TargetKM      float64          `json:"target_km"`
	TargetMinutes float64          `json:"target_minutes"`
	ReturnToStart bool             `json:"return_to_start"`
	// PreferNewRoads: wśród pętli o zadanej długości wygrywa ta z największą liczbą nieprzejechanych dróg.
	PreferNewRoads bool   `json:"prefer_new_roads"`
	ProfileID      string `json:"profile_id"`
	Alternatives   bool   `json:"alternatives"`
}

type RouteObstacleSummary struct {
	SpeedBumps      int     `json:"speed_bumps"`
	Crossings       int     `json:"crossings"`
	TrafficSignals  int     `json:"traffic_signals"`
	Roundabouts     int     `json:"roundabouts"`
	Intersections   int     `json:"intersections"`
	TraversedEdges  int     `json:"traversed_edges"`
	NewRoadsPercent float64 `json:"new_roads_percent"`
}

type RouteStep struct {
	Instruction   string     `json:"instruction"`
	Maneuver      string     `json:"maneuver"` // depart|straight|slight_left|left|sharp_left|slight_right|right|sharp_right|uturn|roundabout|arrive
	RoadName      string     `json:"road_name,omitempty"`
	DistanceM     float64    `json:"distance_m"`
	DurationS     float64    `json:"duration_s"`
	SpeedLimitKMH float64    `json:"speed_limit_kmh,omitempty"`
	Location      [2]float64 `json:"location"` // [lon, lat]
	CoordIndex    int        `json:"coord_index"`
}

type RouteAlternative struct {
	ID                string               `json:"id"`
	Label             string               `json:"label"`
	DistanceM         float64              `json:"distance_m"`
	DurationS         float64              `json:"duration_s"`
	Coordinates       [][2]float64         `json:"coordinates"`
	Legs              []RouteLegSummary    `json:"legs"`
	Steps             []RouteStep          `json:"steps,omitempty"`
	Obstacles         RouteObstacleSummary `json:"obstacles"`
	NewRoadsM         float64              `json:"new_roads_m"`
	NewRoadsPercent   float64              `json:"new_roads_percent"`
	SpeedCamerasCount int                  `json:"speed_cameras_count"`
	OPPCount          int                  `json:"opp_count"`
}

type RoutePlanResponse struct {
	Status             string               `json:"status"`
	Source             string               `json:"source,omitempty"`
	Warnings           []string             `json:"warnings,omitempty"`
	RelaxedAvoidMode   bool                 `json:"relaxed_avoid_mode,omitempty"`
	ViolatedAvoidCount int                  `json:"violated_avoid_count,omitempty"`
	DistanceM          float64              `json:"distance_m"`
	DurationS          float64              `json:"duration_s"`
	Coordinates        [][2]float64         `json:"coordinates"`
	Waypoints          [][2]float64         `json:"waypoints"`
	Legs               []RouteLegSummary    `json:"legs"`
	Steps              []RouteStep          `json:"steps,omitempty"`
	Obstacles          RouteObstacleSummary `json:"obstacles"`
	AvoidedCount       int                  `json:"avoided_count"`
	NewRoadsM          float64              `json:"new_roads_m"`
	Alternatives       []RouteAlternative   `json:"alternatives,omitempty"`
}

type RouteLegSummary struct {
	DistanceM   float64      `json:"distance_m"`
	DurationS   float64      `json:"duration_s"`
	Coordinates [][2]float64 `json:"coordinates"`
}

type GraphEdge struct {
	EdgeID             int64
	WayID              int64
	SourceNode         int64
	TargetNode         int64
	Oneway             int16
	Highway            string
	Name               string
	LengthM            float64
	SpeedKMH           float64
	DurationS          float64
	IsRoundabout       bool
	SpeedBumps         int
	Crossings          int
	TrafficSignals     int
	IsIntersection     bool
	Traversed          bool
	InitiallyTraversed bool
	UsedCount          int
	Coords             [][2]float64 // [lon, lat]
}

type adjEdge struct {
	toNode  int64
	edgeIdx int
	reverse bool
}

type prevStep struct {
	fromNode int64
	edgeIdx  int
	reverse  bool
}

type Graph struct {
	NodeCoords  map[int64][2]float64 // nodeID -> [lon, lat]
	Edges       []GraphEdge
	Adj         map[int64][]adjEdge
	InDegree    map[int64]int
	spatialGrid map[int64][]int64
	nodeEdges   map[int64][]int // edges starting or ending at a node, regardless of direction
	turns       map[turnFrom]turnLimits
}
