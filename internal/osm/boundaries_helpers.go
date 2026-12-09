package osm

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

type boundaryRelation struct {
	ID         int64
	Name       string
	Level      string
	LevelOrder int16
	AdmLevel   int16
	ISO3166_2  string
	Members    []RelationMember
}

type extractedBoundary struct {
	UnitKey, Level, Name, NameNormalized, ISO3166_2, MultiLineWKT string
	OSMID                                                         int64
	LevelOrder, AdminLevel                                        int16
	MinLon, MinLat, MaxLon, MaxLat                                float64
}

var polishReplacer = strings.NewReplacer(
	"ą", "a", "ć", "c", "ę", "e", "ł", "l", "ń", "n", "ó", "o", "ś", "s", "ź", "z", "ż", "z",
	"Ą", "a", "Ć", "c", "Ę", "e", "Ł", "l", "Ń", "n", "Ó", "o", "Ś", "s", "Ź", "z", "Ż", "z",
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "č", "c", "ç", "c", "ď", "d",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ě", "e", "í", "i", "ì", "i", "î", "i", "ï", "i",
	"ň", "n", "ñ", "n", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o", "ř", "r", "š", "s",
	"ß", "ss", "ť", "t", "ú", "u", "ù", "u", "û", "u", "ü", "u", "ů", "u", "ý", "y", "ÿ", "y", "ž", "z",
)

// FoldPolish lowercases text, folds Polish and common Latin diacritics to ASCII, and collapses whitespace.
func FoldPolish(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(polishReplacer.Replace(strings.TrimSpace(s)))), " ")
}

func adminLevelMeta(adminLevel string) (string, int16, int16, bool) {
	switch strings.TrimSpace(adminLevel) {
	case "2":
		return "country", 3, 2, true
	case "4":
		return "voivodeship", 4, 4, true
	case "6":
		return "county", 5, 6, true
	case "7":
		return "commune", 6, 7, true
	case "8":
		return "locality", 7, 8, true
	case "9":
		return "district", 8, 9, true
	default:
		return "", 0, 0, false
	}
}

func assembleRelationPolygonWKT(
	rel boundaryRelation, wayNodes map[int64][]int64, nodeCoords map[int64]coordPair,
) (string, [4]float64, bool) {
	var bbox [4]float64
	var outerIDs, innerIDs []int64
	seenOuter, seenInner := make(map[int64]bool), make(map[int64]bool)
	for _, m := range rel.Members {
		if m.Type != 1 {
			continue
		}
		if (m.Role == "" || m.Role == "outer") && !seenOuter[m.ID] {
			seenOuter[m.ID] = true
			outerIDs = append(outerIDs, m.ID)
		} else if m.Role == "inner" && !seenInner[m.ID] {
			seenInner[m.ID] = true
			innerIDs = append(innerIDs, m.ID)
		}
	}
	if len(outerIDs) == 0 || !waysComplete(outerIDs, wayNodes, nodeCoords) || !waysComplete(innerIDs, wayNodes, nodeCoords) {
		return "", bbox, false
	}
	outerRings, ok := stitchWayRings(outerIDs, wayNodes)
	if !ok || len(outerRings) == 0 {
		return "", bbox, false
	}
	innerRings, ok := stitchWayRings(innerIDs, wayNodes)
	if !ok {
		return "", bbox, false
	}

	allRings := append(outerRings, innerRings...)
	minLon, minLat := math.Inf(1), math.Inf(1)
	maxLon, maxLat := math.Inf(-1), math.Inf(-1)
	var sb strings.Builder
	sb.WriteString("MULTILINESTRING(")
	for rIdx, ring := range allRings {
		if rIdx > 0 {
			sb.WriteString(", ")
		}
		sb.WriteByte('(')
		for pIdx, nid := range ring {
			cp := nodeCoords[nid]
			lon, lat := float64(cp.lon), float64(cp.lat)
			minLon, minLat = math.Min(minLon, lon), math.Min(minLat, lat)
			maxLon, maxLat = math.Max(maxLon, lon), math.Max(maxLat, lat)
			if pIdx > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(fmt.Sprintf("%.7f %.7f", lon, lat))
		}
		sb.WriteByte(')')
	}
	sb.WriteByte(')')
	return sb.String(), [4]float64{minLon, minLat, maxLon, maxLat}, true
}

func waysComplete(ids []int64, wayNodes map[int64][]int64, nodeCoords map[int64]coordPair) bool {
	for _, wid := range ids {
		nodes, ok := wayNodes[wid]
		if !ok || len(nodes) < 2 {
			return false
		}
		for _, nid := range nodes {
			if _, ok := nodeCoords[nid]; !ok {
				return false
			}
		}
	}
	return true
}

