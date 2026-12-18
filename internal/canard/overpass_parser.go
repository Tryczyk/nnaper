package canard

import (
	"encoding/json"
	"fmt"
)

type overpassResponse struct {
	Elements []overpassElement `json:"elements"`
}

type overpassElement struct {
	Type     string            `json:"type"`
	ID       int64             `json:"id"`
	Lat      float64           `json:"lat"`
	Lon      float64           `json:"lon"`
	Tags     map[string]string `json:"tags"`
	Geometry []overpassCoord   `json:"geometry"`
	Members  []overpassMember  `json:"members"`
}

type overpassCoord struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type overpassMember struct {
	Type     string          `json:"type"`
	Ref      int64           `json:"ref"`
	Role     string          `json:"role"`
	Lat      float64         `json:"lat"`
	Lon      float64         `json:"lon"`
	Geometry []overpassCoord `json:"geometry"`
}

// ParseOverpassEnforcementJSON converts Overpass JSON (`out body geom;`) into deduplicated DeviceRecords.
func ParseOverpassEnforcementJSON(raw []byte) ([]DeviceRecord, error) {
	var parsed overpassResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parsowanie Overpass JSON: %w", err)
	}

	out := make([]DeviceRecord, 0, len(parsed.Elements))
	seen := make(map[string]bool, len(parsed.Elements))
	addRec := func(r DeviceRecord) {
		if r.ExternalID == "" || r.WKT == "" || seen[r.ExternalID] {
			return
		}
		seen[r.ExternalID] = true
		out = append(out, r)
	}

	for _, el := range parsed.Elements {
		tags := el.Tags
		if len(tags) == 0 {
			continue
		}
		tagsBytes, _ := json.Marshal(tags)
		tagsStr := string(tagsBytes)
		enf := tags["enforcement"]
		roadRef := firstNonEmpty(tags["ref"], tags["road_ref"], tags["addr:street"])
		locality := firstNonEmpty(tags["addr:city"], tags["is_in:city"], tags["addr:place"])
		model := firstNonEmpty(tags["device:model"], tags["camera:type"], tags["operator"])
		dir := tags["direction"]
		canardRef := firstNonEmpty(tags["ref:canard"], tags["ref:gitd"])
		maxspeed := tags["maxspeed"]

		switch el.Type {
		case "node":
			if !validCoord(el.Lat, el.Lon) {
				continue
			}
			cat, sub, defName := classifyEnforcementTags(tags)
			if cat == "" {
				continue
			}
			addRec(DeviceRecord{
				ExternalID:  fmt.Sprintf("osm:node:%d", el.ID),
				Source:      "overpass",
				Category:    cat,
				Subtype:     sub,
				Name:        firstNonEmpty(tags["name"], tags["description"], defName),
				Locality:    locality,
				RoadRef:     roadRef,
				Maxspeed:    maxspeed,
				DeviceModel: model,
				Direction:   dir,
				CanardRef:   canardRef,
				TagsJSON:    tagsStr,
				WKT:         pointWKT(el.Lon, el.Lat),
			})

		case "way":
			if enf != "average_speed" || len(el.Geometry) < 2 {
				continue
			}
			coords := coordsFromOverpass(el.Geometry)
			if len(coords) < 2 {
				continue
			}
			name := firstNonEmpty(tags["name"], tags["description"], "Odcinkowy pomiar prędkości")
			addRec(DeviceRecord{
				ExternalID:  fmt.Sprintf("osm:way:%d", el.ID),
				Source:      "overpass",
				Category:    "average_speed",
				Subtype:     "section",
				Name:        name,
				Locality:    locality,
				RoadRef:     roadRef,
				Maxspeed:    maxspeed,
				DeviceModel: model,
				Direction:   dir,
				CanardRef:   canardRef,
				TagsJSON:    tagsStr,
				WKT:         lineWKT(coords),
			})
			addOPPGates(addRec, fmt.Sprintf("osm:way:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, coords[0], coords[len(coords)-1])

		case "relation":
			switch enf {
			case "average_speed":
				name := firstNonEmpty(tags["name"], tags["description"], "Odcinkowy pomiar prędkości")
				var waySegments [][][2]float64
				var fromPts, toPts, devPts [][2]float64

				for _, m := range el.Members {
					if m.Type == "way" && len(m.Geometry) >= 2 {
						c := coordsFromOverpass(m.Geometry)
						if len(c) >= 2 {
							waySegments = append(waySegments, c)
						}
					} else if m.Type == "node" && validCoord(m.Lat, m.Lon) {
						pt := [2]float64{m.Lon, m.Lat}
						switch m.Role {
						case "from":
							fromPts = append(fromPts, pt)
						case "to":
							toPts = append(toPts, pt)
						case "device", "force", "":
							devPts = append(devPts, pt)
						}
					}
				}

				if len(waySegments) > 0 {
					for idx, seg := range waySegments {
						addRec(DeviceRecord{
							ExternalID:  fmt.Sprintf("osm:rel:%d:w%d", el.ID, idx),
							Source:      "overpass",
							Category:    "average_speed",
							Subtype:     "section",
							Name:        name,
							Locality:    locality,
							RoadRef:     roadRef,
							Maxspeed:    maxspeed,
							DeviceModel: model,
							Direction:   dir,
							CanardRef:   canardRef,
							TagsJSON:    tagsStr,
							WKT:         lineWKT(seg),
						})
					}
					firstSeg := waySegments[0]
					lastSeg := waySegments[len(waySegments)-1]
					startPt := firstSeg[0]
					endPt := lastSeg[len(lastSeg)-1]
					if len(fromPts) > 0 {
						startPt = fromPts[0]
					}
					if len(toPts) > 0 {
						endPt = toPts[len(toPts)-1]
					}
					addOPPGates(addRec, fmt.Sprintf("osm:rel:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, startPt, endPt)
				} else {
					var startPt, endPt [2]float64
					hasPair := false
					switch {
					case len(fromPts) > 0 && len(toPts) > 0:
						startPt, endPt, hasPair = fromPts[0], toPts[len(toPts)-1], true
					case len(devPts) >= 2:
						startPt, endPt, hasPair = devPts[0], devPts[len(devPts)-1], true
					case len(fromPts) > 0 && len(devPts) > 0:
						startPt, endPt, hasPair = fromPts[0], devPts[0], true
					case len(toPts) > 0 && len(devPts) > 0:
						startPt, endPt, hasPair = devPts[0], toPts[0], true
					}
					if hasPair {
						// Node-only OPP relation (no road way members): emit only the verified start/end
						// camera gate markers rather than an invented straight line cutting across fields.
						addOPPGates(addRec, fmt.Sprintf("osm:rel:%d", el.ID), name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr, startPt, endPt)
					} else if len(devPts) == 1 {
						addRec(DeviceRecord{
							ExternalID:  fmt.Sprintf("osm:rel:%d:gate", el.ID),
							Source:      "overpass",
							Category:    "average_speed_point",
							Subtype:     "camera",
							Name:        name,
							Locality:    locality,
							RoadRef:     roadRef,
							Maxspeed:    maxspeed,
							DeviceModel: model,
							Direction:   dir,
							CanardRef:   canardRef,
							TagsJSON:    tagsStr,
							WKT:         pointWKT(devPts[0][0], devPts[0][1]),
						})
					}
				}

			case "traffic_signals":
				name := firstNonEmpty(tags["name"], tags["description"], "Kamera RedLight (czerwone światło)")
				if pt, ok := pickRelationPoint(el.Members); ok {
					addRec(DeviceRecord{
						ExternalID:  fmt.Sprintf("osm:rel:%d", el.ID),
						Source:      "overpass",
						Category:    "red_light",
						Subtype:     "traffic_signals",
						Name:        name,
						Locality:    locality,
						RoadRef:     roadRef,
						Maxspeed:    maxspeed,
						DeviceModel: model,
						Direction:   dir,
						CanardRef:   canardRef,
						TagsJSON:    tagsStr,
						WKT:         pointWKT(pt[0], pt[1]),
					})
				}

			case "maxspeed":
				name := firstNonEmpty(tags["name"], tags["description"], "Fotoradar")
				if pt, ok := pickRelationPoint(el.Members); ok {
					addRec(DeviceRecord{
						ExternalID:  fmt.Sprintf("osm:rel:%d", el.ID),
						Source:      "overpass",
						Category:    "speed_camera",
						Subtype:     "maxspeed",
						Name:        name,
						Locality:    locality,
						RoadRef:     roadRef,
						Maxspeed:    maxspeed,
						DeviceModel: model,
						Direction:   dir,
						CanardRef:   canardRef,
						TagsJSON:    tagsStr,
						WKT:         pointWKT(pt[0], pt[1]),
					})
				}
			}
		}
	}

	return out, nil
}

func classifyEnforcementTags(tags map[string]string) (cat, sub, defName string) {
	enf := tags["enforcement"]
	switch enf {
	case "traffic_signals":
		return "red_light", "traffic_signals", "Kamera RedLight (czerwone światło)"
	case "average_speed":
		return "average_speed_point", "camera", "Odcinkowy pomiar prędkości (bramka)"
	case "maxspeed":
		return "speed_camera", "maxspeed", "Fotoradar"
	}
	if tags["highway"] == "speed_camera" {
		return "speed_camera", "maxspeed", "Fotoradar"
	}
	return "", "", ""
}

func pickRelationPoint(members []overpassMember) ([2]float64, bool) {
	for _, prefRole := range []string{"device", "force", "from", ""} {
		for _, m := range members {
			if m.Type == "node" && m.Role == prefRole && validCoord(m.Lat, m.Lon) {
				return [2]float64{m.Lon, m.Lat}, true
			}
		}
	}
	return [2]float64{}, false
}

func addOPPGates(
	add func(DeviceRecord),
	baseID, name, locality, roadRef, maxspeed, model, dir, canardRef, tagsStr string,
	startPt, endPt [2]float64,
) {
	add(DeviceRecord{
		ExternalID:  baseID + ":start",
		Source:      "overpass",
		Category:    "average_speed_point",
		Subtype:     "start",
		Name:        "Początek OPP (" + name + ")",
		Locality:    locality,
		RoadRef:     roadRef,
		Maxspeed:    maxspeed,
		DeviceModel: model,
		Direction:   dir,
		CanardRef:   canardRef,
		TagsJSON:    tagsStr,
		WKT:         pointWKT(startPt[0], startPt[1]),
	})
	add(DeviceRecord{
		ExternalID:  baseID + ":end",
		Source:      "overpass",
		Category:    "average_speed_point",
		Subtype:     "end",
		Name:        "Koniec OPP (" + name + ")",
		Locality:    locality,
		RoadRef:     roadRef,
		Maxspeed:    maxspeed,
		DeviceModel: model,
		Direction:   dir,
		CanardRef:   canardRef,
		TagsJSON:    tagsStr,
		WKT:         pointWKT(endPt[0], endPt[1]),
	})
}
