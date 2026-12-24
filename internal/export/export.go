package export

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

const (
	maxExportPoints = 500000
	maxDaysInFilter = 366
)

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

type scopeFilter struct {
	whereClauses []string
	params       []any
}

func buildScopeFilter(
	scope, day string,
	year, month int,
	days string,
	userID, profileID string,
) (scopeFilter, error) {
	var whereClauses []string
	var params []any
	nextArg := 1

	if userID == "" {
		whereClauses = append(whereClauses, "FALSE")
		return scopeFilter{whereClauses: whereClauses}, nil
	}

	if !httpx.IsBlankParam(profileID) {
		if !httpx.IsValidUUID(profileID) {
			return scopeFilter{}, fmt.Errorf("nieprawidłowy identyfikator profilu")
		}
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1))
		params = append(params, profileID, userID)
		nextArg += 2
	} else {
		whereClauses = append(whereClauses, fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg))
		params = append(params, userID)
		nextArg++
	}

	switch scope {
	case "day":
		if day != "" {
			dayStr := strings.TrimSpace(day)
			if dayStr == "None" || dayStr == "null" {
				whereClauses = append(whereClauses, "e.timestamp IS NULL")
			} else {
				if _, ok := httpx.ParseDateYYYYMMDD(dayStr); !ok {
					return scopeFilter{}, fmt.Errorf("nieprawidłowa data dnia (wymagany format YYYY-MM-DD)")
				}
				whereClauses = append(whereClauses, fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg))
				params = append(params, dayStr)
				nextArg++
			}
		}
	case "month":
		if year < 1970 || year > 2100 || month < 1 || month > 12 {
			return scopeFilter{}, fmt.Errorf("nieprawidłowy rok lub miesiąc")
		}
		startDate := fmt.Sprintf("%04d-%02d-01", year, month)
		whereClauses = append(whereClauses, fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 month')::date)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg))
		params = append(params, startDate)
		nextArg++
	case "year":
		if year < 1970 || year > 2100 {
			return scopeFilter{}, fmt.Errorf("nieprawidłowy rok")
		}
		startDate := fmt.Sprintf("%04d-01-01", year)
		whereClauses = append(whereClauses, fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < ((($%d::date + INTERVAL '1 year')::date)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg))
		params = append(params, startDate)
		nextArg++
	case "days", "custom", "active":
		if strings.TrimSpace(days) == "" {
			whereClauses = append(whereClauses, "FALSE")
			break
		}
		rawDays := strings.Split(days, ",")
		if len(rawDays) > maxDaysInFilter {
			return scopeFilter{}, fmt.Errorf("zbyt wiele dni w filtrze (maks. %d)", maxDaysInFilter)
		}
		var validDates []string
		hasNull := false
		for _, d := range rawDays {
			trimmed := strings.TrimSpace(d)
			if trimmed == "" {
				continue
			}
			if trimmed == "None" || trimmed == "null" {
				hasNull = true
				continue
			}
			if _, ok := httpx.ParseDateYYYYMMDD(trimmed); !ok {
				return scopeFilter{}, fmt.Errorf("nieprawidłowa data w filtrze dni")
			}
			validDates = append(validDates, trimmed)
		}
		var conds []string
		if len(validDates) > 0 {
			conds = append(conds, fmt.Sprintf("(e.timestamp AT TIME ZONE nnaper_tz())::date = ANY($%d::date[])", nextArg))
			params = append(params, validDates)
			nextArg++
		}
		if hasNull {
			conds = append(conds, "e.timestamp IS NULL")
		}
		if len(conds) > 0 {
			whereClauses = append(whereClauses, fmt.Sprintf("(%s)", strings.Join(conds, " OR ")))
		} else {
			whereClauses = append(whereClauses, "FALSE")
		}
	case "all":
		// No additional time constraint.
	default:
		if day != "" {
			dayStr := strings.TrimSpace(day)
			if dayStr == "None" || dayStr == "null" {
				whereClauses = append(whereClauses, "e.timestamp IS NULL")
			} else {
				if _, ok := httpx.ParseDateYYYYMMDD(dayStr); !ok {
					return scopeFilter{}, fmt.Errorf("nieprawidłowa data dnia")
				}
				whereClauses = append(whereClauses, fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg))
				params = append(params, dayStr)
				nextArg++
			}
		}
	}

	return scopeFilter{
		whereClauses: whereClauses,
		params:       params,
	}, nil
}

// exportStep returns the thinning step ("every n-th point") that fits the whole period within limit points,
// so that a long period is thinned evenly instead of losing its end.
func exportStep(total int64, requested, limit int) int {
	needed := int((total + int64(limit) - 1) / int64(limit))
	return max(1, requested, needed)
}

