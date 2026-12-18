package osm

import (
	"fmt"
	"strings"
)

func runIndexPass2Nodes(
	pbfPath string,
	nodeStore *compactNodeStore,
	nodeObstacleFlags map[int64]uint8,
	stager *osmBatchStager,
) error {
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
	return nil
}
