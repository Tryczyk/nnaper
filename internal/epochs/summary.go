package epochs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/apptz"
	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

// summaryTrip is one trip (same split rules as SegmentEpochsIntoTrips) reduced to what a summary needs.
type summaryTrip struct {
	ProfileID   string    `json:"profile_id"`
	ProfileName string    `json:"profile_name"`
	StartTime   time.Time `json:"start_time"`
	EndTime     time.Time `json:"end_time"`
	DistanceKM  float64   `json:"distance_km"`
	NewKM       float64   `json:"new_roads_km"`
	MaxSpeedKMH float64   `json:"max_speed_kmh"`
}

type summaryTotals struct {
	Trips       int     `json:"trips"`
	DistanceKM  float64 `json:"distance_km"`
	NewKM       float64 `json:"new_roads_km"`
	DurationS   float64 `json:"duration_s"`
	ActiveDays  int     `json:"active_days"`
	MaxSpeedKMH float64 `json:"max_speed_kmh"`
}

type summaryBucket struct {
	Start      string  `json:"start"` // pierwszy dzień słupka: dzień miesiąca albo początek miesiąca
	DistanceKM float64 `json:"distance_km"`
	NewKM      float64 `json:"new_roads_km"`
}

type periodSummary struct {
	Period      string          `json:"period"`
	From        string          `json:"from"`
	To          string          `json:"to"` // ostatni dzień okresu
	Partial     bool            `json:"partial"`
	Current     summaryTotals   `json:"current"`
	Previous    summaryTotals   `json:"previous"`
	LongestTrip *summaryTrip    `json:"longest_trip"`
	Buckets     []summaryBucket `json:"buckets"`
}

// summaryRange returns [prevStart, start, end) of the period containing day, in the application time zone.
func summaryRange(period string, day time.Time) (prevStart, start, end time.Time) {
	loc := apptz.Location()
	if period == "year" {
		start = time.Date(day.Year(), 1, 1, 0, 0, 0, 0, loc)
		return start.AddDate(-1, 0, 0), start, start.AddDate(1, 0, 0)
	}
	start = time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, loc)
	return start.AddDate(0, -1, 0), start, start.AddDate(0, 1, 0)
}

// buildSummary aggregates trips. A period still in progress is compared with the same part of the previous one.
func buildSummary(period string, prevStart, start, end, now time.Time, trips []summaryTrip) periodSummary {
	loc := apptz.Location()
	out := periodSummary{
		Period:  period,
		From:    start.Format(time.DateOnly),
		To:      end.AddDate(0, 0, -1).Format(time.DateOnly),
		Partial: now.After(start) && now.Before(end),
	}
	prevEnd := start
	if out.Partial {
		if t := prevStart.Add(now.Sub(start)); t.Before(prevEnd) {
			prevEnd = t
		}
	}

	bucketOf := func(t time.Time) string { return t.Format(time.DateOnly) }
	step := func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }
	if period == "year" {
		bucketOf = func(t time.Time) string { return t.Format("2006-01") + "-01" }
		step = func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }
	}
	index := make(map[string]int)
	for t := start; t.Before(end); t = step(t) {
		key := bucketOf(t)
		index[key] = len(out.Buckets)
		out.Buckets = append(out.Buckets, summaryBucket{Start: key})
	}

	days := map[*summaryTotals]map[string]struct{}{&out.Current: {}, &out.Previous: {}}
	for i := range trips {
		t := &trips[i]
		var totals *summaryTotals
		local := t.StartTime.In(loc)
		switch {
		case !t.StartTime.Before(start) && t.StartTime.Before(end):
			totals = &out.Current
			if out.LongestTrip == nil || t.DistanceKM > out.LongestTrip.DistanceKM {
				out.LongestTrip = t
			}
			b := &out.Buckets[index[bucketOf(local)]]
			b.DistanceKM += t.DistanceKM
			b.NewKM += t.NewKM
		case !t.StartTime.Before(prevStart) && t.StartTime.Before(prevEnd):
			totals = &out.Previous
		default:
			continue
		}
		totals.Trips++
		totals.DistanceKM += t.DistanceKM
		totals.NewKM += t.NewKM
		totals.DurationS += t.EndTime.Sub(t.StartTime).Seconds()
		totals.MaxSpeedKMH = max(totals.MaxSpeedKMH, t.MaxSpeedKMH)
		days[totals][local.Format(time.DateOnly)] = struct{}{}
	}
	for totals, set := range days {
		totals.ActiveDays = len(set)
		totals.DistanceKM = round2(totals.DistanceKM)
		totals.NewKM = round2(totals.NewKM)
	}
	for i := range out.Buckets {
		out.Buckets[i].DistanceKM = round2(out.Buckets[i].DistanceKM)
		out.Buckets[i].NewKM = round2(out.Buckets[i].NewKM)
	}
	if out.LongestTrip != nil {
		out.LongestTrip.DistanceKM = round2(out.LongestTrip.DistanceKM)
		out.LongestTrip.NewKM = round2(out.LongestTrip.NewKM)
	}
	return out
}

