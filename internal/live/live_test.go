package live

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestHandleAircraftWithFallback(t *testing.T) {
	badPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer badPrimary.Close()

	goodFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ac":[{"hex":"48ae01","flight":"LOT123 ","r":"SP-LVA","t":"B38M","lat":54.38,"lon":18.46,"alt_baro":12000,"gs":320.5,"track":275.0,"baro_rate":-500,"squawk":"2345"}]}`))
	}))
	defer goodFallback.Close()

	svc := NewService(nil, Options{})
	svc.adsbLolBase = badPrimary.URL
	svc.adsbFiBase = goodFallback.URL

	req := httptest.NewRequest(http.MethodGet, "/api/live/aircraft?lat=54.35&lon=18.65&dist_nm=100", nil)
	rec := httptest.NewRecorder()
	svc.HandleAircraft(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var fc GeoJSONFeatureCollection
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if fc.Count != 1 || fc.Features[0].Properties["callsign"] != "LOT123" {
		t.Fatalf("unexpected aircraft response: %+v", fc)
	}
}

func TestHandleAircraftBBoxMultiCellTilingAndGlobalOpenSky(t *testing.T) {
	var adsbHits atomic.Int32
	adsbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		adsbHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		// Return two distinct aircraft on opposite corners of Poland + one outside bbox
		_, _ = w.Write([]byte(`{"ac":[
			{"hex":"48ae01","flight":"LOT100 ","lat":54.38,"lon":18.46,"alt_baro":12000,"gs":320,"track":270},
			{"hex":"48ae02","flight":"RYR200 ","lat":50.08,"lon":19.78,"alt_baro":28000,"gs":410,"track":90},
			{"hex":"48ae99","flight":"OUTSIDE","lat":42.00,"lon":5.00,"alt_baro":35000,"gs":450,"track":180}
		]}`))
	}))
	defer adsbSrv.Close()

	var openSkyHits atomic.Int32
	openSkySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openSkyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Rate-Limit-Remaining", "350")
		_, _ = w.Write([]byte(`{"time":1700000000,"states":[
			["48ae01","LOT100  ","Poland",1700000000,1700000000,18.46,54.38,10000,false,230,270,0],
			["3c6444","DLH500  ","Germany",1700000000,1700000000,8.57,50.03,9500,false,210,120,0],
			["a00001","UAL900  ","USA",1700000000,1700000000,-73.78,40.64,11000,false,240,60,0]
		]}`))
	}))
	defer openSkySrv.Close()

	svc := NewService(nil, Options{})
	svc.adsbLolBase = adsbSrv.URL
	svc.adsbFiBase = adsbSrv.URL
	svc.openSkyBase = openSkySrv.URL

	// 1. Country-level bbox (all of Poland: > 240 NM half-diag, <= 6 cells) -> multi-cell ADS-B tiling, deduplicated & filtered to bbox
	recPL := httptest.NewRecorder()
	svc.HandleAircraft(recPL, httptest.NewRequest(http.MethodGet, "/api/live/aircraft?bbox=14.0,49.0,24.0,55.0", nil))
	if recPL.Code != http.StatusOK {
		t.Fatalf("Poland bbox expected 200, got %d: %s", recPL.Code, recPL.Body.String())
	}
	var fcPL GeoJSONFeatureCollection
	if err := json.Unmarshal(recPL.Body.Bytes(), &fcPL); err != nil {
		t.Fatalf("decode PL: %v", err)
	}
	if fcPL.Count != 2 || adsbHits.Load() < 2 {
		t.Fatalf("expected 2 deduplicated aircraft across multi-cell Poland grid (hits=%d), got %+v", adsbHits.Load(), fcPL)
	}

	// 2. Continental Europe bbox (> 6 cells) -> uses global cached OpenSky snapshot & filters out USA plane
	recEU := httptest.NewRecorder()
	svc.HandleAircraft(recEU, httptest.NewRequest(http.MethodGet, "/api/live/aircraft?bbox=-10.0,35.0,35.0,68.0", nil))
	if recEU.Code != http.StatusOK {
		t.Fatalf("Europe bbox expected 200, got %d: %s", recEU.Code, recEU.Body.String())
	}
	var fcEU GeoJSONFeatureCollection
	if err := json.Unmarshal(recEU.Body.Bytes(), &fcEU); err != nil {
		t.Fatalf("decode EU: %v", err)
	}
	if fcEU.Count != 2 || fcEU.Source != "OpenSky Network" {
		t.Fatalf("expected 2 European aircraft from OpenSky, got %+v", fcEU)
	}

	// 3. Second continental call must hit the in-memory global OpenSky cache (openSkyHits stays 1)
	recEU2 := httptest.NewRecorder()
	svc.HandleAircraft(recEU2, httptest.NewRequest(http.MethodGet, "/api/live/aircraft?bbox=-90.0,20.0,40.0,70.0", nil))
	if recEU2.Code != http.StatusOK || openSkyHits.Load() != 1 {
		t.Fatalf("expected global OpenSky cache hit (hits=1), got status=%d hits=%d", recEU2.Code, openSkyHits.Load())
	}
}

