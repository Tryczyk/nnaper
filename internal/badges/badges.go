// Package badges turns the driving history of an account into badges and streaks.
// Nothing is stored: every value is computed from tracks and road coverage.
package badges

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/apptz"
	"nnaper/internal/auth"
	"nnaper/internal/cache"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
	"nnaper/internal/osm"
)

type Service struct {
	pool  *pgxpool.Pool
	cache *cache.LRU[Response]
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{
		pool: pool,
		cache: cache.NewLRU[Response](128, 4<<20, 2*time.Minute, func(_ Response) int64 {
			return 2048
		}),
	}
}

// Badge is one ladder of thresholds. Goal is the next threshold, nil once all are reached.
type Badge struct {
	Key     string    `json:"key"`
	Value   float64   `json:"value"`
	Goal    *float64  `json:"goal"`
	Reached []float64 `json:"reached"`
}

type Region struct {
	Name    string `json:"name"`
	Visited int    `json:"visited"`
	Total   int    `json:"total"`
}

type Streak struct {
	Current int    `json:"current"` // seria trwa, jeśli ostatni jej dzień to dziś albo wczoraj
	Longest int    `json:"longest"`
	Until   string `json:"longest_until,omitempty"` // ostatni dzień najdłuższej serii
}

type Response struct {
	Badges         []Badge  `json:"badges"`
	DriveStreak    Streak   `json:"drive_streak"`
	NewRoadsStreak Streak   `json:"new_roads_streak"`
	Regions        []Region `json:"regions"`         // powiaty odwiedzone w kolejnych województwach
	MapIndexing    bool     `json:"map_indexing"`    // trwa przeliczanie granic: brak danych o gminach i powiatach
	HasAdminUnits  bool     `json:"has_admin_units"` // false, gdy mapa nie ma granic administracyjnych
}

var ladders = map[string][]float64{
	"distance_km":     {100, 1000, 5000, 10000, 25000, 40075, 100000, 384400},
	"best_day_km":     {100, 300, 500, 800, 1000},
	"roads_km":        {100, 500, 1000, 2500, 5000, 10000, 25000},
	"communes":        {10, 25, 50, 100, 250, 500, 1000, 2000},
	"counties":        {5, 10, 25, 50, 100, 200, 300},
	"voivodeships":    {2, 4, 8, 12, 16},
	"drive_streak":    {3, 7, 14, 30, 100, 365},
	"new_road_streak": {3, 7, 14, 30, 100},
}

func newBadge(key string, value float64) Badge {
	b := Badge{Key: key, Value: value, Reached: []float64{}}
	for _, step := range ladders[key] {
		if value < step {
			b.Goal = &step
			break
		}
		b.Reached = append(b.Reached, step)
	}
	return b
}

// day is one calendar day with driving, in the application time zone.
type day struct {
	Date  time.Time
	KM    float64
	NewKM float64
}

const (
	minDriveKM = 1.0 // krótsze ślady to zwykle dryf GPS na postoju
	minNewKM   = 0.5
)

// streak finds runs of consecutive days accepted by ok. Days must be sorted by date.
func streak(days []day, today time.Time, ok func(day) bool) Streak {
	var out Streak
	run := 0
	var last time.Time
	for _, d := range days {
		if !ok(d) {
			continue
		}
		if run > 0 && d.Date.Equal(last.AddDate(0, 0, 1)) {
			run++
		} else {
			run = 1
		}
		last = d.Date
		if run > out.Longest {
			out.Longest, out.Until = run, d.Date.Format(time.DateOnly)
		}
	}
	if run > 0 && !last.Before(today.AddDate(0, 0, -1)) {
		out.Current = run
	}
	return out
}

// Ta sama zasada nowych dróg co w podsumowaniu miesiąca: ruch przez komórkę ok. 100 m
// w ciągu 2 minut od pierwszej wizyty na koncie.
const daysSQL = `
	WITH pts AS MATERIALIZED (
		SELECT e.profile_id, e.timestamp AS ts, g.pt,
		       floor(ST_Y(g.pt) * 1113.2)::int AS cy,
		       floor(ST_X(g.pt) * 1113.2 * cos(radians(round(ST_Y(g.pt)))))::int AS cx
		FROM epochs e
		JOIN profiles p ON p.profile_id = e.profile_id AND p.user_id = $1::uuid
		CROSS JOIN LATERAL (SELECT COALESCE(e.geom_snapped, e.geom) AS pt) g
	), first_visit AS (
		SELECT cy, cx, MIN(ts) AS first_ts FROM pts GROUP BY cy, cx
	), seg AS (
		SELECT ts, cy, cx, ts - LAG(ts) OVER w < INTERVAL '15 minutes' AS joined,
		       ST_DistanceSphere(LAG(pt) OVER w, pt) AS m
		FROM pts
		WINDOW w AS (PARTITION BY profile_id ORDER BY ts)
	)
	SELECT (s.ts AT TIME ZONE nnaper_tz())::date AS d, SUM(s.m) / 1000.0,
	       COALESCE(SUM(s.m) FILTER (WHERE s.ts - f.first_ts <= INTERVAL '2 minutes'), 0) / 1000.0
	FROM seg s
	JOIN first_visit f USING (cy, cx)
	WHERE s.joined AND s.m <= 50000
	GROUP BY d
	ORDER BY d`

