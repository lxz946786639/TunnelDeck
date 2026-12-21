package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// newTestServer builds a Server whose Store uses an unparsable DSN so every
// database call fails fast. Handler-level validation (method, role, CSRF,
// input shape, idempotency handling) is exercised without a database.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.Config{
		CookieName:          "tunneldeck_session",
		CSRFHeader:          "X-CSRF-Token",
		VpnCredentialSecret: "test-credential-secret",
	}
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewServer(cfg, &store.Store{DB: db}, agentclient.Client{})
}

// callHandler invokes a handler directly with an authenticated admin session
// in the request context, bypassing the cookie/CSRF/session middleware that
// requires a live database.
func callHandler(t *testing.T, s *Server, handler http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	session := auth.Session{
		ID:        uuid.New(),
		User:      domain.User{ID: uuid.New(), Username: "admin", Role: domain.RoleAdmin},
		Token:     "test-token",
		CSRFToken: "test-csrf",
	}
	ctx := context.WithValue(context.Background(), sessionKey, session)
	ctx = context.WithValue(ctx, requestIDKey, "req-test")
	reader := strings.NewReader(body)
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) apiErrorBody {
	t.Helper()
	var envelope errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v (%s)", err, rec.Body.String())
	}
	return envelope.Error
}

func TestDeviceCreateRejectsInvalidJSON(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.devices, http.MethodPost, "/api/v1/devices", `{"name":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid JSON, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_JSON" {
		t.Fatalf("expected INVALID_JSON, got %s", code)
	}
}

func TestDeviceCreateRequiresName(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.devices, http.MethodPost, "/api/v1/devices", `{"platform":"other"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing name, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "DEVICE_INVALID" {
		t.Fatalf("expected DEVICE_INVALID, got %s", code)
	}
}

func TestDeviceCreateRejectsUnknownFields(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.devices, http.MethodPost, "/api/v1/devices", `{"name":"ok","hacker":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCertificateIssueRejectsUnknownFields(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.certificateIssue, http.MethodPost, "/api/v1/certificates/issue", `{"device_id":"not-a-uuid","bogus":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid payload, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCertificateIssueWithoutDatabaseFails(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.certificateIssue, http.MethodPost, "/api/v1/certificates/issue", `{"purpose":"issue"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 OPERATION_CREATE_FAILED, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "OPERATION_CREATE_FAILED" {
		t.Fatalf("expected OPERATION_CREATE_FAILED, got %s", code)
	}
}

func TestDeviceRequestActionRejectsBadAction(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.deviceRequestAction, http.MethodPost, "/api/v1/device-requests/"+id.String()+"/maybe", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown action, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "DEVICE_REQUEST_ACTION_INVALID" {
		t.Fatalf("expected DEVICE_REQUEST_ACTION_INVALID, got %s", code)
	}
}

func TestDeviceRequestActionRejectsBadID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.deviceRequestAction, http.MethodPost, "/api/v1/device-requests/not-a-uuid/approve", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid id, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}

func TestDeviceRequestActionRejectsGet(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.deviceRequestAction, http.MethodGet, "/api/v1/device-requests/"+uuid.NewString()+"/approve", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCertificateActionRejectsBadAction(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.certificateAction, http.MethodPost, "/api/v1/certificates/"+id.String()+"/explode", `{}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown certificate action, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCertificateActionRejectsBadID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.certificateAction, http.MethodPost, "/api/v1/certificates/not-a-uuid/renew", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid certificate id, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDiagnosticsRejectsUnknownCheck(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.diagnostics, http.MethodPost, "/api/v1/diagnostics/rm-rf", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown check, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "DIAGNOSTIC_INVALID" {
		t.Fatalf("expected DIAGNOSTIC_INVALID, got %s", code)
	}
}

func TestServerRestartRejectsGet(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverRestart, http.MethodGet, "/api/v1/server/restart", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET restart, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBackupCreateWithoutDatabaseFails(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.backupCreate, http.MethodPost, "/api/v1/backups", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 OPERATION_CREATE_FAILED, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateOperationRejectsUnsupportedType(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.createOperation, http.MethodPost, "/api/v1/operations", `{"type":"rm-rf","target_type":"system"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported operation type, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "OPERATION_INVALID" {
		t.Fatalf("expected OPERATION_INVALID, got %s", code)
	}
}

func TestCreateOperationAcceptsP0P1TypesShape(t *testing.T) {
	s := newTestServer(t)
	// Valid types pass validation and then fail at the (unreachable) database;
	// the response must be the create-failure conflict, not OPERATION_INVALID.
	for _, kind := range []string{"certificate_renew", "certificate_rotate", "certificate_revoke", "server_restart", "backup_create", "session_disconnect"} {
		rec := callHandler(t, s, s.createOperation, http.MethodPost, "/api/v1/operations", `{"type":"`+kind+`","target_type":"system"}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 for %s without database, got %d: %s", kind, rec.Code, rec.Body.String())
		}
	}
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	s := newTestServer(t)
	handler := s.Handler()
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/devices"},
		{http.MethodPost, "/api/v1/devices"},
		{http.MethodPost, "/api/v1/certificates/issue"},
		{http.MethodPost, "/api/v1/server/restart"},
		{http.MethodPost, "/api/v1/backups"},
		{http.MethodGet, "/api/v1/logs"},
		{http.MethodPost, "/api/v1/diagnostics/agent_health"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 401/403 without session, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCSRFProtectedWritesRequireToken(t *testing.T) {
	s := newTestServer(t)
	handler := s.Handler()
	// A session cookie without a CSRF header must be rejected on writes.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/devices", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: s.Config.CookieName, Value: "any-token"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF_REQUIRED, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CSRF_REQUIRED" {
		t.Fatalf("expected CSRF_REQUIRED, got %s", code)
	}
}

func TestHealthEndpointsWorkWithoutDB(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected live 200, got %d", rec.Code)
	}
}

// TestAutoIssueForRequestRequiresValidDeviceName verifies the approval-time
// auto-issuance guard: a request whose device name is too short must fail
// before any database access, so the approval itself is never blocked by a
// malformed request row.
func TestAutoIssueForRequestRequiresValidDeviceName(t *testing.T) {
	s := newTestServer(t)
	request := store.DeviceRequest{ID: uuid.New(), UserID: uuid.New(), Kind: "new_device", DeviceName: "x", Platform: "Windows", State: "approved"}
	if _, err := s.autoIssueForRequest(context.Background(), httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/device-requests/"+request.ID.String()+"/approve", nil), request, nil); err == nil {
		t.Fatal("expected short device name to be rejected")
	}
	request.DeviceName = strings.Repeat("ab", 33) // 66 characters
	if _, err := s.autoIssueForRequest(context.Background(), httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/device-requests/"+request.ID.String()+"/approve", nil), request, nil); err == nil {
		t.Fatal("expected over-long device name to be rejected")
	}
}
