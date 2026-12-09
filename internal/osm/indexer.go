package osm

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var indexMu sync.Mutex

type coordPair struct {
	lat   float64
	lon   float64
	valid bool
}

type infraRecord struct {
	osmID    int64
	osmType  string
	category string
	subtype  string
	name     string
	maxspeed string
	tagsJSON string
	wkt      string
}

type poiRecord struct {
	osmID        int64
	osmType      string
	category     string
	subclass     string
	name         string
	openingHours string
	street       string
	housenumber  string
	city         string
	postcode     string
	phone        string
	website      string
	cuisine      string
	operator     string
	brand        string
	tagsJSON     string
	lat          float64
	lon          float64
}

type addressRecord struct {
	osmID      int64
	osmType    string
	placeType  string
	name       string
	street     string
	housenum   string
	city       string
	postcode   string
	searchText string
	importance int16
	lat        float64
	lon        float64
}

type roadEdgeRecord struct {
	osmWayID       int64
	sourceNode     int64
	targetNode     int64
	oneway         int16
	highway        string
	name           string
	roadRef        string
	lengthM        float64
	speedKMH       float64
	durationS      float64
	isRoundabout   bool
	speedBumps     int
	crossings      int
	trafficSignals int
	isIntersection bool
	wkt            string
}

const (
	nodeFlagSignal   uint8 = 1 << 0
	nodeFlagBump     uint8 = 1 << 1
	nodeFlagCrossing uint8 = 1 << 2
	nodeFlagCamera   uint8 = 1 << 3

	currentParserVersion = 2
)

