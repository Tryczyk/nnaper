package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"nnaper/internal/httpx"
)

func (s *Service) HandleAvatar(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Brak autoryzacji.")
		return
	}

	ctx := r.Context()
	if r.Method == http.MethodDelete {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd bazy danych.", err)
			return
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx, `UPDATE users SET avatar_url = NULL, updated_at = CURRENT_TIMESTAMP WHERE user_id = $1::uuid`, user.UserID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania zdjęcia.", err)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE profiles SET avatar_url = NULL WHERE user_id = $1::uuid`, user.UserID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania zdjęcia profili.", err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd zatwierdzania zmiany.", err)
			return
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"avatar_url": nil,
		})
		return
	}

	type reqBody struct {
		AvatarURL *string `json:"avatar_url"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 1<<20); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "Zdjęcie profilowe jest zbyt duże (maks. 1 MB).")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format danych.")
		return
	}

	if req.AvatarURL != nil {
		trimmed := strings.TrimSpace(*req.AvatarURL)
		if trimmed == "" {
			req.AvatarURL = nil
		} else {
			if !validateAvatarURL(trimmed) {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format zdjęcia profilowego (dozwolone: PNG/JPEG/WebP data URI lub HTTPS).")
				return
			}
			req.AvatarURL = &trimmed
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd bazy danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `UPDATE users SET avatar_url = $1, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, req.AvatarURL, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu zdjęcia profilowego.", err)
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE profiles SET avatar_url = $1 WHERE user_id = $2::uuid`, req.AvatarURL, user.UserID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu zdjęcia w profilach.", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zatwierdzania zmiany.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"avatar_url": req.AvatarURL,
	})
}

func (s *Service) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == http.MethodGet {
		var uiRaw []byte
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(ui_settings, '{}'::jsonb) FROM users WHERE user_id = $1::uuid`, user.UserID).Scan(&uiRaw); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania ustawień.", err)
			return
		}
		var uiSettings map[string]any
		if err := json.Unmarshal(uiRaw, &uiSettings); err != nil || uiSettings == nil {
			uiSettings = map[string]any{}
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"user":        user,
			"ui_settings": uiSettings,
		})
		return
	}

	type reqBody struct {
		Username        *string        `json:"username"`
		Email           *string        `json:"email"`
		CurrentPassword *string        `json:"current_password"`
		NewPassword     *string        `json:"new_password"`
		UISettings      map[string]any `json:"ui_settings"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 128<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format JSON.")
		return
	}

	// Work on a local copy — never mutate *User stored in r.Context().
	updatedUser := *user

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd połączenia z bazą danych.", err)
		return
	}
	defer tx.Rollback(ctx)

	if req.Username != nil {
		newNick := strings.TrimSpace(*req.Username)
		if len(newNick) < 3 || len(newNick) > 64 {
			httpx.WriteError(w, http.StatusBadRequest, "Nick musi mieć od 3 do 64 znaków.")
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET username = $1, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, newNick, user.UserID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				httpx.WriteError(w, http.StatusConflict, "Użytkownik o takim nicku już istnieje.")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji nicku.", err)
			return
		}
		updatedUser.Username = newNick
	}

	if req.Email != nil {
		newEmail := strings.TrimSpace(*req.Email)
		if newEmail == "" {
			if _, err := tx.Exec(ctx, `UPDATE users SET email = NULL, updated_at = CURRENT_TIMESTAMP WHERE user_id = $1::uuid`, user.UserID); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania adresu e-mail.", err)
				return
			}
			updatedUser.Email = nil
		} else {
			if !validateEmail(newEmail) {
				httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy format adresu e-mail.")
				return
			}
			if _, err := tx.Exec(ctx, `UPDATE users SET email = $1, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, newEmail, user.UserID); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23505" {
					httpx.WriteError(w, http.StatusConflict, "Ten adres e-mail jest już przypisany do innego konta.")
					return
				}
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji adresu e-mail.", err)
				return
			}
			updatedUser.Email = &newEmail
		}
	}

	if req.NewPassword != nil && *req.NewPassword != "" {
		newPass := *req.NewPassword
		if msg := validatePassword(newPass); msg != "" {
			httpx.WriteError(w, http.StatusBadRequest, msg)
			return
		}
		if req.CurrentPassword == nil || *req.CurrentPassword == "" {
			httpx.WriteError(w, http.StatusBadRequest, "Podanie obecnego hasła jest wymagane do zmiany hasła.")
			return
		}
		var curHash string
		if err := tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE user_id = $1::uuid`, user.UserID).Scan(&curHash); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania danych użytkownika.", err)
			return
		}
		if !VerifyPassword(*req.CurrentPassword, curHash) {
			httpx.WriteError(w, http.StatusBadRequest, "Aktualne hasło jest nieprawidłowe.")
			return
		}
		newHash := HashPassword(newPass)
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, newHash, user.UserID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd aktualizacji hasła.", err)
			return
		}
		// Revoke all other active sessions on password change.
		if _, err := tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id = $1::uuid AND token_hash <> $2`, user.UserID, user.TokenHash); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd unieważniania pozostałych sesji.", err)
			return
		}
	}

	var savedUISettings map[string]any
	if req.UISettings != nil {
		uiBytes, err := json.Marshal(req.UISettings)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowe ustawienia interfejsu.")
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET ui_settings = $1::jsonb, updated_at = CURRENT_TIMESTAMP WHERE user_id = $2::uuid`, string(uiBytes), user.UserID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu ustawień interfejsu.", err)
			return
		}
		savedUISettings = req.UISettings
	} else {
		var uiRaw []byte
		if err := tx.QueryRow(ctx, `SELECT COALESCE(ui_settings, '{}'::jsonb) FROM users WHERE user_id = $1::uuid`, user.UserID).Scan(&uiRaw); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu ustawień interfejsu.", err)
			return
		}
		if err := json.Unmarshal(uiRaw, &savedUISettings); err != nil || savedUISettings == nil {
			savedUISettings = map[string]any{}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zatwierdzania ustawień.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"message":     "Ustawienia konta zostały zapisane.",
		"user":        updatedUser,
		"ui_settings": savedUISettings,
	})
}
