package canard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"nnaper/internal/httpx"
	"strings"
	"time"
)

func coordsFromOverpass(pts []overpassCoord) [][2]float64 {
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if validCoord(p.Lat, p.Lon) {
			out = append(out, [2]float64{p.Lon, p.Lat})
		}
	}
	return out
}

func validCoord(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) &&
		!math.IsInf(lat, 0) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 &&
		!(lat == 0 && lon == 0)
}

func pointWKT(lon, lat float64) string {
	return fmt.Sprintf("POINT(%.6f %.6f)", lon, lat)
}

func lineWKT(coords [][2]float64) string {
	var sb strings.Builder
	sb.WriteString("LINESTRING(")
	for i, c := range coords {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(fmt.Sprintf("%.6f %.6f", c[0], c[1]))
	}
	sb.WriteString(")")
	return sb.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func ParseGeoJSONImport(raw []byte) ([]DeviceRecord, error) {
	var fc struct {
		Type     string `json:"type"`
		Features []struct {
			ID         any            `json:"id"`
			Properties map[string]any `json:"properties"`
			Geometry   struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(raw, &fc); err != nil {
		return nil, fmt.Errorf("niepoprawny GeoJSON: %w", err)
	}
	if fc.Type != "FeatureCollection" || len(fc.Features) == 0 {
		return nil, errors.New("oczekiwano FeatureCollection z co najmniej jednym obiektem")
	}

	propStr := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k]; ok && v != nil {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}

	out := make([]DeviceRecord, 0, len(fc.Features))
	for i, f := range fc.Features {
		cat := strings.ToLower(propStr(f.Properties, "category", "type"))
		switch cat {
		case "speed_camera", "fotoradar", "maxspeed":
			cat = "speed_camera"
		case "average_speed", "opp", "odcinkowy":
			cat = "average_speed"
		case "average_speed_point", "opp_gate":
			cat = "average_speed_point"
		case "red_light", "redlight", "rl", "traffic_signals":
			cat = "red_light"
		default:
			continue
		}

		extID := propStr(f.Properties, "external_id", "id", "canard_ref")
		if extID == "" && f.ID != nil {
			extID = fmt.Sprintf("import:%v", f.ID)
		}
		if extID == "" {
			extID = fmt.Sprintf("import:%s:%d", cat, i+1)
		}
		if !strings.HasPrefix(extID, "import:") {
			extID = "import:" + extID
		}

		tagsBytes, _ := json.Marshal(f.Properties)
		base := DeviceRecord{
			ExternalID:  extID,
			Source:      "canard_import",
			Category:    cat,
			Subtype:     propStr(f.Properties, "subtype"),
			Name:        propStr(f.Properties, "name", "nazwa", "locality"),
			Locality:    propStr(f.Properties, "locality", "miejscowosc", "city"),
			Voivodeship: propStr(f.Properties, "voivodeship", "wojewodztwo"),
			RoadRef:     propStr(f.Properties, "road_ref", "droga", "ref"),
			Maxspeed:    propStr(f.Properties, "maxspeed", "limit"),
			DeviceModel: propStr(f.Properties, "device_model", "model"),
			Direction:   propStr(f.Properties, "direction", "kierunek"),
			CanardRef:   propStr(f.Properties, "canard_ref"),
			TagsJSON:    string(tagsBytes),
		}

		switch f.Geometry.Type {
		case "Point":
			var pt []float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &pt); err != nil || len(pt) < 2 || !validCoord(pt[1], pt[0]) {
				continue
			}
			base.WKT = pointWKT(pt[0], pt[1])
			out = append(out, base)
		case "LineString":
			var line [][2]float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &line); err != nil || len(line) < 2 {
				continue
			}
			var clean [][2]float64
			for _, pt := range line {
				if validCoord(pt[1], pt[0]) {
					clean = append(clean, pt)
				}
			}
			if len(clean) < 2 {
				continue
			}
			base.WKT = lineWKT(clean)
			out = append(out, base)
			if cat == "average_speed" {
				addOPPGates(func(r DeviceRecord) {
					r.Source = "canard_import"
					out = append(out, r)
				}, extID, base.Name, base.Locality, base.RoadRef, base.Maxspeed, base.DeviceModel, base.Direction, base.CanardRef, base.TagsJSON, clean[0], clean[len(clean)-1])
			}
		}
	}

	if len(out) == 0 {
		return nil, errors.New("nie znaleziono poprawnych urządzeń CANARD w GeoJSON")
	}
	return out, nil
}

// HandleStatus returns current CANARD sync stats (public).
func (s *Service) HandleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	syncing := s.syncing
	s.mu.Unlock()

	var resp StatusResponse
	resp.Syncing = syncing
	err := s.pool.QueryRow(r.Context(), `
		SELECT last_synced_at, COALESCE(last_source, ''), COALESCE(last_error, ''),
		       speed_cameras_cnt, opp_sections_cnt, opp_gates_cnt, red_light_cnt
		FROM canard_sync_meta WHERE id = 1
	`).Scan(
		&resp.LastSyncedAt, &resp.LastSource, &resp.LastError,
		&resp.SpeedCamerasCnt, &resp.OPPSectionsCnt, &resp.OPPGatesCnt, &resp.RedLightCnt,
	)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu statusu CANARD")
		return
	}
	resp.TotalCount = resp.SpeedCamerasCnt + resp.OPPSectionsCnt + resp.RedLightCnt
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleSync triggers a background sync from public Overpass mirrors (admin-only).
func (s *Service) HandleSync(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
			"status":  "syncing",
			"message": "Synchronizacja CANARD już trwa.",
		})
		return
	}
	s.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if n, err := s.SyncFromOverpass(ctx); err != nil {
			log.Printf("[CANARD] Ręczna synchronizacja nie powiodła się: %v", err)
		} else {
			log.Printf("[CANARD] Ręczna synchronizacja zakończona: %d urządzeń.", n)
		}
	}()

	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
		"status":  "started",
		"message": "Rozpoczęto synchronizację urządzeń CANARD/OSM w tle.",
	})
}

// HandleImport imports a GeoJSON FeatureCollection of CANARD devices (admin-only).
func (s *Service) HandleImport(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxImportBytes+1))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Błąd odczytu danych importu")
		return
	}
	if int64(len(raw)) > maxImportBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Plik GeoJSON przekracza limit 15 MB")
		return
	}
	records, err := ParseGeoJSONImport(raw)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.upsertRecords(r.Context(), records, "canard_import"); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu urządzeń CANARD")
		return
	}
	if s.onSynced != nil {
		s.onSynced()
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"imported": len(records),
	})
}
