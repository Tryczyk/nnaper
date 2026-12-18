package auth

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"nnaper/internal/httpx"
)

func (s *Service) HandleRegister(w http.ResponseWriter, r *http.Request) {
	type reqBody struct {
		Username      string  `json:"username"`
		Password      string  `json:"password"`
		Email         *string `json:"email"`
		TermsAccepted bool    `json:"terms_accepted"`
		TermsVersion  string  `json:"terms_version"`
		DeviceName    string  `json:"device_name"`
		Platform      string  `json:"platform"`
	}

	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 64<<10); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Żądanie jest zbyt duże.")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	if !req.TermsAccepted {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagana jest akceptacja Regulaminu oraz Polityki Prywatności.")
		return
	}
	termsVersion := strings.TrimSpace(req.TermsVersion)
	if termsVersion == "" || len(termsVersion) > 32 {
		termsVersion = CurrentTermsVersion
	}

	username := strings.TrimSpace(req.Username)
	password := req.Password
	if len(username) < 3 || len(username) > 64 {
		httpx.WriteError(w, http.StatusBadRequest, "Nazwa użytkownika musi mieć od 3 do 64 znaków.")
		return
	}
	if msg := validatePassword(password); msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, msg)
		return
	}

	var normalizedEmail *string
	if req.Email != nil {
		trimmed := strings.TrimSpace(*req.Email)
		if trimmed != "" {
			if !validateEmail(trimmed) {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format adresu e-mail.")
				return
			}
			normalizedEmail = &trimmed
		}
	}

	role := RoleUser
	if s.adminBootstrap != "" && strings.EqualFold(username, s.adminBootstrap) {
		role = RoleAdmin
	}

	ctx := r.Context()
	pwHash := HashPassword(password)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd połączenia z bazą danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	var userID string
	var avatarURL *string
	err = tx.QueryRow(ctx, `
		INSERT INTO users (username, email, password_hash, role, terms_accepted_at, terms_version)
		VALUES ($1, $2, $3, $4, CURRENT_TIMESTAMP, $5)
		RETURNING user_id::text, avatar_url
	`, username, normalizedEmail, pwHash, role, termsVersion).Scan(&userID, &avatarURL)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(strings.ToLower(pgErr.ConstraintName), "email") {
				httpx.WriteError(w, http.StatusConflict, "Konto z takim adresem email już istnieje.")
				return
			}
			httpx.WriteError(w, http.StatusConflict, "Użytkownik o takiej nazwie już istnieje.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd rejestracji w bazie danych.", err)
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO profiles (user_id, name)
		VALUES ($1::uuid, $2)
		ON CONFLICT DO NOTHING
	`, userID, username); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd tworzenia domyślnego profilu.", err)
		return
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zatwierdzania rejestracji.", err)
		return
	}

	rawToken, csrfToken, err := s.createSessionWithMeta(ctx, userID, req.DeviceName, req.Platform)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd tworzenia sesji.", err)
		return
	}

	s.setSessionCookies(w, rawToken, csrfToken)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"status":     "ok",
		"token":      rawToken,
		"csrf_token": csrfToken,
		"user": map[string]any{
			"user_id":      userID,
			"username":     username,
			"email":        normalizedEmail,
			"avatar_url":   avatarURL,
			"role":         role,
			"totp_enabled": false,
		},
	})
}

func (s *Service) HandleLogin(w http.ResponseWriter, r *http.Request) {
	type reqBody struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		TotpCode   string `json:"totp_code"`
		BackupCode string `json:"backup_code"`
		DeviceName string `json:"device_name"`
		Platform   string `json:"platform"`
	}

	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 64<<10); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Żądanie jest zbyt duże.")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	ident := strings.TrimSpace(req.Username)
	password := req.Password
	if ident == "" || password == "" || len(password) > maxPasswordLen {
		httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowa nazwa użytkownika lub hasło.")
		return
	}

	ctx := r.Context()
	var u User
	var pwHash, totpSecret string
	var backupHashes []string
	err := s.pool.QueryRow(ctx, `
		SELECT user_id::text, username, email, password_hash, avatar_url, COALESCE(role, 'user'),
		       COALESCE(totp_enabled, FALSE), COALESCE(totp_secret, ''), COALESCE(totp_backup_hashes, '{}'::text[]), created_at
		FROM users
		WHERE LOWER(username) = LOWER($1) OR (email IS NOT NULL AND LOWER(email) = LOWER($1))
	`, ident).Scan(&u.UserID, &u.Username, &u.Email, &pwHash, &u.AvatarURL, &u.Role, &u.TOTPEnabled, &totpSecret, &backupHashes, &u.CreatedAt)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Perform dummy verification to avoid timing enumeration of usernames/emails.
			_ = VerifyPassword(password, dummyPasswordHash)
			httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowa nazwa użytkownika lub hasło.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd logowania.", err)
		return
	}

	if !VerifyPassword(password, pwHash) {
		RecordSecurityEvent(ctx, s.pool, r, u.UserID, "login_failed", nil)
		httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowa nazwa użytkownika lub hasło.")
		return
	}

	usedBackupCode := false
	if u.TOTPEnabled {
		codeInput := strings.TrimSpace(req.TotpCode)
		backupInput := strings.TrimSpace(req.BackupCode)
		if codeInput == "" && backupInput == "" {
			httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "Wymagany kod weryfikacji dwuskładnikowej (2FA).",
				"detail":        "Wymagany kod weryfikacji dwuskładnikowej (2FA).",
				"code":          "TOTP_REQUIRED",
				"totp_required": true,
			})
			return
		}
		ok := false
		if codeInput != "" && VerifyTOTPCode(totpSecret, codeInput, time.Now().UTC()) {
			ok = true
		} else if candidate := backupInput; candidate != "" {
			if matched, remaining := consumeBackupCode(backupHashes, candidate); matched {
				ok = true
				usedBackupCode = true
				_, _ = s.pool.Exec(ctx, `
					UPDATE users SET totp_backup_hashes = $1, updated_at = CURRENT_TIMESTAMP
					WHERE user_id = $2::uuid
				`, remaining, u.UserID)
			}
		} else if codeInput != "" {
			// Also allow entering backup code into the primary 2FA code field for convenience.
			if matched, remaining := consumeBackupCode(backupHashes, codeInput); matched {
				ok = true
				usedBackupCode = true
				_, _ = s.pool.Exec(ctx, `
					UPDATE users SET totp_backup_hashes = $1, updated_at = CURRENT_TIMESTAMP
					WHERE user_id = $2::uuid
				`, remaining, u.UserID)
			}
		}
		if !ok {
			RecordSecurityEvent(ctx, s.pool, r, u.UserID, "login_2fa_failed", nil)
			httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "Nieprawidłowy kod weryfikacji 2FA.",
				"detail":        "Nieprawidłowy kod weryfikacji 2FA.",
				"code":          "TOTP_INVALID",
				"totp_required": true,
			})
			return
		}
	}

	// Transparently upgrade legacy 100k PBKDF2 hashes to 600k on successful login.
	if NeedsRehash(pwHash) {
		newHash := HashPassword(password)
		if _, upErr := s.pool.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, newHash, u.UserID); upErr != nil {
			log.Printf("[AUTH WARNING] Failed to upgrade password hash for user %s: %v", u.UserID, upErr)
		}
	}

	rawToken, csrfToken, err := s.createSessionWithMeta(ctx, u.UserID, req.DeviceName, req.Platform)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu sesji.", err)
		return
	}

	RecordSecurityEvent(ctx, s.pool, r, u.UserID, "login", map[string]any{
		"two_factor":  u.TOTPEnabled,
		"backup_used": usedBackupCode,
		"platform":    strings.TrimSpace(req.Platform),
	})

	s.setSessionCookies(w, rawToken, csrfToken)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"token":      rawToken,
		"csrf_token": csrfToken,
		"user": map[string]any{
			"user_id":      u.UserID,
			"username":     u.Username,
			"email":        u.Email,
			"avatar_url":   u.AvatarURL,
			"role":         u.Role,
			"totp_enabled": u.TOTPEnabled,
		},
	})
}

func (s *Service) HandleMe(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji sesji.", err)
		return
	}
	if user == nil {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"user":          nil,
		})
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    user.CSRFToken,
		"user": map[string]any{
			"user_id":      user.UserID,
			"username":     user.Username,
			"email":        user.Email,
			"avatar_url":   user.AvatarURL,
			"role":         user.Role,
			"totp_enabled": user.TOTPEnabled,
		},
	})
}

func (s *Service) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if rawToken := ExtractToken(r); rawToken != "" {
		if _, err := s.pool.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash = $1`, HashToken(rawToken)); err != nil {
			log.Printf("[AUTH WARNING] Failed to revoke session on logout: %v", err)
		}
	}
	s.clearSessionCookies(w)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Service) HandleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd transakcji bazy danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	res, err := tx.Exec(ctx, `DELETE FROM users WHERE user_id = $1::uuid`, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania konta.", err)
		return
	}
	if res.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Konto użytkownika nie zostało odnalezione.")
		return
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu usunięcia konta.", err)
		return
	}

	s.clearSessionCookies(w)
	s.notifyDataChanged(user.UserID)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": "Konto użytkownika oraz wszystkie powiązane dane zostały bezpowrotnie usunięte.",
	})
}
