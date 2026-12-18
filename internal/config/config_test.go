package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseDotEnvValue(t *testing.T) {
	cases := map[string]string{
		`plain`:               "plain",
		`"quoted value"`:      "quoted value",
		`'single "inner"'`:    `single "inner"`,
		`value # comment`:     "value",
		`"value # not comment"`: "value # not comment",
	}
	for in, want := range cases {
		if got := parseDotEnvValue(in); got != want {
			t.Errorf("parseDotEnvValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadConfigValidation(t *testing.T) {
	t.Setenv("PORT", "99999")
	t.Setenv("MAX_SPEED_KMH", "NaN")
	t.Setenv("MATCH_CHUNK_SIZE", "-5")
	t.Setenv("OSRM_CONCURRENCY", "0")
	t.Setenv("OSM_FILE_NAME", "../../etc/passwd")
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("MAX_UPLOAD_MB", "512")

	cfg := LoadConfig()
	if cfg.Port != 8000 {
		t.Fatalf("expected fallback port 8000, got %d", cfg.Port)
	}
	if cfg.MaxSpeedKMH != 1000.0 {
		t.Fatalf("expected fallback MaxSpeedKMH 1000, got %v", cfg.MaxSpeedKMH)
	}
	if cfg.MatchChunkSize != 100 {
		t.Fatalf("expected fallback MatchChunkSize 100, got %d", cfg.MatchChunkSize)
	}
	if cfg.OSRMConcurrency != 24 {
		t.Fatalf("expected fallback OSRMConcurrency 24, got %d", cfg.OSRMConcurrency)
	}
	if filepath.Base(cfg.OSMPBFPath) != "passwd" || filepath.Dir(cfg.OSMPBFPath) != "osm_data" {
		t.Fatalf("expected sanitized osm_data/passwd path, got %q", cfg.OSMPBFPath)
	}
	if !cfg.CookieSecure {
		t.Fatal("expected CookieSecure=true")
	}
	if cfg.MaxUploadBytes != 512*1024*1024 {
		t.Fatalf("unexpected MaxUploadBytes: %d", cfg.MaxUploadBytes)
	}
}

func TestLoadDotEnvRespectsExplicitEmpty(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(tmp, []byte("TEST_EMPTY_VAR=fromfile\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_EMPTY_VAR", "")
	loadDotEnv(tmp)
	if got := os.Getenv("TEST_EMPTY_VAR"); got != "" {
		t.Fatalf("explicit empty env should not be overwritten, got %q", got)
	}
}

func TestLoadConfigUploadDirOverrideAndFallback(t *testing.T) {
	customDir := filepath.Join(t.TempDir(), "custom_uploads")
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("UPLOAD_DIR", customDir)

	cfg := LoadConfig()
	if cfg.UploadDir != customDir {
		t.Fatalf("expected custom UploadDir %q, got %q", customDir, cfg.UploadDir)
	}

	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockerFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	unwritable := filepath.Join(blockerFile, "uploads")
	fallback := filepath.Join(t.TempDir(), "fallback_uploads")
	got := ensureWritableDir(unwritable, fallback)
	if got != fallback {
		t.Fatalf("expected fallback UploadDir %q, got %q", fallback, got)
	}
}

func TestLoadConfigMobileCORSSchemes(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("CORS_ORIGINS", "https://nnaper.example.com")
	t.Setenv("CORS_ALLOW_MOBILE_SCHEMES", "")

	cfg := LoadConfig()
	has := func(origin string) bool {
		for _, o := range cfg.CORSOrigins {
			if o == origin {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"https://nnaper.example.com", "capacitor://localhost", "https://localhost", "ionic://localhost"} {
		if !has(want) {
			t.Fatalf("expected CORSOrigins to include %q, got %v", want, cfg.CORSOrigins)
		}
	}

	t.Setenv("CORS_ALLOW_MOBILE_SCHEMES", "false")
	cfgDisabled := LoadConfig()
	for _, o := range cfgDisabled.CORSOrigins {
		if o == "capacitor://localhost" || o == "ionic://localhost" {
			t.Fatalf("did not expect mobile scheme %q when disabled", o)
		}
	}
}
