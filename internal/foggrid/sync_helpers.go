package foggrid

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/httpx"
)

func queryEpochsSamplesTx(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]epochSample, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := make([]epochSample, 0, 4096)
	for rows.Next() {
		var s epochSample
		if err := rows.Scan(&s.tsUnix, &s.hasTS, &s.lon, &s.lat); err != nil {
			return nil, err
		}
		samples = append(samples, s)
	}
	return samples, rows.Err()
}

func assembleSnapshot(routeChunks, enclosedChunks map[ChunkCoord]*ChunkBits) *GridSnapshot {
	snap := &GridSnapshot{Chunks: make(map[ChunkCoord]*ScopeChunk, len(routeChunks)+len(enclosedChunks))}
	addCoord := func(cc ChunkCoord) {
		if _, exists := snap.Chunks[cc]; exists {
			return
		}
		sc := &ScopeChunk{}
		if rc := routeChunks[cc]; rc != nil {
			sc.Route = *rc
		}
		if ec := enclosedChunks[cc]; ec != nil {
			sc.Enclosed = *ec
			sc.Enclosed.AndNot(&sc.Route)
		}
		sc.RouteCnt = sc.Route.PopCount()
		sc.EncloseCnt = sc.Enclosed.PopCount()
		if sc.RouteCnt == 0 && sc.EncloseCnt == 0 {
			return
		}
		sc.Summary16 = BuildSummary16x16(&sc.Route, &sc.Enclosed)
		snap.Chunks[cc] = sc
		cellKm2 := ChunkCellAreaKm2(cc.Y)
		snap.RouteCells += int64(sc.RouteCnt)
		snap.EncloseCells += int64(sc.EncloseCnt)
		snap.RouteKm2 += float64(sc.RouteCnt) * cellKm2
		snap.EnclosedKm2 += float64(sc.EncloseCnt) * cellKm2
	}
	for cc := range routeChunks {
		addCoord(cc)
	}
	for cc := range enclosedChunks {
		addCoord(cc)
	}
	return snap
}

func loadTxScopeChunks(ctx context.Context, tx pgx.Tx, table, idCol, scopeID string) (*GridSnapshot, error) {
	query := fmt.Sprintf(`
		SELECT chunk_x, chunk_y, route_mask, enclosed_mask, summary_16x16, route_cells, enclosed_cells
		FROM %s
		WHERE %s = $1::uuid;
	`, table, idCol)
	rows, err := tx.Query(ctx, query, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	snap := &GridSnapshot{Chunks: make(map[ChunkCoord]*ScopeChunk, 128)}
	for rows.Next() {
		var cx, cy int32
		var rBytes, eBytes, sBytes []byte
		var rCnt, eCnt int
		if err := rows.Scan(&cx, &cy, &rBytes, &eBytes, &sBytes, &rCnt, &eCnt); err != nil {
			return nil, err
		}
		sc := &ScopeChunk{
			Route:      *ChunkBitsFromBytes(rBytes),
			Enclosed:   *ChunkBitsFromBytes(eBytes),
			RouteCnt:   rCnt,
			EncloseCnt: eCnt,
		}
		if len(sBytes) >= SummaryBytes {
			copy(sc.Summary16[:], sBytes[:SummaryBytes])
		} else {
			sc.Summary16 = BuildSummary16x16(&sc.Route, &sc.Enclosed)
		}
		snap.Chunks[ChunkCoord{X: cx, Y: cy}] = sc
		cellKm2 := ChunkCellAreaKm2(cy)
		snap.RouteCells += int64(rCnt)
		snap.EncloseCells += int64(eCnt)
		snap.RouteKm2 += float64(rCnt) * cellKm2
		snap.EnclosedKm2 += float64(eCnt) * cellKm2
	}
	return snap, rows.Err()
}

func persistScopeChunksTx(ctx context.Context, tx pgx.Tx, table, idCol, scopeID string, snap *GridSnapshot) error {
	if _, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = $1::uuid;`, table, idCol), scopeID); err != nil {
		return err
	}
	if snap == nil || len(snap.Chunks) == 0 {
		return nil
	}
	rows := make([][]any, 0, len(snap.Chunks))
	for cc, sc := range snap.Chunks {
		sumSlice := make([]byte, SummaryBytes)
		copy(sumSlice, sc.Summary16[:])
		rows = append(rows, []any{
			scopeID, cc.X, cc.Y, sc.Route.ToBytes(), sc.Enclosed.ToBytes(), sumSlice, sc.RouteCnt, sc.EncloseCnt,
		})
	}
	cols := []string{idCol, "chunk_x", "chunk_y", "route_mask", "enclosed_mask", "summary_16x16", "route_cells", "enclosed_cells"}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{table}, cols, pgx.CopyFromRows(rows))
	return err
}

func finalizeProfileSyncTx(ctx context.Context, tx pgx.Tx, profileID, osmSig string, syncVerBefore int64, snap *GridSnapshot) error {
	var verAfter int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM profile_discovery_grid_sync WHERE profile_id = $1::uuid;`, profileID).Scan(&verAfter)
	stillDirty := verAfter != syncVerBefore
	_, err := tx.Exec(ctx, `
		INSERT INTO profile_discovery_grid_sync (
			profile_id, needs_full_rebuild, sync_version, osm_signature,
			route_cells_total, enclosed_cells_total, last_synced_at
		)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, CURRENT_TIMESTAMP)
		ON CONFLICT (profile_id) DO UPDATE SET
			needs_full_rebuild = CASE WHEN profile_discovery_grid_sync.sync_version != $3 THEN TRUE ELSE EXCLUDED.needs_full_rebuild END,
			osm_signature = EXCLUDED.osm_signature,
			route_cells_total = EXCLUDED.route_cells_total,
			enclosed_cells_total = EXCLUDED.enclosed_cells_total,
			last_synced_at = EXCLUDED.last_synced_at;
	`, profileID, stillDirty, syncVerBefore, osmSig, snap.RouteCells, snap.EncloseCells)
	return err
}

