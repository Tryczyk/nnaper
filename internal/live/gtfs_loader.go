package live

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func openZipFile(zr *zip.Reader, name string) (io.ReadCloser, bool) {
	for _, f := range zr.File {
		base := filepath.Base(f.Name)
		if strings.EqualFold(base, name) {
			rc, err := f.Open()
			if err != nil {
				return nil, false
			}
			return rc, true
		}
	}
	return nil, false
}

func readCSVHeaderIndex(cr *csv.Reader) (map[string]int, error) {
	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	return idx, nil
}

func csvCol(row []string, idx map[string]int, col string) string {
	i, ok := idx[col]
	if !ok || i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func parseGTFSZip(zipData []byte, spec gtfsFeedSpec, now time.Time) (*gtfsLoadedFeed, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("gtfs zip open: %w", err)
	}

	todayStr := now.Format("20060102")
	weekdayCol := strings.ToLower(now.Weekday().String())

	// 1. Determine today's active service_ids from calendar.txt + calendar_dates.txt
	activeServices := make(map[string]bool)
	hasCalendarFiles := false

	if rc, ok := openZipFile(zr, "calendar.txt"); ok {
		hasCalendarFiles = true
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
				start := csvCol(row, idx, "start_date")
				end := csvCol(row, idx, "end_date")
				if sid == "" {
					continue
				}
				if csvCol(row, idx, weekdayCol) == "1" && (start == "" || todayStr >= start) && (end == "" || todayStr <= end) {
					activeServices[sid] = true
				}
			}
		}
		rc.Close()
	}

	if rc, ok := openZipFile(zr, "calendar_dates.txt"); ok {
		hasCalendarFiles = true
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				if csvCol(row, idx, "date") != todayStr {
					continue
				}
				sid := csvCol(row, idx, "service_id")
				exType := csvCol(row, idx, "exception_type")
				if exType == "1" {
					activeServices[sid] = true
				} else if exType == "2" {
					delete(activeServices, sid)
				}
			}
		}
		rc.Close()
	}

	// Fallback if feed has outdated calendar dates (e.g., year-rollover test/archive): accept all services
	acceptAllServices := !hasCalendarFiles || len(activeServices) == 0

	// 2. Agencies
	agencyNames := make(map[string]string)
	if rc, ok := openZipFile(zr, "agency.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				aid := csvCol(row, idx, "agency_id")
				aname := csvCol(row, idx, "agency_name")
				if aname != "" {
					agencyNames[aid] = aname
				}
			}
		}
		rc.Close()
	}

	// 3. Stops
	stops := make([]gtfsStop, 0, 2048)
	stopByID := make(map[string]int32, 2048)
	if rc, ok := openZipFile(zr, "stops.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				id := csvCol(row, idx, "stop_id")
				name := csvCol(row, idx, "stop_name")
				lat, err1 := strconv.ParseFloat(csvCol(row, idx, "stop_lat"), 64)
				lon, err2 := strconv.ParseFloat(csvCol(row, idx, "stop_lon"), 64)
				if id == "" || name == "" || err1 != nil || err2 != nil || !validLonLat(lon, lat) {
					continue
				}
				if spec.ClipToBBox && !spec.BBox.Contains(lon, lat) {
					continue
				}
				stopByID[id] = int32(len(stops))
				stops = append(stops, gtfsStop{
					ID:            id,
					Code:          csvCol(row, idx, "stop_code"),
					Name:          name,
					ParentStation: csvCol(row, idx, "parent_station"),
					PlatformCode:  csvCol(row, idx, "platform_code"),
					Lat:           lat,
					Lon:           lon,
					IsRail:        spec.Kind == "rail",
				})
			}
		}
		rc.Close()
	}

	// 4. Routes
	routes := make([]gtfsRoute, 0, 256)
	routeByID := make(map[string]int32, 256)
	if rc, ok := openZipFile(zr, "routes.txt"); ok {
		cr := csv.NewReader(rc)
		cr.FieldsPerRecord = -1
		cr.LazyQuotes = true
		if idx, err := readCSVHeaderIndex(cr); err == nil {
			for {
				row, err := cr.Read()
				if err != nil {
					break
				}
				id := csvCol(row, idx, "route_id")
				if id == "" {
					continue
				}
				rt, _ := strconv.Atoi(csvCol(row, idx, "route_type"))
				shortName := csvCol(row, idx, "route_short_name")
				longName := csvCol(row, idx, "route_long_name")
				if shortName == "" {
					shortName = longName
				}
				aid := csvCol(row, idx, "agency_id")
				aname := agencyNames[aid]
				if aname == "" {
					aname = spec.Name
				}
				routeByID[id] = int32(len(routes))
				routes = append(routes, gtfsRoute{
					ID:         id,
					ShortName:  shortName,
					LongName:   longName,
					RouteType:  rt,
					AgencyName: aname,
				})
			}
		}
		rc.Close()
	}

	trips, tripByID, stopDeps, shapes := loadGTFSScheduleAndShapes(zr, spec, acceptAllServices, activeServices, stops, stopByID, routes, routeByID)

	return &gtfsLoadedFeed{
		Spec:           spec,
		DateKey:        todayStr,
		LoadedAt:       time.Now(),
		LastUsed:       time.Now(),
		Stops:          stops,
		StopByID:       stopByID,
		Routes:         routes,
		RouteByID:      routeByID,
		Trips:          trips,
		TripByID:       tripByID,
		Shapes:         shapes,
		StopDepartures: stopDeps,
	}, nil
}
