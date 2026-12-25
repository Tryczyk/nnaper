package osm

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nnaper/internal/httpx"
)

type CatalogEntry struct {
	Category string `json:"category"`
	Subclass string `json:"subclass,omitempty"`
	Count    int64  `json:"count"`
}

type LayersCatalog struct {
	Ready          bool           `json:"ready"`
	UpdatedAt      string         `json:"updated_at,omitempty"`
	POIs           []CatalogEntry `json:"pois"`
	Infrastructure []CatalogEntry `json:"infrastructure"`
	Highways       []CatalogEntry `json:"highways"`
}

type Service struct {
	pool           *pgxpool.Pool
	globalGeocoder *globalGeocoder
	catalogMu      sync.RWMutex
	catalog        *LayersCatalog
	catalogLoading bool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// WarmUpLayersCatalog builds the cached catalog of actual OSM POI, infrastructure
// and highway classes in the background so HTTP requests never scan full tables.
func (s *Service) WarmUpLayersCatalog(ctx context.Context) {
	if s == nil || s.pool == nil {
		return
	}
	s.catalogMu.Lock()
	if s.catalogLoading {
		s.catalogMu.Unlock()
		return
	}
	s.catalogLoading = true
	s.catalogMu.Unlock()

	defer func() {
		s.catalogMu.Lock()
		s.catalogLoading = false
		s.catalogMu.Unlock()
	}()

	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	cat := &LayersCatalog{
		Ready:          true,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		POIs:           []CatalogEntry{},
		Infrastructure: []CatalogEntry{},
		Highways:       []CatalogEntry{},
	}

	if rows, err := s.pool.Query(runCtx, `
		SELECT COALESCE(category, ''), COALESCE(subclass, ''), COUNT(*)
		FROM osm_pois
		GROUP BY 1, 2
		ORDER BY 3 DESC
		LIMIT 500`); err == nil {
		for rows.Next() {
			var e CatalogEntry
			if rows.Scan(&e.Category, &e.Subclass, &e.Count) == nil && e.Category != "" {
				cat.POIs = append(cat.POIs, e)
			}
		}
		rows.Close()
	}

	if rows, err := s.pool.Query(runCtx, `
		SELECT COALESCE(category, ''), COUNT(*)
		FROM osm_infrastructure
		GROUP BY 1
		ORDER BY 2 DESC
		LIMIT 200`); err == nil {
		for rows.Next() {
			var e CatalogEntry
			if rows.Scan(&e.Category, &e.Count) == nil && e.Category != "" {
				cat.Infrastructure = append(cat.Infrastructure, e)
			}
		}
		rows.Close()
	}

	if rows, err := s.pool.Query(runCtx, `
		SELECT COALESCE(highway, ''), COUNT(*)
		FROM osm_road_edges
		GROUP BY 1
		ORDER BY 2 DESC
		LIMIT 100`); err == nil {
		for rows.Next() {
			var e CatalogEntry
			if rows.Scan(&e.Category, &e.Count) == nil && e.Category != "" {
				cat.Highways = append(cat.Highways, e)
			}
		}
		rows.Close()
	}

	s.catalogMu.Lock()
	s.catalog = cat
	s.catalogMu.Unlock()
}

// HandleGetLayersCatalog serves the cached OSM layers catalog (zero table scan on HTTP).
func (s *Service) HandleGetLayersCatalog(w http.ResponseWriter, r *http.Request) {
	s.catalogMu.RLock()
	cat := s.catalog
	s.catalogMu.RUnlock()

	if cat == nil {
		go s.WarmUpLayersCatalog(context.Background())
		httpx.WriteJSON(w, http.StatusOK, LayersCatalog{
			Ready:          false,
			POIs:           []CatalogEntry{},
			Infrastructure: []CatalogEntry{},
			Highways:       []CatalogEntry{},
		})
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, cat)
}

func validTileCoords(z, x, y int) bool {
	if z < 0 || z > 22 || x < 0 || y < 0 {
		return false
	}
	maxCoord := 1 << z
	return x < maxCoord && y < maxCoord
}

func validWGS84(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) &&
		!math.IsInf(lat, 0) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

var likeReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLikePattern(s string) string {
	return likeReplacer.Replace(s)
}

// HandleGetInfrastructureTile generuje kafelek wektorowy MVT z warstwą 'osm-infrastructure'.
func (s *Service) HandleGetInfrastructureTile(w http.ResponseWriter, r *http.Request) {
	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))

	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka")
		return
	}

	osmCatFilter := "i.category <> 'webcam'"
	canardFilter := "c.is_active = TRUE"
	if z < 11 {
		osmCatFilter = "i.category IN ('speed_camera', 'average_speed', 'average_speed_point', 'red_light')"
	} else if z < 13 {
		osmCatFilter = "i.category IN ('speed_camera', 'average_speed', 'average_speed_point', 'red_light', 'traffic_signals', 'speed_bump')"
	}

	sqlQuery := fmt.Sprintf(`
		WITH bounds AS (
			SELECT ST_TileEnvelope($1, $2, $3) AS geom,
			       ST_Transform(ST_TileEnvelope($1, $2, $3), 4326) AS geom4326
		),
		canard_raw AS (
			SELECT
				(900000000 + c.id)::bigint AS id,
				(900000000 + c.id)::bigint AS osm_id,
				'canard'::text AS osm_type,
				c.category,
				COALESCE(c.subtype, '') AS subtype,
				COALESCE(c.name, '') AS name,
				COALESCE(c.maxspeed, '') AS maxspeed,
				COALESCE(c.road_ref, '') AS road_ref,
				COALESCE(c.locality, '') AS locality,
				COALESCE(c.device_model, '') AS device_model,
				COALESCE(c.direction, '') AS direction,
				'CANARD GITD'::text AS source,
				c.geom
			FROM canard_devices c
			CROSS JOIN bounds
			WHERE c.geom && bounds.geom4326
			  AND %s
		),
		osm_raw AS (
			SELECT
				i.id::bigint AS id,
				i.osm_id,
				i.osm_type,
				i.category,
				COALESCE(i.subtype, '') AS subtype,
				COALESCE(i.name, '') AS name,
				COALESCE(i.maxspeed, '') AS maxspeed,
				COALESCE(i.tags->>'ref', i.tags->>'road_ref', '') AS road_ref,
				COALESCE(i.tags->>'addr:city', i.tags->>'is_in:city', '') AS locality,
				COALESCE(i.tags->>'device:model', i.tags->>'camera:type', '') AS device_model,
				COALESCE(i.tags->>'direction', '') AS direction,
				CASE
					WHEN COALESCE(i.tags->>'ref:canard', '') <> '' OR COALESCE(i.tags->>'operator', '') ~* 'canard|gitd|inspekcja'
						THEN 'CANARD (OSM)'
					ELSE 'OpenStreetMap'
				END AS source,
				i.geom
			FROM osm_infrastructure i
			CROSS JOIN bounds
			WHERE i.geom && bounds.geom4326
			  AND %s
			  AND NOT (
				i.category IN ('speed_camera', 'red_light', 'average_speed_point')
				AND EXISTS (
					SELECT 1 FROM canard_devices cd
					WHERE cd.is_active = TRUE
					  AND cd.category = i.category
					  AND ST_DWithin(cd.geom, i.geom, 0.001)
					  AND ST_DWithin(cd.geom::geography, i.geom::geography, 80)
				)
			  )
		),
		raw_features AS (
			SELECT * FROM canard_raw
			UNION ALL
			SELECT * FROM osm_raw
		),
		tile_features AS (
			SELECT
				rf.id,
				rf.osm_id,
				rf.osm_type,
				rf.category,
				rf.subtype,
				rf.name,
				rf.maxspeed,
				rf.road_ref,
				rf.locality,
				rf.device_model,
				rf.direction,
				rf.source,
				ST_AsMVTGeom(
					ST_Transform(rf.geom, 3857),
					bounds.geom,
					4096,
					256,
					TRUE
				) AS geom
			FROM raw_features rf
			CROSS JOIN bounds
		)
		SELECT COALESCE(ST_AsMVT(tile_features, 'osm-infrastructure', 4096, 'geom'), ''::bytea)
		FROM tile_features
		WHERE geom IS NOT NULL;
	`, canardFilter, osmCatFilter)

	var tileBytes []byte
	if err := s.pool.QueryRow(r.Context(), sqlQuery, z, x, y).Scan(&tileBytes); err != nil {
		log.Printf("[OSM] Błąd generowania kafelka infrastruktury z=%d x=%d y=%d: %v", z, x, y, err)
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd generowania kafelka infrastruktury")
		return
	}

	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(tileBytes)
}

