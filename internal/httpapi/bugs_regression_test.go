package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// withRequestContext injects an authenticated session and request id into the
// context, mirroring what the middleware chain does for a real request.
func withRequestContext(session auth.Session) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, sessionKey, session)
	return context.WithValue(ctx, requestIDKey, "req-test")
}

// TestBuildRequestPolicySnapshotFromDefaults verifies that a certificate request
// always receives a server-default policy snapshot, never the user-submitted
// policy. Routing policy is admin-only: the snapshot is inherited, sourced as
// server_default, and carries the current defaults' mode/DNS plus the
// authoritative route table's routes.
func TestBuildRequestPolicySnapshotFromDefaults(t *testing.T) {
	defaults := store.NetworkDefaults{
		Mode:          "split_tunnel",
		DNSServers:    []string{"114.114.114.114"},
		AllowedRoutes: []string{"172.16.30.0/24"},
		AllowedDNS:    []string{},
	}
	policy, err := buildRequestPolicySnapshot(defaults, []string{"172.16.30.0/24"})
	if err != nil {
		t.Fatalf("buildRequestPolicySnapshot: %v", err)
	}
	if policy.Mode != domain.PolicySplitTunnel {
		t.Fatalf("expected split_tunnel, got %s", policy.Mode)
	}
	if !policy.Inherited {
		t.Fatal("expected inherited snapshot")
	}
	if policy.Source != string(domain.PolicySourceServerDefault) {
		t.Fatalf("expected source server_default, got %s", policy.Source)
	}
	if len(policy.RouteCIDRs) != 1 || policy.RouteCIDRs[0] != "172.16.30.0/24" {
		t.Fatalf("expected default routes, got %v", policy.RouteCIDRs)
	}
	if len(policy.DNSServers) != 1 || policy.DNSServers[0] != "114.114.114.114" {
		t.Fatalf("expected default DNS, got %v", policy.DNSServers)
	}

	// Invalid or empty mode falls back to split_tunnel.
	policy, err = buildRequestPolicySnapshot(store.NetworkDefaults{Mode: ""}, []string{"172.16.30.0/24"})
	if err != nil {
		t.Fatalf("buildRequestPolicySnapshot empty mode: %v", err)
	}
	if policy.Mode != domain.PolicySplitTunnel {
		t.Fatalf("expected split_tunnel fallback, got %s", policy.Mode)
	}
}

