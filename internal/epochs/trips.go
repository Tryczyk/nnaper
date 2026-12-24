package epochs

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/apptz"
	"nnaper/internal/auth"
	"nnaper/internal/discovery"
	"nnaper/internal/httpx"
)

const (
	defaultTripGapMinutes = 15
	defaultTripsLimit     = 50
	maxTripsLimit         = 200
)

type TripEpochPoint struct {
	ProfileID   string
	ProfileName string
	Timestamp   time.Time
	Lat         float64
	Lon         float64
	SpeedKMH    float64
}

type TripSummary struct {
	TripID      string     `json:"trip_id"`
	ProfileID   string     `json:"profile_id"`
	ProfileName string     `json:"profile_name,omitempty"`
	Day         string     `json:"day"` // data rozpoczęcia w strefie APP_TIMEZONE
	StartTime   time.Time  `json:"start_time"`
	EndTime     time.Time  `json:"end_time"`
	DurationS   float64    `json:"duration_s"`
	DistanceKM  float64    `json:"distance_km"`
	AvgSpeedKMH float64    `json:"avg_speed_kmh"`
	MaxSpeedKMH float64    `json:"max_speed_kmh"`
	StartCoords [2]float64 `json:"start_coords"` // [lon, lat]
	EndCoords   [2]float64 `json:"end_coords"`   // [lon, lat]
	EpochsCount int        `json:"epochs_count"`
	BBox        [4]float64 `json:"bbox"` // [minLon, minLat, maxLon, maxLat]
}

func tripHaversineKM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthR = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthR * 2.0 * math.Atan2(math.Sqrt(a), math.Sqrt(1.0-a))
}

func round2(v float64) float64 {
	return math.Round(v*100.0) / 100.0
}

func round5(v float64) float64 {
	return math.Round(v*100000.0) / 100000.0
}

// SegmentEpochsIntoTrips splits chronologically sorted GPS epochs into discrete trips
// whenever the profile changes or the time gap between points >= gapThreshold.
func SegmentEpochsIntoTrips(points []TripEpochPoint, gapThreshold time.Duration) []TripSummary {
	if len(points) == 0 {
		return []TripSummary{}
	}
	if gapThreshold <= 0 {
		gapThreshold = defaultTripGapMinutes * time.Minute
	}

	trips := make([]TripSummary, 0)
	var cur *TripSummary
	var lastPt TripEpochPoint

	flushCurrent := func() {
		if cur == nil {
			return
		}
		dur := cur.EndTime.Sub(cur.StartTime).Seconds()
		if dur < 0 {
			dur = 0
		}
		cur.DurationS = math.Round(dur)
		cur.DistanceKM = round2(cur.DistanceKM)
		if dur > 0 {
			cur.AvgSpeedKMH = round2(cur.DistanceKM / (dur / 3600.0))
		} else {
			cur.AvgSpeedKMH = round2(cur.MaxSpeedKMH)
		}
		cur.MaxSpeedKMH = round2(cur.MaxSpeedKMH)
		cur.BBox = [4]float64{round5(cur.BBox[0]), round5(cur.BBox[1]), round5(cur.BBox[2]), round5(cur.BBox[3])}
		cur.StartCoords = [2]float64{round5(cur.StartCoords[0]), round5(cur.StartCoords[1])}
		cur.EndCoords = [2]float64{round5(cur.EndCoords[0]), round5(cur.EndCoords[1])}
		trips = append(trips, *cur)
		cur = nil
	}

	for _, pt := range points {
		startNew := cur == nil ||
			pt.ProfileID != cur.ProfileID ||
			pt.Timestamp.Sub(lastPt.Timestamp) >= gapThreshold

		if startNew {
			flushCurrent()
			cur = &TripSummary{
				TripID:      fmt.Sprintf("%s_%d", pt.ProfileID, pt.Timestamp.UTC().Unix()),
				ProfileID:   pt.ProfileID,
				ProfileName: pt.ProfileName,
				Day:         pt.Timestamp.In(apptz.Location()).Format("2006-01-02"),
				StartTime:   pt.Timestamp.UTC(),
				EndTime:     pt.Timestamp.UTC(),
				MaxSpeedKMH: math.Max(0, pt.SpeedKMH),
				StartCoords: [2]float64{pt.Lon, pt.Lat},
				EndCoords:   [2]float64{pt.Lon, pt.Lat},
				EpochsCount: 1,
				BBox:        [4]float64{pt.Lon, pt.Lat, pt.Lon, pt.Lat},
			}
			lastPt = pt
			continue
		}

		segKM := tripHaversineKM(lastPt.Lat, lastPt.Lon, pt.Lat, pt.Lon)
		if segKM <= 50.0 {
			cur.DistanceKM += segKM
		}
		if pt.Timestamp.After(cur.EndTime) {
			cur.EndTime = pt.Timestamp.UTC()
		}
		if pt.SpeedKMH > cur.MaxSpeedKMH {
			cur.MaxSpeedKMH = pt.SpeedKMH
		}
		cur.EndCoords = [2]float64{pt.Lon, pt.Lat}
		cur.EpochsCount++
		if pt.Lon < cur.BBox[0] {
			cur.BBox[0] = pt.Lon
		}
		if pt.Lat < cur.BBox[1] {
			cur.BBox[1] = pt.Lat
		}
		if pt.Lon > cur.BBox[2] {
			cur.BBox[2] = pt.Lon
		}
		if pt.Lat > cur.BBox[3] {
			cur.BBox[3] = pt.Lat
		}
		lastPt = pt
	}
	flushCurrent()
	return trips
}

