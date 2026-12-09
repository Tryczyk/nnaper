package parser

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// VerifyNMEAChecksum validates the standard XOR checksum (*XX) on a raw NMEA sentence starting with '$'.
func VerifyNMEAChecksum(rawLine string) bool {
	if !strings.HasPrefix(rawLine, "$") {
		return false
	}
	starIdx := strings.IndexByte(rawLine, '*')
	if starIdx < 1 || starIdx+3 > len(rawLine) {
		return false
	}
	expected, err := strconv.ParseUint(rawLine[starIdx+1:starIdx+3], 16, 8)
	if err != nil {
		return false
	}
	var sum byte
	for i := 1; i < starIdx; i++ {
		sum ^= rawLine[i]
	}
	return sum == byte(expected)
}

// DDMToDD converts NMEA degrees+decimal-minutes (e.g. "5421.1234", "N") to decimal degrees.
func DDMToDD(ddmStr, dir string) (float64, bool) {
	ddmStr = strings.TrimSpace(ddmStr)
	if len(ddmStr) < 4 {
		return 0, false
	}

	val, err := strconv.ParseFloat(ddmStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, false
	}

	deg := math.Floor(val / 100.0)
	mins := val - (deg * 100.0)
	if mins < 0 || mins >= 60.0 {
		return 0, false
	}
	dd := deg + (mins / 60.0)

	dir = strings.ToUpper(strings.TrimSpace(dir))
	switch dir {
	case "N":
		if dd > 90.0 {
			return 0, false
		}
		return dd, true
	case "S":
		if dd > 90.0 {
			return 0, false
		}
		return -dd, true
	case "E":
		if dd > 180.0 {
			return 0, false
		}
		return dd, true
	case "W":
		if dd > 180.0 {
			return 0, false
		}
		return -dd, true
	default:
		return 0, false
	}
}

// ParseNMEATime parses an NMEA UTC timestamp (HHMMSS[.sss]) with range validation.
func ParseNMEATime(tStr string) (int, int, int, int, bool) {
	tStr = strings.TrimSpace(tStr)
	if len(tStr) < 6 {
		return 0, 0, 0, 0, false
	}

	h, err1 := strconv.Atoi(tStr[0:2])
	m, err2 := strconv.Atoi(tStr[2:4])
	s, err3 := strconv.Atoi(tStr[4:6])
	if err1 != nil || err2 != nil || err3 != nil || h < 0 || h > 23 || m < 0 || m > 59 || s < 0 || s > 60 {
		return 0, 0, 0, 0, false
	}
	if s == 60 {
		s = 59
	}

	nanos := 0
	if len(tStr) > 7 && tStr[6] == '.' {
		fracStr := tStr[7:]
		if len(fracStr) > 9 {
			fracStr = fracStr[:9]
		}
		for len(fracStr) < 9 {
			fracStr += "0"
		}
		if n, err := strconv.Atoi(fracStr); err == nil && n >= 0 {
			nanos = n
		}
	}
	return h, m, s, nanos, true
}