func (s *Service) buildFilteredDaysSnapshot(ctx context.Context, userID, profileID, daysNorm, snapKey string) (*GridSnapshot, error) {
	roads, err := s.ensureOSMRoads(ctx)
	if err != nil {
		return nil, err
	}

	var whereClauses []string
	var args []any
	nextArg := 1
	if profileID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1))
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg))
		args = append(args, userID)
		nextArg++
	}

	rawParts := strings.Split(daysNorm, ",")
	if len(rawParts) > 366 {
		return nil, fmt.Errorf("zbyt wiele filtrów dat")
	}
	var validDates, yearList, monthList []string
	hasNullDate := false
	for _, d := range rawParts {
		d = strings.TrimSpace(d)
		if d == "" || d == "none" || d == "__none__" {
			continue
		}
		if d == "None" || d == "null" {
			hasNullDate = true
		} else if _, ok := httpx.ParseYear(d); ok {
			yearList = append(yearList, d)
		} else if _, _, ok := httpx.ParseYearMonth(d); ok {
			monthList = append(monthList, d)
		} else if _, ok := httpx.ParseDateYYYYMMDD(d); ok {
			validDates = append(validDates, d)
		} else {
			return nil, fmt.Errorf("nieprawidłowy format daty w parametrze days")
		}
	}

	var dateConds []string
	if len(validDates) > 0 {
		dateConds = append(dateConds, fmt.Sprintf("((e.timestamp AT TIME ZONE nnaper_tz())::date = ANY($%d::date[]))", nextArg))
		args = append(args, validDates)
		nextArg++
	}
	for _, yr := range yearList {
		dateConds = append(dateConds, fmt.Sprintf(
			"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE nnaper_tz()))",
			nextArg, nextArg,
		))
		args = append(args, yr+"-01-01")
		nextArg++
	}
	for _, mo := range monthList {
		dateConds = append(dateConds, fmt.Sprintf(
			"(e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE nnaper_tz()))",
			nextArg, nextArg,
		))
		args = append(args, mo+"-01")
		nextArg++
	}
	if hasNullDate {
		dateConds = append(dateConds, "(e.timestamp IS NULL)")
	}
	if len(dateConds) == 0 {
		return &GridSnapshot{}, nil
	}
	whereClauses = append(whereClauses, "("+strings.Join(dateConds, " OR ")+")")

	query := fmt.Sprintf(`
		SELECT COALESCE(EXTRACT(EPOCH FROM e.timestamp)::bigint, 0), e.timestamp IS NOT NULL,
		       ST_X(COALESCE(e.geom_snapped, e.geom)), ST_Y(COALESCE(e.geom_snapped, e.geom))
		FROM epochs e
		WHERE %s
		ORDER BY e.profile_id ASC, e.timestamp ASC NULLS LAST, e.epoch_id ASC;
	`, strings.Join(whereClauses, " AND "))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	samples := make([]epochSample, 0, 1024)
	for rows.Next() {
		var ep epochSample
		if err := rows.Scan(&ep.tsUnix, &ep.hasTS, &ep.lon, &ep.lat); err != nil {
			return nil, err
		}
		samples = append(samples, ep)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	routeChunks := make(map[ChunkCoord]*ChunkBits, 32)
	var touched ChunkBox
	hasTouched := false
	if err := RasterizeTrajectoryIntoChunks(samples, roads.matcher(ctx, s.pool), routeChunks, &touched, &hasTouched); err != nil {
		return nil, err
	}

	var enclosed map[ChunkCoord]*ChunkBits
	if hasTouched {
		win := ChunkBox{
			MinX: max32(0, touched.MinX-1),
			MinY: max32(0, touched.MinY-1),
			MaxX: min32(ChunkGridDim-1, touched.MaxX+1),
			MaxY: min32(ChunkGridDim-1, touched.MaxY+1),
		}
		enclosed, err = ComputeEnclosedMasks(routeChunks, roads.drivable(ctx, s.pool), win, nil, false)
		if err != nil {
			return nil, err
		}
	}
	snap := assembleSnapshot(routeChunks, enclosed)
	s.snapCache.Set(snapKey, snap)
	return snap, nil
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
