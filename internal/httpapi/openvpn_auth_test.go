package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// callRawHandler invokes a handler directly without a session, mirroring
// callHandler but leaving the session out of the context. The openvpn auth
// endpoint authenticates with a shared secret, not a session.
func callRawHandler(t *testing.T, s *Server, handler http.HandlerFunc, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	ctx := context.WithValue(context.Background(), requestIDKey, "req-test")
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// TestOpenvpnAuthRejectsMissingSecret verifies the endpoint refuses to run
// when the shared secret is not configured, instead of silently allowing.
func TestOpenvpnAuthRejectsMissingSecret(t *testing.T) {
	s := newTestServer(t)
	rec := callRawHandler(t, s, s.openvpnAuth, http.MethodPost, "/api/v1/openvpn/auth", `{"username":"vpn-x","password":"y","common_name":"td-dev-1"}`, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without secret, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "VPN_AUTH_NOT_CONFIGURED" {
		t.Fatalf("expected VPN_AUTH_NOT_CONFIGURED, got %s", code)
	}
}

// TestOpenvpnAuthRejectsBadSecret verifies a wrong shared secret is rejected.
func TestOpenvpnAuthRejectsBadSecret(t *testing.T) {
	s := newTestServer(t)
	s.Config.VpnAuthSharedSecret = "correct-secret"
	rec := callRawHandler(t, s, s.openvpnAuth, http.MethodPost, "/api/v1/openvpn/auth", `{"username":"vpn-x","password":"y","common_name":"td-dev-1"}`, map[string]string{"X-TunnelDeck-VPN-Auth": "wrong-secret"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong secret, got %d", rec.Code)
	}
	if code := decodeError(t, rec).Code; code != "VPN_AUTH_UNAUTHORIZED" {
		t.Fatalf("expected VPN_AUTH_UNAUTHORIZED, got %s", code)
	}
}

// TestOpenvpnAuthRejectsGetMethod verifies only POST is accepted.
func TestOpenvpnAuthRejectsGetMethod(t *testing.T) {
	s := newTestServer(t)
	rec := callRawHandler(t, s, s.openvpnAuth, http.MethodGet, "/api/v1/openvpn/auth", "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", rec.Code)
	}
}

// TestOpenvpnAuthRejectsInvalidJSON verifies malformed payloads are rejected.
func TestOpenvpnAuthRejectsInvalidJSON(t *testing.T) {
	s := newTestServer(t)
	s.Config.VpnAuthSharedSecret = "correct-secret"
	rec := callRawHandler(t, s, s.openvpnAuth, http.MethodPost, "/api/v1/openvpn/auth", `{"username":`, map[string]string{"X-TunnelDeck-VPN-Auth": "correct-secret"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid JSON, got %d", rec.Code)
	}
}

// TestDeviceVpnCredentialActionRoutesBadID verifies malformed ids are rejected
// before any database access.
func TestDeviceVpnCredentialActionRoutesBadID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.deviceAction, http.MethodGet, "/api/v1/devices/not-a-uuid/vpn-credential", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid id, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}