func TestHandleShipsJoinsVesselMetadataAndFiltersBBox(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/locations" {
			_, _ = w.Write([]byte(`{"features":[
				{"mmsi":261001000,"geometry":{"coordinates":[18.66,54.41]},"properties":{"mmsi":261001000,"sog":12.5,"cog":45.0,"heading":44,"navStat":0}},
				{"mmsi":999999999,"geometry":{"coordinates":[29.0,65.0]},"properties":{"mmsi":999999999,"sog":5.0,"cog":90,"heading":90,"navStat":0}}
			]}`))
			return
		}
		_, _ = w.Write([]byte(`[{"mmsi":261001000,"name":"STENA SPIRIT","callSign":"C6ZS","shipType":60,"destination":"GDYNIA","draught":65}]`))
	}))
	defer srv.Close()

	svc := NewService(nil, Options{})
	svc.openWatersBase = ""
	svc.digitrafficAIS = srv.URL

	req := httptest.NewRequest(http.MethodGet, "/api/live/ships?bbox=18.0,54.0,19.5,55.0", nil)
	rec := httptest.NewRecorder()
	svc.HandleShips(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var fc GeoJSONFeatureCollection
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if fc.Count != 1 || fc.Features[0].Properties["name"] != "STENA SPIRIT" {
		t.Fatalf("expected 1 filtered ship STENA SPIRIT, got %+v", fc)
	}
}

