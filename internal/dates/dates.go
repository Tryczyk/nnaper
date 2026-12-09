package dates

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nnaper/internal/auth"
)

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

func isValidUUID(u string) bool {
	if len(u) != 36 {
		return false
	}
	for i, c := range u {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (s *Service) HandleDatesTree(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := r.URL.Query().Get("token")
	authHeader := r.Header.Get("Authorization")
	userID := auth.GetAuthUserID(ctx, s.pool, token, authHeader)
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))

	if profileID == "undefined" || profileID == "null" || profileID == "all" || profileID == "__all__" || !isValidUUID(profileID) {
		profileID = ""
	}

	if userID == "" {
		// Użytkownik niezalogowany - brak dostępu do tras
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte("{}"))
		return
	}

	var profileIDs []string
	if profileID != "" {
		var owns bool
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid)`, profileID, userID).Scan(&owns)
		if !owns {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte("{}"))
			return
		}
		profileIDs = []string{profileID}
	} else {
		pRows, pErr := s.pool.Query(ctx, `SELECT profile_id::text FROM profiles WHERE user_id = $1::uuid`, userID)
		if pErr != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte("{}"))
			return
		}
		for pRows.Next() {
			var pid string
			if err := pRows.Scan(&pid); err == nil && pid != "" {
				profileIDs = append(profileIDs, pid)
			}
		}
		pRows.Close()
	}

	tree := make(map[string]map[string][]string)
	seen := make(map[string]struct{})
	hasNullDate := false

	// Luźny skan indeksu (loose index scan) po idx_epochs_profile_ts (profile_id, timestamp DESC NULLS LAST)
	// Zamiast skanować miliony wierszy i sortować na dysku, przeskakuje bezpośrednio między kolejnymi dniami (<10ms).
	const looseScanQuery = `
		WITH RECURSIVE days AS (
			(SELECT (e.timestamp AT TIME ZONE 'UTC')::date AS d
			 FROM epochs e
			 WHERE e.profile_id = $1::uuid AND e.timestamp IS NOT NULL
			 ORDER BY e.timestamp DESC NULLS LAST
			 LIMIT 1)
			UNION ALL
			SELECT (
				SELECT (e.timestamp AT TIME ZONE 'UTC')::date
				FROM epochs e
				WHERE e.profile_id = $1::uuid
				  AND e.timestamp < (days.d::timestamp AT TIME ZONE 'UTC')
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
			continue
		}
		for rows.Next() {
			var y, m, d int
			if err := rows.Scan(&y, &m, &d); err != nil {
				continue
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
		rows.Close()

		if !hasNullDate {
			var nullExists bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM epochs WHERE profile_id = $1::uuid AND timestamp IS NULL)`, pid).Scan(&nullExists); err == nil && nullExists {
				hasNullDate = true
			}
		}
	}

	if hasNullDate {
		if tree["None"] == nil {
			tree["None"] = make(map[string][]string)
		}
		tree["None"]["None"] = append(tree["None"]["None"], "None")
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(tree)
}

func (s *Service) HandleTimeTree(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	day := r.URL.Query().Get("day")
	if day == "" {
		http.Error(w, `{"detail":"Brak parametru day"}`, http.StatusBadRequest)
		return
	}
	if day != "None" && day != "null" {
		if _, err := time.Parse("2006-01-02", day); err != nil {
			http.Error(w, `{"detail":"Nieprawidłowy format daty. Oczekiwano YYYY-MM-DD lub None."}`, http.StatusBadRequest)
			return
		}
	}

	token := r.URL.Query().Get("token")
	authHeader := r.Header.Get("Authorization")
	userID := auth.GetAuthUserID(ctx, s.pool, token, authHeader)
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if profileID == "undefined" || profileID == "null" || profileID == "all" || profileID == "__all__" || !isValidUUID(profileID) {
		profileID = ""
	}

	if userID == "" {
		// Użytkownik niezalogowany - brak dostępu do tras
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte("{}"))
		return
	}

	var whereProfile string
	var args []interface{}
	nextArg := 1

	if profileID != "" {
		whereProfile = fmt.Sprintf("e.profile_id = $%d::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid)", nextArg, nextArg+1)
		args = append(args, profileID, userID)
		nextArg += 2
	} else {
		whereProfile = fmt.Sprintf("(e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $%d::uuid) OR e.profile_id IS NULL)", nextArg)
		args = append(args, userID)
		nextArg++
	}

	var whereTime string
	if day == "None" || day == "null" {
		whereTime = "e.timestamp IS NULL"
	} else {
		whereTime = fmt.Sprintf("e.timestamp >= $%d::date AND e.timestamp < ($%d::date + INTERVAL '1 day')", nextArg, nextArg)
		args = append(args, day)
		nextArg++
	}

	query := fmt.Sprintf(`
		SELECT DISTINCT 
			to_char(e.timestamp, 'HH24') AS h,
			to_char(e.timestamp, 'MI') AS mi,
			to_char(e.timestamp, 'SS') AS s
		FROM epochs e
		WHERE %s
		  AND %s
		ORDER BY h DESC NULLS LAST, mi DESC NULLS LAST, s DESC NULLS LAST;
	`, whereProfile, whereTime)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{}"))
		return
	}
	defer rows.Close()

	tree := make(map[string]map[string][]string)

	for rows.Next() {
		var h, mi, sec *string
		if err := rows.Scan(&h, &mi, &sec); err != nil {
			continue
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

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(tree)
}
