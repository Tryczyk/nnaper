package live

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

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
		// Auto-load urban city feeds across regional and nationwide viewports (<= 12.0 deg);
		// rail & nationwide coach/PKS feeds load at any viewport zoom.
		if sp.Kind == "urban" && span > 12.0 && (operatorFilter == "" || operatorFilter == "all") {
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
