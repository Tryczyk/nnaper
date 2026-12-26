package foggrid

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"nnaper/internal/cache"
	"nnaper/internal/httpx"
)

const incrementalHaloChunks int32 = 5

// Stats summarizes a user's or profile's discovered grid cells and ground areas.
type Stats struct {
	CellSizeM            float64 `json:"cell_size_m"`
	RouteCells           int64   `json:"route_cells"`
	EnclosedCells        int64   `json:"enclosed_cells"`
	TotalDiscoveredCells int64   `json:"total_discovered_cells"`
	RouteAreaKm2         float64 `json:"route_area_km2"`
	EnclosedAreaKm2      float64 `json:"enclosed_area_km2"`
	TotalAreaKm2         float64 `json:"total_area_km2"`
}

// Service manages persistent and incremental 25 m map discovery grids,
// OSM road barriers, flood-fill enclosures, and MVT/PNG tile rendering.
type Service struct {
	pool *pgxpool.Pool

	osmMu        sync.RWMutex
	osmRoads     *osmRoads
	osmCheckedAt time.Time
	osmSF        singleflight.Group
	graphTiles   *cache.LRU[*graphTile]

	scopeSF    singleflight.Group
	snapCache  *cache.LRU[*GridSnapshot]
	statsCache *cache.LRU[*Stats]
	tileCache  *cache.LRU[[]byte]
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{
		pool: pool,
		snapCache: cache.NewLRU[*GridSnapshot](32, 128<<20, 10*time.Minute, func(g *GridSnapshot) int64 {
			if g == nil {
				return 64
			}
			return int64(len(g.Chunks))*int64(ChunkBytes*2+64) + 128
		}),
		graphTiles: cache.NewLRU[*graphTile](256, 64<<20, 10*time.Minute, func(t *graphTile) int64 {
			return t.bytes
		}),
		statsCache: cache.NewLRU[*Stats](64, 1<<20, 10*time.Minute, func(_ *Stats) int64 {
			return 128
		}),
		tileCache: cache.NewLRU[[]byte](8192, 64<<20, 10*time.Minute, func(b []byte) int64 {
			return int64(len(b)) + 48
		}),
	}
}

// WarmUp prepares the road grid after startup or a new OSM import, before the first map request needs it.
func (s *Service) WarmUp(ctx context.Context) {
	if s == nil || s.pool == nil {
		return
	}
	if _, err := s.ensureOSMRoads(ctx); err != nil {
		log.Printf("[FOG GRID] Przygotowanie siatki dróg: %v", err)
	}
}

func (s *Service) InvalidateUser(userID string) {
	if s == nil || userID == "" {
		return
	}
	prefix := "u:" + userID + "|"
	s.snapCache.InvalidatePrefix(prefix)
	s.statsCache.InvalidatePrefix(prefix)
	s.tileCache.InvalidatePrefix(prefix)
}

func (s *Service) InvalidateOSM() {
	if s == nil {
		return
	}
	s.osmMu.Lock()
	s.osmRoads = nil
	s.osmMu.Unlock()
	s.graphTiles.Clear()
	s.snapCache.Clear()
	s.statsCache.Clear()
	s.tileCache.Clear()
}

// ensureOSMRoads returns road data matching the current OSM import. The import is checked every 2 minutes,
// because comparing it means counting all road edges.
func (s *Service) ensureOSMRoads(ctx context.Context) (*osmRoads, error) {
	s.osmMu.RLock()
	cur, checkedAt := s.osmRoads, s.osmCheckedAt
	s.osmMu.RUnlock()
	if cur != nil && time.Since(checkedAt) < 2*time.Minute {
		return cur, nil
	}

	ch := s.osmSF.DoChan("osm", func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		sig, err := queryOSMSignature(runCtx, s.pool)
		if err != nil {
			return nil, fmt.Errorf("query osm road signature: %w", err)
		}
		if err := ensureRoadChunks(runCtx, s.pool, sig); err != nil {
			return nil, err
		}
		roads := &osmRoads{signature: sig, tiles: s.graphTiles}
		s.osmMu.Lock()
		s.osmRoads = roads
		s.osmCheckedAt = time.Now()
		s.osmMu.Unlock()
		return roads, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*osmRoads), nil
	}
}

