package foggrid

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type epochSample struct {
	tsUnix int64
	hasTS  bool
	lon    float64
	lat    float64
}

// RasterizeTrajectoryIntoChunks projects an ordered sequence of GPS samples onto
// 25 m ZCell=20 route chunks, interpolating segments and map-matching sparse gaps
// (65 m < d <= 2500 m, including tunnels) along the OSM road graph.
func RasterizeTrajectoryIntoChunks(
	samples []epochSample,
	roads *roadMatcher,
	routeChunks map[ChunkCoord]*ChunkBits,
	touchedBox *ChunkBox,
	hasTouched *bool,
) error {
	markCell := func(gx, gy int) {
		cc, lx, ly := Grid20ToChunkLocal(gx, gy)
		rc := routeChunks[cc]
		if rc == nil {
			rc = &ChunkBits{}
			routeChunks[cc] = rc
		}
		rc.Set(lx, ly)
		if touchedBox != nil && hasTouched != nil {
			if !*hasTouched {
				*touchedBox = ChunkBox{MinX: cc.X, MaxX: cc.X, MinY: cc.Y, MaxY: cc.Y}
				*hasTouched = true
			} else {
				touchedBox.MinX = min32(touchedBox.MinX, cc.X)
				touchedBox.MaxX = max32(touchedBox.MaxX, cc.X)
				touchedBox.MinY = min32(touchedBox.MinY, cc.Y)
				touchedBox.MaxY = max32(touchedBox.MaxY, cc.Y)
			}
		}
	}

	drawLine := func(lon1, lat1, lon2, lat2 float64) {
		fx0, fy0 := LonLatToGrid20(lon1, lat1)
		fx1, fy1 := LonLatToGrid20(lon2, lat2)
		RasterizeSegmentSupercover(fx0, fy0, fx1, fy1, 1, markCell)
	}

	var prev epochSample
	hasPrev := false

	for _, cur := range samples {
		if !hasPrev {
			drawLine(cur.lon, cur.lat, cur.lon, cur.lat)
			prev = cur
			hasPrev = true
			continue
		}

		distM := HaversineMeters(prev.lat, prev.lon, cur.lat, cur.lon)
		if distM < 4.0 {
			continue
		}

		canBridge := false
		if prev.hasTS && cur.hasTS {
			dt := cur.tsUnix - prev.tsUnix
			if dt >= 0 && dt <= 300 && distM <= 2500.0 {
				effDt := float64(max(int(dt), 1))
				if distM/effDt <= 58.0 {
					canBridge = true
				}
			}
		} else if !prev.hasTS && !cur.hasTS && distM <= 600.0 {
			canBridge = true
		}

		if !canBridge {
			drawLine(cur.lon, cur.lat, cur.lon, cur.lat)
			prev = cur
			continue
		}

		var path [][2]float64
		matched := false
		if distM > 65.0 {
			var err error
			if path, matched, err = roads.matchGap(prev.lon, prev.lat, cur.lon, cur.lat); err != nil {
				return err
			}
		}
		if matched {
			for i := 0; i < len(path)-1; i++ {
				drawLine(path[i][0], path[i][1], path[i+1][0], path[i+1][1])
			}
		} else if distM <= 500.0 {
			drawLine(prev.lon, prev.lat, cur.lon, cur.lat)
		} else {
			drawLine(cur.lon, cur.lat, cur.lon, cur.lat)
		}
		prev = cur
	}
	return nil
}

