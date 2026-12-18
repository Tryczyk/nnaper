package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/pbkdf2"
)

func TestHashAndVerifyPassword(t *testing.T) {
	passwords := []string{
		"superSecret123!",
		"TrudneHaslo#2026",
		"  leadingAndTrailingSpaces  ",
	}

	for _, p := range passwords {
		hashed := HashPassword(p)
		if !strings.HasPrefix(hashed, "pbkdf2_sha256$600000$") {
			t.Fatalf("expected versioned 600k hash prefix, got %q", hashed)
		}
		if NeedsRehash(hashed) {
			t.Fatalf("fresh hash should not need rehash")
		}
		if !VerifyPassword(p, hashed) {
			t.Errorf("VerifyPassword failed for %q", p)
		}
		if VerifyPassword(p+"wrong", hashed) {
			t.Errorf("VerifyPassword accepted wrong password")
		}
	}

	// Legacy 100k hash remains verifiable and triggers rehash
	legacySalt := "0123456789abcdef0123456789abcdef"
	legacyKey := pbkdf2.Key([]byte("legacyPass99"), []byte(legacySalt), pbkdf2LegacyIterations, 32, sha256.New)
	legacyHash := legacySalt + "$" + hex.EncodeToString(legacyKey)
	if !VerifyPassword("legacyPass99", legacyHash) {
		t.Fatal("legacy 100k hash must still verify")
	}
	if !NeedsRehash(legacyHash) {
		t.Fatal("legacy 100k hash should be flagged for rehash")
	}

	// Backdoor placeholder_hash must ALWAYS fail
	if VerifyPassword("", "placeholder_hash") || VerifyPassword("anything", "placeholder_hash") {
		t.Fatal("placeholder_hash must never verify")
	}
}

func TestHashPasswordSaltUnique(t *testing.T) {
	p := "identicalPassword123"
	if HashPassword(p) == HashPassword(p) {
		t.Fatal("HashPassword produced duplicate salt/hash")
	}
}

func TestGenerateAndHashToken(t *testing.T) {
	t1 := GenerateToken()
	t2 := GenerateToken()
	if len(t1) < 32 || t1 == t2 {
		t.Fatalf("expected unique >=32-char tokens, got %q and %q", t1, t2)
	}
	h := HashToken(t1)
	if len(h) != 64 || h == t1 {
		t.Fatalf("expected 64-char SHA-256 hex digest, got %q", h)
	}
}

func TestExtractTokenRejectsQueryString(t *testing.T) {
	expected := "test-token-12345"

	// 1. Authorization: Bearer
	req1 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req1.Header.Set("Authorization", "Bearer "+expected)
	if tok, method := ExtractTokenWithMethod(req1); tok != expected || method != AuthMethodBearer {
		t.Errorf("Bearer extraction failed: got (%q, %q)", tok, method)
	}

	// 2. HttpOnly session cookie
	req2 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req2.AddCookie(&http.Cookie{Name: SessionCookieName, Value: expected})
	if tok, method := ExtractTokenWithMethod(req2); tok != expected || method != AuthMethodCookie {
		t.Errorf("Cookie extraction failed: got (%q, %q)", tok, method)
	}

	// 3. Query string MUST BE REJECTED
	req3 := httptest.NewRequest(http.MethodGet, "/api/test?token="+expected, nil)
	if tok := ExtractToken(req3); tok != "" {
		t.Errorf("query ?token= must be rejected, got %q", tok)
	}

	// 4. Legacy cookie name MUST BE REJECTED
	req4 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req4.AddCookie(&http.Cookie{Name: LegacyCookieName, Value: expected})
	if tok := ExtractToken(req4); tok != "" {
		t.Errorf("legacy cookie must not be accepted, got %q", tok)
	}
}

func TestCSRFMiddleware(t *testing.T) {
	okHandler := CSRFMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cookieUser := &User{
		UserID:     "11111111-2222-3333-4444-555555555555",
		Role:       RoleUser,
		AuthMethod: AuthMethodCookie,
		CSRFToken:  "valid-csrf-secret",
	}

	// POST with cookie and missing CSRF -> 403
	req1 := httptest.NewRequest(http.MethodPost, "/api/test", nil)
	req1 = req1.WithContext(context.WithValue(req1.Context(), UserContextKey, cookieUser))
	rec1 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing CSRF, got %d", rec1.Code)
	}

	// POST with cookie and matching CSRF -> 200
	req2 := httptest.NewRequest(http.MethodPost, "/api/test", nil)
	req2.Header.Set("X-CSRF-Token", "valid-csrf-secret")
	req2 = req2.WithContext(context.WithValue(req2.Context(), UserContextKey, cookieUser))
	rec2 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid CSRF, got %d", rec2.Code)
	}

	// POST with Bearer auth -> exempt -> 200
	bearerUser := &User{UserID: "11111111-2222-3333-4444-555555555555", AuthMethod: AuthMethodBearer}
	req3 := httptest.NewRequest(http.MethodPost, "/api/test", nil)
	req3 = req3.WithContext(context.WithValue(req3.Context(), UserContextKey, bearerUser))
	rec3 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for Bearer auth, got %d", rec3.Code)
	}
}

