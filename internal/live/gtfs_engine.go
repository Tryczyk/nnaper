package live

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	gtfsZipTTL            = 24 * time.Hour
	maxGTFSZipBytes       = 140 << 20 // 140 MiB (Warsaw is ~107 MiB)
	maxResidentUrbanFeeds = 6
)

type gtfsFeedSpec struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	City    string `json:"city"`
	Kind    string `json:"kind"` // "rail" or "urban"
	URL     string `json:"url"`
	HasGPS  bool   `json:"has_gps"`
	BBox    BBox   `json:"-"`
	MinLon  float64 `json:"min_lon"`
	MinLat  float64 `json:"min_lat"`
	MaxLon  float64 `json:"max_lon"`
	MaxLat  float64 `json:"max_lat"`
}

func defaultPolishGTFSFeeds() []gtfsFeedSpec {
	raw := []gtfsFeedSpec{
		{
			ID: "polish_trains", Name: "PKP Intercity / Polregio / Koleje Regionalne", City: "Cała Polska (Kolej)",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/polish_trains.zip",
			BBox: BBox{14.0, 48.9, 24.3, 55.0},
		},
		{
			ID: "wkd", Name: "Warszawska Kolej Dojazdowa (WKD)", City: "Warszawa / Mazowsze",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/wkd.zip",
			BBox: BBox{20.5, 52.0, 21.1, 52.3},
		},
		{
			ID: "koleje_slaskie", Name: "Koleje Śląskie", City: "Śląsk",
			Kind: "rail", URL: "https://koleje-ks.pl/gtfs/2025-2026.zip",
			BBox: BBox{18.1, 49.4, 20.0, 51.0},
		},
		{
			ID: "gdansk", Name: "ZTM Gdańsk", City: "Gdańsk / Trójmiasto",
			Kind: "urban", URL: "https://ckan.multimediagdansk.pl/dataset/c24aa637-3619-4dc2-a171-a23eec8f2172/resource/30e783e4-2bec-4a7d-bb22-ee3e3b26ca96/download/gtfsgoogle.zip",
			HasGPS: true, BBox: BBox{18.30, 54.22, 19.00, 54.52},
		},
		{
			ID: "wejherowo", Name: "MZK Wejherowo / Małe Trójmiasto", City: "Wejherowo / Reda / Rumia",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/wejherowo.zip",
			BBox: BBox{18.10, 54.52, 18.52, 54.68},
		},
		{
			ID: "warsaw", Name: "WTP / ZTM Warszawa", City: "Warszawa",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/warsaw.zip",
			BBox: BBox{20.65, 52.00, 21.40, 52.45},
		},
		{
			ID: "krakow_t", Name: "ZTP Kraków (Tramwaje)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_T.zip",
			HasGPS: true, BBox: BBox{19.75, 49.95, 20.22, 50.15},
		},
		{
			ID: "krakow_a", Name: "ZTP Kraków (Autobusy MPK)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_A.zip",
			HasGPS: true, BBox: BBox{19.65, 49.85, 20.30, 50.25},
		},
		{
			ID: "poznan", Name: "ZTM Poznań", City: "Poznań",
			Kind: "urban", URL: "https://www.ztm.poznan.pl/pl/dla-deweloperow/getGTFSFile",
			HasGPS: true, BBox: BBox{16.55, 52.20, 17.25, 52.60},
		},
		{
			ID: "gzm", Name: "ZTM Metropolia GZM (Śląsk)", City: "Katowice / GZM",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gzm.zip",
			BBox: BBox{18.45, 50.00, 19.55, 50.55},
		},
		{
			ID: "bydgoszcz", Name: "ZDMiKP Bydgoszcz", City: "Bydgoszcz",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/bydgoszcz.zip",
			BBox: BBox{17.85, 53.02, 18.25, 53.22},
		},
		{
			ID: "torun", Name: "MZK Toruń", City: "Toruń",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/torun.zip",
			BBox: BBox{18.48, 52.95, 18.78, 53.10},
		},
		{
			ID: "lublin", Name: "ZTM Lublin", City: "Lublin",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/lublin.zip",
			BBox: BBox{22.40, 51.15, 22.75, 51.35},
		},
		{
			ID: "rzeszow", Name: "ZTM Rzeszów", City: "Rzeszów",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/rzeszow.zip",
			BBox: BBox{21.85, 49.95, 22.15, 50.12},
		},
		{
			ID: "kielce", Name: "ZTM Kielce", City: "Kielce",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/kielce.zip",
			BBox: BBox{20.48, 50.78, 20.80, 50.98},
		},
		{
			ID: "radom", Name: "MZDiK Radom", City: "Radom",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/radom.zip",
			BBox: BBox{21.02, 51.32, 21.30, 51.48},
		},
		{
			ID: "elblag", Name: "ZKM Elbląg", City: "Elbląg",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/elblag.zip",
			BBox: BBox{19.30, 54.10, 19.52, 54.24},
		},
		{
			ID: "gorzow", Name: "MZK Gorzów Wlkp.", City: "Gorzów Wielkopolski",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gorzow_wlkp.zip",
			BBox: BBox{15.10, 52.68, 15.38, 52.80},
		},
		{
			ID: "bialystok", Name: "BKM Białystok", City: "Białystok",
			Kind: "urban", URL: "http://komunikacja.bialystok.pl/cms/File/download/gtfs/google_transit.zip",
			BBox: BBox{23.02, 53.06, 23.30, 53.22},
		},
	}
	for i := range raw {
		raw[i].MinLon = raw[i].BBox.MinLon
		raw[i].MinLat = raw[i].BBox.MinLat
		raw[i].MaxLon = raw[i].BBox.MaxLon
		raw[i].MaxLat = raw[i].BBox.MaxLat
	}
	return raw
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

type gtfsTrip struct {
	ID       string
	RouteIdx int32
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
		loadSem:  make(chan struct{}, 2),
	}
}

