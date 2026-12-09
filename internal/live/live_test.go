package live

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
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
