package epochs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nnaper/internal/auth"
)

func authReq(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), auth.UserContextKey, &auth.User{
		UserID:   "11111111-2222-3333-4444-555555555555",
		Username: "mobiletester",
		Role:     auth.RoleUser,
	})
	return req.WithContext(ctx)
}

func TestHandleMobileTelemetryIngestAuth(t *testing.T) {
	svc := NewService(nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/telemetry/ingest", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	svc.HandleMobileTelemetryIngest(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when unauthenticated, got %d", rec.Code)
	}
}

func TestHandleMobileTelemetryIngestValidation(t *testing.T) {
	svc := NewService(nil, nil)
	validProfile := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	cases := []struct {
		name string
		body string
	}{
		{"invalid_json", `{not-json`},
		{"missing_batch_id", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64}]}`, validProfile)},
		{"too_long_batch_id", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":%q,"points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64}]}`, validProfile, strings.Repeat("a", 129))},
		{"invalid_profile_id", `{"profile_id":"bad-uuid","client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64}]}`},
		{"empty_points", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[]}`, validProfile)},
		{"bad_timestamp", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"not-rfc3339","lat":54.35,"lon":18.64}]}`, validProfile)},
		{"null_island", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":0,"lon":0}]}`, validProfile)},
		{"out_of_range_lat", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":95.0,"lon":18.64}]}`, validProfile)},
		{"negative_speed", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64,"speed_kmh":-5}]}`, validProfile)},
		{"excessive_speed", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64,"speed_kmh":2500}]}`, validProfile)},
		{"bad_satellites", fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-1","points":[{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64,"num_satellites":300}]}`, validProfile)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			svc.HandleMobileTelemetryIngest(rec, authReq(http.MethodPost, "/api/v1/telemetry/ingest", tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: expected 400, got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Over 5000 points limit -> 400
	pt := `{"timestamp":"2026-12-18T10:00:00Z","lat":54.35,"lon":18.64}`
	tooMany := fmt.Sprintf(`{"profile_id":%q,"client_batch_id":"batch-big","points":[%s]}`,
		validProfile, strings.TrimSuffix(strings.Repeat(pt+",", 5001), ","))
	recMany := httptest.NewRecorder()
	svc.HandleMobileTelemetryIngest(recMany, authReq(http.MethodPost, "/api/v1/telemetry/ingest", tooMany))
	if recMany.Code != http.StatusBadRequest {
		t.Fatalf("too_many_points: expected 400, got %d", recMany.Code)
	}
}
