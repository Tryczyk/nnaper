package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/httpx"
)

type SecurityEvent struct {
	EventID   string         `json:"event_id"`
	EventType string         `json:"event_type"`
	IPAddress string         `json:"ip_address"`
	UserAgent string         `json:"user_agent"`
	Metadata  map[string]any `json:"metadata"`
	CreatedAt time.Time      `json:"created_at"`
}

func clientIPFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if len(first) <= 64 {
			return first
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func RecordSecurityEvent(ctx context.Context, pool *pgxpool.Pool, r *http.Request, userID, eventType string, meta map[string]any) {
	if pool == nil || userID == "" || eventType == "" {
		return
	}
	ip := clientIPFromRequest(r)
	ua := ""
	if r != nil {
		ua = strings.TrimSpace(r.UserAgent())
		if len(ua) > 256 {
			ua = ua[:256]
		}
	}
	metaJSON := []byte("{}")
	if len(meta) > 0 {
		if encoded, err := json.Marshal(meta); err == nil {
			metaJSON = encoded
		}
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO user_security_events (user_id, event_type, ip_address, user_agent, metadata)
		VALUES ($1::uuid, $2, $3, $4, $5::jsonb)
	`, userID, eventType, ip, ua, string(metaJSON))
}

// HandleChangePassword updates the authenticated user's password after verifying the current password.
func (s *Service) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	type reqBody struct {
		CurrentPassword     string `json:"current_password"`
		NewPassword         string `json:"new_password"`
		RevokeOtherSessions bool   `json:"revoke_other_sessions"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 32<<10); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Żądanie jest zbyt duże.")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	if req.CurrentPassword == "" || len(req.CurrentPassword) > maxPasswordLen {
		httpx.WriteError(w, http.StatusBadRequest, "Podaj aktualne hasło.")
		return
	}
	if msg := validatePassword(req.NewPassword); msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, msg)
		return
	}

	ctx := r.Context()
	var currentHash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE user_id = $1::uuid`, user.UserID).Scan(&currentHash); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu danych konta.", err)
		return
	}
	if !VerifyPassword(req.CurrentPassword, currentHash) {
		httpx.WriteError(w, http.StatusUnauthorized, "Aktualne hasło jest nieprawidłowe.")
		return
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd transakcji bazy danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	newHash := HashPassword(req.NewPassword)
	if _, err := tx.Exec(ctx, `
		UPDATE users SET password_hash = $1, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $2::uuid
	`, newHash, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji hasła.", err)
		return
	}

	var revokedCount int64
	if req.RevokeOtherSessions && user.TokenHash != "" {
		tag, err := tx.Exec(ctx, `
			DELETE FROM user_sessions
			WHERE user_id = $1::uuid AND token_hash <> $2
		`, user.UserID, user.TokenHash)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd unieważniania pozostałych sesji.", err)
			return
		}
		revokedCount = tag.RowsAffected()
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu zmiany hasła.", err)
		return
	}

	RecordSecurityEvent(ctx, s.pool, r, user.UserID, "password_changed", map[string]any{
		"revoked_other_sessions": req.RevokeOtherSessions,
		"revoked_count":          revokedCount,
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":                 "ok",
		"revoked_other_sessions": req.RevokeOtherSessions,
		"revoked_count":          revokedCount,
	})
}

// Handle2FASetup prepares a fresh TOTP secret for the authenticated user without enabling 2FA yet.
func (s *Service) Handle2FASetup(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	ctx := r.Context()
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(totp_enabled, FALSE) FROM users WHERE user_id = $1::uuid`, user.UserID).Scan(&enabled); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd sprawdzania statusu 2FA.", err)
		return
	}
	if enabled {
		httpx.WriteError(w, http.StatusBadRequest, "Uwierzytelnianie dwuskładnikowe (2FA) jest już włączone.")
		return
	}

	secret, err := GenerateTOTPSecret()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd generowania klucza 2FA.", err)
		return
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE users SET totp_secret = $1, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $2::uuid
	`, secret, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu klucza 2FA.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": BuildOtpAuthURI("NNAPER", user.Username, secret),
	})
}

// Handle2FAEnable verifies the pending TOTP code, enables 2FA and returns one-time backup codes.
func (s *Service) Handle2FAEnable(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := httpx.DecodeJSON(w, r, &req, 16<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	ctx := r.Context()
	var secret string
	var enabled bool
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(totp_secret, ''), COALESCE(totp_enabled, FALSE)
		FROM users WHERE user_id = $1::uuid
	`, user.UserID).Scan(&secret, &enabled); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu konfiguracji 2FA.", err)
		return
	}
	if enabled {
		httpx.WriteError(w, http.StatusBadRequest, "2FA jest już aktywne.")
		return
	}
	if secret == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Najpierw wygeneruj sekret 2FA (/api/auth/2fa/setup).")
		return
	}
	if !VerifyTOTPCode(secret, req.Code, time.Now().UTC()) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy 6-cyfrowy kod TOTP.")
		return
	}

	plainCodes, hashes, err := GenerateBackupCodes(backupCodeCount)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd generowania kodów zapasowych.", err)
		return
	}

	if _, err := s.pool.Exec(ctx, `
		UPDATE users
		SET totp_enabled = TRUE, totp_backup_hashes = $1, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $2::uuid
	`, hashes, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktywacji 2FA.", err)
		return
	}

	RecordSecurityEvent(ctx, s.pool, r, user.UserID, "2fa_enabled", map[string]any{
		"backup_codes_generated": len(plainCodes),
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"totp_enabled": true,
		"backup_codes": plainCodes,
	})
}

