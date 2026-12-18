package live

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	gtfsZipTTL            = 24 * time.Hour
	maxGTFSZipBytes       = 140 << 20 // 140 MiB (Warsaw is ~107 MiB)
	maxResidentUrbanFeeds = 14
)

type gtfsFeedSpec struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	City       string  `json:"city"`
	Kind       string  `json:"kind"` // "rail", "coach", or "urban"
	URL        string  `json:"url"`
	HasGPS     bool    `json:"has_gps"`
	ClipToBBox bool    `json:"-"` // For EU-wide feeds (e.g. FlixBus): retain only stops inside BBox
	BBox       BBox    `json:"-"`
	MinLon     float64 `json:"min_lon"`
	MinLat     float64 `json:"min_lat"`
	MaxLon     float64 `json:"max_lon"`
	MaxLat     float64 `json:"max_lat"`
}

func bboxIntersects(a, b BBox) bool {
	return a.MinLon <= b.MaxLon && a.MaxLon >= b.MinLon && a.MinLat <= b.MaxLat && a.MaxLat >= b.MinLat
}

type gtfsStop struct {
	ID            string
	Code          string
	Name          string
	ParentStation string
	PlatformCode  string
	Lat           float64
	Lon           float64
	IsRail        bool
}

type gtfsRoute struct {
	ID         string
	ShortName  string
	LongName   string
	RouteType  int
	AgencyName string
}

type gtfsStopTime struct {
	StopIdx int32
	ArrSec  int32
	DepSec  int32
}

type gtfsShapePt struct {
	Lon float32
	Lat float32
}

type gtfsTrip struct {
	ID       string
	RouteIdx int32
	ShapeIdx int32
	Headsign string
	FirstSec int32
	LastSec  int32
	Stops    []gtfsStopTime
}

type gtfsDepRef struct {
	TripIdx int32
	DepSec  int32
}

type gtfsLoadedFeed struct {
	Spec           gtfsFeedSpec
	DateKey        string
	LoadedAt       time.Time
	LastUsed       time.Time
	Stops          []gtfsStop
	StopByID       map[string]int32
	Routes         []gtfsRoute
	RouteByID      map[string]int32
	Trips          []gtfsTrip
	TripByID       map[string]int32
	Shapes         [][]gtfsShapePt
	StopDepartures map[int32][]gtfsDepRef
}

type gtfsEngine struct {
	cacheDir string
	specs    []gtfsFeedSpec
	specByID map[string]gtfsFeedSpec

	mu      sync.RWMutex
	feeds   map[string]*gtfsLoadedFeed
	loading map[string]bool
	failed  map[string]time.Time
	loadSem chan struct{}
}

func newGTFSEngine(cacheDir string, specs []gtfsFeedSpec) *gtfsEngine {
	if len(specs) == 0 {
		specs = defaultPolishGTFSFeeds()
	}
	byID := make(map[string]gtfsFeedSpec, len(specs))
	for _, sp := range specs {
		byID[sp.ID] = sp
	}
	return &gtfsEngine{
		cacheDir: filepath.Join(cacheDir, "gtfs"),
		specs:    specs,
		specByID: byID,
		feeds:    make(map[string]*gtfsLoadedFeed),
		loading:  make(map[string]bool),
		failed:   make(map[string]time.Time),
		loadSem:  make(chan struct{}, 4),
	}
}

var warsawNow = func() time.Time {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.Now().UTC().Add(time.Hour)
	}
	return time.Now().In(loc)
}

