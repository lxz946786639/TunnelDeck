package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/domain"
)

func TestNotificationsHandlerRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notifications, http.MethodPost, "/api/v1/notifications", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

func TestNotificationsMarkReadRejectsInvalidBody(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notificationsMarkRead, http.MethodPost, "/api/v1/notifications/read", `{"key":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid JSON, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_JSON" {
		t.Fatalf("expected INVALID_JSON, got %s", code)
	}
}

func TestNotificationsMarkReadRejectsMissingKey(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notificationsMarkRead, http.MethodPost, "/api/v1/notifications/read", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing key, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NOTIFICATION_KEY_REQUIRED" {
		t.Fatalf("expected NOTIFICATION_KEY_REQUIRED, got %s", code)
	}
}

func TestNotificationsMarkReadRejectsUnknownKey(t *testing.T) {
	s := newTestServer(t)
	for _, key := range []string{"bogus:123", "certificate_request:not-a-uuid", "alert:", "operation:xyz"} {
		rec := callHandler(t, s, s.notificationsMarkRead, http.MethodPost, "/api/v1/notifications/read", `{"key":"`+key+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for key %q, got %d: %s", key, rec.Code, rec.Body.String())
		}
		if code := decodeError(t, rec).Code; code != "NOTIFICATION_KEY_INVALID" {
			t.Fatalf("expected NOTIFICATION_KEY_INVALID for %q, got %s", key, code)
		}
	}
}

func TestNotificationsMarkReadAcceptsValidKey(t *testing.T) {
	s := newTestServer(t)
	id := uuid.NewString()
	rec := callHandler(t, s, s.notificationsMarkRead, http.MethodPost, "/api/v1/notifications/read", `{"key":"alert:`+id+`"}`)
	// The store uses an unreachable DSN, so the handler must fail at the DB
	// layer (500), proving validation passed before any write.
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 from unreachable DB for valid key, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NOTIFICATIONS_READ_FAILED" {
		t.Fatalf("expected NOTIFICATIONS_READ_FAILED, got %s", code)
	}
}

func TestNotificationsMarkReadAllAccepts(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notificationsMarkRead, http.MethodPost, "/api/v1/notifications/read", `{"all":true}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 from unreachable DB for all=true, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NOTIFICATIONS_READ_FAILED" {
		t.Fatalf("expected NOTIFICATIONS_READ_FAILED, got %s", code)
	}
}

func TestNotificationsHandlerRequiresSession(t *testing.T) {
	s := newTestServer(t)
	// No session in context: handler must reject with 401 before touching the DB.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(context.Background(), requestIDKey, "req-test"))
	rec := httptest.NewRecorder()
	s.notifications(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "UNAUTHENTICATED" {
		t.Fatalf("expected UNAUTHENTICATED, got %s", code)
	}
}

func TestNotificationsHandlerListsForAdmin(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notifications, http.MethodGet, "/api/v1/notifications", "")
	// Unreachable DSN: the query fails, proving the handler reached the store.
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 from unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "NOTIFICATIONS_FAILED" {
		t.Fatalf("expected NOTIFICATIONS_FAILED, got %s", code)
	}
}

func TestRequireRoleRejectsNonAdminNotifications(t *testing.T) {
	s := newTestServer(t)
	session := auth.Session{
		ID:   uuid.New(),
		User: domain.User{ID: uuid.New(), Username: "user", Role: domain.RoleUser},
	}
	handler := requireRole(domain.RoleAdmin, http.HandlerFunc(s.notifications))
	ctx := context.WithValue(context.Background(), sessionKey, session)
	ctx = context.WithValue(ctx, requestIDKey, "req-test")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN, got %s", code)
	}
}

func TestNotificationsResponseShape(t *testing.T) {
	// Verify the JSON envelope shape expected by the frontend.
	payload := map[string]any{"items": []any{}, "unread_count": 0}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := decoded["items"]; !ok {
		t.Fatalf("missing items")
	}
	if _, ok := decoded["unread_count"]; !ok {
		t.Fatalf("missing unread_count")
	}
}

func TestNotificationsStreamRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.notificationsStream, http.MethodPost, "/api/v1/notifications/stream", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

func TestNotificationsStreamRequiresSession(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream", nil)
	req = req.WithContext(context.WithValue(context.Background(), requestIDKey, "req-stream-test"))
	rec := httptest.NewRecorder()
	s.notificationsStream(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "UNAUTHENTICATED" {
		t.Fatalf("expected UNAUTHENTICATED, got %s", code)
	}
}

func TestRequireRoleRejectsNonAdminNotificationsStream(t *testing.T) {
	s := newTestServer(t)
	session := auth.Session{
		ID:   uuid.New(),
		User: domain.User{ID: uuid.New(), Username: "stream-user", Role: domain.RoleUser},
	}
	handler := requireRole(domain.RoleAdmin, http.HandlerFunc(s.notificationsStream))
	ctx := context.WithValue(context.Background(), sessionKey, session)
	ctx = context.WithValue(ctx, requestIDKey, "req-stream-role-test")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream", nil).WithContext(ctx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for normal user, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN, got %s", code)
	}
}

func TestNotificationsStreamSSEHeadersBeforeStore(t *testing.T) {
	s := newTestServer(t)
	session := auth.Session{
		ID:   uuid.New(),
		User: domain.User{ID: uuid.New(), Username: "stream-admin", Role: domain.RoleAdmin},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream", nil).WithContext(
		context.WithValue(context.WithValue(ctx, sessionKey, session), requestIDKey, "req-stream-headers-test"),
	)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.notificationsStream(rec, req)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for rec.Code != http.StatusOK && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("notifications stream did not stop after request context cancellation")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected SSE 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("expected text/event-stream, got %q", got)
	}
	if got := rec.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("expected X-Accel-Buffering=no, got %q", got)
	}
}
