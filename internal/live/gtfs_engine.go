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
	maxResidentUrbanFeeds = 14
)

type gtfsFeedSpec struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	City        string  `json:"city"`
	Kind        string  `json:"kind"` // "rail", "coach", or "urban"
	URL         string  `json:"url"`
	HasGPS      bool    `json:"has_gps"`
	ClipToBBox  bool    `json:"-"` // For EU-wide feeds (e.g. FlixBus): retain only stops inside BBox
	BBox        BBox    `json:"-"`
	MinLon      float64 `json:"min_lon"`
	MinLat      float64 `json:"min_lat"`
	MaxLon      float64 `json:"max_lon"`
	MaxLat      float64 `json:"max_lat"`
}

func defaultPolishGTFSFeeds() []gtfsFeedSpec {
	raw := []gtfsFeedSpec{
		// ---- KOLEJ (CAŁA POLSKA) ----
		{
			ID: "polish_trains", Name: "PKP Intercity / Polregio / Koleje Regionalne", City: "Cała Polska (Kolej)",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/polish_trains.zip",
			BBox: BBox{14.0, 48.9, 24.3, 55.0},
		},
		{
			ID: "skm_trojmiasto", Name: "PKP SKM w Trójmieście", City: "Trójmiasto (SKM)",
			Kind: "rail", URL: "https://www.skm.pkp.pl/gtfs-mi-kpd.zip",
			BBox: BBox{17.70, 54.10, 18.75, 54.65},
		},
		{
			ID: "wkd", Name: "Warszawska Kolej Dojazdowa (WKD)", City: "Warszawa / Mazowsze",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/wkd.zip",
			BBox: BBox{20.5, 52.0, 21.1, 52.3},
		},
		{
			ID: "koleje_slaskie", Name: "Koleje Śląskie", City: "Śląsk",
			Kind: "rail", URL: "https://github.com/gtfs-proxies/24-Koleje-Slaskie/releases/latest/download/24-Koleje-Slaskie.zip",
			BBox: BBox{18.1, 49.3, 20.1, 51.3},
		},
		{
			ID: "koleje_dolnoslaskie", Name: "Koleje Dolnośląskie", City: "Dolny Śląsk",
			Kind: "rail", URL: "https://github.com/gtfs-proxies/02-Koleje-Dolnoslaskie/releases/latest/download/02-Koleje-Dolnoslaskie.zip",
			BBox: BBox{14.8, 50.1, 18.2, 51.9},
		},
		{
			ID: "koleje_malopolskie", Name: "Koleje Małopolskie (Kolej + Autobusy ALD)", City: "Małopolska",
			Kind: "rail", URL: "http://kolejemalopolskie.com.pl/rozklady_jazdy/kml-ska-gtfs.zip",
			BBox: BBox{19.0, 49.1, 21.5, 50.6},
		},

		// ---- DALEKOBIEŻNE AUTOKARY & PKS / REGIONALNE ----
		{
			ID: "flixbus_pl", Name: "FlixBus / Autokary Dalekobieżne (Polska)", City: "Cała Polska (Autokary)",
			Kind: "coach", URL: "https://gtfs.gis.flix.tech/gtfs_generic_eu.zip",
			ClipToBBox: true, BBox: BBox{13.0, 48.5, 24.8, 55.2},
		},
		{
			ID: "pks_rzeszow", Name: "PKS w Rzeszowie S.A.", City: "Podkarpacie (PKS Rzeszów)",
			Kind: "coach", URL: "https://www.mpkrzeszow.pl/gtfs-pks/latest.zip",
			BBox: BBox{21.2, 49.5, 23.0, 50.6},
		},
		{
			ID: "pks_kalisz", Name: "PKS Kalisz", City: "Wielkopolska (PKS Kalisz)",
			Kind: "coach", URL: "https://pks.kalisz.pl/wp-content/uploads/2024/10/PKS_20240927.zip",
			BBox: BBox{17.5, 51.4, 18.8, 52.1},
		},
		{
			ID: "lodz_suburban", Name: "Autobusy Podmiejskie i Regionalne (Łódzkie)", City: "Woj. Łódzkie (Regionalne)",
			Kind: "coach", URL: "https://raw.githubusercontent.com/qbx-tt/gtfs-lodz-suburban/main/gtfs-lodz-suburban.zip",
			BBox: BBox{18.7, 51.2, 20.4, 52.3},
		},
		{
			ID: "zyrardow", Name: "Żyrardowskie Przewozy Autobusowe", City: "Żyrardów / Mazowsze",
			Kind: "coach", URL: "https://github.com/minkowskimaciej/zyrardow/raw/main/zyrardow.zip",
			BBox: BBox{20.1, 51.8, 20.8, 52.3},
		},

		// ---- POMORZE & TRÓJMIASTO ----
		{
			ID: "gdansk", Name: "ZTM Gdańsk", City: "Gdańsk",
			Kind: "urban", URL: "https://ckan.multimediagdansk.pl/dataset/c24aa637-3619-4dc2-a171-a23eec8f2172/resource/30e783e4-2bec-4a7d-bb22-ee3e3b26ca96/download/gtfsgoogle.zip",
			HasGPS: true, BBox: BBox{18.30, 54.20, 19.00, 54.52},
		},
		{
			ID: "gdynia", Name: "ZKM Gdynia (Gdynia, Sopot, Rumia, Reda, Żukowo)", City: "Gdynia / Sopot / Okolice",
			Kind: "urban", URL: "https://api.zdiz.gdynia.pl/pt/gdynia-gtfs.zip",
			HasGPS: true, BBox: BBox{18.18, 54.32, 18.62, 54.65},
		},
		{
			ID: "wejherowo", Name: "MZK Wejherowo / Małe Trójmiasto", City: "Wejherowo / Reda / Rumia",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/wejherowo.zip",
			BBox: BBox{18.08, 54.52, 18.52, 54.68},
		},
		{
			ID: "tczew", Name: "MZK Tczew", City: "Tczew",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/tczew/gtfs/default",
			BBox: BBox{18.68, 54.02, 18.88, 54.15},
		},
		{
			ID: "slupsk", Name: "MZK Słupsk", City: "Słupsk",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/slupsk/gtfs/default",
			BBox: BBox{16.80, 54.38, 17.20, 54.62},
		},
		{
			ID: "elblag", Name: "ZKM Elbląg", City: "Elbląg",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/elblag.zip",
			BBox: BBox{19.25, 54.08, 19.58, 54.26},
		},

		// ---- DUŻE METROPOLIE POLSKI ----
		{
			ID: "warsaw", Name: "WTP / ZTM Warszawa", City: "Warszawa",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/warsaw.zip",
			BBox: BBox{20.45, 51.90, 21.48, 52.50},
		},
		{
			ID: "krakow_t", Name: "ZTP Kraków (Tramwaje)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_T.zip",
			HasGPS: true, BBox: BBox{19.75, 49.95, 20.22, 50.15},
		},
		{
			ID: "krakow_a", Name: "ZTP Kraków (Autobusy MPK)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_A.zip",
			HasGPS: true, BBox: BBox{19.55, 49.85, 20.38, 50.25},
		},
		{
			ID: "krakow_m", Name: "ZTP Kraków (Mobilis)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_M.zip",
			HasGPS: true, BBox: BBox{19.55, 49.85, 20.38, 50.25},
		},
		{
			ID: "poznan", Name: "ZTM Poznań", City: "Poznań",
			Kind: "urban", URL: "https://www.ztm.poznan.pl/pl/dla-deweloperow/getGTFSFile",
			HasGPS: true, BBox: BBox{16.45, 52.14, 17.30, 52.60},
		},
		{
			ID: "wroclaw", Name: "MPK Wrocław", City: "Wrocław",
			Kind: "urban", URL: "https://github.com/gtfs-proxies/02-MPK-Wroclaw/releases/latest/download/02-MPK-Wroclaw.zip",
			BBox: BBox{16.68, 50.96, 17.30, 51.28},
		},
		{
			ID: "lodz", Name: "MPK Łódź", City: "Łódź",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/lodz/gtfs/default",
			BBox: BBox{19.22, 51.62, 19.72, 51.92},
		},
		{
			ID: "gzm", Name: "ZTM Metropolia GZM (Śląsk i Zagłębie)", City: "Katowice / GZM",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gzm.zip",
			BBox: BBox{18.45, 50.00, 19.55, 50.55},
		},
		{
			ID: "szczecin", Name: "ZDiTM Szczecin", City: "Szczecin",
			Kind: "urban", URL: "https://www.zditm.szczecin.pl/storage/gtfs/gtfs.zip",
			HasGPS: true, BBox: BBox{14.30, 53.28, 14.85, 53.60},
		},

		// ---- MIASTA WOJEWÓDZKIE I REGIONALNE W CAŁEJ POLSCE ----
		{
			ID: "bydgoszcz", Name: "ZDMiKP Bydgoszcz", City: "Bydgoszcz",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/bydgoszcz.zip",
			BBox: BBox{17.78, 52.96, 18.28, 53.26},
		},
		{
			ID: "torun", Name: "MZK Toruń", City: "Toruń",
			Kind: "urban", URL: "https://gtfs.um.torun.pl/gtfs/schedule.zip",
			HasGPS: true, BBox: BBox{18.46, 52.92, 18.92, 53.14},
		},
		{
			ID: "lublin", Name: "ZTM Lublin", City: "Lublin",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/lublin.zip",
			BBox: BBox{22.35, 51.09, 22.80, 51.40},
		},
		{
			ID: "rzeszow", Name: "ZTM Rzeszów", City: "Rzeszów",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/rzeszow.zip",
			BBox: BBox{21.82, 49.94, 22.18, 50.14},
		},
		{
			ID: "bialystok", Name: "BKM Białystok", City: "Białystok",
			Kind: "urban", URL: "http://komunikacja.bialystok.pl/cms/File/download/gtfs/google_transit.zip",
			BBox: BBox{22.95, 52.92, 23.35, 53.25},
		},
		{
			ID: "olsztyn", Name: "ZDZiT Olsztyn", City: "Olsztyn",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/olsztyn/gtfs/default",
			BBox: BBox{20.30, 53.68, 20.66, 53.88},
		},
		{
			ID: "opole", Name: "MZK Opole", City: "Opole",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/opole/gtfs/default",
			BBox: BBox{17.75, 50.56, 18.12, 50.78},
		},
		{
			ID: "kielce", Name: "ZTM Kielce", City: "Kielce",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/kielce.zip",
			BBox: BBox{20.42, 50.74, 20.84, 51.00},
		},
		{
			ID: "radom", Name: "MZDiK Radom", City: "Radom",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/radom.zip",
			BBox: BBox{21.00, 51.30, 21.34, 51.48},
		},
		{
			ID: "gorzow", Name: "MZK Gorzów Wlkp.", City: "Gorzów Wielkopolski",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gorzow_wlkp.zip",
			BBox: BBox{15.05, 52.65, 15.42, 52.82},
		},
		{
			ID: "koszalin", Name: "MZK Koszalin", City: "Koszalin",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/koszalin/gtfs/default",
			BBox: BBox{16.00, 54.10, 16.36, 54.30},
		},
		{
			ID: "czestochowa", Name: "MPK Częstochowa", City: "Częstochowa",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/czestochowa/gtfs/default",
			BBox: BBox{18.95, 50.70, 19.32, 50.92},
		},
		{
			ID: "rybnik", Name: "KM Rybnik", City: "Rybnik",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/rybnik/gtfs/default",
			BBox: BBox{18.28, 50.00, 18.72, 50.22},
		},
		{
			ID: "plock", Name: "KM Płock", City: "Płock",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/plock/gtfs/default",
			BBox: BBox{19.54, 52.46, 19.90, 52.64},
		},
		{
			ID: "tarnow", Name: "MPK Tarnów", City: "Tarnów",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/tarnow/gtfs/default",
			BBox: BBox{20.84, 49.94, 21.14, 50.12},
		},
		{
			ID: "kalisz", Name: "KLA Kalisz", City: "Kalisz",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/kalisz/gtfs/default",
			BBox: BBox{17.92, 51.68, 18.24, 51.84},
		},
		{
			ID: "legnica", Name: "MPK Legnica", City: "Legnica",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/legnica/gtfs/default",
			HasGPS: true, BBox: BBox{16.05, 51.14, 16.30, 51.28},
		},
		{
			ID: "walbrzych", Name: "ZDKiUM Wałbrzych", City: "Wałbrzych",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/walbrzych/gtfs/default",
			BBox: BBox{16.16, 50.68, 16.44, 50.86},
		},
		{
			ID: "wloclawek", Name: "MPK Włocławek", City: "Włocławek",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/wloclawek/gtfs/default",
			BBox: BBox{18.96, 52.58, 19.22, 52.72},
		},
		{
			ID: "pila", Name: "MZK Piła", City: "Piła",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/pila/gtfs/default",
			BBox: BBox{16.64, 53.08, 16.86, 53.22},
		},
		{
			ID: "konin", Name: "MZK Konin", City: "Konin",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/konin/gtfs/default",
			BBox: BBox{18.14, 52.16, 18.40, 52.34},
		},
		{
			ID: "siedlce", Name: "MPK Siedlce", City: "Siedlce",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/siedlce/gtfs/default",
			BBox: BBox{22.18, 52.10, 22.38, 52.24},
		},
		{
			ID: "suwalki", Name: "PGK Suwałki", City: "Suwałki",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/suwalki/gtfs/default",
			BBox: BBox{22.84, 54.04, 23.04, 54.18},
		},
		{
			ID: "chelm", Name: "CLA Chełm", City: "Chełm",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/chelm/gtfs/default",
			BBox: BBox{23.38, 51.08, 23.58, 51.20},
		},
		{
			ID: "leszno", Name: "MZK Leszno", City: "Leszno",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/leszno/gtfs/default",
			BBox: BBox{16.48, 51.78, 16.68, 51.90},
		},
		{
			ID: "ostroleka", Name: "MZK Ostrołęka", City: "Ostrołęka",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/ostroleka/gtfs/default",
			BBox: BBox{21.48, 53.02, 21.68, 53.14},
		},
		{
			ID: "krosno", Name: "MKS Krosno", City: "Krosno",
			Kind: "urban", URL: "https://mks.ekrosno.pl/GTFS-ST/GTFS.zip",
			BBox: BBox{21.58, 49.60, 21.88, 49.76},
		},
		{
			ID: "przemysl", Name: "MZK Przemyśl", City: "Przemyśl",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/przemysl/gtfs/default",
			BBox: BBox{22.64, 49.70, 22.88, 49.86},
		},
		{
			ID: "kutno", Name: "MZK Kutno", City: "Kutno",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/kutno/gtfs/default",
			BBox: BBox{19.26, 52.16, 19.48, 52.30},
		},
		{
			ID: "elk", Name: "MZK Ełk", City: "Ełk",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/elk.zip",
			BBox: BBox{22.14, 53.72, 22.50, 53.95},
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
	case 200, 201, 202, 204:
		return "Autokar / PKS"
	case 3, 700, 701, 702, 703, 704, 705, 706, 707, 708, 709, 710, 711, 712, 715:
		if feedKind == "coach" {
			return "Autokar / PKS"
		}
		return "Autobus"
	default:
		if feedKind == "rail" {
			return "Pociąg"
		}
		if feedKind == "coach" {
			return "Autokar / PKS"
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
				if spec.ClipToBBox && !spec.BBox.Contains(lon, lat) {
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
	tripShapeIDs := make([]string, 0, 4096)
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
					ShapeIdx: -1,
					Headsign: headsign,
				})
				tripShapeIDs = append(tripShapeIDs, csvCol(row, idx, "shape_id"))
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
	neededShapes := make(map[string]int32, 256)
	for tIdx := range trips {
		st := trips[tIdx].Stops
		if len(st) < 2 {
			trips[tIdx].Stops = nil
			continue
		}
		if tIdx < len(tripShapeIDs) && tripShapeIDs[tIdx] != "" {
			shID := tripShapeIDs[tIdx]
			shIdx, exists := neededShapes[shID]
			if !exists {
				shIdx = int32(len(neededShapes))
				neededShapes[shID] = shIdx
			}
			trips[tIdx].ShapeIdx = shIdx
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

	// 7. Shapes (streamed only for active today's trips with >= 2 stops, spatially decimated)
	var shapes [][]gtfsShapePt
	if len(neededShapes) > 0 {
		if rc, ok := openZipFile(zr, "shapes.txt"); ok {
			type rawShapePt struct {
				seq int32
				lon float32
				lat float32
			}
			rawShapes := make([][]rawShapePt, len(neededShapes))
			cr := csv.NewReader(rc)
			cr.FieldsPerRecord = -1
			cr.LazyQuotes = true
			cr.ReuseRecord = true
			if idx, err := readCSVHeaderIndex(cr); err == nil {
				shCol, okSh := idx["shape_id"]
				latCol, okLat := idx["shape_pt_lat"]
				lonCol, okLon := idx["shape_pt_lon"]
				seqCol, okSeq := idx["shape_pt_sequence"]
				if okSh && okLat && okLon && okSeq {
					for {
						row, err := cr.Read()
						if err != nil {
							break
						}
						if shCol >= len(row) || latCol >= len(row) || lonCol >= len(row) || seqCol >= len(row) {
							continue
						}
						shIdx, okNeeded := neededShapes[strings.TrimSpace(row[shCol])]
						if !okNeeded {
							continue
						}
						lat, err1 := strconv.ParseFloat(strings.TrimSpace(row[latCol]), 64)
						lon, err2 := strconv.ParseFloat(strings.TrimSpace(row[lonCol]), 64)
						if err1 != nil || err2 != nil || !validLonLat(lon, lat) {
							continue
						}
						if spec.ClipToBBox && !spec.BBox.Contains(lon, lat) {
							continue
						}
						seq, _ := strconv.Atoi(strings.TrimSpace(row[seqCol]))
						rawShapes[shIdx] = append(rawShapes[shIdx], rawShapePt{
							seq: int32(seq),
							lon: float32(lon),
							lat: float32(lat),
						})
					}
				}
			}
			rc.Close()

			minStepDeg := float32(0.00015) // ~15m for urban streets
			bendTol := 0.000018            // ~2m perpendicular curve tolerance
			if spec.Kind == "rail" || spec.Kind == "coach" {
				minStepDeg = 0.0005 // ~55m for rail/coach
				bendTol = 0.00006
			}
			minStepD2 := minStepDeg * minStepDeg
			bendTol2 := bendTol * bendTol
			shapes = make([][]gtfsShapePt, len(neededShapes))
			for shIdx, raw := range rawShapes {
				if len(raw) < 2 {
					continue
				}
				sorted := true
				for i := 1; i < len(raw); i++ {
					if raw[i].seq < raw[i-1].seq {
						sorted = false
						break
					}
				}
				if !sorted {
					sort.Slice(raw, func(i, j int) bool {
						return raw[i].seq < raw[j].seq
					})
				}
				dec := make([]gtfsShapePt, 0, len(raw)/2+2)
				dec = append(dec, gtfsShapePt{Lon: raw[0].lon, Lat: raw[0].lat})
				last := raw[0]
				for i := 1; i < len(raw)-1; i++ {
					cur := raw[i]
					dLon := cur.lon - last.lon
					dLat := cur.lat - last.lat
					keep := dLon*dLon+dLat*dLat >= minStepD2
					if !keep {
						nxt := raw[i+1]
						dx := float64(nxt.lon - last.lon)
						dy := float64(nxt.lat - last.lat)
						len2 := dx*dx + dy*dy
						if len2 > 1e-12 {
							cross := float64(cur.lon-last.lon)*dy - float64(cur.lat-last.lat)*dx
							if (cross*cross)/len2 >= bendTol2 {
								keep = true
							}
						}
					}
					if keep {
						dec = append(dec, gtfsShapePt{Lon: cur.lon, Lat: cur.lat})
						last = cur
					}
				}
				endPt := raw[len(raw)-1]
				dec = append(dec, gtfsShapePt{Lon: endPt.lon, Lat: endPt.lat})
				if len(dec) >= 2 {
					shapes[shIdx] = dec
				}
			}
			for tIdx := range trips {
				shIdx := trips[tIdx].ShapeIdx
				if shIdx >= 0 && (int(shIdx) >= len(shapes) || len(shapes[shIdx]) < 2) {
					trips[tIdx].ShapeIdx = -1
				}
			}
		} else {
			for tIdx := range trips {
				trips[tIdx].ShapeIdx = -1
			}
		}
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
		Shapes:         shapes,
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
		if kindFilter == "urban" && sp.Kind == "rail" && sp.ID != "koleje_malopolskie" {
			continue
		}
		if kindFilter == "coach" && sp.Kind != "coach" {
			continue
		}
		if !bboxIntersects(bbox, sp.BBox) {
			continue
		}
		// Auto-load urban city feeds across regional viewports (<= 4.5 deg);
		// rail & nationwide coach/PKS feeds load at any viewport zoom.
		if sp.Kind == "urban" && span > 4.5 && (operatorFilter == "" || operatorFilter == "all") {
			continue
		}
		ids = append(ids, sp.ID)
	}
	return ids
}

func roundCoord5(v float64) float64 {
	return math.Round(v*1e5) / 1e5
}

func matchStopsToShape(pts []gtfsShapePt, feed *gtfsLoadedFeed, tr gtfsTrip, maxStopIdx int) (int, int, bool) {
	if len(pts) < 2 || maxStopIdx <= 0 || maxStopIdx >= len(tr.Stops) {
		return -1, -1, false
	}
	const closeD2 = 0.0012 * 0.0012
	const maxSnapD2 = 0.0045 * 0.0045
	curP := 0
	prevMatch := -1
	nextMatch := -1
	for k := 0; k <= maxStopIdx; k++ {
		st := feed.Stops[tr.Stops[k].StopIdx]
		bestP := -1
		bestD2 := math.MaxFloat64
		for p := curP; p < len(pts); p++ {
			dLon := float64(pts[p].Lon) - st.Lon
			dLat := float64(pts[p].Lat) - st.Lat
			d2 := dLon*dLon*0.378 + dLat*dLat
			if d2 < bestD2 {
				bestD2 = d2
				bestP = p
			}
			if bestD2 < closeD2 && d2 > bestD2*4 && d2 > closeD2*3 {
				break
			}
		}
		if bestP >= 0 && bestD2 <= maxSnapD2 {
			curP = bestP
			if k == maxStopIdx-1 {
				prevMatch = bestP
			} else if k == maxStopIdx {
				nextMatch = bestP
			}
		}
	}
	return prevMatch, nextMatch, prevMatch >= 0 && nextMatch > prevMatch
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
	var dwellRemSec, segRemSec int32
	if effSec <= stA.DepSec {
		frac = 0
		dwellRemSec = stA.DepSec - effSec
		segRemSec = stB.ArrSec - stA.DepSec
		if segRemSec < 0 {
			segRemSec = 0
		}
	} else if stB.ArrSec > stA.DepSec {
		frac = float64(effSec-stA.DepSec) / float64(stB.ArrSec-stA.DepSec)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		segRemSec = stB.ArrSec - effSec
		if segRemSec < 0 {
			segRemSec = 0
		}
	} else {
		frac = 0.5
		segRemSec = 0
	}

	lon := stopA.Lon + (stopB.Lon-stopA.Lon)*frac
	lat := stopA.Lat + (stopB.Lat-stopA.Lat)*frac
	hdg := bearingDeg(stopA.Lon, stopA.Lat, stopB.Lon, stopB.Lat)
	usedShape := false
	var speedKmh float64
	var segPath [][]float64
	segSec := float64(stB.ArrSec - stA.DepSec)

	if tr.ShapeIdx >= 0 && int(tr.ShapeIdx) < len(feed.Shapes) {
		pts := feed.Shapes[tr.ShapeIdx]
		if idxA, idxB, ok := matchStopsToShape(pts, feed, tr, nextIdx); ok {
			cosLat := math.Cos(stopA.Lat * math.Pi / 180)
			if cosLat < 0.2 {
				cosLat = 0.2
			}
			segCount := idxB - idxA
			cumDist := make([]float64, segCount+1)
			totalKm := 0.0
			for i := 0; i < segCount; i++ {
				p1 := pts[idxA+i]
				p2 := pts[idxA+i+1]
				dLon := (float64(p2.Lon) - float64(p1.Lon)) * cosLat
				dLat := float64(p2.Lat) - float64(p1.Lat)
				cumDist[i+1] = cumDist[i] + math.Hypot(dLon, dLat)
				totalKm += haversineKmGo(float64(p1.Lat), float64(p1.Lon), float64(p2.Lat), float64(p2.Lon))
			}
			totalLen := cumDist[segCount]
			if totalLen > 1e-7 {
				target := frac * totalLen
				j := sort.Search(segCount, func(i int) bool {
					return cumDist[i+1] >= target
				})
				if j >= segCount {
					j = segCount - 1
				}
				subLen := cumDist[j+1] - cumDist[j]
				subFrac := 0.0
				if subLen > 1e-9 {
					subFrac = (target - cumDist[j]) / subLen
					if subFrac < 0 {
						subFrac = 0
					} else if subFrac > 1 {
						subFrac = 1
					}
				}
				p1 := pts[idxA+j]
				p2 := pts[idxA+j+1]
				lon = float64(p1.Lon) + (float64(p2.Lon)-float64(p1.Lon))*subFrac
				lat = float64(p1.Lat) + (float64(p2.Lat)-float64(p1.Lat))*subFrac
				if math.Hypot(float64(p2.Lon-p1.Lon), float64(p2.Lat-p1.Lat)) > 1e-6 {
					hdg = bearingDeg(float64(p1.Lon), float64(p1.Lat), float64(p2.Lon), float64(p2.Lat))
				}
				if segSec > 10 && frac > 0 && frac < 1 {
					speedKmh = math.Round((totalKm/(segSec/3600.0))*10) / 10
					if speedKmh > 220 {
						speedKmh = 160
					}
				}
				// Compact upcoming road waypoints (max 8 pts) for smooth 1s client animation
				remStart := idxA + j + 1
				remCount := idxB - remStart
				segPath = make([][]float64, 0, 8)
				segPath = append(segPath, []float64{roundCoord5(lon), roundCoord5(lat)})
				if remCount > 0 {
					maxMid := 6
					if remCount <= maxMid {
						for k := remStart; k < idxB; k++ {
							segPath = append(segPath, []float64{roundCoord5(float64(pts[k].Lon)), roundCoord5(float64(pts[k].Lat))})
						}
					} else {
						for m := 0; m < maxMid; m++ {
							k := remStart + (m*remCount)/maxMid
							segPath = append(segPath, []float64{roundCoord5(float64(pts[k].Lon)), roundCoord5(float64(pts[k].Lat))})
						}
					}
				}
				segPath = append(segPath, []float64{roundCoord5(float64(pts[idxB].Lon)), roundCoord5(float64(pts[idxB].Lat))})
				usedShape = true
			}
		}
	}

	if !usedShape {
		if segSec > 10 && frac > 0 && frac < 1 {
			distKm := haversineKmGo(stopA.Lat, stopA.Lon, stopB.Lat, stopB.Lon)
			speedKmh = math.Round((distKm/(segSec/3600.0))*10) / 10
			if speedKmh > 220 {
				speedKmh = 160
			}
		}
		segPath = [][]float64{
			{roundCoord5(lon), roundCoord5(lat)},
			{roundCoord5(stopB.Lon), roundCoord5(stopB.Lat)},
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
			Coordinates: []float64{roundCoord5(lon), roundCoord5(lat)},
		},
		Properties: map[string]any{
			"feed_id":           feed.Spec.ID,
			"trip_id":           tr.ID,
			"operator":          rt.AgencyName,
			"carrier":           rt.AgencyName,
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
			"data_source_label": "Wirtualny (wg rozkładu)",
			"is_virtual":        true,
			"has_shape":         usedShape,
			"seg_path":          segPath,
			"seg_rem_sec":       segRemSec,
			"dwell_rem_sec":     dwellRemSec,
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
