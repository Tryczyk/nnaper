package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/pbkdf2"

	"nnaper/internal/httpx"
)

const (
	SessionCookieName = "nnaper_session"
	CSRFCookieName    = "nnaper_csrf"
	LegacyCookieName  = "token"

	RoleUser  = "user"
	RoleAdmin = "admin"

	CurrentTermsVersion = "2026-12-18"

	AuthMethodCookie = "cookie"
	AuthMethodBearer = "bearer"

	pbkdf2CurrentIterations = 600000
	pbkdf2LegacyIterations  = 100000
	minPasswordLen          = 8
	maxPasswordLen          = 128
	maxAvatarDataURLLen     = 750 * 1024 // ~512KB binary image in base64
)

// dummyPasswordHash is verified on login when the user does not exist to prevent timing enumeration.
var dummyPasswordHash = HashPassword("nnaper-dummy-timing-shield-2026!")

type User struct {
	UserID     string    `json:"user_id"`
	Username   string    `json:"username"`
	Email      *string   `json:"email"`
	AvatarURL  *string   `json:"avatar_url"`
	Role       string    `json:"role"`
	CreatedAt  time.Time `json:"created_at"`
	CSRFToken  string    `json:"-"`
	AuthMethod string    `json:"-"`
	TokenHash  string    `json:"-"`
}

type Profile struct {
	ProfileID   string  `json:"profile_id"`
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	AvatarURL   *string `json:"avatar_url"`
	CreatedAt   string  `json:"created_at"`
	EpochsCount int64   `json:"epochs_count"`
	DaysCount   int64   `json:"days_count"`
}

func HashPassword(password string) string {
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		panic(fmt.Sprintf("crypto/rand failed generating password salt: %v", err))
	}
	salt := hex.EncodeToString(saltBytes)
	key := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2CurrentIterations, 32, sha256.New)
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", pbkdf2CurrentIterations, salt, hex.EncodeToString(key))
}

func VerifyPassword(password, hashed string) bool {
	if hashed == "" || hashed == "placeholder_hash" || len(password) > maxPasswordLen {
		return false
	}
	parts := strings.Split(hashed, "$")
	switch len(parts) {
	case 4:
		// Versioned format: pbkdf2_sha256$<iterations>$<salt>$<hashHex>
		if parts[0] != "pbkdf2_sha256" {
			return false
		}
		iters, err := strconv.Atoi(parts[1])
		if err != nil || iters < 10000 || iters > 5000000 {
			return false
		}
		salt := parts[2]
		expectedHex := parts[3]
		if salt == "" || expectedHex == "" {
			return false
		}
		key := pbkdf2.Key([]byte(password), []byte(salt), iters, 32, sha256.New)
		actualHex := hex.EncodeToString(key)
		return subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) == 1
	case 2:
		// Legacy format: <salt>$<hashHex> (100,000 iterations)
		salt := parts[0]
		expectedHex := parts[1]
		if salt == "" || expectedHex == "" {
			return false
		}
		key := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2LegacyIterations, 32, sha256.New)
		actualHex := hex.EncodeToString(key)
		return subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) == 1
	default:
		return false
	}
}

func NeedsRehash(hashed string) bool {
	return !strings.HasPrefix(hashed, fmt.Sprintf("pbkdf2_sha256$%d$", pbkdf2CurrentIterations))
}

func GenerateToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand failed generating token: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func validatePassword(password string) string {
	if len(password) < minPasswordLen {
		return fmt.Sprintf("Hasło musi mieć co najmniej %d znaków.", minPasswordLen)
	}
	if len(password) > maxPasswordLen {
		return fmt.Sprintf("Hasło nie może przekraczać %d znaków.", maxPasswordLen)
	}
	return ""
}

