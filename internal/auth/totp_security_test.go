package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nnaper/internal/testdb"
)

func TestTOTPGenerationAndVerification(t *testing.T) {
	// RFC 6238 Appendix B SHA1 test vector: "12345678901234567890" -> Base32 "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	// At unix time 59 -> 8-digit 94287082, 6-digit -> 287082.
	rfcSecret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	rfcTime := time.Unix(59, 0).UTC()
	code, err := GenerateTOTPCode(rfcSecret, rfcTime)
	if err != nil {
		t.Fatalf("GenerateTOTPCode failed: %v", err)
	}
	if code != "287082" {
		t.Fatalf("RFC 6238 vector mismatch: got %s, want 287082", code)
	}
	if !VerifyTOTPCode(rfcSecret, "287082", rfcTime) {
		t.Fatal("VerifyTOTPCode failed on exact step")
	}
	if !VerifyTOTPCode(rfcSecret, "287082", rfcTime.Add(30*time.Second)) {
		t.Fatal("VerifyTOTPCode should accept +1 window")
	}
	if !VerifyTOTPCode(rfcSecret, "287082", rfcTime.Add(-30*time.Second)) {
		t.Fatal("VerifyTOTPCode should accept -1 window")
	}
	if VerifyTOTPCode(rfcSecret, "287082", rfcTime.Add(90*time.Second)) {
		t.Fatal("VerifyTOTPCode should reject out-of-window code")
	}
	if VerifyTOTPCode(rfcSecret, "abcdef", rfcTime) {
		t.Fatal("VerifyTOTPCode should reject non-numeric code")
	}

	sec, err := GenerateTOTPSecret()
	if err != nil || len(sec) < 16 {
		t.Fatalf("GenerateTOTPSecret failed: sec=%q err=%v", sec, err)
	}
	uri := BuildOtpAuthURI("NNAPER", "tester", sec)
	if !strings.HasPrefix(uri, "otpauth://totp/NNAPER:tester?") || !strings.Contains(uri, "secret="+sec) {
		t.Fatalf("unexpected otpauth URI: %s", uri)
	}
}

func TestGenerateBackupCodes(t *testing.T) {
	plain, hashes, err := GenerateBackupCodes(8)
	if err != nil {
		t.Fatalf("GenerateBackupCodes failed: %v", err)
	}
	if len(plain) != 8 || len(hashes) != 8 {
		t.Fatalf("expected 8 codes and 8 hashes, got %d/%d", len(plain), len(hashes))
	}

	if hashBackupCode(strings.ToLower(plain[2])) != hashes[2] {
		t.Fatal("backup code hash must ignore letter case")
	}
}

