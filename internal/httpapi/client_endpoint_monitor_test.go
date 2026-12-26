package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// TestEffectiveClientEndpoint covers the saved/auto/none resolution shared by
// the console, the test button and .ovpn generation. It is pure logic, so it
// runs without a database.
func TestEffectiveClientEndpoint(t *testing.T) {
	saved := store.ClientEndpoint{RemoteHost: "203.0.113.7", RemotePort: 1195}
	cases := []struct {
		name        string
		saved       store.ClientEndpoint
		savedErr    error
		hostIP      string
		defaultPort int
		wantHost    string
		wantPort    int
		wantSource  string
		wantErr     bool
	}{
		{
			name: "saved wins over probe", saved: saved, hostIP: "198.51.100.9", defaultPort: 1195,
			wantHost: "203.0.113.7", wantPort: 1195, wantSource: "saved",
		},
		{
			name: "auto fallback without saved row", savedErr: store.ErrClientEndpointUnconfigured,
			hostIP: "198.51.100.9", defaultPort: 1195,
			wantHost: "198.51.100.9", wantPort: 1195, wantSource: "auto",
		},
		{
			name:     "auto falls back to 1195 when default port invalid",
			savedErr: store.ErrClientEndpointUnconfigured, hostIP: "198.51.100.9", defaultPort: 0,
			wantHost: "198.51.100.9", wantPort: 1195, wantSource: "auto",
		},
		{
			name: "none without saved row or probe", savedErr: store.ErrClientEndpointUnconfigured,
			hostIP: "", defaultPort: 1195, wantHost: "", wantPort: 0, wantSource: "",
		},
		{
			name: "database failure propagates", savedErr: errors.New("boom"),
			hostIP: "198.51.100.9", defaultPort: 1195, wantErr: true,
		},
	}
	for _, tc := range cases {
		host, port, source, err := effectiveClientEndpoint(tc.saved, tc.savedErr, tc.hostIP, tc.defaultPort)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error %v", tc.name, err)
		}
		if host != tc.wantHost || port != tc.wantPort || source != tc.wantSource {
			t.Fatalf("%s: got (%q, %d, %q), want (%q, %d, %q)", tc.name, host, port, source, tc.wantHost, tc.wantPort, tc.wantSource)
		}
	}
}

// TestValidateEndpointMonitorInput checks the bounds mirrored by migration
// 036's CHECK constraints; validation runs before any database access.
func TestValidateEndpointMonitorInput(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name           string
		enabled        *bool
		interval, days int
		wantReject     bool
	}{
		{"defaults", &no, 60, 7, false},
		{"enabled extremes", &yes, 30, 30, false},
		{"missing enabled", nil, 60, 7, true},
		{"interval below 30", &no, 29, 7, true},
		{"interval above 3600", &no, 3601, 7, true},
		{"window below 1", &no, 60, 0, true},
		{"window above 30", &no, 60, 31, true},
	}
	for _, tc := range cases {
		message := validateEndpointMonitorInput(tc.enabled, tc.interval, tc.days)
		if tc.wantReject && message == "" {
			t.Fatalf("%s: expected rejection", tc.name)
		}
		if !tc.wantReject && message != "" {
			t.Fatalf("%s: unexpected rejection %q", tc.name, message)
		}
	}
}

// TestEndpointMonitorMethodGuards ensures non-GET/PUT methods are rejected
// before any database access.
func TestEndpointMonitorMethodGuards(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.clientEndpointMonitorGet, http.MethodPut, "/api/v1/client-endpoint/monitor", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("monitor GET handler with PUT: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.clientEndpointMonitorUpdate, http.MethodGet, "/api/v1/client-endpoint/monitor", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("monitor PUT handler with GET: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.clientEndpointTest, http.MethodGet, "/api/v1/client-endpoint/test", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("test handler with GET: expected 405, got %d", rec.Code)
	}
}

