package osm

import "fmt"

func runIndexPass1(pbfPath string, nodeStore *compactNodeStore) ([]RelationData, map[int64]struct{}, []turnRestriction, error) {
	var turns []turnRestriction
	var enforcementRelations []RelationData
	enforcementWayIDs := make(map[int64]struct{}, 256)
	var streamErr error

	err := ReadPBF(pbfPath, Callbacks{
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
			turns = append(turns, parseTurnRestriction(r)...)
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
		return nil, nil, nil, fmt.Errorf("błąd I przebiegu PBF: %w", err)
	}
	if streamErr != nil {
		return nil, nil, nil, fmt.Errorf("błąd indeksowania węzłów I przebiegu: %w", streamErr)
	}
	if err := nodeStore.FinalizeIDs(); err != nil {
		return nil, nil, nil, fmt.Errorf("finalizacja indeksu węzłów: %w", err)
	}
	return enforcementRelations, enforcementWayIDs, turns, nil
}
