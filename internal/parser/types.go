package parser

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// NewUUID generates a random RFC 4122 UUID v4 string.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		binary.BigEndian.PutUint64(b[0:8], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint64(b[8:16], uint64(time.Now().UnixNano()^0x55aa55aa))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// IsValidLatLon reports whether lat/lon are finite WGS84 coordinates.
func IsValidLatLon(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsInf(lat, 0) &&
		!math.IsNaN(lon) && !math.IsInf(lon, 0) &&
		lat >= -90.0 && lat <= 90.0 &&
		lon >= -180.0 && lon <= 180.0
}

// Point represents a WGS84 geographic coordinate.
type Point struct {
	Lon float64
	Lat float64
}

func (p Point) WKT() string {
	return fmt.Sprintf("SRID=4326;POINT(%.6f %.6f)", p.Lon, p.Lat)
}

func (p Point) CacheKey() string {
	return fmt.Sprintf("%d:%d",
		int64(math.Round(p.Lon*100000)),
		int64(math.Round(p.Lat*100000)),
	)
}

// SatelliteData represents a single GNSS satellite observation.
type SatelliteData struct {
	PRN       int16 `json:"prn"`
	Elevation int16 `json:"elevation"`
	Azimuth   int16 `json:"azimuth"`
}

// NMEAFilterOptions defines telemetry quality filters for NMEA parsing.
type NMEAFilterOptions struct {
	EnableFixQuality bool    `json:"enable_fix_quality"`
	MinFixQuality    int     `json:"min_fix_quality"`
	EnableSatellites bool    `json:"enable_satellites"`
	MinSatellites    int     `json:"min_satellites"`
	EnableHDOP       bool    `json:"enable_hdop"`
	MaxHDOP          float64 `json:"max_hdop"`
	EnablePDOP       bool    `json:"enable_pdop"`
	MaxPDOP          float64 `json:"max_pdop"`
	EnableAltitude   bool    `json:"enable_altitude"`
	MinAltitude      float64 `json:"min_altitude"`
	MaxAltitude      float64 `json:"max_altitude"`
	EnableMaxSpeed   bool    `json:"enable_max_speed"`
	MaxSpeedKmh      float64 `json:"max_speed_kmh"`
	RequireValidRMC  bool    `json:"require_valid_rmc"`
	VerifyChecksum   bool    `json:"verify_checksum"`
}

// DefaultNMEAFilterOptions returns recommended automotive/general GPS filter defaults.
func DefaultNMEAFilterOptions() NMEAFilterOptions {
	return NMEAFilterOptions{
		EnableFixQuality: true,
		MinFixQuality:    1,
		EnableSatellites: true,
		MinSatellites:    4,
		EnableHDOP:       true,
		MaxHDOP:          5.0,
		EnablePDOP:       true,
		MaxPDOP:          6.0,
		EnableAltitude:   true,
		MinAltitude:      -50.0,
		MaxAltitude:      5000.0,
		EnableMaxSpeed:   true,
		MaxSpeedKmh:      250.0,
		RequireValidRMC:  true,
		VerifyChecksum:   false,
	}
}

// Epoch represents a parsed GPS telemetry point.
type Epoch struct {
	ID            string
	ProfileID     string
	Timestamp     *time.Time
	Lat           float64
	Lon           float64
	GeomWKT       string
	GeomSnapped   string
	GeomLine      string
	SpeedKmh      float64
	AltitudeM     *float64
	HDOP          *float64
	NumSatellites *int16
	FixQuality    *int16
	GX            *float64
	GY            *float64
	GZ            *float64
	Satellites    []SatelliteData
}

// ProgressEvent represents progress updates reported to the parser UI.
type ProgressEvent struct {
	Type           string  `json:"type"`
	Stage          string  `json:"stage"`
	Percent        int     `json:"percent"`
	Lines          int64   `json:"lines"`
	Epochs         int64   `json:"epochs"`
	Satellites     int64   `json:"satellites"`
	ProcessedBytes int64   `json:"processed_bytes"`
	TotalBytes     int64   `json:"total_bytes"`
	ETASec         int64   `json:"eta_seconds"`
	ETAStr         string  `json:"eta_str"`
	SpeedMbS       float64 `json:"speed_mb_s"`
	Message        string  `json:"message"`
	Filename       string  `json:"filename"`
	Error          string  `json:"error,omitempty"`
}

// HaversineMeters calculates great-circle distance in meters between two WGS84 points.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371000.0
	dLat := (lat2 - lat1) * (math.Pi / 180.0)
	dLon := (lon2 - lon1) * (math.Pi / 180.0)
	lat1Rad := lat1 * (math.Pi / 180.0)
	lat2Rad := lat2 * (math.Pi / 180.0)

	a := math.Sin(dLat/2.0)*math.Sin(dLat/2.0) +
		math.Cos(lat1Rad)*math.Cos(lat2Rad)*math.Sin(dLon/2.0)*math.Sin(dLon/2.0)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	c := 2.0 * math.Atan2(math.Sqrt(a), math.Sqrt(1.0-a))
	return r * c
}
