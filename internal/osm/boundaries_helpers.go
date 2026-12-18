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
	Wikidata   string
	Members    []RelationMember
}

type extractedBoundary struct {
	UnitKey, Level, Name, NameNormalized, ISO3166_2, Wikidata, MultiLineWKT string
	OSMID                                                                   int64
	LevelOrder, AdminLevel                                                  int16
	MinLon, MinLat, MaxLon, MaxLat                                          float64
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
	case "8", "10":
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
	streetKey, bestName, nameNorm, roadRef                               string
	nameCounts                                                           map[string]int
	refCounts                                                            map[string]int
	worldID, continentID, countryID, voivodeship, countyID, communeID    *int64
	locID, districtID                                                    *int64
	multiWorld, multiCont, multiCountry, multiVoiv                       bool
	multiCounty, multiCommune, multiLoc, multiDist                       bool
	parentUnitID                                                         int64
	totalLengthM, sumLonW, sumLatW, sumW, minLon, minLat, maxLon, maxLat float64
	segmentsCnt                                                          int
	minEdgeID                                                            int64
	edgeIDs                                                              []int64
}

type streetEdgeInput struct {
	edgeID, osmWayID, sourceNode, targetNode         int64
	name, norm, roadRef, highway                     string
	lengthM, xMin, yMin, xMax, yMax, midLon, midLat  float64
	wID, conID, cID, vID, coID, comID, locID, distID *int64
	scopeID                                          int64
}

func normalizeSingleRef(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	// Collapse spaces between Polish/European letter prefixes and digits, e.g. "E 75" -> "E75", "DK 91" -> "DK91"
	fields := strings.Fields(s)
	if len(fields) == 2 && (fields[0] == "E" || fields[0] == "A" || fields[0] == "S" || fields[0] == "DK" || fields[0] == "DW") && len(fields[1]) > 0 && fields[1][0] >= '0' && fields[1][0] <= '9' {
		return fields[0] + fields[1]
	}
	return strings.ReplaceAll(s, " ", "")
}

func extractERoadRefs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ',' }) {
		tok := normalizeSingleRef(part)
		if len(tok) >= 2 && len(tok) <= 4 && tok[0] == 'E' {
			allDigits := true
			for i := 1; i < len(tok); i++ {
				if tok[i] < '0' || tok[i] > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				if _, ok := seen[tok]; !ok {
					seen[tok] = struct{}{}
					out = append(out, tok)
				}
			}
		}
	}
	return out
}

func combineRoadRefs(ref, intRef string) string {
	seen := make(map[string]struct{})
	var out []string
	addParts := func(s string) {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' }) {
			tok := normalizeSingleRef(part)
			if tok == "" {
				continue
			}
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				out = append(out, tok)
			}
		}
	}
	addParts(ref)
	addParts(intRef)
	return strings.Join(out, ";")
}

func roadRefPriority(code string) int {
	if len(code) >= 2 && code[0] == 'A' && code[1] >= '0' && code[1] <= '9' {
		return 1
	}
	if len(code) >= 2 && code[0] == 'S' && code[1] >= '0' && code[1] <= '9' {
		return 2
	}
	if strings.HasPrefix(code, "DK") && len(code) >= 3 && code[2] >= '0' && code[2] <= '9' {
		return 3
	}
	if len(code) >= 1 && len(code) <= 3 && code[0] >= '0' && code[0] <= '9' {
		digits := 0
		for i := 0; i < len(code); i++ {
			if code[i] >= '0' && code[i] <= '9' {
				digits++
			}
		}
		if digits <= 2 {
			return 3
		}
		return 4
	}
	if strings.HasPrefix(code, "DW") && len(code) >= 3 && code[2] >= '0' && code[2] <= '9' {
		return 4
	}
	if len(code) >= 2 && code[0] == 'E' && code[1] >= '0' && code[1] <= '9' {
		return 5
	}
	return 9
}