func TestHandleShipsOpenWatersPrimaryTileProxyAndDetail(t *testing.T) {
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte("fake-mvt-protobuf-payload"))
	_ = gzw.Close()
	gzippedTile := gzBuf.Bytes()

	tileCalls := 0
	owSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/vessels":
			w.Header().Set("Content-Type", "application/geo+json")
			_, _ = w.Write([]byte(`{"type":"FeatureCollection","features":[
				{"type":"Feature","id":261021390,"geometry":{"type":"Point","coordinates":[18.66,54.41]},"properties":{"mmsi":261021390,"name":"GDANSK EXPRESS","callsign":"SP1234","flag":"PL","type":70,"sog":11.2,"cog":320,"heading":318,"nav_status":0,"destination":"GDANSK","draught":6.4,"length":140,"beam":22,"source":"aishub"}}
			]}`))
		case "/v1/vessels/261021390":
			w.Header().Set("Content-Type", "application/geo+json")
			_, _ = w.Write([]byte(`{"type":"Feature","id":261021390,"geometry":{"type":"Point","coordinates":[18.66,54.41]},"properties":{"mmsi":261021390,"name":"GDANSK EXPRESS","callsign":"SP1234","imo":9876543,"flag":"PL","type":70,"sog":11.2,"cog":320,"heading":318,"nav_status":0,"destination":"GDANSK","eta":"12-10 08:00","near":"Gdańsk, Poland","draught":6.4,"length":140,"beam":22,"source":"aishub"}}`))
		case "/v1/vessels/261021390/track":
			w.Header().Set("Content-Type", "application/geo+json")
			_, _ = w.Write([]byte(`{"type":"Feature","geometry":{"type":"LineString","coordinates":[[18.60,54.45],[18.66,54.41]]},"properties":{"mmsi":261021390}}`))
		case "/v1/vessels/tiles/5/17/10":
			tileCalls++
			w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(gzippedTile)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer owSrv.Close()

	svc := NewService(nil, Options{})
	svc.openWatersBase = owSrv.URL
	svc.digitrafficAIS = ""

	// 1. GeoJSON endpoint with oversized bbox clamps cleanly and returns Gdansk ship
	rec := httptest.NewRecorder()
	svc.HandleShips(rec, httptest.NewRequest(http.MethodGet, "/api/live/ships?bbox=5.0,45.0,32.0,66.0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var fc GeoJSONFeatureCollection
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if fc.Count != 1 || fc.Features[0].Properties["flag"] != "PL" || fc.Features[0].Properties["destination"] != "GDANSK" {
		t.Fatalf("unexpected Open Waters response: %+v", fc)
	}

	// 2. Vector tile proxy: gzip passthrough + LRU cache hit + transparent gunzip
	makeTileReq := func(z, x, y, acceptEnc string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/live/ships/tiles/"+z+"/"+x+"/"+y+".pbf", nil)
		if acceptEnc != "" {
			req.Header.Set("Accept-Encoding", acceptEnc)
		}
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("z", z)
		rctx.URLParams.Add("x", x)
		rctx.URLParams.Add("y", y)
		return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	}

	tRec1 := httptest.NewRecorder()
	svc.HandleShipTile(tRec1, makeTileReq("5", "17", "10", "gzip"))
	if tRec1.Code != http.StatusOK || tRec1.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected 200 gzipped tile, got %d ce=%q", tRec1.Code, tRec1.Header().Get("Content-Encoding"))
	}

	tRec2 := httptest.NewRecorder()
	svc.HandleShipTile(tRec2, makeTileReq("5", "17", "10", ""))
	if tRec2.Code != http.StatusOK || tRec2.Header().Get("Content-Encoding") != "" || tRec2.Body.String() != "fake-mvt-protobuf-payload" {
		t.Fatalf("expected cached gunzipped payload, got %d body=%q", tRec2.Code, tRec2.Body.String())
	}
	if tileCalls != 1 {
		t.Fatalf("expected tile LRU cache hit (1 upstream call), got %d", tileCalls)
	}

	tRecBad := httptest.NewRecorder()
	svc.HandleShipTile(tRecBad, makeTileReq("19", "0", "0", "gzip"))
	if tRecBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for z=19, got %d", tRecBad.Code)
	}

	// 3. Single vessel detail endpoint
	dReq := httptest.NewRequest(http.MethodGet, "/api/live/ships/vessel/261021390", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("mmsi", "261021390")
	dReq = dReq.WithContext(context.WithValue(dReq.Context(), chi.RouteCtxKey, rctx))
	dRec := httptest.NewRecorder()
	svc.HandleShipDetail(dRec, dReq)
	if dRec.Code != http.StatusOK {
		t.Fatalf("expected 200 detail, got %d: %s", dRec.Code, dRec.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(dRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail["near"] != "Gdańsk, Poland" || detail["destination"] != "GDANSK" {
		t.Fatalf("unexpected ship detail: %+v", detail)
	}

	// 4. Vessel voyage track proxy
	trReq := httptest.NewRequest(http.MethodGet, "/api/live/ships/vessel/261021390/track", nil)
	trCtx := chi.NewRouteContext()
	trCtx.URLParams.Add("mmsi", "261021390")
	trReq = trReq.WithContext(context.WithValue(trReq.Context(), chi.RouteCtxKey, trCtx))
	trRec := httptest.NewRecorder()
	svc.HandleShipTrack(trRec, trReq)
	if trRec.Code != http.StatusOK {
		t.Fatalf("expected 200 track, got %d: %s", trRec.Code, trRec.Body.String())
	}
	var trackObj map[string]any
	if err := json.Unmarshal(trRec.Body.Bytes(), &trackObj); err != nil {
		t.Fatalf("decode track: %v", err)
	}
	geomObj, _ := trackObj["geometry"].(map[string]any)
	if geomObj["type"] != "LineString" {
		t.Fatalf("expected LineString track geometry, got %+v", trackObj)
	}
}

func TestCameraImageProxyRejectsUnknownIDAndDisallowedHost(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10})
	}))
	defer imgSrv.Close()

	svc := NewService(nil, Options{})
	svc.eismoinfoURL = imgSrv.URL + "/camera-info-table"

	// 1. Unknown ID -> 404
	rec1 := httptest.NewRecorder()
	svc.HandleCameraImage(rec1, httptest.NewRequest(http.MethodGet, "/api/live/camera-image?id=missing", nil))
	if rec1.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown id, got %d", rec1.Code)
	}

	// 2. Disallowed internal host -> 403 SSRF block
	svc.camsMu.Lock()
	svc.camsByID["ssrf-test"] = cameraEntry{ID: "ssrf-test", ImageURL: "http://169.254.169.254/latest/meta-data/"}
	svc.camsByID["valid-cam"] = cameraEntry{ID: "valid-cam", ImageURL: imgSrv.URL + "/frame.jpg"}
	svc.camsMu.Unlock()

	rec2 := httptest.NewRecorder()
	svc.HandleCameraImage(rec2, httptest.NewRequest(http.MethodGet, "/api/live/camera-image?id=ssrf-test", nil))
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed host, got %d", rec2.Code)
	}

	// 3. Registered camera on allowlisted host -> 200 image/jpeg
	rec3 := httptest.NewRecorder()
	svc.HandleCameraImage(rec3, httptest.NewRequest(http.MethodGet, "/api/live/camera-image?id=valid-cam", nil))
	if rec3.Code != http.StatusOK || rec3.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected 200 image/jpeg, got %d ct=%s", rec3.Code, rec3.Header().Get("Content-Type"))
	}
}