type exportDataPoint struct {
	EpochID   string   `json:"epoch_id"`
	Timestamp *string  `json:"timestamp"`
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	Altitude  *float64 `json:"altitude"`
	SpeedKmh  float64  `json:"speed_kmh"`
	GX        *float64 `json:"g_x"`
	GY        *float64 `json:"g_y"`
	GZ        *float64 `json:"g_z"`
}

func (s *Service) HandleExportData(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	query := r.URL.Query()
	scope := strings.TrimSpace(query.Get("scope"))
	if scope == "" {
		scope = "day"
	}
	day := query.Get("day")
	year, _ := strconv.Atoi(query.Get("year"))
	month, _ := strconv.Atoi(query.Get("month"))
	days := query.Get("days")
	downsample, _ := strconv.Atoi(query.Get("downsample"))
	if downsample < 1 {
		downsample = 1
	} else if downsample > 1000 {
		downsample = 1000
	}
	snapped := query.Get("snapped") == "true"
	profileID := strings.TrimSpace(query.Get("profile_id"))

	sf, err := buildScopeFilter(scope, day, year, month, days, userID, profileID)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	whereSQL := "WHERE " + strings.Join(sf.whereClauses, " AND ")

	var total int64
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM epochs e "+whereSQL, sf.params...).Scan(&total); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania danych trasy.", err)
		return
	}
	downsample = exportStep(total, downsample, maxExportPoints)
	activeGeom := "e.geom"
	if snapped {
		activeGeom = "COALESCE(e.geom_snapped, e.geom)"
	}

	var sqlQuery string
	if downsample > 1 {
		sqlQuery = fmt.Sprintf(`
			WITH numbered AS (
				SELECT
					e.epoch_id::text AS epoch_id,
					to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS timestamp,
					round(ST_Y(%s)::numeric, 6)::double precision AS lat,
					round(ST_X(%s)::numeric, 6)::double precision AS lon,
					e.altitude_m::double precision AS altitude,
					COALESCE(e.speed_kmh, 0)::double precision AS speed_kmh,
					e.g_x::double precision AS g_x,
					e.g_y::double precision AS g_y,
					e.g_z::double precision AS g_z,
					ROW_NUMBER() OVER (ORDER BY e.timestamp ASC NULLS LAST, e.epoch_id ASC) AS rn
				FROM epochs e
				%s
			)
			SELECT epoch_id, timestamp, lat, lon, altitude, speed_kmh, g_x, g_y, g_z
			FROM numbered
			WHERE (rn - 1) %% %d = 0
			ORDER BY rn ASC
			LIMIT %d;
		`, activeGeom, activeGeom, whereSQL, downsample, maxExportPoints)
	} else {
		sqlQuery = fmt.Sprintf(`
			SELECT
				e.epoch_id::text AS epoch_id,
				to_char(e.timestamp AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS timestamp,
				round(ST_Y(%s)::numeric, 6)::double precision AS lat,
				round(ST_X(%s)::numeric, 6)::double precision AS lon,
				e.altitude_m::double precision AS altitude,
				COALESCE(e.speed_kmh, 0)::double precision AS speed_kmh,
				e.g_x::double precision AS g_x,
				e.g_y::double precision AS g_y,
				e.g_z::double precision AS g_z
			FROM epochs e
			%s
			ORDER BY e.timestamp ASC NULLS LAST, e.epoch_id ASC
			LIMIT %d;
		`, activeGeom, activeGeom, whereSQL, maxExportPoints)
	}

	rows, err := s.pool.Query(ctx, sqlQuery, sf.params...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania danych trasy.", err)
		return
	}
	defer rows.Close()

	w.Header().Set("X-Export-Total", strconv.FormatInt(total, 10))
	w.Header().Set("X-Export-Step", strconv.Itoa(downsample))

	// Stream JSON array row-by-row to prevent Postgres json_agg & Go RAM amplification OOM.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)

	bw := bufio.NewWriterSize(w, 64*1024)
	_, _ = bw.WriteString("[")
	first := true
	for rows.Next() {
		var p exportDataPoint
		if err := rows.Scan(&p.EpochID, &p.Timestamp, &p.Lat, &p.Lon, &p.Altitude, &p.SpeedKmh, &p.GX, &p.GY, &p.GZ); err != nil {
			httpx.AbortStream("eksport punktów", err)
		}
		if !first {
			_ = bw.WriteByte(',')
		}
		first = false
		b, err := json.Marshal(p)
		if err != nil {
			httpx.AbortStream("eksport punktów", err)
		}
		_, _ = bw.Write(b)
	}
	if err := rows.Err(); err != nil {
		httpx.AbortStream("eksport punktów", err)
	}
	_, _ = bw.WriteString("]")
	_ = bw.Flush()
}