func parseFlexibleTripTime(raw string, endOfDay bool) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if d, ok := httpx.ParseDateYYYYMMDD(s); ok {
		loc := apptz.Location()
		start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
		if endOfDay {
			// AddDate, nie 24h: doba zmiany czasu ma 23 lub 25 godzin.
			return start.AddDate(0, 0, 1).Add(-time.Nanosecond).UTC(), true
		}
		return start.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func (s *Service) HandleListTrips(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	q := r.URL.Query()
	profileID := strings.TrimSpace(q.Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	gapMin := defaultTripGapMinutes
	if rawGap := strings.TrimSpace(q.Get("gap_min")); rawGap != "" {
		v, err := strconv.Atoi(rawGap)
		if err != nil || v < 1 || v > 1440 {
			httpx.WriteError(w, http.StatusBadRequest, "Parametr gap_min musi mieścić się w zakresie 1..1440.")
			return
		}
		gapMin = v
	}

	limit := defaultTripsLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v < 1 || v > maxTripsLimit {
			httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("Parametr limit musi mieścić się w zakresie 1..%d.", maxTripsLimit))
			return
		}
		limit = v
	}

	var conds []string
	var args []any
	args = append(args, userID)
	conds = append(conds, "p.user_id = $1::uuid", "e.timestamp IS NOT NULL")

	if profileID != "" {
		args = append(args, profileID)
		conds = append(conds, fmt.Sprintf("e.profile_id = $%d::uuid", len(args)))
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		tFrom, ok := parseFlexibleTripTime(rawFrom, false)
		if !ok {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy parametr from.")
			return
		}
		args = append(args, tFrom)
		conds = append(conds, fmt.Sprintf("e.timestamp >= $%d", len(args)))
	}
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		tTo, ok := parseFlexibleTripTime(rawTo, true)
		if !ok {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy parametr to.")
			return
		}
		args = append(args, tTo)
		conds = append(conds, fmt.Sprintf("e.timestamp <= $%d", len(args)))
	}

	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	trips, total, err := s.newestTrips(ctx, strings.Join(conds, " AND "), args, time.Duration(gapMin)*time.Minute, limit)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu dziennika podróży.", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"trips": trips,
		"total": total,
	})
}

