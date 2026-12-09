package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"nnaper/internal/auth"
	"nnaper/internal/osm"
)

// HandleMapStreets handles GET /api/discovery/map-streets.
// Returns a GeoJSON FeatureCollection of road edges for a given unit_id or street_id
// with properties.covered indicating whether the user/profile has covered each edge.
func (s *Service) HandleMapStreets(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	profileID, _, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	q := r.URL.Query()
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
	if unitID == 0 && streetID == 0 {
		writeDetailError(w, http.StatusBadRequest, "Wymagany parametr unit_id lub street_id.")
		return
	}

	ctx := r.Context()
	if osm.IsBoundariesIndexing() {
		writeJSON(w, http.StatusOK, map[string]any{
			"type":     "FeatureCollection",
			"features": []any{},
		})
		return
	}
	if err := EnsureUserCoverageFresh(ctx, s.pool, user.UserID, profileID); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd przeliczania pokrycia dróg.")
		return
	}

	var cond string
	var filterArg int64
	if streetID > 0 {
		cond = "a.street_id = $2"
		filterArg = streetID
	} else {
		var level string
		if err := s.pool.QueryRow(ctx, `SELECT level FROM osm_admin_units WHERE unit_id = $1;`, unitID).Scan(&level); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeDetailError(w, http.StatusNotFound, "Jednostka nie została znaleziona.")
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
		cond = fmt.Sprintf("a.%s = $2", col)
		filterArg = unitID
	}

	sql := fmt.Sprintf(`
		WITH user_edge_cov AS (%s)
		SELECT
			ST_AsGeoJSON(r.geom),
			COALESCE(uec.covered_m, 0) > 0 AS covered
		FROM osm_road_edge_admin a
		JOIN osm_road_edges r ON r.edge_id = a.edge_id
		LEFT JOIN user_edge_cov uec ON uec.edge_id = a.edge_id
		WHERE %s
		ORDER BY a.edge_id ASC
		LIMIT 20000;
	`, userEdgeCovCTE(profileID), cond)

	rows, err := s.pool.Query(ctx, sql, scopeArg(user.UserID, profileID), filterArg)
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd pobierania geometrii ulic.")
		return
	}
	defer rows.Close()

	type feature struct {
		Type       string          `json:"type"`
		Geometry   json.RawMessage `json:"geometry"`
		Properties struct {
			Covered bool `json:"covered"`
		} `json:"properties"`
	}
	features := make([]feature, 0, 256)
	for rows.Next() {
		var geomStr string
		var covered bool
		if err := rows.Scan(&geomStr, &covered); err != nil {
			writeDetailError(w, http.StatusInternalServerError, "Błąd odczytu geometrii ulic.")
			return
		}
		var f feature
		f.Type = "Feature"
		f.Geometry = json.RawMessage(geomStr)
		f.Properties.Covered = covered
		features = append(features, f)
	}
	if err := rows.Err(); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd odczytu geometrii ulic.")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"type":     "FeatureCollection",
		"features": features,
	})
}