// TestMyCertificateRequestIgnoresUserPolicy verifies the portal submit endpoint no
// longer trusts a client-submitted policy. The request body may still carry a
// policy field (legacy clients) without being rejected; the stored policy is
// always rebuilt from server defaults. With the dead-DB test server the handler
// reaches LatestNetworkDefaults and fails downstream, proving decode accepted
// the payload and the policy field did not trigger INVALID_JSON.
func TestMyCertificateRequestIgnoresUserPolicy(t *testing.T) {
	s := newTestServer(t)
	user := domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}
	session := auth.Session{ID: uuid.New(), User: user, Token: "session-token", CSRFToken: "csrf"}

	body := `{"kind":"new_certificate","certificate_name":"test","platform":"Windows","validity_days":365,"vpn_credential_mode":"auto","policy":{"mode":"full_tunnel","route_cidrs":["0.0.0.0/0"]}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/certificate-requests", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withRequestContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateRequests(rec, req)
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("user policy must not be rejected as INVALID_JSON: %s", rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code == "INVALID_JSON" {
		t.Fatalf("expected downstream error, not INVALID_JSON: %s", rec.Body.String())
	}
}

// TestNetworkDefaultsSaveAcceptsRoundTrippedUpdatedAt guards the save bug: the
// frontend echoes back the `updated_at` field returned by GET /network/defaults.
// decodeJSON disallows unknown fields, so the handler struct must accept it or a
// otherwise-valid save is rejected as INVALID_JSON (400).
func TestNetworkDefaultsSaveAcceptsRoundTrippedUpdatedAt(t *testing.T) {
	s := newTestServer(t)
	// route_cidrs is retired server-side; a legacy client may still echo it back
	// without breaking the save (decode ignores retired keys it no longer reads).
	body := `{"mode":"split_tunnel","dns_servers":["114.114.114.114"],"allowed_routes":[],"allowed_dns":[],"nat_enabled":false,"nat_chain":"TunnelDeck","forward_enabled":false,"updated_at":"2026-12-19T01:00:00Z"}`
	rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", body)
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("save with round-tripped updated_at must not be rejected as invalid JSON: %s", rec.Body.String())
	}
	// No live database in this test, so the save is expected to fail downstream
	// (NETWORK_DEFAULTS_SAVE_FAILED). The key assertion is that decode passed.
	if code := decodeError(t, rec).Code; code == "INVALID_JSON" {
		t.Fatalf("expected a downstream error, not INVALID_JSON: %s", rec.Body.String())
	}
}

// TestNetworkDefaultsSaveRejectsInvalidNatChain verifies the NAT chain name is
// rejected at save time (400 INVALID_NAT_CHAIN), not deferred to the
// apply-to-host step. Validation happens before any DB access, so the
// dead-DB test server still exercises the full path.
func TestNetworkDefaultsSaveRejectsInvalidNatChain(t *testing.T) {
	s := newTestServer(t)
	for _, chain := range []string{"bad;chain", "has space", strings.Repeat("a", 29), "POSTROUTING", "DOCKER-USER"} {
		body := `{"mode":"full_tunnel","nat_enabled":true,"nat_chain":"` + chain + `","forward_enabled":true}`
		rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("chain %q: expected 400, got %d: %s", chain, rec.Code, rec.Body.String())
		}
		if code := decodeError(t, rec).Code; code != "INVALID_NAT_CHAIN" {
			t.Fatalf("chain %q: expected INVALID_NAT_CHAIN, got %s", chain, rec.Body.String())
		}
	}
}

// TestNetworkDefaultsSaveAcceptsEmptyNatChain verifies an empty chain name is
// normalized to the default (TunnelDeck) at save time instead of being stored
// empty. With the dead-DB test server the save fails downstream, which proves
// validation passed.
func TestNetworkDefaultsSaveAcceptsEmptyNatChain(t *testing.T) {
	s := newTestServer(t)
	body := `{"mode":"full_tunnel","nat_enabled":true,"nat_chain":"","forward_enabled":true}`
	rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", body)
	if code := decodeError(t, rec).Code; code == "INVALID_NAT_CHAIN" {
		t.Fatalf("empty chain must fall back to the default, not be rejected: %s", rec.Body.String())
	}
}

// TestMeReissuesCSRFToken verifies that GET /me returns the CSRF token derived
// from the session token, so the frontend can restore it after a page reload
// instead of failing every subsequent write with a CSRF error.
func TestMeReissuesCSRFToken(t *testing.T) {
	s := newTestServer(t)
	user := domain.User{ID: uuid.New(), Username: "admin", Role: domain.RoleAdmin}
	sessionToken := "session-token"
	expected := config.DeriveCSRFToken(s.Config.CSRFSecret, sessionToken)
	// Build the session the same way FromRequest does: derive the CSRF token
	// from the session token and carry it for re-issue.
	session := auth.Session{ID: uuid.New(), User: user, Token: sessionToken, CSRFToken: expected}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req = req.WithContext(withRequestContext(session))
	rec := httptest.NewRecorder()
	s.me(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode /me payload: %v", err)
	}
	if payload.CSRFToken != expected {
		t.Fatalf("expected /me to re-issue derived CSRF token %q, got %q", expected, payload.CSRFToken)
	}
}

// TestCSRFMatchesAcceptsDerivedToken documents the contract the frontend relies
// on: the token derived for a session must pass CSRFMatches, and an empty or
// wrong token must be rejected.
func TestCSRFMatchesAcceptsDerivedToken(t *testing.T) {
	secret := "test-secret"
	sessionToken := "session-token"
	derived := config.DeriveCSRFToken(secret, sessionToken)
	if !auth.CSRFMatches(secret, sessionToken, derived) {
		t.Fatalf("CSRFMatches must accept the derived token")
	}
	if auth.CSRFMatches(secret, sessionToken, "") {
		t.Fatalf("CSRFMatches must reject an empty token")
	}
	if auth.CSRFMatches(secret, sessionToken, "wrong-token") {
		t.Fatalf("CSRFMatches must reject a wrong token")
	}
}

// TestNormalizeCertificateAssetPlatform verifies the platform normalization used by
// certificate-request submission and approval: canonical values pass through,
// case/spacing variants are mapped, empty becomes "other", and unknown
// values are rejected so the API can return a clear 400 instead of letting
// the certificates.platform check constraint fail with a 500.
func TestNormalizeCertificateAssetPlatform(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"", "other", true},
		{"   ", "other", true},
		{"Windows", "Windows", true},
		{"windows", "Windows", true},
		{"WINDOWS", "Windows", true},
		{"  windows  ", "Windows", true},
		{"macOS", "macOS", true},
		{"macos", "macOS", true},
		{"Mac OS", "macOS", true},
		{"osx", "macOS", true},
		{"Linux", "Linux", true},
		{"linux", "Linux", true},
		{"iOS", "iOS", true},
		{"ios", "iOS", true},
		{"iPhone", "iOS", true},
		{"Android", "Android", true},
		{"android", "Android", true},
		{"other", "other", true},
		{"Other", "other", true},
		{"Symbian", "", false},
		{"window", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeCertificateAssetPlatform(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("normalizeCertificateAssetPlatform(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

// TestNetworkDefaultsSaveRejectsInconsistentDns guards the root cause of the
// "DNS address is not allowed" certificate-request outage: default DNS outside
// the approved DNS range used to be saved without complaint and only surfaced
// later as an opaque policy error blocking every portal submission. The save
// endpoint must reject the contradiction with 400 NETWORK_DEFAULTS_INVALID
// before touching the database (validation runs pre-DB, so the dead-DB test
// server still exercises the full path).
func TestNetworkDefaultsSaveRejectsInconsistentDns(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		name string
		body string
	}{
		{
			"dns outside approved range",
			`{"mode":"split_tunnel","dns_servers":["114.114.114.114","8.8.8.8"],"allowed_routes":[],"allowed_dns":["114.114.114.114"],"nat_enabled":true,"nat_chain":"TunnelDeck","forward_enabled":true}`,
		},
		{
			"dns not a valid IPv4 address",
			`{"mode":"split_tunnel","dns_servers":["not-an-ip"],"allowed_routes":[],"allowed_dns":[],"nat_enabled":true,"nat_chain":"TunnelDeck","forward_enabled":true}`,
		},
	}
	for _, tc := range cases {
		rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if code := decodeError(t, rec).Code; code != "NETWORK_DEFAULTS_INVALID" {
			t.Fatalf("%s: expected NETWORK_DEFAULTS_INVALID, got %s: %s", tc.name, code, rec.Body.String())
		}
	}
}

// TestNetworkDefaultsSaveRejectsDefaultRouteOutsideAllowlist mirrors the DNS
// check for routes: a default push route outside the approved route range
// would fail the same policy-snapshot validation on every certificate request.
func TestNetworkDefaultsSaveRejectsDefaultRouteOutsideAllowlist(t *testing.T) {
	s := newTestServer(t)
	body := `{"mode":"split_tunnel","dns_servers":[],"allowed_routes":["172.16.30.0/24"],"default_routes":["10.0.0.0/8"],"allowed_dns":[],"nat_enabled":true,"nat_chain":"TunnelDeck","forward_enabled":true}`
	rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NETWORK_DEFAULTS_INVALID" {
		t.Fatalf("expected NETWORK_DEFAULTS_INVALID, got %s: %s", code, rec.Body.String())
	}
}

// TestNetworkDefaultsSaveAcceptsConsistentDefaults verifies that a
// self-consistent configuration passes the new save-time validation. With the
// dead-DB test server the save then fails downstream (NETWORK_DEFAULTS_SAVE_
// FAILED), which proves validation passed.
func TestNetworkDefaultsSaveAcceptsConsistentDefaults(t *testing.T) {
	s := newTestServer(t)
	body := `{"mode":"split_tunnel","dns_servers":["114.114.114.114"],"allowed_routes":["172.16.30.0/24"],"default_routes":["172.16.30.0/24"],"allowed_dns":["114.114.114.114"],"nat_enabled":true,"nat_chain":"TunnelDeck","forward_enabled":true}`
	rec := callHandler(t, s, s.networkDefaults, http.MethodPost, "/api/v1/network/defaults", body)
	if code := decodeError(t, rec).Code; code == "NETWORK_DEFAULTS_INVALID" {
		t.Fatalf("consistent defaults must pass validation: %s", rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NETWORK_DEFAULTS_SAVE_FAILED" {
		t.Fatalf("expected downstream NETWORK_DEFAULTS_SAVE_FAILED, got %s: %s", code, rec.Body.String())
	}
}

// TestBuildRequestPolicySnapshotRejectsInconsistentDefaults pins the failure
// mode that made the outage visible: when server defaults contradict their own
// allowlists, the snapshot build fails, and the portal submit endpoint turns
// that into SERVER_DEFAULTS_INCONSISTENT instead of a raw policy error.
func TestBuildRequestPolicySnapshotRejectsInconsistentDefaults(t *testing.T) {
	defaults := store.NetworkDefaults{
		Mode:       "split_tunnel",
		DNSServers: []string{"114.114.114.114", "8.8.8.8"},
		AllowedDNS: []string{"114.114.114.114"},
	}
	if _, err := buildRequestPolicySnapshot(defaults, []string{"172.16.30.0/24"}); err == nil {
		t.Fatal("expected snapshot build to fail for defaults outside the DNS allowlist")
	}
}
