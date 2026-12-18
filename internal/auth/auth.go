package auth

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"net/http"
	"strings"
	"time"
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
	UserID      string    `json:"user_id"`
	Username    string    `json:"username"`
	Email       *string   `json:"email"`
	AvatarURL   *string   `json:"avatar_url"`
	Role        string    `json:"role"`
	TOTPEnabled bool      `json:"totp_enabled"`
	CreatedAt   time.Time `json:"created_at"`
	CSRFToken   string    `json:"-"`
	AuthMethod  string    `json:"-"`
	TokenHash   string    `json:"-"`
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
