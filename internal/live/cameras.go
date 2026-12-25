package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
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
	EmbedURL    string // optional embeddable live video player URL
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
	X        float64 `json:"x"` // LKS-94 (EPSG:3346) easting
	Y        float64 `json:"y"` // LKS-94 (EPSG:3346) northing
	DateMs   int64   `json:"date"`
	Image    string  `json:"image"`
}

type digitrafficWeathercamResp struct {
	Features []struct {
		ID       string `json:"id"`
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
		Properties struct {
			Name            string `json:"name"`
			DataUpdatedTime string `json:"dataUpdatedTime"`
			Presets         []struct {
				ID           string `json:"id"`
				InCollection bool   `json:"inCollection"`
			} `json:"presets"`
		} `json:"properties"`
	} `json:"features"`
}

type vegagerdinCamRow struct {
	StationID int     `json:"Maelist_nr"`
	Name      string  `json:"Myndavel"`
	RoadName  string  `json:"Vegheiti"`
	RoadNr    string  `json:"NrVegur"`
	Desc      string  `json:"Skyring"`
	ImageURL  string  `json:"Slod"`
	Lat       float64 `json:"Breidd"`
	Lon       float64 `json:"Lengd"`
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
// TRISTAR Gdynia (only cameras with live images), EismoInfo LT (LKS-94 -> WGS84),
// Digitraffic FI WeatherCams, Vegagerdin IS, local OSM webcams, and optional Windy v3.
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
	matched := make([]scoredCam, 0, 256)
	for _, c := range cams {
		if !bbox.Contains(c.Lon, c.Lat) {
			continue
		}
		d := (c.Lon-cLon)*(c.Lon-cLon) + (c.Lat-cLat)*(c.Lat-cLat)
		matched = append(matched, scoredCam{cam: c, dist: d})
	}

	const maxCams = 1500
	if len(matched) > maxCams {
		sort.Slice(matched, func(i, j int) bool { return matched[i].dist < matched[j].dist })
		matched = matched[:maxCams]
	}

	features := make([]GeoJSONFeature, 0, len(matched))
	for _, item := range matched {
		c := item.cam
		hasSnapshot := c.ImageURL != "" || c.TristarID > 0
		if !hasSnapshot && c.EmbedURL == "" {
			continue
		}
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
				"id":              c.ID,
				"name":            c.Name,
				"road":            c.Road,
				"source":          c.Source,
				"has_snapshot":    hasSnapshot,
				"snapshot_url":    proxyURL,
				"image_proxy_url": proxyURL,
				"embed_url":       c.EmbedURL,
				"external_url":    c.ExternalURL,
				"page_url":        c.ExternalURL,
				"updated_at":      c.UpdatedAt,
			},
		})
	}

	w.Header().Set("Cache-Control", "public, max-age=120")
	httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   "Open Data Road Cameras (EismoInfo / Digitraffic / Vegagerdin / TRISTAR / OSM)",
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
	if cam.TristarID > 0 {
		if resolved, err := s.resolveTristarImageURL(ctx, cam.TristarID); err == nil && resolved != "" {
			imgURL = resolved
		}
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
	for _, raw := range []string{s.tristarGdynia, s.eismoinfoURL, s.vegagerdinURL, s.digitrafficRoad, s.windyBase} {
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

		wg.Add(5)
		go func() { defer wg.Done(); appendCams(s.fetchTristarGdyniaCameras(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchEismoInfoCameras(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchDigitrafficWeathercams(ctx)) }()
		go func() { defer wg.Done(); appendCams(s.fetchVegagerdinCameras(ctx)) }()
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

// fetchTristarGdyniaCameras cross-references ZDiZ Gdynia's camera catalog against
// /rest/camera_images so only cameras currently publishing live snapshots are shown.
func (s *Service) fetchTristarGdyniaCameras(ctx context.Context) []cameraEntry {
	if s.tristarGdynia == "" {
		return nil
	}
	var liveImgs []tristarImageData
	if err := s.fetchJSON(ctx, s.tristarGdynia+"/rest/camera_images", nil, &liveImgs); err != nil || len(liveImgs) == 0 {
		// ZDiZ Gdynia currently serves [] on /rest/camera_images & /rest/camera_image_data;
		// avoid polluting the map with broken pins until live snapshots resume.
		return nil
	}
	imgByCamID := make(map[int]tristarImageData, len(liveImgs))
	for _, img := range liveImgs {
		if img.CameraID > 0 && strings.TrimSpace(img.ImageURL) != "" {
			imgByCamID[img.CameraID] = img
		}
	}
	if len(imgByCamID) == 0 {
		return nil
	}

	var resp tristarCamerasResp
	if err := s.fetchJSON(ctx, s.tristarGdynia+"/rest/cameras", nil, &resp); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(imgByCamID))
	for _, c := range resp.Cameras {
		img, hasLive := imgByCamID[c.ID]
		if !hasLive || len(c.Location.Coordinates) < 2 {
			continue
		}
		lon, lat := c.Location.Coordinates[0], c.Location.Coordinates[1]
		if !validLonLat(lon, lat) {
			continue
		}
		updatedAt := strings.TrimSpace(img.InsertTime)
		if updatedAt == "" {
			updatedAt = c.LastUpdate
		}
		out = append(out, cameraEntry{
			ID:        fmt.Sprintf("tristar-gdynia:%d", c.ID),
			Name:      strings.TrimSpace(c.Name),
			Road:      "Gdynia TRISTAR",
			Lon:       lon,
			Lat:       lat,
			Source:    "TRISTAR Gdynia (ZDiZ)",
			ImageURL:  joinBase(s.tristarGdynia, img.ImageURL),
			TristarID: c.ID,
			UpdatedAt: updatedAt,
		})
	}
	return out
}

func (s *Service) fetchEismoInfoCameras(ctx context.Context) []cameraEntry {
	if s.eismoinfoURL == "" {
		return nil
	}
	var rows []eismoinfoCamRow
	if err := s.fetchJSON(ctx, s.eismoinfoURL, nil, &rows); err != nil {
		return nil
	}
	out := make([]cameraEntry, 0, len(rows))
	for _, r := range rows {
		lon, lat := r.Lng, r.Lat
		if !validLonLat(lon, lat) && r.X > 100000 && r.Y > 5000000 {
			lon, lat = lks94ToWGS84(r.X, r.Y)
		}
		if !validLonLat(lon, lat) {
			continue
		}
		imgURL := strings.TrimSpace(r.Image)
		if imgURL == "" {
			continue
		}
		updatedAt := ""
		if r.DateMs > 0 {
			updatedAt = time.UnixMilli(r.DateMs).UTC().Format("2006-01-02 15:04 UTC")
		}
		out = append(out, cameraEntry{
			ID:        fmt.Sprintf("eismoinfo:%d", r.ID),
			Name:      strings.TrimSpace(r.Name),
			Road:      strings.TrimSpace(r.RoadNr + " " + r.RoadName),
			Lon:       lon,
			Lat:       lat,
			Source:    "EismoInfo (LT)",
			ImageURL:  imgURL,
			UpdatedAt: updatedAt,
		})
	}
	return out
}

// lks94ToWGS84 converts Lithuanian LKS-94 / TM (EPSG:3346) easting/northing coordinates
// (GRS80 ellipsoid, lon0=24°E, k0=0.9998, FE=500000, FN=0) to WGS-84 (lon, lat) degrees.
func lks94ToWGS84(easting, northing float64) (lon, lat float64) {
	const (
		a    = 6378137.0
		f    = 1.0 / 298.257222101
		k0   = 0.9998
		lon0 = 24.0 * math.Pi / 180.0
	)
	e2 := 2*f - f*f
	ep2 := e2 / (1 - e2)
	x := easting - 500000.0
	y := northing

	M := y / k0
	sqrt1MinusE2 := math.Sqrt(1 - e2)
	e1 := (1 - sqrt1MinusE2) / (1 + sqrt1MinusE2)
	mu := M / (a * (1 - e2/4 - 3*e2*e2/64 - 5*e2*e2*e2/256))

	e1Sq := e1 * e1
	e1Cu := e1Sq * e1
	e1Qu := e1Sq * e1Sq
	phi1 := mu +
		(3*e1/2-27*e1Cu/32)*math.Sin(2*mu) +
		(21*e1Sq/16-55*e1Qu/32)*math.Sin(4*mu) +
		(151*e1Cu/96)*math.Sin(6*mu) +
		(1097*e1Qu/512)*math.Sin(8*mu)

	sinP := math.Sin(phi1)
	cosP := math.Cos(phi1)
	tanP := math.Tan(phi1)
	denom := 1 - e2*sinP*sinP
	N1 := a / math.Sqrt(denom)
	T1 := tanP * tanP
	C1 := ep2 * cosP * cosP
	R1 := a * (1 - e2) / math.Pow(denom, 1.5)
	D := x / (N1 * k0)

	D2 := D * D
	D3 := D2 * D
	D4 := D2 * D2
	D5 := D4 * D
	D6 := D4 * D2

	latRad := phi1 - (N1*tanP/R1)*(D2/2-
		(5+3*T1+10*C1-4*C1*C1-9*ep2)*D4/24+
		(61+90*T1+298*C1+45*T1*T1-252*ep2-3*C1*C1)*D6/720)

	lonRad := lon0 + (D-
		(1+2*T1+C1)*D3/6+
		(5-2*C1+28*T1-3*C1*C1+8*ep2+24*T1*T1)*D5/120)/cosP

	return lonRad * 180.0 / math.Pi, latRad * 180.0 / math.Pi
}

func (s *Service) fetchDigitrafficWeathercams(ctx context.Context) []cameraEntry {
	if s.digitrafficRoad == "" {
		return nil
	}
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
		presetID := ""
		for _, p := range f.Properties.Presets {
			if p.InCollection && strings.TrimSpace(p.ID) != "" {
				presetID = strings.TrimSpace(p.ID)
				break
			}
		}
		if presetID == "" {
			// Fallback if station lacks presets array (e.g. minimal payloads)
			if len(f.Properties.Presets) == 0 {
				presetID = f.ID + "01"
			} else {
				continue
			}
		}
		name := strings.ReplaceAll(strings.TrimSpace(f.Properties.Name), "_", " ")
		if name == "" {
			name = "Kamera drogowa " + f.ID
		}
		out = append(out, cameraEntry{
			ID:        "digitraffic:" + f.ID,
			Name:      name,
			Road:      "Fintraffic Road",
			Lon:       lon,
			Lat:       lat,
			Source:    "Fintraffic Digitraffic WeatherCam",
			ImageURL:  fmt.Sprintf("https://weathercam.digitraffic.fi/%s.jpg", presetID),
			UpdatedAt: strings.TrimSpace(f.Properties.DataUpdatedTime),
		})
	}
	return out
}

func (s *Service) fetchVegagerdinCameras(ctx context.Context) []cameraEntry {
	if s.vegagerdinURL == "" {
		return nil
	}
	var rows []vegagerdinCamRow
	if err := s.fetchJSON(ctx, s.vegagerdinURL, nil, &rows); err != nil {
		return nil
	}
	seenStation := make(map[int]bool, len(rows))
	out := make([]cameraEntry, 0, len(rows))
	for i, r := range rows {
		if !validLonLat(r.Lon, r.Lat) || strings.TrimSpace(r.ImageURL) == "" {
			continue
		}
		// Keep one primary viewpoint per station to avoid overlapping pins at identical coordinates
		if r.StationID > 0 {
			if seenStation[r.StationID] {
				continue
			}
			seenStation[r.StationID] = true
		}
		name := strings.TrimSpace(r.Name)
		if r.Desc != "" && !strings.EqualFold(r.Desc, name) {
			name = strings.TrimSpace(name + " — " + r.Desc)
		}
		if name == "" {
			name = fmt.Sprintf("Vegagerðin %d", r.StationID)
		}
		out = append(out, cameraEntry{
			ID:       fmt.Sprintf("vegagerdin:%d:%d", r.StationID, i),
			Name:     name,
			Road:     strings.TrimSpace(r.RoadNr + " " + r.RoadName),
			Lon:      r.Lon,
			Lat:      r.Lat,
			Source:   "Vegagerðin (IS)",
			ImageURL: strings.TrimSpace(r.ImageURL),
		})
	}
	return out
}

var (
	reWebcameraSlug      = regexp.MustCompile(`^[a-z0-9-]+$`)
	reNadmorskiKameryID  = regexp.MustCompile(`^/kamery/(\d+)(?:[/-](.+?))?(?:\.html)?$`)
	reNadmorskiIndivSlug = regexp.MustCompile(`^/individual/([a-z0-9-]+)$`)
	reDigitsOnly         = regexp.MustCompile(`^\d+$`)
	reIPCamAlias         = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

func humanizeCameraSlug(slug string) string {
	s := strings.TrimSpace(strings.TrimSuffix(slug, ".html"))
	s = strings.NewReplacer("-", " ", "_", " ", "/", " ").Replace(s)
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return ""
	}
	// Deduplicate repeated trailing city word (e.g. "jurata molo jurata" -> "Jurata Molo")
	if len(parts) >= 3 && strings.EqualFold(parts[0], parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	for i, p := range parts {
		runes := []rune(strings.ToLower(p))
		if len(runes) > 0 {
			runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
		}
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func parseNadmorskiWebsiteSlug(websiteURL string) string {
	u, err := url.Parse(strings.TrimSpace(websiteURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "nadmorski24.pl" && host != "www.nadmorski24.pl" {
		return ""
	}
	if m := reNadmorskiKameryID.FindStringSubmatch(strings.TrimSpace(u.Path)); len(m) >= 3 && m[2] != "" {
		return humanizeCameraSlug(m[2])
	}
	return ""
}

// resolveOSMWebcamPreview resolves known live snapshot or embeddable player URLs
// from OpenStreetMap webcam tags. Returns empty imageURL & embedURL for dead or
// unviewable pages so they are excluded from the map.
func resolveOSMWebcamPreview(webcamURL, websiteURL string) (imageURL, embedURL, derivedName, sourceLabel, canonicalExtURL string) {
	candidates := []string{strings.TrimSpace(webcamURL), strings.TrimSpace(websiteURL)}
	for _, raw := range candidates {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		host := strings.ToLower(u.Hostname())
		// 1. *.webcamera.pl -> direct live JPEG snapshot via static.webcamera.pl
		if strings.HasSuffix(host, ".webcamera.pl") {
			slug := strings.TrimSuffix(host, ".webcamera.pl")
			if slug != "" && slug != "www" && slug != "webstream1" && reWebcameraSlug.MatchString(slug) {
				return "https://static.webcamera.pl/camsbig/" + slug + ".jpg",
					"",
					humanizeCameraSlug(slug),
					"WebCamera.pl",
					"https://" + slug + ".webcamera.pl/"
			}
		}
		// 2. player.nadmorski24.pl/_camera?id=<N>
		if host == "player.nadmorski24.pl" {
			if strings.HasPrefix(u.Path, "/_camera") {
				id := strings.TrimSpace(u.Query().Get("id"))
				if reDigitsOnly.MatchString(id) {
					embed := "https://player.nadmorski24.pl/_camera?id=" + id
					ext := embed
					name := parseNadmorskiWebsiteSlug(websiteURL)
					if wu, errW := url.Parse(strings.TrimSpace(websiteURL)); errW == nil &&
						(strings.EqualFold(wu.Hostname(), "nadmorski24.pl") || strings.EqualFold(wu.Hostname(), "www.nadmorski24.pl")) {
						ext = strings.TrimSpace(websiteURL)
					}
					return "", embed, name, "Nadmorski24 (Live)", ext
				}
			}
			if m := reNadmorskiIndivSlug.FindStringSubmatch(strings.ToLower(strings.TrimRight(u.Path, "/"))); len(m) == 2 {
				embed := "https://player.nadmorski24.pl/individual/" + m[1]
				return "", embed, humanizeCameraSlug(m[1]), "Nadmorski24 (Live)", embed
			}
		}
		// 3. (www.)nadmorski24.pl/kamery/<N>/<slug>.html or /kamery/<N>-<slug>
		if host == "nadmorski24.pl" || host == "www.nadmorski24.pl" {
			if m := reNadmorskiKameryID.FindStringSubmatch(strings.TrimSpace(u.Path)); len(m) >= 2 && reDigitsOnly.MatchString(m[1]) {
				embed := "https://player.nadmorski24.pl/_camera?id=" + m[1]
				name := ""
				if len(m) >= 3 && m[2] != "" {
					name = humanizeCameraSlug(m[2])
				}
				return "", embed, name, "Nadmorski24 (Live)", raw
			}
		}
		// 4. g0..g9.ipcamlive.com/player/player.php?alias=<ALIAS>
		if (host == "ipcamlive.com" || strings.HasSuffix(host, ".ipcamlive.com")) && strings.HasPrefix(u.Path, "/player/player.php") {
			alias := strings.TrimSpace(u.Query().Get("alias"))
			if reIPCamAlias.MatchString(alias) {
				embed := "https://" + host + "/player/player.php?alias=" + alias
				return "", embed, "", "IPCamLive (Live)", embed
			}
		}
		// 5. Direct HTTPS snapshot image from allowlisted hosts (.jpg/.jpeg/.png)
		lowerPath := strings.ToLower(u.Path)
		if u.Scheme == "https" &&
			(strings.HasSuffix(lowerPath, ".jpg") || strings.HasSuffix(lowerPath, ".jpeg") || strings.HasSuffix(lowerPath, ".png")) &&
			isAllowedCameraImageURL(raw, nil) {
			return raw, "", "", "OpenStreetMap (" + host + ")", raw
		}
	}
	return "", "", "", "", ""
}

func (s *Service) fetchOSMWebcams(ctx context.Context) []cameraEntry {
	if s.pool == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT osm_id, COALESCE(name, ''), ST_X(ST_Centroid(geom)), ST_Y(ST_Centroid(geom)),
		       COALESCE(tags->>'contact:webcam', tags->>'url:webcam', tags->>'url', tags->>'website', ''),
		       COALESCE(tags->>'contact:website', tags->>'website', ''),
		       COALESCE(tags->>'operator', ''),
		       COALESCE(tags->>'description', ''),
		       COALESCE(tags->>'fixme', ''),
		       COALESCE(tags->>'note:pl', tags->>'note', '')
		FROM osm_infrastructure
		WHERE category = 'webcam'
		LIMIT 5000
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []cameraEntry
	for rows.Next() {
		var id int64
		var name, webcamURL, websiteURL, operator, desc, fixme, note string
		var lon, lat float64
		if err := rows.Scan(&id, &name, &lon, &lat, &webcamURL, &websiteURL, &operator, &desc, &fixme, &note); err != nil {
			continue
		}
		if !validLonLat(lon, lat) {
			continue
		}
		metaText := strings.ToLower(name + " " + desc + " " + fixme + " " + note)
		if strings.Contains(metaText, "nie jest transmitowany") ||
			strings.Contains(metaText, "nie działa") ||
			strings.Contains(metaText, "nadal istnieje") ||
			strings.Contains(metaText, "offline") {
			continue
		}
		imgURL, embedURL, derivedName, sourceLabel, extURL := resolveOSMWebcamPreview(webcamURL, websiteURL)
		if imgURL == "" && embedURL == "" {
			continue
		}
		displayName := strings.TrimSpace(name)
		if displayName == "" {
			displayName = derivedName
		}
		opClean := strings.TrimSpace(operator)
		if opClean != "" && !strings.HasPrefix(strings.ToLower(opClean), "http://") && !strings.HasPrefix(strings.ToLower(opClean), "https://") {
			if displayName == "" {
				displayName = opClean
			} else if !strings.Contains(strings.ToLower(displayName), strings.ToLower(opClean)) {
				displayName = fmt.Sprintf("%s (%s)", displayName, opClean)
			}
		}
		if displayName == "" {
			displayName = "Kamera na żywo"
		}
		if sourceLabel == "" {
			sourceLabel = "OpenStreetMap"
		}
		out = append(out, cameraEntry{
			ID:          "osm-webcam:" + strconv.FormatInt(id, 10),
			Name:        displayName,
			Lon:         lon,
			Lat:         lat,
			Source:      sourceLabel,
			ImageURL:    imgURL,
			EmbedURL:    embedURL,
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
