package live

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func pbVarint(v uint64) []byte {
	var out []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		out = append(out, b)
		if v == 0 {
			break
		}
	}
	return out
}

func pbTag(fieldNum uint64, wireType uint64) []byte {
	return pbVarint((fieldNum << 3) | wireType)
}

func pbBytes(fieldNum uint64, payload []byte) []byte {
	var out []byte
	out = append(out, pbTag(fieldNum, 2)...)
	out = append(out, pbVarint(uint64(len(payload)))...)
	out = append(out, payload...)
	return out
}

func pbFloat32(fieldNum uint64, v float32) []byte {
	var out []byte
	out = append(out, pbTag(fieldNum, 5)...)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
	out = append(out, b[:]...)
	return out
}

func pbVarintField(fieldNum uint64, v uint64) []byte {
	var out []byte
	out = append(out, pbTag(fieldNum, 0)...)
	out = append(out, pbVarint(v)...)
	return out
}

func TestDecodeGTFSRTProtobuf(t *testing.T) {
	// Build a valid GTFS-RT FeedMessage with 1 VehiclePosition and 1 TripUpdate
	tripDesc := append(pbBytes(1, []byte("TRIP_IC_101")), pbBytes(5, []byte("IC5300"))...)
	pos := append(pbFloat32(1, 50.0647), pbFloat32(2, 19.9450)...)
	pos = append(pos, pbFloat32(3, 180.0)...)
	pos = append(pos, pbFloat32(5, 12.5)...)
	vehDesc := append(pbBytes(1, []byte("V42")), pbBytes(2, []byte("105Na"))...)
	vp := append(pbBytes(1, tripDesc), pbBytes(2, pos)...)
	vp = append(vp, pbBytes(8, vehDesc)...)
	entity1 := append(pbBytes(1, []byte("ent-1")), pbBytes(4, vp)...)

	depEvent := pbVarintField(1, 180) // +3 min delay
	stu := append(pbBytes(4, []byte("STOP_1")), pbBytes(3, depEvent)...)
	tu := append(pbBytes(1, tripDesc), pbBytes(2, stu)...)
	entity2 := append(pbBytes(1, []byte("ent-2")), pbBytes(3, tu)...)

	feed := append(pbBytes(2, entity1), pbBytes(2, entity2)...)

	vehs, updates, err := decodeGTFSRTFeed(feed)
	if err != nil {
		t.Fatalf("decodeGTFSRTFeed error: %v", err)
	}
	if len(vehs) != 1 {
		t.Fatalf("expected 1 vehicle, got %d", len(vehs))
	}
	if vehs[0].TripID != "TRIP_IC_101" || vehs[0].RouteID != "IC5300" || vehs[0].VehicleLabel != "105Na" {
		t.Fatalf("unexpected decoded vehicle: %+v", vehs[0])
	}
	if math.Abs(vehs[0].Lat-50.0647) > 0.001 || math.Abs(vehs[0].Lon-19.9450) > 0.001 {
		t.Fatalf("unexpected decoded position: lat=%v lon=%v", vehs[0].Lat, vehs[0].Lon)
	}
	if len(updates) != 1 || updates[0].TripID != "TRIP_IC_101" || updates[0].DelaySec != 180 {
		t.Fatalf("unexpected decoded trip update: %+v", updates)
	}
}

