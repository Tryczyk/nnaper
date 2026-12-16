package live

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultGdyniaVPURL        = "https://api.zdiz.gdynia.pl/pt/gdynia-vehiclePositions"
	defaultGdyniaTUURL        = "https://api.zdiz.gdynia.pl/pt/gdynia-tripUpdates"
	defaultGdyniaRoutesURL    = "https://api.zdiz.gdynia.pl/pt/routes"
	defaultGdyniaFleetBaseURL = "https://zkmgdynia.pl/pojazdy/search"
	defaultGdanskFleetURL     = "https://files.cloudgdansk.pl/d/otwarte-dane/ztm/baza-pojazdow.json"
	fleetCacheTTL             = 24 * time.Hour
)

type fleetVehicleMeta struct {
	Carrier string `json:"carrier"`
	Model   string `json:"model,omitempty"`
}

type gdyniaRouteInfo struct {
	ShortName string `json:"short_name"`
	AgencyID  int    `json:"agency_id"`
}

var (
	reGdyniaVehicleDesc = regexp.MustCompile(`(?s)<div class="vehicle-desc">(.*?)<div class="equipment">`)
	reGdyniaNrInv       = regexp.MustCompile(`class="[^"]*\bnr-inventory\b[^"]*">([^<]*)<`)
	reGdyniaBrand       = regexp.MustCompile(`class="[^"]*\bbrand-id\b[^"]*">([^<]*)<`)
	reGdyniaModel       = regexp.MustCompile(`class="[^"]*\bmodel-id\b[^"]*">([^<]*)<`)
	reGdyniaYear        = regexp.MustCompile(`class="[^"]*\bproduction-year\b[^"]*">([^<]*)<`)
	reGdyniaCarrier     = regexp.MustCompile(`class="[^"]*\bcarried-id\b[^"]*">([^<]*)<`)
)

// gdyniaCarrierFromFleetCode resolves the ZKM Gdynia operating carrier from the official
// 4-digit (or 3-digit) fleet inventory number.
func gdyniaCarrierFromFleetCode(code string) string {
	c := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(code), "#"))
	if c == "" {
		return ""
	}
	if n, err := strconv.Atoi(c); err == nil {
		if n >= 151 && n <= 159 {
			return "Euromatpol"
		}
		if n == 128 || n == 359 || n == 10121 || n == 12096 {
			return "Gdyńska Komunikacja Miejska (zabytkowy)"
		}
	}
	if len(c) == 4 {
		switch c[0] {
		case '2':
			return "PKM Gdynia (GKM)"
		case '3':
			return "PKT Gdynia (GKM)"
		case '4':
			return "IREX-TRANS"
		case '5':
			return "PKA Gdynia (GKM)"
		case '6':
			return "PKS Gdynia S.A."
		case '7':
			return "P.A. Gryf"
		case '8':
			return "BP Tour / prywatny"
		}
	}
	return ""
}

func normalizeGdyniaCarrier(rawCarrier, code string) string {
	raw := strings.TrimSpace(html.UnescapeString(rawCarrier))
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "gdyńska komunikacja miejska"):
		if byCode := gdyniaCarrierFromFleetCode(code); byCode != "" {
			return byCode
		}
		return "Gdyńska Komunikacja Miejska"
	case strings.Contains(low, "gryf"):
		return "P.A. Gryf"
	case strings.Contains(low, "irex"):
		return "IREX-TRANS"
	case raw != "":
		return raw
	default:
		return gdyniaCarrierFromFleetCode(code)
	}
}

func gdyniaFallbackCarrierByAgency(agencyID int) string {
	switch agencyID {
	case 5:
		return "PKT Gdynia (GKM)"
	case 7:
		return "P.A. Gryf"
	case 9:
		return "PKS Gdynia S.A."
	default:
		return ""
	}
}