func isERoadToken(code string) bool {
	if len(code) < 2 || len(code) > 4 || code[0] != 'E' {
		return false
	}
	for i := 1; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func isMajorHighwayEdge(highway, roadRef string) bool {
	if highway == "motorway" || highway == "motorway_link" {
		return true
	}
	if roadRef == "" {
		return false
	}
	for _, part := range strings.FieldsFunc(roadRef, func(r rune) bool {
		return r == ';' || r == ','
	}) {
		p := normalizeSingleRef(part)
		if len(p) >= 2 && (p[0] == 'A' || p[0] == 'S') && p[1] >= '0' && p[1] <= '9' {
			return true
		}
	}
	return false
}

func pickBestRoadRef(counts map[string]int, totalSegments int) string {
	tokenCounts := make(map[string]int)
	for raw, cnt := range counts {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ',' }) {
			tok := normalizeSingleRef(part)
			if tok != "" {
				tokenCounts[tok] += cnt
			}
		}
	}
	if len(tokenCounts) == 0 {
		return ""
	}

	bestDomestic, bestDomScore := "", -1
	var eRoads []string
	minERoadHits := 1
	if totalSegments >= 10 {
		minERoadHits = max(2, totalSegments/10)
	}
	for tok, cnt := range tokenCounts {
		if isERoadToken(tok) {
			if cnt >= minERoadHits {
				eRoads = append(eRoads, tok)
			}
			continue
		}
		score := cnt
		if isMajorHighwayEdge("", tok) {
			score += 1_000_000
		}
		if score > bestDomScore || (score == bestDomScore && (roadRefPriority(tok) < roadRefPriority(bestDomestic) || (roadRefPriority(tok) == roadRefPriority(bestDomestic) && tok < bestDomestic))) {
			bestDomestic = tok
			bestDomScore = score
		}
	}

	sort.Slice(eRoads, func(i, j int) bool {
		if tokenCounts[eRoads[i]] != tokenCounts[eRoads[j]] {
			return tokenCounts[eRoads[i]] > tokenCounts[eRoads[j]]
		}
		return eRoads[i] < eRoads[j]
	})
	if len(eRoads) > 2 {
		eRoads = eRoads[:2]
	}

	var result []string
	if bestDomestic != "" {
		result = append(result, bestDomestic)
	}
	result = append(result, eRoads...)
	return strings.Join(result, ";")
}

func mergeNullableID(cur **int64, multi *bool, next *int64) {
	if *multi {
		return
	}
	if next == nil || *cur == nil || **cur != *next {
		*multi = true
		*cur = nil
	}
}

