package parser

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// GPXTrkPt represents a GPX trackpoint with pointer lat/lon to detect missing attributes.
type GPXTrkPt struct {
	XMLName xml.Name `xml:"trkpt"`
	Lat     *float64 `xml:"lat,attr"`
	Lon     *float64 `xml:"lon,attr"`
	Ele     *float64 `xml:"ele"`
	Time    string   `xml:"time"`
	// Speed in m/s: a direct child in GPX 1.0, an extension (plain or Garmin TrackPointExtension) in GPX 1.1.
	Speed      string `xml:"speed"`
	Extensions struct {
		Speed      string `xml:"speed"`
		TrackPoint struct {
			Speed string `xml:"speed"`
		} `xml:"TrackPointExtension"`
	} `xml:"extensions"`
}

const (
	// maxGPXSpeedGap is the longest pause between two points that still gives a meaningful average speed.
	maxGPXSpeedGap = 5 * time.Minute
	// maxGPXSpeedKmh is above any airliner; faster readings are GPS jumps.
	maxGPXSpeedKmh = 1500
)

// recordedSpeedKmh returns the speed stored in the file, if there is a sensible one.
func (pt *GPXTrkPt) recordedSpeedKmh() (float64, bool) {
	for _, raw := range []string{pt.Speed, pt.Extensions.Speed, pt.Extensions.TrackPoint.Speed} {
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err == nil && v >= 0 && v*3.6 <= maxGPXSpeedKmh {
			return v * 3.6, true
		}
	}
	return 0, false
}

// speedSincePrevKmh is the average speed on the way from prev to the given point, 0 when unknown.
func speedSincePrevKmh(prev *Epoch, lat, lon float64, ts *time.Time) float64 {
	if prev == nil || prev.Timestamp == nil || ts == nil {
		return 0
	}
	dt := ts.Sub(*prev.Timestamp)
	if dt <= 0 || dt > maxGPXSpeedGap {
		return 0
	}
	kmh := HaversineMeters(prev.Lat, prev.Lon, lat, lon) / dt.Seconds() * 3.6
	if kmh > maxGPXSpeedKmh {
		return 0
	}
	return kmh
}

// ParseGPXStream streams points from a GPX file with strict WGS84 validation.
func ParseGPXStream(r io.Reader, profileID string, totalBytes int64, onBatch func([]*Epoch) error, onProgress func(ProgressEvent)) error {
	decoder := xml.NewDecoder(r)
	var batch []*Epoch
	const batchSize = 4000
	var lines int64
	startTime := time.Now()
	lastYield := time.Now()
	var prev *Epoch

	for {
		token, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}

		if se, ok := token.(xml.StartElement); ok && strings.EqualFold(se.Name.Local, "trkseg") {
			prev = nil
		} else if ok && strings.EqualFold(se.Name.Local, "trkpt") {
			lines++
			var pt GPXTrkPt
			if err := decoder.DecodeElement(&pt, &se); err != nil {
				continue
			}
			if pt.Lat == nil || pt.Lon == nil || !IsValidLatLon(*pt.Lat, *pt.Lon) {
				continue
			}

			var ele *float64
			if pt.Ele != nil && !math.IsNaN(*pt.Ele) && !math.IsInf(*pt.Ele, 0) {
				v := *pt.Ele
				ele = &v
			}

			var ts *time.Time
			if pt.Time != "" {
				clean := strings.Replace(strings.TrimSpace(pt.Time), "Z", "+00:00", 1)
				for _, layout := range []string{
					time.RFC3339Nano,
					time.RFC3339,
					"2006-01-02 15:04:05",
					"2006-01-02T15:04:05",
				} {
					if t, parseErr := time.Parse(layout, clean); parseErr == nil {
						utc := t.UTC()
						ts = &utc
						break
					}
				}
			}

			speedKmh, recorded := pt.recordedSpeedKmh()
			if !recorded {
				speedKmh = speedSincePrevKmh(prev, *pt.Lat, *pt.Lon, ts)
			}

			p := Point{Lon: *pt.Lon, Lat: *pt.Lat}
			prev = &Epoch{
				ID:        NewUUID(),
				ProfileID: profileID,
				Timestamp: ts,
				Lat:       *pt.Lat,
				Lon:       *pt.Lon,
				SpeedKmh:  math.Round(speedKmh*100) / 100,
				AltitudeM: ele,
				GeomWKT:   p.WKT(),
			}
			batch = append(batch, prev)

			if len(batch) >= batchSize {
				if err := onBatch(batch); err != nil {
					return err
				}
				batch = nil

				if time.Since(lastYield) > 800*time.Millisecond {
					lastYield = time.Now()
					reportGenericProgress(onProgress, startTime, decoder.InputOffset(), totalBytes, lines, "matching")
				}
			}
		}
	}

	if len(batch) > 0 {
		if err := onBatch(batch); err != nil {
			return err
		}
	}

	return nil
}

func reportGenericProgress(onProgress func(ProgressEvent), start time.Time, processed, total, lines int64, stage string) {
	if onProgress == nil {
		return
	}
	elapsed := time.Since(start).Seconds()
	var speedMB float64
	var etaSec int64
	etaStr := "--:--"
	pct := 1

	if total > 0 {
		pct = int((float64(processed) / float64(total)) * 100)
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
		bps := float64(processed) / elapsed
		speedMB = bps / (1024 * 1024)
		if bps > 0 && total > processed {
			rem := float64(total - processed)
			etaSec = int64(rem / bps)
			etaStr = fmt.Sprintf("%02d:%02d", etaSec/60, etaSec%60)
		}
	}

	onProgress(ProgressEvent{
		Type:           "progress",
		Stage:          stage,
		Percent:        pct,
		Lines:          lines,
		ProcessedBytes: processed,
		TotalBytes:     total,
		ETASec:         etaSec,
		ETAStr:         etaStr,
		SpeedMbS:       math.Round(speedMB*10) / 10,
		Message:        fmt.Sprintf("Przetwarzanie (ETA: ~%s, %.1f MB/s)...", etaStr, speedMB),
	})
}