func formatFleetBrand(brand string) string {
	b := strings.TrimSpace(html.UnescapeString(brand))
	switch strings.ToUpper(b) {
	case "MERCEDES-BENZ":
		return "Mercedes-Benz"
	case "SOLARIS":
		return "Solaris"
	case "SOLBUS":
		return "Solbus"
	case "JELCZ":
		return "Jelcz"
	case "FORD":
		return "Ford"
	case "SAURER":
		return "Saurer"
	case "ŠKODA", "SKODA":
		return "Škoda"
	case "MAN":
		return "MAN"
	case "ZIU":
		return "ZiU"
	default:
		return b
	}
}

func formatFleetModel(brand, model, year string) string {
	b := formatFleetBrand(brand)
	m := strings.TrimSpace(html.UnescapeString(model))
	m = strings.ReplaceAll(m, "`", "'")
	y := strings.TrimSpace(year)
	if y == "0" {
		y = ""
	}
	name := strings.TrimSpace(strings.TrimSpace(b + " " + m))
	if name == "" {
		return ""
	}
	if y != "" {
		return fmt.Sprintf("%s (%s)", name, y)
	}
	return name
}

func parseGdyniaFleetHTML(htmlDoc string) map[string]fleetVehicleMeta {
	blocks := reGdyniaVehicleDesc.FindAllStringSubmatch(htmlDoc, -1)
	if len(blocks) == 0 {
		return nil
	}
	out := make(map[string]fleetVehicleMeta, len(blocks))
	extract := func(re *regexp.Regexp, s string) string {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			return strings.TrimSpace(html.UnescapeString(m[1]))
		}
		return ""
	}
	for _, blk := range blocks {
		body := blk[1]
		nr := extract(reGdyniaNrInv, body)
		if nr == "" {
			continue
		}
		carrier := normalizeGdyniaCarrier(extract(reGdyniaCarrier, body), nr)
		model := formatFleetModel(extract(reGdyniaBrand, body), extract(reGdyniaModel, body), extract(reGdyniaYear, body))
		out[nr] = fleetVehicleMeta{
			Carrier: carrier,
			Model:   model,
		}
	}
	return out
}

