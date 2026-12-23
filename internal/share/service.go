package share

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"nnaper/internal/auth"
	"nnaper/internal/cache"
	"nnaper/internal/httpx"
)

const maxSharePoints = 50000

type Service struct {
	pool *pgxpool.Pool

	// Publiczny link odkryć nie wymaga logowania, więc jego kosztowne sumy są cache'owane.
	discoveryCache *cache.LRU[map[string]any]
	networkCache   *cache.LRU[float64]
	sf             singleflight.Group
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{
		pool:           pool,
		discoveryCache: cache.NewLRU[map[string]any](1024, 0, 5*time.Minute, nil),
		networkCache:   cache.NewLRU[float64](1, 0, time.Hour, nil),
	}
}

func requireUserID(w http.ResponseWriter, r *http.Request) (string, bool) {
	u := auth.UserFromContext(r.Context())
	if u == nil || u.UserID == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return "", false
	}
	return u.UserID, true
}

func (s *Service) HandleListPrivacyZones(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT zone_id::text, label, lat, lon, radius_m, created_at
		FROM user_privacy_zones
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać stref prywatności.", err)
		return
	}
	defer rows.Close()

	zones := make([]PrivacyZone, 0)
	for rows.Next() {
		var z PrivacyZone
		if err := rows.Scan(&z.ZoneID, &z.Label, &z.Lat, &z.Lon, &z.RadiusM, &z.CreatedAt); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu stref prywatności.", err)
			return
		}
		zones = append(zones, z)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"zones": zones})
}

func (s *Service) HandleCreatePrivacyZone(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var raw CreatePrivacyZoneReq
	if err := httpx.DecodeJSON(w, r, &raw, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
		return
	}
	req, msg := ValidateCreatePrivacyZone(raw)
	if msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, msg)
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_privacy_zones WHERE user_id = $1::uuid`, userID).Scan(&cnt); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania limitu stref.", err)
		return
	}
	if cnt >= MaxPrivacyZonesPerUser {
		httpx.WriteError(w, http.StatusConflict, "Osiągnięto maksymalny limit stref prywatności.")
		return
	}

	var z PrivacyZone
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO user_privacy_zones (user_id, label, lat, lon, radius_m)
		VALUES ($1::uuid, $2, $3, $4, $5)
		RETURNING zone_id::text, label, lat, lon, radius_m, created_at
	`, userID, req.Label, req.Lat, req.Lon, req.RadiusM).Scan(
		&z.ZoneID, &z.Label, &z.Lat, &z.Lon, &z.RadiusM, &z.CreatedAt,
	); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się utworzyć strefy prywatności.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"zone": z})
}

