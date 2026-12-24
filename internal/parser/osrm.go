package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"nnaper/internal/cache"
)

const (
	maxOSRMBodyBytes       = 8 << 20 // 8 MiB response safety cap
	maxNearestFallbackReqs = 64
	maxNearestSnapM        = 50.0 // dalej to nie jest „ta” droga (parking, las, punkt poza mapą serwera OSRM)
)

// OSRMClient manages concurrent, cancellable HTTP requests to OSRM with a bounded LRU snap cache.
type OSRMClient struct {
	baseURL    string
	httpClient *http.Client
	snapCache  *cache.LRU[string]
}

func NewOSRMClient(baseURL string, maxConns int) *OSRMClient {
	if maxConns <= 0 {
		maxConns = 16
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   1500 * time.Millisecond,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        maxConns * 2,
		MaxIdleConnsPerHost: maxConns,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  false,
	}

	return &OSRMClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   3 * time.Second,
		},
		// Bounded LRU cache (50k coords / 16 MiB) preventing unbounded RAM growth over server uptime.
		snapCache: cache.NewLRU[string](50000, 16<<20, 6*time.Hour, func(s string) int64 {
			return int64(len(s) + 32)
		}),
	}
}

type OSRMMatchResponse struct {
	Code        string `json:"code"`
	Tracepoints []struct {
		Location       []float64 `json:"location"`
		MatchingsIndex *int      `json:"matchings_index"`
		WaypointIndex  *int      `json:"waypoint_index"`
	} `json:"tracepoints"`
}

type OSRMNearestResponse struct {
	Code      string `json:"code"`
	Waypoints []struct {
		Distance float64   `json:"distance"`
		Location []float64 `json:"location"`
	} `json:"waypoints"`
}

func (c *OSRMClient) Match(ctx context.Context, coords []Point) (*OSRMMatchResponse, error) {
	if len(coords) < 2 {
		return nil, nil
	}

	var sb strings.Builder
	sb.WriteString(c.baseURL)
	sb.WriteString("/match/v1/driving/")
	for i, pt := range coords {
		if i > 0 {
			sb.WriteByte(';')
		}
		sb.WriteString(fmt.Sprintf("%.6f,%.6f", pt.Lon, pt.Lat))
	}
	sb.WriteString("?overview=false&steps=false&gaps=ignore&tidy=false&radiuses=")
	for i := range coords {
		if i > 0 {
			sb.WriteByte(';')
		}
		sb.WriteString("30")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sb.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OSRM status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOSRMBodyBytes))
	if err != nil {
		return nil, err
	}

	var res OSRMMatchResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *OSRMClient) Nearest(ctx context.Context, lon, lat float64) (string, error) {
	urlStr := fmt.Sprintf("%s/nearest/v1/driving/%.6f,%.6f?number=1", c.baseURL, lon, lat)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}

	var res OSRMNearestResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res); err != nil {
		return "", err
	}
	if res.Code == "Ok" && len(res.Waypoints) > 0 && len(res.Waypoints[0].Location) == 2 && res.Waypoints[0].Distance <= maxNearestSnapM {
		loc := res.Waypoints[0].Location
		return fmt.Sprintf("SRID=4326;POINT(%.6f %.6f)", loc[0], loc[1]), nil
	}
	return "", nil
}

