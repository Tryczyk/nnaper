package osm

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
)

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
