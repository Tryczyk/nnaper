package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthorizeDiagnosticsRequest(t *testing.T) {
	// Token mode
	reqOK := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqOK.RemoteAddr = "203.0.113.10:1234"
	reqOK.Header.Set("Authorization", "Bearer diag-secret-123")
	if !authorizeDiagnosticsRequest(reqOK, "diag-secret-123") {
		t.Fatal("expected Bearer token match to succeed")
	}

	reqHdr := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqHdr.Header.Set("X-Diagnostics-Token", "diag-secret-123")
	if !authorizeDiagnosticsRequest(reqHdr, "diag-secret-123") {
		t.Fatal("expected X-Diagnostics-Token match to succeed")
	}

	reqBad := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqBad.RemoteAddr = "127.0.0.1:5000"
	reqBad.Header.Set("Authorization", "Bearer wrong-token")
	if authorizeDiagnosticsRequest(reqBad, "diag-secret-123") {
		t.Fatal("wrong token must be rejected even from loopback")
	}

	// Empty token mode -> loopback only
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqLoop.RemoteAddr = "127.0.0.1:5000"
	if !authorizeDiagnosticsRequest(reqLoop, "") {
		t.Fatal("expected loopback request to succeed without token")
	}

	reqRemote := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqRemote.RemoteAddr = "172.18.0.5:5000"
	if authorizeDiagnosticsRequest(reqRemote, "") {
		t.Fatal("expected non-loopback docker bridge IP to be rejected when token empty")
	}

	reqForwarded := httptest.NewRequest(http.MethodGet, "/api/internal/diagnostics", nil)
	reqForwarded.RemoteAddr = "127.0.0.1:5000"
	reqForwarded.Header.Set("X-Forwarded-For", "198.51.100.2")
	if authorizeDiagnosticsRequest(reqForwarded, "") {
		t.Fatal("expected forwarded request to be rejected when token empty")
	}
}
