package osm

import (
	"fmt"
	"math"
	"strings"
)

func runIndexPass3Ways(
	pbfPath string,
	nodeStore *compactNodeStore,
	nodeObstacleFlags map[int64]uint8,
	enforcementWayIDs map[int64]struct{},
	stager *osmBatchStager,
) (map[int64][][2]float64, error) {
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
			accessRestricted := IsRestrictedRoadAccess(w.Tags)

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
					osmWayID:         w.ID,
					sourceNode:       segNodes[0],
					targetNode:       segNodes[len(segNodes)-1],
					oneway:           edgeOneway,
					highway:          hw,
					name:             w.Tags["name"],
					roadRef:          combineRoadRefs(w.Tags["ref"], w.Tags["int_ref"]),
					lengthM:          lengthM,
					speedKMH:         speedKMH,
					durationS:        durationS,
					isRoundabout:     isRoundabout,
					speedBumps:       bumps,
					crossings:        crossings,
					trafficSignals:   signals,
					isIntersection:   isInter,
					accessRestricted: accessRestricted,
					wkt:              lineStringWKT(segCoords),
				}); err != nil {
					pass3Err = err
					return
				}
			}
		},
	}); err != nil {
		return nil, fmt.Errorf("błąd III przebiegu PBF: %w", err)
	}
	if pass3Err != nil {
		return nil, pass3Err
	}
	return enforcementWayCoords, nil
}
