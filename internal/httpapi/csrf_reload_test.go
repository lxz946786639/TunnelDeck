package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/store"
)

// TestCSRFReloadFlowWithDB reproduces the exact browser flow that was failing:
// login -> page reload (GET /me re-issues the CSRF token) -> authenticated write
// carrying the re-issued token. It runs the real middleware chain (withCSRF ->
// withSession -> handler) against a live database and skips when no database is
// available.
func TestCSRFReloadFlowWithDB(t *testing.T) {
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
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := config.Config{
		CookieName:      "tunneldeck_session",
		CSRFHeader:      "X-CSRF-Token",
		CookieSecure:    false,
		CSRFSecret:      "test-csrf-secret",
	}
	s := NewServer(cfg, st, agentclient.Client{})
	// The captcha image cannot be solved from a test; swap in a double so the
	// rest of the login chain (session, CSRF, password) stays real.
	s.Captcha = alwaysPassCaptcha{}
	handler := s.Handler()

	// 1. Bootstrap an admin user with a known password.
	pass := "CsrfTest!227"
	hash, err := s.Auth.HashPassword(pass)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	_, _ = st.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, display_name, role, account_type, state, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, 'csrf-test', 'admin', 'long', 'active', now(), now())
		ON CONFLICT (username) DO UPDATE SET password_hash = EXCLUDED.password_hash, state = 'active'`, "csrf-test-admin", hash)

	// 2. Login and capture the session cookie + CSRF token.
	loginBody := `{"username":"csrf-test-admin","password":"` + pass + `"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if loginResp.CSRFToken == "" {
		t.Fatalf("login did not return a csrf_token")
	}
	cookie := sessionCookieFromRecorder(t, loginRec, cfg.CookieName)

	// 3. Simulate a page reload: GET /me must re-issue the CSRF token.
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meReq.AddCookie(cookie)
	meRec := httptest.NewRecorder()
	handler.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("/me failed after reload: %d %s", meRec.Code, meRec.Body.String())
	}
	var meResp struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(meRec.Body.Bytes(), &meResp); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if meResp.CSRFToken == "" {
		t.Fatalf("/me did not re-issue csrf_token after reload")
	}
	// The derived token is stable per session, so /me must re-issue exactly the
	// token handed out at login. A mismatch here was the original bug: /me used
	// to return the stored hash, which the client could not use to sign writes.
	if meResp.CSRFToken != loginResp.CSRFToken {
		t.Fatalf("/me re-issued a different token than login: login=%q me=%q", loginResp.CSRFToken, meResp.CSRFToken)
	}

	// 4. Authenticated write carrying the re-issued token must pass CSRF.
	writeReq := httptest.NewRequest(http.MethodPost, "/api/v1/network/discover/run", strings.NewReader(""))
	writeReq.AddCookie(cookie)
	writeReq.Header.Set(cfg.CSRFHeader, meResp.CSRFToken)
	writeRec := httptest.NewRecorder()
	handler.ServeHTTP(writeRec, writeReq)
	// The write may fail downstream (agent/docker unavailable) but must NOT be a
	// CSRF rejection. A 403 CSRF_REQUIRED means the reload flow is still broken.
	if writeRec.Code == http.StatusForbidden {
		var envelope errorEnvelope
		_ = json.Unmarshal(writeRec.Body.Bytes(), &envelope)
		if envelope.Error.Code == "CSRF_REQUIRED" {
			t.Fatalf("write after reload was rejected by CSRF: %s", writeRec.Body.String())
		}
	}
}

func sessionCookieFromRecorder(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("session cookie %q not set", name)
	return nil
}