func validateEmail(email string) bool {
	if len(email) > 254 {
		return false
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	domain := email[at+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func validateAvatarURL(raw string) bool {
	if raw == "" {
		return true
	}
	if strings.HasPrefix(raw, "data:image/png;base64,") ||
		strings.HasPrefix(raw, "data:image/jpeg;base64,") ||
		strings.HasPrefix(raw, "data:image/webp;base64,") {
		return len(raw) <= maxAvatarDataURLLen
	}
	if strings.HasPrefix(raw, "https://") && len(raw) <= 2048 && !strings.ContainsAny(raw, " \t\r\n\"'<>") {
		return true
	}
	return false
}

type contextKey string

const (
	UserContextKey     contextKey = "nnaper_auth_user"
	authCheckedCtxKey  contextKey = "nnaper_auth_checked"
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
	err := pool.QueryRow(ctx, `
		SELECT u.user_id::text, u.username, u.email, u.avatar_url, COALESCE(u.role, 'user'), u.created_at, s.csrf_token
		FROM user_sessions s
		JOIN users u ON s.user_id = u.user_id
		WHERE s.token_hash = $1 AND s.expires_at > CURRENT_TIMESTAMP
	`, tokenHash).Scan(&u.UserID, &u.Username, &email, &avatar, &u.Role, &u.CreatedAt, &u.CSRFToken)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	u.Email = email
	u.AvatarURL = avatar
	u.TokenHash = tokenHash
	return &u, nil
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

type ServiceOptions struct {
	CookieSecure           bool
	SessionTTL             time.Duration
	AdminBootstrapUsername string
	OnUserDataChanged      func(userID string)
}

type Service struct {
	pool              *pgxpool.Pool
	cookieSecure      bool
	sessionTTL        time.Duration
	adminBootstrap    string
	onUserDataChanged func(userID string)
}

func NewService(pool *pgxpool.Pool, opts ...ServiceOptions) *Service {
	s := &Service{
		pool:       pool,
		sessionTTL: 30 * 24 * time.Hour,
	}
	if len(opts) > 0 {
		o := opts[0]
		s.cookieSecure = o.CookieSecure
		if o.SessionTTL > 0 {
			s.sessionTTL = o.SessionTTL
		}
		s.adminBootstrap = strings.TrimSpace(o.AdminBootstrapUsername)
		s.onUserDataChanged = o.OnUserDataChanged
	}
	return s
}

// EnsureBootstrapAdmin promotes the configured ADMIN_BOOTSTRAP_USERNAME to admin role if it already exists.
func (s *Service) EnsureBootstrapAdmin(ctx context.Context) {
	if s.adminBootstrap == "" || s.pool == nil {
		return
	}
	tag, err := s.pool.Exec(ctx, `UPDATE users SET role = 'admin', updated_at = CURRENT_TIMESTAMP WHERE LOWER(username) = LOWER($1) AND role <> 'admin'`, s.adminBootstrap)
	if err != nil {
		log.Printf("[AUTH WARNING] Failed to bootstrap admin role for %q: %v", s.adminBootstrap, err)
		return
	}
	if tag.RowsAffected() > 0 {
		log.Printf("[AUTH] Nadano rolę administratora kontu %q (ADMIN_BOOTSTRAP_USERNAME).", s.adminBootstrap)
	}
}

func (s *Service) setSessionCookies(w http.ResponseWriter, rawToken, csrfToken string) {
	maxAge := int(s.sessionTTL.Seconds())
	expires := time.Now().Add(s.sessionTTL)

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    csrfToken,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: false,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) clearSessionCookies(w http.ResponseWriter) {
	for _, name := range []string{SessionCookieName, CSRFCookieName, LegacyCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			Expires:  time.Unix(0, 0),
			MaxAge:   -1,
			HttpOnly: name != CSRFCookieName,
			Secure:   s.cookieSecure,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

func sanitizeSessionMeta(deviceName, platform string) (string, string) {
	trimmedName := strings.TrimSpace(deviceName)
	if runes := []rune(trimmedName); len(runes) > 128 {
		trimmedName = string(runes[:128])
	}

	normalizedPlatform := strings.ToLower(strings.TrimSpace(platform))
	switch normalizedPlatform {
	case "web", "android", "ios":
	default:
		normalizedPlatform = "web"
	}
	return trimmedName, normalizedPlatform
}

func (s *Service) createSessionWithMeta(ctx context.Context, userID, deviceName, platform string) (rawToken, csrfToken string, err error) {
	rawToken = GenerateToken()
	csrfToken = GenerateToken()
	tokenHash := HashToken(rawToken)
	expiresAt := time.Now().UTC().Add(s.sessionTTL)
	cleanDevice, cleanPlatform := sanitizeSessionMeta(deviceName, platform)

	_, err = s.pool.Exec(ctx, `
		INSERT INTO user_sessions (token_hash, user_id, csrf_token, expires_at, device_name, platform, last_seen_at)
		VALUES ($1, $2::uuid, $3, $4, $5, $6, CURRENT_TIMESTAMP)
	`, tokenHash, userID, csrfToken, expiresAt, cleanDevice, cleanPlatform)
	if err != nil {
		return "", "", err
	}
	return rawToken, csrfToken, nil
}

func (s *Service) createSession(ctx context.Context, userID string) (rawToken, csrfToken string, err error) {
	return s.createSessionWithMeta(ctx, userID, "", "web")
}

func (s *Service) notifyDataChanged(userID string) {
	if s.onUserDataChanged != nil && userID != "" {
		s.onUserDataChanged(userID)
	}
}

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
			"user_id":    userID,
			"username":   username,
			"email":      normalizedEmail,
			"avatar_url": avatarURL,
			"role":       role,
		},
	})
}

func (s *Service) HandleLogin(w http.ResponseWriter, r *http.Request) {
	type reqBody struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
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
	var pwHash string
	err := s.pool.QueryRow(ctx, `
		SELECT user_id::text, username, email, password_hash, avatar_url, COALESCE(role, 'user'), created_at
		FROM users
		WHERE LOWER(username) = LOWER($1) OR (email IS NOT NULL AND LOWER(email) = LOWER($1))
	`, ident).Scan(&u.UserID, &u.Username, &u.Email, &pwHash, &u.AvatarURL, &u.Role, &u.CreatedAt)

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
		httpx.WriteError(w, http.StatusUnauthorized, "Nieprawidłowa nazwa użytkownika lub hasło.")
		return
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

	s.setSessionCookies(w, rawToken, csrfToken)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"token":      rawToken,
		"csrf_token": csrfToken,
		"user": map[string]any{
			"user_id":    u.UserID,
			"username":   u.Username,
			"email":      u.Email,
			"avatar_url": u.AvatarURL,
			"role":       u.Role,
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
			"user_id":    user.UserID,
			"username":   user.Username,
			"email":      user.Email,
			"avatar_url": user.AvatarURL,
			"role":       user.Role,
		},
	})
}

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