func (c *OSRMClient) SnapBatch(ctx context.Context, epochs []*Epoch, chunkSize int, concurrency int, abortCheck func() bool) {
	if len(epochs) == 0 {
		return
	}
	if chunkSize < 2 {
		chunkSize = 100
	}
	if concurrency < 1 {
		concurrency = 8
	}

	isAborted := func() bool {
		if ctx.Err() != nil {
			return true
		}
		return abortCheck != nil && abortCheck()
	}

	// 1. Spatial LRU cache lookup
	for _, ep := range epochs {
		pt := Point{Lon: ep.Lon, Lat: ep.Lat}
		if val, ok := c.snapCache.Get(pt.CacheKey()); ok {
			ep.GeomSnapped = val
		}
	}

	// 2. Stationary drift propagation (<15m and <3 km/h)
	for i := 1; i < len(epochs); i++ {
		curr := epochs[i]
		if curr.GeomSnapped != "" {
			continue
		}
		prev := epochs[i-1]
		dist := HaversineMeters(prev.Lat, prev.Lon, curr.Lat, curr.Lon)
		if dist < 15.0 && (curr.SpeedKmh < 3.0 || prev.SpeedKmh < 3.0) && prev.GeomSnapped != "" {
			curr.GeomSnapped = prev.GeomSnapped
			c.snapCache.Set(Point{Lon: curr.Lon, Lat: curr.Lat}.CacheKey(), prev.GeomSnapped)
		}
	}

	// 3. Split into coherent temporal segments (gap > 15s starts new segment)
	var segments [][]*Epoch
	currentSeg := []*Epoch{epochs[0]}
	for i := 1; i < len(epochs); i++ {
		curr := epochs[i]
		prev := epochs[i-1]
		dt := 1.0
		if curr.Timestamp != nil && prev.Timestamp != nil {
			dt = curr.Timestamp.Sub(*prev.Timestamp).Seconds()
		}
		if dt > 15.0 || dt < 0 {
			segments = append(segments, currentSeg)
			currentSeg = []*Epoch{curr}
		} else {
			currentSeg = append(currentSeg, curr)
		}
	}
	if len(currentSeg) > 0 {
		segments = append(segments, currentSeg)
	}

	// 4. Prepare OSRM /match chunks
	type MatchChunk struct {
		epochs []*Epoch
		coords []Point
	}
	var matchChunks []MatchChunk

	for _, seg := range segments {
		for start := 0; start < len(seg); start += chunkSize {
			end := start + chunkSize
			if end > len(seg) {
				end = len(seg)
			}
			chunk := seg[start:end]
			if len(chunk) < 2 {
				continue
			}
			hasUnresolved := false
			for _, ep := range chunk {
				if ep.GeomSnapped == "" {
					hasUnresolved = true
					break
				}
			}
			if !hasUnresolved {
				continue
			}
			coords := make([]Point, len(chunk))
			for idx, ep := range chunk {
				coords[idx] = Point{Lon: ep.Lon, Lat: ep.Lat}
			}
			matchChunks = append(matchChunks, MatchChunk{epochs: chunk, coords: coords})
		}
	}

	// 5. Concurrent OSRM /match worker pool
	if len(matchChunks) > 0 && !isAborted() {
		chunkWorkers := min(concurrency, len(matchChunks))
		chunkChan := make(chan MatchChunk, len(matchChunks))
		for _, mc := range matchChunks {
			chunkChan <- mc
		}
		close(chunkChan)

		var wg sync.WaitGroup
		for w := 0; w < chunkWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for mc := range chunkChan {
					if isAborted() {
						return
					}
					res, err := c.Match(ctx, mc.coords)
					if err != nil || res == nil || res.Code != "Ok" {
						continue
					}
					for idx, ep := range mc.epochs {
						if idx < len(res.Tracepoints) {
							tp := res.Tracepoints[idx]
							if len(tp.Location) == 2 {
								wkt := fmt.Sprintf("SRID=4326;POINT(%.6f %.6f)", tp.Location[0], tp.Location[1])
								ep.GeomSnapped = wkt
								c.snapCache.Set(Point{Lon: ep.Lon, Lat: ep.Lat}.CacheKey(), wkt)
							}
						}
					}

					// Build GeomLine only between consecutive matched points in the SAME matching,
					// non-identical, and within 300m (prevents degenerate lines & cross-gap jumps).
					for idx := 0; idx < len(mc.epochs)-1 && idx+1 < len(res.Tracepoints); idx++ {
						tpCurr := res.Tracepoints[idx]
						tpNext := res.Tracepoints[idx+1]
						if len(tpCurr.Location) != 2 || len(tpNext.Location) != 2 {
							continue
						}
						if tpCurr.MatchingsIndex != nil && tpNext.MatchingsIndex != nil && *tpCurr.MatchingsIndex != *tpNext.MatchingsIndex {
							continue
						}
						d := HaversineMeters(tpCurr.Location[1], tpCurr.Location[0], tpNext.Location[1], tpNext.Location[0])
						if d > 0.5 && d <= 300.0 {
							mc.epochs[idx].GeomLine = fmt.Sprintf("SRID=4326;LINESTRING(%.6f %.6f, %.6f %.6f)",
								tpCurr.Location[0], tpCurr.Location[1], tpNext.Location[0], tpNext.Location[1])
						}
					}
				}
			}()
		}
		wg.Wait()
	}

	// 6. Bounded /nearest fallback (capped at maxNearestFallbackReqs per batch)
	type NearestTask struct {
		key string
		lon float64
		lat float64
	}
	var nearestTasks []NearestTask
	seenNearest := make(map[string]bool)

	for _, ep := range epochs {
		if ep.GeomSnapped == "" {
			k := Point{Lon: ep.Lon, Lat: ep.Lat}.CacheKey()
			if val, ok := c.snapCache.Get(k); ok {
				ep.GeomSnapped = val
			} else if !seenNearest[k] && len(nearestTasks) < maxNearestFallbackReqs {
				seenNearest[k] = true
				nearestTasks = append(nearestTasks, NearestTask{key: k, lon: ep.Lon, lat: ep.Lat})
			}
		}
	}

	if len(nearestTasks) > 0 && !isAborted() {
		nearWorkers := min(concurrency, len(nearestTasks))
		taskChan := make(chan NearestTask, len(nearestTasks))
		for _, t := range nearestTasks {
			taskChan <- t
		}
		close(taskChan)

		var wg sync.WaitGroup
		for w := 0; w < nearWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for task := range taskChan {
					if isAborted() {
						return
					}
					if snappedWKT, err := c.Nearest(ctx, task.lon, task.lat); err == nil && snappedWKT != "" {
						c.snapCache.Set(task.key, snappedWKT)
					}
				}
			}()
		}
		wg.Wait()

		for _, ep := range epochs {
			if ep.GeomSnapped == "" {
				k := Point{Lon: ep.Lon, Lat: ep.Lat}.CacheKey()
				if val, ok := c.snapCache.Get(k); ok {
					ep.GeomSnapped = val
				}
			}
		}
	}

	// 7. Post-propagation and fallback to raw point
	for i := 1; i < len(epochs); i++ {
		curr := epochs[i]
		prev := epochs[i-1]
		dist := HaversineMeters(prev.Lat, prev.Lon, curr.Lat, curr.Lon)
		if dist < 15.0 && (curr.SpeedKmh < 3.0 || prev.SpeedKmh < 3.0) {
			if curr.GeomSnapped == "" && prev.GeomSnapped != "" && prev.GeomSnapped != prev.GeomWKT {
				curr.GeomSnapped = prev.GeomSnapped
			}
		}
	}
	for _, ep := range epochs {
		if ep.GeomSnapped == "" {
			ep.GeomSnapped = ep.GeomWKT
		}
	}

	// 8. Fill missing road line geometries between consecutive snapped points within 300m
	for _, seg := range segments {
		for i := 0; i < len(seg)-1; i++ {
			curr := seg[i]
			next := seg[i+1]
			if curr.GeomLine != "" || curr.GeomSnapped == "" || next.GeomSnapped == "" || curr.GeomSnapped == next.GeomSnapped {
				continue
			}
			dist := HaversineMeters(curr.Lat, curr.Lon, next.Lat, next.Lon)
			if dist < 4.0 && (curr.SpeedKmh < 2.5 && next.SpeedKmh < 2.5) {
				continue
			}
			if curr.GeomSnapped == curr.GeomWKT || next.GeomSnapped == next.GeomWKT {
				continue
			}
			var lon1, lat1, lon2, lat2 float64
			n1, _ := fmt.Sscanf(curr.GeomSnapped, "SRID=4326;POINT(%f %f)", &lon1, &lat1)
			n2, _ := fmt.Sscanf(next.GeomSnapped, "SRID=4326;POINT(%f %f)", &lon2, &lat2)
			if n1 == 2 && n2 == 2 {
				lineDist := HaversineMeters(lat1, lon1, lat2, lon2)
				if lineDist > 0.5 && lineDist <= 300.0 {
					curr.GeomLine = fmt.Sprintf("SRID=4326;LINESTRING(%.6f %.6f, %.6f %.6f)", lon1, lat1, lon2, lat2)
				}
			}
		}
	}
}
