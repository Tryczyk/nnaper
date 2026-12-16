package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGdyniaCarrierFromFleetCode(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"2021", "PKM Gdynia (GKM)"},
		{"#2298", "PKM Gdynia (GKM)"},
		{"3082", "PKT Gdynia (GKM)"},
		{"4043", "IREX-TRANS"},
		{"5020", "PKA Gdynia (GKM)"},
		{"6230", "PKS Gdynia S.A."},
		{"7043", "P.A. Gryf"},
		{"7851", "P.A. Gryf"},
		{"151", "Euromatpol"},
		{"128", "Gdyńska Komunikacja Miejska (zabytkowy)"},
	}
	for _, tc := range cases {
		if got := gdyniaCarrierFromFleetCode(tc.code); got != tc.want {
			t.Errorf("gdyniaCarrierFromFleetCode(%q) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestParseGdyniaFleetHTML(t *testing.T) {
	sample := `
<div class="vehicles-row">
  <div class="vehicle-desc">
    <div class="nr-inventory">4043</div>
    <div class="vehicle-details">
      <div class="detail brand-id">SOLBUS</div>
      <div class="detail model-id">SM12</div>
      <div class="detail production-year">2015</div>
    </div>
    <div class="carried-id">Irex-Trans</div>
    <div class="equipment"></div>
  </div>
</div>
<div class="vehicles-row">
  <div class="vehicle-desc">
    <div class="nr-inventory">5020</div>
    <div class="vehicle-details">
      <div class="detail brand-id">SOLARIS</div>
      <div class="detail model-id">URBINO 12 [IV]</div>
      <div class="detail production-year">2022</div>
    </div>
    <div class="carried-id">Gdyńska Komunikacja Miejska</div>
    <div class="equipment"></div>
  </div>
</div>
<div class="vehicles-row">
  <div class="vehicle-desc">
    <div class="nr-inventory">7043</div>
    <div class="vehicle-details">
      <div class="detail brand-id">MAN</div>
      <div class="detail model-id">LION&#039;S CITY</div>
      <div class="detail production-year">2009</div>
    </div>
    <div class="carried-id">Przewozy Autobusowe Gryf</div>
    <div class="equipment"></div>
  </div>
</div>`

	got := parseGdyniaFleetHTML(sample)
	if len(got) != 3 {
		t.Fatalf("expected 3 vehicles, got %d", len(got))
	}
	if got["4043"].Carrier != "IREX-TRANS" || got["4043"].Model != "Solbus SM12 (2015)" {
		t.Errorf("unexpected 4043: %+v", got["4043"])
	}
	if got["5020"].Carrier != "PKA Gdynia (GKM)" || got["5020"].Model != "Solaris URBINO 12 [IV] (2022)" {
		t.Errorf("unexpected 5020: %+v", got["5020"])
	}
	if got["7043"].Carrier != "P.A. Gryf" || got["7043"].Model != "MAN LION'S CITY (2009)" {
		t.Errorf("unexpected 7043: %+v", got["7043"])
	}
}

func TestParseGdanskFleetJSON(t *testing.T) {
	raw := []byte(`{
		"results": [
			{"vehicleCode": "8051", "carrirer": "ReloBus", "brand": "MAN", "model": "Lion's City 12C", "productionYear": 2025},
			{"vehicleCode": "9001", "carrirer": "PKS Gdańsk", "brand": "Mercedes", "model": "Citaro C2", "productionYear": 2025}
		]
	}`)
	got := parseGdanskFleetJSON(raw)
	if len(got) != 2 {
		t.Fatalf("expected 2 vehicles, got %d", len(got))
	}
	if got["8051"].Carrier != "ReloBus" || got["8051"].Model != "MAN Lion's City 12C (2025)" {
		t.Errorf("unexpected 8051: %+v", got["8051"])
	}
	if got["9001"].Carrier != "PKS Gdańsk" || got["9001"].Model != "Mercedes Citaro C2 (2025)" {
		t.Errorf("unexpected 9001: %+v", got["9001"])
	}
}

func TestFetchGdyniaGPS(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vp":
			_, _ = w.Write([]byte(`{
				"entity": [{
					"id": "e1",
					"vehicle": {
						"trip": {"trip_id": "T105", "route_id": "10105"},
						"position": {"latitude": 54.5500, "longitude": 18.5100, "bearing": 0.0, "speed": 0.0},
						"current_stop_sequence": 2,
						"stop_id": "S2",
						"vehicle": {"id": "7043", "label": "7043"}
					}
				}]
			}`))
		case "/tu":
			_, _ = w.Write([]byte(`{
				"entity": [{
					"id": "T105",
					"trip_update": {
						"trip": {"trip_id": "T105"},
						"stop_time_update": [{"departure": {"delay": 180}}]
					}
				}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.gdyniaVPURL = ts.URL + "/vp"
	svc.gdyniaTUURL = ts.URL + "/tu"
	svc.gdyniaRoutesURL = ""
	svc.gdyniaFleetBaseURL = ""
	svc.gdyniaFleet = map[string]fleetVehicleMeta{
		"7043": {Carrier: "P.A. Gryf", Model: "MAN Lion's City (2009)"},
	}
	svc.gdyniaFleetAt = time.Now()

	// Seed a minimal loaded GTFS feed for Gdynia so stops, headsign, and heading resolve
	svc.gtfs.mu.Lock()
	svc.gtfs.feeds["gdynia"] = &gtfsLoadedFeed{
		Spec: gtfsFeedSpec{ID: "gdynia", Name: "ZKM Gdynia", City: "Gdynia / Sopot / Okolice", Kind: "urban"},
		Stops: []gtfsStop{
			{ID: "S1", Name: "Kosakowo Centrum", Lat: 54.5400, Lon: 18.5000},
			{ID: "S2", Name: "Pogórze Górne", Lat: 54.5600, Lon: 18.5200},
		},
		StopByID: map[string]int32{"S1": 0, "S2": 1},
		Routes: []gtfsRoute{
			{ID: "10105", ShortName: "105", RouteType: 3, AgencyName: "ZKM Gdynia"},
		},
		RouteByID: map[string]int32{"10105": 0},
		Trips: []gtfsTrip{
			{
				ID:       "T105",
				RouteIdx: 0,
				ShapeIdx: -1,
				Headsign: "Redłowo Szpital",
				Stops: []gtfsStopTime{
					{StopIdx: 0, ArrSec: 36000, DepSec: 36000},
					{StopIdx: 1, ArrSec: 36300, DepSec: 36300},
				},
			},
		},
		TripByID: map[string]int32{"T105": 0},
	}
	svc.gtfs.mu.Unlock()

	feats := svc.fetchGdyniaGPS(context.Background())
	if len(feats) != 1 {
		t.Fatalf("expected 1 feature, got %d", len(feats))
	}
	p := feats[0].Properties
	if p["carrier"] != "P.A. Gryf" {
		t.Errorf("carrier = %v, want P.A. Gryf", p["carrier"])
	}
	if p["vehicle_model"] != "MAN Lion's City (2009)" {
		t.Errorf("vehicle_model = %v", p["vehicle_model"])
	}
	if p["vehicle_code"] != "7043" || p["route"] != "105" || p["headsign"] != "Redłowo Szpital" {
		t.Errorf("unexpected route/code/headsign: %+v", p)
	}
	if p["prev_stop"] != "Kosakowo Centrum" || p["next_stop"] != "Pogórze Górne" {
		t.Errorf("unexpected stops: prev=%v next=%v", p["prev_stop"], p["next_stop"])
	}
	if p["delay_label"] != "+3 min opóźnienia" {
		t.Errorf("delay_label = %v, want +3 min opóźnienia", p["delay_label"])
	}
	if hdg, _ := p["heading"].(float64); hdg == 0 {
		t.Errorf("expected non-zero computed heading from next stop, got 0")
	}
}

func TestFetchSzczecinAndGdanskCarriers(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/szczecin":
			_, _ = w.Write([]byte(`{"data":[{"line_number":"75","vehicle_type":"bus","vehicle_number":"1501","vehicle_model":"Solaris Urbino 12","vehicle_operator":"SPA Klonowica","direction":"Dworzec","latitude":53.43,"longitude":14.55,"bearing":90,"velocity":30,"punctuality":0}]}`))
		case "/gdansk":
			_, _ = w.Write([]byte(`{"vehicles":[{"routeShortName":"127","headsign":"Jasień","vehicleCode":"8051","tripId":12,"speed":25,"delay":0,"lat":54.35,"lon":18.64,"direction":180}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := NewService(nil, Options{CacheDir: t.TempDir()})
	svc.szczecinVehURL = ts.URL + "/szczecin"
	svc.ztmGdanskGPSURL = ts.URL + "/gdansk"
	svc.gdanskFleetURL = ""
	svc.gdanskFleet = map[string]fleetVehicleMeta{
		"8051": {Carrier: "ReloBus", Model: "MAN Lion's City 12C (2025)"},
	}
	svc.gdanskFleetAt = time.Now()

	sz := svc.fetchSzczecinGPS(context.Background())
	if len(sz) != 1 || sz[0].Properties["carrier"] != "SPA Klonowica" {
		t.Fatalf("expected Szczecin carrier SPA Klonowica, got %+v", sz)
	}
	gd := svc.fetchGdanskGPS(context.Background())
	if len(gd) != 1 || gd[0].Properties["carrier"] != "ReloBus" || gd[0].Properties["vehicle_model"] != "MAN Lion's City 12C (2025)" {
		t.Fatalf("expected Gdansk carrier ReloBus + model, got %+v", gd)
	}
}
