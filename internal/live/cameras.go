package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

type cameraEntry struct {
	ID          string
	Name        string
	Road        string
	Lon         float64
	Lat         float64
	Source      string
	ImageURL    string // direct snapshot URL (for proxy)
	ExternalURL string // optional web link (for OSM webcams)
	TristarID   int    // > 0 for dynamic TRISTAR Gdynia lookup
	UpdatedAt   string
}

type tristarCamerasResp struct {
	Cameras []struct {
		ID         int    `json:"id"`
		Name       string `json:"name"`
		LastUpdate string `json:"lastUpdate"`
		Location   struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"location"`
	} `json:"cameras"`
}

type tristarImageData struct {
	ID         int    `json:"id"`
	CameraID   int    `json:"cameraId"`
	ImageURL   string `json:"imageUrl"`
	InsertTime string `json:"insertTime"`
}

type eismoinfoCamRow struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	RoadName string  `json:"roadName"`
	RoadNr   string  `json:"roadNr"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	Image    string  `json:"image"`
}

type digitrafficWeathercamResp struct {
	Features []struct {
		ID       string `json:"id"`
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
		Properties struct {
			Name string `json:"name"`
		} `json:"properties"`
	} `json:"features"`
}

type windyWebcamsResp struct {
	Webcams []struct {
		WebcamID int64  `json:"webcamId"`
		Title    string `json:"title"`
		Location struct {
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			City      string  `json:"city"`
		} `json:"location"`
		Images struct {
			Current struct {
				Preview string `json:"preview"`
			} `json:"current"`
		} `json:"images"`
	} `json:"webcams"`
}

// HandleCameras aggregates live public road/traffic cameras from open data sources:
// TRISTAR Gdynia, EismoInfo LT, Digitraffic FI WeatherCams, local OSM webcams, and optional Windy v3.
func (s *Service) HandleCameras(w http.ResponseWriter, r *http.Request) {
	bbox := parseBBoxParam(r.URL.Query().Get("bbox"), BBox{
		MinLon: 14.0, MinLat: 49.0, MaxLon: 26.0, MaxLat: 61.0,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	cams := s.getCameras(ctx, bbox)
	cLon, cLat := bbox.Center()

	type scoredCam struct {
		cam  cameraEntry
		dist float64
	}
	matched := make([]scoredCam, 0, 128)
	for _, c := range cams {
		if !bbox.Contains(c.Lon, c.Lat) {
			continue
		}
		d := (c.Lon-cLon)*(c.Lon-cLon) + (c.Lat-cLat)*(c.Lat-cLat)
		matched = append(matched, scoredCam{cam: c, dist: d})
	}

	const maxCams = 250
	if len(matched) > maxCams {
		sort.Slice(matched, func(i, j int) bool { return matched[i].dist < matched[j].dist })
		matched = matched[:maxCams]
	}

	features := make([]GeoJSONFeature, 0, len(matched))
	for _, item := range matched {
		c := item.cam
		hasSnapshot := c.ImageURL != "" || c.TristarID > 0
		proxyURL := ""
		if hasSnapshot {
			proxyURL = "/api/live/camera-image?id=" + url.QueryEscape(c.ID)
		}
		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   c.ID,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{c.Lon, c.Lat},
			},
			Properties: map[string]any{
				"id":           c.ID,
				"name":         c.Name,
				"road":         c.Road,
				"source":       c.Source,
				"has_snapshot": hasSnapshot,
				"snapshot_url": proxyURL,
				"external_url": c.ExternalURL,
				"updated_at":   c.UpdatedAt,
			},
		})
	}

	w.Header().Set("Cache-Control", "public, max-age=120")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Open Data Road Cameras (TRISTAR / EismoInfo / Digitraffic / OSM)",
		Updated:  time.Now().UTC().Format(time.RFC3339),
		Count:    len(features),
		Features: features,
	})
}

