package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"context"

	"github.com/google/uuid"

	"ovpn-admin/internal/auth"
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

// TestMeReissuesCSRFToken verifies that GET /me returns the plaintext CSRF token
// carried on the request session, so the frontend can restore it after a page
// reload instead of failing every subsequent write with a CSRF error.
func TestMeReissuesCSRFToken(t *testing.T) {
	s := newTestServer(t)
	user := domain.User{ID: uuid.New(), Username: "admin", Role: domain.RoleAdmin}
	token := "session-token"
	csrf := "csrf-plaintext"
	session := s.Auth.NewSessionWithCSRF(uuid.New(), user, token, csrf)
	ctx := withRequestContext(session)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req = req.WithContext(ctx)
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
	if payload.CSRFToken != csrf {
		t.Fatalf("expected /me to re-issue CSRF token %q, got %q", csrf, payload.CSRFToken)
	}
}

// TestCSRFMatchesAcceptsReissuedToken documents the contract the frontend relies
// on: the token served by /me (the stored hash) must pass CSRFMatches, so a
// request carrying it back in the header is accepted after a reload.
func TestCSRFMatchesAcceptsReissuedToken(t *testing.T) {
	csrf := "csrf-plaintext"
	digest := sha256.Sum256([]byte(csrf))
	storedHashHex := fmt.Sprintf("%x", digest)
	if !auth.CSRFMatches(storedHashHex, csrf) {
		t.Fatalf("CSRFMatches must accept the token re-issued by /me")
	}
	if auth.CSRFMatches(storedHashHex, "") {
		t.Fatalf("CSRFMatches must reject an empty token (the reload bug)")
	}
}
