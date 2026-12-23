package live

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"nnaper/internal/httpx"
)

func (s *Service) HandleSOR(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rawBBox := strings.TrimSpace(r.URL.Query().Get("bbox"))
	rawQuery := strings.TrimSpace(r.URL.Query().Get("q"))
	cacheKey := rawBBox + "|" + strings.ToLower(rawQuery)

	if s.sorCache != nil {
		if cached, ok := s.sorCache.Get(cacheKey); ok {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=60")
			_, _ = w.Write(cached)
			return
		}
	}

	if s.pool == nil {
		httpx.WriteJSON(w, http.StatusOK, GeoJSONFeatureCollection{
			Type:     "FeatureCollection",
			Source:   sorAttributionSource,
			Updated:  time.Now().UTC().Format(time.RFC3339),
			Count:    0,
			Features: []GeoJSONFeature{},
		})
		return
	}

	var whereClauses []string
	var args []any
	argIdx := 1

	if rawBBox != "" {
		bb := parseBBoxParam(rawBBox, BBox{MinLon: 13.5, MinLat: 48.8, MaxLon: 24.5, MaxLat: 55.2})
		whereClauses = append(whereClauses, fmt.Sprintf("geom && ST_MakeEnvelope($%d, $%d, $%d, $%d, 4326)", argIdx, argIdx+1, argIdx+2, argIdx+3))
		args = append(args, bb.MinLon, bb.MinLat, bb.MaxLon, bb.MaxLat)
		argIdx += 4
	}
	if rawQuery != "" {
		like := "%" + rawQuery + "%"
		whereClauses = append(whereClauses, fmt.Sprintf("(name ILIKE $%d OR city ILIKE $%d OR street ILIKE $%d OR voivodeship ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, like)
		argIdx++
	}

	sqlQuery := `
		SELECT
			sor_key, book_number, name, department_name, city, street, house_number,
			postal_code, voivodeship, county, phone, website, notes,
			total_patients, waiting_for_doctor, max_wait_min, wait_label,
			wait_severity, wait_color, triage_stages::text, data_available,
			source_timestamp, updated_at, ST_X(geom), ST_Y(geom)
		FROM sor_queues
	`
	if len(whereClauses) > 0 {
		sqlQuery += " WHERE " + strings.Join(whereClauses, " AND ")
	}
	sqlQuery += " ORDER BY max_wait_min DESC, name ASC LIMIT 400"

	rows, err := s.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		log.Printf("[SOR] Błąd odczytu sor_queues: %v", err)
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać danych SOR")
		return
	}
	defer rows.Close()

	features := make([]GeoJSONFeature, 0, 256)
	var latestUpdated time.Time

	for rows.Next() {
		var (
			sorKey, bookNum, name, dept, city, street, houseNum string
			postal, voiv, county, phone, website, notes         string
			totalPat, waitDoc, maxWaitMin                       int
			waitLabel, waitSev, waitColor, stagesRaw            string
			dataAvail                                           bool
			srcTS                                               *time.Time
			updatedAt                                           time.Time
			lon, lat                                            float64
		)
		if err := rows.Scan(
			&sorKey, &bookNum, &name, &dept, &city, &street, &houseNum,
			&postal, &voiv, &county, &phone, &website, &notes,
			&totalPat, &waitDoc, &maxWaitMin, &waitLabel,
			&waitSev, &waitColor, &stagesRaw, &dataAvail,
			&srcTS, &updatedAt, &lon, &lat,
		); err != nil {
			continue
		}
		if updatedAt.After(latestUpdated) {
			latestUpdated = updatedAt
		}
		var stages []sorTriageStage
		_ = json.Unmarshal([]byte(stagesRaw), &stages)

		addrParts := []string{}
		if street != "" {
			if houseNum != "" {
				addrParts = append(addrParts, street+" "+houseNum)
			} else {
				addrParts = append(addrParts, street)
			}
		}
		if postal != "" || city != "" {
			addrParts = append(addrParts, strings.TrimSpace(postal+" "+city))
		}
		_, _, shortBadge := classifySORWait(maxWaitMin, dataAvail)
		mapLabel := shortBadge
		if dataAvail && waitDoc > 0 {
			mapLabel = fmt.Sprintf("%d os. · %s", waitDoc, shortBadge)
		} else if dataAvail {
			mapLabel = "0 os."
		}

		updatedStr := updatedAt.In(time.Local).Format("15:04 (02.01)")
		if srcTS != nil {
			updatedStr = srcTS.In(time.Local).Format("15:04 (02.01)")
		}

		features = append(features, GeoJSONFeature{
			Type: "Feature",
			ID:   sorKey,
			Geometry: GeoJSONGeometry{
				Type:        "Point",
				Coordinates: []float64{lon, lat},
			},
			Properties: map[string]any{
				"sor_key":            sorKey,
				"book_number":        bookNum,
				"name":               name,
				"department_name":    dept,
				"city":               city,
				"address":            strings.Join(addrParts, ", "),
				"voivodeship":        voiv,
				"county":             county,
				"phone":              phone,
				"website":            website,
				"notes":              notes,
				"total_patients":     totalPat,
				"waiting_for_doctor": waitDoc,
				"max_wait_min":       maxWaitMin,
				"wait_label":         waitLabel,
				"wait_severity":      waitSev,
				"wait_color":         waitColor,
				"short_badge":        shortBadge,
				"map_label":          mapLabel,
				"triage_stages":      stages,
				"data_available":     dataAvail,
				"updated_at":         updatedStr,
				"source":             sorAttributionSource,
			},
		})
	}

	upd := time.Now().UTC().Format(time.RFC3339)
	if !latestUpdated.IsZero() {
		upd = latestUpdated.UTC().Format(time.RFC3339)
	}
	fc := GeoJSONFeatureCollection{
		Type:     "FeatureCollection",
		Source:   sorAttributionSource,
		Updated:  upd,
		Count:    len(features),
		Features: features,
	}
	payload, err := json.Marshal(fc)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji GeoJSON SOR")
		return
	}
	if s.sorCache != nil {
		s.sorCache.Set(cacheKey, payload)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	_, _ = w.Write(payload)
}