func warsawNow() time.Time {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.Now().UTC().Add(time.Hour)
	}
	return time.Now().In(loc)
}

func gtfsVehicleKind(routeType int, feedKind string) string {
	switch routeType {
	case 0, 900, 901, 902, 903, 904, 905, 906:
		return "Tramwaj"
	case 1, 400, 401, 402:
		return "Metro"
	case 2, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109:
		return "Pociąg"
	case 4, 1000:
		return "Prom"
	case 11, 800:
		return "Trolejbus"
	case 3, 700, 701, 702, 704:
		return "Autobus"
	default:
		if feedKind == "rail" {
			return "Pociąg"
		}
		return "Autobus"
	}
}

func parseGTFSSeconds(raw string) (int32, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	sec := 0
	if len(parts) >= 3 {
		sec, _ = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || h < 0 || m < 0 || m > 59 || sec < 0 || sec > 59 {
		return 0, false
	}
	return int32(h*3600 + m*60 + sec), true
}

func formatGTFSClock(sec int32) string {
	s := int(sec) % 86400
	if s < 0 {
		s += 86400
	}
	return fmt.Sprintf("%02d:%02d", s/3600, (s%3600)/60)
}

func bearingDeg(lon1, lat1, lon2, lat2 float64) float64 {
	phi1 := lat1 * math.Pi / 180
	phi2 := lat2 * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dLon) * math.Cos(phi2)
	x := math.Cos(phi1)*math.Sin(phi2) - math.Sin(phi1)*math.Cos(phi2)*math.Cos(dLon)
	b := math.Atan2(y, x) * 180 / math.Pi
	return math.Mod(b+360, 360)
}

func openZipFile(zr *zip.Reader, name string) (io.ReadCloser, bool) {
	for _, f := range zr.File {
		base := filepath.Base(f.Name)
		if strings.EqualFold(base, name) {
			rc, err := f.Open()
			if err != nil {
				return nil, false
			}
			return rc, true
		}
	}
	return nil, false
}

func readCSVHeaderIndex(cr *csv.Reader) (map[string]int, error) {
	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	return idx, nil
}