func stitchWayRings(wayIDs []int64, wayNodes map[int64][]int64) ([][]int64, bool) {
	if len(wayIDs) == 0 {
		return nil, true
	}
	var rings, openWays [][]int64
	for _, wid := range wayIDs {
		nodes := wayNodes[wid]
		if len(nodes) < 2 {
			continue
		}
		if nodes[0] == nodes[len(nodes)-1] {
			if len(nodes) >= 4 {
				rings = append(rings, append([]int64(nil), nodes...))
			}
			continue
		}
		openWays = append(openWays, nodes)
	}
	if len(openWays) == 0 {
		return rings, true
	}

	deg := make(map[int64]int, len(openWays)*2)
	adj := make(map[int64][]int, len(openWays)*2)
	for idx, w := range openWays {
		s, e := w[0], w[len(w)-1]
		deg[s]++
		deg[e]++
		adj[s] = append(adj[s], idx)
		if e != s {
			adj[e] = append(adj[e], idx)
		}
	}
	for _, d := range deg {
		if d%2 != 0 {
			return nil, false
		}
	}

	used := make([]bool, len(openWays))
	for i := range openWays {
		if used[i] {
			continue
		}
		used[i] = true
		ring := append([]int64(nil), openWays[i]...)
		start, cur := ring[0], ring[len(ring)-1]
		for cur != start {
			nextIdx := -1
			for _, cand := range adj[cur] {
				if !used[cand] {
					nextIdx = cand
					break
				}
			}
			if nextIdx < 0 {
				return nil, false
			}
			used[nextIdx] = true
			nw := openWays[nextIdx]
			if nw[0] == cur {
				ring = append(ring, nw[1:]...)
			} else if nw[len(nw)-1] == cur {
				for k := len(nw) - 2; k >= 0; k-- {
					ring = append(ring, nw[k])
				}
			} else {
				return nil, false
			}
			cur = ring[len(ring)-1]
		}
		if len(ring) >= 4 {
			rings = append(rings, ring)
		}
	}
	return rings, true
}

type streetAgg struct {
	streetKey, nameNorm                                                  string
	nameCounts                                                           map[string]int
	worldID, continentID, countryID, voivodeship, countyID, communeID    *int64
	locID, districtID                                                    *int64
	parentUnitID                                                         int64
	multiDist                                                            bool
	totalLengthM, sumLonW, sumLatW, sumW, minLon, minLat, maxLon, maxLat float64
	segmentsCnt                                                          int
	edgeIDs                                                              []int64
}