func buildStreetsFromEdgesTx(ctx context.Context, tx pgx.Tx, wayERefs map[int64]string) error {
	rows, err := tx.Query(ctx, `
		SELECT a.edge_id, r.osm_way_id, r.source_node, r.target_node, TRIM(r.name), COALESCE(r.road_ref, ''), COALESCE(r.highway, ''), r.length_m,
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

	edgesByNorm := make(map[string][]streetEdgeInput, 16_000)
	for rows.Next() {
		var e streetEdgeInput
		if err := rows.Scan(&e.edgeID, &e.osmWayID, &e.sourceNode, &e.targetNode, &e.name, &e.roadRef, &e.highway, &e.lengthM,
			&e.xMin, &e.yMin, &e.xMax, &e.yMax, &e.midLon, &e.midLat,
			&e.wID, &e.conID, &e.cID, &e.vID, &e.coID, &e.comID, &e.locID, &e.distID); err != nil {
			return fmt.Errorf("skanowanie krawędzi dla osm_streets: %w", err)
		}
		if wayERefs != nil {
			if eRef := wayERefs[e.osmWayID]; eRef != "" {
				e.roadRef = combineRoadRefs(e.roadRef, eRef)
			}
		}
		scopeID := firstNonNilInt64(e.locID, e.comID, e.coID, e.vID, e.cID, e.conID, e.wID)
		e.norm = FoldPolish(e.name)
		if scopeID == nil || e.norm == "" {
			continue
		}
		e.scopeID = *scopeID
		edgesByNorm[e.norm] = append(edgesByNorm[e.norm], e)
	}
	if err := rows.Err(); err != nil || len(edgesByNorm) == 0 {
		return err
	}

	aggs := make([]*streetAgg, 0, len(edgesByNorm)*2)
	for norm, list := range edgesByNorm {
		n := len(list)
		parent := make([]int, n)
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			for parent[x] != x {
				parent[x] = parent[parent[x]]
				x = parent[x]
			}
			return x
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[ra] = rb
			}
		}

		// 1. Merge segments within the same locality/commune scope.
		scopeFirst := make(map[int64]int, 8)
		// 2. Merge physically connected segments across boundaries via shared OSM nodes.
		nodeFirst := make(map[int64]int, n)
		// 3. Merge motorway/expressway segments across boundaries within the same voivodeship/country.
		hwyFirst := make(map[int64]int, 2)

		for i, e := range list {
			if prev, ok := scopeFirst[e.scopeID]; ok {
				union(i, prev)
			} else {
				scopeFirst[e.scopeID] = i
			}
			if e.sourceNode > 0 {
				if prev, ok := nodeFirst[e.sourceNode]; ok {
					union(i, prev)
				} else {
					nodeFirst[e.sourceNode] = i
				}
			}
			if e.targetNode > 0 {
				if prev, ok := nodeFirst[e.targetNode]; ok {
					union(i, prev)
				} else {
					nodeFirst[e.targetNode] = i
				}
			}
			if isMajorHighwayEdge(e.highway, e.roadRef) {
				regionID := firstNonNilInt64(e.vID, e.cID, e.conID, e.wID)
				if regionID != nil {
					if prev, ok := hwyFirst[*regionID]; ok {
						union(i, prev)
					} else {
						hwyFirst[*regionID] = i
					}
				}
			}
		}

		compMap := make(map[int]*streetAgg, 4)
		for i, e := range list {
			root := find(i)
			w := math.Max(e.lengthM, 1.0)
			agg, ok := compMap[root]
			if !ok {
				refCounts := map[string]int{}
				if e.roadRef != "" {
					refCounts[e.roadRef] = 1
				}
				compMap[root] = &streetAgg{
					nameNorm: norm, nameCounts: map[string]int{e.name: 1}, refCounts: refCounts,
					worldID: e.wID, continentID: e.conID, countryID: e.cID, voivodeship: e.vID,
					countyID: e.coID, communeID: e.comID, locID: e.locID, districtID: e.distID,
					multiWorld: e.wID == nil, multiCont: e.conID == nil, multiCountry: e.cID == nil,
					multiVoiv: e.vID == nil, multiCounty: e.coID == nil, multiCommune: e.comID == nil,
					multiLoc: e.locID == nil, multiDist: e.distID == nil,
					totalLengthM: e.lengthM, segmentsCnt: 1,
					sumLonW: e.midLon * w, sumLatW: e.midLat * w, sumW: w,
					minLon: e.xMin, minLat: e.yMin, maxLon: e.xMax, maxLat: e.yMax,
					minEdgeID: e.edgeID, edgeIDs: []int64{e.edgeID},
				}
				continue
			}
			agg.nameCounts[e.name]++
			if e.roadRef != "" {
				agg.refCounts[e.roadRef]++
			}
			agg.totalLengthM += e.lengthM
			agg.segmentsCnt++
			agg.sumLonW += e.midLon * w
			agg.sumLatW += e.midLat * w
			agg.sumW += w
			agg.minLon, agg.minLat = math.Min(agg.minLon, e.xMin), math.Min(agg.minLat, e.yMin)
			agg.maxLon, agg.maxLat = math.Max(agg.maxLon, e.xMax), math.Max(agg.maxLat, e.yMax)
			if e.edgeID < agg.minEdgeID {
				agg.minEdgeID = e.edgeID
			}
			mergeNullableID(&agg.worldID, &agg.multiWorld, e.wID)
			mergeNullableID(&agg.continentID, &agg.multiCont, e.conID)
			mergeNullableID(&agg.countryID, &agg.multiCountry, e.cID)
			mergeNullableID(&agg.voivodeship, &agg.multiVoiv, e.vID)
			mergeNullableID(&agg.countyID, &agg.multiCounty, e.coID)
			mergeNullableID(&agg.communeID, &agg.multiCommune, e.comID)
			mergeNullableID(&agg.locID, &agg.multiLoc, e.locID)
			mergeNullableID(&agg.districtID, &agg.multiDist, e.distID)
			agg.edgeIDs = append(agg.edgeIDs, e.edgeID)
		}

		for _, agg := range compMap {
			pID := firstNonNilInt64(agg.locID, agg.communeID, agg.countyID, agg.voivodeship, agg.countryID, agg.continentID, agg.worldID)
			if pID == nil {
				continue
			}
			agg.parentUnitID = *pID
			agg.bestName = pickBestStreetName(agg.nameCounts)
			agg.roadRef = pickBestRoadRef(agg.refCounts, agg.segmentsCnt)
			agg.nameCounts = nil
			agg.refCounts = nil
			agg.streetKey = fmt.Sprintf("%d|%s|%d", agg.parentUnitID, norm, agg.minEdgeID)
			aggs = append(aggs, agg)
		}
		delete(edgesByNorm, norm)
	}
	edgesByNorm = nil
	if len(aggs) == 0 {
		return nil
	}

	cols := []string{
		"street_key", "name", "name_normalized", "road_ref", "world_id", "continent_id", "country_id", "voivodeship_id",
		"county_id", "commune_id", "locality_id", "district_id", "parent_unit_id",
		"total_length_m", "segments_count", "centroid_lon", "centroid_lat",
		"bbox_min_lon", "bbox_min_lat", "bbox_max_lon", "bbox_max_lat",
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"osm_streets"}, cols, pgx.CopyFromSlice(len(aggs), func(i int) ([]any, error) {
		agg := aggs[i]
		return []any{
			agg.streetKey, agg.bestName, agg.nameNorm, agg.roadRef,
			agg.worldID, agg.continentID, agg.countryID, agg.voivodeship,
			agg.countyID, agg.communeID, agg.locID, agg.districtID, agg.parentUnitID,
			agg.totalLengthM, agg.segmentsCnt, agg.sumLonW / agg.sumW, agg.sumLatW / agg.sumW,
			agg.minLon, agg.minLat, agg.maxLon, agg.maxLat,
		}, nil
	})); err != nil {
		return fmt.Errorf("wstawianie osm_streets: %w", err)
	}

	idRows, err := tx.Query(ctx, `SELECT street_key, street_id FROM osm_streets`)
	if err != nil {
		return err
	}
	keyToID := make(map[string]int64, len(aggs))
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
	if err := idRows.Err(); err != nil {
		return fmt.Errorf("błąd iteracji street_id: %w", err)
	}

	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE tmp_edge_street (edge_id BIGINT, street_id BIGINT) ON COMMIT DROP;`); err != nil {
		return err
	}
	aggIdx, edgePos := 0, 0
	var curSID int64
	hasCurSID := false
	linkSrc := pgx.CopyFromFunc(func() ([]any, error) {
		for aggIdx < len(aggs) {
			agg := aggs[aggIdx]
			if !hasCurSID {
				sid, ok := keyToID[agg.streetKey]
				if !ok || len(agg.edgeIDs) == 0 {
					aggIdx++
					edgePos = 0
					continue
				}
				curSID = sid
				hasCurSID = true
			}
			if edgePos < len(agg.edgeIDs) {
				eid := agg.edgeIDs[edgePos]
				edgePos++
				return []any{eid, curSID}, nil
			}
			aggIdx++
			edgePos = 0
			hasCurSID = false
		}
		return nil, nil
	})
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"tmp_edge_street"}, []string{"edge_id", "street_id"}, linkSrc); err != nil {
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