func (s *Service) HandleDeletePrivacyZone(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	zoneID := strings.TrimSpace(chi.URLParam(r, "zone_id"))
	if !httpx.IsValidUUID(zoneID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator strefy.")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM user_privacy_zones WHERE zone_id = $1::uuid AND user_id = $2::uuid
	`, zoneID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania strefy prywatności.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono strefy prywatności.")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "zone_id": zoneID})
}

func (s *Service) HandleListShares(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT share_id::text, profile_id::text, scope, label, params_json, expires_at, revoked_at, created_at
		FROM shared_links
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, MaxActiveSharesPerUser)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać linków udostępniania.", err)
		return
	}
	defer rows.Close()

	shares := make([]SharedLink, 0)
	for rows.Next() {
		var sl SharedLink
		var pRaw []byte
		if err := rows.Scan(&sl.ShareID, &sl.ProfileID, &sl.Scope, &sl.Label, &pRaw, &sl.ExpiresAt, &sl.RevokedAt, &sl.CreatedAt); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu linków udostępniania.", err)
			return
		}
		_ = json.Unmarshal(pRaw, &sl.Params)
		if sl.Params == nil {
			sl.Params = map[string]any{}
		}
		shares = append(shares, sl)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

func (s *Service) HandleCreateShare(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var req CreateShareReq
	if err := httpx.DecodeJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON żądania.")
		return
	}
	req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	if req.Scope != "day" && req.Scope != "trip" && req.Scope != "discovery" {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy zakres udostępniania (day, trip, discovery).")
		return
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	req.Label = strings.TrimSpace(req.Label)
	if runes := []rune(req.Label); len(runes) > 120 {
		req.Label = string(runes[:120])
	}
	if req.Label == "" {
		req.Label = fmt.Sprintf("Udostępniono (%s)", req.Scope)
	}

	var profilePtr *string
	if !httpx.IsBlankParam(req.ProfileID) {
		pid := strings.TrimSpace(req.ProfileID)
		if !httpx.IsValidUUID(pid) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy profile_id.")
			return
		}
		var owned int
		if err := s.pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid`, pid, userID).Scan(&owned); err != nil || owned == 0 {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanego profilu.")
			return
		}
		profilePtr = &pid
	}

	if req.Scope == "day" {
		day, _ := req.Params["day"].(string)
		if _, okD := httpx.ParseDateYYYYMMDD(strings.TrimSpace(day)); !okD {
			httpx.WriteError(w, http.StatusBadRequest, "Dla scope=day wymagany jest params.day (YYYY-MM-DD).")
			return
		}
	} else if req.Scope == "trip" {
		st, _ := req.Params["start_time"].(string)
		et, _ := req.Params["end_time"].(string)
		t1, e1 := time.Parse(time.RFC3339Nano, st)
		t2, e2 := time.Parse(time.RFC3339Nano, et)
		if e1 != nil || e2 != nil || t2.Before(t1) {
			httpx.WriteError(w, http.StatusBadRequest, "Dla scope=trip wymagane są poprawne start_time i end_time.")
			return
		}
	}

	var expiresAt *time.Time
	if req.TTLHours > 0 {
		if req.TTLHours > 24*365 {
			req.TTLHours = 24 * 365
		}
		exp := time.Now().UTC().Add(time.Duration(req.TTLHours) * time.Hour)
		expiresAt = &exp
	}

	rawToken := auth.GenerateToken()
	tokenHash := auth.HashToken(rawToken)
	paramsBytes, _ := json.Marshal(req.Params)

	var sl SharedLink
	var outParams []byte
	if err := s.pool.QueryRow(r.Context(), `
		INSERT INTO shared_links (token_hash, user_id, profile_id, scope, label, params_json, expires_at)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6::jsonb, $7)
		RETURNING share_id::text, profile_id::text, scope, label, params_json, expires_at, revoked_at, created_at
	`, tokenHash, userID, profilePtr, req.Scope, req.Label, string(paramsBytes), expiresAt).Scan(
		&sl.ShareID, &sl.ProfileID, &sl.Scope, &sl.Label, &outParams, &sl.ExpiresAt, &sl.RevokedAt, &sl.CreatedAt,
	); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się utworzyć linku udostępniania.", err)
		return
	}
	_ = json.Unmarshal(outParams, &sl.Params)

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"share":     sl,
		"token":     rawToken,
		"share_url": fmt.Sprintf("/web/?share=%s", rawToken),
	})
}