func csvCol(row []string, idx map[string]int, col string) string {
	i, ok := idx[col]
	if !ok || i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func parseGTFSZip(zipData []byte, spec gtfsFeedSpec, now time.Time) (*gtfsLoadedFeed, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("gtfs zip open: %w", err)
	}

	todayStr := now.Format("20060102")
	weekdayCol := strings.ToLower(now.Weekday().String())

	// 1. Determine today's active service_ids from calendar.txt + calendar_dates.txt
	activeServices := make(map[string]bool)
	hasCalendarFiles := false

	if rc, ok := openZipFile(zr, "calendar.txt"); ok {
		hasCalendarFiles = true
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				sid := csvCol(row, idx, "service_id")
				start := csvCol(row, idx, "start_date")
				end := csvCol(row, idx, "end_date")
				if sid == "" {
					continue
				}
				if csvCol(row, idx, weekdayCol) == "1" && (start == "" || todayStr >= start) && (end == "" || todayStr <= end) {
					activeServices[sid] = true
				}
			}
		}
		rc.Close()
	}

	if rc, ok := openZipFile(zr, "calendar_dates.txt"); ok {
		hasCalendarFiles = true
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				if csvCol(row, idx, "date") != todayStr {
					continue
				}
				sid := csvCol(row, idx, "service_id")
				exType := csvCol(row, idx, "exception_type")
				if exType == "1" {
					activeServices[sid] = true
				} else if exType == "2" {
					delete(activeServices, sid)
				}
			}
		}
		rc.Close()
	}

	// Fallback if feed has outdated calendar dates (e.g., year-rollover test/archive): accept all services
	acceptAllServices := !hasCalendarFiles || len(activeServices) == 0

	// 2. Agencies
	agencyNames := make(map[string]string)
	if rc, ok := openZipFile(zr, "agency.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				aid := csvCol(row, idx, "agency_id")
				aname := csvCol(row, idx, "agency_name")
				if aname != "" {
					agencyNames[aid] = aname
				}
			}
		}
		rc.Close()
	}

	// 3. Stops
	stops := make([]gtfsStop, 0, 2048)
	stopByID := make(map[string]int32, 2048)
	if rc, ok := openZipFile(zr, "stops.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				id := csvCol(row, idx, "stop_id")
				name := csvCol(row, idx, "stop_name")
				lat, err1 := strconv.ParseFloat(csvCol(row, idx, "stop_lat"), 64)
				lon, err2 := strconv.ParseFloat(csvCol(row, idx, "stop_lon"), 64)
				if id == "" || name == "" || err1 != nil || err2 != nil || !validLonLat(lon, lat) {
					continue
				}
				stopByID[id] = int32(len(stops))
				stops = append(stops, gtfsStop{
					ID:            id,
					Code:          csvCol(row, idx, "stop_code"),
					Name:          name,
					ParentStation: csvCol(row, idx, "parent_station"),
					PlatformCode:  csvCol(row, idx, "platform_code"),
					Lat:           lat,
					Lon:           lon,
					IsRail:        spec.Kind == "rail",
				})
			}
		}
		rc.Close()
	}

	// 4. Routes
	routes := make([]gtfsRoute, 0, 256)
	routeByID := make(map[string]int32, 256)
	if rc, ok := openZipFile(zr, "routes.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				id := csvCol(row, idx, "route_id")
				if id == "" {
					continue
				}
				rt, _ := strconv.Atoi(csvCol(row, idx, "route_type"))
				shortName := csvCol(row, idx, "route_short_name")
				longName := csvCol(row, idx, "route_long_name")
				if shortName == "" {
					shortName = longName
				}
				aid := csvCol(row, idx, "agency_id")
				aname := agencyNames[aid]
				if aname == "" {
					aname = spec.Name
				}
				routeByID[id] = int32(len(routes))
				routes = append(routes, gtfsRoute{
					ID:         id,
					ShortName:  shortName,
					LongName:   longName,
					RouteType:  rt,
					AgencyName: aname,
				})
			}
		}
		rc.Close()
	}

	// 5. Today's active trips
	trips := make([]gtfsTrip, 0, 4096)
	tripByID := make(map[string]int32, 4096)
	if rc, ok := openZipFile(zr, "trips.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				sid := csvCol(row, idx, "service_id")
				if !acceptAllServices && !activeServices[sid] {
					continue
				}
				tid := csvCol(row, idx, "trip_id")
				rid := csvCol(row, idx, "route_id")
				rIdx, okR := routeByID[rid]
				if tid == "" || !okR {
					continue
				}
				headsign := csvCol(row, idx, "trip_headsign")
				if headsign == "" {
					headsign = routes[rIdx].LongName
				}
				tripByID[tid] = int32(len(trips))
				trips = append(trips, gtfsTrip{
					ID:       tid,
					RouteIdx: rIdx,
					Headsign: headsign,
				})
			}
		}
		rc.Close()
	}

	// 6. Stop times (filtered strictly to today's active trips)
	if rc, ok := openZipFile(zr, "stop_times.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		cr.ReuseRecord = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			tripCol := idx["trip_id"]
			stopCol := idx["stop_id"]
			arrCol := idx["arrival_time"]
			depCol := idx["departure_time"]
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				if tripCol >= len(row) || stopCol >= len(row) {
					continue
				}
				tIdx, okT := tripByID[strings.TrimSpace(row[tripCol])]
				if !okT {
					continue
				}
				sIdx, okS := stopByID[strings.TrimSpace(row[stopCol])]
				if !okS {
					continue
				}
				var arrSec, depSec int32
				var okArr, okDep bool
				if arrCol >= 0 && arrCol < len(row) {
					arrSec, okArr = parseGTFSSeconds(row[arrCol])
				}
				if depCol >= 0 && depCol < len(row) {
					depSec, okDep = parseGTFSSeconds(row[depCol])
				}
				if !okArr && !okDep {
					continue
				}
				if !okArr {
					arrSec = depSec
				}
				if !okDep {
					depSec = arrSec
				}
				trips[tIdx].Stops = append(trips[tIdx].Stops, gtfsStopTime{
					StopIdx: sIdx,
					ArrSec:  arrSec,
					DepSec:  depSec,
				})
			}
		}
		rc.Close()
	}

	// Finalize trips (sort stop times by arrival/departure if needed) & build per-stop departure index
	stopDeps := make(map[int32][]gtfsDepRef, len(stops))
	for tIdx := range trips {
		st := trips[tIdx].Stops
		if len(st) < 2 {
			trips[tIdx].Stops = nil
			continue
		}
		// Ensure chronological order
		sorted := true
		for i := 1; i < len(st); i++ {
			if st[i].ArrSec < st[i-1].ArrSec {
				sorted = false
				break
			}
		}
		if !sorted {
			sort.Slice(st, func(i, j int) bool {
				return st[i].ArrSec < st[j].ArrSec
			})
		}
		trips[tIdx].FirstSec = st[0].DepSec
		trips[tIdx].LastSec = st[len(st)-1].ArrSec
		if trips[tIdx].Headsign == "" {
			trips[tIdx].Headsign = stops[st[len(st)-1].StopIdx].Name
		}
		// Mark rail stops & index departures (skip final terminus stop)
		rType := routes[trips[tIdx].RouteIdx].RouteType
		isRailRoute := spec.Kind == "rail" || rType == 2 || (rType >= 100 && rType <= 109)
		for i := 0; i < len(st)-1; i++ {
			sIdx := st[i].StopIdx
			if isRailRoute {
				stops[sIdx].IsRail = true
			}
			dep := gtfsDepRef{
				TripIdx: int32(tIdx),
				DepSec:  st[i].DepSec,
			}
			stopDeps[sIdx] = append(stopDeps[sIdx], dep)
			// Aggregate child platform departures into parent_station (critical for PKP / Polish rail GTFS!)
			if ps := stops[sIdx].ParentStation; ps != "" {
				if pIdx, okP := stopByID[ps]; okP && pIdx != sIdx {
					if isRailRoute {
						stops[pIdx].IsRail = true
					}
					stopDeps[pIdx] = append(stopDeps[pIdx], dep)
				}
			}
		}
		lastSIdx := st[len(st)-1].StopIdx
		if isRailRoute {
			stops[lastSIdx].IsRail = true
			if ps := stops[lastSIdx].ParentStation; ps != "" {
				if pIdx, okP := stopByID[ps]; okP {
					stops[pIdx].IsRail = true
				}
			}
		}
	}

	for sIdx, list := range stopDeps {
		sort.Slice(list, func(i, j int) bool {
			return list[i].DepSec < list[j].DepSec
		})
		stopDeps[sIdx] = list
	}

	return &gtfsLoadedFeed{
		Spec:           spec,
		DateKey:        todayStr,
		LoadedAt:       time.Now(),
		LastUsed:       time.Now(),
		Stops:          stops,
		StopByID:       stopByID,
		Routes:         routes,
		RouteByID:      routeByID,
		Trips:          trips,
		TripByID:       tripByID,
		StopDepartures: stopDeps,
	}, nil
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
func (e *gtfsEngine) matchingFeedIDs(bbox BBox, kindFilter, operatorFilter string) []string {
	var ids []string
	span := math.Max(bbox.MaxLon-bbox.MinLon, bbox.MaxLat-bbox.MinLat)
	for _, sp := range e.specs {
		if operatorFilter != "" && operatorFilter != "all" {
			if sp.ID != operatorFilter && !strings.HasPrefix(sp.ID, operatorFilter) {
				continue
			}
		}
		if kindFilter == "rail" && sp.Kind != "rail" {
			continue
		}
		if kindFilter == "urban" && sp.Kind != "urban" {
			continue
		}
		if !bboxIntersects(bbox, sp.BBox) {
			continue
		}
		// Don't trigger downloading 15 urban GTFS feeds simultaneously when zoomed out over all of Poland;
		// only auto-load urban feeds when zoomed into a regional/city viewport (span <= 2.5 deg),
		// unless the user explicitly picked a specific city operator.
		if sp.Kind == "urban" && span > 2.5 && (operatorFilter == "" || operatorFilter == "all") {
			continue
		}
		ids = append(ids, sp.ID)
	}
	return ids
}

