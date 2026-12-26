package live

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultGFSURL = "https://nomads.ncep.noaa.gov/cgi-bin/filter_gfs_1p00.pl"
	windTTL       = time.Hour
	windMaxLen    = 4 << 20
	// windStep is the resolution of the grid sent to the browser: one byte covers ±63.5 m/s.
	windStep = 0.5
)

type windData struct {
	ValidAt time.Time `json:"valid_at"`
	Cols    int       `json:"cols"`
	Rows    int       `json:"rows"`
	// U (eastward) and V (northward) hold one signed byte per grid point, in units of Step m/s:
	// rows from 90°N to 90°S, columns from 0° eastwards.
	Step float64 `json:"step"`
	U    string  `json:"u"`
	V    string  `json:"v"`
}

// gfsRuns lists the model runs that may be ready, newest first. A run starts every 6 h and is published about 4 h later.
func gfsRuns(now time.Time) []time.Time {
	latest := now.UTC().Add(-4 * time.Hour).Truncate(6 * time.Hour)
	return []time.Time{latest, latest.Add(-6 * time.Hour), latest.Add(-12 * time.Hour)}
}

func (s *Service) fetchWind(ctx context.Context, run time.Time, hour int) (windData, error) {
	q := url.Values{
		"file": {fmt.Sprintf("gfs.t%02dz.pgrb2.1p00.f%03d", run.Hour(), hour)},
		"dir":  {fmt.Sprintf("/gfs.%s/%02d/atmos", run.Format("20060102"), run.Hour())},

		"lev_10_m_above_ground": {"on"}, "var_UGRD": {"on"}, "var_VGRD": {"on"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.gfsURL+"?"+q.Encode(), nil)
	if err != nil {
		return windData{}, err
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return windData{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, windMaxLen))
	if err != nil {
		return windData{}, err
	}
	if res.StatusCode != http.StatusOK {
		return windData{}, fmt.Errorf("wiatr GFS: status %d", res.StatusCode)
	}
	fields, err := parseGRIB2(raw)
	if err != nil {
		return windData{}, err
	}
	out := windData{ValidAt: run.Add(time.Duration(hour) * time.Hour), Step: windStep}
	for _, f := range fields {
		if f.category != 2 || f.cols < 2 || f.rows < 2 {
			continue
		}
		out.Cols, out.Rows = f.cols, f.rows
		switch f.number {
		case 2:
			out.U = packWind(f.values)
		case 3:
			out.V = packWind(f.values)
		}
	}
	if out.U == "" || len(out.U) != len(out.V) {
		return windData{}, errors.New("wiatr GFS: brak składowych wiatru")
	}
	return out, nil
}

func packWind(values []float32) string {
	raw := make([]byte, len(values))
	for i, v := range values {
		raw[i] = byte(int8(math.Round(math.Max(-127, math.Min(127, float64(v)/windStep)))))
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func (s *Service) loadWind(ctx context.Context) (windData, error) {
	now := time.Now().UTC()
	var last error
	for _, run := range gfsRuns(now) {
		// Files are 3 h apart; the nearest one is at most 1.5 h away.
		hour := int(math.Round(now.Sub(run).Hours()/3)) * 3
		data, err := s.fetchWind(ctx, run, hour)
		if err == nil {
			return data, nil
		}
		last = err
	}
	return windData{}, last
}

// HandleWind returns the global wind 10 m above the ground from the NOAA GFS forecast.
func (s *Service) HandleWind(w http.ResponseWriter, r *http.Request) {
	data, err := s.wind.get(r.Context(), windTTL, s.loadWind)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Prognoza wiatru NOAA jest chwilowo niedostępna.", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=1800")
	httpx.WriteJSON(w, http.StatusOK, data)
}
