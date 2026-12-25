package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/hostnat"
)

// stubNatClient is a hostnat.Collector stand-in for handler tests.
type stubNatClient struct {
	result  hostnat.Result
	err     error
	probes  int
	applies int
}

func (s *stubNatClient) Probe(ctx context.Context) (hostnat.Result, error) {
	s.probes++
	if s.err != nil {
		return hostnat.Result{}, s.err
	}
	return s.result, nil
}

func (s *stubNatClient) Apply(ctx context.Context, req hostnat.ApplyRequest) (hostnat.Result, error) {
	s.applies++
	if s.err != nil {
		return hostnat.Result{}, s.err
	}
	return s.result, nil
}

func TestNetworkNATProbeRejectsNonPost(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.networkNATProbe, http.MethodGet, "/api/v1/network/nat/probe", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}

func TestNetworkNATProbeCollectorFails(t *testing.T) {
	s := newTestServer(t)
	s.HostNAT = &stubNatClient{err: errors.New("docker socket unavailable")}
	rec := callHandler(t, s, s.networkNATProbe, http.MethodPost, "/api/v1/network/nat/probe", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := decodeError(t, rec); err.Code != "HOST_NAT_PROBE_FAILED" {
		t.Fatalf("unexpected error code: %+v", err)
	}
}

func TestNetworkNATApplyRejectsNonPost(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.networkNATApply, http.MethodGet, "/api/v1/network/nat/apply", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}

func TestNetworkNATApplyCreatesOperation(t *testing.T) {
	s := newTestServer(t)
	// The unreachable-DB store makes CreateOperationWithInput fail, which the
	// handler maps to 409 OPERATION_CREATE_FAILED — proving the handler got
	// past validation and attempted to enqueue the operation.
	rec := callHandler(t, s, s.networkNATApply, http.MethodPost, "/api/v1/network/nat/apply", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 from operation create against unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := decodeError(t, rec); err.Code != "OPERATION_CREATE_FAILED" {
		t.Fatalf("unexpected error code: %+v", err)
	}
}

func TestNetworkNATStatusRoutesRegistered(t *testing.T) {
	s := newTestServer(t)
	handler := s.Handler()
	for _, path := range []string{"/api/v1/network/nat", "/api/v1/network/nat/probe", "/api/v1/network/nat/apply"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		// Unauthenticated requests must be rejected (401/403), never 404.
		if rec.Code == http.StatusNotFound {
			t.Fatalf("route %s is not registered", path)
		}
	}
}

var _ = hostnat.Result{CollectedAt: time.Now()}
