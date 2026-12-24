package live

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const fuelFixture = `{"data":{
  "current":{"validFrom":"2026-12-24","pb95":5.93,"pb98":6.57,"diesel":6.97,"monitorPolski":"M.P. 2026 poz. 1263","sourceUrl":"https://monitorpolski.gov.pl/a.pdf"},
  "upcoming":null,
  "history":[
    {"validFrom":"2026-12-22","pb95":5.93,"pb98":6.56,"diesel":6.93},
    {"validFrom":"2026-12-23","pb95":5.92,"pb98":6.55,"diesel":6.91,"sourceUrl":"javascript:alert(1)"},
    {"validFrom":"2026-12-24","pb95":5.93,"pb98":6.57,"diesel":6.97,"sourceUrl":"https://monitorpolski.gov.pl/a.pdf"},
    {"validFrom":"2026-12-25","pb95":0,"pb98":6.57,"diesel":6.97}
  ]}}`

func TestSelectFuelPrices(t *testing.T) {
	list, err := parseFuelPrices([]byte(fuelFixture))
	if err != nil || len(list) != 3 {
		t.Fatalf("parse: %d entries, err=%v", len(list), err)
	}
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

	// Published in advance: on the 23rd the prices for the 24th are only upcoming.
	got := selectFuelPrices(list, day("2026-12-23"))
	if got.Current == nil || got.Current.Diesel != 6.91 || got.Previous.Diesel != 6.93 || got.Upcoming == nil || got.Upcoming.Diesel != 6.97 {
		t.Fatalf("23rd: %+v", got)
	}
	if got.Current.URL != "" {
		t.Fatalf("unsafe URL passed through: %q", got.Current.URL)
	}

	got = selectFuelPrices(list, day("2026-12-28"))
	if got.Current == nil || got.Current.ValidFrom != "2026-12-24" || got.Upcoming != nil {
		t.Fatalf("holiday gap: %+v", got)
	}
	if got = selectFuelPrices(list, day("2027-01-05")); got.Current != nil {
		t.Fatalf("expired prices shown as current: %+v", got.Current)
	}
	if _, err := parseFuelPrices([]byte(`{"data":{}}`)); err == nil {
		t.Fatal("empty data must be an error")
	}
}

func TestHandleFuelPricesCachesAndSurvivesSourceFailure(t *testing.T) {
	calls, fail := 0, false
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(fuelFixture))
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.fuelPricesURL = src.URL
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.HandleFuelPrices(rec, httptest.NewRequest(http.MethodGet, "/api/live/fuel-prices", nil))
		return rec
	}

	fail = true
	if rec := get(); rec.Code != http.StatusBadGateway {
		t.Fatalf("no data: got %d, want 502", rec.Code)
	}
	fail = false
	s.fuel.nextFetch = time.Time{}
	rec := get()
	get()
	var out fuelPricesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.SourceURL == "" {
		t.Fatalf("status=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	if len(out.History) != 0 {
		t.Fatal("history must be sent only on request")
	}
	hist := httptest.NewRecorder()
	s.HandleFuelPrices(hist, httptest.NewRequest(http.MethodGet, "/api/live/fuel-prices?history=1", nil))
	if err := json.Unmarshal(hist.Body.Bytes(), &out); err != nil || len(out.History) != len(s.fuel.list) || out.History[0].PB95 <= 0 {
		t.Fatalf("history: err=%v %+v", err, out.History)
	}
	if calls != 2 {
		t.Fatalf("source called %d times, want 2 (second read cached)", calls)
	}
	fail = true
	s.fuel.nextFetch = time.Time{}
	if rec := get(); rec.Code != http.StatusOK {
		t.Fatalf("last good data must survive a source failure, got %d", rec.Code)
	}
}
