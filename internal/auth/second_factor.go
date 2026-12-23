package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/httpx"
)

// useSecondFactor verifies and consumes a TOTP code or a one-time backup code.
// Both are consumed by a single conditional UPDATE, so concurrent requests cannot reuse the same code.
// A backup code is also accepted in the TOTP field for convenience.
func (s *Service) useSecondFactor(ctx context.Context, userID, totpSecret, totpCode, backupCode string) (ok, usedBackup bool, err error) {
	if step, match := matchTOTPStep(totpSecret, totpCode, time.Now().UTC()); match {
		tag, err := s.pool.Exec(ctx, `
			UPDATE users SET totp_last_step = $1, updated_at = CURRENT_TIMESTAMP
			WHERE user_id = $2::uuid AND totp_last_step < $1
		`, step, userID)
		return err == nil && tag.RowsAffected() == 1, false, err
	}

	candidate := strings.TrimSpace(backupCode)
	if candidate == "" {
		candidate = totpCode
	}
	if len(normalizeCodeInput(candidate)) < minBackupCodeLen {
		return false, false, nil
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE users
		SET totp_backup_hashes = array_remove(totp_backup_hashes, $1), updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $2::uuid AND $1 = ANY(totp_backup_hashes)
	`, hashBackupCode(candidate), userID)
	used := err == nil && tag.RowsAffected() == 1
	return used, used, err
}

// confirmIdentity re-checks the password and, when 2FA is enabled, a second factor before a sensitive operation.
// Failures are 403, not 401: the session is still valid and clients treat 401 as a logout.
func (s *Service) confirmIdentity(w http.ResponseWriter, r *http.Request, userID, password, code string) bool {
	ctx := r.Context()
	var pwHash, secret string
	var totpEnabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT password_hash, COALESCE(totp_secret, ''), COALESCE(totp_enabled, FALSE)
		FROM users WHERE user_id = $1::uuid
	`, userID).Scan(&pwHash, &secret, &totpEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "Konto użytkownika nie zostało odnalezione.")
		return false
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu danych konta.", err)
		return false
	}
	if password == "" || len(password) > maxPasswordLen || !VerifyPassword(password, pwHash) {
		RecordSecurityEvent(ctx, s.pool, r, userID, "identity_check_failed", nil)
		httpx.WriteError(w, http.StatusForbidden, "Nieprawidłowe aktualne hasło.")
		return false
	}
	if !totpEnabled {
		return true
	}
	ok, _, err := s.useSecondFactor(ctx, userID, secret, code, "")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji kodu 2FA.", err)
		return false
	}
	if !ok {
		RecordSecurityEvent(ctx, s.pool, r, userID, "identity_check_failed", nil)
		httpx.WriteError(w, http.StatusForbidden, "Nieprawidłowy lub już użyty kod 2FA albo kod zapasowy.")
		return false
	}
	return true
}
