package live

import (
	"archive/zip"
	"encoding/csv"
	"sort"
	"strconv"
	"strings"
)

func loadGTFSScheduleAndShapes(
	zr *zip.Reader,
	spec gtfsFeedSpec,
	acceptAllServices bool,
	activeServices map[string]bool,
	stops []gtfsStop,
	stopByID map[string]int32,
	routes []gtfsRoute,
	routeByID map[string]int32,
) ([]gtfsTrip, map[string]int32, map[int32][]gtfsDepRef, [][]gtfsShapePt) {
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

	return trips, tripByID, stopDeps, shapes
}
