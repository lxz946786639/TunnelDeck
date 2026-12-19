package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/domain"
)

// withRequestContext injects an authenticated session and request id into the
// context, mirroring what the middleware chain does for a real request.
func withRequestContext(session auth.Session) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, sessionKey, session)
	return context.WithValue(ctx, requestIDKey, "req-test")
}

// TestNetworkDefaultsSaveAcceptsRoundTrippedUpdatedAt guards the save bug: the
// frontend echoes back the `updated_at` field returned by GET /network/defaults.
// decodeJSON disallows unknown fields, so the handler struct must accept it or a
// otherwise-valid save is rejected as INVALID_JSON (400).
func TestNetworkDefaultsSaveAcceptsRoundTrippedUpdatedAt(t *testing.T) {
	s := newTestServer(t)
	body := `{"route_cidrs":["172.16.30.0/24"],"dns_servers":["114.114.114.114"],"allowed_routes":[],"allowed_dns":[],"nat_enabled":false,"nat_chain":"TunnelDeck","forward_enabled":false,"updated_at":"2026-12-19T01:00:00Z"}`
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
