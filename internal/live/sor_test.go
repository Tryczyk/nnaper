package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseSORWaitMinutes(t *testing.T) {
	cases := []struct {
		raw      string
		wantMin  int
		wantOver bool
		wantOK   bool
	}{
		{"-", 0, false, false},
		{"", 0, false, false},
		{"natychmiast", 0, false, true},
		{"poniżej 10 minut", 10, false, true},
		{"26 min", 26, false, true},
		{"107 min", 107, false, true},
		{"powyżej 60 minut", 61, true, true},
		{"powyżej 120 minut", 121, true, true},
		{"powyżej 240 minut", 241, true, true},
		{"1 godz. 15 min", 75, false, true},
	}

	for _, tc := range cases {
		gotMin, gotOver, gotOK := parseSORWaitMinutes(tc.raw)
		if gotMin != tc.wantMin || gotOver != tc.wantOver || gotOK != tc.wantOK {
			t.Fatalf("parseSORWaitMinutes(%q) = (%d, %v, %v), want (%d, %v, %v)",
				tc.raw, gotMin, gotOver, gotOK, tc.wantMin, tc.wantOver, tc.wantOK)
		}
	}
}

func TestParseSORDirectoryJSONMixedTypes(t *testing.T) {
	raw := `[
		{
			"id_gsl_miej": "",
			"nazwa_swd": "UCK GDAŃSK",
			"nazwa_miejsca": "Szpitalny Oddział Ratunkowy",
			"adr_lok_kod_poczt": "80-952",
			"adr_lok_miejsc": "Gdańsk",
			"adr_lok_ulica": "Smoluchowskiego",
			"adr_lok_nr_domu": 17,
			"lat": 54.3621,
			"lng": 18.6223,
			"Województwo": "Pomorskie",
			"numer_ksiegi": "000000011111-001"
		},
		{
			"id_gsl_miej": 14895,
			"nazwa_swd": "SZPITAL MORSKI",
			"adr_lok_miejsc": "Gdynia",
			"adr_lok_nr_domu": "1/2",
			"lat": "54.4820",
			"lng": "18.5410",
			"numer_ksiegi": "000000022222-002"
		}
	]`
	list, err := parseSORDirectoryJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parseSORDirectoryJSON error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 hospitals, got %d", len(list))
	}
	if list[0].HouseNumber != "17" || list[1].HouseNumber != "1/2" {
		t.Fatalf("unexpected house numbers: %q, %q", list[0].HouseNumber, list[1].HouseNumber)
	}
}

func TestParseTopsorSnapshotAndClassify(t *testing.T) {
	raw := sorTopsorRawResponse{
		ResStatus: 200,
		Expecting: 37,
		T:         1797951151,
	}
	_ = json.Unmarshal([]byte(`[
		{"name": "Priorytet niski", "count": 17, "wait": "powyżej 120 minut"},
		{"name": "Priorytet średni", "count": 15, "wait": "powyżej 60 minut"},
		{"name": "Rejestracja", "count": 2, "wait": "1 min"},
		{"name": "Triaż", "count": 2, "wait": "8 min"}
	]`), &raw.Data)

	snap := parseTopsorSnapshot(raw)
	if !snap.DataAvailable {
		t.Fatalf("expected DataAvailable=true")
	}
	if snap.TotalPatients != 37 || snap.WaitingForDoctor != 36 {
		t.Fatalf("unexpected counts: total=%d waiting=%d", snap.TotalPatients, snap.WaitingForDoctor)
	}
	if snap.MaxWaitMin != 121 || snap.WaitSeverity != "very_high" || snap.WaitColor != "#ef4444" {
		t.Fatalf("unexpected wait classification: min=%d sev=%s color=%s", snap.MaxWaitMin, snap.WaitSeverity, snap.WaitColor)
	}
	if len(snap.Stages) != 4 || snap.Stages[0].Name != "Rejestracja" || snap.Stages[1].Name != "Triaż" {
		t.Fatalf("expected stages ordered with Rejestracja, Triaż first, got %+v", snap.Stages)
	}
}

func TestFetchSingleTOPSOR(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"resstatus":200,"expecting":12,"t":1797951151,"data":[{"name":"Triaż","count":3,"wait":"15 min"}]}`))
	}))
	defer srv.Close()

	svc := NewService(nil, Options{})
	svc.sorAPIBaseURL = srv.URL

	snap, err := svc.fetchSingleTOPSOR(context.Background(), "000000011111-001")
	if err != nil {
		t.Fatalf("fetchSingleTOPSOR err: %v", err)
	}
	if !snap.DataAvailable || snap.TotalPatients != 12 || snap.WaitingForDoctor != 3 || snap.MaxWaitMin != 15 {
		t.Fatalf("unexpected snap: %+v", snap)
	}
}