func (s *Service) syncProfileGrid(ctx context.Context, profileID string, roads *osmRoads) (*GridSnapshot, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('foggrid_p:' || $1));`, profileID); err != nil {
		return nil, err
	}

	var needsFull bool
	var prevSig string
	var syncVerBefore int64
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(needs_full_rebuild, TRUE), COALESCE(osm_signature, ''), COALESCE(sync_version, 0)
		FROM profile_discovery_grid_sync
		WHERE profile_id = $1::uuid;
	`, profileID).Scan(&needsFull, &prevSig, &syncVerBefore)
	if err != nil || prevSig != roads.signature {
		needsFull = true
	}

	if !needsFull {
		snap, ok, err := s.tryApplyIncrementalProfileDeltasTx(ctx, tx, profileID, roads, syncVerBefore)
		if err != nil {
			return nil, err
		}
		if ok {
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return snap, nil
		}
	}

	snap, err := s.fullRebuildProfileGridTx(ctx, tx, profileID, roads, syncVerBefore)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *Service) tryApplyIncrementalProfileDeltasTx(
	ctx context.Context,
	tx pgx.Tx,
	profileID string,
	roads *osmRoads,
	syncVerBefore int64,
) (*GridSnapshot, bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT delta_id, min_ts, max_ts, has_null_ts
		FROM profile_discovery_grid_deltas
		WHERE profile_id = $1::uuid
		ORDER BY delta_id ASC;
	`, profileID)
	if err != nil {
		return nil, false, err
	}
	var maxDeltaID int64
	var minTS, maxTS *time.Time
	hasNullTS := false
	deltaCnt := 0
	for rows.Next() {
		var dID int64
		var dMin, dMax *time.Time
		var nullFlag bool
		if err := rows.Scan(&dID, &dMin, &dMax, &nullFlag); err != nil {
			rows.Close()
			return nil, false, err
		}
		deltaCnt++
		maxDeltaID = dID
		if nullFlag {
			hasNullTS = true
		}
		if dMin != nil && (minTS == nil || dMin.Before(*minTS)) {
			t := *dMin
			minTS = &t
		}
		if dMax != nil && (maxTS == nil || dMax.After(*maxTS)) {
			t := *dMax
			maxTS = &t
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if hasNullTS || minTS == nil || maxTS == nil {
		if deltaCnt == 0 {
			snap, err := loadTxScopeChunks(ctx, tx, "profile_discovery_grid_chunks", "profile_id", profileID)
			return snap, err == nil, err
		}
		return nil, false, nil
	}

	existing, err := loadTxScopeChunks(ctx, tx, "profile_discovery_grid_chunks", "profile_id", profileID)
	if err != nil {
		return nil, false, err
	}

	routeChunks := make(map[ChunkCoord]*ChunkBits, len(existing.Chunks)+16)
	prevEnclosed := make(map[ChunkCoord]*ChunkBits, len(existing.Chunks))
	for cc, sc := range existing.Chunks {
		rc := sc.Route
		ec := sc.Enclosed
		routeChunks[cc] = &rc
		prevEnclosed[cc] = &ec
	}

	samples, err := queryEpochsSamplesTx(ctx, tx, `
		SELECT COALESCE(EXTRACT(EPOCH FROM timestamp)::bigint, 0), timestamp IS NOT NULL,
		       ST_X(COALESCE(geom_snapped, geom)), ST_Y(COALESCE(geom_snapped, geom))
		FROM epochs
		WHERE profile_id = $1::uuid
		  AND timestamp >= $2::timestamptz
		  AND timestamp <= $3::timestamptz
		ORDER BY timestamp ASC, epoch_id ASC;
	`, profileID, minTS.Add(-5*time.Minute), maxTS.Add(5*time.Minute))
	if err != nil {
		return nil, false, err
	}

	var touched ChunkBox
	hasTouched := false
	if err := RasterizeTrajectoryIntoChunks(samples, roads.matcher(ctx, tx), routeChunks, &touched, &hasTouched); err != nil {
		return nil, false, err
	}

	if hasTouched {
		win := ChunkBox{
			MinX: max32(0, touched.MinX-incrementalHaloChunks),
			MinY: max32(0, touched.MinY-incrementalHaloChunks),
			MaxX: min32(ChunkGridDim-1, touched.MaxX+incrementalHaloChunks),
			MaxY: min32(ChunkGridDim-1, touched.MaxY+incrementalHaloChunks),
		}
		newEnclosed, err := ComputeEnclosedMasks(routeChunks, roads.drivable(ctx, tx), win, prevEnclosed, true)
		if err != nil {
			return nil, false, err
		}
		for cy := win.MinY; cy <= win.MaxY; cy++ {
			for cx := win.MinX; cx <= win.MaxX; cx++ {
				cc := ChunkCoord{X: cx, Y: cy}
				if ec := newEnclosed[cc]; ec != nil {
					prevEnclosed[cc] = ec
				} else {
					delete(prevEnclosed, cc)
				}
			}
		}
	}

	snap := assembleSnapshot(routeChunks, prevEnclosed)
	if err := persistScopeChunksTx(ctx, tx, "profile_discovery_grid_chunks", "profile_id", profileID, snap); err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM profile_discovery_grid_deltas WHERE profile_id = $1::uuid AND delta_id <= $2;`, profileID, maxDeltaID); err != nil {
		return nil, false, err
	}
	if err := finalizeProfileSyncTx(ctx, tx, profileID, roads.signature, syncVerBefore, snap); err != nil {
		return nil, false, err
	}
	return snap, true, nil
}

