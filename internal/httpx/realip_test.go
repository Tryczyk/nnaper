package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrustedRealIPAntiSpoofing(t *testing.T) {
	mw := TrustedRealIP([]string{"127.0.0.1/32", "172.16.0.0/12"})

	var observedIP string
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observedIP = ClientIP(r)
		w.WriteHeader(http.StatusOK)
	}))

	// 1. Untrusted public peer attempting to spoof X-Forwarded-For & X-Real-IP -> must be ignored.
	reqSpoof := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqSpoof.RemoteAddr = "203.0.113.55:41234"
	reqSpoof.Header.Set("X-Forwarded-For", "198.51.100.99")
	reqSpoof.Header.Set("X-Real-IP", "198.51.100.99")
	handler.ServeHTTP(httptest.NewRecorder(), reqSpoof)
	if observedIP != "203.0.113.55" {
		t.Fatalf("spoofed header altered IP from untrusted peer: got %q, want 203.0.113.55", observedIP)
	}

	// 2. Trusted Docker bridge proxy forwarding real client IP via rightmost untrusted XFF hop.
	reqProxy := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqProxy.RemoteAddr = "172.19.0.2:55012"
	reqProxy.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.77, 172.19.0.1")
	handler.ServeHTTP(httptest.NewRecorder(), reqProxy)
	if observedIP != "198.51.100.77" {
		t.Fatalf("trusted proxy XFF resolved to %q, want 198.51.100.77", observedIP)
	}

	// 3. Trusted loopback proxy using X-Real-IP.
	reqRealIP := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqRealIP.RemoteAddr = "127.0.0.1:8080"
	reqRealIP.Header.Set("X-Real-IP", "198.51.100.88")
	handler.ServeHTTP(httptest.NewRecorder(), reqRealIP)
	if observedIP != "198.51.100.88" {
		t.Fatalf("trusted proxy X-Real-IP resolved to %q, want 198.51.100.88", observedIP)
	}
}