func (s *Service) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if rawToken := ExtractToken(r); rawToken != "" {
		if _, err := s.pool.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash = $1`, HashToken(rawToken)); err != nil {
			log.Printf("[AUTH WARNING] Failed to revoke session on logout: %v", err)
		}
	}
	s.clearSessionCookies(w)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Service) HandleListProfiles(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT
			p.profile_id::text,
			p.user_id::text,
			p.name,
			p.avatar_url,
			p.created_at,
			COALESCE(p.epochs_count, 0) AS epochs_count,
			COALESCE(p.days_count, 0) AS days_count
		FROM profiles p
		WHERE p.user_id = $1::uuid
		ORDER BY p.created_at ASC
	`, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profili.", err)
		return
	}
	defer rows.Close()

	list := make([]Profile, 0)
	for rows.Next() {
		var p Profile
		var t time.Time
		if err := rows.Scan(&p.ProfileID, &p.UserID, &p.Name, &p.AvatarURL, &t, &p.EpochsCount, &p.DaysCount); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu profili.", err)
			return
		}
		p.CreatedAt = t.UTC().Format(time.RFC3339)
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji profili.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, list)
}

func (s *Service) HandleCreateProfile(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	type reqBody struct {
		Name string `json:"name"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 64 {
		httpx.WriteError(w, http.StatusBadRequest, "Nazwa profilu musi mieć od 1 do 64 znaków.")
		return
	}

	var p Profile
	var t time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO profiles (user_id, name)
		VALUES ($1::uuid, $2)
		RETURNING profile_id::text, user_id::text, name, avatar_url, created_at
	`, user.UserID, name).Scan(&p.ProfileID, &p.UserID, &p.Name, &p.AvatarURL, &t)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			httpx.WriteError(w, http.StatusConflict, "Profil o takiej nazwie już istnieje.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd tworzenia profilu.", err)
		return
	}

	p.CreatedAt = t.UTC().Format(time.RFC3339)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"status":  "ok",
		"profile": p,
	})
}