func TestRequireAdmin(t *testing.T) {
	handler := RequireAdmin()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Regular user even named "admin" MUST get 403
	fakeAdmin := &User{UserID: "u1", Username: "admin", Role: RoleUser}
	req1 := httptest.NewRequest(http.MethodPost, "/api/osm/update/trigger", nil)
	req1 = req1.WithContext(context.WithValue(req1.Context(), UserContextKey, fakeAdmin))
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("user named 'admin' with role=user must get 403, got %d", rec1.Code)
	}

	// Real admin role gets 200
	realAdmin := &User{UserID: "u2", Username: "ops", Role: RoleAdmin}
	req2 := httptest.NewRequest(http.MethodPost, "/api/osm/update/trigger", nil)
	req2 = req2.WithContext(context.WithValue(req2.Context(), UserContextKey, realAdmin))
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("role=admin must get 200, got %d", rec2.Code)
	}
}

func TestValidateAvatarURL(t *testing.T) {
	if !validateAvatarURL("data:image/png;base64,iVBORw0KGgo=") {
		t.Fatal("valid png data URL rejected")
	}
	if !validateAvatarURL("https://example.com/avatar.png") {
		t.Fatal("valid https URL rejected")
	}
	for _, bad := range []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"data:image/svg+xml;base64,PHN2Zz4=",
		"http://insecure.example.com/a.png",
	} {
		if validateAvatarURL(bad) {
			t.Errorf("unsafe avatar URL accepted: %q", bad)
		}
	}
}

func TestUserContext(t *testing.T) {
	ctx := context.Background()
	if u := UserFromContext(ctx); u != nil {
		t.Errorf("expected nil user from empty context, got %+v", u)
	}
	testUser := &User{
		UserID:   "11111111-2222-3333-4444-555555555555",
		Username: "tester",
		Role:     RoleUser,
	}
	ctxWithUser := context.WithValue(ctx, UserContextKey, testUser)
	if u := UserFromContext(ctxWithUser); u == nil || u.Username != "tester" {
		t.Errorf("expected tester user, got %+v", u)
	}
}

func TestHandleRegisterRequiresTermsAcceptance(t *testing.T) {
	svc := NewService(nil)
	body := `{"username":"newuser123","password":"StrongPassword123!","terms_accepted":false}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	svc.HandleRegister(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when terms_accepted=false, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestHandleExportAccountRequiresAuth(t *testing.T) {
	svc := NewService(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/auth/account/export", nil)
	rec := httptest.NewRecorder()
	svc.HandleExportAccount(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when unauthenticated, got %d", rec.Code)
	}
}

func TestSanitizeSessionMeta(t *testing.T) {
	name, plat := sanitizeSessionMeta("  Pixel 9 Pro  ", "Android")
	if name != "Pixel 9 Pro" || plat != "android" {
		t.Fatalf("unexpected sanitizeSessionMeta output: %q, %q", name, plat)
	}
	longName := strings.Repeat("ż", 150)
	name2, plat2 := sanitizeSessionMeta(longName, "desktop-unknown")
	if len([]rune(name2)) != 128 || plat2 != "web" {
		t.Fatalf("expected rune len 128 and fallback web platform, got len=%d plat=%q", len([]rune(name2)), plat2)
	}
	_, plat3 := sanitizeSessionMeta("iPhone 16", "iOS")
	if plat3 != "ios" {
		t.Fatalf("expected ios platform, got %q", plat3)
	}
}

func TestHandleListAndRevokeSessionsValidation(t *testing.T) {
	svc := NewService(nil)

	// Unauthenticated list -> 401
	reqList := httptest.NewRequest(http.MethodGet, "/api/auth/sessions", nil)
	recList := httptest.NewRecorder()
	svc.HandleListSessions(recList, reqList)
	if recList.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated list sessions, got %d", recList.Code)
	}

	// Unauthenticated revoke -> 401
	reqRevokeNoAuth := httptest.NewRequest(http.MethodDelete, "/api/auth/sessions/11111111-2222-3333-4444-555555555555", nil)
	recRevokeNoAuth := httptest.NewRecorder()
	svc.HandleRevokeSession(recRevokeNoAuth, reqRevokeNoAuth)
	if recRevokeNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated revoke session, got %d", recRevokeNoAuth.Code)
	}

	// Authenticated with invalid session UUID -> 400
	r := chi.NewRouter()
	r.Delete("/api/auth/sessions/{session_id}", svc.HandleRevokeSession)
	reqInvalid := httptest.NewRequest(http.MethodDelete, "/api/auth/sessions/not-a-uuid", nil)
	ctx := context.WithValue(reqInvalid.Context(), UserContextKey, &User{
		UserID:   "11111111-2222-3333-4444-555555555555",
		Username: "tester",
		Role:     RoleUser,
	})
	recInvalid := httptest.NewRecorder()
	r.ServeHTTP(recInvalid, reqInvalid.WithContext(ctx))
	if recInvalid.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid session UUID, got %d (%s)", recInvalid.Code, recInvalid.Body.String())
	}
}
