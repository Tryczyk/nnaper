package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"net/http"
	"nnaper/internal/httpx"
	"strings"
)

type contextKey string

const (
	UserContextKey    contextKey = "nnaper_auth_user"
	authCheckedCtxKey contextKey = "nnaper_auth_checked"
)

func UserFromContext(ctx context.Context) *User {
	if ctx == nil {
		return nil
	}
	if u, ok := ctx.Value(UserContextKey).(*User); ok {
		return u
	}
	return nil
}

// ExtractTokenWithMethod extracts a session token strictly from Authorization: Bearer or the HttpOnly cookie.
// Query string ?token= is intentionally rejected to prevent token leakage in logs and browser history.
func ExtractTokenWithMethod(r *http.Request) (string, string) {
	if r == nil {
		return "", ""
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "bearer ") {
		if t := strings.TrimSpace(authHeader[7:]); t != "" {
			return t, AuthMethodBearer
		}
	}
	if cookie, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		return strings.TrimSpace(cookie.Value), AuthMethodCookie
	}
	return "", ""
}

func ExtractToken(r *http.Request) string {
	t, _ := ExtractTokenWithMethod(r)
	return t
}

func AuthMiddleware(pool *pgxpool.Pool, required bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Avoid querying the DB twice when RequireAuth sits inside optional AuthMiddleware.
			if checked, _ := r.Context().Value(authCheckedCtxKey).(bool); checked {
				if UserFromContext(r.Context()) == nil && required {
					httpx.WriteError(w, http.StatusUnauthorized, "Wymagana autoryzacja.")
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			token, method := ExtractTokenWithMethod(r)
			ctx := context.WithValue(r.Context(), authCheckedCtxKey, true)
			if token != "" {
				user, err := GetUserFromToken(ctx, pool, token)
				if err != nil {
					httpx.WriteError(w, http.StatusInternalServerError, "Błąd weryfikacji sesji.", err)
					return
				}
				if user != nil {
					user.AuthMethod = method
					ctx = context.WithValue(ctx, UserContextKey, user)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
			}

			if required {
				httpx.WriteError(w, http.StatusUnauthorized, "Wymagana autoryzacja.")
				return
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func RequireAuth(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return AuthMiddleware(pool, true)
}

func RequireAdmin() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := UserFromContext(r.Context())
			if u == nil {
				httpx.WriteError(w, http.StatusUnauthorized, "Wymagana autoryzacja.")
				return
			}
			if u.Role != RoleAdmin {
				httpx.WriteError(w, http.StatusForbidden, "Wymagane uprawnienia administratora.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRFMiddleware enforces matching X-CSRF-Token on state-changing requests authenticated via HttpOnly cookie.
// Requests authenticated via Authorization: Bearer are exempt because browsers do not attach Bearer headers automatically.
func CSRFMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		u := UserFromContext(r.Context())
		if u == nil || u.AuthMethod != AuthMethodCookie {
			next.ServeHTTP(w, r)
			return
		}

		hdr := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
		if hdr == "" || u.CSRFToken == "" || subtle.ConstantTimeCompare([]byte(hdr), []byte(u.CSRFToken)) != 1 {
			httpx.WriteError(w, http.StatusForbidden, "Nieprawidłowy lub brakujący token CSRF.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func CleanupExpiredSessions(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	tag, err := pool.Exec(ctx, `DELETE FROM user_sessions WHERE expires_at < CURRENT_TIMESTAMP`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func GetUserFromToken(ctx context.Context, pool *pgxpool.Pool, rawToken string) (*User, error) {
	if rawToken == "" || pool == nil {
		return nil, nil
	}

	tokenHash := HashToken(rawToken)
	var u User
	var email, avatar *string
	var stale bool
	err := pool.QueryRow(ctx, `
		SELECT u.user_id::text, u.username, u.email, u.avatar_url, COALESCE(u.role, 'user'), COALESCE(u.totp_enabled, FALSE), u.created_at, s.csrf_token,
		       s.last_seen_at < CURRENT_TIMESTAMP - INTERVAL '10 minutes'
		FROM user_sessions s
		JOIN users u ON s.user_id = u.user_id
		WHERE s.token_hash = $1 AND s.expires_at > CURRENT_TIMESTAMP
	`, tokenHash).Scan(&u.UserID, &u.Username, &email, &avatar, &u.Role, &u.TOTPEnabled, &u.CreatedAt, &u.CSRFToken, &stale)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if stale {
		touchSession(ctx, pool, tokenHash)
	}
	u.Email = email
	u.AvatarURL = avatar
	u.TokenHash = tokenHash
	return &u, nil
}

// touchSession records activity and extends the session by its original lifetime, at most one year from login.
// Both dates always move together, so expires_at - last_seen_at stays equal to the configured lifetime.
// The WHERE clause lets only one of many parallel requests do the write.
func touchSession(ctx context.Context, pool *pgxpool.Pool, tokenHash string) {
	if _, err := pool.Exec(ctx, `
		UPDATE user_sessions
		SET expires_at = LEAST(CURRENT_TIMESTAMP + (expires_at - last_seen_at), GREATEST(expires_at, created_at + INTERVAL '1 year')),
		    last_seen_at = CURRENT_TIMESTAMP
		WHERE token_hash = $1 AND last_seen_at < CURRENT_TIMESTAMP - INTERVAL '10 minutes'
	`, tokenHash); err != nil && ctx.Err() == nil {
		log.Printf("[AUTH WARNING] Failed to extend session: %v", err)
	}
}

// GetAuthUserID resolves the authenticated user ID from context or Authorization: Bearer header.
// Legacy query-string tokens are ignored.
func GetAuthUserID(ctx context.Context, pool *pgxpool.Pool, _ string, authHeader string) string {
	if u := UserFromContext(ctx); u != nil {
		return u.UserID
	}
	authHeader = strings.TrimSpace(authHeader)
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "bearer ") {
		t := strings.TrimSpace(authHeader[7:])
		if t != "" {
			if user, err := GetUserFromToken(ctx, pool, t); err == nil && user != nil {
				return user.UserID
			}
		}
	}
	return ""
}

func ResolveUser(r *http.Request, pool *pgxpool.Pool) (*User, error) {
	if u := UserFromContext(r.Context()); u != nil {
		return u, nil
	}
	token, method := ExtractTokenWithMethod(r)
	if token == "" {
		return nil, nil
	}
	u, err := GetUserFromToken(r.Context(), pool, token)
	if err != nil || u == nil {
		return nil, err
	}
	u.AuthMethod = method
	return u, nil
}