// GetTileMVT returns a dissolved MVT fog tile for (userID, profileID, daysRaw, z, x, y).
func (s *Service) GetTileMVT(ctx context.Context, userID, profileID, daysRaw string, z, tx, ty int) ([]byte, error) {
	cacheKey := fmt.Sprintf("u:%s|mvt|%s|%s|%d/%d/%d", userID, profileID, daysRaw, z, tx, ty)
	if cached, ok := s.tileCache.Get(cacheKey); ok {
		return cached, nil
	}
	snap, err := s.GetSnapshot(ctx, userID, profileID, daysRaw)
	if err != nil {
		return nil, err
	}
	mvt := RenderTileMVT(snap, z, tx, ty)
	s.tileCache.Set(cacheKey, mvt)
	return mvt, nil
}

// GetTilePNG returns a 256x256 PNG fog tile rendered from the 25 m discovery grid.
func (s *Service) GetTilePNG(ctx context.Context, userID, profileID, daysRaw string, z, tx, ty int) ([]byte, error) {
	cacheKey := fmt.Sprintf("u:%s|png|%s|%s|%d/%d/%d", userID, profileID, daysRaw, z, tx, ty)
	if cached, ok := s.tileCache.Get(cacheKey); ok {
		return cached, nil
	}
	snap, err := s.GetSnapshot(ctx, userID, profileID, daysRaw)
	if err != nil {
		return nil, err
	}
	pngBytes, err := RenderTilePNG(snap, z, tx, ty)
	if err != nil {
		return nil, err
	}
	s.tileCache.Set(cacheKey, pngBytes)
	return pngBytes, nil
}

// GetStats returns discovered cell counts and geodesic km² areas.
func (s *Service) GetStats(ctx context.Context, userID, profileID, daysRaw string) (*Stats, error) {
	statsKey := fmt.Sprintf("u:%s|stats|%s|%s", userID, profileID, normalizeDaysMode(daysRaw))
	if cached, ok := s.statsCache.Get(statsKey); ok {
		return cached, nil
	}
	snap, err := s.GetSnapshot(ctx, userID, profileID, daysRaw)
	if err != nil {
		return nil, err
	}
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	st := &Stats{
		CellSizeM:            math.Round(NominalCellSizeMeters(54.40)*10) / 10,
		RouteCells:           snap.RouteCells,
		EnclosedCells:        snap.EncloseCells,
		TotalDiscoveredCells: snap.RouteCells + snap.EncloseCells,
		RouteAreaKm2:         round2(snap.RouteKm2),
		EnclosedAreaKm2:      round2(snap.EnclosedKm2),
		TotalAreaKm2:         round2(snap.RouteKm2 + snap.EnclosedKm2),
	}
	s.statsCache.Set(statsKey, st)
	return st, nil
}

// GetSnapshot loads or incrementally updates the discovery grid snapshot.
func (s *Service) GetSnapshot(ctx context.Context, userID, profileID, daysRaw string) (*GridSnapshot, error) {
	if s.pool == nil {
		return &GridSnapshot{}, nil
	}
	daysNorm := normalizeDaysMode(daysRaw)
	if daysNorm == "__none__" {
		return &GridSnapshot{}, nil
	}

	snapKey := fmt.Sprintf("u:%s|snap|%s|%s", userID, profileID, daysNorm)
	if daysNorm != "all" {
		if cached, ok := s.snapCache.Get(snapKey); ok {
			return cached, nil
		}
		return s.buildFilteredDaysSnapshot(ctx, userID, profileID, daysNorm, snapKey)
	}

	sfKey := fmt.Sprintf("u:%s|p:%s", userID, profileID)
	ch := s.scopeSF.DoChan(sfKey, func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
		defer cancel()
		return s.ensureScopeSnapshot(runCtx, userID, profileID, snapKey)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*GridSnapshot), nil
	}
}

func normalizeDaysMode(raw string) string {
	d := strings.TrimSpace(raw)
	switch strings.ToLower(d) {
	case "", "all", "0", "all-history", "__all__":
		return "all"
	case "__none__", "none", "empty", "false":
		return "__none__"
	default:
		return d
	}
}

