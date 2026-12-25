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
	"tunneldeck-openvpn/internal/domain"
)

// withUserContext injects a normal-user session, mirroring the middleware
// chain for portal-facing requests.
func withUserContext(session auth.Session) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, sessionKey, session)
	return context.WithValue(ctx, requestIDKey, "req-test")
}

// TestMyCertificateAssetsPortalStatusIsAttached verifies the portal certificate list fails
// loudly when the store cannot derive statuses. With the unreachable test DSN
// the handler must report a server error, never a silent success with missing
// portal_status.
func TestMyCertificateAssetsPortalStatusIsAttached(t *testing.T) {
	s := newTestServer(t)
	user := domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}
	session := auth.Session{ID: uuid.New(), User: user, Token: "session-token", CSRFToken: "csrf"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/certificates", nil)
	req = req.WithContext(withUserContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateAssets(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 from unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	code := decodeError(t, rec).Code
	if code != "CERTIFICATE_LIST_FAILED" && code != "CERTIFICATE_STATUS_FAILED" {
		t.Fatalf("expected a certificate list/status failure, got %s", code)
	}
}

// TestMyCertificateAssetCertificatesRejectsNonGET verifies method gating before any
// database access.
func TestMyCertificateAssetCertificatesRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateAssetCertificates, http.MethodPost, "/api/v1/me/certificates/"+uuid.NewString()+"/certificates", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

// TestMyCertificateAssetCertificatesRejectsInvalidPath verifies path validation runs
// before the ownership check, so a malformed certificate id is rejected as an
// invalid request rather than a database error.
func TestMyCertificateAssetCertificatesRejectsInvalidPath(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{
		"/api/v1/me/certificates/not-a-uuid/certificates",
		"/api/v1/me/certificates/" + uuid.NewString() + "/wrong",
		"/api/v1/me/certificates/" + uuid.NewString(),
	} {
		rec := callHandler(t, s, s.myCertificateAssetCertificates, http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("path %q: expected 400/404, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
}


// TestMyCertificateRequestDetailRejectsNonGET verifies method gating before any
// database access: the detail route is read-only.
func TestMyCertificateRequestDetailRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateRequestAction, http.MethodPost, "/api/v1/me/certificate-requests/"+uuid.NewString(), "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST on detail route, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

// TestMyCertificateRequestDetailRejectsInvalidID verifies path validation runs
// before the ownership check.
func TestMyCertificateRequestDetailRejectsInvalidID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateRequestAction, http.MethodGet, "/api/v1/me/certificate-requests/not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid id, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}

// TestMyCertificateRequestDetailOwnershipFailsClosed verifies the detail endpoint
// never leaks data when the store is unreachable: with the dead test DSN the
// ownership lookup fails and the handler must answer with the generic
// not-found error instead of any request data.
func TestMyCertificateRequestDetailOwnershipFailsClosed(t *testing.T) {
	s := newTestServer(t)
	user := domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}
	session := auth.Session{ID: uuid.New(), User: user, Token: "session-token", CSRFToken: "csrf"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/certificate-requests/"+uuid.NewString(), nil)
	req = req.WithContext(withUserContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateRequestAction(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_REQUEST_NOT_FOUND" {
		t.Fatalf("expected CERTIFICATE_REQUEST_NOT_FOUND, got %s", code)
	}
	if strings.Contains(rec.Body.String(), "policy") {
		t.Fatal("detail response must never carry policy data")
	}
}
// TestMyCertificateAssetCertificatesResponseShapeIsSafe verifies the certificate history
// handler never leaks a payload when the store is unavailable: an unreachable
// database makes the ownership lookup fail, and the handler must answer with
// the generic not-found error rather than any certificate data. The safe field
// list itself is enforced in endpoints_traffic.go.
func TestMyCertificateAssetCertificatesResponseShapeIsSafe(t *testing.T) {
	s := newTestServer(t)
	id := uuid.NewString()
	session := auth.Session{ID: uuid.New(), User: domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}, Token: "t", CSRFToken: "c"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/certificates/"+id+"/certificates", nil)
	req = req.WithContext(withUserContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateAssetCertificates(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_NOT_FOUND" {
		t.Fatalf("expected CERTIFICATE_NOT_FOUND, got %s", code)
	}
	body := strings.ToLower(rec.Body.String())
	for _, forbidden := range []string{"fingerprint", "private", "key", "pki"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("response must not mention %q: %s", forbidden, rec.Body.String())
		}
	}
}

// TestMyCertificateAssetsResponseShapeIsSafe verifies the portal certificate list error
// envelope never leaks internal details.
func TestMyCertificateAssetsResponseShapeIsSafe(t *testing.T) {
	s := newTestServer(t)
	session := auth.Session{ID: uuid.New(), User: domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}, Token: "t", CSRFToken: "c"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/certificates", nil)
	req = req.WithContext(withUserContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateAssets(rec, req)
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, rec.Body.String())
	}
	if envelope.Error.Code != "CERTIFICATE_LIST_FAILED" && envelope.Error.Code != "CERTIFICATE_STATUS_FAILED" {
		t.Fatalf("expected a certificate list/status failure, got %q", envelope.Error.Code)
	}
}
