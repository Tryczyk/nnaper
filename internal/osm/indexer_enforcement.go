package osm

import "fmt"

func processEnforcementRelations(
	enforcementRelations []RelationData,
	enforcementWayCoords map[int64][][2]float64,
	nodeStore *compactNodeStore,
	nodeObstacleFlags map[int64]uint8,
	stager *osmBatchStager,
) error {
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
	return nil
}
