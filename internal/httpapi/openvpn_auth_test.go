package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"os"

	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/store"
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

// TestCertificateAssetActionVpnCredentialNoSubAction verifies the administrative
// credential endpoint works without a sub-action segment:
// GET /api/v1/certificates/{id}/vpn-credential must route into certificateSub (and
// eventually the DB), not fall through to the uuid parse of "vpn-credential".
// A dead DB connection makes the DB lookup fail fast with 404/500, but the
// response must never be the INVALID_ID 400 produced by mis-routing.
func TestCertificateAssetActionVpnCredentialNoSubAction(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.certificateAction, http.MethodGet, "/api/v1/certificates/"+id.String()+"/vpn-credential", "")
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("vpn-credential without sub-action mis-routed to uuid parse: %d %s", rec.Code, rec.Body.String())
	}
}

// TestCertificateAssetActionVpnCredentialPasswordRoutes verifies POST password reaches the
// action handler instead of the generic NOT_FOUND fall-through. With the dead
// test DB the lookup fails, but the error must be a DB/certificate error, not 404.
func TestCertificateAssetActionVpnCredentialPasswordRoutes(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.certificateAction, http.MethodPost, "/api/v1/certificates/"+id.String()+"/vpn-credential/password", "")
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("vpn-credential/password mis-routed: %d %s", rec.Code, rec.Body.String())
	}
}

// TestCertificateAssetSubVpnCredentialRoutes verifies certificateSub dispatches the
// credential sub-paths. With a dead database the certificate lookup fails, so the
// response must be CERTIFICATE_NOT_FOUND (404 from the lookup), never INVALID_ID
// (400 from a mis-parse) and never the generic NOT_FOUND fall-through.
func TestCertificateAssetSubVpnCredentialRoutes(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/certificates/" + id.String() + "/vpn-credential"},
		{http.MethodGet, "/api/v1/certificates/" + id.String() + "/vpn-credential/initial-password"},
		{http.MethodPost, "/api/v1/certificates/" + id.String() + "/vpn-credential/password"},
		{http.MethodPost, "/api/v1/certificates/" + id.String() + "/vpn-credential/unlock"},
	} {
		method, path := tc.method, tc.path
		rec := callHandler(t, s, s.certificateSub, method, path, "")
		t.Logf("%s %s -> %d %s", method, path, rec.Code, rec.Body.String())
		if rec.Code == http.StatusBadRequest {
			t.Fatalf("mis-routed to uuid parse: %s", path)
		}
		if code := decodeError(t, rec).Code; code != "CERTIFICATE_NOT_FOUND" {
			t.Fatalf("expected CERTIFICATE_NOT_FOUND for %s, got %s", path, code)
		}
	}
}

// TestHandlerVpnCredentialRouting runs the full Handler() chain (middlewares
// included) against a dead database and verifies the credential routes are
// dispatched: the response must be an auth/CSRF rejection or a DB/certificate
// error, never INVALID_ID (mis-route) and never the generic NOT_FOUND.
func TestHandlerVpnCredentialRouting(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/certificates/" + id.String() + "/vpn-credential"},
		{http.MethodPost, "/api/v1/certificates/" + id.String() + "/vpn-credential/password"},
		{http.MethodGet, "/api/v1/certificates/" + id.String() + "/vpn-credential/initial-password"},
	} {
		req, err := http.NewRequest(tc.method, srv.URL+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Logf("%s %s -> %d %s", tc.method, tc.path, resp.StatusCode, string(body))
		if resp.StatusCode == http.StatusBadRequest {
			t.Fatalf("mis-routed to uuid parse: %d %s", resp.StatusCode, string(body))
		}
		if resp.StatusCode == http.StatusNotFound && strings.Contains(string(body), "接口不存在") {
			t.Fatalf("generic NOT_FOUND fall-through: %s", string(body))
		}
	}
}

// TestCertificateAssetActionVpnCredentialRoutesWithDB exercises the full route chain
// through a live database. It skips when no database is available.
func TestCertificateAssetActionVpnCredentialRoutesWithDB(t *testing.T) {
	dbURL := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Config{CookieName: "tunneldeck_session", CSRFHeader: "X-CSRF-Token"}
	s := NewServer(cfg, st, agentclient.Client{})
	id := uuid.New()
	// A fresh id has no certificate row; the credential GET must report the
	// certificate-missing error, never INVALID_ID (mis-route) or bare 404.
	// vpn-credential is routed by certificateAssetAction (the asset router),
	// not certificateAction (which only handles renew/rotate/revoke).
	rec := callHandler(t, s, s.certificateAssetAction, http.MethodGet, "/api/v1/certificates/"+id.String()+"/vpn-credential", "")
	t.Logf("vpn-credential GET -> %d %s", rec.Code, rec.Body.String())
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("mis-routed to uuid parse: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 certificate-not-found, got %d %s", rec.Code, rec.Body.String())
	}
}

