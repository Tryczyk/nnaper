package live

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

const (
	defaultHydroURL = "https://danepubliczne.imgw.pl/api/data/hydro"
	hydroTTL        = 10 * time.Minute
	hydroStaleAfter = 24 * time.Hour
)

type imgwHydroRow struct {
	StationID  string `json:"id_stacji"`
	Station    string `json:"stacja"`
	River      string `json:"rzeka"`
	Voivode    string `json:"wojewodztwo"`
	Lon        string `json:"lon"`
	Lat        string `json:"lat"`
	RiverKM    string `json:"kilometr_biegu_rzeki"`
	AlarmCM    string `json:"stan_alarmowy"`
	WarningCM  string `json:"stan_ostrzegawczy"`
	LevelCM    string `json:"stan_wody"`
	MeasuredAt string `json:"stan_wody_data_pomiaru"`
	WaterTemp  string `json:"temperatura_wody"`
	Flow       string `json:"przeplyw"`
	Ice        string `json:"zjawisko_lodowe"`
}

// hydroStatus porównuje stan wody z progami stacji. Bez progów wiadomo tylko, ile jest wody.
func hydroStatus(level, warning, alarm float64, hasLevel, hasWarning, hasAlarm, stale bool) string {
	switch {
	case !hasLevel || stale:
		return "none"
	case hasAlarm && level >= alarm:
		return "alarm"
	case hasWarning && level >= warning:
		return "warning"
	case hasWarning || hasAlarm:
		return "normal"
	default:
		return "unrated"
	}
}

func hydroFeatures(rows []imgwHydroRow, now time.Time) []GeoJSONFeature {
	out := make([]GeoJSONFeature, 0, len(rows))
	for _, r := range rows {
		lon, okLon := parseOptionalFloat(r.Lon)
		lat, okLat := parseOptionalFloat(r.Lat)
		if !okLon || !okLat || !validLonLat(lon, lat) {
			continue
		}
		level, hasLevel := parseOptionalFloat(r.LevelCM)
		warning, hasWarning := parseOptionalFloat(r.WarningCM)
		alarm, hasAlarm := parseOptionalFloat(r.AlarmCM)
		// IMGW podaje czas pomiaru w UTC.
		measured, err := time.Parse(time.DateTime, r.MeasuredAt)
		status := hydroStatus(level, warning, alarm, hasLevel, hasWarning, hasAlarm, err != nil || now.Sub(measured) > hydroStaleAfter)
		props := map[string]any{
			"station_id": r.StationID,
			"station":    r.Station,
			"river":      r.River,
			"region":     r.Voivode,
			"status":     status,
			"source":     "IMGW-PIB (Otwarte Dane)",
		}
		if err == nil {
			props["measured_at"] = measured.Format(time.RFC3339)
		}
		for key, raw := range map[string]string{
			"level_cm": r.LevelCM, "warning_cm": r.WarningCM, "alarm_cm": r.AlarmCM,
			"river_km": r.RiverKM, "water_temp_c": r.WaterTemp, "flow_m3s": r.Flow,
		} {
			if v, ok := parseOptionalFloat(raw); ok {
				props[key] = v
			}
		}
		if ice, ok := parseOptionalFloat(r.Ice); ok && ice > 0 {
			props["ice"] = true
		}
		out = append(out, GeoJSONFeature{
			Type:       "Feature",
			ID:         "hydro:" + r.StationID,
			Geometry:   GeoJSONGeometry{Type: "Point", Coordinates: []float64{lon, lat}},
			Properties: props,
		})
	}
	return out
}

// HandleHydro returns river gauges with their warning and alarm levels (IMGW-PIB).
func (s *Service) HandleHydro(w http.ResponseWriter, r *http.Request) {
	rows, err := s.hydro.get(r.Context(), hydroTTL, func(ctx context.Context) ([]imgwHydroRow, error) {
		var rows []imgwHydroRow
		if err := s.fetchJSON(ctx, s.hydroURL, nil, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, errors.New("pusta lista stacji")
		}
		return rows, nil
	})
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Stany rzek IMGW-PIB są chwilowo niedostępne.")
		return
	}
	features := hydroFeatures(rows, time.Now())
	high := 0
	for _, f := range features {
		if st, _ := f.Properties["status"].(string); strings.HasPrefix(st, "alarm") || st == "warning" {
			high++
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"type":       "FeatureCollection",
		"source":     "IMGW-PIB (danepubliczne.imgw.pl)",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
		"count":      len(features),
		"high_count": high,
		"features":   features,
	})
}