func interpolateTripAt(feed *gtfsLoadedFeed, tripIdx int32, nowSec int32, delaySec int32) (GeoJSONFeature, bool) {
	tr := feed.Trips[tripIdx]
	if len(tr.Stops) < 2 {
		return GeoJSONFeature{}, false
	}
	effSec := nowSec - delaySec
	if effSec < tr.FirstSec || effSec > tr.LastSec {
		return GeoJSONFeature{}, false
	}

	// Binary search last stop with ArrSec <= effSec
	n := len(tr.Stops)
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if tr.Stops[mid].ArrSec <= effSec {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	prevIdx := lo
	nextIdx := prevIdx + 1
	if nextIdx >= n {
		nextIdx = n - 1
		prevIdx = n - 2
	}

	stA := tr.Stops[prevIdx]
	stB := tr.Stops[nextIdx]
	stopA := feed.Stops[stA.StopIdx]
	stopB := feed.Stops[stB.StopIdx]

	var frac float64
	if effSec <= stA.DepSec {
		frac = 0
	} else if stB.ArrSec > stA.DepSec {
		frac = float64(effSec-stA.DepSec) / float64(stB.ArrSec-stA.DepSec)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
	} else {
		frac = 0.5
	}

	lon := stopA.Lon + (stopB.Lon-stopA.Lon)*frac
	lat := stopA.Lat + (stopB.Lat-stopA.Lat)*frac
	hdg := bearingDeg(stopA.Lon, stopA.Lat, stopB.Lon, stopB.Lat)

	var speedKmh float64
	segSec := float64(stB.ArrSec - stA.DepSec)
	if segSec > 10 && frac > 0 && frac < 1 {
		distKm := haversineKmGo(stopA.Lat, stopA.Lon, stopB.Lat, stopB.Lon)
		speedKmh = math.Round((distKm/(segSec/3600.0))*10) / 10
		if speedKmh > 220 {
			speedKmh = 160
		}
	}

	rt := feed.Routes[tr.RouteIdx]
	vKind := gtfsVehicleKind(rt.RouteType, feed.Spec.Kind)
	delayLabel := "Wg rozkładu"
	if delaySec >= 60 {
		delayLabel = fmt.Sprintf("+%d min opóźnienia", delaySec/60)
	} else if delaySec <= -60 {
		delayLabel = fmt.Sprintf("%d min przed czasem", delaySec/60)
	}

	return GeoJSONFeature{
		Type: "Feature",
		ID:   fmt.Sprintf("gtfs:%s:%s", feed.Spec.ID, tr.ID),
		Geometry: GeoJSONGeometry{
			Type:        "Point",
			Coordinates: []float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5},
		},
		Properties: map[string]any{
			"feed_id":           feed.Spec.ID,
			"trip_id":           tr.ID,
			"operator":          rt.AgencyName,
			"city":              feed.Spec.City,
			"route":             rt.ShortName,
			"route_name":        rt.LongName,
			"headsign":          tr.Headsign,
			"vehicle_kind":      vKind,
			"speed_kmh":         speedKmh,
			"heading":           math.Round(hdg),
			"delay_sec":         delaySec,
			"delay_label":       delayLabel,
			"prev_stop":         stopA.Name,
			"next_stop":         stopB.Name,
			"next_arrival":      formatGTFSClock(stB.ArrSec + delaySec),
			"data_source":       "schedule",
			"data_source_label": "Wg rozkładu GTFS",
			"source":            fmt.Sprintf("%s (GTFS)", rt.AgencyName),
		},
	}, true
}

func haversineKmGo(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(math.Min(1, a)))
}