// ParseNMEADate parses an NMEA DDMMYY date with calendar validation.
func ParseNMEADate(dStr string) (int, int, int, bool) {
	dStr = strings.TrimSpace(dStr)
	if len(dStr) != 6 {
		return 0, 0, 0, false
	}

	d, err1 := strconv.Atoi(dStr[0:2])
	m, err2 := strconv.Atoi(dStr[2:4])
	y, err3 := strconv.Atoi(dStr[4:6])
	if err1 != nil || err2 != nil || err3 != nil || y < 0 || m < 1 || m > 12 || d < 1 || d > 31 {
		return 0, 0, 0, false
	}
	year := 2000 + y
	if y > 80 {
		year = 1900 + y
	}
	dt := time.Date(year, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if dt.Year() != year || int(dt.Month()) != m || dt.Day() != d {
		return 0, 0, 0, false
	}
	return year, m, d, true
}

// NMEAParser streams NMEA 0183 logs with low memory overhead.
type NMEAParser struct {
	profileID      string
	filters        NMEAFilterOptions
	lastPoint      *Point
	lastTime       *time.Time
	lastKnownDate  *time.Time
	totalBytes     int64
	processedBytes int64
	totalLines     int64
	startTime      time.Time
	lastYieldTime  time.Time
}

func NewNMEAParserWithFilters(profileID string, filters NMEAFilterOptions, lastTs *time.Time, lastLat, lastLon float64, totalBytes int64) *NMEAParser {
	var p *Point
	if (lastLat != 0 || lastLon != 0) && IsValidLatLon(lastLat, lastLon) {
		p = &Point{Lat: lastLat, Lon: lastLon}
	}
	var knownDate *time.Time
	if lastTs != nil {
		d := time.Date(lastTs.UTC().Year(), lastTs.UTC().Month(), lastTs.UTC().Day(), 0, 0, 0, 0, time.UTC)
		knownDate = &d
	}
	return &NMEAParser{
		profileID:     profileID,
		filters:       filters,
		lastPoint:     p,
		lastTime:      lastTs,
		lastKnownDate: knownDate,
		totalBytes:    totalBytes,
		startTime:     time.Now(),
		lastYieldTime: time.Now(),
	}
}

func findNMEAStart(line string) int {
	for _, prefix := range []string{"$GP", "$GN", "$GL", "$GA", "$GB", "$BD", "$GS"} {
		if idx := strings.Index(line, prefix); idx >= 0 {
			return idx
		}
	}
	if strings.HasPrefix(line, "$") {
		return 0
	}
	return -1
}

// ParseStream parses an NMEA byte stream line by line.
func (np *NMEAParser) ParseStream(r io.Reader, onBatch func(epochs []*Epoch) error, onProgress func(ProgressEvent)) error {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	type rawEpochBuilder struct {
		hasSensord    bool
		gx, gy, gz    float64
		hasRMC        bool
		rmcTime       string
		rmcDate       string
		rmcLat        float64
		rmcLon        float64
		rmcValid      bool
		hasGGA        bool
		ggaTime       string
		ggaLat        float64
		ggaLon        float64
		ggaValid      bool
		ggaFixQuality int
		ggaNumSats    int
		ggaHDOP       float64
		ggaAlt        float64
		hasAlt        bool
		hasGSA        bool
		gsaPDOP       float64
		gsaHDOP       float64
		gsaVDOP       float64
		satellites    []SatelliteData
	}

	curBuilder := &rawEpochBuilder{}
	var lastCompleteSatellites []SatelliteData
	// Track GSV per talker (GP, GL, GA, BD, GN) so multi-constellation blocks do not wipe each other.
	gsvByTalker := make(map[string][]SatelliteData)
	gsvCompleteByTalker := make(map[string][]SatelliteData)

	var batch []*Epoch
	const batchSize = 2000

	np.reportProgress(onProgress, "parsing")

	combineCompleteSats := func() []SatelliteData {
		var merged []SatelliteData
		for _, list := range gsvCompleteByTalker {
			merged = append(merged, list...)
		}
		return merged
	}

	// Build timestamp using lastKnownDate and handle UTC midnight rollover cleanly.
	buildTimeWithRollover := func(h, mi, s, ns int) time.Time {
		dt := time.Date(np.lastKnownDate.Year(), np.lastKnownDate.Month(), np.lastKnownDate.Day(), h, mi, s, ns, time.UTC)
		if np.lastTime != nil && dt.Before(*np.lastTime) && np.lastTime.Sub(dt) > 12*time.Hour {
			// Rolled past 23:59:59 UTC into next calendar day
			nextDay := np.lastKnownDate.AddDate(0, 0, 1)
			np.lastKnownDate = &nextDay
			dt = time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), h, mi, s, ns, time.UTC)
		}
		return dt
	}

	flushBuilder := func() {
		var epTimestamp *time.Time
		var lat, lon float64
		hasCoord := false
		speedKmh := 0.0

		if np.filters.RequireValidRMC && curBuilder.hasRMC && !curBuilder.rmcValid {
			curBuilder = &rawEpochBuilder{}
			return
		}

		// Only apply GGA quality filters if GGA belongs to the same epoch time as RMC (when both present).
		ggaMatchesRMC := !curBuilder.hasRMC || !curBuilder.hasGGA || curBuilder.rmcTime == "" || curBuilder.ggaTime == "" || curBuilder.rmcTime == curBuilder.ggaTime

		if curBuilder.hasGGA && ggaMatchesRMC {
			if np.filters.EnableFixQuality && np.filters.MinFixQuality > 0 && curBuilder.ggaFixQuality < np.filters.MinFixQuality {
				curBuilder = &rawEpochBuilder{}
				return
			}
			if np.filters.EnableSatellites && np.filters.MinSatellites > 0 && curBuilder.ggaNumSats < np.filters.MinSatellites {
				curBuilder = &rawEpochBuilder{}
				return
			}
			if np.filters.EnableHDOP && np.filters.MaxHDOP > 0 && curBuilder.ggaHDOP > 0 && curBuilder.ggaHDOP > np.filters.MaxHDOP {
				curBuilder = &rawEpochBuilder{}
				return
			}
			if np.filters.EnableAltitude && curBuilder.hasAlt {
				if curBuilder.ggaAlt < np.filters.MinAltitude || curBuilder.ggaAlt > np.filters.MaxAltitude {
					curBuilder = &rawEpochBuilder{}
					return
				}
			}
		}

		if curBuilder.hasGSA {
			if np.filters.EnablePDOP && np.filters.MaxPDOP > 0 && curBuilder.gsaPDOP > 0 && curBuilder.gsaPDOP > np.filters.MaxPDOP {
				curBuilder = &rawEpochBuilder{}
				return
			}
			if np.filters.EnableHDOP && np.filters.MaxHDOP > 0 && curBuilder.gsaHDOP > 0 && curBuilder.gsaHDOP > np.filters.MaxHDOP {
				curBuilder = &rawEpochBuilder{}
				return
			}
		}

		if curBuilder.rmcValid {
			lat = curBuilder.rmcLat
			lon = curBuilder.rmcLon
			hasCoord = true

			if len(curBuilder.rmcDate) == 6 && len(curBuilder.rmcTime) >= 6 {
				y, m, d, okDate := ParseNMEADate(curBuilder.rmcDate)
				h, mi, s, ns, okTime := ParseNMEATime(curBuilder.rmcTime)
				if okDate && okTime {
					dt := time.Date(y, time.Month(m), d, h, mi, s, ns, time.UTC)
					epTimestamp = &dt
					dateOnly := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
					np.lastKnownDate = &dateOnly
				}
			}
			if epTimestamp == nil && np.lastKnownDate != nil && len(curBuilder.rmcTime) >= 6 {
				if h, mi, s, ns, okTime := ParseNMEATime(curBuilder.rmcTime); okTime {
					dt := buildTimeWithRollover(h, mi, s, ns)
					epTimestamp = &dt
				}
			}
		} else if curBuilder.ggaValid {
			lat = curBuilder.ggaLat
			lon = curBuilder.ggaLon
			hasCoord = true

			if np.lastKnownDate != nil && len(curBuilder.ggaTime) >= 6 {
				if h, mi, s, ns, okTime := ParseNMEATime(curBuilder.ggaTime); okTime {
					dt := buildTimeWithRollover(h, mi, s, ns)
					epTimestamp = &dt
				}
			}
		}

		if !hasCoord || !IsValidLatLon(lat, lon) || (lat == 0 && lon == 0) {
			curBuilder = &rawEpochBuilder{}
			return
		}

		// Compute geometric jump speed from consecutive points inside this file.
		exceededSpeed := false
		if np.lastPoint != nil && np.lastTime != nil && epTimestamp != nil {
			dtSec := epTimestamp.Sub(*np.lastTime).Seconds()
			distM := HaversineMeters(np.lastPoint.Lat, np.lastPoint.Lon, lat, lon)
			if dtSec > 0 {
				speedKmh = (distM / dtSec) * 3.6
			} else if dtSec == 0 {
				if distM > 0.01 {
					speedKmh = 0.0
					exceededSpeed = true
				}
			} else {
				// Out-of-order timestamp jump inside stream: reset speed to 0 for the new segment
				// instead of permanently discarding all subsequent points!
				speedKmh = 0.0
			}
		}

		if np.filters.EnableMaxSpeed && np.filters.MaxSpeedKmh > 0 {
			if exceededSpeed || speedKmh > np.filters.MaxSpeedKmh {
				curBuilder = &rawEpochBuilder{}
				return
			}
		}

		pt := Point{Lon: lon, Lat: lat}
		sats := curBuilder.satellites
		if len(sats) == 0 && len(lastCompleteSatellites) > 0 {
			sats = lastCompleteSatellites
		}
		ep := &Epoch{
			ID:         NewUUID(),
			ProfileID:  np.profileID,
			Timestamp:  epTimestamp,
			Lat:        lat,
			Lon:        lon,
			GeomWKT:    pt.WKT(),
			SpeedKmh:   math.Round(speedKmh*100) / 100,
			Satellites: sats,
		}
		if curBuilder.hasAlt && ggaMatchesRMC {
			alt := math.Round(curBuilder.ggaAlt*100) / 100
			ep.AltitudeM = &alt
		}
		if curBuilder.hasGGA && ggaMatchesRMC && curBuilder.ggaHDOP > 0 {
			hdop := math.Round(curBuilder.ggaHDOP*100) / 100
			ep.HDOP = &hdop
		} else if curBuilder.hasGSA && curBuilder.gsaHDOP > 0 {
			hdop := math.Round(curBuilder.gsaHDOP*100) / 100
			ep.HDOP = &hdop
		}
		if curBuilder.hasGGA && ggaMatchesRMC && curBuilder.ggaNumSats > 0 {
			ns := int16(curBuilder.ggaNumSats)
			ep.NumSatellites = &ns
		}
		if curBuilder.hasGGA && ggaMatchesRMC && curBuilder.ggaFixQuality > 0 {
			fq := int16(curBuilder.ggaFixQuality)
			ep.FixQuality = &fq
		}
		if curBuilder.hasSensord {
			gx, gy, gz := curBuilder.gx, curBuilder.gy, curBuilder.gz
			ep.GX = &gx
			ep.GY = &gy
			ep.GZ = &gz
		}

		np.lastPoint = &pt
		if epTimestamp != nil {
			np.lastTime = epTimestamp
		}
		batch = append(batch, ep)
		curBuilder = &rawEpochBuilder{}
	}

	for scanner.Scan() {
		np.totalLines++
		rawBytes := scanner.Bytes()
		np.processedBytes += int64(len(rawBytes) + 1)

		rawLine := strings.TrimSpace(string(rawBytes))
		if len(rawLine) == 0 {
			continue
		}

		startIdx := findNMEAStart(rawLine)
		if startIdx < 0 {
			continue
		}
		rawLine = rawLine[startIdx:]

		if starIdx := strings.IndexByte(rawLine, '*'); starIdx >= 0 {
			if np.filters.VerifyChecksum && !VerifyNMEAChecksum(rawLine) {
				continue
			}
			rawLine = rawLine[:starIdx]
		}

		parts := strings.Split(rawLine, ",")
		if len(parts) == 0 {
			continue
		}
		tag := strings.ToUpper(parts[0])

		switch {
		case strings.HasSuffix(tag, "SENSORD") || tag == "$GSENSORD":
			if len(parts) >= 4 {
				if curBuilder.hasSensord {
					flushBuilder()
				}
				gx, err1 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
				gy, err2 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
				gz, err3 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
				if err1 == nil && err2 == nil && err3 == nil &&
					!math.IsNaN(gx) && !math.IsNaN(gy) && !math.IsNaN(gz) &&
					!math.IsInf(gx, 0) && !math.IsInf(gy, 0) && !math.IsInf(gz, 0) {
					curBuilder.hasSensord = true
					curBuilder.gx = gx
					curBuilder.gy = gy
					curBuilder.gz = gz
				}
			}

		case strings.HasSuffix(tag, "RMC"):
			if len(parts) >= 10 {
				if curBuilder.hasRMC || (curBuilder.hasGGA && curBuilder.ggaTime != "" && parts[1] != "" && curBuilder.ggaTime != parts[1]) {
					flushBuilder()
				}
				curBuilder.hasRMC = true
				curBuilder.rmcTime = parts[1]
				curBuilder.rmcDate = parts[9]
				status := strings.ToUpper(strings.TrimSpace(parts[2]))
				if status == "A" {
					if lat, okLat := DDMToDD(parts[3], parts[4]); okLat {
						if lon, okLon := DDMToDD(parts[5], parts[6]); okLon {
							curBuilder.rmcLat = lat
							curBuilder.rmcLon = lon
							curBuilder.rmcValid = true
						}
					}
				}
			}

		case strings.HasSuffix(tag, "GGA"):
			if len(parts) >= 6 {
				if curBuilder.hasGGA || (curBuilder.hasRMC && curBuilder.rmcTime != "" && parts[1] != "" && curBuilder.rmcTime != parts[1]) {
					flushBuilder()
				}
				curBuilder.hasGGA = true
				curBuilder.ggaTime = parts[1]
				if lat, okLat := DDMToDD(parts[2], parts[3]); okLat {
					if lon, okLon := DDMToDD(parts[4], parts[5]); okLon {
						curBuilder.ggaLat = lat
						curBuilder.ggaLon = lon
						curBuilder.ggaValid = true
						if len(parts) > 6 && parts[6] != "" {
							if fq, err := strconv.Atoi(parts[6]); err == nil {
								curBuilder.ggaFixQuality = fq
							}
						}
						if len(parts) > 7 && parts[7] != "" {
							if ns, err := strconv.Atoi(parts[7]); err == nil {
								curBuilder.ggaNumSats = ns
							}
						}
						if len(parts) > 8 && parts[8] != "" {
							if hd, err := strconv.ParseFloat(parts[8], 64); err == nil && !math.IsNaN(hd) && !math.IsInf(hd, 0) {
								curBuilder.ggaHDOP = hd
							}
						}
						if len(parts) > 9 && parts[9] != "" {
							if alt, err := strconv.ParseFloat(parts[9], 64); err == nil && !math.IsNaN(alt) && !math.IsInf(alt, 0) {
								curBuilder.ggaAlt = alt
								curBuilder.hasAlt = true
							}
						}
					}
				}
			}

		case strings.HasSuffix(tag, "GSA"):
			if len(parts) >= 16 {
				curBuilder.hasGSA = true
				if len(parts) > 15 && parts[15] != "" {
					if pd, err := strconv.ParseFloat(parts[15], 64); err == nil && !math.IsNaN(pd) && !math.IsInf(pd, 0) {
						curBuilder.gsaPDOP = pd
					}
				}
				if len(parts) > 16 && parts[16] != "" {
					if hd, err := strconv.ParseFloat(parts[16], 64); err == nil && !math.IsNaN(hd) && !math.IsInf(hd, 0) {
						curBuilder.gsaHDOP = hd
					}
				}
				if len(parts) > 17 && parts[17] != "" {
					if vd, err := strconv.ParseFloat(parts[17], 64); err == nil && !math.IsNaN(vd) && !math.IsInf(vd, 0) {
						curBuilder.gsaVDOP = vd
					}
				}
			}

		case strings.HasSuffix(tag, "GSV"):
			if len(parts) >= 4 {
				talker := tag
				if len(talker) >= 3 {
					talker = talker[1:3]
				}
				totMsg, _ := strconv.Atoi(parts[1])
				msgNum, _ := strconv.Atoi(parts[2])
				if msgNum == 1 {
					gsvByTalker[talker] = nil
				}
				if len(parts) >= 8 {
					for sIdx := 4; sIdx+3 < len(parts); sIdx += 4 {
						prn, _ := strconv.Atoi(parts[sIdx])
						elev, _ := strconv.Atoi(parts[sIdx+1])
						azim, _ := strconv.Atoi(parts[sIdx+2])
						if prn > 0 {
							gsvByTalker[talker] = append(gsvByTalker[talker], SatelliteData{
								PRN:       int16(prn),
								Elevation: int16(elev),
								Azimuth:   int16(azim),
							})
						}
					}
				}
				if totMsg > 0 && msgNum >= totMsg {
					acc := gsvByTalker[talker]
					copied := make([]SatelliteData, len(acc))
					copy(copied, acc)
					gsvCompleteByTalker[talker] = copied
					lastCompleteSatellites = combineCompleteSats()
					curBuilder.satellites = lastCompleteSatellites
				}
			}
		}

		if time.Since(np.lastYieldTime) > 800*time.Millisecond {
			np.reportProgress(onProgress, "parsing")
		}

		if len(batch) >= batchSize {
			np.reportProgress(onProgress, "matching")
			if err := onBatch(batch); err != nil {
				return err
			}
			batch = nil
			np.reportProgress(onProgress, "parsing")
		}
	}

	flushBuilder()
	if len(batch) > 0 {
		if err := onBatch(batch); err != nil {
			return err
		}
	}

	return scanner.Err()
}

