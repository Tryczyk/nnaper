package live

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultCelestrakBase = "https://celestrak.org/NORAD/elements/gp.php"
	// CelesTrak odświeża dane co 2 h i blokuje zbyt częste pobieranie. Orbity starzeją się powoli.
	satelliteTTL = 6 * time.Hour
)

// Stacje kosmiczne z grupy "stations"; reszta tej grupy to moduły i statki do nich przycumowane.
var spaceStations = map[int64]string{25544: "ISS", 48274: "Tiangong"}

type satelliteSet struct {
	FetchedAt  time.Time         `json:"fetched_at"`
	Satellites []json.RawMessage `json:"satellites"`
}

func (s *Service) loadSatellites(ctx context.Context) (satelliteSet, error) {
	path := filepath.Join(s.cacheDir, "satellites.json")
	var disk satelliteSet
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &disk) == nil &&
		len(disk.Satellites) > 0 && time.Since(disk.FetchedAt) < satelliteTTL {
		return disk, nil // restart serwera nie pobiera danych ponownie
	}

	set := satelliteSet{FetchedAt: time.Now().UTC()}
	seen := map[int64]bool{}
	for _, group := range []string{"stations", "visual"} {
		var rows []json.RawMessage
		if err := s.fetchJSON(ctx, s.celestrakBase+"?GROUP="+group+"&FORMAT=json", nil, &rows); err != nil {
			if len(disk.Satellites) > 0 {
				return disk, nil
			}
			return satelliteSet{}, err
		}
		for _, raw := range rows {
			var head struct {
				ID int64 `json:"NORAD_CAT_ID"`
			}
			if json.Unmarshal(raw, &head) != nil || head.ID == 0 || seen[head.ID] {
				continue
			}
			if group == "stations" && spaceStations[head.ID] == "" {
				continue
			}
			seen[head.ID] = true
			set.Satellites = append(set.Satellites, raw)
		}
	}
	if len(set.Satellites) == 0 {
		return satelliteSet{}, errors.New("pusta lista satelitów")
	}
	if raw, err := json.Marshal(set); err == nil && os.MkdirAll(s.cacheDir, 0o755) == nil {
		_ = os.WriteFile(path, raw, 0o644)
	}
	return set, nil
}

// HandleSatellites returns orbital elements (CCSDS OMM) of the space stations and the brightest satellites.
// Positions and passes are computed in the browser.
func (s *Service) HandleSatellites(w http.ResponseWriter, r *http.Request) {
	set, err := s.satellites.get(r.Context(), time.Hour, s.loadSatellites)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Dane orbit CelesTrak są chwilowo niedostępne.")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"source":     "CelesTrak",
		"fetched_at": set.FetchedAt,
		"count":      len(set.Satellites),
		"satellites": set.Satellites,
	})
}
