package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultFuelPricesURL = "https://public-api.finwire.pl/v1/fuel-prices"
	fuelSourceName       = "finwire.pl (obwieszczenia Ministra Energii, Monitor Polski)"
	fuelSourceURL        = "https://finwire.pl/ceny-paliw"
	fuelRefreshInterval  = 30 * time.Minute
	fuelRetryInterval    = 2 * time.Minute
	// Obwieszczenia wychodzą w dni robocze. Dłuższa cisza oznacza koniec cen maksymalnych albo awarię źródła.
	fuelMaxAgeDays = 7
)

// fuelMaxPrice is one announcement of the maximum retail prices (PLN per litre incl. VAT).
type fuelMaxPrice struct {
	ValidFrom     string  `json:"valid_from"`
	PB95          float64 `json:"pb95"`
	PB98          float64 `json:"pb98"`
	Diesel        float64 `json:"diesel"`
	MonitorPolski string  `json:"monitor_polski"`
	URL           string  `json:"url"`
}

// fuelPoint is a price change on the chart; the price holds until the next point.
type fuelPoint struct {
	ValidFrom string  `json:"valid_from"`
	PB95      float64 `json:"pb95"`
	PB98      float64 `json:"pb98"`
	Diesel    float64 `json:"diesel"`
}

type fuelPricesResponse struct {
	Current   *fuelMaxPrice `json:"current"`
	Previous  *fuelMaxPrice `json:"previous"`
	Upcoming  *fuelMaxPrice `json:"upcoming"`
	History   []fuelPoint   `json:"history,omitempty"`
	Source    string        `json:"source"`
	SourceURL string        `json:"source_url"`
}

type fuelPriceStore struct {
	mu        sync.Mutex
	list      []fuelMaxPrice // rosnąco po ValidFrom
	nextFetch time.Time
}

func parseFuelPrices(raw []byte) ([]fuelMaxPrice, error) {
	type item struct {
		ValidFrom     string  `json:"validFrom"`
		PB95          float64 `json:"pb95"`
		PB98          float64 `json:"pb98"`
		Diesel        float64 `json:"diesel"`
		MonitorPolski string  `json:"monitorPolski"`
		SourceURL     string  `json:"sourceUrl"`
	}
	var doc struct {
		Data struct {
			Current  *item  `json:"current"`
			Upcoming *item  `json:"upcoming"`
			History  []item `json:"history"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	items := doc.Data.History
	for _, it := range []*item{doc.Data.Current, doc.Data.Upcoming} {
		if it != nil {
			items = append(items, *it)
		}
	}

	plausible := func(v float64) bool { return v > 1 && v < 30 }
	byDay := make(map[string]fuelMaxPrice, len(items))
	for _, it := range items {
		if _, err := time.Parse(time.DateOnly, it.ValidFrom); err != nil || !plausible(it.PB95) || !plausible(it.PB98) || !plausible(it.Diesel) {
			continue
		}
		p := fuelMaxPrice{ValidFrom: it.ValidFrom, PB95: it.PB95, PB98: it.PB98, Diesel: it.Diesel, MonitorPolski: it.MonitorPolski}
		if strings.HasPrefix(it.SourceURL, "https://") {
			p.URL = it.SourceURL
		}
		byDay[it.ValidFrom] = p
	}
	if len(byDay) == 0 {
		return nil, fmt.Errorf("brak poprawnych cen w odpowiedzi")
	}
	list := make([]fuelMaxPrice, 0, len(byDay))
	for _, p := range byDay {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ValidFrom < list[j].ValidFrom })
	return list, nil
}

// selectFuelPrices picks what applies on the given day (YYYY-MM-DD). The source publishes
// tomorrow's prices in the afternoon, so its newest entry is often not in force yet.
func selectFuelPrices(list []fuelMaxPrice, today time.Time) fuelPricesResponse {
	out := fuelPricesResponse{Source: fuelSourceName, SourceURL: fuelSourceURL}
	day := today.Format(time.DateOnly)
	next := sort.Search(len(list), func(i int) bool { return list[i].ValidFrom > day })
	if next < len(list) {
		out.Upcoming = &list[next]
	}
	if next == 0 || list[next-1].ValidFrom < today.AddDate(0, 0, -fuelMaxAgeDays).Format(time.DateOnly) {
		return out
	}
	out.Current = &list[next-1]
	if next > 1 {
		out.Previous = &list[next-2]
	}
	return out
}

func (s *Service) fetchFuelPrices(ctx context.Context) ([]fuelMaxPrice, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.fuelPricesURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return parseFuelPrices(raw)
}

// fuelPriceList returns cached announcements, refreshing them at most every fuelRefreshInterval.
// When the source fails, the last good data stays in use and the next attempt waits fuelRetryInterval.
func (s *Service) fuelPriceList(ctx context.Context) []fuelMaxPrice {
	s.fuel.mu.Lock()
	defer s.fuel.mu.Unlock()
	if time.Now().Before(s.fuel.nextFetch) {
		return s.fuel.list
	}
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	list, err := s.fetchFuelPrices(fetchCtx)
	if err != nil {
		log.Printf("[FUEL] Nie udało się pobrać cen maksymalnych paliw: %v", err)
		s.fuel.nextFetch = time.Now().Add(fuelRetryInterval)
		return s.fuel.list
	}
	s.fuel.list = list
	s.fuel.nextFetch = time.Now().Add(fuelRefreshInterval)
	return list
}

// HandleFuelPrices returns the nationwide maximum fuel prices in Poland (the "CPN" package).
func (s *Service) HandleFuelPrices(w http.ResponseWriter, r *http.Request) {
	list := s.fuelPriceList(r.Context())
	if len(list) == 0 {
		httpx.WriteError(w, http.StatusBadGateway, "Ceny paliw są chwilowo niedostępne.")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	resp := selectFuelPrices(list, time.Now().In(warsawLocation))
	if r.URL.Query().Get("history") == "1" {
		for _, p := range list {
			resp.History = append(resp.History, fuelPoint{ValidFrom: p.ValidFrom, PB95: p.PB95, PB98: p.PB98, Diesel: p.Diesel})
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// Ceny obowiązują od północy czasu polskiego, niezależnie od APP_TIMEZONE.
var warsawLocation = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.UTC
	}
	return loc
}()
