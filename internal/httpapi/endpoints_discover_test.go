package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostprobe"
)

// stubProbeClient is a hostprobe.Client stand-in for handler tests.
type stubProbeClient struct {
	result hostprobe.Result
	err    error
	calls  int
}

func (s *stubProbeClient) InstallAndCollect(ctx context.Context) (hostprobe.Result, error) {
	s.calls++
	return s.result, s.err
}

func TestNetworkDiscoverRejectsNonGet(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.networkDiscover, http.MethodPost, "/api/v1/network/discover", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNetworkDiscoverRunRejectsNonPost(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.networkDiscoverRun, http.MethodGet, "/api/v1/network/discover/run", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNetworkDiscoverWithoutAgentFails(t *testing.T) {
	s := newTestServer(t)
	// Empty agent client → unix dial to an empty address fails → 502.
	rec := callHandler(t, s, s.networkDiscover, http.MethodGet, "/api/v1/network/discover", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when agent unreachable, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "HOST_PROBE_READ_FAILED" {
		t.Fatalf("expected HOST_PROBE_READ_FAILED, got %s", code)
	}
}

func TestNormalizeAgentProbeStates(t *testing.T) {
	// exists=false
	report, err := normalizeAgentProbe(map[string]any{"exists": false})
	if err != nil || report.Exists {
		t.Fatalf("expected not-exists report, got %+v %v", report, err)
	}
	if report.Routes == nil || report.DNS == nil {
		t.Fatal("expected non-nil empty slices")
	}
	// exists=true with data
	freshAt := time.Now().UTC().Add(-time.Minute)
	report, err = normalizeAgentProbe(map[string]any{
		"exists":       true,
		"routes":       []string{"172.16.30.0/24"},
		"dns":          []string{"192.168.65.7"},
		"collected_at": freshAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Exists || !report.Fresh || len(report.Routes) != 1 || len(report.DNS) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	// stale
	old := time.Now().UTC().Add(-time.Hour)
	report, err = normalizeAgentProbe(map[string]any{"exists": true, "collected_at": old})
	if err != nil || report.Fresh {
		t.Fatalf("expected stale report, got %+v %v", report, err)
	}
	// garbage
	if _, err := normalizeAgentProbe(make(chan int)); err == nil {
		t.Fatal("expected error for unmarshalable payload")
	}
}

func TestNetworkDiscoverRunUsesCollector(t *testing.T) {
	s := newTestServer(t)
	stub := &stubProbeClient{result: hostprobe.Result{
		Routes:      []string{"172.16.30.0/24", "192.168.10.0/24"},
		DNS:         []string{"192.168.65.7"},
		CollectedAt: time.Now().UTC(),
		SHA256:      "abc123",
	}}
	s.HostProbe = stub
	rec := callHandler(t, s, s.networkDiscoverRun, http.MethodPost, "/api/v1/network/discover/run", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Probe struct {
			Exists      bool     `json:"exists"`
			Routes      []string `json:"routes"`
			DNS         []string `json:"dns"`
			CollectedAt string   `json:"collected_at"`
			SHA256      string   `json:"host_routes_sha256"`
			Fresh       bool     `json:"fresh"`
		} `json:"probe"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Probe.Exists || len(body.Probe.Routes) != 2 || len(body.Probe.DNS) != 1 || body.Probe.SHA256 != "abc123" {
		t.Fatalf("unexpected probe body: %+v", body.Probe)
	}
	if stub.calls != 1 {
		t.Fatalf("expected one collector call, got %d", stub.calls)
	}
}

func TestNetworkDiscoverRunCollectorFails(t *testing.T) {
	s := newTestServer(t)
	s.HostProbe = &stubProbeClient{err: errors.New("docker socket unavailable")}
	rec := callHandler(t, s, s.networkDiscoverRun, http.MethodPost, "/api/v1/network/discover/run", `{}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on collector failure, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "HOST_PROBE_RUN_FAILED" {
		t.Fatalf("expected HOST_PROBE_RUN_FAILED, got %s", code)
	}
}

// TestNetworkDiscoverRoutesRegistered guards the route table wiring.
func TestNetworkDiscoverRoutesRegistered(t *testing.T) {
	s := newTestServer(t)
	handler := s.Handler()
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/network/discover"},
		{http.MethodPost, "/api/v1/network/discover/run"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 401/403 without session, got %d", tc.method, tc.path, rec.Code)
		}
	}
	// Sanity: session context helpers still behave.
	_ = agentclient.Client{}
	_ = auth.Session{}
	_ = domain.RoleAdmin
}
