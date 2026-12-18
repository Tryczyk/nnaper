package osm

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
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

	log.Printf("[OSM INDEXER] Rozpoczynanie strumieniowego indeksowania pliku %s (%.1f MB) do PostGIS...", fileName, float64(fileSize)/(1024*1024))
	startTime := time.Now()

	// Krok 1: Skanowanie dróg i relacji — rejestrujemy potrzebne ID węzłów w kompaktowym indeksie (bez trzymania dróg w RAM)
	nodeStore := newCompactNodeStore(defaultNodeStoreChunkLimit)
	defer nodeStore.Close()

	nodeObstacleFlags := make(map[int64]uint8, 64_000)
	var enforcementRelations []RelationData
	enforcementWayIDs := make(map[int64]struct{}, 256)
	var streamErr error

	err = ReadPBF(pbfPath, Callbacks{
		OnWay: func(w WayData) {
			if streamErr != nil || len(w.NodeIDs) < 2 || len(w.Tags) == 0 {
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
					degInc := uint8(2)
					if i == 0 || i == lastIdx {
						degInc = 1
					}
					if err := nodeStore.Add(nid, 1, degInc); err != nil {
						streamErr = err
						return
					}
				}
			} else {
				limit := len(w.NodeIDs)
				if !isInfraWay && limit > 8 {
					limit = 8
				}
				for i := 0; i < limit; i++ {
					if err := nodeStore.Add(w.NodeIDs[i], 0, 0); err != nil {
						streamErr = err
						return
					}
				}
			}
		},
		OnRelation: func(r RelationData) {
			if streamErr != nil || len(r.Tags) == 0 {
				return
			}
			enf := r.Tags["enforcement"]
			if enf == "average_speed" || enf == "maxspeed" || enf == "traffic_signals" || r.Tags["highway"] == "speed_camera" {
				enforcementRelations = append(enforcementRelations, r)
				for _, m := range r.Members {
					if m.Type == 0 {
						if err := nodeStore.Add(m.ID, 0, 0); err != nil {
							streamErr = err
							return
						}
					} else if m.Type == 1 && enf == "average_speed" {
						enforcementWayIDs[m.ID] = struct{}{}
					}
				}
			}
		},
	})
	if err != nil {
		return fmt.Errorf("błąd I przebiegu PBF: %w", err)
	}
	if streamErr != nil {
		return fmt.Errorf("błąd indeksowania węzłów I przebiegu: %w", streamErr)
	}
	if err := nodeStore.FinalizeIDs(); err != nil {
		return fmt.Errorf("finalizacja indeksu węzłów: %w", err)
	}
	log.Printf("[OSM INDEXER] Przebieg 1/3 zakończony (%d unikalnych węzłów, %d relacji enforcement) w %v.",
		nodeStore.Len(), len(enforcementRelations), time.Since(startTime).Round(time.Millisecond))

	var infraCnt, poiCnt, addrCnt, edgeCnt int64
	err = runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			SET LOCAL synchronous_commit = off;
			SET LOCAL work_mem = '64MB';
			SET LOCAL maintenance_work_mem = '256MB';
			TRUNCATE TABLE osm_infrastructure, osm_pois, osm_addresses, osm_road_edges,
			               osm_road_edge_admin, osm_streets, osm_admin_units, profile_road_coverage, user_road_coverage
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
		if _, err := tx.Exec(ctx, `
			UPDATE user_discovery_sync
			SET is_dirty = TRUE, sync_version = sync_version + 1;
		`); err != nil {
			return fmt.Errorf("błąd resetowania user_discovery_sync: %w", err)
		}

		stager, err := newOSMBatchStager(ctx, tx)
		if err != nil {
			return err
		}

		// Krok 2: Skanowanie węzłów — uzupełniamy współrzędne i strumieniowo zapisujemy punktowe POI, adresy i infrastrukturę
		var pass2Err error
		if err := ReadPBF(pbfPath, Callbacks{
			OnNode: func(n NodeData) {
				if pass2Err != nil {
					return
				}
				nodeStore.SetCoord(n.ID, n.Lat, n.Lon)
				if len(n.Tags) == 0 {
					return
				}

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
					if err := stager.addInfra(infraRecord{
						osmID:    n.ID,
						osmType:  "node",
						category: cat,
						subtype:  sub,
						name:     firstNonEmpty(n.Tags["name"], n.Tags["description"], n.Tags["direction"]),
						maxspeed: n.Tags["maxspeed"],
						tagsJSON: marshalTags(n.Tags),
						wkt:      fmt.Sprintf("POINT(%.6f %.6f)", n.Lon, n.Lat),
					}); err != nil {
						pass2Err = err
						return
					}
				}

				if cat, sub := classifyPOI(n.Tags); cat != "" {
					rec := buildPOIRecord(n.ID, "node", cat, sub, n.Lat, n.Lon, n.Tags)
					if err := stager.addPOI(rec); err != nil {
						pass2Err = err
						return
					}
					if rec.name != "" {
						if err := stager.addAddr(buildAddressFromPOI(rec)); err != nil {
							pass2Err = err
							return
						}
					}
				}

				if place := n.Tags["place"]; place != "" && n.Tags["name"] != "" {
					imp := placeImportance(place)
					if imp > 0 {
						city := firstNonEmpty(n.Tags["addr:city"], n.Tags["name"])
						if err := stager.addAddr(addressRecord{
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
						}); err != nil {
							pass2Err = err
							return
						}
					}
				} else if hn := n.Tags["addr:housenumber"]; hn != "" {
					street := firstNonEmpty(n.Tags["addr:street"], n.Tags["addr:place"])
					city := firstNonEmpty(n.Tags["addr:city"], n.Tags["addr:village"], n.Tags["addr:town"])
					if street != "" || city != "" {
						displayName := strings.TrimSpace(street + " " + hn)
						if err := stager.addAddr(addressRecord{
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
						}); err != nil {
							pass2Err = err
							return
						}
					}
				}
			},
		}); err != nil {
			return fmt.Errorf("błąd II przebiegu PBF: %w", err)
		}
		if pass2Err != nil {
			return pass2Err
		}
		log.Printf("[OSM INDEXER] Przebieg 2/3 (węzły) zakończony w %v.", time.Since(startTime).Round(time.Millisecond))

		// Krok 3: Strumieniowe przetwarzanie dróg, budynków i odcinkowych pomiarów prędkości
		seenStreetCity := make(map[[2]uint64]struct{}, 50_000)
		enforcementWayCoords := make(map[int64][][2]float64, len(enforcementWayIDs))
		var pass3Err error

		if err := ReadPBF(pbfPath, Callbacks{
			OnWay: func(w WayData) {
				if pass3Err != nil || len(w.NodeIDs) < 2 || len(w.Tags) == 0 {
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

				coords := make([][2]float64, 0, len(w.NodeIDs))
				validNodeIDs := make([]int64, 0, len(w.NodeIDs))
				for _, nid := range w.NodeIDs {
					if lat, lon, ok := nodeStore.Get(nid); ok {
						coords = append(coords, [2]float64{lon, lat})
						validNodeIDs = append(validNodeIDs, nid)
					}
				}
				if len(coords) == 0 {
					return
				}

				if _, needEnf := enforcementWayIDs[w.ID]; needEnf {
					enforcementWayCoords[w.ID] = append([][2]float64(nil), coords...)
				}

				cLon, cLat := centroidCoords(coords)

				if isPOI {
					rec := buildPOIRecord(w.ID, "way", poiCat, "", cLat, cLon, w.Tags)
					_, sub := classifyPOI(w.Tags)
					rec.subclass = sub
					if err := stager.addPOI(rec); err != nil {
						pass3Err = err
						return
					}
					if rec.name != "" {
						if err := stager.addAddr(buildAddressFromPOI(rec)); err != nil {
							pass3Err = err
							return
						}
					}
				}

				if hn := w.Tags["addr:housenumber"]; hn != "" {
					street := firstNonEmpty(w.Tags["addr:street"], w.Tags["addr:place"])
					city := firstNonEmpty(w.Tags["addr:city"], w.Tags["addr:village"], w.Tags["addr:town"])
					if street != "" || city != "" {
						if err := stager.addAddr(addressRecord{
							osmID:      w.ID,
							osmType:    "way",
							placeType:  "house",
							name:       strings.TrimSpace(street + " " + hn),
							street:     street,
							housenum:   hn,
							city:       city,
							postcode:   w.Tags["addr:postcode"],
							searchText: normalizeSearchText(street, hn, city, w.Tags["addr:postcode"], w.Tags["name"]),
							importance: 30,
							lat:        cLat,
							lon:        cLon,
						}); err != nil {
							pass3Err = err
							return
						}
					}
				}

				if w.Tags["enforcement"] == "average_speed" && len(coords) >= 2 {
					if err := stager.addInfra(infraRecord{
						osmID:    w.ID,
						osmType:  "way",
						category: "average_speed",
						subtype:  "section",
						name:     firstNonEmpty(w.Tags["name"], w.Tags["ref"], "Odcinkowy pomiar prędkości"),
						maxspeed: w.Tags["maxspeed"],
						tagsJSON: marshalTags(w.Tags),
						wkt:      lineStringWKT(coords),
					}); err != nil {
						pass3Err = err
						return
					}
				} else if tc := w.Tags["traffic_calming"]; tc != "" && tc != "no" {
					if err := stager.addInfra(infraRecord{
						osmID:    w.ID,
						osmType:  "way",
						category: "speed_bump",
						subtype:  tc,
						name:     w.Tags["name"],
						maxspeed: w.Tags["maxspeed"],
						tagsJSON: marshalTags(w.Tags),
						wkt:      fmt.Sprintf("POINT(%.6f %.6f)", cLon, cLat),
					}); err != nil {
						pass3Err = err
						return
					}
				}

				if isNamedStreet {
					city := firstNonEmpty(w.Tags["addr:city"], w.Tags["is_in:city"], "")
					var dedupKey string
					if city != "" {
						dedupKey = FoldPolish(w.Tags["name"]) + "|" + FoldPolish(city)
					} else {
						dedupKey = fmt.Sprintf("%s|@%d,%d", FoldPolish(w.Tags["name"]), int(math.Floor(cLat*20.0)), int(math.Floor(cLon*20.0)))
					}
					keyHash := fnv128a(dedupKey)
					if _, exists := seenStreetCity[keyHash]; !exists {
						seenStreetCity[keyHash] = struct{}{}
						if err := stager.addAddr(addressRecord{
							osmID:      w.ID,
							osmType:    "way",
							placeType:  "street",
							name:       w.Tags["name"],
							street:     w.Tags["name"],
							city:       city,
							postcode:   w.Tags["addr:postcode"],
							searchText: normalizeSearchText(w.Tags["name"], city, w.Tags["addr:postcode"]),
							importance: 50,
							lat:        cLat,
							lon:        cLon,
						}); err != nil {
							pass3Err = err
							return
						}
					}
				}

				if !isDrivable || len(coords) < 2 {
					return
				}

				speedKMH := parseRoadSpeed(hw, w.Tags["maxspeed"])
				oneway := parseOneway(w.Tags, hw)
				isRoundabout := w.Tags["junction"] == "roundabout" || w.Tags["junction"] == "circular"

				segStart := 0
				for i := 1; i < len(validNodeIDs); i++ {
					isEnd := i == len(validNodeIDs)-1
					isSplit := nodeStore.Occ(validNodeIDs[i]) > 1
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
					isInter := nodeStore.Deg(segNodes[0]) >= 3 || nodeStore.Deg(segNodes[len(segNodes)-1]) >= 3

					edgeOneway := int16(0)
					if oneway != 0 || isRoundabout {
						edgeOneway = 1
					}

					if err := stager.addEdge(roadEdgeRecord{
						osmWayID:       w.ID,
						sourceNode:     segNodes[0],
						targetNode:     segNodes[len(segNodes)-1],
						oneway:         edgeOneway,
						highway:        hw,
						name:           w.Tags["name"],
						roadRef:        combineRoadRefs(w.Tags["ref"], w.Tags["int_ref"]),
						lengthM:        lengthM,
						speedKMH:       speedKMH,
						durationS:      durationS,
						isRoundabout:   isRoundabout,
						speedBumps:     bumps,
						crossings:      crossings,
						trafficSignals: signals,
						isIntersection: isInter,
						wkt:            lineStringWKT(segCoords),
					}); err != nil {
						pass3Err = err
						return
					}
				}
			},
		}); err != nil {
			return fmt.Errorf("błąd III przebiegu PBF: %w", err)
		}
		if pass3Err != nil {
			return pass3Err
		}

		// Krok 4: Relacje enforcement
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
					wayCoords, ok := enforcementWayCoords[m.ID]
					if !ok || len(wayCoords) < 2 {
						continue
					}
					seenAvgSpeedWay[m.ID] = true
					addedWay = true
					if err := stager.addInfra(infraRecord{
						osmID:    m.ID,
						osmType:  "way",
						category: "average_speed",
						subtype:  "section",
						name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości"),
						maxspeed: r.Tags["maxspeed"],
						tagsJSON: marshalTags(relTags),
						wkt:      lineStringWKT(wayCoords),
					}); err != nil {
						return err
					}
				}

				var fromCoords, toCoords, devCoords [][2]float64
				for _, m := range r.Members {
					if m.Type != 0 {
						continue
					}
					lat, lon, ok := nodeStore.Get(m.ID)
					if !ok {
						continue
					}
					pt := [2]float64{lon, lat}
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
						if err := stager.addInfra(infraRecord{
							osmID:    r.ID,
							osmType:  "relation",
							category: "average_speed",
							subtype:  "section",
							name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości"),
							maxspeed: r.Tags["maxspeed"],
							tagsJSON: marshalTags(relTags),
							wkt:      lineStringWKT(linePts),
						}); err != nil {
							return err
						}
					} else if len(devCoords) == 1 {
						if err := stager.addInfra(infraRecord{
							osmID:    r.ID,
							osmType:  "relation",
							category: "average_speed_point",
							subtype:  "camera",
							name:     firstNonEmpty(relName, "Odcinkowy pomiar prędkości (bramka)"),
							maxspeed: r.Tags["maxspeed"],
							tagsJSON: marshalTags(relTags),
							wkt:      fmt.Sprintf("POINT(%.6f %.6f)", devCoords[0][0], devCoords[0][1]),
						}); err != nil {
							return err
						}
					}
				}

			case enf == "traffic_signals":
				for _, m := range r.Members {
					if m.Type != 0 {
						continue
					}
					if m.Role != "device" && m.Role != "" && m.Role != "force" && m.Role != "from" {
						continue
					}
					if seenRedLightNode[m.ID] {
						continue
					}
					if lat, lon, ok := nodeStore.Get(m.ID); ok {
						seenRedLightNode[m.ID] = true
						if err := stager.addInfra(infraRecord{
							osmID:    m.ID,
							osmType:  "node",
							category: "red_light",
							subtype:  "traffic_signals",
							name:     firstNonEmpty(relName, "Kamera RedLight (czerwone światło)"),
							maxspeed: r.Tags["maxspeed"],
							tagsJSON: marshalTags(relTags),
							wkt:      fmt.Sprintf("POINT(%.6f %.6f)", lon, lat),
						}); err != nil {
							return err
						}
						if m.Role == "device" {
							break
						}
					}
				}

			case enf == "maxspeed" || r.Tags["highway"] == "speed_camera":
				for _, m := range r.Members {
					if m.Type == 0 && (m.Role == "device" || m.Role == "" || m.Role == "force" || m.Role == "from") {
						if nodeObstacleFlags[m.ID]&nodeFlagCamera != 0 {
							continue
						}
						if lat, lon, ok := nodeStore.Get(m.ID); ok {
							nodeObstacleFlags[m.ID] |= nodeFlagCamera
							if err := stager.addInfra(infraRecord{
								osmID:    m.ID,
								osmType:  "node",
								category: "speed_camera",
								subtype:  "maxspeed",
								name:     firstNonEmpty(relName, "Fotoradar"),
								maxspeed: r.Tags["maxspeed"],
								tagsJSON: marshalTags(relTags),
								wkt:      fmt.Sprintf("POINT(%.6f %.6f)", lon, lat),
							}); err != nil {
								return err
							}
							if m.Role == "device" {
								break
							}
						}
					}
				}
			}
		}

		if err := stager.flushAll(); err != nil {
			return err
		}
		infraCnt, poiCnt, addrCnt, edgeCnt = stager.infraCnt, stager.poiCnt, stager.addrCnt, stager.edgeCnt

		// Zwolnienie pamięci po indeksowaniu przed ciężką deduplikacją/granicami
		nodeStore.Close()
		nodeObstacleFlags = nil
		seenStreetCity = nil
		enforcementWayCoords = nil
		enforcementWayIDs = nil
		enforcementRelations = nil
		runtime.GC()

		if err := postProcessIndexedInfraTx(ctx, tx); err != nil {
			return err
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
	if err != nil {
		return err
	}

	log.Printf("[OSM INDEXER] Przebieg 3/3 + zapis DB zakończone w %v (infra=%d, poi=%d, adresy=%d, krawędzie=%d).",
		time.Since(startTime).Round(time.Millisecond), infraCnt, poiCnt, addrCnt, edgeCnt)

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
		infraCnt, poiCnt, addrCnt, edgeCnt)
	return nil
}

func fnv128a(s string) [2]uint64 {
	h := fnv.New128a()
	_, _ = h.Write([]byte(s))
	var sum [16]byte
	h.Sum(sum[:0])
	lo := uint64(sum[0]) | uint64(sum[1])<<8 | uint64(sum[2])<<16 | uint64(sum[3])<<24 |
		uint64(sum[4])<<32 | uint64(sum[5])<<40 | uint64(sum[6])<<48 | uint64(sum[7])<<56
	hi := uint64(sum[8]) | uint64(sum[9])<<8 | uint64(sum[10])<<16 | uint64(sum[11])<<24 |
		uint64(sum[12])<<32 | uint64(sum[13])<<40 | uint64(sum[14])<<48 | uint64(sum[15])<<56
	return [2]uint64{lo, hi}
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