// HandleCameraImage proxies a live camera JPEG snapshot by server-registered camera ID.
// Enforces a strict upstream hostname allowlist to prevent SSRF.
func (s *Service) HandleCameraImage(w http.ResponseWriter, r *http.Request) {
	camID := strings.TrimSpace(r.URL.Query().Get("id"))
	if camID == "" || len(camID) > 128 {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany parametr id kamery.")
		return
	}

	s.camsMu.RLock()
	cam, ok := s.camsByID[camID]
	s.camsMu.RUnlock()
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono kamery o podanym identyfikatorze.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	imgURL := cam.ImageURL
	if cam.TristarID > 0 && imgURL == "" {
		resolved, err := s.resolveTristarImageURL(ctx, cam.TristarID)
		if err != nil || resolved == "" {
			httpx.WriteError(w, http.StatusNotFound, "Kamera TRISTAR nie udostępnia obecnie aktualnej klatki obrazu.")
			return
		}
		imgURL = resolved
	}

	if imgURL == "" || !isAllowedCameraImageURL(imgURL, s.extraAllowedCameraHosts()) {
		httpx.WriteError(w, http.StatusForbidden, "Niedozwolony lub brakujący adres obrazu kamery.")
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Błąd żądania obrazu kamery.")
		return
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Digitraffic-User", digitrafficUserHeader)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Nie udało się pobrać obrazu z kamery.")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		httpx.WriteError(w, http.StatusBadGateway, fmt.Sprintf("Kamera zwróciła HTTP %d.", resp.StatusCode))
		return
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "image/") {
		httpx.WriteError(w, http.StatusBadGateway, "Źródło kamery nie zwróciło pliku graficznego.")
		return
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCameraImageBytes+1))
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Błąd odczytu klatki obrazu.")
		return
	}
	if int64(len(data)) > maxCameraImageBytes {
		httpx.WriteError(w, http.StatusBadGateway, "Obraz kamery przekracza limit rozmiaru.")
		return
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=30")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Service) extraAllowedCameraHosts() map[string]bool {
	// Allow test server hostnames derived from configured upstream base URLs.
	hosts := map[string]bool{}
	for _, raw := range []string{s.tristarGdynia, s.eismoinfoURL, s.digitrafficRoad, s.windyBase} {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = true
		}
	}
	return hosts
}

func (s *Service) resolveTristarImageURL(ctx context.Context, tristarID int) (string, error) {
	endpoint := fmt.Sprintf("%s/rest/camera_image_data?cameraId=%d", s.tristarGdynia, tristarID)
	var raw json.RawMessage
	if err := s.fetchJSON(ctx, endpoint, nil, &raw); err != nil {
		return "", err
	}
	var list []tristarImageData
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 && list[0].ImageURL != "" {
		return joinBase(s.tristarGdynia, list[0].ImageURL), nil
	}
	var single tristarImageData
	if err := json.Unmarshal(raw, &single); err == nil && single.ImageURL != "" {
		return joinBase(s.tristarGdynia, single.ImageURL), nil
	}
	return "", nil
}

func joinBase(base, rel string) string {
	if strings.HasPrefix(rel, "http://") || strings.HasPrefix(rel, "https://") {
		return rel
	}
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/" + strings.TrimLeft(rel, "/")
}

func (s *Service) getCameras(ctx context.Context, bbox BBox) []cameraEntry {
	s.camsMu.RLock()
	fresh := len(s.camsList) > 0 && time.Since(s.camsCachedAt) < 10*time.Minute
	existing := s.camsList
	s.camsMu.RUnlock()

	if !fresh {
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			allCams []cameraEntry
		)
		appendCams := func(items []cameraEntry) {
			if len(items) == 0 {
				return
			}
			mu.Lock()
			allCams = append(allCams, items...)
			mu.Unlock()
		}

		wg.Add(4)
		go func() { defer wg.Done(); appendCams(s.fetchTristarGdyniaCameras(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchEismoInfoCameras(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchDigitrafficWeathercams(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchOSMWebcams(ctx)) }()
		wg.Wait()

		if len(allCams) > 0 {
			byID := make(map[string]cameraEntry, len(allCams))
			for _, c := range allCams {
				byID[c.ID] = c
			}
			s.camsMu.Lock()
			s.camsList = allCams
			s.camsByID = byID
			s.camsCachedAt = time.Now()
			existing = allCams
			s.camsMu.Unlock()
		}
	}

	if s.opts.WindyWebcamsAPIKey != "" {
		windy := s.fetchWindyCameras(ctx, bbox)
		if len(windy) > 0 {
			s.camsMu.Lock()
			for _, c := range windy {
				s.camsByID[c.ID] = c
			}
			s.camsMu.Unlock()
			combined := make([]cameraEntry, 0, len(existing)+len(windy))
			combined = append(combined, existing...)
			combined = append(combined, windy...)
			return combined
		}
	}

	return existing
}

func (s *Service) fetchTristarGdyniaCameras(ctx context.Context) []cameraEntry {
	var resp tristarCamerasResp
	if err := s.fetchJSON(ctx, s.tristarGdynia+"/rest/cameras", nil, &resp); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(resp.Cameras))
	for _, c := range resp.Cameras {
		if len(c.Location.Coordinates) < 2 {
			continue
		}
		lon, lat := c.Location.Coordinates[0], c.Location.Coordinates[1]
		if !validLonLat(lon, lat) {
			continue
		}
		out = append(out, cameraEntry{
			ID:        fmt.Sprintf("tristar-gdynia:%d", c.ID),
			Name:      strings.TrimSpace(c.Name),
			Road:      "Gdynia TRISTAR",
			Lon:       lon,
			Lat:       lat,
			Source:    "TRISTAR Gdynia (ZDiZ)",
			TristarID: c.ID,
			UpdatedAt: c.LastUpdate,
		})
	}
	return out
}

func (s *Service) fetchEismoInfoCameras(ctx context.Context) []cameraEntry {
	var rows []eismoinfoCamRow
	if err := s.fetchJSON(ctx, s.eismoinfoURL, nil, &rows); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(rows))
	for _, r := range rows {
		if !validLonLat(r.Lng, r.Lat) {
			continue
		}
		out = append(out, cameraEntry{
			ID:       fmt.Sprintf("eismoinfo:%d", r.ID),
			Name:     strings.TrimSpace(r.Name),
			Road:     strings.TrimSpace(r.RoadNr + " " + r.RoadName),
			Lon:      r.Lng,
			Lat:      r.Lat,
			Source:   "EismoInfo (LT)",
			ImageURL: strings.TrimSpace(r.Image),
		})
	}
	return out
}