// HandleGetPOITile generuje kafelek wektorowy MVT z warstwą 'osm-pois'.
func (s *Service) HandleGetPOITile(w http.ResponseWriter, r *http.Request) {
	z, errZ := strconv.Atoi(chi.URLParam(r, "z"))
	x, errX := strconv.Atoi(chi.URLParam(r, "x"))
	y, errY := strconv.Atoi(chi.URLParam(r, "y"))

	if errZ != nil || errX != nil || errY != nil || !validTileCoords(z, x, y) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe współrzędne kafelka")
		return
	}

	if z < 11 {
		w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		return
	}

	sqlQuery := `
		WITH bounds AS (
			SELECT ST_TileEnvelope($1, $2, $3) AS geom,
			       ST_Transform(ST_TileEnvelope($1, $2, $3), 4326) AS geom4326
		),
		tile_features AS (
			SELECT
				p.id,
				p.osm_id,
				p.osm_type,
				p.category,
				COALESCE(p.subclass, '') AS subclass,
				COALESCE(p.name, '') AS name,
				COALESCE(p.opening_hours, '') AS opening_hours,
				ST_AsMVTGeom(
					ST_Transform(p.geom, 3857),
					bounds.geom,
					4096,
					256,
					TRUE
				) AS geom
			FROM osm_pois p
			CROSS JOIN bounds
			WHERE p.geom && bounds.geom4326
		)
		SELECT COALESCE(ST_AsMVT(tile_features, 'osm-pois', 4096, 'geom'), ''::bytea)
		FROM tile_features
		WHERE geom IS NOT NULL;
	`

	var tileBytes []byte
	if err := s.pool.QueryRow(r.Context(), sqlQuery, z, x, y).Scan(&tileBytes); err != nil {
		log.Printf("[OSM] Błąd generowania kafelka POI z=%d x=%d y=%d: %v", z, x, y, err)
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd generowania kafelka POI")
		return
	}

	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(tileBytes)
}