func buildStreetsFromEdgesTx(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `
		SELECT a.edge_id, TRIM(r.name), r.length_m,
			ST_XMin(r.geom), ST_YMin(r.geom), ST_XMax(r.geom), ST_YMax(r.geom),
			ST_X(ST_PointOnSurface(r.geom)), ST_Y(ST_PointOnSurface(r.geom)),
			a.world_id, a.continent_id, a.country_id, a.voivodeship_id,
			a.county_id, a.commune_id, a.locality_id, a.district_id
		FROM osm_road_edge_admin a JOIN osm_road_edges r ON r.edge_id = a.edge_id
		WHERE TRIM(COALESCE(r.name, '')) != ''`)
	if err != nil {
		return fmt.Errorf("odczyt krawędzi dla osm_streets: %w", err)
	}
	defer rows.Close()

	streetsMap := make(map[string]*streetAgg, 16_000)
	for rows.Next() {
		var edgeID int64
		var name string
		var lengthM, xMin, yMin, xMax, yMax, midLon, midLat float64
		var wID, conID, cID, vID, coID, comID, locID, distID *int64
		if err := rows.Scan(&edgeID, &name, &lengthM, &xMin, &yMin, &xMax, &yMax, &midLon, &midLat,
			&wID, &conID, &cID, &vID, &coID, &comID, &locID, &distID); err != nil {
			return fmt.Errorf("skanowanie krawędzi dla osm_streets: %w", err)
		}
		scopeID := firstNonNilInt64(locID, comID, coID, vID, cID, conID, wID)
		norm := FoldPolish(name)
		if scopeID == nil || norm == "" {
			continue
		}
		key := fmt.Sprintf("%d|%s", *scopeID, norm)
		w := math.Max(lengthM, 1.0)
		agg, ok := streetsMap[key]
		if !ok {
			streetsMap[key] = &streetAgg{
				streetKey: key, nameNorm: norm, nameCounts: map[string]int{name: 1},
				worldID: wID, continentID: conID, countryID: cID, voivodeship: vID,
				countyID: coID, communeID: comID, locID: locID, parentUnitID: *scopeID,
				districtID: distID, multiDist: distID == nil, totalLengthM: lengthM, segmentsCnt: 1,
				sumLonW: midLon * w, sumLatW: midLat * w, sumW: w,
				minLon: xMin, minLat: yMin, maxLon: xMax, maxLat: yMax, edgeIDs: []int64{edgeID},
			}
			continue
		}
		agg.nameCounts[name]++
		agg.totalLengthM += lengthM
		agg.segmentsCnt++
		agg.sumLonW += midLon * w
		agg.sumLatW += midLat * w
		agg.sumW += w
		agg.minLon, agg.minLat = math.Min(agg.minLon, xMin), math.Min(agg.minLat, yMin)
		agg.maxLon, agg.maxLat = math.Max(agg.maxLon, xMax), math.Max(agg.maxLat, yMax)
		if !agg.multiDist && (distID == nil || *distID != *agg.districtID) {
			agg.multiDist = true
			agg.districtID = nil
		}
		agg.edgeIDs = append(agg.edgeIDs, edgeID)
	}
	if err := rows.Err(); err != nil || len(streetsMap) == 0 {
		return err
	}

	aggs := make([]*streetAgg, 0, len(streetsMap))
	streetRows := make([][]any, 0, len(streetsMap))
	for _, agg := range streetsMap {
		aggs = append(aggs, agg)
		streetRows = append(streetRows, []any{
			agg.streetKey, pickBestStreetName(agg.nameCounts), agg.nameNorm,
			agg.worldID, agg.continentID, agg.countryID, agg.voivodeship,
			agg.countyID, agg.communeID, agg.locID, agg.districtID, agg.parentUnitID,
			agg.totalLengthM, agg.segmentsCnt, agg.sumLonW / agg.sumW, agg.sumLatW / agg.sumW,
			agg.minLon, agg.minLat, agg.maxLon, agg.maxLat,
		})
	}
	cols := []string{
		"street_key", "name", "name_normalized", "world_id", "continent_id", "country_id", "voivodeship_id",
		"county_id", "commune_id", "locality_id", "district_id", "parent_unit_id",
		"total_length_m", "segments_count", "centroid_lon", "centroid_lat",
		"bbox_min_lon", "bbox_min_lat", "bbox_max_lon", "bbox_max_lat",
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"osm_streets"}, cols, pgx.CopyFromRows(streetRows)); err != nil {
		return fmt.Errorf("wstawianie osm_streets: %w", err)
	}

	idRows, err := tx.Query(ctx, `SELECT street_key, street_id FROM osm_streets`)
	if err != nil {
		return err
	}
	keyToID := make(map[string]int64, len(streetsMap))
	for idRows.Next() {
		var k string
		var id int64
		if err := idRows.Scan(&k, &id); err != nil {
			idRows.Close()
			return err
		}
		keyToID[k] = id
	}
	idRows.Close()

	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE tmp_edge_street (edge_id BIGINT, street_id BIGINT) ON COMMIT DROP;`); err != nil {
		return err
	}
	linkRows := make([][]any, 0, len(aggs)*2)
	for _, agg := range aggs {
		if sid, ok := keyToID[agg.streetKey]; ok {
			for _, eid := range agg.edgeIDs {
				linkRows = append(linkRows, []any{eid, sid})
			}
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"tmp_edge_street"}, []string{"edge_id", "street_id"}, pgx.CopyFromRows(linkRows)); err != nil {
		return fmt.Errorf("wstawianie tmp_edge_street: %w", err)
	}
	_, err = tx.Exec(ctx, `UPDATE osm_road_edge_admin a SET street_id = t.street_id FROM tmp_edge_street t WHERE a.edge_id = t.edge_id;`)
	return err
}

func updateChildCountsAndMetricsTx(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `
		UPDATE osm_admin_units p
		SET child_units_count = COALESCE((SELECT COUNT(*)::int FROM osm_admin_units c WHERE c.parent_id = p.unit_id), 0);`); err != nil {
		return fmt.Errorf("aktualizacja child_units_count: %w", err)
	}
	_, err := tx.Exec(ctx, `
		WITH unit_edges AS (
			SELECT v.unit_id, a.street_id, r.length_m
			FROM osm_road_edge_admin a JOIN osm_road_edges r ON r.edge_id = a.edge_id
			CROSS JOIN LATERAL (VALUES (a.world_id),(a.continent_id),(a.country_id),(a.voivodeship_id),(a.county_id),(a.commune_id),(a.locality_id),(a.district_id)) AS v(unit_id)
			WHERE v.unit_id IS NOT NULL
		),
		agg AS (
			SELECT unit_id, COALESCE(SUM(length_m),0) AS total_length_m, COUNT(*)::int AS total_edges_count,
				COUNT(DISTINCT street_id) FILTER (WHERE street_id IS NOT NULL)::int AS total_streets_count
			FROM unit_edges GROUP BY unit_id
		)
		UPDATE osm_admin_units u
		SET total_length_m = COALESCE(a.total_length_m,0), total_edges_count = COALESCE(a.total_edges_count,0), total_streets_count = COALESCE(a.total_streets_count,0)
		FROM (SELECT au.unit_id, agg.total_length_m, agg.total_edges_count, agg.total_streets_count FROM osm_admin_units au LEFT JOIN agg ON agg.unit_id = au.unit_id) a
		WHERE u.unit_id = a.unit_id;`)
	return err
}

func pickBestStreetName(counts map[string]int) string {
	names := make([]string, 0, len(counts))
	for k := range counts {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func firstNonNilInt64(vals ...*int64) *int64 {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}
