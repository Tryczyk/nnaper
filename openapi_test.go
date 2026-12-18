package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestOpenAPISpecCoversAllMainAPIRoutes(t *testing.T) {
	specBytes, err := os.ReadFile("docs/openapi.yaml")
	if err != nil {
		t.Fatalf("read docs/openapi.yaml: %v", err)
	}
	spec := string(specBytes)
	if strings.Contains(spec, "\t") {
		t.Fatal("docs/openapi.yaml must not contain tab characters")
	}
	for _, requiredHeader := range []string{"openapi: 3.1.0", "info:", "paths:"} {
		if !strings.Contains(spec, requiredHeader) {
			t.Fatalf("docs/openapi.yaml missing required section %q", requiredHeader)
		}
	}

	// Parse path -> set of HTTP methods declared in docs/openapi.yaml.
	specPaths := make(map[string]map[string]bool)
	lines := strings.Split(strings.ReplaceAll(spec, "\r\n", "\n"), "\n")
	inPaths := false
	currentPath := ""
	methodSet := map[string]bool{"get": true, "post": true, "put": true, "delete": true, "patch": true}
	for _, rawLine := range lines {
		if strings.TrimSpace(rawLine) == "" || strings.HasPrefix(strings.TrimSpace(rawLine), "#") {
			continue
		}
		if rawLine == "paths:" {
			inPaths = true
			continue
		}
		if inPaths && !strings.HasPrefix(rawLine, " ") {
			inPaths = false
			currentPath = ""
		}
		if !inPaths {
			continue
		}
		if strings.HasPrefix(rawLine, "  /api/") && strings.HasSuffix(strings.TrimSpace(rawLine), ":") {
			currentPath = strings.TrimSuffix(strings.TrimSpace(rawLine), ":")
			if specPaths[currentPath] != nil {
				t.Errorf("duplicate OpenAPI path %s", currentPath)
			} else {
				specPaths[currentPath] = make(map[string]bool)
			}
			continue
		}
		if currentPath != "" && strings.HasPrefix(rawLine, "    ") && !strings.HasPrefix(rawLine, "      ") {
			trimmed := strings.TrimSuffix(strings.TrimSpace(rawLine), ":")
			if methodSet[trimmed] {
				specPaths[currentPath][trimmed] = true
			}
		}
	}

	if len(specPaths) < 50 {
		t.Fatalf("expected at least 50 OpenAPI /api/ paths parsed, got %d", len(specPaths))
	}

	mainBytes, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	re := regexp.MustCompile(`(?:api|protected)(?:\.With\([^)]+\))?\.(Get|Post|Put|Delete|Patch)\("([^"]+)"`)
	matches := re.FindAllStringSubmatch(string(mainBytes), -1)
	if len(matches) == 0 {
		t.Fatal("failed to extract any routes from main.go")
	}

	for _, m := range matches {
		method := strings.ToLower(m[1])
		routePath := "/api" + m[2]
		// Ignore trailing-slash alias /api/geocode/api/ covered by /api/geocode/api.
		if routePath == "/api/geocode/api/" {
			continue
		}
		methods, ok := specPaths[routePath]
		if !ok {
			t.Errorf("route %s %s in main.go is missing from docs/openapi.yaml", strings.ToUpper(method), routePath)
			continue
		}
		if !methods[method] {
			t.Errorf("method %s for %s in main.go is missing from docs/openapi.yaml", strings.ToUpper(method), routePath)
		}
	}
}