func (e *gtfsEngine) downloadZip(ctx context.Context, spec gtfsFeedSpec) ([]byte, error) {
	path := filepath.Join(e.cacheDir, spec.ID+".zip")
	if st, err := os.Stat(path); err == nil && st.Size() > 0 && time.Since(st.ModTime()) < gtfsZipTTL {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return data, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if data, rerr := os.ReadFile(path); rerr == nil && len(data) > 0 {
			return data, nil
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if data, rerr := os.ReadFile(path); rerr == nil && len(data) > 0 {
			return data, nil
		}
		return nil, fmt.Errorf("GTFS %s HTTP %d", spec.ID, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGTFSZipBytes))
	if err != nil {
		return nil, err
	}

	if len(data) > 0 {
		_ = os.MkdirAll(e.cacheDir, 0o755)
		tmp := path + ".tmp"
		if werr := os.WriteFile(tmp, data, 0o644); werr == nil {
			_ = os.Rename(tmp, path)
		}
	}
	return data, nil
}

func (e *gtfsEngine) triggerLoadAsync(feedID string) {
	spec, ok := e.specByID[feedID]
	if !ok {
		return
	}
	today := warsawNow().Format("20060102")

	e.mu.Lock()
	if loaded, exists := e.feeds[feedID]; exists && loaded.DateKey == today {
		loaded.LastUsed = time.Now()
		e.mu.Unlock()
		return
	}
	if e.loading[feedID] {
		e.mu.Unlock()
		return
	}
	if failedAt, hasFail := e.failed[feedID]; hasFail && time.Since(failedAt) < 10*time.Minute {
		e.mu.Unlock()
		return
	}
	e.loading[feedID] = true
	e.mu.Unlock()

	go func() {
		e.loadSem <- struct{}{}
		defer func() {
			<-e.loadSem
			e.mu.Lock()
			delete(e.loading, feedID)
			e.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()

		zipData, err := e.downloadZip(ctx, spec)
		if err != nil {
			log.Printf("[GTFS] Błąd pobierania %s: %v", feedID, err)
			e.mu.Lock()
			e.failed[feedID] = time.Now()
			e.mu.Unlock()
			return
		}
		loaded, err := parseGTFSZip(zipData, spec, warsawNow())
		if err != nil {
			log.Printf("[GTFS] Błąd parsowania %s: %v", feedID, err)
			e.mu.Lock()
			e.failed[feedID] = time.Now()
			e.mu.Unlock()
			return
		}

		e.mu.Lock()
		e.feeds[feedID] = loaded
		delete(e.failed, feedID)
		e.evictOldUrbanLocked()
		e.mu.Unlock()

		log.Printf("[GTFS] Załadowano %s (%s): %d przystanków, %d linii, %d dzisiejszych kursów",
			spec.ID, spec.City, len(loaded.Stops), len(loaded.Routes), len(loaded.Trips))
	}()
}

func (e *gtfsEngine) ensureLoadedSync(ctx context.Context, feedID string) (*gtfsLoadedFeed, error) {
	today := warsawNow().Format("20060102")
	e.mu.RLock()
	if loaded, ok := e.feeds[feedID]; ok && loaded.DateKey == today {
		e.mu.RUnlock()
		return loaded, nil
	}
	e.mu.RUnlock()

	spec, ok := e.specByID[feedID]
	if !ok {
		return nil, fmt.Errorf("nieznany feed GTFS: %s", feedID)
	}
	zipData, err := e.downloadZip(ctx, spec)
	if err != nil {
		return nil, err
	}
	loaded, err := parseGTFSZip(zipData, spec, warsawNow())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.feeds[feedID] = loaded
	e.evictOldUrbanLocked()
	e.mu.Unlock()
	return loaded, nil
}

func (e *gtfsEngine) evictOldUrbanLocked() {
	var urbans []*gtfsLoadedFeed
	for _, f := range e.feeds {
		if f.Spec.Kind == "urban" {
			urbans = append(urbans, f)
		}
	}
	if len(urbans) <= maxResidentUrbanFeeds {
		return
	}
	sort.Slice(urbans, func(i, j int) bool {
		return urbans[i].LastUsed.Before(urbans[j].LastUsed)
	})
	for i := 0; i < len(urbans)-maxResidentUrbanFeeds; i++ {
		delete(e.feeds, urbans[i].Spec.ID)
	}
}

func (e *gtfsEngine) getLoaded(feedID string) *gtfsLoadedFeed {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.feeds[feedID]
}

// matchingFeedIDs returns GTFS feeds intersecting bbox and matching optional kind/operator filters.
