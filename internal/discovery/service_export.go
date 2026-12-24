package discovery

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"nnaper/internal/auth"
	"nnaper/internal/httpx"
	"nnaper/internal/osm"
)

// VisitedSegmentExportItem describes one visited OSM road edge in exported outputs.
type VisitedSegmentExportItem struct {
	EdgeID      int64   `json:"edge_id"`
	OSMWayID    int64   `json:"osm_way_id"`
	SourceNode  int64   `json:"source_node"`
	TargetNode  int64   `json:"target_node"`
	Highway     string  `json:"highway"`
	Name        string  `json:"name"`
	RoadRef     string  `json:"road_ref"`
	LengthM     float64 `json:"length_m"`
	CoveredM    float64 `json:"covered_m"`
	CoveragePct float64 `json:"coverage_pct"`
	Voivodeship string  `json:"voivodeship"`
	County      string  `json:"county"`
	Commune     string  `json:"commune"`
	Locality    string  `json:"locality"`
	District    string  `json:"district"`
	StreetName  string  `json:"street_name"`
	CentroidLon float64 `json:"centroid_lon"`
	CentroidLat float64 `json:"centroid_lat"`
}

// HandleExportVisitedSegments handles GET /api/discovery/export-segments.
// Streams all OSM road segments marked as visited (covered_m > 0) for the user/profile
// in csv, json, or geojson format, optionally scoped to unit_id or street_id.
func (s *Service) HandleExportVisitedSegments(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	q := r.URL.Query()
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "csv"
	}
	mergedParam := strings.EqualFold(strings.TrimSpace(q.Get("merged")), "true") || strings.TrimSpace(q.Get("merged")) == "1"
	if format == "geojson" && mergedParam {
		format = "geojson_line"
	}
	if format != "csv" && format != "json" && format != "geojson" && format != "geojson_line" && format != "gpx_line" {
		writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy format eksportu (dozwolone: csv, json, geojson, geojson_line, gpx_line).")
		return
	}

	var unitID, streetID int64
	if raw := strings.TrimSpace(q.Get("unit_id")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy unit_id.")
			return
		}
		unitID = v
	}
	if raw := strings.TrimSpace(q.Get("street_id")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy street_id.")
			return
		}
		streetID = v
	}

	profileID, profileLabel, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	if osm.IsBoundariesIndexing() {
		writeDetailError(w, http.StatusConflict, "Trwa indeksowanie granic OSM. Spróbuj ponownie za chwilę.")
		return
	}

	ctx := r.Context()
	if err := EnsureUserCoverageFresh(ctx, s.pool, user.UserID, profileID); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd przeliczania pokrycia dróg.")
		return
	}

	filterCond := ""
	args := []any{scopeArg(user.UserID, profileID)}
	if streetID > 0 {
		filterCond = " AND a.street_id = $2"
		args = append(args, streetID)
	} else if unitID > 0 {
		var level string
		if err := s.pool.QueryRow(ctx, `SELECT level FROM osm_admin_units WHERE unit_id = $1;`, unitID).Scan(&level); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeDetailError(w, http.StatusNotFound, "Jednostka administracyjna nie została znaleziona.")
			} else {
				writeDetailError(w, http.StatusInternalServerError, "Błąd odczytu jednostki administracyjnej.")
			}
			return
		}
		col, ok := LevelColumn(level)
		if !ok {
			writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy poziom jednostki.")
			return
		}
		filterCond = fmt.Sprintf(" AND a.%s = $2", col)
		args = append(args, unitID)
	}

	if format == "geojson_line" || format == "gpx_line" {
		s.exportVisitedSegmentsAsMergedLine(w, r, format, profileID, profileLabel, filterCond, args)
		return
	}

	geomExpr := "''::text"
	if format == "geojson" {
		geomExpr = "COALESCE(ST_AsGeoJSON(r.geom, 6)::text, 'null')"
	}

	sqlQuery := fmt.Sprintf(`
		WITH user_edge_cov AS (%s)
		SELECT
			r.edge_id,
			r.osm_way_id,
			r.source_node,
			r.target_node,
			COALESCE(r.highway, ''),
			COALESCE(r.name, ''),
			COALESCE(r.road_ref, ''),
			r.length_m,
			uec.covered_m,
			COALESCE(uv.name, ''),
			COALESCE(uc.name, ''),
			COALESCE(ug.name, ''),
			COALESCE(ul.name, ''),
			COALESCE(ud.name, ''),
			COALESCE(st.name, ''),
			COALESCE(ST_X(ST_Centroid(r.geom)), 0),
			COALESCE(ST_Y(ST_Centroid(r.geom)), 0),
			%s
		FROM user_edge_cov uec
		JOIN osm_road_edges r ON r.edge_id = uec.edge_id
		LEFT JOIN osm_road_edge_admin a ON a.edge_id = r.edge_id
		LEFT JOIN osm_admin_units uv ON uv.unit_id = a.voivodeship_id
		LEFT JOIN osm_admin_units uc ON uc.unit_id = a.county_id
		LEFT JOIN osm_admin_units ug ON ug.unit_id = a.commune_id
		LEFT JOIN osm_admin_units ul ON ul.unit_id = a.locality_id
		LEFT JOIN osm_admin_units ud ON ud.unit_id = a.district_id
		LEFT JOIN osm_streets st ON st.street_id = a.street_id
		WHERE uec.covered_m > 0%s
		ORDER BY r.osm_way_id ASC, r.edge_id ASC;
	`, userEdgeCovCTE(profileID), geomExpr, filterCond)

	rows, err := s.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd pobierania listy odwiedzonych segmentów OSM.")
		return
	}
	defer rows.Close()

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="nnaper_visited_osm_segments.%s"`, format))

	bw := bufio.NewWriterSize(w, 64*1024)
	defer func() { _ = bw.Flush() }()

	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		cw := csv.NewWriter(bw)
		_ = cw.Write([]string{
			"edge_id", "osm_way_id", "source_node", "target_node",
			"highway", "name", "road_ref", "length_m", "covered_m", "coverage_pct",
			"voivodeship", "county", "commune", "locality", "district", "street_name",
			"centroid_lon", "centroid_lat",
		})
		for rows.Next() {
			var item VisitedSegmentExportItem
			var geomDummy string
			if scanErr := scanExportRow(rows, &item, &geomDummy); scanErr != nil {
				httpx.AbortStream("eksport segmentów", scanErr)
			}
			_ = cw.Write([]string{
				strconv.FormatInt(item.EdgeID, 10),
				strconv.FormatInt(item.OSMWayID, 10),
				strconv.FormatInt(item.SourceNode, 10),
				strconv.FormatInt(item.TargetNode, 10),
				item.Highway,
				item.Name,
				item.RoadRef,
				strconv.FormatFloat(item.LengthM, 'f', 2, 64),
				strconv.FormatFloat(item.CoveredM, 'f', 2, 64),
				strconv.FormatFloat(item.CoveragePct, 'f', 2, 64),
				item.Voivodeship,
				item.County,
				item.Commune,
				item.Locality,
				item.District,
				item.StreetName,
				strconv.FormatFloat(item.CentroidLon, 'f', 6, 64),
				strconv.FormatFloat(item.CentroidLat, 'f', 6, 64),
			})
		}
		if err := rows.Err(); err != nil {
			httpx.AbortStream("eksport segmentów", err)
		}
		cw.Flush()

	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		profJSON, _ := json.Marshal(profileLabel)
		_, _ = fmt.Fprintf(bw, `{"profile":%s,"segments":[`, profJSON)
		first := true
		for rows.Next() {
			var item VisitedSegmentExportItem
			var geomDummy string
			if scanErr := scanExportRow(rows, &item, &geomDummy); scanErr != nil {
				httpx.AbortStream("eksport segmentów", scanErr)
			}
			raw, mErr := json.Marshal(item)
			if mErr != nil {
				httpx.AbortStream("eksport segmentów", mErr)
			}
			if !first {
				_, _ = bw.WriteString(",")
			}
			first = false
			_, _ = bw.Write(raw)
		}
		if err := rows.Err(); err != nil {
			httpx.AbortStream("eksport segmentów", err)
		}
		_, _ = bw.WriteString("]}")

	case "geojson":
		w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
		_, _ = bw.WriteString(`{"type":"FeatureCollection","features":[`)
		first := true
		for rows.Next() {
			var item VisitedSegmentExportItem
			var geomRaw string
			if scanErr := scanExportRow(rows, &item, &geomRaw); scanErr != nil {
				httpx.AbortStream("eksport segmentów", scanErr)
			}
			propsRaw, mErr := json.Marshal(item)
			if mErr != nil {
				httpx.AbortStream("eksport segmentów", mErr)
			}
			if strings.TrimSpace(geomRaw) == "" {
				geomRaw = "null"
			}
			if !first {
				_, _ = bw.WriteString(",")
			}
			first = false
			_, _ = fmt.Fprintf(bw, `{"type":"Feature","geometry":%s,"properties":%s}`, geomRaw, propsRaw)
		}
		if err := rows.Err(); err != nil {
			httpx.AbortStream("eksport segmentów", err)
		}
		_, _ = bw.WriteString("]}")
	}
}

func scanExportRow(rows pgx.Rows, item *VisitedSegmentExportItem, geomOut *string) error {
	var rawLength, rawCovered float64
	if err := rows.Scan(
		&item.EdgeID,
		&item.OSMWayID,
		&item.SourceNode,
		&item.TargetNode,
		&item.Highway,
		&item.Name,
		&item.RoadRef,
		&rawLength,
		&rawCovered,
		&item.Voivodeship,
		&item.County,
		&item.Commune,
		&item.Locality,
		&item.District,
		&item.StreetName,
		&item.CentroidLon,
		&item.CentroidLat,
		geomOut,
	); err != nil {
		return err
	}
	item.LengthM = RoundMetric(rawLength)
	item.CoveredM = ClampCoveredLength(rawCovered, rawLength)
	item.CoveragePct = ClampCoveragePercent(item.CoveredM, rawLength)
	return nil
}

func (s *Service) exportVisitedSegmentsAsMergedLine(
	w http.ResponseWriter,
	r *http.Request,
	format string,
	profileID string,
	profileLabel string,
	filterCond string,
	args []any,
) {
	ctx := r.Context()
	sqlQuery := fmt.Sprintf(`
		WITH user_edge_cov AS (%s),
		visited AS (
			SELECT r.geom, r.length_m, LEAST(uec.covered_m, r.length_m) AS covered_m
			FROM user_edge_cov uec
			JOIN osm_road_edges r ON r.edge_id = uec.edge_id
			LEFT JOIN osm_road_edge_admin a ON a.edge_id = r.edge_id
			WHERE uec.covered_m > 0%s
		)
		SELECT
			COUNT(*)::int AS seg_count,
			COALESCE(SUM(length_m), 0)::double precision AS total_len_m,
			COALESCE(SUM(covered_m), 0)::double precision AS covered_len_m,
			COALESCE(ST_AsGeoJSON(ST_LineMerge(ST_Collect(geom)), 6)::text, '') AS merged_geojson
		FROM visited;
	`, userEdgeCovCTE(profileID), filterCond)

	var (
		segCount    int
		totalLenM   float64
		coveredLenM float64
		mergedJSON  string
	)
	if err := s.pool.QueryRow(ctx, sqlQuery, args...).Scan(&segCount, &totalLenM, &coveredLenM, &mergedJSON); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd scalania odwiedzonych segmentów OSM.")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if format == "gpx_line" {
		w.Header().Set("Content-Type", "application/gpx+xml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="nnaper_visited_osm_line.gpx"`)
		_, _ = w.Write([]byte(buildMergedLineGPX(profileLabel, mergedJSON)))
		return
	}

	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="nnaper_visited_osm_line.geojson"`)
	_, _ = w.Write(buildMergedLineGeoJSON(profileLabel, segCount, totalLenM, coveredLenM, mergedJSON))
}

func buildMergedLineGeoJSON(profileLabel string, segCount int, totalLenM, coveredLenM float64, mergedGeomJSON string) []byte {
	geomRaw := strings.TrimSpace(mergedGeomJSON)
	if geomRaw == "" || geomRaw == "null" {
		return []byte(`{"type":"FeatureCollection","features":[]}`)
	}
	props, _ := json.Marshal(map[string]any{
		"profile":          profileLabel,
		"merged":           true,
		"segment_count":    segCount,
		"total_length_m":   RoundMetric(totalLenM),
		"covered_length_m": RoundMetric(coveredLenM),
	})
	return []byte(fmt.Sprintf(`{"type":"FeatureCollection","features":[{"type":"Feature","geometry":%s,"properties":%s}]}`, geomRaw, props))
}

func buildMergedLineGPX(profileLabel, mergedGeomJSON string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<gpx version="1.1" creator="NNAPER" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	name := "NNAPER — Przejechane segmenty OSM"
	if strings.TrimSpace(profileLabel) != "" {
		name += " (" + strings.TrimSpace(profileLabel) + ")"
	}
	name = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(name)
	b.WriteString("  <trk>\n    <name>" + name + "</name>\n")

	var geom struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	if err := json.Unmarshal([]byte(mergedGeomJSON), &geom); err == nil {
		writeSeg := func(coords [][]float64) {
			if len(coords) < 2 {
				return
			}
			b.WriteString("    <trkseg>\n")
			for _, pt := range coords {
				if len(pt) >= 2 {
					fmt.Fprintf(&b, `      <trkpt lat="%.6f" lon="%.6f"/>`+"\n", pt[1], pt[0])
				}
			}
			b.WriteString("    </trkseg>\n")
		}
		switch geom.Type {
		case "LineString":
			var line [][]float64
			if json.Unmarshal(geom.Coordinates, &line) == nil {
				writeSeg(line)
			}
		case "MultiLineString":
			var lines [][][]float64
			if json.Unmarshal(geom.Coordinates, &lines) == nil {
				for _, line := range lines {
					writeSeg(line)
				}
			}
		}
	}
	b.WriteString("  </trk>\n</gpx>\n")
	return b.String()
}
