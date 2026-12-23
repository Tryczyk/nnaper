package dates

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/auth"
	"nnaper/internal/httpx"
)

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

func (s *Service) HandleDatesTree(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		// Tryb gościa: brak dostępu do prywatnych śladów użytkowników.
		httpx.WriteJSON(w, http.StatusOK, map[string]any{})
		return
	}

	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	var profileIDs []string
	if profileID != "" {
		var owns bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid)`, profileID, userID).Scan(&owns); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji profilu.", err)
			return
		}
		if !owns {
			httpx.WriteJSON(w, http.StatusOK, map[string]any{})
			return
		}
		profileIDs = []string{profileID}
	} else {
		pRows, pErr := s.pool.Query(ctx, `SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid`, userID)
		if pErr != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profili.", pErr)
			return
		}
		for pRows.Next() {
			var pid string
			if err := pRows.Scan(&pid); err != nil {
				pRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu profili.", err)
				return
			}
			if pid != "" {
				profileIDs = append(profileIDs, pid)
			}
		}
		if err := pRows.Err(); err != nil {
			pRows.Close()
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji profili.", err)
			return
		}
		pRows.Close()
	}

	tree := make(map[string]map[string][]string)
	seen := make(map[string]struct{})
	hasNullDate := false

	const looseScanQuery = `
		WITH RECURSIVE days AS (
			(SELECT (e.timestamp AT TIME ZONE nnaper_tz())::date AS d
			 FROM epochs e
			 WHERE e.profile_id = $1::uuid AND e.timestamp IS NOT NULL
			 ORDER BY e.timestamp DESC NULLS LAST
			 LIMIT 1)
			UNION ALL
			SELECT (
				SELECT (e.timestamp AT TIME ZONE nnaper_tz())::date
				FROM epochs e
				WHERE e.profile_id = $1::uuid
				  AND e.timestamp < (days.d::timestamp AT TIME ZONE nnaper_tz())
				ORDER BY e.timestamp DESC NULLS LAST
				LIMIT 1
			)
			FROM days
			WHERE days.d IS NOT NULL
		)
		SELECT EXTRACT(YEAR FROM d)::int AS y, EXTRACT(MONTH FROM d)::int AS m, EXTRACT(DAY FROM d)::int AS day
		FROM days
		WHERE d IS NOT NULL
		ORDER BY d DESC;
	`

	for _, pid := range profileIDs {
		rows, err := s.pool.Query(ctx, looseScanQuery, pid)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania drzewa dat.", err)
			return
		}
		for rows.Next() {
			var y, m, d int
			if err := rows.Scan(&y, &m, &d); err != nil {
				rows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu daty.", err)
				return
			}
			yStr := fmt.Sprintf("%04d", y)
			mStr := fmt.Sprintf("%02d", m)
			dStr := fmt.Sprintf("%02d", d)
			key := yStr + "-" + mStr + "-" + dStr
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if tree[yStr] == nil {
				tree[yStr] = make(map[string][]string)
			}
			tree[yStr][mStr] = append(tree[yStr][mStr], dStr)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji drzewa dat.", err)
			return
		}
		rows.Close()

		if !hasNullDate {
			var nullExists bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM epochs WHERE profile_id = $1::uuid AND timestamp IS NULL)`, pid).Scan(&nullExists); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania epok bez daty.", err)
				return
			}
			if nullExists {
				hasNullDate = true
			}
		}
	}

	// Ensure deterministic descending day order across multiple profiles.
	for _, months := range tree {
		for m, days := range months {
			sort.Slice(days, func(i, j int) bool { return days[i] > days[j] })
			months[m] = days
		}
	}

	if hasNullDate {
		if tree["None"] == nil {
			tree["None"] = make(map[string][]string)
		}
		tree["None"]["None"] = append(tree["None"]["None"], "None")
	}

	httpx.WriteJSON(w, http.StatusOK, tree)
}

func (s *Service) HandleTimeTree(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	if day == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Brak parametru day.")
		return
	}
	if day != "None" && day != "null" {
		if _, ok := httpx.ParseDateYYYYMMDD(day); !ok {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format daty. Oczekiwano YYYY-MM-DD lub None.")
			return
		}
	}

	userID := auth.GetAuthUserID(ctx, s.pool, "", r.Header.Get("Authorization"))
	if userID == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{})
		return
	}

	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if httpx.IsBlankParam(profileID) {
		profileID = ""
	} else if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	var whereProfile string
	var args []any
	nextArg := 1

	if profileID != "" {
		whereProfile = fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1)
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		// Strict tenant isolation: never expose orphaned (profile_id IS NULL) rows.
		whereProfile = fmt.Sprintf("e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg)
		args = append(args, userID)
		nextArg++
	}

	var whereTime string
	if day == "None" || day == "null" {
		whereTime = "e.timestamp IS NULL"
	} else {
		// Consistent APP_TIMEZONE day boundaries matching HandleDatesTree.
		whereTime = fmt.Sprintf("e.timestamp >= ($%d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", nextArg, nextArg)
		args = append(args, day)
		nextArg++
	}

	query := fmt.Sprintf(`
		SELECT DISTINCT
			to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'HH24') AS h,
			to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'MI') AS mi,
			to_char(e.timestamp AT TIME ZONE nnaper_tz(), 'SS') AS s
		FROM epochs e
		WHERE %s
		  AND %s
		ORDER BY h DESC NULLS LAST, mi DESC NULLS LAST, s DESC NULLS LAST;
	`, whereProfile, whereTime)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania drzewa godzin.", err)
		return
	}
	defer rows.Close()

	tree := make(map[string]map[string][]string)
	for rows.Next() {
		var h, mi, sec *string
		if err := rows.Scan(&h, &mi, &sec); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu drzewa godzin.", err)
			return
		}

		hStr := "None"
		if h != nil {
			hStr = *h
		}
		miStr := "None"
		if mi != nil {
			miStr = *mi
		}
		sStr := "None"
		if sec != nil {
			sStr = *sec
		}

		if tree[hStr] == nil {
			tree[hStr] = make(map[string][]string)
		}
		tree[hStr][miStr] = append(tree[hStr][miStr], sStr)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji drzewa godzin.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, tree)
}