func (s *Service) HandleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	profileID := strings.TrimSpace(chi.URLParam(r, "profile_id"))
	if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	ctx := r.Context()
	var ownerID string
	var unlinkErr error
	if user.Role == RoleAdmin {
		unlinkErr = s.pool.QueryRow(ctx, `
			UPDATE profiles SET user_id = NULL
			WHERE profile_id = $1::uuid AND user_id IS NOT NULL
			RETURNING COALESCE(
				(SELECT p2.user_id::text FROM profiles p2 WHERE p2.profile_id = $1::uuid),
				$2
			)
		`, profileID, user.UserID).Scan(&ownerID)
	} else {
		unlinkErr = s.pool.QueryRow(ctx, `
			UPDATE profiles SET user_id = NULL
			WHERE profile_id = $1::uuid AND user_id = $2::uuid
			RETURNING $2::text
		`, profileID, user.UserID).Scan(&ownerID)
	}

	if unlinkErr != nil {
		if errors.Is(unlinkErr, pgx.ErrNoRows) {
			var exists bool
			_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid)`, profileID).Scan(&exists)
			if !exists {
				httpx.WriteError(w, http.StatusNotFound, "Profil nie istnieje lub został już usunięty.")
			} else {
				httpx.WriteError(w, http.StatusForbidden, "Brak uprawnień do usunięcia tego profilu.")
			}
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd bazy danych podczas usuwania profilu.", unlinkErr)
		return
	}

	s.notifyDataChanged(ownerID)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": "Profil oraz powiązane z nim ślady zostały usunięte.",
	})

	// Asynchronicznie bezpiecznie usuwamy powiązane epoki i rekord profilu.
	go func(pID, affectedUserID string) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()

		tx, err := s.pool.Begin(bgCtx)
		if err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd rozpoczęcia transakcji dla profilu %s: %v", pID, err)
			return
		}
		defer tx.Rollback(bgCtx)

		if _, err := tx.Exec(bgCtx, `DELETE FROM epochs WHERE profile_id = $1::uuid`, pID); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd kasowania epochs dla profilu %s: %v", pID, err)
			return
		}
		if _, err := tx.Exec(bgCtx, `DELETE FROM profiles WHERE profile_id = $1::uuid`, pID); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd kasowania profilu %s: %v", pID, err)
			return
		}
		if err := tx.Commit(bgCtx); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd zatwierdzania usunięcia profilu %s: %v", pID, err)
			return
		}

		s.notifyDataChanged(affectedUserID)
		log.Printf("[DELETE PROFILE BG] Pomyślnie wyczyszczono dane profilu %s w tle.", pID)
	}(profileID, ownerID)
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

func (s *Service) HandleGetStats(w http.ResponseWriter, r *http.Request) {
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
	profileID := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("refresh") == "true"

	specificProfile := !httpx.IsBlankParam(profileID)
	if specificProfile {
		if !httpx.IsValidUUID(profileID) {
			httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
			return
		}
		// Ownership verification prevents cross-user IDOR stats corruption!
		var nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon *float64
		var statsUpdatedAt *time.Time
		var pEpochs, pDays int64
		var pMaxSpeed, pAvgSpeed, pTotalKM, pUniqueKM float64
		var pMinLat, pMaxLat, pMinLon, pMaxLon *float64

		rowErr := s.pool.QueryRow(ctx, `
			SELECT epochs_count, days_count, max_speed_kmh, avg_speed_kmh, total_km, unique_km,
			       min_lat, max_lat, min_lon, max_lon,
			       north_lat, north_lon, south_lat, south_lon, east_lat, east_lon, west_lat, west_lon,
			       stats_updated_at
			FROM profiles
			WHERE profile_id = $1::uuid AND user_id = $2::uuid
		`, profileID, user.UserID).Scan(
			&pEpochs, &pDays, &pMaxSpeed, &pAvgSpeed, &pTotalKM, &pUniqueKM,
			&pMinLat, &pMaxLat, &pMinLon, &pMaxLon,
			&nLat, &nLon, &sLat, &sLon, &eLat, &eLon, &wLat, &wLon,
			&statsUpdatedAt,
		)
		if rowErr != nil {
			if errors.Is(rowErr, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "Nie znaleziono profilu.")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profilu.", rowErr)
			return
		}

		if !force && statsUpdatedAt != nil {
			resp := map[string]any{
				"epochs_count":  pEpochs,
				"days_count":    pDays,
				"max_speed_kmh": pMaxSpeed,
				"avg_speed_kmh": pAvgSpeed,
				"total_km":      pTotalKM,
				"unique_km":     pUniqueKM,
				"min_lat":       pMinLat,
				"max_lat":       pMaxLat,
				"min_lon":       pMinLon,
				"max_lon":       pMaxLon,
			}
			if nLat != nil && nLon != nil {
				resp["north_point"] = map[string]float64{"lat": *nLat, "lon": *nLon}
			}
			if sLat != nil && sLon != nil {
				resp["south_point"] = map[string]float64{"lat": *sLat, "lon": *sLon}
			}
			if eLat != nil && eLon != nil {
				resp["east_point"] = map[string]float64{"lat": *eLat, "lon": *eLon}
			}
			if wLat != nil && wLon != nil {
				resp["west_point"] = map[string]float64{"lat": *wLat, "lon": *wLon}
			}
			httpx.WriteJSON(w, http.StatusOK, resp)
			return
		}
	}

	var whereProfile string
	var args []any
	if specificProfile {
		whereProfile = "e.profile_id = $1::uuid AND e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $2::uuid)"
		args = []any{profileID, user.UserID}
	} else {
		whereProfile = "e.profile_id IN (SELECT profile_id FROM profiles WHERE user_id = $1::uuid)"
		args = []any{user.UserID}
	}

	// Global geodesic calculations: ST_Length(geom_line::geography) and latitude-normalized ~25m cells,
	// with UTC day grouping matching internal/dates.
	query := fmt.Sprintf(`
		WITH filtered AS (
			SELECT
				e.timestamp,
				e.geom AS pt_raw,
				COALESCE(e.geom_snapped, e.geom) AS pt,
				e.geom_snapped,
				e.geom_line,
				COALESCE(e.speed_kmh, 0) AS speed_kmh
			FROM epochs e
			WHERE %s
		),
		unique_cells AS (
			SELECT DISTINCT
				floor(ST_X(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cx,
				floor(ST_Y(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cy,
				cos(radians(ST_Y(geom_snapped))) AS lat_cos
			FROM filtered
			WHERE geom_snapped IS NOT NULL
			  AND ST_Y(geom_snapped) BETWEEN -85.0 AND 85.0
		)
		SELECT
			count(*) AS epochs_count,
			count(DISTINCT (timestamp AT TIME ZONE 'UTC')::date) AS days_count,
			COALESCE(round(max(speed_kmh)::numeric, 2), 0) AS max_speed_kmh,
			COALESCE(round(avg(speed_kmh)::numeric, 2), 0) AS avg_speed_kmh,
			COALESCE(round((sum(ST_Length(geom_line::geography)) / 1000.0)::numeric, 2), 0) AS snapped_total_km,
			COALESCE((SELECT round((sum(0.025 * GREATEST(lat_cos, 0.1)))::numeric, 2) FROM unique_cells), 0) AS unique_km,
			round(min(ST_Y(pt_raw))::numeric, 6) AS min_lat,
			round(max(ST_Y(pt_raw))::numeric, 6) AS max_lat,
			round(min(ST_X(pt_raw))::numeric, 6) AS min_lon,
			round(max(ST_X(pt_raw))::numeric, 6) AS max_lon,
			max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]) AS north_pt,
			min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]) AS south_pt,
			max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]) AS east_pt,
			min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]) AS west_pt
		FROM filtered;
	`, whereProfile)

	var epochsCount, daysCount int64
	var maxSpeed, avgSpeed, totalKM, uniqueKM float64
	var minLat, maxLat, minLon, maxLon *float64
	var northPt, southPt, eastPt, westPt []float64

	if err := s.pool.QueryRow(ctx, query, args...).Scan(
		&epochsCount,
		&daysCount,
		&maxSpeed,
		&avgSpeed,
		&totalKM,
		&uniqueKM,
		&minLat,
		&maxLat,
		&minLon,
		&maxLon,
		&northPt,
		&southPt,
		&eastPt,
		&westPt,
	); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd obliczania statystyk konta.", err)
		return
	}

	if totalKM == 0 && epochsCount > 1 {
		fallbackDistQuery := fmt.Sprintf(`
			WITH ordered AS (
				SELECT
					COALESCE(e.geom_snapped, e.geom) AS pt,
					LAG(COALESCE(e.geom_snapped, e.geom)) OVER (PARTITION BY e.profile_id, (e.timestamp AT TIME ZONE 'UTC')::date ORDER BY e.timestamp ASC) AS prev_pt
				FROM epochs e
				WHERE %s
			)
			SELECT COALESCE(round((sum(ST_Distance(pt::geography, prev_pt::geography)) / 1000.0)::numeric, 2), 0)
			FROM ordered
			WHERE prev_pt IS NOT NULL AND ST_Distance(pt::geography, prev_pt::geography) < 2000;
		`, whereProfile)
		if err := s.pool.QueryRow(ctx, fallbackDistQuery, args...).Scan(&totalKM); err != nil {
			log.Printf("[AUTH STATS WARNING] Fallback distance query failed: %v", err)
		}
	}

	if uniqueKM > totalKM && totalKM > 0 {
		totalKM = uniqueKM
	}

	if specificProfile {
		var nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon *float64
		if len(northPt) == 2 {
			nLat, nLon = &northPt[0], &northPt[1]
		}
		if len(southPt) == 2 {
			sLat, sLon = &southPt[0], &southPt[1]
		}
		if len(eastPt) == 2 {
			eLat, eLon = &eastPt[1], &eastPt[0]
		}
		if len(westPt) == 2 {
			wLat, wLon = &westPt[1], &westPt[0]
		}
		if _, err := s.pool.Exec(ctx, `
			UPDATE profiles
			SET epochs_count = $1, days_count = $2, max_speed_kmh = $3, avg_speed_kmh = $4,
			    total_km = $5, unique_km = $6, min_lat = $7, max_lat = $8, min_lon = $9, max_lon = $10,
			    north_lat = $11, north_lon = $12, south_lat = $13, south_lon = $14,
			    east_lat = $15, east_lon = $16, west_lat = $17, west_lon = $18,
			    stats_updated_at = NOW()
			WHERE profile_id = $19::uuid AND user_id = $20::uuid
		`, epochsCount, daysCount, maxSpeed, avgSpeed, totalKM, uniqueKM,
			minLat, maxLat, minLon, maxLon,
			nLat, nLon, sLat, sLon, eLat, eLon, wLat, wLon,
			profileID, user.UserID,
		); err != nil {
			log.Printf("[AUTH STATS WARNING] Failed caching stats for profile %s: %v", profileID, err)
		}
	}

	resp := map[string]any{
		"epochs_count":  epochsCount,
		"days_count":    daysCount,
		"max_speed_kmh": maxSpeed,
		"avg_speed_kmh": avgSpeed,
		"total_km":      totalKM,
		"unique_km":     uniqueKM,
		"min_lat":       minLat,
		"max_lat":       maxLat,
		"min_lon":       minLon,
		"max_lon":       maxLon,
	}
	if len(northPt) == 2 {
		resp["north_point"] = map[string]float64{"lat": northPt[0], "lon": northPt[1]}
	}
	if len(southPt) == 2 {
		resp["south_point"] = map[string]float64{"lat": southPt[0], "lon": southPt[1]}
	}
	if len(eastPt) == 2 {
		resp["east_point"] = map[string]float64{"lat": eastPt[1], "lon": eastPt[0]}
	}
	if len(westPt) == 2 {
		resp["west_point"] = map[string]float64{"lat": westPt[1], "lon": westPt[0]}
	}

	httpx.WriteJSON(w, http.StatusOK, resp)
}

type LayerPreset struct {
	PresetID  string         `json:"preset_id"`
	Name      string         `json:"name"`
	IsDefault bool           `json:"is_default"`
	Config    map[string]any `json:"config"`
	CreatedAt string         `json:"created_at"`
}

func (s *Service) HandleListPresets(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}

	list := make([]LayerPreset, 0)
	if user != nil {
		rows, err := s.pool.Query(r.Context(), `
			SELECT preset_id::text, name, config, created_at
			FROM layer_presets
			WHERE user_id = $1::uuid
			ORDER BY created_at ASC
		`, user.UserID)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania presetów.", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var p LayerPreset
			var cfgRaw []byte
			var t time.Time
			if err := rows.Scan(&p.PresetID, &p.Name, &cfgRaw, &t); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu presetu.", err)
				return
			}
			if err := json.Unmarshal(cfgRaw, &p.Config); err != nil || p.Config == nil {
				p.Config = map[string]any{}
			}
			p.CreatedAt = t.UTC().Format(time.RFC3339)
			list = append(list, p)
		}
		if err := rows.Err(); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu presetów.", err)
			return
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"presets": list,
	})
}

func (s *Service) HandleSavePreset(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	type reqBody struct {
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 120 {
		httpx.WriteError(w, http.StatusBadRequest, "Nazwa presetu musi mieć od 1 do 120 znaków.")
		return
	}
	if req.Config == nil {
		req.Config = map[string]any{}
	}

	cfgBytes, err := json.Marshal(req.Config)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowa konfiguracja presetu.")
		return
	}

	var presetID string
	var createdAt time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO layer_presets (user_id, name, config)
		VALUES ($1::uuid, $2, $3::jsonb)
		ON CONFLICT (user_id, name) DO UPDATE
		SET config = EXCLUDED.config
		RETURNING preset_id::text, created_at
	`, user.UserID, name, string(cfgBytes)).Scan(&presetID, &createdAt)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu presetu.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"preset": LayerPreset{
			PresetID:  presetID,
			Name:      name,
			Config:    req.Config,
			CreatedAt: createdAt.UTC().Format(time.RFC3339),
		},
	})
}

func (s *Service) HandleDeletePreset(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	presetID := strings.TrimSpace(chi.URLParam(r, "preset_id"))
	if !httpx.IsValidUUID(presetID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator presetu.")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `DELETE FROM layer_presets WHERE preset_id = $1::uuid AND user_id = $2::uuid`, presetID, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania presetu.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Preset nie istnieje.")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