// Handle2FADisable disables TOTP 2FA after verifying current password and TOTP or backup code.
func (s *Service) Handle2FADisable(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		Code            string `json:"code"`
	}
	if err := httpx.DecodeJSON(w, r, &req, 16<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	ctx := r.Context()
	var pwHash, secret string
	var enabled bool
	var backupHashes []string
	if err := s.pool.QueryRow(ctx, `
		SELECT password_hash, COALESCE(totp_secret, ''), COALESCE(totp_enabled, FALSE), COALESCE(totp_backup_hashes, '{}'::text[])
		FROM users WHERE user_id = $1::uuid
	`, user.UserID).Scan(&pwHash, &secret, &enabled, &backupHashes); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu konfiguracji 2FA.", err)
		return
	}
	if !enabled {
		httpx.WriteError(w, http.StatusBadRequest, "2FA nie jest włączone na tym koncie.")
		return
	}
	if !VerifyPassword(req.CurrentPassword, pwHash) {
		httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowe aktualne hasło.")
		return
	}
	validTOTP := VerifyTOTPCode(secret, req.Code, time.Now().UTC())
	validBackup, _ := consumeBackupCode(backupHashes, req.Code)
	if !validTOTP && !validBackup {
		httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowy kod TOTP lub zapasowy.")
		return
	}

	if _, err := s.pool.Exec(ctx, `
		UPDATE users
		SET totp_enabled = FALSE, totp_secret = NULL, totp_backup_hashes = '{}'::text[], updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1::uuid
	`, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd wyłączania 2FA.", err)
		return
	}

	RecordSecurityEvent(ctx, s.pool, r, user.UserID, "2fa_disabled", nil)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"totp_enabled": false,
	})
}

// HandleSecurityLog returns recent security audit events for the authenticated user.
func (s *Service) HandleSecurityLog(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, convErr := strconv.Atoi(raw); convErr == nil && v >= 1 && v <= 200 {
			limit = v
		}
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT event_id::text, event_type, ip_address, user_agent, metadata, created_at
		FROM user_security_events
		WHERE user_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT $2
	`, user.UserID, limit)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania dziennika bezpieczeństwa.", err)
		return
	}
	defer rows.Close()

	events := make([]SecurityEvent, 0)
	for rows.Next() {
		var (
			ev      SecurityEvent
			rawMeta []byte
		)
		if scanErr := rows.Scan(&ev.EventID, &ev.EventType, &ev.IPAddress, &ev.UserAgent, &rawMeta, &ev.CreatedAt); scanErr != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu zdarzeń bezpieczeństwa.", scanErr)
			return
		}
		if len(rawMeta) > 0 {
			_ = json.Unmarshal(rawMeta, &ev.Metadata)
		}
		if ev.Metadata == nil {
			ev.Metadata = map[string]any{}
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji zdarzeń bezpieczeństwa.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"events": events,
	})
}
