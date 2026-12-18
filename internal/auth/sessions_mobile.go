package auth

import (
	"errors"
	"net/http"
	"time"

	"nnaper/internal/httpx"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type sessionInfo struct {
	SessionID  string    `json:"session_id"`
	DeviceName string    `json:"device_name"`
	Platform   string    `json:"platform"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

// HandleListSessions returns active (non-expired) sessions for the authenticated user
// without exposing token hashes or CSRF tokens.
func (s *Service) HandleListSessions(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT session_id::text, token_hash, COALESCE(device_name, ''), COALESCE(platform, 'web'),
		       created_at, last_seen_at, expires_at
		FROM user_sessions
		WHERE user_id = $1::uuid AND expires_at > CURRENT_TIMESTAMP
		ORDER BY last_seen_at DESC
	`, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania listy sesji.", err)
		return
	}
	defer rows.Close()

	sessions := make([]sessionInfo, 0)
	for rows.Next() {
		var (
			item      sessionInfo
			tokenHash string
		)
		if err := rows.Scan(
			&item.SessionID,
			&tokenHash,
			&item.DeviceName,
			&item.Platform,
			&item.CreatedAt,
			&item.LastSeenAt,
			&item.ExpiresAt,
		); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu listy sesji.", err)
			return
		}
		item.Current = user.TokenHash != "" && tokenHash == user.TokenHash
		sessions = append(sessions, item)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji sesji.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
	})
}

// HandleRevokeSession revokes a specific session belonging to the authenticated user by session_id.
func (s *Service) HandleRevokeSession(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil || user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}
	sessionID := chi.URLParam(r, "session_id")
	if !httpx.IsValidUUID(sessionID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator sesji.")
		return
	}
	if s.pool == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Brak połączenia z bazą danych.")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM user_sessions
		WHERE user_id = $1::uuid AND session_id = $2::uuid
	`, user.UserID, sessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanej sesji.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania sesji.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono wskazanej sesji.")
		return
	}

	RecordSecurityEvent(r.Context(), s.pool, r, user.UserID, "session_revoked", map[string]any{
		"session_id": sessionID,
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}