// EnsureIndexed sprawdza, czy dane z pliku .osm.pbf zostały już zaimportowane do PostGIS,
// a jeśli nie — wykonuje jednorazowy, strumieniowy import infrastruktury, POI, adresów i grafu dróg.
func EnsureIndexed(ctx context.Context, pool *pgxpool.Pool, pbfPath string, onIndexed ...func()) error {
	indexMu.Lock()
	defer indexMu.Unlock()

	info, err := os.Stat(pbfPath)
	if err != nil {
		log.Printf("[OSM INDEXER] Plik PBF (%s) niedostępny (%v) — sprawdzam dane w bazie.", pbfPath, err)
		return EnsureFallbackHierarchyIfEmpty(ctx, pool)
	}

	fileName := filepath.Base(pbfPath)
	fileSize := info.Size()

	var existingSize int64
	var existingParserVer int
	err = pool.QueryRow(ctx, `SELECT file_size, COALESCE(parser_version, 1) FROM osm_import_meta WHERE file_name = $1`, fileName).Scan(&existingSize, &existingParserVer)
	if err == nil && existingSize == fileSize && existingParserVer >= currentParserVersion {
		var infraCount, poiCount, addrCount, edgeCount int64
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_infrastructure`).Scan(&infraCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_infrastructure: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_pois`).Scan(&poiCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_pois: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_addresses`).Scan(&addrCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_addresses: %w", err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM osm_road_edges`).Scan(&edgeCount); err != nil {
			return fmt.Errorf("sprawdzanie osm_road_edges: %w", err)
		}
		if edgeCount > 0 && (infraCount > 0 || poiCount > 0 || addrCount > 0) {
			log.Printf("[OSM INDEXER] Indeks PostGIS dla %s jest aktualny (v%d, infra=%d, poi=%d, adresy=%d, krawędzie=%d).",
				fileName, existingParserVer, infraCount, poiCount, addrCount, edgeCount)
			return EnsureBoundariesIndexed(ctx, pool, pbfPath)
		}
	}

	log.Printf("[OSM INDEXER] Rozpoczynanie indeksowania pliku %s (%.1f MB) do PostGIS...", fileName, float64(fileSize)/(1024*1024))
	startTime := time.Now()

	// Krok 1: Skanowanie dróg i relacji (zbieramy które węzły są potrzebne do geometrii dróg/budynków/relacji)
	neededNodes := make(map[int64]coordPair, 1_500_000)
	nodeOccurrences := make(map[int64]uint8, 800_000)
	nodeDegree := make(map[int64]uint8, 800_000)
	nodeObstacleFlags := make(map[int64]uint8, 64_000)

	type storedWay struct {
		id      int64
		nodeIDs []int64
		tags    map[string]string
	}
	var relevantWays []storedWay
	var enforcementRelations []RelationData
	wayByID := make(map[int64]int)

	err = ReadPBF(pbfPath, Callbacks{
		OnWay: func(w WayData) {
			if len(w.NodeIDs) < 2 || len(w.Tags) == 0 {
				return
			}
			hw := w.Tags["highway"]
			isDrivable := isDrivableHighway(hw)
			isNamedStreet := hw != "" && w.Tags["name"] != ""
			isInfraWay := w.Tags["traffic_calming"] != "" || w.Tags["enforcement"] != "" || hw == "crossing" || hw == "speed_camera"
			poiCat, _ := classifyPOI(w.Tags)
			isPOI := poiCat != ""
			hasAddr := w.Tags["addr:housenumber"] != "" && (w.Tags["addr:street"] != "" || w.Tags["addr:city"] != "" || w.Tags["addr:place"] != "")

			if !isDrivable && !isNamedStreet && !isInfraWay && !isPOI && !hasAddr {
				return
			}

			if isDrivable {
				lastIdx := len(w.NodeIDs) - 1
				for i, nid := range w.NodeIDs {
					neededNodes[nid] = coordPair{}
					if nodeOccurrences[nid] < 250 {
						nodeOccurrences[nid]++
					}
					inc := uint8(2)
					if i == 0 || i == lastIdx {
						inc = 1
					}
					if int(nodeDegree[nid])+int(inc) <= 250 {
						nodeDegree[nid] += inc
					} else {
						nodeDegree[nid] = 250
					}
				}
			} else {
				limit := len(w.NodeIDs)
				if !isInfraWay && limit > 8 {
					limit = 8
				}
				for i := 0; i < limit; i++ {
					neededNodes[w.NodeIDs[i]] = coordPair{}
				}
			}

			idx := len(relevantWays)
			relevantWays = append(relevantWays, storedWay{
				id:      w.ID,
				nodeIDs: w.NodeIDs,
				tags:    w.Tags,
			})
			wayByID[w.ID] = idx
		},
		OnRelation: func(r RelationData) {
			if len(r.Tags) == 0 {
				return
			}
			enf := r.Tags["enforcement"]
			if enf == "average_speed" || enf == "maxspeed" || enf == "traffic_signals" || r.Tags["highway"] == "speed_camera" {
				enforcementRelations = append(enforcementRelations, r)
				for _, m := range r.Members {
					if m.Type == 0 {
						neededNodes[m.ID] = coordPair{}
					}
				}
			}
		},
	})
	if err != nil {
		return fmt.Errorf("błąd I przebiegu PBF: %w", err)
	}

	// Krok 2: Skanowanie węzłów — zapisujemy współrzędne potrzebnych węzłów oraz od razu wyciągamy punktowe POI, adresy i infrastrukturę
	var infraList []infraRecord
	var poiList []poiRecord
	var addrList []addressRecord

	err = ReadPBF(pbfPath, Callbacks{
		OnNode: func(n NodeData) {
			if _, ok := neededNodes[n.ID]; ok {
				neededNodes[n.ID] = coordPair{lat: n.Lat, lon: n.Lon, valid: true}
			}
			if len(n.Tags) == 0 {
				return
			}

			// 1. Infrastruktura drogowa na węźle
			if cat, sub := classifyNodeInfrastructure(n.Tags); cat != "" {
				switch cat {
				case "traffic_signals":
					nodeObstacleFlags[n.ID] |= nodeFlagSignal
				case "speed_bump":
					nodeObstacleFlags[n.ID] |= nodeFlagBump
				case "crossing":
					nodeObstacleFlags[n.ID] |= nodeFlagCrossing
				case "speed_camera":
					nodeObstacleFlags[n.ID] |= nodeFlagCamera
				}
				infraList = append(infraList, infraRecord{
					osmID:    n.ID,
					osmType:  "node",
					category: cat,
					subtype:  sub,
					name:     firstNonEmpty(n.Tags["name"], n.Tags["description"], n.Tags["direction"]),
					maxspeed: n.Tags["maxspeed"],
					tagsJSON: marshalTags(n.Tags),
					wkt:      fmt.Sprintf("POINT(%.6f %.6f)", n.Lon, n.Lat),
				})
			}

			// 2. Punkt POI
			if cat, sub := classifyPOI(n.Tags); cat != "" {
				rec := buildPOIRecord(n.ID, "node", cat, sub, n.Lat, n.Lon, n.Tags)
				poiList = append(poiList, rec)
				if rec.name != "" {
					addrList = append(addrList, buildAddressFromPOI(rec))
				}
			}

			// 3. Miejscowości i adresy punktowe
			if place := n.Tags["place"]; place != "" && n.Tags["name"] != "" {
				imp := placeImportance(place)
				if imp > 0 {
					city := firstNonEmpty(n.Tags["addr:city"], n.Tags["name"])
					addrList = append(addrList, addressRecord{
						osmID:      n.ID,
						osmType:    "node",
						placeType:  place,
						name:       n.Tags["name"],
						street:     n.Tags["addr:street"],
						housenum:   n.Tags["addr:housenumber"],
						city:       city,
						postcode:   n.Tags["addr:postcode"],
						searchText: normalizeSearchText(n.Tags["name"], city, n.Tags["addr:postcode"]),
						importance: imp,
						lat:        n.Lat,
						lon:        n.Lon,
					})
				}
			} else if hn := n.Tags["addr:housenumber"]; hn != "" {
				street := firstNonEmpty(n.Tags["addr:street"], n.Tags["addr:place"])
				city := firstNonEmpty(n.Tags["addr:city"], n.Tags["addr:village"], n.Tags["addr:town"])
				if street != "" || city != "" {
					displayName := strings.TrimSpace(street + " " + hn)
					addrList = append(addrList, addressRecord{
						osmID:      n.ID,
						osmType:    "node",
						placeType:  "house",
						name:       displayName,
						street:     street,
						housenum:   hn,
						city:       city,
						postcode:   n.Tags["addr:postcode"],
						searchText: normalizeSearchText(street, hn, city, n.Tags["addr:postcode"], n.Tags["name"]),
						importance: 30,
						lat:        n.Lat,
						lon:        n.Lon,
					})
				}
			}
		},
	})
	if err != nil {
		return fmt.Errorf("błąd II przebiegu PBF: %w", err)
	}

	// Krok 3: Przetwarzanie dróg, budynków i odcinkowych pomiarów prędkości
	var edgeList []roadEdgeRecord
	seenStreetCity := make(map[string]bool, 50_000)

	for _, w := range relevantWays {
		coords := make([][2]float64, 0, len(w.nodeIDs))
		validNodeIDs := make([]int64, 0, len(w.nodeIDs))
		for _, nid := range w.nodeIDs {
			if cp, ok := neededNodes[nid]; ok && cp.valid {
				coords = append(coords, [2]float64{cp.lon, cp.lat})
				validNodeIDs = append(validNodeIDs, nid)
			}
		}
		if len(coords) == 0 {
			continue
		}

		cLon, cLat := centroidCoords(coords)

		if cat, sub := classifyPOI(w.tags); cat != "" {
			rec := buildPOIRecord(w.id, "way", cat, sub, cLat, cLon, w.tags)
			poiList = append(poiList, rec)
			if rec.name != "" {
				addrList = append(addrList, buildAddressFromPOI(rec))
			}
		}

		if hn := w.tags["addr:housenumber"]; hn != "" {
			street := firstNonEmpty(w.tags["addr:street"], w.tags["addr:place"])
			city := firstNonEmpty(w.tags["addr:city"], w.tags["addr:village"], w.tags["addr:town"])
			if street != "" || city != "" {
				addrList = append(addrList, addressRecord{
					osmID:      w.id,
					osmType:    "way",
					placeType:  "house",
					name:       strings.TrimSpace(street + " " + hn),
					street:     street,
					housenum:   hn,
					city:       city,
					postcode:   w.tags["addr:postcode"],
					searchText: normalizeSearchText(street, hn, city, w.tags["addr:postcode"], w.tags["name"]),
					importance: 30,
					lat:        cLat,
					lon:        cLon,
				})
			}
		}

		// Odcinkowy pomiar prędkości lub próg zapisany jako way
		if w.tags["enforcement"] == "average_speed" && len(coords) >= 2 {
			infraList = append(infraList, infraRecord{
				osmID:    w.id,
				osmType:  "way",
				category: "average_speed",
				subtype:  "section",
				name:     firstNonEmpty(w.tags["name"], w.tags["ref"], "Odcinkowy pomiar prędkości"),
				maxspeed: w.tags["maxspeed"],
				tagsJSON: marshalTags(w.tags),
				wkt:      lineStringWKT(coords),
			})
		} else if tc := w.tags["traffic_calming"]; tc != "" && tc != "no" {
			infraList = append(infraList, infraRecord{
				osmID:    w.id,
				osmType:  "way",
				category: "speed_bump",
				subtype:  tc,
				name:     w.tags["name"],
				maxspeed: w.tags["maxspeed"],
				tagsJSON: marshalTags(w.tags),
				wkt:      fmt.Sprintf("POINT(%.6f %.6f)", cLon, cLat),
			})
		}

		hw := w.tags["highway"]
		if hw != "" && w.tags["name"] != "" {
			city := firstNonEmpty(w.tags["addr:city"], w.tags["is_in:city"], "")
			var dedupKey string
			if city != "" {
				dedupKey = FoldPolish(w.tags["name"]) + "|" + FoldPolish(city)
			} else {
				// Siatka przestrzenna (~5.5 km), aby nie gubić identycznych nazw ulic w różnych miejscowościach
				dedupKey = fmt.Sprintf("%s|@%d,%d", FoldPolish(w.tags["name"]), int(math.Floor(cLat*20.0)), int(math.Floor(cLon*20.0)))
			}
			if !seenStreetCity[dedupKey] {
				seenStreetCity[dedupKey] = true
				addrList = append(addrList, addressRecord{
					osmID:      w.id,
					osmType:    "way",
					placeType:  "street",
					name:       w.tags["name"],
					street:     w.tags["name"],
					city:       city,
					postcode:   w.tags["addr:postcode"],
					searchText: normalizeSearchText(w.tags["name"], city, w.tags["addr:postcode"]),
					importance: 50,
					lat:        cLat,
					lon:        cLon,
				})
			}
		}

		if !isDrivableHighway(hw) || len(coords) < 2 {
			continue
		}

		// Budowa krawędzi grafu drogowego (dzielimy drogę w węzłach współdzielonych oraz na końcach)
		speedKMH := parseRoadSpeed(hw, w.tags["maxspeed"])
		oneway := parseOneway(w.tags, hw)
		isRoundabout := w.tags["junction"] == "roundabout" || w.tags["junction"] == "circular"

		segStart := 0
		for i := 1; i < len(validNodeIDs); i++ {
			isEnd := i == len(validNodeIDs)-1
			isSplit := nodeOccurrences[validNodeIDs[i]] > 1
			if !isEnd && !isSplit {
				continue
			}

			segCoords := coords[segStart : i+1]
			segNodes := validNodeIDs[segStart : i+1]
			segStart = i

			if oneway == -1 {
				revCoords := make([][2]float64, len(segCoords))
				revNodes := make([]int64, len(segNodes))
				for k := range segCoords {
					revCoords[k] = segCoords[len(segCoords)-1-k]
					revNodes[k] = segNodes[len(segNodes)-1-k]
				}
				segCoords = revCoords
				segNodes = revNodes
			}

			lengthM := polylineLengthMeters(segCoords)
			if lengthM < 0.5 {
				continue
			}
			durationS := (lengthM / 1000.0) / math.Max(speedKMH, 5.0) * 3600.0

			// Liczymy przeszkody na węzłach wewnętrznych i końcowym (bez powielania węzła startowego na każdej krawędzi skrzyżowania)
			bumps, crossings, signals := 0, 0, 0
			for idx := 1; idx < len(segNodes); idx++ {
				fl := nodeObstacleFlags[segNodes[idx]]
				if fl&nodeFlagBump != 0 {
					bumps++
				}
				if fl&nodeFlagCrossing != 0 {
					crossings++
				}
				if fl&nodeFlagSignal != 0 {
					signals++
				}
			}
			isInter := nodeDegree[segNodes[0]] >= 3 || nodeDegree[segNodes[len(segNodes)-1]] >= 3

			edgeOneway := int16(0)
			if oneway != 0 || isRoundabout {
				edgeOneway = 1
			}

			edgeList = append(edgeList, roadEdgeRecord{
				osmWayID:       w.id,
				sourceNode:     segNodes[0],
				targetNode:     segNodes[len(segNodes)-1],
				oneway:         edgeOneway,
				highway:        hw,
				name:           w.tags["name"],
				roadRef:        combineRoadRefs(w.tags["ref"], w.tags["int_ref"]),
				lengthM:        lengthM,
				speedKMH:       speedKMH,
				durationS:      durationS,
				isRoundabout:   isRoundabout,
				speedBumps:     bumps,
				crossings:      crossings,
				trafficSignals: signals,
				isIntersection: isInter,
				wkt:            lineStringWKT(segCoords),
			})
		}
	}

	// Krok 4: Przetwarzanie relacji enforcement (OPP way + node-only from/to/device, fotoradary maxspeed oraz RedLight traffic_signals)
	seenAvgSpeedWay := make(map[int64]bool)
	seenRedLightNode := make(map[int64]bool)
	for _, r := range enforcementRelations {
		enf := r.Tags["enforcement"]
		relTags := copyTagsWithRelID(r.Tags, r.ID)
		relName := firstNonEmpty(r.Tags["name"], r.Tags["description"], r.Tags["ref"])

		switch {
		case enf == "average_speed":
			addedWay := false
			for _, m := range r.Members {
				if m.Type != 1 {
					continue
				}
				if seenAvgSpeedWay[m.ID] {
					addedWay = true
					continue
				}
				wIdx, ok := wayByID[m.ID]
				if !ok {
					continue
				}
				var wayCoords [][2]float64
				for _, nid := range relevantWays[wIdx].nodeIDs {
					if cp, ok := neededNodes[nid]; ok && cp.valid {
						wayCoords = append(wayCoords, [2]float64{cp.lon, cp.lat})
					}
				}
				if len(wayCoords) >= 2 {
					seenAvgSpeedWay[m.ID] = true
					addedWay = true
					infraList = append(infraList, infraRecord{
						osmID:    m.ID,
						osmType:  "way",
						category: "average_speed",
						subtype:  "section",
						name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości"),
						maxspeed: r.Tags["maxspeed"],
						tagsJSON: marshalTags(relTags),
						wkt:      lineStringWKT(wayCoords),
					})
				}
			}

			// Zawsze zbieramy bramki node (from/to/device/force) — w Polsce wiele relacji OPP ma WYŁĄCZNIE węzły bez dróg!
			var fromCoords, toCoords, devCoords [][2]float64
			for _, m := range r.Members {
				if m.Type != 0 {
					continue
				}
				cp, ok := neededNodes[m.ID]
				if !ok || !cp.valid {
					continue
				}
				pt := [2]float64{cp.lon, cp.lat}
				switch m.Role {
				case "from":
					fromCoords = append(fromCoords, pt)
				case "to":
					toCoords = append(toCoords, pt)
				case "device", "force", "":
					devCoords = append(devCoords, pt)
				}
			}

			if !addedWay {
				var linePts [][2]float64
				if len(fromCoords) > 0 && len(toCoords) > 0 {
					linePts = append(linePts, fromCoords[0], toCoords[len(toCoords)-1])
				} else if len(devCoords) >= 2 {
					linePts = append(linePts, devCoords[0], devCoords[len(devCoords)-1])
				} else if len(fromCoords) > 0 && len(devCoords) > 0 {
					linePts = append(linePts, fromCoords[0], devCoords[0])
				} else if len(toCoords) > 0 && len(devCoords) > 0 {
					linePts = append(linePts, devCoords[0], toCoords[0])
				}
				if len(linePts) >= 2 {
					infraList = append(infraList, infraRecord{
						osmID:    r.ID,
						osmType:  "relation",
						category: "average_speed",
						subtype:  "section",
						name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości"),
						maxspeed: r.Tags["maxspeed"],
						tagsJSON: marshalTags(relTags),
						wkt:      lineStringWKT(linePts),
					})
				} else if len(devCoords) == 1 {
					infraList = append(infraList, infraRecord{
						osmID:    r.ID,
						osmType:  "relation",
						category: "average_speed_point",
						subtype:  "camera",
						name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości (bramka)"),
						maxspeed: r.Tags["maxspeed"],
						tagsJSON: marshalTags(relTags),
						wkt:      fmt.Sprintf("POINT(%.6f %.6f)", devCoords[0][0], devCoords[0][1]),
					})
				}
			}

		case enf == "traffic_signals":
			// Rejestrator przejazdu na czerwonym świetle (RedLight / CANARD RL)
			emitted := false
			for _, m := range r.Members {
				if m.Type != 0 {
					continue
				}
				if m.Role != "device" && m.Role != "" && m.Role != "force" && m.Role != "from" {
					continue
				}
				if seenRedLightNode[m.ID] {
					emitted = true
					continue
				}
				if cp, ok := neededNodes[m.ID]; ok && cp.valid {
					seenRedLightNode[m.ID] = true
					emitted = true
					infraList = append(infraList, infraRecord{
						osmID:    m.ID,
						osmType:  "node",
						category: "red_light",
						subtype:  "traffic_signals",
						name:     firstNonEmpty(relName, "Kamera RedLight (czerwone światło)"),
						maxspeed: r.Tags["maxspeed"],
						tagsJSON: marshalTags(relTags),
						wkt:      fmt.Sprintf("POINT(%.6f %.6f)", cp.lon, cp.lat),
					})
					if m.Role == "device" {
						break
					}
				}
			}
			_ = emitted

		case enf == "maxspeed" || r.Tags["highway"] == "speed_camera":
			for _, m := range r.Members {
				if m.Type == 0 && (m.Role == "device" || m.Role == "" || m.Role == "force" || m.Role == "from") {
					if nodeObstacleFlags[m.ID]&nodeFlagCamera != 0 {
						continue
					}
					if cp, ok := neededNodes[m.ID]; ok && cp.valid {
						nodeObstacleFlags[m.ID] |= nodeFlagCamera
						infraList = append(infraList, infraRecord{
							osmID:    m.ID,
							osmType:  "node",
							category: "speed_camera",
							subtype:  "maxspeed",
							name:     firstNonEmpty(relName, "Fotoradar"),
							maxspeed: r.Tags["maxspeed"],
							tagsJSON: marshalTags(relTags),
							wkt:      fmt.Sprintf("POINT(%.6f %.6f)", cp.lon, cp.lat),
						})
						if m.Role == "device" {
							break
						}
					}
				}
			}
		}
	}

	// Atomowy zapis wszystkiego do bazy w jednej transakcji
	if err := saveIndexedDataToDB(ctx, pool, fileName, fileSize, infraList, poiList, addrList, edgeList); err != nil {
		return err
	}

	if err := EnsureBoundariesIndexed(ctx, pool, pbfPath); err != nil {
		return fmt.Errorf("indeksowanie granic administracyjnych: %w", err)
	}

	for _, fn := range onIndexed {
		if fn != nil {
			fn()
		}
	}

	log.Printf("[OSM INDEXER] Zakończono indeksowanie %s w %v: infra=%d, poi=%d, adresy=%d, krawędzie=%d",
		fileName, time.Since(startTime).Round(time.Millisecond),
		len(infraList), len(poiList), len(addrList), len(edgeList))
	return nil
}