func parseGdanskFleetJSON(raw []byte) map[string]fleetVehicleMeta {
	var payload struct {
		Results []struct {
			VehicleCode    string `json:"vehicleCode"`
			Carrirer       string `json:"carrirer"` // intentional upstream typo in ZTM Gdańsk JSON
			Carrier        string `json:"carrier"`
			Brand          string `json:"brand"`
			Model          string `json:"model"`
			ProductionYear int    `json:"productionYear"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload.Results) == 0 {
		return nil
	}
	out := make(map[string]fleetVehicleMeta, len(payload.Results))
	for _, r := range payload.Results {
		code := strings.TrimSpace(r.VehicleCode)
		if code == "" {
			continue
		}
		carrier := strings.TrimSpace(r.Carrirer)
		if carrier == "" {
			carrier = strings.TrimSpace(r.Carrier)
		}
		year := ""
		if r.ProductionYear > 1900 {
			year = strconv.Itoa(r.ProductionYear)
		}
		out[code] = fleetVehicleMeta{
			Carrier: carrier,
			Model:   formatFleetModel(r.Brand, r.Model, year),
		}
	}
	return out
}

func loadFleetCacheFile(path string, ttl time.Duration) (map[string]fleetVehicleMeta, bool) {
	if path == "" {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > ttl {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var m map[string]fleetVehicleMeta
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return nil, false
	}
	return m, true
}

func saveFleetCacheFile(path string, m map[string]fleetVehicleMeta) {
	if path == "" || len(m) == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if raw, err := json.Marshal(m); err == nil {
		_ = os.WriteFile(path, raw, 0o644)
	}
}

func (s *Service) fetchText(ctx context.Context, rawURL string, maxBytes int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Service) ensureGdyniaFleetAsync() {
	if s.gdyniaFleetBaseURL == "" {
		return
	}
	s.fleetMu.RLock()
	fresh := len(s.gdyniaFleet) > 0 && time.Since(s.gdyniaFleetAt) < fleetCacheTTL
	loading := s.gdyniaFleetLoading
	s.fleetMu.RUnlock()
	if fresh || loading {
		return
	}

	cachePath := ""
	if s.cacheDir != "" {
		cachePath = filepath.Join(s.cacheDir, "gdynia_fleet.json")
	}
	if cached, ok := loadFleetCacheFile(cachePath, fleetCacheTTL); ok {
		s.fleetMu.Lock()
		s.gdyniaFleet = cached
		s.gdyniaFleetAt = time.Now()
		s.fleetMu.Unlock()
		return
	}

	s.fleetMu.Lock()
	if s.gdyniaFleetLoading || (len(s.gdyniaFleet) > 0 && time.Since(s.gdyniaFleetAt) < fleetCacheTTL) {
		s.fleetMu.Unlock()
		return
	}
	s.gdyniaFleetLoading = true
	baseURL := s.gdyniaFleetBaseURL
	s.fleetMu.Unlock()

	go func() {
		defer func() {
			s.fleetMu.Lock()
			s.gdyniaFleetLoading = false
			s.fleetMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		merged := make(map[string]fleetVehicleMeta, 400)
		for page := 1; page <= 20; page++ {
			u := baseURL
			if page > 1 {
				u = fmt.Sprintf("%s,page%d", baseURL, page)
			}
			doc, err := s.fetchText(ctx, u, 2<<20)
			if err != nil {
				break
			}
			parsed := parseGdyniaFleetHTML(doc)
			if len(parsed) == 0 {
				break
			}
			added := 0
			for k, v := range parsed {
				if _, exists := merged[k]; !exists {
					merged[k] = v
					added++
				}
			}
			if added == 0 {
				break
			}
		}
		if len(merged) > 0 {
			s.fleetMu.Lock()
			s.gdyniaFleet = merged
			s.gdyniaFleetAt = time.Now()
			s.fleetMu.Unlock()
			saveFleetCacheFile(cachePath, merged)
		}
	}()
}

func (s *Service) lookupGdyniaFleet(code string) fleetVehicleMeta {
	c := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(code), "#"))
	if c == "" {
		return fleetVehicleMeta{}
	}
	s.ensureGdyniaFleetAsync()
	s.fleetMu.RLock()
	meta, ok := s.gdyniaFleet[c]
	s.fleetMu.RUnlock()
	if ok && meta.Carrier != "" {
		return meta
	}
	return fleetVehicleMeta{
		Carrier: gdyniaCarrierFromFleetCode(c),
		Model:   meta.Model,
	}
}

func (s *Service) ensureGdyniaRoutesAsync() {
	if s.gdyniaRoutesURL == "" {
		return
	}
	s.fleetMu.RLock()
	fresh := len(s.gdyniaRoutes) > 0 && time.Since(s.gdyniaRoutesAt) < fleetCacheTTL
	loading := s.gdyniaRoutesLoading
	s.fleetMu.RUnlock()
	if fresh || loading {
		return
	}

	s.fleetMu.Lock()
	if s.gdyniaRoutesLoading || (len(s.gdyniaRoutes) > 0 && time.Since(s.gdyniaRoutesAt) < fleetCacheTTL) {
		s.fleetMu.Unlock()
		return
	}
	s.gdyniaRoutesLoading = true
	rawURL := s.gdyniaRoutesURL
	s.fleetMu.Unlock()

	go func() {
		defer func() {
			s.fleetMu.Lock()
			s.gdyniaRoutesLoading = false
			s.fleetMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var list []struct {
			RouteID        int    `json:"routeId"`
			AgencyID       int    `json:"agencyId"`
			RouteShortName string `json:"routeShortName"`
		}
		if err := s.fetchJSON(ctx, rawURL, nil, &list); err != nil || len(list) == 0 {
			return
		}
		m := make(map[string]gdyniaRouteInfo, len(list))
		for _, r := range list {
			m[strconv.Itoa(r.RouteID)] = gdyniaRouteInfo{
				ShortName: strings.TrimSpace(r.RouteShortName),
				AgencyID:  r.AgencyID,
			}
		}
		s.fleetMu.Lock()
		s.gdyniaRoutes = m
		s.gdyniaRoutesAt = time.Now()
		s.fleetMu.Unlock()
	}()
}

func (s *Service) lookupGdyniaRouteInfo(routeID string) (gdyniaRouteInfo, bool) {
	if routeID == "" {
		return gdyniaRouteInfo{}, false
	}
	s.ensureGdyniaRoutesAsync()
	s.fleetMu.RLock()
	info, ok := s.gdyniaRoutes[strings.TrimSpace(routeID)]
	s.fleetMu.RUnlock()
	return info, ok
}

func (s *Service) ensureGdanskFleetAsync() {
	if s.gdanskFleetURL == "" {
		return
	}
	s.fleetMu.RLock()
	fresh := len(s.gdanskFleet) > 0 && time.Since(s.gdanskFleetAt) < fleetCacheTTL
	loading := s.gdanskFleetLoading
	s.fleetMu.RUnlock()
	if fresh || loading {
		return
	}

	cachePath := ""
	if s.cacheDir != "" {
		cachePath = filepath.Join(s.cacheDir, "gdansk_fleet.json")
	}
	if cached, ok := loadFleetCacheFile(cachePath, fleetCacheTTL); ok {
		s.fleetMu.Lock()
		s.gdanskFleet = cached
		s.gdanskFleetAt = time.Now()
		s.fleetMu.Unlock()
		return
	}

	s.fleetMu.Lock()
	if s.gdanskFleetLoading || (len(s.gdanskFleet) > 0 && time.Since(s.gdanskFleetAt) < fleetCacheTTL) {
		s.fleetMu.Unlock()
		return
	}
	s.gdanskFleetLoading = true
	rawURL := s.gdanskFleetURL
	s.fleetMu.Unlock()

	go func() {
		defer func() {
			s.fleetMu.Lock()
			s.gdanskFleetLoading = false
			s.fleetMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		raw, err := s.fetchBinary(ctx, rawURL, 8<<20)
		if err != nil {
			return
		}
		parsed := parseGdanskFleetJSON(raw)
		if len(parsed) > 0 {
			s.fleetMu.Lock()
			s.gdanskFleet = parsed
			s.gdanskFleetAt = time.Now()
			s.fleetMu.Unlock()
			saveFleetCacheFile(cachePath, parsed)
		}
	}()
}

func (s *Service) lookupGdanskFleet(code string) fleetVehicleMeta {
	c := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(code), "#"))
	if c == "" {
		return fleetVehicleMeta{}
	}
	s.ensureGdanskFleetAsync()
	s.fleetMu.RLock()
	meta := s.gdanskFleet[c]
	s.fleetMu.RUnlock()
	return meta
}

func (s *Service) enrichTransitVehicleMeta(feedID, vehicleCode, routeID string) (carrier, model string) {
	switch feedID {
	case "gdynia":
		if vehicleCode != "" {
			meta := s.lookupGdyniaFleet(vehicleCode)
			return meta.Carrier, meta.Model
		}
		if info, ok := s.lookupGdyniaRouteInfo(routeID); ok {
			return gdyniaFallbackCarrierByAgency(info.AgencyID), ""
		}
		return "", ""
	case "gdansk":
		if vehicleCode != "" {
			meta := s.lookupGdanskFleet(vehicleCode)
			return meta.Carrier, meta.Model
		}
		return "", ""
	case "krakow_t", "krakow_a":
		return "MPK Kraków", ""
	case "krakow_m":
		return "Mobilis", ""
	default:
		return "", ""
	}
}