// HandleGetPOIDetails zwraca szczegółowe informacje o punkcie POI lub elemencie infrastruktury z pliku .osm.pbf.
func (s *Service) HandleGetPOIDetails(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lat, errLat := strconv.ParseFloat(q.Get("lat"), 64)
	lon, errLon := strconv.ParseFloat(q.Get("lon"), 64)
	osmID, _ := strconv.ParseInt(q.Get("osm_id"), 10, 64)
	hintSub := strings.TrimSpace(q.Get("subclass"))
	hintName := strings.TrimSpace(q.Get("name"))

	if errLat != nil || errLon != nil || !validWGS84(lat, lon) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane prawidłowe parametry lat oraz lon")
		return
	}

	ctx := r.Context()

	type poiDetailResp struct {
		Found        bool              `json:"found"`
		OSMID        int64             `json:"osm_id"`
		OSMType      string            `json:"osm_type"`
		Category     string            `json:"category"`
		CategoryPL   string            `json:"category_pl"`
		Subclass     string            `json:"subclass"`
		SubclassPL   string            `json:"subclass_pl"`
		Name         string            `json:"name"`
		OpeningHours string            `json:"opening_hours"`
		Address      string            `json:"address"`
		Street       string            `json:"street"`
		Housenumber  string            `json:"housenumber"`
		City         string            `json:"city"`
		Postcode     string            `json:"postcode"`
		Phone        string            `json:"phone"`
		Website      string            `json:"website"`
		Cuisine      string            `json:"cuisine"`
		Operator     string            `json:"operator"`
		Brand        string            `json:"brand"`
		Lat          float64           `json:"lat"`
		Lon          float64           `json:"lon"`
		Tags         map[string]string `json:"tags"`
	}

	var resp poiDetailResp
	var tagsRaw []byte

	cosLat := math.Max(0.15, math.Cos(lat*math.Pi/180.0))
	poiDeg := 0.0018 / cosLat
	infraDeg := 0.0012 / cosLat
	addrDeg := 0.0025 / cosLat

	query := `
		SELECT
			p.osm_id,
			p.osm_type,
			p.category,
			COALESCE(p.subclass, ''),
			COALESCE(p.name, ''),
			COALESCE(p.opening_hours, ''),
			COALESCE(p.street, ''),
			COALESCE(p.housenumber, ''),
			COALESCE(p.city, ''),
			COALESCE(p.postcode, ''),
			COALESCE(p.phone, ''),
			COALESCE(p.website, ''),
			COALESCE(p.cuisine, ''),
			COALESCE(p.operator, ''),
			COALESCE(p.brand, ''),
			ST_Y(p.geom) AS lat,
			ST_X(p.geom) AS lon,
			COALESCE(p.tags, '{}'::jsonb)
		FROM osm_pois p
		WHERE ($1::bigint > 0 AND p.osm_id = $1::bigint)
		   OR (
				ST_DWithin(p.geom, ST_SetSRID(ST_MakePoint($2, $3), 4326), $5)
				AND ST_DWithin(p.geom::geography, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, 180)
		   )
		ORDER BY
			CASE WHEN $1::bigint > 0 AND p.osm_id = $1::bigint THEN 0 ELSE 1 END,
			CASE WHEN $4 != '' AND LOWER(p.subclass) = LOWER($4) THEN 0 ELSE 1 END,
			p.geom <-> ST_SetSRID(ST_MakePoint($2, $3), 4326)
		LIMIT 1
	`

	err := s.pool.QueryRow(ctx, query, osmID, lon, lat, hintSub, poiDeg).Scan(
		&resp.OSMID,
		&resp.OSMType,
		&resp.Category,
		&resp.Subclass,
		&resp.Name,
		&resp.OpeningHours,
		&resp.Street,
		&resp.Housenumber,
		&resp.City,
		&resp.Postcode,
		&resp.Phone,
		&resp.Website,
		&resp.Cuisine,
		&resp.Operator,
		&resp.Brand,
		&resp.Lat,
		&resp.Lon,
		&tagsRaw,
	)

	if err == nil {
		resp.Found = true
		_ = json.Unmarshal(tagsRaw, &resp.Tags)
	} else {
		var maxspeed string
		errInfra := s.pool.QueryRow(ctx, `
			SELECT
				i.osm_id,
				i.osm_type,
				i.category,
				COALESCE(i.subtype, ''),
				COALESCE(i.name, ''),
				COALESCE(i.maxspeed, ''),
				ST_Y(ST_Centroid(i.geom)) AS lat,
				ST_X(ST_Centroid(i.geom)) AS lon,
				COALESCE(i.tags, '{}'::jsonb)
			FROM osm_infrastructure i
			WHERE ST_DWithin(i.geom, ST_SetSRID(ST_MakePoint($1, $2), 4326), $3)
			  AND ST_DWithin(i.geom::geography, ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography, 120)
			ORDER BY i.geom <-> ST_SetSRID(ST_MakePoint($1, $2), 4326)
			LIMIT 1
		`, lon, lat, infraDeg).Scan(
			&resp.OSMID,
			&resp.OSMType,
			&resp.Category,
			&resp.Subclass,
			&resp.Name,
			&maxspeed,
			&resp.Lat,
			&resp.Lon,
			&tagsRaw,
		)
		if errInfra == nil {
			resp.Found = true
			_ = json.Unmarshal(tagsRaw, &resp.Tags)
			if maxspeed != "" && resp.Tags != nil {
				resp.Tags["maxspeed"] = maxspeed
			}
		} else {
			resp.Found = hintSub != "" || hintName != ""
			resp.Lat = lat
			resp.Lon = lon
			resp.Subclass = hintSub
			resp.Name = hintName
			resp.Category = inferCategoryFromSubclass(hintSub)
			resp.Tags = map[string]string{}
			if hintSub != "" {
				resp.Tags["subclass"] = hintSub
			}
		}
	}

	if resp.Street == "" && resp.City == "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(street, ''), COALESCE(housenumber, ''), COALESCE(city, ''), COALESCE(postcode, '')
			FROM osm_addresses
			WHERE ST_DWithin(geom, ST_SetSRID(ST_MakePoint($1, $2), 4326), $3)
			  AND (street != '' OR city != '')
			ORDER BY geom <-> ST_SetSRID(ST_MakePoint($1, $2), 4326)
			LIMIT 1
		`, lon, lat, addrDeg).Scan(&resp.Street, &resp.Housenumber, &resp.City, &resp.Postcode)
	}

	resp.CategoryPL = translateCategoryPL(resp.Category)
	resp.SubclassPL = translateSubclassPL(resp.Subclass, resp.CategoryPL)
	if strings.TrimSpace(resp.Name) == "" {
		if resp.Brand != "" {
			resp.Name = resp.Brand
		} else if resp.Operator != "" {
			resp.Name = resp.Operator
		} else if resp.SubclassPL != "" {
			resp.Name = resp.SubclassPL
		} else {
			resp.Name = "Punkt użyteczności publicznej (POI)"
		}
	}

	var addrParts []string
	if resp.Street != "" {
		if resp.Housenumber != "" {
			addrParts = append(addrParts, resp.Street+" "+resp.Housenumber)
		} else {
			addrParts = append(addrParts, resp.Street)
		}
	}
	if resp.Postcode != "" || resp.City != "" {
		addrParts = append(addrParts, strings.TrimSpace(resp.Postcode+" "+resp.City))
	}
	resp.Address = strings.Join(addrParts, ", ")

	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleGeocodeSearch obsługuje lokalne wyszukiwanie adresów, ulic, miast i miejsc (/api/geocode/api/ i /api/geocode/search)
// w formacie zgodnym z Photon (GeoJSON FeatureCollection).
func (s *Service) HandleGeocodeSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 20
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}

	folded := FoldPolish(q)
	if folded == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]interface{}{
			"type":     "FeatureCollection",
			"features": []interface{}{},
		})
		return
	}

	tokens := strings.Fields(folded)
	if len(tokens) > 8 {
		tokens = tokens[:8]
	}

	var conds []string
	var args []interface{}
	nextArg := 1

	for _, tok := range tokens {
		conds = append(conds, fmt.Sprintf("a.search_text LIKE $%d ESCAPE '\\'", nextArg))
		args = append(args, "%"+escapeLikePattern(tok)+"%")
		nextArg++
	}

	if bboxStr := r.URL.Query().Get("bbox"); bboxStr != "" {
		parts := strings.Split(bboxStr, ",")
		if len(parts) == 4 {
			minLon, e1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			minLat, e2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			maxLon, e3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			maxLat, e4 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			if e1 == nil && e2 == nil && e3 == nil && e4 == nil &&
				validWGS84(minLat, minLon) && validWGS84(maxLat, maxLon) {
				conds = append(conds, fmt.Sprintf("a.geom && ST_MakeEnvelope($%d, $%d, $%d, $%d, 4326)", nextArg, nextArg+1, nextArg+2, nextArg+3))
				args = append(args, minLon, minLat, maxLon, maxLat)
				nextArg += 4
			}
		}
	}

	prefixArg := nextArg
	args = append(args, escapeLikePattern(tokens[0])+"%")
	nextArg++

	limitArg := nextArg
	args = append(args, limit)

	sqlQuery := fmt.Sprintf(`
		SELECT
			a.osm_id,
			a.osm_type,
			a.place_type,
			COALESCE(a.name, ''),
			COALESCE(a.street, ''),
			COALESCE(a.housenumber, ''),
			COALESCE(a.city, ''),
			COALESCE(a.postcode, ''),
			COALESCE(a.state, ''),
			COALESCE(a.country, ''),
			COALESCE(a.country_code, ''),
			ST_X(a.geom) AS lon,
			ST_Y(a.geom) AS lat
		FROM osm_addresses a
		WHERE %s
		ORDER BY
			CASE WHEN a.search_text LIKE $%d ESCAPE '\' THEN 0 ELSE 1 END,
			a.importance DESC,
			LENGTH(a.search_text) ASC
		LIMIT $%d
	`, strings.Join(conds, " AND "), prefixArg, limitArg)

	features, err := s.queryAddressFeatures(r.Context(), sqlQuery, args...)
	if err != nil {
		log.Printf("[OSM] Błąd wyszukiwania geokodera (%q): %v", q, err)
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd wyszukiwania adresów")
		return
	}

	if s.globalGeocoder != nil && strings.TrimSpace(r.URL.Query().Get("bbox")) == "" && len(features) < 3 {
		if globalFeatures, ok := s.globalGeocoder.search(r.Context(), q, limit); ok && len(globalFeatures) > 0 {
			features = mergeAndDeduplicateFeatures(features, globalFeatures, limit)
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"type":     "FeatureCollection",
		"features": features,
	})
}

// HandleGeocodeReverse obsługuje lokalne odwrotne geokodowanie (/api/geocode/reverse?lat=...&lon=...)
func (s *Service) HandleGeocodeReverse(w http.ResponseWriter, r *http.Request) {
	lat, errLat := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, errLon := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if errLat != nil || errLon != nil || !validWGS84(lat, lon) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane prawidłowe parametry lat oraz lon")
		return
	}

	cosLat := math.Max(0.15, math.Cos(lat*math.Pi/180.0))
	searchDeg := 0.02 / cosLat

	sqlQuery := `
		SELECT
			a.osm_id,
			a.osm_type,
			a.place_type,
			COALESCE(a.name, ''),
			COALESCE(a.street, ''),
			COALESCE(a.housenumber, ''),
			COALESCE(a.city, ''),
			COALESCE(a.postcode, ''),
			COALESCE(a.state, ''),
			COALESCE(a.country, ''),
			COALESCE(a.country_code, ''),
			ST_X(a.geom) AS lon,
			ST_Y(a.geom) AS lat
		FROM osm_addresses a
		WHERE ST_DWithin(a.geom, ST_SetSRID(ST_MakePoint($1, $2), 4326), $3)
		ORDER BY a.geom <-> ST_SetSRID(ST_MakePoint($1, $2), 4326)
		LIMIT 1
	`

	features, err := s.queryAddressFeatures(r.Context(), sqlQuery, lon, lat, searchDeg)
	if err != nil {
		log.Printf("[OSM] Błąd reverse geocoding (%.5f, %.5f): %v", lat, lon, err)
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odwrotnego geokodowania")
		return
	}
	if len(features) == 0 && s.globalGeocoder != nil {
		if globalFeatures, ok := s.globalGeocoder.reverse(r.Context(), lat, lon); ok && len(globalFeatures) > 0 {
			features = globalFeatures
		}
	}
	if len(features) == 0 {
		features = []map[string]interface{}{
			{
				"type": "Feature",
				"geometry": map[string]interface{}{
					"type":        "Point",
					"coordinates": []float64{lon, lat},
				},
				"properties": map[string]interface{}{
					"name": fmt.Sprintf("%.5f, %.5f", lat, lon),
				},
			},
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"type":     "FeatureCollection",
		"features": features,
	})
}

func (s *Service) queryAddressFeatures(ctx context.Context, sqlQuery string, args ...interface{}) ([]map[string]interface{}, error) {
	rows, err := s.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	features := make([]map[string]interface{}, 0)
	for rows.Next() {
		var osmID int64
		var osmType, placeType, name, street, housenumber, city, postcode, state, country, countryCode string
		var lon, lat float64
		if err := rows.Scan(&osmID, &osmType, &placeType, &name, &street, &housenumber, &city, &postcode, &state, &country, &countryCode, &lon, &lat); err != nil {
			return nil, err
		}
		osmShortType := "N"
		if osmType == "way" {
			osmShortType = "W"
		} else if osmType == "relation" {
			osmShortType = "R"
		}
		features = append(features, map[string]interface{}{
			"type": "Feature",
			"geometry": map[string]interface{}{
				"type":        "Point",
				"coordinates": []float64{lon, lat},
			},
			"properties": map[string]interface{}{
				"osm_id":      osmID,
				"osm_type":    osmShortType,
				"osm_value":   placeType,
				"type":        placeType,
				"name":        name,
				"street":      street,
				"housenumber": housenumber,
				"city":        city,
				"postcode":    postcode,
				"state":       state,
				"country":     country,
				"countrycode": countryCode,
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return features, nil
}

func inferCategoryFromSubclass(sub string) string {
	switch strings.ToLower(sub) {
	case "place_of_worship", "christian", "catholic":
		return "worship"
	case "restaurant", "cafe", "fast_food", "bar", "pub", "ice_cream", "bakery":
		return "food"
	case "hospital", "pharmacy", "doctors", "clinic", "dentist":
		return "health"
	case "supermarket", "convenience", "clothes", "mall", "shop", "kiosk", "doityourself":
		return "shop"
	default:
		return "service"
	}
}

func translateCategoryPL(cat string) string {
	switch cat {
	case "worship":
		return "Miejsce kultu"
	case "food":
		return "Gastronomia"
	case "health":
		return "Opieka zdrowotna"
	case "shop":
		return "Sklep / Handel"
	case "service":
		return "Usługi i instytucje"
	case "tourism":
		return "Turystyka i kultura"
	case "traffic_signals":
		return "Sygnalizacja świetlna"
	case "speed_bump":
		return "Próg zwalniający"
	case "crossing":
		return "Przejście dla pieszych"
	case "speed_camera":
		return "Fotoradar"
	case "average_speed", "average_speed_point":
		return "Odcinkowy pomiar prędkości"
	case "red_light":
		return "Kamera RedLight (czerwone światło)"
	case "webcam":
		return "Kamera drogowa"
	default:
		return "Punkt POI"
	}
}

func translateSubclassPL(sub, fallback string) string {
	switch strings.ToLower(sub) {
	case "place_of_worship", "christian", "catholic":
		return "Świątynia / Kościół"
	case "restaurant":
		return "Restauracja"
	case "cafe":
		return "Kawiarnia"
	case "fast_food":
		return "Fast food / Bar szybkiej obsługi"
	case "bar":
		return "Bar"
	case "pub":
		return "Pub"
	case "ice_cream":
		return "Lodziarnia"
	case "hospital":
		return "Szpital"
	case "pharmacy":
		return "Apteka"
	case "doctors", "clinic":
		return "Przychodnia lekarska"
	case "dentist":
		return "Gabinet stomatologiczny"
	case "supermarket":
		return "Supermarket"
	case "convenience":
		return "Sklep spożywczy"
	case "bakery":
		return "Piekarnia"
	case "clothes":
		return "Sklep odzieżowy"
	case "fuel":
		return "Stacja paliw"
	case "charging_station":
		return "Stacja ładowania pojazdów"
	case "bank":
		return "Bank"
	case "atm":
		return "Bankomat"
	case "post_office":
		return "Urząd pocztowy"
	case "school":
		return "Szkoła"
	case "university":
		return "Uczelnia wyższa"
	case "kindergarten":
		return "Przedszkole"
	case "hotel":
		return "Hotel"
	case "museum":
		return "Muzeum"
	case "bump", "hump", "table", "cushion":
		return "Próg zwalniający (" + sub + ")"
	case "zebra", "marked", "uncontrolled":
		return "Przejście dla pieszych"
	case "traffic_signals", "signals":
		return "Sygnalizacja świetlna"
	case "maxspeed":
		return "Fotoradar kontroli prędkości"
	case "section":
		return "Odcinek pomiaru średniej prędkości"
	default:
		if sub != "" {
			return sub
		}
		return fallback
	}
}