func saveIndexedDataToDB(
	ctx context.Context,
	pool *pgxpool.Pool,
	fileName string,
	fileSize int64,
	infra []infraRecord,
	pois []poiRecord,
	addrs []addressRecord,
	edges []roadEdgeRecord,
) error {
	return runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			TRUNCATE TABLE osm_infrastructure, osm_pois, osm_addresses, osm_road_edges,
			               osm_road_edge_admin, osm_streets, osm_admin_units, profile_road_coverage
			RESTART IDENTITY CASCADE;
		`); err != nil {
			return fmt.Errorf("błąd czyszczenia tabel OSM: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE profile_discovery_sync
			SET is_dirty = TRUE, synced_epochs_cnt = 0, sync_version = sync_version + 1;
		`); err != nil {
			return fmt.Errorf("błąd resetowania profile_discovery_sync: %w", err)
		}

		// 1. Infrastruktura drogowa
		const batchSize = 1500
		for i := 0; i < len(infra); i += batchSize {
			end := min(i+batchSize, len(infra))
			batch := &pgx.Batch{}
			for _, r := range infra[i:end] {
				batch.Queue(`
					INSERT INTO osm_infrastructure (osm_id, osm_type, category, subtype, name, maxspeed, tags, geom)
					VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, ST_GeomFromText($8, 4326))
				`, r.osmID, r.osmType, r.category, r.subtype, r.name, r.maxspeed, r.tagsJSON, r.wkt)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("błąd zapisu osm_infrastructure: %w", err)
			}
		}

		// Deduplikacja przestrzenna sygnalizacji świetlnej (65m), progów (10m) oraz przejść (12m)
		if _, err := tx.Exec(ctx, `
			WITH clustered AS (
				SELECT
					id,
					category,
					geom,
					CASE
						WHEN category = 'traffic_signals' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 65, minpoints := 1) OVER (PARTITION BY category)
						WHEN category = 'speed_bump' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 10, minpoints := 1) OVER (PARTITION BY category)
						WHEN category = 'crossing' THEN ST_ClusterDBSCAN(ST_Transform(geom, 3857), eps := 12, minpoints := 1) OVER (PARTITION BY category)
						ELSE id::int
					END AS cid
				FROM osm_infrastructure
				WHERE category IN ('traffic_signals', 'speed_bump', 'crossing')
			),
			dedup AS (
				SELECT
					MIN(id) AS keep_id,
					category,
					cid,
					ST_SetSRID(ST_Centroid(ST_Collect(geom)), 4326) AS center_geom
				FROM clustered
				GROUP BY category, cid
			),
			upd AS (
				UPDATE osm_infrastructure i
				SET geom = d.center_geom
				FROM dedup d
				WHERE i.id = d.keep_id
			)
			DELETE FROM osm_infrastructure i
			WHERE i.category IN ('traffic_signals', 'speed_bump', 'crossing')
			  AND NOT EXISTS (SELECT 1 FROM dedup d WHERE d.keep_id = i.id);
		`); err != nil {
			return fmt.Errorf("błąd deduplikacji osm_infrastructure: %w", err)
		}

		// Generowanie bramek początkowych i końcowych dla odcinkowych pomiarów prędkości (grupowane po relacji/odcinku)
		if _, err := tx.Exec(ctx, `
			DELETE FROM osm_infrastructure WHERE category = 'average_speed_point' AND subtype IN ('start', 'end');

			WITH merged_sections AS (
				SELECT
					MIN(osm_id) AS osm_id,
					COALESCE(NULLIF(MAX(name), ''), 'OPP') AS name,
					COALESCE(MAX(NULLIF(maxspeed, '')), '') AS maxspeed,
					ST_LineMerge(ST_Collect(geom)) AS merged_geom
				FROM osm_infrastructure
				WHERE category = 'average_speed'
				  AND GeometryType(geom) IN ('LINESTRING', 'MULTILINESTRING')
				GROUP BY COALESCE(NULLIF(tags->>'relation_id', ''), osm_id::text)
			),
			linestrings AS (
				SELECT
					osm_id,
					name,
					maxspeed,
					(ST_Dump(merged_geom)).geom AS line_geom
				FROM merged_sections
				WHERE merged_geom IS NOT NULL
			),
			sections AS (
				SELECT
					osm_id,
					name,
					maxspeed,
					ST_StartPoint(line_geom) AS pt_start,
					ST_EndPoint(line_geom) AS pt_end
				FROM linestrings
				WHERE GeometryType(line_geom) = 'LINESTRING'
			),
			gates AS (
				SELECT osm_id, name, maxspeed, pt_start AS geom, 'start' AS subtype FROM sections WHERE pt_start IS NOT NULL
				UNION ALL
				SELECT osm_id, name, maxspeed, pt_end AS geom, 'end' AS subtype FROM sections WHERE pt_end IS NOT NULL
			)
			INSERT INTO osm_infrastructure (osm_id, osm_type, category, subtype, name, maxspeed, tags, geom)
			SELECT
				9910000 + ROW_NUMBER() OVER (ORDER BY osm_id, subtype) AS osm_id,
				'node' AS osm_type,
				'average_speed_point' AS category,
				subtype,
				'Początek/koniec OPP (' || name || ')' AS name,
				maxspeed,
				jsonb_build_object('enforcement', 'average_speed_point', 'maxspeed', maxspeed, 'name', name),
				geom
			FROM gates;
		`); err != nil {
			return fmt.Errorf("błąd generowania bramek OPP: %w", err)
		}

		// 2. Punkty POI
		for i := 0; i < len(pois); i += batchSize {
			end := min(i+batchSize, len(pois))
			batch := &pgx.Batch{}
			for _, r := range pois[i:end] {
				batch.Queue(`
					INSERT INTO osm_pois (osm_id, osm_type, category, subclass, name, opening_hours, street, housenumber, city, postcode, phone, website, cuisine, operator, brand, tags, geom)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16::jsonb, ST_SetSRID(ST_MakePoint($17, $18), 4326))
				`, r.osmID, r.osmType, r.category, r.subclass, r.name, r.openingHours, r.street, r.housenumber, r.city, r.postcode, r.phone, r.website, r.cuisine, r.operator, r.brand, r.tagsJSON, r.lon, r.lat)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("błąd zapisu osm_pois: %w", err)
			}
		}

		// 3. Adresy i miejsca (geokoder lokalny)
		for i := 0; i < len(addrs); i += batchSize {
			end := min(i+batchSize, len(addrs))
			batch := &pgx.Batch{}
			for _, r := range addrs[i:end] {
				batch.Queue(`
					INSERT INTO osm_addresses (osm_id, osm_type, place_type, name, street, housenumber, city, postcode, search_text, importance, geom)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, ST_SetSRID(ST_MakePoint($11, $12), 4326))
				`, r.osmID, r.osmType, r.placeType, r.name, r.street, r.housenum, r.city, r.postcode, r.searchText, r.importance, r.lon, r.lat)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("błąd zapisu osm_addresses: %w", err)
			}
		}

		// 4. Krawędzie grafu drogowego
		for i := 0; i < len(edges); i += batchSize {
			end := min(i+batchSize, len(edges))
			batch := &pgx.Batch{}
			for _, r := range edges[i:end] {
				batch.Queue(`
					INSERT INTO osm_road_edges (osm_way_id, source_node, target_node, oneway, highway, name, road_ref, length_m, speed_kmh, duration_s, is_roundabout, speed_bumps, crossings, traffic_signals, is_intersection, geom)
					VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8, $9, $10, $11, $12, $13, $14, $15, ST_GeomFromText($16, 4326))
				`, r.osmWayID, r.sourceNode, r.targetNode, r.oneway, r.highway, r.name, r.roadRef, r.lengthM, r.speedKMH, r.durationS, r.isRoundabout, r.speedBumps, r.crossings, r.trafficSignals, r.isIntersection, r.wkt)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("błąd zapisu osm_road_edges: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO osm_import_meta (file_name, file_size, parser_version, imported_at)
			VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
			ON CONFLICT (file_name) DO UPDATE SET
				file_size = EXCLUDED.file_size,
				parser_version = EXCLUDED.parser_version,
				imported_at = CURRENT_TIMESTAMP
		`, fileName, fileSize, currentParserVersion); err != nil {
			return fmt.Errorf("błąd zapisu osm_import_meta: %w", err)
		}

		return nil
	})
}

func isNegativeTag(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "", "no", "none", "false", "0":
		return true
	default:
		return false
	}
}

func copyTagsWithRelID(tags map[string]string, relID int64) map[string]string {
	out := make(map[string]string, len(tags)+1)
	for k, v := range tags {
		out[k] = v
	}
	out["relation_id"] = strconv.FormatInt(relID, 10)
	return out
}

func classifyNodeInfrastructure(tags map[string]string) (category, subtype string) {
	hw := tags["highway"]
	tc := tags["traffic_calming"]
	enf := tags["enforcement"]

	if enf == "average_speed" {
		return "average_speed_point", "camera"
	}
	if enf == "traffic_signals" {
		return "red_light", "traffic_signals"
	}
	if hw == "speed_camera" || enf == "maxspeed" || (tags["man_made"] == "monitoring_station" && tags["monitoring:speed"] == "yes") {
		return "speed_camera", firstNonEmpty(enf, "maxspeed")
	}
	if tags["contact:webcam"] != "" || tags["url:webcam"] != "" ||
		(tags["man_made"] == "surveillance" && strings.HasPrefix(strings.ToLower(firstNonEmpty(tags["url"], tags["website"])), "http")) {
		return "webcam", firstNonEmpty(tags["surveillance:type"], "webcam")
	}
	if hw == "traffic_signals" || (!isNegativeTag(tags["traffic_signals"])) || tags["crossing"] == "traffic_signals" {
		return "traffic_signals", firstNonEmpty(tags["traffic_signals"], "signals")
	}
	if !isNegativeTag(tc) {
		return "speed_bump", tc
	}
	if hw == "crossing" || tags["footway"] == "crossing" || tags["cycleway"] == "crossing" || !isNegativeTag(tags["crossing"]) {
		return "crossing", firstNonEmpty(tags["crossing"], "marked")
	}
	return "", ""
}

func classifyPOI(tags map[string]string) (category, subclass string) {
	am := tags["amenity"]
	sh := tags["shop"]
	hc := tags["healthcare"]
	to := tags["tourism"]

	switch am {
	case "place_of_worship":
		return "worship", firstNonEmpty(tags["religion"], "place_of_worship")
	case "restaurant", "cafe", "fast_food", "bar", "pub", "ice_cream", "biergarten", "food_court":
		return "food", am
	case "hospital", "pharmacy", "doctors", "clinic", "dentist", "veterinary":
		return "health", am
	case "fuel", "charging_station", "bank", "atm", "post_office", "police", "fire_station", "townhall", "library", "school", "university", "kindergarten", "cinema", "theatre", "car_wash", "car_repair":
		return "service", am
	}

	if hc != "" {
		return "health", hc
	}
	if sh != "" && sh != "no" && sh != "vacant" {
		return "shop", sh
	}
	if to != "" && to != "no" {
		return "tourism", to
	}
	return "", ""
}

func buildPOIRecord(id int64, osmType, category, subclass string, lat, lon float64, tags map[string]string) poiRecord {
	name := firstNonEmpty(tags["name"], tags["brand"], tags["operator"])
	street := firstNonEmpty(tags["addr:street"], tags["addr:place"])
	city := firstNonEmpty(tags["addr:city"], tags["addr:town"], tags["addr:village"])
	phone := firstNonEmpty(tags["phone"], tags["contact:phone"])
	website := firstNonEmpty(tags["website"], tags["contact:website"], tags["url"])

	return poiRecord{
		osmID:        id,
		osmType:      osmType,
		category:     category,
		subclass:     subclass,
		name:         name,
		openingHours: tags["opening_hours"],
		street:       street,
		housenumber:  tags["addr:housenumber"],
		city:         city,
		postcode:     tags["addr:postcode"],
		phone:        phone,
		website:      website,
		cuisine:      tags["cuisine"],
		operator:     tags["operator"],
		brand:        tags["brand"],
		tagsJSON:     marshalTags(tags),
		lat:          lat,
		lon:          lon,
	}
}

func buildAddressFromPOI(p poiRecord) addressRecord {
	return addressRecord{
		osmID:      p.osmID,
		osmType:    p.osmType,
		placeType:  "poi",
		name:       p.name,
		street:     p.street,
		housenum:   p.housenumber,
		city:       p.city,
		postcode:   p.postcode,
		searchText: normalizeSearchText(p.name, p.subclass, p.street, p.housenumber, p.city, p.postcode),
		importance: 40,
		lat:        p.lat,
		lon:        p.lon,
	}
}

func isDrivableHighway(hw string) bool {
	switch hw {
	case "motorway", "motorway_link", "trunk", "trunk_link", "primary", "primary_link",
		"secondary", "secondary_link", "tertiary", "tertiary_link", "unclassified",
		"residential", "living_street", "service", "road":
		return true
	default:
		return false
	}
}

func parseRoadSpeed(hw, maxspeed string) float64 {
	if maxspeed != "" {
		cleaned := strings.Fields(strings.ToLower(maxspeed))
		if len(cleaned) > 0 {
			numStr := strings.TrimSuffix(strings.TrimSuffix(cleaned[0], "mph"), "km/h")
			isMPH := strings.HasSuffix(cleaned[0], "mph") || (len(cleaned) > 1 && strings.HasPrefix(cleaned[1], "mph"))
			if v, err := strconv.ParseFloat(numStr, 64); err == nil {
				if isMPH {
					v *= 1.609344
				}
				if v > 5 && v <= 250 {
					return v
				}
			}
		}
	}
	switch hw {
	case "motorway":
		return 110
	case "trunk":
		return 90
	case "primary":
		return 70
	case "secondary":
		return 60
	case "tertiary":
		return 50
	case "residential", "unclassified":
		return 40
	case "living_street", "service":
		return 20
	default:
		return 45
	}
}

func parseOneway(tags map[string]string, hw string) int {
	ow := tags["oneway"]
	switch ow {
	case "yes", "true", "1":
		return 1
	case "-1", "reverse":
		return -1
	case "no", "false", "0":
		return 0
	}
	if hw == "motorway" || hw == "motorway_link" || tags["junction"] == "roundabout" {
		return 1
	}
	return 0
}

func placeImportance(place string) int16 {
	switch place {
	case "city":
		return 100
	case "town":
		return 90
	case "suburb", "borough", "quarter":
		return 80
	case "village":
		return 75
	case "hamlet", "neighbourhood", "locality":
		return 65
	default:
		return 0
	}
}

func normalizeSearchText(parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		folded := FoldPolish(p)
		if folded != "" {
			nonEmpty = append(nonEmpty, folded)
		}
	}
	return strings.Join(nonEmpty, " ")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func marshalTags(tags map[string]string) string {
	if len(tags) == 0 {
		return "{}"
	}
	b, err := json.Marshal(tags)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func centroidCoords(coords [][2]float64) (lon, lat float64) {
	if len(coords) == 0 {
		return 0, 0
	}
	var sumLon, sumLat float64
	for _, c := range coords {
		sumLon += c[0]
		sumLat += c[1]
	}
	n := float64(len(coords))
	return sumLon / n, sumLat / n
}

func lineStringWKT(coords [][2]float64) string {
	var sb strings.Builder
	sb.WriteString("LINESTRING(")
	for i, c := range coords {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(fmt.Sprintf("%.6f %.6f", c[0], c[1]))
	}
	sb.WriteString(")")
	return sb.String()
}

func haversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	la1 := lat1 * math.Pi / 180.0
	la2 := lat2 * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	return 2 * R * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

func polylineLengthMeters(coords [][2]float64) float64 {
	total := 0.0
	for i := 1; i < len(coords); i++ {
		total += haversineMeters(coords[i-1][1], coords[i-1][0], coords[i][1], coords[i][0])
	}
	return total
}