func TestHandleCamerasFiltersDeadTristarAndDecodesEismoInfoLKS94(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/cameras":
			_, _ = w.Write([]byte(`{"cameras":[{"id":11003,"name":"Dead Cam","location":{"coordinates":[18.45,54.54]},"lastUpdate":"2018-09-01 01:20:00"}]}`))
		case "/rest/camera_images":
			_, _ = w.Write([]byte(`[]`))
		case "/camera-info-table":
			// Vilnius A1 10,04 in LKS-94 (EPSG:3346) -> ~54.64 N, ~25.18 E
			_, _ = w.Write([]byte(`[{"id":72,"name":"Vilnius A1 10,04","roadName":"Vilnius-Kaunas","roadNr":"A1","date":1796850042000,"image":"https://eismoinfo.lt/eismoinfo-backend/image-provider/camera/last?id=72","x":576154,"y":6056867}]`))
		case "/weathercam/v1/stations":
			_, _ = w.Write([]byte(`{"features":[{"id":"C01503","geometry":{"coordinates":[23.99,60.05]},"properties":{"name":"kt51_Inkoo","dataUpdatedTime":"2026-12-09T15:25:35Z","presets":[{"id":"C0150302","inCollection":true}]}}]}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{})
	svc.tristarGdynia = srv.URL
	svc.eismoinfoURL = srv.URL + "/camera-info-table"
	svc.digitrafficRoad = srv.URL
	svc.vegagerdinURL = ""

	rec := httptest.NewRecorder()
	svc.HandleCameras(rec, httptest.NewRequest(http.MethodGet, "/api/live/cameras?bbox=17.0,53.0,27.0,62.0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var fc GeoJSONFeatureCollection
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Dead TRISTAR camera must be excluded; EismoInfo (projected from LKS-94) and Digitraffic must be included
	if fc.Count != 2 {
		t.Fatalf("expected 2 working cameras (EismoInfo + Digitraffic, excluding dead TRISTAR), got %d: %+v", fc.Count, fc.Features)
	}
	var sawLT, sawFI bool
	for _, f := range fc.Features {
		if f.ID == "eismoinfo:72" {
			sawLT = true
			lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
			if lon < 25.1 || lon > 25.3 || lat < 54.5 || lat > 54.75 {
				t.Fatalf("LKS-94 projection out of expected Vilnius range: lon=%f lat=%f", lon, lat)
			}
			if f.Properties["snapshot_url"] == "" || f.Properties["image_proxy_url"] == "" {
				t.Fatalf("expected snapshot_url and image_proxy_url on eismoinfo camera, got %+v", f.Properties)
			}
		}
		if f.ID == "digitraffic:C01503" {
			sawFI = true
		}
	}
	if !sawLT || !sawFI {
		t.Fatalf("missing expected camera sources: sawLT=%v sawFI=%v", sawLT, sawFI)
	}
}

func TestResolveOSMWebcamPreview(t *testing.T) {
	img, emb, name, src, ext := resolveOSMWebcamPreview("https://jurata-plaza.webcamera.pl/", "https://www.kamera.bryza.pl/")
	if img != "https://static.webcamera.pl/camsbig/jurata-plaza.jpg" || emb != "" || name != "Jurata Plaza" || src != "WebCamera.pl" || ext != "https://jurata-plaza.webcamera.pl/" {
		t.Fatalf("unexpected webcamera.pl result: img=%q emb=%q name=%q src=%q ext=%q", img, emb, name, src, ext)
	}

	img, emb, name, src, ext = resolveOSMWebcamPreview("https://player.nadmorski24.pl/_camera?id=23&ad=true", "https://nadmorski24.pl/kamery/23-jurata-molo-jurata")
	if img != "" || emb != "https://player.nadmorski24.pl/_camera?id=23" || name != "Jurata Molo" || src != "Nadmorski24 (Live)" || ext != "https://nadmorski24.pl/kamery/23-jurata-molo-jurata" {
		t.Fatalf("unexpected nadmorski24 player result: img=%q emb=%q name=%q src=%q ext=%q", img, emb, name, src, ext)
	}

	img, emb, name, src, _ = resolveOSMWebcamPreview("http://www.nadmorski24.pl/kamery/65/krokowa-rondo.html", "")
	if img != "" || emb != "https://player.nadmorski24.pl/_camera?id=65" || name != "Krokowa Rondo" || src != "Nadmorski24 (Live)" {
		t.Fatalf("unexpected nadmorski24 kamery page result: img=%q emb=%q name=%q src=%q", img, emb, name, src)
	}

	// Dead .swf rescued via website=https://rowy.webcamera.pl/
	img, emb, name, _, _ = resolveOSMWebcamPreview("http://webstream1.webcamera.pl/playerFBv6.swf?config=ustka_cam_3c3492", "https://rowy.webcamera.pl/")
	if img != "https://static.webcamera.pl/camsbig/rowy.jpg" || emb != "" || name != "Rowy" {
		t.Fatalf("expected rowy.webcamera.pl fallback, got img=%q emb=%q name=%q", img, emb, name)
	}

	// IPCamLive embed
	img, emb, _, src, _ = resolveOSMWebcamPreview("https://g0.ipcamlive.com/player/player.php?alias=5b72c96b08c8c", "")
	if img != "" || emb != "https://g0.ipcamlive.com/player/player.php?alias=5b72c96b08c8c" || src != "IPCamLive (Live)" {
		t.Fatalf("unexpected ipcamlive result: img=%q emb=%q src=%q", img, emb, src)
	}

	// Unviewable / dead URLs must return empty image & embed
	for _, bad := range []string{
		"https://lookcam.com/jastarnia",
		"https://www.popler.tv/wirtualnyhel1",
		"http://webstream1.webcamera.pl/playerFBv6.swf?config=dead",
	} {
		if i, e, _, _, _ := resolveOSMWebcamPreview(bad, ""); i != "" || e != "" {
			t.Errorf("expected unviewable URL %q to be rejected, got img=%q emb=%q", bad, i, e)
		}
	}
}

func TestHandleRadarAndIncidents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/weather-maps.json":
			_, _ = w.Write([]byte(`{"version":"2.0","generated":1700000000,"host":"https://tilecache.rainviewer.com","radar":{"past":[{"time":1700000000,"path":"/v2/radar/abc"}]}}`))
		case "/A1/services/warning":
			_, _ = w.Write([]byte(`{"warning":[{"identifier":"w1","title":"Stau A1","subtitle":"A -> B","point":"54.1,18.5","isBlocked":"true","description":["Korek 3km"]}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{})
	svc.rainviewerURL = srv.URL + "/weather-maps.json"
	svc.autobahnBase = srv.URL
	svc.digitrafficRoad = srv.URL
	svc.gdanskBskURL = srv.URL + "/bsk.json"

	recRadar := httptest.NewRecorder()
	svc.HandleRadar(recRadar, httptest.NewRequest(http.MethodGet, "/api/live/radar", nil))
	if recRadar.Code != http.StatusOK {
		t.Fatalf("radar expected 200, got %d", recRadar.Code)
	}
	var radarResp map[string]any
	if err := json.Unmarshal(recRadar.Body.Bytes(), &radarResp); err != nil {
		t.Fatalf("decode radar: %v", err)
	}
	if radarResp["latest_tile_url"] != "https://tilecache.rainviewer.com/v2/radar/abc/512/{z}/{x}/{y}/2/1_1.png" {
		t.Fatalf("unexpected radar tile url: %v", radarResp["latest_tile_url"])
	}

	recInc := httptest.NewRecorder()
	svc.HandleIncidents(recInc, httptest.NewRequest(http.MethodGet, "/api/live/incidents?bbox=18.0,53.5,19.0,54.8", nil))
	if recInc.Code != http.StatusOK {
		t.Fatalf("incidents expected 200, got %d", recInc.Code)
	}
	var incFC GeoJSONFeatureCollection
	if err := json.Unmarshal(recInc.Body.Bytes(), &incFC); err != nil {
		t.Fatalf("decode incidents: %v", err)
	}
	if incFC.Count != 1 || incFC.Features[0].Properties["severity"] != "high" {
		t.Fatalf("unexpected incidents: %+v", incFC)
	}
}

func TestHandleWeatherAndTransit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/synop":
			_, _ = w.Write([]byte(`[
				{"id_stacji":"12155","stacja":"Gdańsk","data_pomiaru":"2026-12-09","godzina_pomiaru":"21","temperatura":"2.5","predkosc_wiatru":"5","kierunek_wiatru":"270","wilgotnosc_wzgledna":"85","suma_opadu":"0.4","cisnienie":"1012.3"}
			]`))
		case "/warningsmeteo":
			_, _ = w.Write([]byte(`[
				{"id":"W1","nazwa_zdarzenia":"Silny wiatr","stopien":"2","prawdopodobienstwo":"80","obowiazuje_od":"2026-12-09 18:00:00","obowiazuje_do":"2026-12-10 06:00:00","tresc":"Porywy do 85 km/h","teryt":["2261","2262"]}
			]`))
		case "/gpsPositions":
			_, _ = w.Write([]byte(`{"vehicles":[
				{"vehicleId":1,"vehicleCode":"1042","routeShortName":"6","routeId":6,"headsign":"Jelitkowo","speed":32,"direction":180,"delay":125,"lat":54.36,"lon":18.62,"generated":"2026-12-09T21:20:00Z"},
				{"vehicleId":2,"vehicleCode":"2557","routeShortName":"167","routeId":167,"headsign":"Bysewo","speed":40,"direction":90,"delay":5,"lat":54.35,"lon":18.64,"generated":"2026-12-09T21:20:00Z"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.imgwSynopURL = srv.URL + "/synop"
	svc.imgwWarningsURL = srv.URL + "/warningsmeteo"
	svc.ztmGdanskGPSURL = srv.URL + "/gpsPositions"
	svc.gdyniaVPURL = ""
	svc.gdyniaTUURL = ""
	svc.gdyniaRoutesURL = ""
	svc.gdyniaFleetBaseURL = ""
	svc.gdanskFleetURL = ""

	recW := httptest.NewRecorder()
	svc.HandleWeather(recW, httptest.NewRequest(http.MethodGet, "/api/live/weather", nil))
	if recW.Code != http.StatusOK {
		t.Fatalf("weather expected 200, got %d", recW.Code)
	}
	var wResp map[string]any
	if err := json.Unmarshal(recW.Body.Bytes(), &wResp); err != nil {
		t.Fatalf("decode weather: %v", err)
	}
	if int(wResp["count"].(float64)) != 1 || int(wResp["warnings_count"].(float64)) != 1 {
		t.Fatalf("unexpected weather response: %+v", wResp)
	}
	nearest, err := svc.NearestWeather(t.Context(), 18.65, 54.35)
	if err != nil || nearest.Station != "Gdańsk" || nearest.WarningLevel != 2 {
		t.Fatalf("unexpected nearest weather: %+v err=%v", nearest, err)
	}

	recT := httptest.NewRecorder()
	svc.HandleTransit(recT, httptest.NewRequest(http.MethodGet, "/api/live/transit?bbox=18.2,54.2,19.0,54.5", nil))
	if recT.Code != http.StatusOK {
		t.Fatalf("transit expected 200, got %d", recT.Code)
	}
	var tFC GeoJSONFeatureCollection
	if err := json.Unmarshal(recT.Body.Bytes(), &tFC); err != nil {
		t.Fatalf("decode transit: %v", err)
	}
	if tFC.Count != 2 || tFC.Features[0].Properties["vehicle_kind"] != "Tramwaj" || tFC.Features[1].Properties["vehicle_kind"] != "Autobus" {
		t.Fatalf("unexpected transit features: %+v", tFC)
	}
}

func TestHandleRouteBriefingWeatherAndValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/synop":
			_, _ = w.Write([]byte(`[
				{"id_stacji":"12155","stacja":"Gdańsk","data_pomiaru":"2026-12-09","godzina_pomiaru":"21","temperatura":"2.0","predkosc_wiatru":"4","kierunek_wiatru":"250","wilgotnosc_wzgledna":"80","suma_opadu":"0.0","cisnienie":"1014.0"},
				{"id_stacji":"12375","stacja":"Warszawa","data_pomiaru":"2026-12-09","godzina_pomiaru":"21","temperatura":"-1.5","predkosc_wiatru":"6","kierunek_wiatru":"280","wilgotnosc_wzgledna":"90","suma_opadu":"1.8","cisnienie":"1010.0"}
			]`))
		case "/warningsmeteo":
			_, _ = w.Write([]byte(`[
				{"id":"W2","nazwa_zdarzenia":"Oblodzenie","stopien":"1","prawdopodobienstwo":"80","obowiazuje_od":"2026-12-09 20:00:00","obowiazuje_do":"2026-12-10 08:00:00","tresc":"Zamarzanie mokrej nawierzchni","teryt":["1465"]}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{})
	svc.imgwSynopURL = srv.URL + "/synop"
	svc.imgwWarningsURL = srv.URL + "/warningsmeteo"

	// Invalid payload (< 2 coords) -> 400
	badRec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPost, "/api/route/briefing", bytes.NewBufferString(`{"coordinates":[[18.6,54.3]]}`))
	badReq.Header.Set("Content-Type", "application/json")
	svc.HandleRouteBriefing(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for 1 coord, got %d", badRec.Code)
	}

	// Valid Gdansk -> Warsaw route -> 200 with start/end weather + active Oblodzenie warning
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/route/briefing", bytes.NewBufferString(`{"coordinates":[[18.6466,54.3520],[19.8,53.2],[21.0122,52.2297]]}`))
	req.Header.Set("Content-Type", "application/json")
	svc.HandleRouteBriefing(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp RouteBriefingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode briefing: %v", err)
	}
	if resp.TotalKm < 250 || len(resp.WeatherPoints) < 2 || len(resp.Warnings) != 1 || resp.Warnings[0].Event != "Oblodzenie" {
		t.Fatalf("unexpected route briefing response: %+v", resp)
	}
}

func TestClassifyAndDeduplicateBriefingHits(t *testing.T) {
	// Northbound Gdynia -> Gdansk corridor segment along meridian 18.55
	route := [][2]float64{
		{18.5500, 54.4000},
		{18.5500, 54.4500},
		{18.5500, 54.5000},
	}

	hits := []rawBriefingHit{
		// 1. Unverified TRISTAR / monitoring_station without maxspeed sign -> rejected completely
		{
			groupKey: "speed_camera|osm:node:100",
			category: "speed_camera",
			name:     "Portal pomiarowy TRISTAR",
			operator: "TRISTAR Gdynia",
			manMade:  "monitoring_station",
			source:   "OpenStreetMap",
			geomType: "ST_Point",
			lon:      18.5500, lat: 54.4100, frac: 0.1, distM: 4.0,
		},
		// 2. Bare OSM speed_camera node without sign (maxspeed) and without CANARD ref -> rejected
		{
			groupKey: "speed_camera|osm:node:101",
			category: "speed_camera",
			name:     "Fotoradar",
			source:   "OpenStreetMap",
			geomType: "ST_Point",
			lon:      18.5501, lat: 54.4150, frac: 0.15, distM: 6.0,
		},
		// 3. Multi-way OPP relation split across 2 ways along the route -> merged into 1 on-route OPP
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:777:w0", "average_speed", "OPP Sopot", "DW468", ""),
			category: "average_speed",
			name:     "OPP Sopot",
			roadRef:  "DW468",
			maxspeed: "50",
			hasSign:  true,
			source:   "CANARD (OSM)",
			geomType: "ST_LineString",
			lon:      18.5500, lat: 54.4300, frac: 0.30, distM: 2.0, overlapM: 45.0,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:777:w1", "average_speed", "OPP Sopot", "DW468", ""),
			category: "average_speed",
			name:     "OPP Sopot",
			roadRef:  "DW468",
			maxspeed: "50",
			hasSign:  true,
			source:   "CANARD (OSM)",
			geomType: "ST_LineString",
			lon:      18.5500, lat: 54.4400, frac: 0.40, distM: 2.5, overlapM: 80.0,
		},
		// 4. Cross-street camera at intersection facing East (90° vs northbound 0° route) -> nearby, not on_route
		{
			groupKey:  "speed_camera|osm:node:202",
			category:  "speed_camera",
			name:      "Fotoradar poprzeczny",
			maxspeed:  "50",
			direction: "90",
			hasSign:   true,
			source:    "CANARD GITD",
			geomType:  "ST_Point",
			lon:       18.5501, lat: 54.4600, frac: 0.60, distM: 10.0,
		},
		// 5. Camera on parallel side road 38m away -> nearby, not on_route
		{
			groupKey: "speed_camera|osm:node:203",
			category: "speed_camera",
			name:     "Fotoradar ulica boczna",
			maxspeed: "50",
			hasSign:  true,
			source:   "CANARD GITD",
			geomType: "ST_Point",
			lon:      18.5506, lat: 54.4800, frac: 0.80, distM: 38.0,
		},
	}

	onRoute := classifyAndDeduplicateBriefingHits(hits, route, 11.1)
	if len(onRoute) != 1 || onRoute[0].Category != "average_speed" || onRoute[0].MeasurementType != "sectional" || !onRoute[0].OnRoute {
		t.Fatalf("expected exactly 1 on-route sectional OPP (cross-street and side-road excluded), got %+v", onRoute)
	}
}

func TestGdyniaGdanskRouteBriefingShowsExactlyTwoSectionalOPP(t *testing.T) {
	route := [][2]float64{
		{18.5388, 54.5189},
		{18.4815, 54.4835},
		{18.4860, 54.4097},
		{18.5188, 54.3474},
		{18.6466, 54.3520},
	}
	hits := []rawBriefingHit{
		{
			groupKey: "speed_camera|osm:node:100", category: "speed_camera",
			name: "Portal TRISTAR", operator: "TRISTAR Gdynia", manMade: "monitoring_station",
			source: "OpenStreetMap", geomType: "ST_Point", lon: 18.5300, lat: 54.5000, frac: 0.08, distM: 4.0,
		},
		{
			groupKey: "speed_camera|osm:node:101", category: "speed_camera",
			name: "Fotoradar", source: "OpenStreetMap", geomType: "ST_Point",
			lon: 18.4830, lat: 54.4700, frac: 0.18, distM: 6.0,
		},
		{
			groupKey: "speed_camera|osm:node:203", category: "speed_camera",
			name: "Fotoradar ulica boczna", maxspeed: "50", hasSign: true,
			source: "CANARD GITD", geomType: "ST_Point", lon: 18.5600, lat: 54.3510, frac: 0.85, distM: 28.0,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:20775573:w0", "average_speed", "Odcinkowy pomiar prędkości", "PLN.O.2.014", "PLN.O.2.014"),
			category: "average_speed", name: "Odcinkowy pomiar prędkości", roadRef: "PLN.O.2.014", canardRef: "PLN.O.2.014",
			maxspeed: "120", hasSign: true, source: "CANARD (OSM)", geomType: "ST_LineString",
			lon: 18.4859, lat: 54.4200, frac: 0.45, distM: 1.5, overlapM: 13.0, sectionLenM: 3370,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:20775573:w1", "average_speed", "Odcinkowy pomiar prędkości", "PLN.O.2.014", "PLN.O.2.014"),
			category: "average_speed", name: "Odcinkowy pomiar prędkości", roadRef: "PLN.O.2.014", canardRef: "PLN.O.2.014",
			maxspeed: "120", hasSign: true, source: "CANARD (OSM)", geomType: "ST_LineString",
			lon: 18.4860, lat: 54.4097, frac: 0.47, distM: 0.8, overlapM: 3375.0, sectionLenM: 3370,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:20775574:w1", "average_speed", "Odcinkowy pomiar prędkości", "PLN.O.2.014", "PLN.O.2.014"),
			category: "average_speed", name: "Odcinkowy pomiar prędkości", roadRef: "PLN.O.2.014", canardRef: "PLN.O.2.014",
			maxspeed: "120", hasSign: true, source: "CANARD (OSM)", geomType: "ST_LineString",
			lon: 18.4862, lat: 54.4097, frac: 0.47, distM: 14.5, overlapM: 0.0, sectionLenM: 3385,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:21004527:w4", "average_speed", "Odcinkowy pomiar prędkości", "PLN.O.2.015", "PLN.O.2.015"),
			category: "average_speed", name: "Odcinkowy pomiar prędkości", roadRef: "PLN.O.2.015", canardRef: "PLN.O.2.015",
			maxspeed: "120", hasSign: true, source: "CANARD (OSM)", geomType: "ST_LineString",
			lon: 18.5188, lat: 54.3474, frac: 0.63, distM: 0.5, overlapM: 1398.0, sectionLenM: 3781,
		},
		{
			groupKey: normalizeEnforcementGroupKey("osm:rel:21004527:w8", "average_speed", "Odcinkowy pomiar prędkości", "PLN.O.2.015", "PLN.O.2.015"),
			category: "average_speed", name: "Odcinkowy pomiar prędkości", roadRef: "PLN.O.2.015", canardRef: "PLN.O.2.015",
			maxspeed: "120", hasSign: true, source: "CANARD (OSM)", geomType: "ST_LineString",
			lon: 18.5194, lat: 54.3591, frac: 0.66, distM: 0.9, overlapM: 1338.0, sectionLenM: 3781,
		},
	}

	onRoute := classifyAndDeduplicateBriefingHits(hits, route, 34.75)
	if len(onRoute) != 2 {
		t.Fatalf("expected exactly 2 on-route sectional OPP cameras on Gdynia-Gdansk, got %d: %+v", len(onRoute), onRoute)
	}
	for i, cam := range onRoute {
		if cam.Category != "average_speed" || cam.MeasurementType != "sectional" || !cam.OnRoute || cam.SectionLengthM < 3300 {
			t.Fatalf("expected camera #%d to be sectional OPP >= 3300m, got %+v", i, cam)
		}
	}
	if onRoute[0].RoadRef != "PLN.O.2.014" || onRoute[1].RoadRef != "PLN.O.2.015" {
		t.Fatalf("expected PLN.O.2.014 then PLN.O.2.015, got %q then %q", onRoute[0].RoadRef, onRoute[1].RoadRef)
	}
}

func TestAircraftRouteOrientationCologneGdanskAndTrackSanitize(t *testing.T) {
	cgn := [2]float64{7.1427, 50.8659}  // Cologne/Bonn
	gdn := [2]float64{18.4662, 54.3776} // Gdańsk

	if !shouldSwapOriginDestination(gdn, cgn, 12.8, 52.8, 65.0, true, nil) {
		t.Fatalf("expected reversed GDN->CGN route to swap when flying eastbound (65°) toward Gdańsk")
	}
	if shouldSwapOriginDestination(cgn, gdn, 12.8, 52.8, 65.0, true, nil) {
		t.Fatalf("did not expect correctly oriented CGN->GDN route to swap")
	}

	track := [][]float64{{7.4, 50.95}, {10.0, 51.8}, {12.8, 52.8}}
	if !shouldSwapOriginDestination(gdn, cgn, 12.8, 52.8, 0, false, track) {
		t.Fatalf("expected flown track starting near Cologne to flip GDN->CGN to CGN->GDN")
	}

	stale := [][]float64{{2.0, 48.8}, {3.0, 49.0}}
	if got := sanitizeAircraftTrack(stale, 18.46, 54.37); got != nil {
		t.Fatalf("expected stale track far from live position to be discarded, got %v", got)
	}
}