const unitsSQL = `
	WITH cov AS (
		SELECT a.commune_id, a.county_id, a.voivodeship_id, SUM(c.covered_m) AS m
		FROM user_road_coverage c
		JOIN osm_road_edge_admin a USING (edge_id)
		WHERE c.user_id = $1::uuid AND c.covered_m > 0
		GROUP BY 1, 2, 3
	), visited AS (
		SELECT commune_id AS id FROM cov UNION SELECT county_id FROM cov UNION SELECT voivodeship_id FROM cov
	)
	SELECT COUNT(*) FILTER (WHERE u.level_order = 6), COUNT(*) FILTER (WHERE u.level_order = 5), COUNT(*) FILTER (WHERE u.level_order = 4),
	       (SELECT COALESCE(SUM(covered_m), 0) / 1000.0 FROM user_road_coverage WHERE user_id = $1::uuid),
	       EXISTS (SELECT 1 FROM osm_admin_units WHERE level_order = 6 AND NOT is_synthetic)
	FROM visited v
	JOIN osm_admin_units u ON u.unit_id = v.id AND NOT u.is_synthetic`

const regionsSQL = `
	WITH visited AS (
		SELECT DISTINCT a.county_id AS id
		FROM user_road_coverage c
		JOIN osm_road_edge_admin a USING (edge_id)
		WHERE c.user_id = $1::uuid AND c.covered_m > 0
	)
	SELECT v.name, COUNT(x.id)::int, COUNT(*)::int
	FROM osm_admin_units k
	JOIN osm_admin_units v ON v.unit_id = COALESCE(k.voivodeship_id, k.parent_id) AND v.level_order = 4 AND NOT v.is_synthetic
	LEFT JOIN visited x ON x.id = k.unit_id
	WHERE k.level_order = 5 AND NOT k.is_synthetic AND k.total_length_m > 0
	GROUP BY v.unit_id, v.name
	HAVING COUNT(x.id) > 0
	ORDER BY COUNT(x.id)::float8 / COUNT(*) DESC, COUNT(x.id) DESC, v.name`

// HandleBadges returns badges and streaks of the whole account, all profiles together.
func (s *Service) HandleBadges(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}
	fail := func(err error) {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania odznak.", err)
	}

	mapIndexing := osm.IsBoundariesIndexing()
	var epochCount int64
	var latestEpochTS string
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(MAX(e.timestamp)::text, '')
		FROM epochs e
		JOIN profiles p ON p.profile_id = e.profile_id
		WHERE p.user_id = $1::uuid`, userID).Scan(&epochCount, &latestEpochTS); err != nil {
		fail(err)
		return
	}
	cacheKey := fmt.Sprintf("%s|%d|%s|%v", userID, epochCount, latestEpochTS, mapIndexing)
	if s.cache != nil {
		if cached, ok := s.cache.Get(cacheKey); ok {
			httpx.WriteJSON(w, http.StatusOK, cached)
			return
		}
	}

	rows, err := s.pool.Query(ctx, daysSQL, userID)
	if err != nil {
		fail(err)
		return
	}
	days, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (day, error) {
		var d day
		err := row.Scan(&d.Date, &d.KM, &d.NewKM)
		return d, err
	})
	if err != nil {
		fail(err)
		return
	}
	var totalKM, bestDay float64
	for _, d := range days {
		totalKM += d.KM
		bestDay = max(bestDay, d.KM)
	}
	y, m, dd := time.Now().In(apptz.Location()).Date()
	today := time.Date(y, m, dd, 0, 0, 0, 0, time.UTC) // daty z bazy też są w UTC
	resp := Response{
		DriveStreak:    streak(days, today, func(d day) bool { return d.KM >= minDriveKM }),
		NewRoadsStreak: streak(days, today, func(d day) bool { return d.NewKM >= minNewKM }),
		Regions:        []Region{},
		MapIndexing:    osm.IsBoundariesIndexing(),
	}
	resp.Badges = []Badge{newBadge("distance_km", totalKM), newBadge("best_day_km", bestDay)}

	if !resp.MapIndexing {
		if err := discovery.EnsureUserCoverageFresh(ctx, s.pool, userID, ""); err != nil {
			fail(err)
			return
		}
		var communes, counties, voivodeships int
		var roadsKM float64
		if err := s.pool.QueryRow(ctx, unitsSQL, userID).Scan(&communes, &counties, &voivodeships, &roadsKM, &resp.HasAdminUnits); err != nil {
			fail(err)
			return
		}
		resp.Badges = append(resp.Badges, newBadge("roads_km", roadsKM))
		if resp.HasAdminUnits {
			resp.Badges = append(resp.Badges, newBadge("communes", float64(communes)), newBadge("counties", float64(counties)), newBadge("voivodeships", float64(voivodeships)))
		}
		rows, err := s.pool.Query(ctx, regionsSQL, userID)
		if err != nil {
			fail(err)
			return
		}
		regions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Region])
		if err != nil {
			fail(err)
			return
		}
		resp.Regions = append(resp.Regions, regions...)
	}
	resp.Badges = append(resp.Badges,
		newBadge("drive_streak", float64(resp.DriveStreak.Longest)), newBadge("new_road_streak", float64(resp.NewRoadsStreak.Longest)))
	if s.cache != nil {
		s.cache.Set(cacheKey, resp)
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}
