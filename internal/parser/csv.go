package parser

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

func parseCSVFloat(raw string) (float64, bool) {
	cleaned := strings.Replace(strings.TrimSpace(raw), ",", ".", 1)
	if cleaned == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(cleaned, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ParseCSVStream streams CSV files using encoding/csv with UTF-8 BOM stripping,
// semicolon/comma delimiter autodetection, and strict coordinate validation.
func ParseCSVStream(r io.Reader, profileID string, totalBytes int64, onBatch func([]*Epoch) error, onProgress func(ProgressEvent)) error {
	br := bufio.NewReaderSize(r, 256*1024)

	// Strip optional UTF-8 BOM (EF BB BF) before reading header.
	if bom, err := br.Peek(3); err == nil && len(bom) == 3 && bom[0] == 0xEF && bom[1] == 0xBB && bom[2] == 0xBF {
		_, _ = br.Discard(3)
	}

	// Peek first line to detect ',' vs ';' delimiter.
	peekBytes, _ := br.Peek(4096)
	firstLine := string(peekBytes)
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	delim := ','
	if strings.Count(firstLine, ";") > strings.Count(firstLine, ",") {
		delim = ';'
	}

	cr := csv.NewReader(br)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	rawHeaders, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("pusty plik CSV")
		}
		return fmt.Errorf("błąd odczytu nagłówka CSV: %w", err)
	}

	latIdx, lonIdx, timeIdx, altIdx := -1, -1, -1, -1
	gxIdx, gyIdx, gzIdx := -1, -1, -1

	for i, h := range rawHeaders {
		norm := strings.TrimPrefix(strings.TrimSpace(h), "\ufeff")
		norm = strings.ToLower(strings.Trim(norm, `"'`))
		norm = strings.ReplaceAll(norm, "-", "_")
		norm = strings.ReplaceAll(norm, " ", "_")

		switch norm {
		case "lat", "latitude", "szerokosc", "szerokość", "lat_y", "y":
			latIdx = i
		case "lon", "lng", "longitude", "dlugosc", "długość", "lon_x", "x":
			lonIdx = i
		case "ele", "elevation", "alt", "altitude", "wysokosc", "wysokość", "h", "height", "alt_m", "altitude_m", "wysokosc_m", "wysokość_m":
			altIdx = i
		case "time", "timestamp", "datetime", "czas", "data", "date_time":
			timeIdx = i
		case "gx", "g_x", "accel_x", "acc_x", "ax", "przeciazenie_x", "przeciążenie_x", "gforce_x":
			gxIdx = i
		case "gy", "g_y", "accel_y", "acc_y", "ay", "przeciazenie_y", "przeciążenie_y", "gforce_y":
			gyIdx = i
		case "gz", "g_z", "accel_z", "acc_z", "az", "przeciazenie_z", "przeciążenie_z", "gforce_z":
			gzIdx = i
		}
	}

	if latIdx == -1 || lonIdx == -1 {
		return fmt.Errorf("brak kolumn lat i lon w pliku CSV")
	}

	var batch []*Epoch
	const batchSize = 4000
	var lines int64
	startTime := time.Now()
	lastYield := time.Now()

	for {
		parts, readErr := cr.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			// Skip malformed CSV rows rather than aborting the whole file.
			continue
		}
		lines++

		if len(parts) <= latIdx || len(parts) <= lonIdx {
			continue
		}

		lat, okLat := parseCSVFloat(parts[latIdx])
		lon, okLon := parseCSVFloat(parts[lonIdx])
		if !okLat || !okLon || !IsValidLatLon(lat, lon) {
			continue
		}

		var ts *time.Time
		if timeIdx >= 0 && timeIdx < len(parts) {
			tStr := strings.TrimSpace(parts[timeIdx])
			if tStr != "" {
				clean := strings.Replace(tStr, "Z", "+00:00", 1)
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
		}

		var alt *float64
		if altIdx >= 0 && altIdx < len(parts) {
			if v, ok := parseCSVFloat(parts[altIdx]); ok {
				alt = &v
			}
		}

		var gx, gy, gz *float64
		if gxIdx >= 0 && gxIdx < len(parts) {
			if v, ok := parseCSVFloat(parts[gxIdx]); ok {
				gx = &v
			}
		}
		if gyIdx >= 0 && gyIdx < len(parts) {
			if v, ok := parseCSVFloat(parts[gyIdx]); ok {
				gy = &v
			}
		}
		if gzIdx >= 0 && gzIdx < len(parts) {
			if v, ok := parseCSVFloat(parts[gzIdx]); ok {
				gz = &v
			}
		}

		p := Point{Lon: lon, Lat: lat}
		batch = append(batch, &Epoch{
			ID:        NewUUID(),
			ProfileID: profileID,
			Timestamp: ts,
			Lat:       lat,
			Lon:       lon,
			AltitudeM: alt,
			GeomWKT:   p.WKT(),
			GX:        gx,
			GY:        gy,
			GZ:        gz,
		})

		if len(batch) >= batchSize {
			if err := onBatch(batch); err != nil {
				return err
			}
			batch = nil

			if time.Since(lastYield) > 800*time.Millisecond {
				lastYield = time.Now()
				reportGenericProgress(onProgress, startTime, cr.InputOffset(), totalBytes, lines, "matching")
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