// TestEndpointMonitorUpdateValidation covers request-body validation that
// runs before any database access.
func TestEndpointMonitorUpdateValidation(t *testing.T) {
	s := newTestServer(t)
	cases := []struct{ name, body, code string }{
		{"bad json", `{"enabled":`, "INVALID_JSON"},
		{"unknown field", `{"enabled":true,"interval_seconds":60,"window_days":7,"x":1}`, "INVALID_JSON"},
		{"missing enabled", `{"interval_seconds":60,"window_days":7}`, "INVALID_ENDPOINT_MONITOR"},
		{"interval too low", `{"enabled":true,"interval_seconds":29,"window_days":7}`, "INVALID_ENDPOINT_MONITOR"},
		{"interval too high", `{"enabled":true,"interval_seconds":3601,"window_days":7}`, "INVALID_ENDPOINT_MONITOR"},
		{"window too low", `{"enabled":true,"interval_seconds":60,"window_days":0}`, "INVALID_ENDPOINT_MONITOR"},
		{"window too high", `{"enabled":true,"interval_seconds":60,"window_days":31}`, "INVALID_ENDPOINT_MONITOR"},
	}
	for _, tc := range cases {
		rec := callHandler(t, s, s.clientEndpointMonitorUpdate, http.MethodPut, "/api/v1/client-endpoint/monitor", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if got := decodeError(t, rec).Code; got != tc.code {
			t.Fatalf("%s: expected %s, got %s", tc.name, tc.code, got)
		}
	}
}

// TestMyEndpointMonitorWithDB verifies the portal read-only monitor endpoint:
// a disabled monitor short-circuits with null stats (without touching the
// checks table); an enabled monitor returns the window aggregates. Runs
// against a live database and skips when none is available.
func TestMyEndpointMonitorWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "门户监控测试", domain.RoleUser, domain.AccountActive)

	// The settings row is a singleton shared with the running environment:
	// restore whatever it was when the test ends.
	original, err := st.GetEndpointMonitorSettings(ctx)
	if err != nil {
		t.Fatalf("read original settings: %v", err)
	}
	t.Cleanup(func() {
		if err := st.SaveEndpointMonitorSettings(ctx, original.Enabled, original.IntervalSeconds, original.WindowDays, nil); err != nil {
			t.Logf("restore monitor settings: %v", err)
		}
	})

	get := func() (int, map[string]any) {
		rec := callHandlerAsUser(t, s, func(w http.ResponseWriter, r *http.Request) {
			s.myEndpointMonitor(w, r)
		}, userID, http.MethodGet, "/api/v1/me/endpoint-monitor", "")
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	// Disabled: enabled=false, stats=null.
	if err := st.SaveEndpointMonitorSettings(ctx, false, 60, 7, nil); err != nil {
		t.Fatalf("disable monitor: %v", err)
	}
	code, body := get()
	if code != http.StatusOK || body["enabled"] != false || body["stats"] != nil {
		t.Fatalf("disabled: status=%d body=%v", code, body)
	}
	if wd, _ := body["window_days"].(float64); wd != 7 {
		t.Fatalf("disabled window_days=%v", body["window_days"])
	}

	// Enabled with seeded checks inside the window: aggregates come back.
	if err := st.SaveEndpointMonitorSettings(ctx, true, 60, 7, nil); err != nil {
		t.Fatalf("enable monitor: %v", err)
	}
	seededAt := time.Now().UTC()
	if _, err := st.DB.ExecContext(ctx,
		`INSERT INTO endpoint_checks(checked_at, ok, latency_ms, error) VALUES ($1, true, 12, ''), ($1, false, NULL, 'seeded failure')`,
		seededAt); err != nil {
		t.Fatalf("seed checks: %v", err)
	}
	t.Cleanup(func() {
		if _, err := st.DB.ExecContext(ctx, `DELETE FROM endpoint_checks WHERE checked_at = $1`, seededAt); err != nil {
			t.Logf("cleanup seeded checks: %v", err)
		}
	})
	code, body = get()
	if code != http.StatusOK || body["enabled"] != true {
		t.Fatalf("enabled: status=%d body=%v", code, body)
	}
	stats, ok := body["stats"].(map[string]any)
	if !ok {
		t.Fatalf("enabled stats missing: %v", body)
	}
	if total, _ := stats["total_checks"].(float64); total < 2 {
		t.Fatalf("total_checks=%v, want >= 2", stats["total_checks"])
	}
	if stats["availability_percent"] == nil || stats["last_check"] == nil {
		t.Fatalf("availability_percent/last_check nil: %v", stats)
	}

	// Unauthenticated requests never reach the handler: the session middleware
	// rejects them with 401 before the protected mux routes them.
	handler := s.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me/endpoint-monitor", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d, want 401", rec.Code)
	}
}
