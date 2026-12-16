package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAirportsPortsAndAircraftDetails(t *testing.T) {
	airportsCSV := strings.Join([]string{
		"id,ident,type,name,latitude_deg,longitude_deg,elevation_ft,continent,iso_country,iso_region,municipality,scheduled_service,icao_code,iata_code,gps_code,local_code,home_link,wikipedia_link,keywords",
		`1,EPGD,large_airport,"Gdańsk Lech Wałęsa Airport",54.3776,18.4662,489,EU,PL,PL-PM,Gdańsk,yes,EPGD,GDN,EPGD,,https://airport.gdansk.pl,https://en.wikipedia.org/wiki/EPGD,`,
		`2,EPWA,large_airport,"Warsaw Chopin Airport",52.1657,20.9671,362,EU,PL,PL-MZ,Warsaw,yes,EPWA,WAW,EPWA,,,https://en.wikipedia.org/wiki/EPWA,`,
		`3,EPPR,small_airport,"Pruszcz Gdański Airfield",54.2481,18.6717,20,EU,PL,PL-PM,Pruszcz Gdański,no,EPPR,,EPPR,,,,`,
		`4,CLOSED1,closed,"Old Closed Field",54.30,18.50,10,EU,PL,PL-PM,Test,no,CLOSED1,,,,,,`,
	}, "\n")

	portsJSON := `{
		"ports": [
			{"wpi_port_id":28710,"wpi_port_name":"GDANSK","state":"Pomerania","country":"Poland","latitude":54.35,"longitude":18.67,"channel_depth_max_m":17.0,"cargo_pier_depth_max_m":15.5,"max_vessel_size":"large vessels","point_of_interest":"Gdansk","port_size":"Major"},
			{"wpi_port_id":28720,"wpi_port_name":"GDYNIA","state":"Pomerania","country":"Poland","latitude":54.53,"longitude":18.55,"channel_depth_max_m":14.5,"cargo_pier_depth_max_m":13.5,"max_vessel_size":"medium vessels","point_of_interest":"Gdynia","port_size":"Major"}
		]
	}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/airports.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte(airportsCSV))
		case r.URL.Path == "/ports.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(portsJSON))
		case r.URL.Path == "/v0/callsign/LOT3801":
			_, _ = w.Write([]byte(`{"response":{"flightroute":{"callsign":"LOT3801","callsign_iata":"LO3801","airline":{"name":"LOT Polish Airlines","iata":"LO"},"origin":{"icao_code":"EPWA","iata_code":"WAW","name":"Warsaw Chopin","municipality":"Warsaw","country_iso_name":"PL","latitude":52.1657,"longitude":20.9671},"destination":{"icao_code":"EPGD","iata_code":"GDN","name":"Gdansk Airport","municipality":"Gdansk","country_iso_name":"PL","latitude":54.3776,"longitude":18.4662}}}}`))
		case r.URL.Path == "/v0/aircraft/48AE01":
			_, _ = w.Write([]byte(`{"response":{"aircraft":{"type":"787 8","icao_type":"B788","manufacturer":"Boeing","registration":"SP-LRB","registered_owner":"LOT Polish Airlines","url_photo_thumbnail":"https://airport-data.com/images/aircraft/thumbnails/001/749/001749599.jpg"}}}`))
		case r.URL.Path == "/tracks/all":
			_, _ = w.Write([]byte(`{"icao24":"48ae01","path":[[1700000000,52.2,20.9,1000,320,false],[1700000600,53.1,19.8,8000,320,false]]}`))
		case r.URL.Path == "/gios/station/findAll":
			_, _ = w.Write([]byte(`{"Lista stacji pomiarowych":[{"Identyfikator stacji":11,"Kod stacji":"PmGdaPow","Nazwa stacji":"Gdańsk Wrzeszcz","WGS84 φ N":"54.3802","WGS84 λ E":"18.6203","Nazwa miasta":"Gdańsk","Województwo":"POMORSKIE","Ulica":"ul. Leczkowa"}],"totalPages":1}`))
		case r.URL.Path == "/gios/aqindex/getIndex/11":
			_, _ = w.Write([]byte(`{"AqIndex":{"Wartość indeksu":1,"Nazwa kategorii indeksu":"Dobry","Data wykonania obliczeń indeksu":"2026-12-10 07:00:00","Nazwa kategorii indeksu dla wskaźnika PM10":"Dobry","Nazwa kategorii indeksu dla wskaźnika PM2.5":"Bardzo dobry"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.airportsCSVURL = srv.URL + "/airports.csv"
	svc.portsJSONURL = srv.URL + "/ports.json"
	svc.adsbdbBase = srv.URL + "/v0"
	svc.openSkyTrackURL = srv.URL + "/tracks/all"
	svc.giosBaseURL = srv.URL + "/gios"

	// 1. Airports bbox & closed exclusion
	req := httptest.NewRequest(http.MethodGet, "/api/live/airports?bbox=18.0,54.0,19.0,54.8", nil)
	rec := httptest.NewRecorder()
	svc.HandleAirports(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("airports HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var acFC GeoJSONFeatureCollection
	if err := json.Unmarshal(rec.Body.Bytes(), &acFC); err != nil {
		t.Fatal(err)
	}
	if acFC.Count != 2 {
		t.Fatalf("expected 2 non-closed airports in Gdansk bbox, got %d", acFC.Count)
	}

	// 2. Ports bbox & UN/LOCODE resolver
	reqP := httptest.NewRequest(http.MethodGet, "/api/live/ports?bbox=18.0,54.0,19.0,55.0", nil)
	recP := httptest.NewRecorder()
	svc.HandlePorts(recP, reqP)
	if recP.Code != http.StatusOK {
		t.Fatalf("ports HTTP %d", recP.Code)
	}
	var pFC GeoJSONFeatureCollection
	_ = json.Unmarshal(recP.Body.Bytes(), &pFC)
	if pFC.Count != 2 {
		t.Fatalf("expected 2 ports, got %d", pFC.Count)
	}
	if resolved := svc.ResolvePortDestination(context.Background(), "PL GDN"); resolved == nil || resolved.Name != "GDANSK" {
		t.Fatalf("expected PL GDN to resolve to GDANSK, got %+v", resolved)
	}
	if resolved := svc.ResolvePortDestination(context.Background(), "PLGDY"); resolved == nil || resolved.Name != "GDYNIA" {
		t.Fatalf("expected PLGDY to resolve to GDYNIA, got %+v", resolved)
	}

	// 3. Aircraft details (route + flown track + photo proxy)
	reqD := httptest.NewRequest(http.MethodGet, "/api/live/aircraft/details?icao24=48ae01&callsign=LOT3801&lon=19.2&lat=53.6", nil)
	recD := httptest.NewRecorder()
	svc.HandleAircraftDetails(recD, reqD)
	if recD.Code != http.StatusOK {
		t.Fatalf("aircraft details HTTP %d: %s", recD.Code, recD.Body.String())
	}
	var detail map[string]any
	_ = json.Unmarshal(recD.Body.Bytes(), &detail)
	if detail["has_route"] != true || detail["has_live_path"] != true {
		t.Fatalf("expected has_route and has_live_path true, got %+v", detail)
	}
	if acMap, ok := detail["aircraft"].(map[string]any); !ok || !strings.HasPrefix(acMap["photo_proxy_url"].(string), "/api/live/aircraft-photo?url=") {
		t.Fatalf("expected safe photo_proxy_url, got %+v", detail["aircraft"])
	}

	// 4. GIOŚ Air Quality
	reqG := httptest.NewRequest(http.MethodGet, "/api/live/air-quality", nil)
	recG := httptest.NewRecorder()
	svc.HandleAirQuality(recG, reqG)
	if recG.Code != http.StatusOK {
		t.Fatalf("air quality HTTP %d: %s", recG.Code, recG.Body.String())
	}
	var gFC GeoJSONFeatureCollection
	_ = json.Unmarshal(recG.Body.Bytes(), &gFC)
	if gFC.Count != 1 || gFC.Features[0].Properties["index_label"] != "Dobry" {
		t.Fatalf("unexpected GIOŚ output: %+v", gFC)
	}

	// 5. SSRF rejection on aircraft photo proxy
	reqBad := httptest.NewRequest(http.MethodGet, "/api/live/aircraft-photo?url=http://169.254.169.254/latest", nil)
	recBad := httptest.NewRecorder()
	svc.HandleAircraftPhoto(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for SSRF aircraft photo URL, got %d", recBad.Code)
	}
}

func TestAircraftSurfaceEmitterFilterAndHexdbRouteTrailFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/adsb/"):
			_, _ = w.Write([]byte(`{"ac":[
				{"hex":"4bb073","flight":"THY30W ","t":"B38M","category":"A3","lat":54.66,"lon":17.89,"alt_baro":34000,"gs":420,"track":250},
				{"hex":"~48e842","flight":"AKZIMA","category":"C0","lat":54.38,"lon":18.46,"alt_baro":"ground","gs":1},
				{"hex":"48e304","flight":"TWR","t":"TWR","lat":54.38,"lon":18.46,"alt_baro":"ground","gs":0}
			]}`))
		case r.URL.Path == "/hexdb/route/icao/RYR999":
			_, _ = w.Write([]byte(`{"flight":"RYR999","route":"EPWA-EPGD"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.adsbdbBase = srv.URL + "/adsbdb"
	svc.hexdbBase = srv.URL + "/hexdb"
	svc.openSkyTrackURL = srv.URL + "/opensky"
	svc.airportsCSVURL = ""
	svc.airportsByICAO = map[string]airportEntry{
		"EPWA": {ICAO: "EPWA", IATA: "WAW", Name: "Warsaw Chopin", Lat: 52.1657, Lon: 20.9671, Country: "PL"},
		"EPGD": {ICAO: "EPGD", IATA: "GDN", Name: "Gdańsk Lech Wałęsa", Lat: 54.3776, Lon: 18.4662, Country: "PL"},
	}

	// 1. Surface vehicles (C0) and tower beacons (TWR) must be filtered out; real aircraft emits both icao and icao24
	fc, err := svc.fetchAircraftFromADSB(t.Context(), srv.URL+"/adsb/point", "test")
	if err != nil {
		t.Fatalf("fetchAircraftFromADSB: %v", err)
	}
	if fc.Count != 1 {
		t.Fatalf("expected 1 real aircraft (excluding C0 snowplow & TWR beacon), got %d: %+v", fc.Count, fc.Features)
	}
	if fc.Features[0].Properties["icao24"] != "4bb073" || fc.Features[0].Properties["icao"] != "4BB073" {
		t.Fatalf("expected both icao and icao24, got %+v", fc.Features[0].Properties)
	}

	// 2. Recorded ADS-B trail + hexdb route fallback when adsbdb and OpenSky return 404
	svc.recordAircraftPositions([]GeoJSONFeature{
		{Geometry: GeoJSONGeometry{Coordinates: []float64{20.1, 52.8}}, Properties: map[string]any{"icao24": "48c124"}},
	})
	svc.recordAircraftPositions([]GeoJSONFeature{
		{Geometry: GeoJSONGeometry{Coordinates: []float64{19.5, 53.5}}, Properties: map[string]any{"icao24": "48c124"}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/live/aircraft/details?icao24=48c124&callsign=RYR999&lon=19.0&lat=54.0", nil)
	rec := httptest.NewRecorder()
	svc.HandleAircraftDetails(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("details HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail["has_route"] != true || detail["has_live_path"] != true {
		t.Fatalf("expected hexdb route + recorded trail fallback, got %+v", detail)
	}
	if int(detail["track_points"].(float64)) < 3 {
		t.Fatalf("expected >= 3 track points (2 recorded + current), got %v", detail["track_points"])
	}
}