func (s *Service) HandleRevokeShare(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	shareID := strings.TrimSpace(chi.URLParam(r, "share_id"))
	if !httpx.IsValidUUID(shareID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator linku.")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE shared_links
		SET revoked_at = COALESCE(revoked_at, CURRENT_TIMESTAMP)
		WHERE share_id = $1::uuid AND user_id = $2::uuid
	`, shareID, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się unieważnić linku.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono linku udostępniania.")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "share_id": shareID})
}

func (s *Service) loadUserZones(ctx context.Context, userID string) ([]PrivacyZone, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT zone_id::text, label, lat, lon, radius_m, created_at
		FROM user_privacy_zones
		WHERE user_id = $1::uuid
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	zones := make([]PrivacyZone, 0)
	for rows.Next() {
		var z PrivacyZone
		if err := rows.Scan(&z.ZoneID, &z.Label, &z.Lat, &z.Lon, &z.RadiusM, &z.CreatedAt); err != nil {
			return nil, err
		}
		zones = append(zones, z)
	}
	return zones, rows.Err()
}

func (s *Service) HandleGetPublicShare(w http.ResponseWriter, r *http.Request) {
	rawToken := strings.TrimSpace(chi.URLParam(r, "token"))
	if len(rawToken) < 16 || len(rawToken) > 256 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono udostępnionego zasobu.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	tokenHash := auth.HashToken(rawToken)
	var (
		userID    string
		profileID *string
		scope     string
		label     string
		paramsRaw []byte
		expiresAt *time.Time
		revokedAt *time.Time
		createdAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT user_id::text, profile_id::text, scope, label, params_json, expires_at, revoked_at, created_at
		FROM shared_links
		WHERE token_hash = $1
	`, tokenHash).Scan(&userID, &profileID, &scope, &label, &paramsRaw, &expiresAt, &revokedAt, &createdAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Link udostępniania nie istnieje.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu linku.", err)
		return
	}
	if revokedAt != nil || (expiresAt != nil && time.Now().UTC().After(*expiresAt)) {
		httpx.WriteError(w, http.StatusGone, "Link udostępniania wygasł lub został unieważniony.")
		return
	}

	var params map[string]any
	_ = json.Unmarshal(paramsRaw, &params)

	out := PublicSharePayload{
		Scope:     scope,
		Label:     label,
		CreatedAt: createdAt,
		ExpiresAt: expiresAt,
	}

	if scope == "discovery" {
		stats, err := s.discoveryStats(ctx, userID, profileID)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu statystyk odkrycia.", err)
			return
		}
		out.Discovery = stats
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}

	zones, err := s.loadUserZones(ctx, userID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu stref prywatności.", err)
		return
	}

	var conds []string
	var args []any
	args = append(args, userID)
	conds = append(conds, "p.user_id = $1::uuid", "e.timestamp IS NOT NULL")
	if profileID != nil && *profileID != "" {
		args = append(args, *profileID)
		conds = append(conds, fmt.Sprintf("e.profile_id = $%d::uuid", len(args)))
	}
	if scope == "day" {
		day, _ := params["day"].(string)
		d, okD := httpx.ParseDateYYYYMMDD(strings.TrimSpace(day))
		if !okD {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe parametry udostępnienia.")
			return
		}
		args = append(args, d.Format("2006-01-02"))
		conds = append(conds, fmt.Sprintf("e.timestamp >= ($%[1]d::date::timestamp AT TIME ZONE nnaper_tz()) AND e.timestamp < (($%[1]d::date + 1)::timestamp AT TIME ZONE nnaper_tz())", len(args)))
	} else {
		t1, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(params["start_time"]))
		t2, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(params["end_time"]))
		args = append(args, t1.UTC(), t2.UTC())
		conds = append(conds, fmt.Sprintf("e.timestamp >= $%d AND e.timestamp <= $%d", len(args)-1, len(args)))
	}

	query := fmt.Sprintf(`
		SELECT e.timestamp, ST_Y(COALESCE(e.geom_snapped, e.geom)), ST_X(COALESCE(e.geom_snapped, e.geom))
		FROM epochs e
		JOIN profiles p ON p.profile_id = e.profile_id
		WHERE %s
		ORDER BY e.timestamp ASC, e.epoch_id ASC
		LIMIT %d
	`, strings.Join(conds, " AND "), maxSharePoints+1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd ładowania udostępnionej trasy.", err)
		return
	}
	defer rows.Close()

	pts := make([]ShareTrackPoint, 0, 512)
	for rows.Next() {
		var pt ShareTrackPoint
		if err := rows.Scan(&pt.Timestamp, &pt.Lat, &pt.Lon); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu udostępnionej trasy.", err)
			return
		}
		pts = append(pts, pt)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu udostępnionej trasy.", err)
		return
	}
	if len(pts) > maxSharePoints {
		pts = pts[:maxSharePoints]
		out.Truncated = true
	}

	segs, visibleCnt, redactedCnt, distKM, durS, bbox := FilterPointsOutsidePrivacyZones(pts, zones)
	out.Segments = segs
	out.PointsCount = visibleCnt
	out.RedactedCount = redactedCnt
	out.DistanceKM = distKM
	out.DurationS = durS
	out.BBox = bbox
	httpx.WriteJSON(w, http.StatusOK, out)
}