func (s *Service) fullRebuildProfileGridTx(
	ctx context.Context,
	tx pgx.Tx,
	profileID string,
	roads *osmRoads,
	syncVerBefore int64,
) (*GridSnapshot, error) {
	samples, err := queryEpochsSamplesTx(ctx, tx, `
		SELECT COALESCE(EXTRACT(EPOCH FROM timestamp)::bigint, 0), timestamp IS NOT NULL,
		       ST_X(COALESCE(geom_snapped, geom)), ST_Y(COALESCE(geom_snapped, geom))
		FROM epochs
		WHERE profile_id = $1::uuid
		ORDER BY timestamp ASC NULLS LAST, epoch_id ASC;
	`, profileID)
	if err != nil {
		return nil, err
	}

	routeChunks := make(map[ChunkCoord]*ChunkBits, 128)
	var touched ChunkBox
	hasTouched := false
	if err := RasterizeTrajectoryIntoChunks(samples, roads.matcher(ctx, tx), routeChunks, &touched, &hasTouched); err != nil {
		return nil, err
	}

	covRows, err := tx.Query(ctx, `
		SELECT ST_AsBinary(r.geom)
		FROM profile_road_coverage prc
		JOIN osm_road_edges r ON r.edge_id = prc.edge_id
		WHERE prc.profile_id = $1::uuid
		  AND prc.covered_m >= GREATEST(8.0, r.length_m * 0.45);
	`, profileID)
	if err == nil {
		for covRows.Next() {
			var wkb []byte
			if covRows.Scan(&wkb) == nil {
				coords := ParseWKBLineString(wkb)
				for i := 0; i < len(coords)-1; i++ {
					fx0, fy0 := LonLatToGrid20(coords[i][0], coords[i][1])
					fx1, fy1 := LonLatToGrid20(coords[i+1][0], coords[i+1][1])
					RasterizeSegmentSupercover(fx0, fy0, fx1, fy1, 1, func(gx, gy int) {
						cc, lx, ly := Grid20ToChunkLocal(gx, gy)
						rc := routeChunks[cc]
						if rc == nil {
							rc = &ChunkBits{}
							routeChunks[cc] = rc
						}
						rc.Set(lx, ly)
						if !hasTouched {
							touched = ChunkBox{MinX: cc.X, MaxX: cc.X, MinY: cc.Y, MaxY: cc.Y}
							hasTouched = true
						} else {
							touched.MinX = min32(touched.MinX, cc.X)
							touched.MaxX = max32(touched.MaxX, cc.X)
							touched.MinY = min32(touched.MinY, cc.Y)
							touched.MaxY = max32(touched.MaxY, cc.Y)
						}
					})
				}
			}
		}
		covRows.Close()
	}

	var enclosed map[ChunkCoord]*ChunkBits
	if hasTouched {
		win := ChunkBox{
			MinX: max32(0, touched.MinX-1),
			MinY: max32(0, touched.MinY-1),
			MaxX: min32(ChunkGridDim-1, touched.MaxX+1),
			MaxY: min32(ChunkGridDim-1, touched.MaxY+1),
		}
		enclosed, err = ComputeEnclosedMasks(routeChunks, roads.drivable(ctx, tx), win, nil, false)
		if err != nil {
			return nil, err
		}
	}

	snap := assembleSnapshot(routeChunks, enclosed)
	if err := persistScopeChunksTx(ctx, tx, "profile_discovery_grid_chunks", "profile_id", profileID, snap); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(ctx, `DELETE FROM profile_discovery_grid_deltas WHERE profile_id = $1::uuid;`, profileID)
	if err := finalizeProfileSyncTx(ctx, tx, profileID, roads.signature, syncVerBefore, snap); err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *Service) rebuildUserUnionGrid(ctx context.Context, userID string, roads *osmRoads) (*GridSnapshot, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('foggrid_u:' || $1));`, userID); err != nil {
		return nil, err
	}

	var verBefore int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM user_discovery_grid_sync WHERE user_id = $1::uuid;`, userID).Scan(&verBefore)

	rows, err := tx.Query(ctx, `
		SELECT pc.chunk_x, pc.chunk_y, pc.route_mask
		FROM profile_discovery_grid_chunks pc
		JOIN profiles p ON p.profile_id = pc.profile_id
		WHERE p.user_id = $1::uuid;
	`, userID)
	if err != nil {
		return nil, err
	}
	routeChunks := make(map[ChunkCoord]*ChunkBits, 128)
	var touched ChunkBox
	hasTouched := false
	for rows.Next() {
		var cx, cy int32
		var rBytes []byte
		if err := rows.Scan(&cx, &cy, &rBytes); err != nil {
			rows.Close()
			return nil, err
		}
		bits := ChunkBitsFromBytes(rBytes)
		if bits.IsEmpty() {
			continue
		}
		cc := ChunkCoord{X: cx, Y: cy}
		if existing := routeChunks[cc]; existing != nil {
			existing.Or(bits)
		} else {
			routeChunks[cc] = bits
		}
		if !hasTouched {
			touched = ChunkBox{MinX: cx, MaxX: cx, MinY: cy, MaxY: cy}
			hasTouched = true
		} else {
			touched.MinX = min32(touched.MinX, cx)
			touched.MaxX = max32(touched.MaxX, cx)
			touched.MinY = min32(touched.MinY, cy)
			touched.MaxY = max32(touched.MaxY, cy)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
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
		enclosed, err = ComputeEnclosedMasks(routeChunks, roads.drivable(ctx, tx), win, nil, false)
		if err != nil {
			return nil, err
		}
	}

	snap := assembleSnapshot(routeChunks, enclosed)
	if err := persistScopeChunksTx(ctx, tx, "user_discovery_grid_chunks", "user_id", userID, snap); err != nil {
		return nil, err
	}

	var verAfter int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(sync_version, 0) FROM user_discovery_grid_sync WHERE user_id = $1::uuid;`, userID).Scan(&verAfter)
	stillDirty := verAfter != verBefore
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_discovery_grid_sync (
			user_id, needs_full_rebuild, sync_version, osm_signature,
			route_cells_total, enclosed_cells_total, last_synced_at
		)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE SET
			needs_full_rebuild = CASE WHEN user_discovery_grid_sync.sync_version != $3 THEN TRUE ELSE EXCLUDED.needs_full_rebuild END,
			osm_signature = EXCLUDED.osm_signature,
			route_cells_total = EXCLUDED.route_cells_total,
			enclosed_cells_total = EXCLUDED.enclosed_cells_total,
			last_synced_at = EXCLUDED.last_synced_at;
	`, userID, stillDirty, verBefore, roads.signature, snap.RouteCells, snap.EncloseCells); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return snap, nil
}
