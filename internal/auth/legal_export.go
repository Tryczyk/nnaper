package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/httpx"
)

// accountExportSections lists everything kept about a user besides the account itself and the GPS points,
// which have their own export. The account is $1; token hashes are left out on purpose.
var accountExportSections = []struct{ key, query string }{
	{"profiles", `
		SELECT p.profile_id, p.name, p.created_at, (SELECT COUNT(*) FROM epochs e WHERE e.profile_id = p.profile_id) AS epochs_count
		FROM profiles p WHERE p.user_id = $1::uuid ORDER BY p.created_at`},
	{"presets", `
		SELECT preset_id, name, config AS style_json, created_at
		FROM layer_presets WHERE user_id = $1::uuid ORDER BY created_at`},
	{"active_sessions", `
		SELECT session_id, COALESCE(device_name, '') AS device_name, COALESCE(platform, 'web') AS platform, created_at, last_seen_at, expires_at
		FROM user_sessions WHERE user_id = $1::uuid AND expires_at > CURRENT_TIMESTAMP ORDER BY last_seen_at DESC`},
	{"parser_jobs", `
		SELECT job_id, filename, status, profile_name, epochs, created_at
		FROM parser_jobs WHERE user_id = $1::uuid ORDER BY created_at DESC`},
	{"refuels", `
		SELECT p.name AS profile_name, f.refueled_at, f.fuel_type, f.liters, f.cost_pln, f.odometer_km, f.full_tank, f.note
		FROM profile_refuels f JOIN profiles p ON p.profile_id = f.profile_id WHERE p.user_id = $1::uuid ORDER BY f.refueled_at`},
	{"saved_places", `
		SELECT place_id, name, label, icon, address, lat, lon, created_at, updated_at
		FROM user_saved_places WHERE user_id = $1::uuid ORDER BY created_at`},
	{"saved_routes", `
		SELECT route_id, name, waypoints_json AS waypoints, preferences_json AS preferences, avoid_points_json AS avoid_points,
		       distance_m, duration_s, created_at, updated_at
		FROM user_saved_routes WHERE user_id = $1::uuid ORDER BY created_at`},
	{"privacy_zones", `
		SELECT zone_id, label, lat, lon, radius_m, created_at
		FROM user_privacy_zones WHERE user_id = $1::uuid ORDER BY created_at`},
	{"security_events", `
		SELECT event_type, ip_address, user_agent, metadata, created_at
		FROM user_security_events WHERE user_id = $1::uuid ORDER BY created_at`},
	{"shared_links", `
		SELECT share_id, profile_id, scope, label, params_json AS params, expires_at, revoked_at, created_at
		FROM shared_links WHERE user_id = $1::uuid ORDER BY created_at`},
}

// HandleExportAccount exports personal account metadata (RODO Art. 20 portability)
// without exposing password hashes, session token hashes, or CSRF tokens.
func (s *Service) HandleExportAccount(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	ctx := r.Context()
	var (
		username        string
		email           *string
		role            string
		uiSettings      any
		createdAt       time.Time
		updatedAt       time.Time
		termsAcceptedAt *time.Time
		termsVersion    *string
	)
	if err := s.pool.QueryRow(ctx, `
		SELECT username, email, COALESCE(role, 'user'), COALESCE(ui_settings, '{}'::jsonb),
		       created_at, updated_at, terms_accepted_at, terms_version
		FROM users
		WHERE user_id = $1::uuid
	`, user.UserID).Scan(
		&username, &email, &role, &uiSettings,
		&createdAt, &updatedAt, &termsAcceptedAt, &termsVersion,
	); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się pobrać danych konta.", err)
		return
	}

	// Każda sekcja to wiersze jednej tabeli jako JSON. Błąd odczytu przerywa eksport: niepełny plik wyglądałby na kompletny.
	data := make(map[string]any, len(accountExportSections)+2)
	for _, section := range accountExportSections {
		rows, err := s.pool.Query(ctx, `SELECT to_jsonb(t) FROM (`+section.query+`) t`, user.UserID)
		if err == nil {
			data[section.key], err = pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Nie udało się przygotować kompletnego eksportu danych konta. Spróbuj ponownie.", fmt.Errorf("%s: %w", section.key, err))
			return
		}
	}

	RecordSecurityEvent(ctx, s.pool, r, user.UserID, "account_exported", nil)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="nnaper_account_data_%s.json"`, user.UserID))
	data["exported_at"] = time.Now().UTC().Format(time.RFC3339)
	data["user"] = map[string]any{
		"user_id":           user.UserID,
		"username":          username,
		"email":             email,
		"role":              role,
		"ui_settings":       uiSettings,
		"created_at":        createdAt,
		"updated_at":        updatedAt,
		"terms_accepted_at": termsAcceptedAt,
		"terms_version":     termsVersion,
	}
	httpx.WriteJSON(w, http.StatusOK, data)
}
