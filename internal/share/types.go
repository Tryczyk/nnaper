package share

import (
	"math"
	"strings"
	"time"
)

const (
	MaxPrivacyZonesPerUser = 20
	MaxActiveSharesPerUser = 100
	MinZoneRadiusM         = 100
	MaxZoneRadiusM         = 5000
)

type PrivacyZone struct {
	ZoneID    string    `json:"zone_id"`
	Label     string    `json:"label"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	RadiusM   int       `json:"radius_m"`
	CreatedAt time.Time `json:"created_at"`
}

type SharedLink struct {
	ShareID   string         `json:"share_id"`
	ProfileID *string        `json:"profile_id,omitempty"`
	Scope     string         `json:"scope"`
	Label     string         `json:"label"`
	Params    map[string]any `json:"params"`
	ExpiresAt *time.Time     `json:"expires_at,omitempty"`
	RevokedAt *time.Time     `json:"revoked_at,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

type CreatePrivacyZoneReq struct {
	Label   string  `json:"label"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	RadiusM int     `json:"radius_m"`
}

type CreateShareReq struct {
	ProfileID string         `json:"profile_id"`
	Scope     string         `json:"scope"` // "day" | "trip" | "discovery"
	Label     string         `json:"label"`
	Params    map[string]any `json:"params"`
	TTLHours  int            `json:"ttl_hours"`
}

type ShareTrackPoint struct {
	Timestamp time.Time
	Lat       float64
	Lon       float64
}

type PublicSharePayload struct {
	Scope         string         `json:"scope"`
	Label         string         `json:"label"`
	CreatedAt     time.Time      `json:"created_at"`
	ExpiresAt     *time.Time     `json:"expires_at,omitempty"`
	Segments      [][][2]float64 `json:"segments,omitempty"`
	DistanceKM    float64        `json:"distance_km,omitempty"`
	DurationS     float64        `json:"duration_s,omitempty"`
	PointsCount   int            `json:"points_count,omitempty"`
	RedactedCount int            `json:"redacted_count,omitempty"`
	Truncated     bool           `json:"truncated,omitempty"`
	BBox          *[4]float64    `json:"bbox,omitempty"`
	Discovery     map[string]any `json:"discovery,omitempty"`
}

func isValidLonLat(lon, lat float64) bool {
	return !math.IsNaN(lon) && !math.IsNaN(lat) &&
		!math.IsInf(lon, 0) && !math.IsInf(lat, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func haversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const earthR = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthR * 2.0 * math.Atan2(math.Sqrt(a), math.Sqrt(1.0-a))
}

func ValidateCreatePrivacyZone(req CreatePrivacyZoneReq) (CreatePrivacyZoneReq, string) {
	req.Label = strings.TrimSpace(req.Label)
	if runes := []rune(req.Label); len(runes) > 80 {
		req.Label = string(runes[:80])
	}
	if req.Label == "" {
		return req, "Nazwa strefy prywatności jest wymagana."
	}
	if !isValidLonLat(req.Lon, req.Lat) || (req.Lon == 0 && req.Lat == 0) {
		return req, "Nieprawidłowe współrzędne strefy."
	}
	if req.RadiusM <= 0 {
		req.RadiusM = 500
	}
	if req.RadiusM < MinZoneRadiusM || req.RadiusM > MaxZoneRadiusM {
		return req, "Promień strefy musi mieścić się w zakresie 100..5000 m."
	}
	return req, ""
}

// FilterPointsOutsidePrivacyZones removes GPS points lying inside any privacy zone and splits
// tracks into disjoint segments across redacted areas so paths do not bridge across hidden zones.
func FilterPointsOutsidePrivacyZones(points []ShareTrackPoint, zones []PrivacyZone) (
	segments [][][2]float64,
	pointsCount int,
	redactedCount int,
	distKM float64,
	durS float64,
	bbox *[4]float64,
) {
	segments = make([][][2]float64, 0)
	var curSeg [][2]float64
	var prevVisible *ShareTrackPoint
	var minLon, minLat, maxLon, maxLat float64
	hasBBox := false

	flushSeg := func() {
		if len(curSeg) > 0 {
			segments = append(segments, curSeg)
			curSeg = nil
		}
	}

	for _, pt := range points {
		if !isValidLonLat(pt.Lon, pt.Lat) {
			continue
		}
		inside := false
		for _, z := range zones {
			if haversineMeters(pt.Lat, pt.Lon, z.Lat, z.Lon) <= float64(z.RadiusM) {
				inside = true
				break
			}
		}
		if inside {
			redactedCount++
			flushSeg()
			prevVisible = nil
			continue
		}

		if prevVisible != nil {
			gap := pt.Timestamp.Sub(prevVisible.Timestamp)
			if gap >= 15*time.Minute {
				flushSeg()
			} else {
				segM := haversineMeters(prevVisible.Lat, prevVisible.Lon, pt.Lat, pt.Lon)
				if segM <= 50000 {
					distKM += segM / 1000.0
				}
				if gap > 0 {
					durS += gap.Seconds()
				}
			}
		}

		lonR := math.Round(pt.Lon*100000) / 100000
		latR := math.Round(pt.Lat*100000) / 100000
		curSeg = append(curSeg, [2]float64{lonR, latR})
		pointsCount++
		if !hasBBox {
			minLon, maxLon, minLat, maxLat = lonR, lonR, latR, latR
			hasBBox = true
		} else {
			if lonR < minLon {
				minLon = lonR
			}
			if lonR > maxLon {
				maxLon = lonR
			}
			if latR < minLat {
				minLat = latR
			}
			if latR > maxLat {
				maxLat = latR
			}
		}
		ptCopy := pt
		prevVisible = &ptCopy
	}
	flushSeg()

	distKM = math.Round(distKM*100) / 100
	durS = math.Round(durS)
	if hasBBox {
		b := [4]float64{minLon, minLat, maxLon, maxLat}
		bbox = &b
	}
	return segments, pointsCount, redactedCount, distKM, durS, bbox
}