func TestPasswordChange2FAAndSecurityLog_DB(t *testing.T) {
	pool := testdb.Open(t)
	defer pool.Close()

	ctx := context.Background()
	svc := NewService(pool)
	username := fmt.Sprintf("sec_user_%d", time.Now().UnixNano())

	doJSON := func(method, path string, body any, bearer string, handler http.HandlerFunc) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	// 1. Register user (session 1)
	regRec := doJSON(http.MethodPost, "/api/auth/register", map[string]any{
		"username":       username,
		"password":       "InitialPass123!",
		"terms_accepted": true,
	}, "", svc.HandleRegister)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register failed: %d %s", regRec.Code, regRec.Body.String())
	}
	var regResp map[string]any
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	token1 := regResp["token"].(string)
	userObj := regResp["user"].(map[string]any)
	userID := userObj["user_id"].(string)
	defer func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, userID)
	}()

	// 2. Second login session (session 2)
	login2Rec := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username,
		"password": "InitialPass123!",
	}, "", svc.HandleLogin)
	if login2Rec.Code != http.StatusOK {
		t.Fatalf("login2 failed: %d %s", login2Rec.Code, login2Rec.Body.String())
	}
	var login2Resp map[string]any
	_ = json.Unmarshal(login2Rec.Body.Bytes(), &login2Resp)
	token2 := login2Resp["token"].(string)

	// 3. Change password on token2 and revoke other sessions (token1 should become invalid)
	chgRec := doJSON(http.MethodPost, "/api/auth/password/change", map[string]any{
		"current_password":      "InitialPass123!",
		"new_password":          "UpdatedPass456!",
		"revoke_other_sessions": true,
	}, token2, svc.HandleChangePassword)
	if chgRec.Code != http.StatusOK {
		t.Fatalf("password change failed: %d %s", chgRec.Code, chgRec.Body.String())
	}
	u1, err := GetUserFromToken(ctx, pool, token1)
	if err != nil || u1 != nil {
		t.Fatalf("expected token1 revoked after password change, got user=%v err=%v", u1, err)
	}
	u2, err := GetUserFromToken(ctx, pool, token2)
	if err != nil || u2 == nil {
		t.Fatalf("expected token2 to remain active, got err=%v", err)
	}

	// Old password must fail; new password must work
	oldLoginRec := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username,
		"password": "InitialPass123!",
	}, "", svc.HandleLogin)
	if oldLoginRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old password to be rejected, got %d", oldLoginRec.Code)
	}

	// 4. 2FA Setup & Enable
	setupRec := doJSON(http.MethodPost, "/api/auth/2fa/setup", nil, token2, svc.Handle2FASetup)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("2fa setup failed: %d %s", setupRec.Code, setupRec.Body.String())
	}
	var setupResp struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(setupRec.Body.Bytes(), &setupResp)
	codeNow, err := GenerateTOTPCode(setupResp.Secret, time.Now().UTC())
	if err != nil {
		t.Fatalf("GenerateTOTPCode failed: %v", err)
	}

	enableRec := doJSON(http.MethodPost, "/api/auth/2fa/enable", map[string]any{
		"code": codeNow,
	}, token2, svc.Handle2FAEnable)
	if enableRec.Code != http.StatusOK {
		t.Fatalf("2fa enable failed: %d %s", enableRec.Code, enableRec.Body.String())
	}
	var enableResp struct {
		TOTPEnabled bool     `json:"totp_enabled"`
		BackupCodes []string `json:"backup_codes"`
	}
	_ = json.Unmarshal(enableRec.Body.Bytes(), &enableResp)
	if !enableResp.TOTPEnabled || len(enableResp.BackupCodes) != 8 {
		t.Fatalf("unexpected 2fa enable response: %+v", enableResp)
	}

	// 5. Login without 2FA code must return TOTP_REQUIRED
	noCodeRec := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username,
		"password": "UpdatedPass456!",
	}, "", svc.HandleLogin)
	if noCodeRec.Code != http.StatusUnauthorized || !strings.Contains(noCodeRec.Body.String(), `"totp_required":true`) {
		t.Fatalf("expected 401 totp_required=true, got %d %s", noCodeRec.Code, noCodeRec.Body.String())
	}

	// Login with valid TOTP succeeds
	withTOTP := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username":  username,
		"password":  "UpdatedPass456!",
		"totp_code": codeNow,
	}, "", svc.HandleLogin)
	if withTOTP.Code != http.StatusOK {
		t.Fatalf("login with valid TOTP failed: %d %s", withTOTP.Code, withTOTP.Body.String())
	}

	// The same TOTP code must not work twice within its validity window
	replayed := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username":  username,
		"password":  "UpdatedPass456!",
		"totp_code": codeNow,
	}, "", svc.HandleLogin)
	if replayed.Code != http.StatusUnauthorized {
		t.Fatalf("replayed TOTP code must fail, got %d", replayed.Code)
	}

	// A backup code used concurrently must succeed exactly once
	raced := enableResp.BackupCodes[1]
	codes := make(chan int, 6)
	for range cap(codes) {
		go func() {
			codes <- doJSON(http.MethodPost, "/api/auth/login", map[string]any{
				"username": username, "password": "UpdatedPass456!", "backup_code": raced,
			}, "", svc.HandleLogin).Code
		}()
	}
	okCount := 0
	for range cap(codes) {
		if <-codes == http.StatusOK {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("backup code accepted %d times in parallel, want 1", okCount)
	}

	// Login with one-time backup code succeeds once, fails second time
	backup := enableResp.BackupCodes[0]
	withBackup := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username":    username,
		"password":    "UpdatedPass456!",
		"backup_code": backup,
	}, "", svc.HandleLogin)
	if withBackup.Code != http.StatusOK {
		t.Fatalf("login with backup code failed: %d %s", withBackup.Code, withBackup.Body.String())
	}
	reuseBackup := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username":    username,
		"password":    "UpdatedPass456!",
		"backup_code": backup,
	}, "", svc.HandleLogin)
	if reuseBackup.Code != http.StatusUnauthorized {
		t.Fatalf("reused backup code must fail, got %d", reuseBackup.Code)
	}

	// 6. RODO export must NOT contain TOTP secret, backup hashes, or password hash
	if _, err := pool.Exec(ctx, `
		WITH p AS (INSERT INTO user_saved_places (user_id, name, lat, lon, geom) VALUES ($1::uuid, 'Exp Dom', 54, 18, ST_SetSRID(ST_MakePoint(18, 54), 4326))),
		     r AS (INSERT INTO user_saved_routes (user_id, name, waypoints_json) VALUES ($1::uuid, 'Exp Trasa', '[{"lat":54,"lon":18}]')),
		     z AS (INSERT INTO user_privacy_zones (user_id, label, lat, lon, radius_m) VALUES ($1::uuid, 'Exp Strefa', 54, 18, 200)),
		     l AS (INSERT INTO layer_presets (user_id, name, config) VALUES ($1::uuid, 'Exp Preset', '{}'))
		INSERT INTO shared_links (token_hash, user_id, scope, label) VALUES ('secret-hash-' || $1, $1::uuid, 'trip', 'Exp Link')
	`, userID); err != nil {
		t.Fatal(err)
	}
	exportRec := doJSON(http.MethodGet, "/api/auth/account/export", nil, token2, svc.HandleExportAccount)
	if exportRec.Code != http.StatusOK {
		t.Fatalf("account export failed: %d %s", exportRec.Code, exportRec.Body.String())
	}
	expBody := exportRec.Body.String()
	for _, forbidden := range []string{setupResp.Secret, "totp_secret", "totp_backup_hashes", "password_hash", "PBKDF2", "secret-hash-"} {
		if strings.Contains(expBody, forbidden) {
			t.Fatalf("RODO export leaked sensitive field/value %q", forbidden)
		}
	}

	for _, want := range []string{"Exp Dom", "Exp Trasa", "Exp Strefa", "Exp Preset", "Exp Link"} {
		if !strings.Contains(expBody, want) {
			t.Fatalf("export is missing %q: %s", want, expBody)
		}
	}

	// 7. Security log contains key audit events
	logRec := doJSON(http.MethodGet, "/api/auth/security-log?limit=20", nil, token2, svc.HandleSecurityLog)
	if logRec.Code != http.StatusOK {
		t.Fatalf("security log failed: %d %s", logRec.Code, logRec.Body.String())
	}
	logBody := logRec.Body.String()
	for _, ev := range []string{"password_changed", "2fa_enabled", "login", "account_exported"} {
		if !strings.Contains(logBody, ev) {
			t.Fatalf("expected %q in security log, got %s", ev, logBody)
		}
	}

	// 8. Disable 2FA and verify password-only login works again
	disableRec := doJSON(http.MethodPost, "/api/auth/2fa/disable", map[string]any{
		"current_password": "UpdatedPass456!",
		"code":             enableResp.BackupCodes[2],
	}, token2, svc.Handle2FADisable)
	if disableRec.Code != http.StatusOK {
		t.Fatalf("2fa disable failed: %d %s", disableRec.Code, disableRec.Body.String())
	}
	postDisableLogin := doJSON(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username,
		"password": "UpdatedPass456!",
	}, "", svc.HandleLogin)
	if postDisableLogin.Code != http.StatusOK {
		t.Fatalf("login after disabling 2FA failed: %d %s", postDisableLogin.Code, postDisableLogin.Body.String())
	}

	// 9. Account deletion requires the password; a wrong one is 403 and keeps the account
	for _, body := range []any{nil, map[string]any{"current_password": "wrong-password"}} {
		rec := doJSON(http.MethodDelete, "/api/auth/account", body, token2, svc.HandleDeleteAccount)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
			t.Fatalf("delete account with body %v: got %d", body, rec.Code)
		}
	}
	if u, err := GetUserFromToken(ctx, pool, token2); err != nil || u == nil {
		t.Fatalf("account must survive a failed deletion, err=%v", err)
	}

	// 10. CLI reset replaces the password and revokes every session
	_, tempPass, err := AdminResetPassword(ctx, pool, strings.ToUpper(username), true)
	if err != nil {
		t.Fatalf("AdminResetPassword: %v", err)
	}
	if u, _ := GetUserFromToken(ctx, pool, token2); u != nil {
		t.Fatal("admin reset must revoke existing sessions")
	}
	if _, _, err := AdminResetPassword(ctx, pool, "no-such-user-"+username, false); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
	resetLogin := doJSON(http.MethodPost, "/api/auth/login", map[string]any{"username": username, "password": tempPass}, "", svc.HandleLogin)
	if resetLogin.Code != http.StatusOK {
		t.Fatalf("login with temporary password failed: %d %s", resetLogin.Code, resetLogin.Body.String())
	}
	var resetResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(resetLogin.Body.Bytes(), &resetResp)

	delRec := doJSON(http.MethodDelete, "/api/auth/account", map[string]any{"current_password": tempPass}, resetResp.Token, svc.HandleDeleteAccount)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete account failed: %d %s", delRec.Code, delRec.Body.String())
	}
}