// New roads: movement through ~100 m cells during the first two minutes since the cell was ever visited
// (in the selected scope), so the way back along the same road is not counted again.
const summaryTripsSQL = `
	WITH scope AS (
		SELECT profile_id, name FROM profiles
		WHERE user_id = $1::uuid AND ($2 = '' OR profile_id::text = $2)
	), pts AS MATERIALIZED (
		SELECT e.profile_id, e.timestamp AS ts, COALESCE(e.speed_kmh, 0) AS speed, g.pt,
		       floor(ST_Y(g.pt) * 1113.2)::int AS cy,
		       floor(ST_X(g.pt) * 1113.2 * cos(radians(round(ST_Y(g.pt)))))::int AS cx
		FROM epochs e
		JOIN scope USING (profile_id)
		CROSS JOIN LATERAL (SELECT COALESCE(e.geom_snapped, e.geom) AS pt) g
		WHERE e.timestamp < $4
	), first_visit AS (
		SELECT cy, cx, MIN(ts) AS first_ts FROM pts GROUP BY cy, cx
	), seg AS (
		SELECT profile_id, ts, speed, cy, cx,
		       ts - LAG(ts) OVER w < INTERVAL '15 minutes' AS joined,
		       ST_DistanceSphere(LAG(pt) OVER w, pt) AS m
		FROM pts
		WHERE ts >= $3
		WINDOW w AS (PARTITION BY profile_id ORDER BY ts)
	), numbered AS (
		SELECT profile_id, ts, speed, cy, cx,
		       COUNT(*) FILTER (WHERE joined IS NOT TRUE) OVER (PARTITION BY profile_id ORDER BY ts) AS trip,
		       CASE WHEN joined AND m <= 50000 THEN m / 1000.0 ELSE 0 END AS km
		FROM seg
	)
	SELECT n.profile_id::text, MIN(s.name), MIN(n.ts), MAX(n.ts), SUM(n.km),
	       COALESCE(SUM(n.km) FILTER (WHERE n.ts - f.first_ts <= INTERVAL '2 minutes'), 0), MAX(n.speed)::float8
	FROM numbered n
	JOIN first_visit f USING (cy, cx)
	JOIN scope s USING (profile_id)
	GROUP BY n.profile_id, n.trip
	ORDER BY MIN(n.ts)`

// HandleSummary returns a month or year in numbers, compared with the previous one.
func (s *Service) HandleSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}
	q := r.URL.Query()
	period := q.Get("period")
	if period == "" {
		period = "month"
	}
	if period != "month" && period != "year" {
		httpx.WriteError(w, http.StatusBadRequest, "Parametr period musi mieć wartość month albo year.")
		return
	}
	now := time.Now()
	day := now.In(apptz.Location())
	if raw := strings.TrimSpace(q.Get("date")); raw != "" {
		d, ok := httpx.ParseDateYYYYMMDD(raw)
		if !ok {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy parametr date.")
			return
		}
		day = d
	}
	profileID := strings.TrimSpace(q.Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	prevStart, start, end := summaryRange(period, day)
	profileNorm := strings.ToLower(profileID)
	var epochCount int64
	var latestEpochTS string
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(MAX(e.timestamp)::text, '')
		FROM epochs e
		JOIN profiles p ON p.profile_id = e.profile_id
		WHERE p.user_id = $1::uuid AND ($2 = '' OR p.profile_id::text = $2)`,
		userID, profileNorm).Scan(&epochCount, &latestEpochTS); err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania podsumowania.", err)
		return
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%d|%s", userID, profileNorm, period, start.Format(time.DateOnly), epochCount, latestEpochTS)
	if s.summaryCache != nil {
		if cached, ok := s.summaryCache.Get(cacheKey); ok {
			httpx.WriteJSON(w, http.StatusOK, cached)
			return
		}
	}

	rows, err := s.pool.Query(ctx, summaryTripsSQL, userID, profileNorm, prevStart, end)
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania podsumowania.", err)
		return
	}
	trips, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (summaryTrip, error) {
		var t summaryTrip
		err := row.Scan(&t.ProfileID, &t.ProfileName, &t.StartTime, &t.EndTime, &t.DistanceKM, &t.NewKM, &t.MaxSpeedKMH)
		return t, err
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania podsumowania.", err)
		return
	}
	out := buildSummary(period, prevStart, start, end, now, trips)
	if s.summaryCache != nil {
		s.summaryCache.Set(cacheKey, out)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
