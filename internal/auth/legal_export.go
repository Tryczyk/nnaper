package auth

import (
	"fmt"
	"net/http"
	"time"

	"nnaper/internal/httpx"
)

type exportedProfile struct {
	ProfileID   string    `json:"profile_id"`
	Name        string    `json:"name"`
	CreatedAt   time.Time `json:"created_at"`
	EpochsCount int64     `json:"epochs_count"`
}

type exportedSession struct {
	SessionID  string    `json:"session_id"`
	DeviceName string    `json:"device_name"`
	Platform   string    `json:"platform"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type exportedPreset struct {
	PresetID  string `json:"preset_id"`
	Name      string `json:"name"`
	StyleJSON any    `json:"style_json"`
	CreatedAt any    `json:"created_at"`
}

type exportedJob struct {
	JobID       string  `json:"job_id"`
	Filename    string  `json:"filename"`
	Status      string  `json:"status"`
	ProfileName *string `json:"profile_name,omitempty"`
	Epochs      int64   `json:"epochs"`
	CreatedAt   any     `json:"created_at"`
}

type exportedRefuel struct {
	ProfileName string    `json:"profile_name"`
	RefueledAt  time.Time `json:"refueled_at"`
	FuelType    string    `json:"fuel_type"`
	Liters      float64   `json:"liters"`
	CostPLN     float64   `json:"cost_pln"`
	OdometerKM  *float64  `json:"odometer_km"`
	FullTank    bool      `json:"full_tank"`
	Note        string    `json:"note"`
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

	profiles := make([]exportedProfile, 0)
	if pRows, err := s.pool.Query(ctx, `
		SELECT p.profile_id::text, p.name, p.created_at, COUNT(e.epoch_id)::bigint
		FROM profiles p
		LEFT JOIN epochs e ON e.profile_id = p.profile_id
		WHERE p.user_id = $1::uuid
		GROUP BY p.profile_id, p.name, p.created_at
		ORDER BY p.created_at ASC
	`, user.UserID); err == nil {
		defer pRows.Close()
		for pRows.Next() {
			var ep exportedProfile
			if scanErr := pRows.Scan(&ep.ProfileID, &ep.Name, &ep.CreatedAt, &ep.EpochsCount); scanErr == nil {
				profiles = append(profiles, ep)
			}
		}
	}

	presets := make([]exportedPreset, 0)
	if prRows, err := s.pool.Query(ctx, `
		SELECT preset_id::text, name, style_json, created_at
		FROM user_presets
		WHERE user_id = $1::uuid
		ORDER BY created_at ASC
	`, user.UserID); err == nil {
		defer prRows.Close()
		for prRows.Next() {
			var pr exportedPreset
			if scanErr := prRows.Scan(&pr.PresetID, &pr.Name, &pr.StyleJSON, &pr.CreatedAt); scanErr == nil {
				presets = append(presets, pr)
			}
		}
	}

	sessions := make([]exportedSession, 0)
	if sRows, err := s.pool.Query(ctx, `
		SELECT session_id::text, COALESCE(device_name, ''), COALESCE(platform, 'web'),
		       created_at, last_seen_at, expires_at
		FROM user_sessions
		WHERE user_id = $1::uuid AND expires_at > CURRENT_TIMESTAMP
		ORDER BY last_seen_at DESC
	`, user.UserID); err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var es exportedSession
			if scanErr := sRows.Scan(&es.SessionID, &es.DeviceName, &es.Platform, &es.CreatedAt, &es.LastSeenAt, &es.ExpiresAt); scanErr == nil {
				sessions = append(sessions, es)
			}
		}
	}

	jobs := make([]exportedJob, 0)
	if jRows, err := s.pool.Query(ctx, `
		SELECT job_id::text, filename, status, profile_name, epochs, created_at
		FROM parser_jobs
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT 500
	`, user.UserID); err == nil {
		defer jRows.Close()
		for jRows.Next() {
			var ej exportedJob
			if scanErr := jRows.Scan(&ej.JobID, &ej.Filename, &ej.Status, &ej.ProfileName, &ej.Epochs, &ej.CreatedAt); scanErr == nil {
				jobs = append(jobs, ej)
			}
		}
	}

	refuels := make([]exportedRefuel, 0)
	if fRows, err := s.pool.Query(ctx, `
		SELECT p.name, f.refueled_at, f.fuel_type, f.liters, f.cost_pln, f.odometer_km, f.full_tank, f.note
		FROM profile_refuels f
		JOIN profiles p ON p.profile_id = f.profile_id
		WHERE p.user_id = $1::uuid
		ORDER BY f.refueled_at ASC
	`, user.UserID); err == nil {
		defer fRows.Close()
		for fRows.Next() {
			var ef exportedRefuel
			if scanErr := fRows.Scan(&ef.ProfileName, &ef.RefueledAt, &ef.FuelType, &ef.Liters, &ef.CostPLN, &ef.OdometerKM, &ef.FullTank, &ef.Note); scanErr == nil {
				refuels = append(refuels, ef)
			}
		}
	}

	RecordSecurityEvent(ctx, s.pool, r, user.UserID, "account_exported", nil)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="nnaper_account_data_%s.json"`, user.UserID))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"user": map[string]any{
			"user_id":           user.UserID,
			"username":          username,
			"email":             email,
			"role":              role,
			"ui_settings":       uiSettings,
			"created_at":        createdAt,
			"updated_at":        updatedAt,
			"terms_accepted_at": termsAcceptedAt,
			"terms_version":     termsVersion,
		},
		"profiles":        profiles,
		"presets":         presets,
		"active_sessions": sessions,
		"parser_jobs":     jobs,
		"refuels":         refuels,
	})
}
