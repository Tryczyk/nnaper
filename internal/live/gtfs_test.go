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