func (np *NMEAParser) reportProgress(onProgress func(ProgressEvent), stage string) {
	if onProgress == nil {
		return
	}
	np.lastYieldTime = time.Now()
	elapsed := time.Since(np.startTime).Seconds()
	var speedMB float64
	var etaSec int64
	etaStr := "--:--"
	pct := 1

	if np.totalBytes > 0 {
		pct = int((float64(np.processedBytes) / float64(np.totalBytes)) * 100)
		if pct < 1 && stage != "done" {
			pct = 1
		}
		if pct > 98 && stage != "done" {
			pct = 98
		}
	}
	if stage == "done" {
		pct = 100
	}

	if elapsed > 0.05 {
		bytesPerSec := float64(np.processedBytes) / elapsed
		speedMB = bytesPerSec / (1024 * 1024)
		if bytesPerSec > 0 && np.totalBytes > np.processedBytes {
			rem := float64(np.totalBytes - np.processedBytes)
			etaSec = int64(rem / bytesPerSec)
			etaH := etaSec / 3600
			etaM := (etaSec % 3600) / 60
			etaS := etaSec % 60
			if etaH > 0 {
				etaStr = fmt.Sprintf("%02d:%02d:%02d", etaH, etaM, etaS)
			} else {
				etaStr = fmt.Sprintf("%02d:%02d", etaM, etaS)
			}
		}
	}

	onProgress(ProgressEvent{
		Type:           "progress",
		Stage:          stage,
		Percent:        pct,
		Lines:          np.totalLines,
		ProcessedBytes: np.processedBytes,
		TotalBytes:     np.totalBytes,
		ETASec:         etaSec,
		ETAStr:         etaStr,
		SpeedMbS:       math.Round(speedMB*10) / 10,
		Message:        fmt.Sprintf("Przetwarzanie (ETA: ~%s, %.1f MB/s)...", etaStr, speedMB),
	})
}