func (s *Service) fetchDigitrafficWeathercams(ctx context.Context) []cameraEntry {
	var resp digitrafficWeathercamResp
	headers := map[string]string{"Digitraffic-User": digitrafficUserHeader}
	if err := s.fetchJSON(ctx, s.digitrafficRoad+"/weathercam/v1/stations", headers, &resp); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(resp.Features))
	for _, f := range resp.Features {
		if len(f.Geometry.Coordinates) < 2 || f.ID == "" {
			continue
		}
		lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
		if !validLonLat(lon, lat) {
			continue
		}
		name := strings.ReplaceAll(strings.TrimSpace(f.Properties.Name), "_", " ")
		if name == "" {
			name = "Kamera drogowa " + f.ID
		}
		out = append(out, cameraEntry{
			ID:       "digitraffic:" + f.ID,
			Name:     name,
			Road:     "Fintraffic Road",
			Lon:      lon,
			Lat:      lat,
			Source:   "Fintraffic Digitraffic WeatherCam",
			ImageURL: fmt.Sprintf("https://weathercam.digitraffic.fi/%s01.jpg", f.ID),
		})
	}
	return out
}

func (s *Service) fetchOSMWebcams(ctx context.Context) []cameraEntry {
	if s.pool == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT osm_id, COALESCE(name, ''), ST_X(ST_Centroid(geom)), ST_Y(ST_Centroid(geom)),
		       COALESCE(tags->>'contact:webcam', tags->>'url:webcam', tags->>'url', tags->>'website', '')
		FROM osm_infrastructure
		WHERE category = 'webcam'
		LIMIT 500
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []cameraEntry
	for rows.Next() {
		var id int64
		var name, extURL string
		var lon, lat float64
		if err := rows.Scan(&id, &name, &lon, &lat, &extURL); err != nil {
			continue
		}
		if !validLonLat(lon, lat) {
			continue
		}
		if strings.TrimSpace(name) == "" {
			name = "Kamera publiczna (OSM)"
		}
		if !strings.HasPrefix(strings.ToLower(extURL), "http://") && !strings.HasPrefix(strings.ToLower(extURL), "https://") {
			extURL = ""
		}
		out = append(out, cameraEntry{
			ID:          "osm-webcam:" + strconv.FormatInt(id, 10),
			Name:        name,
			Lon:         lon,
			Lat:         lat,
			Source:      "OpenStreetMap",
			ExternalURL: extURL,
		})
	}
	return out
}

func (s *Service) fetchWindyCameras(ctx context.Context, bbox BBox) []cameraEntry {
	u := fmt.Sprintf("%s/webcams?bbox=%.4f,%.4f,%.4f,%.4f&limit=50&include=location,images",
		s.windyBase, bbox.MaxLat, bbox.MaxLon, bbox.MinLat, bbox.MinLon)
	var resp windyWebcamsResp
	if err := s.fetchJSON(ctx, u, map[string]string{"x-windy-api-key": s.opts.WindyWebcamsAPIKey}, &resp); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(resp.Webcams))
	for _, w := range resp.Webcams {
		if !validLonLat(w.Location.Longitude, w.Location.Latitude) {
			continue
		}
		out = append(out, cameraEntry{
			ID:       fmt.Sprintf("windy:%d", w.WebcamID),
			Name:     strings.TrimSpace(w.Title),
			Road:     strings.TrimSpace(w.Location.City),
			Lon:      w.Location.Longitude,
			Lat:      w.Location.Latitude,
			Source:   "Windy Webcams",
			ImageURL: strings.TrimSpace(w.Images.Current.Preview),
		})
	}
	return out
}