// newestTrips finds trip boundaries in the database and loads only the points of the newest trips.
func (s *Service) newestTrips(ctx context.Context, where string, args []any, gap time.Duration, limit int) ([]TripSummary, int, error) {
	n := len(args)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		WITH pts AS (
			SELECT e.profile_id, e.timestamp AS ts, LAG(e.timestamp) OVER (PARTITION BY e.profile_id ORDER BY e.timestamp) AS prev
			FROM epochs e
			JOIN profiles p ON p.profile_id = e.profile_id
			WHERE %s
		), starts AS (
			SELECT profile_id, ts, LEAD(ts) OVER (PARTITION BY profile_id ORDER BY ts) AS next_ts
			FROM pts
			WHERE prev IS NULL OR ts - prev >= $%d::interval
		)
		SELECT profile_id::text, ts, next_ts, count(*) OVER ()
		FROM starts
		ORDER BY ts DESC, profile_id
		LIMIT $%d
	`, where, n+1, n+2), append(append([]any{}, args...), gap, limit)...)
	if err != nil {
		return nil, 0, err
	}
	var (
		total    int
		profiles []string
		from     []time.Time
		until    []*time.Time
	)
	var profileID string
	var start time.Time
	var next *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&profileID, &start, &next, &total}, func() error {
		profiles, from, until = append(profiles, profileID), append(from, start), append(until, next)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	if len(profiles) == 0 {
		return []TripSummary{}, 0, nil
	}

	rows, err = s.pool.Query(ctx, fmt.Sprintf(`
		SELECT e.profile_id::text, p.name, e.timestamp,
		       ST_Y(COALESCE(e.geom_snapped, e.geom)),
		       ST_X(COALESCE(e.geom_snapped, e.geom)),
		       COALESCE(e.speed_kmh, 0)
		FROM unnest($%d::uuid[], $%d::timestamptz[], $%d::timestamptz[]) AS t(profile_id, since, until)
		JOIN epochs e ON e.profile_id = t.profile_id AND e.timestamp >= t.since AND e.timestamp < COALESCE(t.until, 'infinity')
		JOIN profiles p ON p.profile_id = e.profile_id
		WHERE %s
		ORDER BY e.profile_id, e.timestamp
	`, n+1, n+2, n+3, where), append(append([]any{}, args...), profiles, from, until)...)
	if err != nil {
		return nil, 0, err
	}
	pts := make([]TripEpochPoint, 0, 1024)
	var pt TripEpochPoint
	if _, err := pgx.ForEachRow(rows, []any{&pt.ProfileID, &pt.ProfileName, &pt.Timestamp, &pt.Lat, &pt.Lon, &pt.SpeedKMH}, func() error {
		if isFiniteCoord(pt.Lat, pt.Lon) {
			pts = append(pts, pt)
		}
		return nil
	}); err != nil {
		return nil, 0, err
	}
	trips := SegmentEpochsIntoTrips(pts, gap)
	slices.SortStableFunc(trips, func(a, b TripSummary) int { return b.StartTime.Compare(a.StartTime) })
	return trips, total, nil
}

type DeleteTripPayload struct {
	ProfileID string `json:"profile_id"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
}

func (s *Service) HandleDeleteTrip(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	var payload DeleteTripPayload
	if r.Body != nil && r.ContentLength != 0 {
		if err := httpx.DecodeJSON(w, r, &payload, 32<<10); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
			return
		}
	}
	if payload.ProfileID == "" {
		payload.ProfileID = strings.TrimSpace(r.URL.Query().Get("profile_id"))
	}
	if payload.StartTime == "" {
		payload.StartTime = strings.TrimSpace(r.URL.Query().Get("start_time"))
	}
	if payload.EndTime == "" {
		payload.EndTime = strings.TrimSpace(r.URL.Query().Get("end_time"))
	}

	if !httpx.IsValidUUID(payload.ProfileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany prawidłowy profile_id.")
		return
	}
	tStart, err1 := time.Parse(time.RFC3339Nano, payload.StartTime)
	tEnd, err2 := time.Parse(time.RFC3339Nano, payload.EndTime)
	if err1 != nil || err2 != nil || tEnd.Before(tStart) {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany prawidłowy przedział czasu start_time..end_time (RFC3339).")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	tag, err := s.pool.Exec(ctx, `
		DELETE FROM epochs e
		USING profiles p
		WHERE e.profile_id = p.profile_id
		  AND p.user_id = $1::uuid
		  AND e.profile_id = $2::uuid
		  AND e.timestamp >= $3
		  AND e.timestamp <= $4
	`, userID, payload.ProfileID, tStart.UTC(), tEnd.UTC())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania przejazdu.", err)
		return
	}

	if tag.RowsAffected() > 0 {
		s.invalidateCaches(userID)
		_, _ = s.pool.Exec(ctx, `UPDATE profiles SET epochs_count = (SELECT count(*) FROM epochs WHERE profile_id = $1::uuid), stats_updated_at = NULL WHERE profile_id = $1::uuid`, payload.ProfileID)
		_ = discovery.MarkProfileCoverageDirty(ctx, s.pool, payload.ProfileID)
		_ = discovery.MarkUserCoverageDirty(ctx, s.pool, userID)
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"deleted_count": tag.RowsAffected(),
	})
}
