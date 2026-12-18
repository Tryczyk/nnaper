package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5/middleware"
)

func TestSlogRequestLoggerJSONAndNoSecretLeaks(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLoggerWithWriter("json", &buf)

	h := middleware.RequestID(SlogRequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/telemetry/ingest?token=SECRET_Q_PARAM&password=123", nil)
	req.Header.Set("Authorization", "Bearer TOP_SECRET_BEARER")
	req.Header.Set("Cookie", "nnaper_session=COOKIE_SECRET_VALUE")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	logged := buf.String()
	for _, secret := range []string{"SECRET_Q_PARAM", "TOP_SECRET_BEARER", "COOKIE_SECRET_VALUE", "password=123"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log output leaked sensitive value %q: %s", secret, logged)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("expected valid JSON log line, got error: %v (%s)", err, logged)
	}
	if parsed["path"] != "/api/v1/telemetry/ingest" {
		t.Fatalf("unexpected logged path: %v", parsed["path"])
	}
	if int(parsed["status"].(float64)) != http.StatusCreated {
		t.Fatalf("unexpected logged status: %v", parsed["status"])
	}
	if parsed["request_id"] == "" {
		t.Fatal("expected non-empty request_id in JSON log")
	}
}
