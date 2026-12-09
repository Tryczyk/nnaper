package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsValidUUID(t *testing.T) {
	valid := []string{
		"550e8400-e29b-41d4-a716-446655440000",
		"ABCDEF01-2345-6789-ABCD-EF0123456789",
	}
	for _, s := range valid {
		if !IsValidUUID(s) {
			t.Errorf("expected valid UUID %q", s)
		}
	}
	invalid := []string{
		"",
		"not-a-uuid",
		"550e8400-e29b-41d4-a716-44665544000g",
		"550e8400e29b41d4a7164466554400001234",
		"550e8400-e29b-41d4-a716-44665544000",
		"00000000_0000_0000_0000_000000000000",
	}
	for _, s := range invalid {
		if IsValidUUID(s) {
			t.Errorf("expected invalid UUID %q", s)
		}
	}
}

func TestDateValidators(t *testing.T) {
	if _, ok := ParseDateYYYYMMDD("2026-02-28"); !ok {
		t.Fatal("expected valid date")
	}
	if _, ok := ParseDateYYYYMMDD("2026-02-30"); ok {
		t.Fatal("expected invalid Feb 30")
	}
	if _, ok := ParseDateYYYYMMDD("January 1, 2026"); ok {
		t.Fatal("expected invalid human date")
	}
	if y, m, ok := ParseYearMonth("2026-12"); !ok || y != 2026 || m != 12 {
		t.Fatalf("unexpected ParseYearMonth: %d %d %v", y, m, ok)
	}
	if _, _, ok := ParseYearMonth("2026-99"); ok {
		t.Fatal("expected invalid month 99")
	}
	if y, ok := ParseYear("2026"); !ok || y != 2026 {
		t.Fatalf("unexpected ParseYear: %d %v", y, ok)
	}
	if _, ok := ParseYear("abcd"); ok {
		t.Fatal("expected invalid year")
	}
}

func TestWriteErrorAndDecodeJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusBadRequest, `Bad "quote" input`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("expected application/json, got %q", ct)
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if resp["detail"] != `Bad "quote" input` {
		t.Fatalf("unexpected detail: %q", resp["detail"])
	}

	// Body too large (valid JSON exceeding 64 bytes)
	bigBody := []byte(`{"k":"` + strings.Repeat("a", 200) + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(bigBody))
	rec2 := httptest.NewRecorder()
	var dst map[string]any
	if err := DecodeJSON(rec2, req, &dst, 64); err != ErrBodyTooLarge {
		t.Fatalf("expected ErrBodyTooLarge, got %v", err)
	}
}

func TestRateLimiter(t *testing.T) {
	rl := NewRateLimiter(60, 2) // 1/sec, burst 2
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rl.now = func() time.Time { return now }

	if ok, _ := rl.Allow("1.2.3.4"); !ok {
		t.Fatal("req 1 should pass")
	}
	if ok, _ := rl.Allow("1.2.3.4"); !ok {
		t.Fatal("req 2 should pass")
	}
	if ok, retry := rl.Allow("1.2.3.4"); ok || retry < 1 {
		t.Fatalf("req 3 should be blocked with retry>=1, got ok=%v retry=%d", ok, retry)
	}
	now = now.Add(2 * time.Second)
	if ok, _ := rl.Allow("1.2.3.4"); !ok {
		t.Fatal("req after refill should pass")
	}
}