func (s *Service) ensureScopeSnapshot(ctx context.Context, userID, profileID, snapKey string) (*GridSnapshot, error) {
	roads, err := s.ensureOSMRoads(ctx)
	if err != nil {
		return nil, err
	}

	if profileID != "" {
		fresh, err := s.isProfileGridClean(ctx, profileID, roads.signature)
		if err != nil {
			return nil, err
		}
		if fresh {
			if cached, ok := s.snapCache.Get(snapKey); ok {
				return cached, nil
			}
			snap, err := s.loadScopeChunksFromDB(ctx, "profile_discovery_grid_chunks", "profile_id", profileID)
			if err != nil {
				return nil, err
			}
			s.snapCache.Set(snapKey, snap)
			return snap, nil
		}
		snap, err := s.syncProfileGrid(ctx, profileID, roads)
		if err != nil {
			return nil, err
		}
		s.snapCache.Set(snapKey, snap)
		return snap, nil
	}

	profileIDs, err := s.listUserProfiles(ctx, userID)
	if err != nil {
		return nil, err
	}
	var dirtyProfiles []string
	for _, pID := range profileIDs {
		clean, err := s.isProfileGridClean(ctx, pID, roads.signature)
		if err != nil {
			return nil, err
		}
		if !clean {
			dirtyProfiles = append(dirtyProfiles, pID)
		}
	}

	var userNeedsRebuild bool
	var userOSMSig string
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(needs_full_rebuild, TRUE), COALESCE(osm_signature, '')
		FROM user_discovery_grid_sync
		WHERE user_id = $1::uuid;
	`, userID).Scan(&userNeedsRebuild, &userOSMSig)
	if err != nil {
		userNeedsRebuild = true
	}

	if len(dirtyProfiles) == 0 && !userNeedsRebuild && userOSMSig == roads.signature {
		if cached, ok := s.snapCache.Get(snapKey); ok {
			return cached, nil
		}
		snap, err := s.loadScopeChunksFromDB(ctx, "user_discovery_grid_chunks", "user_id", userID)
		if err != nil {
			return nil, err
		}
		s.snapCache.Set(snapKey, snap)
		return snap, nil
	}

	for _, pID := range dirtyProfiles {
		if _, err := s.syncProfileGrid(ctx, pID, roads); err != nil {
			return nil, err
		}
	}

	snap, err := s.rebuildUserUnionGrid(ctx, userID, roads)
	if err != nil {
		return nil, err
	}
	s.snapCache.Set(snapKey, snap)
	return snap, nil
}

func (s *Service) listUserProfiles(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid ORDER BY created_at ASC;
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) isProfileGridClean(ctx context.Context, profileID, osmSig string) (bool, error) {
	var needsFull bool
	var sig string
	var hasDeltas bool
	err := s.pool.QueryRow(ctx, `
		SELECT
			COALESCE(s.needs_full_rebuild, TRUE),
			COALESCE(s.osm_signature, ''),
			EXISTS(SELECT 1 FROM profile_discovery_grid_deltas d WHERE d.profile_id = $1::uuid)
		FROM profiles p
		LEFT JOIN profile_discovery_grid_sync s ON s.profile_id = p.profile_id
		WHERE p.profile_id = $1::uuid;
	`, profileID).Scan(&needsFull, &sig, &hasDeltas)
	if err != nil {
		if err == pgx.ErrNoRows {
			return true, nil
		}
		return false, err
	}
	return !needsFull && sig == osmSig && !hasDeltas, nil
}

func (s *Service) loadScopeChunksFromDB(ctx context.Context, table, idCol, scopeID string) (*GridSnapshot, error) {
	query := fmt.Sprintf(`
		SELECT chunk_x, chunk_y, route_mask, enclosed_mask, summary_16x16, route_cells, enclosed_cells
		FROM %s
		WHERE %s = $1::uuid;
	`, table, idCol)
	rows, err := s.pool.Query(ctx, query, scopeID)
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
		cc := ChunkCoord{X: cx, Y: cy}
		snap.Chunks[cc] = sc
		cellKm2 := ChunkCellAreaKm2(cy)
		snap.RouteCells += int64(rCnt)
		snap.EncloseCells += int64(eCnt)
		snap.RouteKm2 += float64(rCnt) * cellKm2
		snap.EnclosedKm2 += float64(eCnt) * cellKm2
	}
	return snap, rows.Err()
}

// ValidateProfileOwnership checks that profileID (if non-empty) belongs to userID.
func (s *Service) ValidateProfileOwnership(ctx context.Context, userID, profileID string) (string, int, string) {
	p := strings.TrimSpace(profileID)
	if httpx.IsBlankParam(p) || strings.EqualFold(p, "all") || p == "__all__" {
		return "", 200, ""
	}
	if !httpx.IsValidUUID(p) {
		return "", 400, "Nieprawidłowy identyfikator profilu."
	}
	if s.pool == nil {
		return p, 200, ""
	}
	var owned bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid);
	`, p, userID).Scan(&owned); err != nil {
		return "", 500, "Błąd weryfikacji profilu."
	}
	if !owned {
		return "", 404, "Profil nie został znaleziony."
	}
	return p, 200, ""
}