func makeSyntheticGTFSZip(t *testing.T, now time.Time) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	dep1 := now.Add(-10 * time.Minute).Format("15:04:05")
	arr2 := now.Add(10 * time.Minute).Format("15:04:05")
	dep2 := now.Add(12 * time.Minute).Format("15:04:05")
	arr3 := now.Add(35 * time.Minute).Format("15:04:05")

	add("agency.txt", "agency_id,agency_name\nPKP,PKP Intercity\n")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20301231\n")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon,parent_station\nP1,GDG,Gdańsk Główny,54.3563,18.6442,\nS1,GDG1,Gdańsk Główny,54.3563,18.6442,P1\nS2,TCZ,Tczew,54.0924,18.7779,\nS3,MLB,Malbork,54.0359,19.0266,\n")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,PKP,IC 5310,Bursztyn,2\n")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign\nR1,ALL,T_IC5310,Warszawa Centralna\n")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"+
		"T_IC5310,"+dep1+","+dep1+",S1,1\n"+
		"T_IC5310,"+arr2+","+dep2+",S2,2\n"+
		"T_IC5310,"+arr3+","+arr3+",S3,3\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGTFSEngineInterpolationStopsDeparturesAndTrip(t *testing.T) {
	now := warsawNow()
	// Avoid midnight rollover edge inside the synthetic +-10m window
	if now.Hour() == 0 && now.Minute() < 15 {
		now = now.Add(30 * time.Minute)
	}
	zipBytes := makeSyntheticGTFSZip(t, now)

	spec := gtfsFeedSpec{
		ID: "polish_trains", Name: "PKP Intercity", City: "Cała Polska (Kolej)",
		Kind: "rail", BBox: BBox{14.0, 49.0, 24.3, 55.0},
	}
	loaded, err := parseGTFSZip(zipBytes, spec, now)
	if err != nil {
		t.Fatalf("parseGTFSZip failed: %v", err)
	}
	if len(loaded.Stops) != 4 || len(loaded.Trips) != 1 {
		t.Fatalf("unexpected parsed counts: stops=%d trips=%d", len(loaded.Stops), len(loaded.Trips))
	}
	if len(loaded.StopDepartures[loaded.StopByID["P1"]]) != 1 {
		t.Fatalf("expected parent station P1 to aggregate child platform S1 departure")
	}

	nowSec := int32(now.Hour()*3600 + now.Minute()*60 + now.Second())
	feat, ok := interpolateTripAt(loaded, 0, nowSec, 0)
	if !ok {
		t.Fatalf("expected active interpolated train at nowSec=%d", nowSec)
	}
	if feat.Properties["vehicle_kind"] != "Pociąg" || feat.Properties["data_source"] != "schedule" {
		t.Fatalf("unexpected interpolated props: %+v", feat.Properties)
	}
	// Midpoint between Gdansk (54.3563, 18.6442) and Tczew (54.0924, 18.7779)
	lon, lat := feat.Geometry.Coordinates[0], feat.Geometry.Coordinates[1]
	if lat < 54.15 || lat > 54.30 || lon < 18.66 || lon > 18.76 {
		t.Fatalf("interpolated position out of expected corridor: lon=%v lat=%v", lon, lat)
	}

	// Test HTTP handlers with pre-loaded feed + mock Szczecin GPS
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sz/vehicles" {
			_, _ = w.Write([]byte(`{"data":[{"line_number":"75","vehicle_type":"bus","vehicle_number":"1010","vehicle_model":"Solaris","direction":"Dworzec","latitude":53.42,"longitude":14.53,"bearing":90,"velocity":32,"punctuality":-2}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.ztmGdanskGPSURL = ""
	svc.szczecinVehURL = srv.URL + "/sz/vehicles"
	svc.poznanRTURL = ""
	svc.krakowRTTramsURL = ""
	svc.krakowRTBusesURL = ""
	svc.krakowRTMobURL = ""
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["polish_trains"] = loaded
	svc.gtfs.mu.Unlock()

	// 1. /api/live/transit (rail interpolation)
	req := httptest.NewRequest(http.MethodGet, "/api/live/transit?bbox=18.0,53.9,19.2,54.6&kind=rail", nil)
	rec := httptest.NewRecorder()
	svc.HandleTransit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("transit HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var trResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &trResp)
	if int(trResp["rail_count"].(float64)) != 1 || int(trResp["schedule_count"].(float64)) != 1 {
		t.Fatalf("expected 1 interpolated rail train, got %+v", trResp)
	}

	// 2. /api/live/transit/stops (unique parent station P1 + Tczew S2; hides child S1 and terminus S3)
	reqS := httptest.NewRequest(http.MethodGet, "/api/live/transit/stops?bbox=18.0,53.9,19.2,54.6&kind=rail", nil)
	recS := httptest.NewRecorder()
	svc.HandleTransitStops(recS, reqS)
	var stResp GeoJSONFeatureCollection
	_ = json.Unmarshal(recS.Body.Bytes(), &stResp)
	if stResp.Count != 2 {
		t.Fatalf("expected 2 unique active rail stations (P1, S2), got %d", stResp.Count)
	}

	// 3. /api/live/transit/departures (Tczew S2 has upcoming departure in +12 min)
	reqD := httptest.NewRequest(http.MethodGet, "/api/live/transit/departures?feed=polish_trains&stop_id=S2", nil)
	recD := httptest.NewRecorder()
	svc.HandleTransitDepartures(recD, reqD)
	var depResp map[string]any
	_ = json.Unmarshal(recD.Body.Bytes(), &depResp)
	if int(depResp["count"].(float64)) != 1 {
		t.Fatalf("expected 1 upcoming departure at S2, got %+v", depResp)
	}

	// 4. /api/live/transit/trip
	reqT := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=polish_trains&trip_id=T_IC5310", nil)
	recT := httptest.NewRecorder()
	svc.HandleTransitTrip(recT, reqT)
	if recT.Code != http.StatusOK {
		t.Fatalf("trip HTTP %d: %s", recT.Code, recT.Body.String())
	}
	var tripResp map[string]any
	_ = json.Unmarshal(recT.Body.Bytes(), &tripResp)
	coords, _ := tripResp["coordinates"].([]any)
	if len(coords) != 3 {
		t.Fatalf("expected 3 trip stop coordinates, got %d", len(coords))
	}
}

func TestHandleTransitMergesGPSAndNonGPSScheduleWithoutDuplicates(t *testing.T) {
	now := warsawNow()
	if now.Hour() == 0 && now.Minute() < 15 {
		now = now.Add(30 * time.Minute)
	}
	dep1 := now.Add(-10 * time.Minute).Format("15:04:05")
	arr2 := now.Add(10 * time.Minute).Format("15:04:05")

	// Build a Szczecin urban GTFS feed with 2 active trips:
	// - Line 75 (also reported by live GPS right on top of the midpoint -> should deduplicate)
	// - Line 99 (NO live GPS -> must still appear as schedule-interpolated vehicle!)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	add("agency.txt", "agency_id,agency_name\nZDiTM,ZDiTM Szczecin\n")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20301231\n")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon\nS1,1,Plac Rodła,53.4300,14.5500\nS2,2,Dworzec Główny,53.4100,14.5500\nS3,3,Gumieńce,53.4200,14.4900\n")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type\nR75,ZDiTM,75,Dworzec,3\nR99,ZDiTM,99,Gumieńce,3\n")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign\nR75,ALL,T_75,Dworzec Główny\nR99,ALL,T_99,Gumieńce\n")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"+
		"T_75,"+dep1+","+dep1+",S1,1\nT_75,"+arr2+","+arr2+",S2,2\n"+
		"T_99,"+dep1+","+dep1+",S1,1\nT_99,"+arr2+","+arr2+",S3,2\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	spec := gtfsFeedSpec{
		ID: "szczecin", Name: "ZDiTM Szczecin", City: "Szczecin",
		Kind: "urban", HasGPS: true, BBox: BBox{14.40, 53.30, 14.80, 53.55},
	}
	loaded, err := parseGTFSZip(buf.Bytes(), spec, now)
	if err != nil {
		t.Fatalf("parseGTFSZip: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Live GPS reports ONLY line 75 right at midpoint (53.4200, 14.5500)
		_, _ = w.Write([]byte(`{"data":[{"line_number":"75","vehicle_type":"bus","vehicle_number":"1010","vehicle_model":"Solaris","direction":"Dworzec Główny","latitude":53.4200,"longitude":14.5500,"bearing":180,"velocity":30,"punctuality":0}]}`))
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.ztmGdanskGPSURL = ""
	svc.szczecinVehURL = srv.URL
	svc.poznanRTURL = ""
	svc.torunRTURL = ""
	svc.legnicaRTURL = ""
	svc.krakowRTTramsURL = ""
	svc.krakowRTBusesURL = ""
	svc.krakowRTMobURL = ""
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["szczecin"] = loaded
	svc.gtfs.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/live/transit?bbox=14.40,53.35,14.70,53.50&kind=urban&operator=szczecin", nil)
	rec := httptest.NewRecorder()
	svc.HandleTransit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	if int(resp["gps_count"].(float64)) != 1 {
		t.Fatalf("expected 1 GPS vehicle (line 75), got %v", resp["gps_count"])
	}
	if int(resp["schedule_count"].(float64)) != 1 {
		t.Fatalf("expected 1 non-GPS scheduled vehicle (line 99), got %v", resp["schedule_count"])
	}
	if int(resp["count"].(float64)) != 2 {
		t.Fatalf("expected total 2 deduplicated vehicles (1 GPS + 1 GTFS), got %v", resp["count"])
	}
}

func TestGTFSShapeRoadInterpolationAndTripPolyline(t *testing.T) {
	now := warsawNow()
	if now.Hour() == 0 && now.Minute() < 15 {
		now = now.Add(30 * time.Minute)
	}
	dep1 := now.Add(-10 * time.Minute).Format("15:04:05")
	arr2 := now.Add(10 * time.Minute).Format("15:04:05")

	// L-shaped road from (18.500, 54.500) -> corner (18.520, 54.500) -> (18.520, 54.520).
	// Straight-line midpoint would be (18.510, 54.510); road midpoint is near the corner (~18.520, 54.503).
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	add("agency.txt", "agency_id,agency_name\nZKM,ZKM Gdynia\n")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20301231\n")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon\nS1,1,Start,54.5000,18.5000\nS2,2,Meta,54.5200,18.5200\n")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type\nR21,ZKM,21,Test L,3\n")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign,shape_id\nR21,ALL,T_L,Meta,SH_L\n")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"+
		"T_L,"+dep1+","+dep1+",S1,1\n"+
		"T_L,"+arr2+","+arr2+",S2,2\n")
	add("shapes.txt", "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\n"+
		"SH_L,54.5000,18.5000,1\n"+
		"SH_L,54.5000,18.5100,2\n"+
		"SH_L,54.5000,18.5200,3\n"+
		"SH_L,54.5100,18.5200,4\n"+
		"SH_L,54.5200,18.5200,5\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	spec := gtfsFeedSpec{
		ID: "gdynia", Name: "ZKM Gdynia", City: "Gdynia",
		Kind: "urban", BBox: BBox{18.2, 54.3, 18.7, 54.7},
	}
	loaded, err := parseGTFSZip(buf.Bytes(), spec, now)
	if err != nil {
		t.Fatalf("parseGTFSZip: %v", err)
	}
	nowSec := int32(now.Hour()*3600 + now.Minute()*60 + now.Second())
	feat, ok := interpolateTripAt(loaded, 0, nowSec, 0)
	if !ok {
		t.Fatalf("expected active virtual bus")
	}
	if feat.Properties["is_virtual"] != true || feat.Properties["has_shape"] != true {
		t.Fatalf("expected is_virtual=true & has_shape=true, got %+v", feat.Properties)
	}
	lon, lat := feat.Geometry.Coordinates[0], feat.Geometry.Coordinates[1]
	// Must follow L-shape (near lon=18.520, NOT straight-line shortcut lon=18.510, lat=54.510)
	if lon < 18.515 || lat > 54.508 {
		t.Fatalf("expected road-following position near L corner, got lon=%v lat=%v", lon, lat)
	}
	segPath, okP := feat.Properties["seg_path"].([][]float64)
	if !okP || len(segPath) < 2 {
		t.Fatalf("expected seg_path with >=2 points, got %+v", feat.Properties["seg_path"])
	}

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["gdynia"] = loaded
	svc.gtfs.mu.Unlock()

	reqT := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=gdynia&trip_id=T_L", nil)
	recT := httptest.NewRecorder()
	svc.HandleTransitTrip(recT, reqT)
	if recT.Code != http.StatusOK {
		t.Fatalf("trip HTTP %d: %s", recT.Code, recT.Body.String())
	}
	var tripResp map[string]any
	_ = json.Unmarshal(recT.Body.Bytes(), &tripResp)
	coords, _ := tripResp["coordinates"].([]any)
	if len(coords) != 5 {
		t.Fatalf("expected 5 shape polyline coordinates, got %d", len(coords))
	}
}

func TestDeparturesFleetNumberAndLocateBusTrip(t *testing.T) {
	now := warsawNow()
	if now.Hour() == 0 && now.Minute() < 20 {
		now = now.Add(40 * time.Minute)
	}
	depActiveStart := now.Add(-10 * time.Minute).Format("15:04:05")
	depActiveStop := now.Add(5 * time.Minute).Format("15:04:05")
	depActiveClock := now.Add(5 * time.Minute).Format("15:04")
	depFutureStart := now.Add(35 * time.Minute).Format("15:04:05")
	depFutureEnd := now.Add(55 * time.Minute).Format("15:04:05")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	add("agency.txt", "agency_id,agency_name\nZKM,ZKM Gdynia\n")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20301231\n")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon\n31110,01,Pętla Start,54.5500,18.4800\n31113,02,Pierwoszyno,54.5988,18.4992\n")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type\n10165,ZKM,165,Rewa,3\n")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign\n10165,ALL,10165_11_active,Rewa - Bursztynowa\n10165,ALL,10165_11_future,Rewa - Bursztynowa\n")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"+
		"10165_11_active,"+depActiveStart+","+depActiveStart+",31110,1\n"+
		"10165_11_active,"+depActiveStop+","+depActiveStop+",31113,2\n"+
		"10165_11_future,"+depFutureStart+","+depFutureStart+",31110,1\n"+
		"10165_11_future,"+depFutureEnd+","+depFutureEnd+",31113,2\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	spec := gtfsFeedSpec{
		ID: "gdynia", Name: "ZKM Gdynia", City: "Gdynia",
		Kind: "urban", BBox: BBox{18.2, 54.3, 18.7, 54.7},
	}
	loaded, err := parseGTFSZip(buf.Bytes(), spec, now)
	if err != nil {
		t.Fatalf("parseGTFSZip: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gdynia/delays":
			_, _ = w.Write([]byte(`{"delay":[{"routeId":10165,"tripId":11,"delayInSeconds":120,"theoreticalTime":"` + depActiveClock + `","status":"REALTIME","vehicleCode":4050}]}`))
		case "/gdansk/gps":
			_, _ = w.Write([]byte(`{"vehicles":[{"routeShortName":"100","headsign":"Dworzec Główny","vehicleCode":"2910","tripId":22,"speed":28,"delay":0,"lat":54.3550,"lon":18.6480,"direction":90}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.gdyniaDelaysBase = srv.URL + "/gdynia/delays"
	svc.gdyniaVPURL = ""
	svc.gdyniaTUURL = ""
	svc.gdyniaRoutesURL = ""
	svc.gdyniaFleetBaseURL = ""
	svc.gdanskFleetURL = ""
	svc.ztmGdanskGPSURL = srv.URL + "/gdansk/gps"
	svc.osrmFallbackURL = ""
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["gdynia"] = loaded
	svc.gtfs.mu.Unlock()

	// 1. Gdynia departures merges ZDiZ real-time delay + fleet number #4050
	reqD := httptest.NewRequest(http.MethodGet, "/api/live/transit/departures?feed=gdynia&stop_id=31110", nil)
	recD := httptest.NewRecorder()
	svc.HandleTransitDepartures(recD, reqD)
	if recD.Code != http.StatusOK {
		t.Fatalf("departures HTTP %d: %s", recD.Code, recD.Body.String())
	}

	// 2. Locate active Gdynia virtual bus with fleet number #4050 and delay_sec=120
	reqLoc := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=gdynia&trip_id=10165_11_active&vehicle_code=4050&delay_sec=120", nil)
	recLoc := httptest.NewRecorder()
	svc.HandleTransitTrip(recLoc, reqLoc)
	if recLoc.Code != http.StatusOK {
		t.Fatalf("locate virtual HTTP %d: %s", recLoc.Code, recLoc.Body.String())
	}
	var locResp map[string]any
	_ = json.Unmarshal(recLoc.Body.Bytes(), &locResp)
	if locResp["vehicle_status"] != "virtual" || locResp["vehicle_code"] != "4050" {
		t.Fatalf("expected virtual status with vehicle_code=4050, got %+v", locResp)
	}
	vehMap, _ := locResp["vehicle"].(map[string]any)
	vehProps, _ := vehMap["properties"].(map[string]any)
	if vehProps["vehicle_code"] != "4050" {
		t.Fatalf("expected vehicle.properties.vehicle_code=4050, got %+v", vehProps)
	}

	// 3. Locate future Gdynia trip -> not_started at origin terminus
	reqFut := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=gdynia&trip_id=10165_11_future", nil)
	recFut := httptest.NewRecorder()
	svc.HandleTransitTrip(recFut, reqFut)
	if recFut.Code != http.StatusOK {
		t.Fatalf("locate future HTTP %d: %s", recFut.Code, recFut.Body.String())
	}
	var futResp map[string]any
	_ = json.Unmarshal(recFut.Body.Bytes(), &futResp)
	if futResp["vehicle_status"] != "not_started" || futResp["origin_stop"] != "Pętla Start" {
		t.Fatalf("expected not_started at Pętla Start, got %+v", futResp)
	}

	// 4. Locate Gdańsk live GPS bus by vehicle_code=2910 (even without GTFS trip_id match)
	reqGd := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=gdansk&trip_id=22&vehicle_code=2910&line=100", nil)
	recGd := httptest.NewRecorder()
	svc.HandleTransitTrip(recGd, reqGd)
	if recGd.Code != http.StatusOK {
		t.Fatalf("locate gdansk GPS HTTP %d: %s", recGd.Code, recGd.Body.String())
	}
	var gdResp map[string]any
	_ = json.Unmarshal(recGd.Body.Bytes(), &gdResp)
	if gdResp["vehicle_status"] != "gps" || gdResp["vehicle_code"] != "2910" {
		t.Fatalf("expected gdansk gps status with vehicle_code=2910, got %+v", gdResp)
	}
}

func TestHandleTransitTripOSRMRoadFallbackWhenNoShapes(t *testing.T) {
	now := warsawNow()
	if now.Hour() == 0 && now.Minute() < 15 {
		now = now.Add(30 * time.Minute)
	}
	dep1 := now.Add(-5 * time.Minute).Format("15:04:05")
	arr2 := now.Add(10 * time.Minute).Format("15:04:05")

	// Bus GTFS feed WITHOUT shapes.txt
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	add("agency.txt", "agency_id,agency_name\nZKM,ZKM Elbląg\n")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20301231\n")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon\nS1,1,Start,54.1560,19.4000\nS2,2,Koniec,54.1600,19.4100\n")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type\nR10,ZKM,10,Linia 10,3\n")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign\nR10,ALL,T_ELB_10,Koniec\n")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"+
		"T_ELB_10,"+dep1+","+dep1+",S1,1\n"+
		"T_ELB_10,"+arr2+","+arr2+",S2,2\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	spec := gtfsFeedSpec{
		ID: "elblag", Name: "ZKM Elbląg", City: "Elbląg",
		Kind: "urban", BBox: BBox{19.25, 54.08, 19.58, 54.26},
	}
	loaded, err := parseGTFSZip(buf.Bytes(), spec, now)
	if err != nil {
		t.Fatalf("parseGTFSZip: %v", err)
	}

	osrmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"Ok","waypoints":[{"distance":5},{"distance":8}],"routes":[{"geometry":{"type":"LineString","coordinates":[[19.4000,54.1560],[19.4030,54.1565],[19.4060,54.1580],[19.4085,54.1592],[19.4100,54.1600]]}}]}`))
	}))
	defer osrmSrv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir(), OSRMURL: osrmSrv.URL})
	svc.osrmFallbackURL = ""
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["elblag"] = loaded
	svc.gtfs.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/live/transit/trip?feed=elblag&trip_id=T_ELB_10", nil)
	rec := httptest.NewRecorder()
	svc.HandleTransitTrip(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	coords, _ := resp["coordinates"].([]any)
	if len(coords) != 5 {
		t.Fatalf("expected 5 OSRM road-curved coordinates, got %d", len(coords))
	}
}