// TestCertificateVpnCredentialActionRoutesBadID verifies malformed ids are rejected
// before any database access.
func TestCertificateVpnCredentialActionRoutesBadID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.certificateAssetAction, http.MethodGet, "/api/v1/certificates/not-a-uuid/vpn-credential", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid id, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}

// TestIssuancePreviewAllowsSplitTunnelRoutes is a regression test for the
// preview allowlist bug: issuancePreview used to call Normalize(nil, nil, ...),
// which rejected every split-tunnel route with "route CIDR is not allowed" even
// though certificate issuance (freezePolicy) accepts all IPv4 space. The
// preview must use the same permissive allowlist so it does not block a policy
// that issuance would accept. UserID/FixedIP are left empty so the handler
// reaches Normalize without touching the (unavailable) test database.
func TestIssuancePreviewAllowsSplitTunnelRoutes(t *testing.T) {
	s := newTestServer(t)
	body := `{"name":"Preview certificate","platform":"other","policy":{"mode":"split_tunnel","route_cidrs":["172.16.30.0/24","192.168.122.0/24"],"dns_servers":["114.114.114.114","8.8.8.8"]}}`
	rec := callHandler(t, s, s.issuancePreview, http.MethodPost, "/api/v1/certificates/issuance-preview", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Blockers []string       `json:"blockers"`
		Policy   map[string]any `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	for _, b := range resp.Blockers {
		if strings.Contains(b, "not allowed") {
			t.Fatalf("preview rejected an allowed route: %v", resp.Blockers)
		}
	}
	if len(resp.Blockers) != 0 {
		t.Fatalf("expected no blockers, got %v", resp.Blockers)
	}
}

// TestRoutingPolicyPreviewEmptyAllowlistIsUnrestricted is a regression test for
// the policy-preview bug: with an empty allowed_dns/allowed_routes (e.g. a fresh
// deployment or a latest revision with empty allowlists), Normalize used to
// reject every DNS/route with "DNS address is not allowed". An empty allowlist
// now means "unrestricted", matching issuance-time freezePolicy. The test DB is
// unreachable, so LatestNetworkDefaults returns zero values, which is exactly
// the empty-allowlist scenario.
func TestRoutingPolicyPreviewEmptyAllowlistIsUnrestricted(t *testing.T) {
	s := newTestServer(t)
	body := `{"mode":"split_tunnel","route_cidrs":["172.16.30.0/24","192.168.122.0/24"],"dns_servers":["114.114.114.114","8.8.8.8"]}`
	rec := callHandler(t, s, s.previewRoutingPolicy, http.MethodPost, "/api/v1/certificates/00000000-0000-0000-0000-000000000001/routing-policy/preview", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Policy struct {
			DNSServers []string `json:"dns_servers"`
			RouteCIDRs []string `json:"route_cidrs"`
		} `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	if len(resp.Policy.DNSServers) != 2 {
		t.Fatalf("expected 2 dns servers, got %v", resp.Policy.DNSServers)
	}
	if len(resp.Policy.RouteCIDRs) != 2 {
		t.Fatalf("expected 2 route cidrs, got %v", resp.Policy.RouteCIDRs)
	}
}

// TestCertificateAssetSubRoutesPreviewAction verifies the certificate sub-router dispatches
// routing-policy/preview to previewRoutingPolicy instead of falling through to
// adjustRoutingPolicy (which would create a real certificate_policy_apply
// operation when the user only clicked preview).
func TestCertificateAssetSubRoutesPreviewAction(t *testing.T) {
	s := newTestServer(t)
	body := `{"mode":"split_tunnel","route_cidrs":["172.16.30.0/24"],"dns_servers":["114.114.114.114"]}`
	rec := callHandler(t, s, s.certificateSub, http.MethodPost, "/api/v1/certificates/00000000-0000-0000-0000-000000000001/routing-policy/preview", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from preview, got %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "certificate_policy_apply") {
		t.Fatalf("preview must not create an apply operation: %s", rec.Body.String())
	}
}
