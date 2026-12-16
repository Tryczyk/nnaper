package canard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildSeedRecordsIncludesOPPAndRedLightAndGates(t *testing.T) {
	records := BuildSeedRecords()
	if len(records) < 30 {
		t.Fatalf("expected >= 30 baseline seed records (including OPP gates), got %d", len(records))
	}
	counts := map[string]int{}
	for _, r := range records {
		counts[r.Category]++
		if r.ExternalID == "" || r.WKT == "" {
			t.Fatalf("invalid seed record: %+v", r)
		}
	}
	if counts["average_speed"] < 10 {
		t.Fatalf("expected >= 10 OPP sections, got %d", counts["average_speed"])
	}
	if counts["average_speed_point"] != counts["average_speed"]*2 {
		t.Fatalf("expected 2 gates per OPP section, got gates=%d sections=%d", counts["average_speed_point"], counts["average_speed"])
	}
	if counts["red_light"] < 8 {
		t.Fatalf("expected >= 8 RedLight sites, got %d", counts["red_light"])
	}
}

func TestParseOverpassEnforcementJSON(t *testing.T) {
	sample := `{
		"elements": [
			{
				"type": "node", "id": 101, "lat": 54.352, "lon": 18.6466,
				"tags": {"highway": "speed_camera", "maxspeed": "50", "ref:canard": "PL-001", "operator": "GITD"}
			},
			{
				"type": "relation", "id": 201,
				"tags": {"type": "enforcement", "enforcement": "average_speed", "name": "OPP DW216", "maxspeed": "70", "ref": "DW216"},
				"members": [
					{"type": "way", "ref": 10, "role": "", "geometry": [{"lat": 54.619, "lon": 18.341}, {"lat": 54.626, "lon": 18.342}, {"lat": 54.633, "lon": 18.345}]},
					{"type": "node", "ref": 11, "role": "from", "lat": 54.619, "lon": 18.341},
					{"type": "node", "ref": 12, "role": "to", "lat": 54.633, "lon": 18.345}
				]
			},
			{
				"type": "relation", "id": 202,
				"tags": {"type": "enforcement", "enforcement": "average_speed", "name": "OPP Node Only", "maxspeed": "120", "ref": "S7"},
				"members": [
					{"type": "node", "ref": 1, "role": "from", "lat": 54.30, "lon": 18.29},
					{"type": "node", "ref": 2, "role": "to", "lat": 54.32, "lon": 18.27}
				]
			},
			{
				"type": "relation", "id": 303,
				"tags": {"type": "enforcement", "enforcement": "traffic_signals", "name": "RedLight Miszewo"},
				"members": [
					{"type": "node", "ref": 3, "role": "device", "lat": 54.391, "lon": 18.393}
				]
			}
		]
	}`

	records, err := ParseOverpassEnforcementJSON([]byte(sample))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	byCat := map[string][]DeviceRecord{}
	for _, r := range records {
		byCat[r.Category] = append(byCat[r.Category], r)
	}
	if len(byCat["speed_camera"]) != 1 || byCat["speed_camera"][0].CanardRef != "PL-001" {
		t.Fatalf("unexpected speed_camera records: %+v", byCat["speed_camera"])
	}
	// Only way-backed OPP relation (id=201) emits LINESTRING; node-only relation (id=202) must NOT emit a bogus straight line
	if len(byCat["average_speed"]) != 1 || !strings.HasPrefix(byCat["average_speed"][0].WKT, "LINESTRING(") || byCat["average_speed"][0].ExternalID != "osm:rel:201:w0" {
		t.Fatalf("expected only way-backed OPP relation to produce LINESTRING: %+v", byCat["average_speed"])
	}
	if len(byCat["average_speed_point"]) != 4 {
		t.Fatalf("expected 4 OPP gates (2 for way-backed + 2 for node-only), got %d", len(byCat["average_speed_point"]))
	}
	if len(byCat["red_light"]) != 1 {
		t.Fatalf("expected 1 red_light record, got %d", len(byCat["red_light"]))
	}
}

func TestParseGeoJSONImport(t *testing.T) {
	payload := `{
		"type": "FeatureCollection",
		"features": [
			{
				"type": "Feature",
				"properties": {"category": "fotoradar", "name": "DK91 Tczew", "maxspeed": "70", "road_ref": "DK91"},
				"geometry": {"type": "Point", "coordinates": [18.77, 54.09]}
			},
			{
				"type": "Feature",
				"properties": {"category": "opp", "name": "A1 Pelplin", "maxspeed": "140", "road_ref": "A1"},
				"geometry": {"type": "LineString", "coordinates": [[18.67, 53.94], [18.68, 54.02]]}
			},
			{
				"type": "Feature",
				"properties": {"category": "redlight", "name": "Gdańsk Grunwaldzka"},
				"geometry": {"type": "Point", "coordinates": [18.60, 54.38]}
			}
		]
	}`

	records, err := ParseGeoJSONImport([]byte(payload))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 1 speed_camera + 1 OPP line + 2 OPP gates + 1 red_light = 5
	if len(records) != 5 {
		t.Fatalf("expected 5 records, got %d", len(records))
	}
}

func TestFetchOverpassMirrorFallback(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":54.35,"lon":18.65,"tags":{"highway":"speed_camera"}}]}`))
	}))
	defer goodSrv.Close()

	svc := &Service{
		httpClient:        goodSrv.Client(),
		overpassEndpoints: []string{badSrv.URL, goodSrv.URL},
	}

	var got []byte
	var err error
	for _, ep := range svc.overpassEndpoints {
		got, err = svc.fetchOverpass(context.Background(), ep, "test")
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("expected fallback mirror to succeed, got %v", err)
	}
	recs, err := ParseOverpassEnforcementJSON(got)
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 parsed speed camera, got %d err=%v", len(recs), err)
	}
}
