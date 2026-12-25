package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
)

func TestTrashRoutesRequireAdmin(t *testing.T) {
	server := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/trash", nil)
	ctx := context.WithValue(req.Context(), sessionKey, auth.Session{User: domain.User{Role: domain.RoleUser}})
	rec := httptest.NewRecorder()
	requireRole(domain.RoleAdmin, http.HandlerFunc(server.trash)).ServeHTTP(rec, req.WithContext(ctx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d, want 403", rec.Code)
	}
}

func TestTrashActionRejectsInvalidTargetsBeforeStoreAccess(t *testing.T) {
	server := &Server{}
	for _, path := range []string{"/api/v1/trash/account/" + "018f5f7a-4f8d-7c1a-a69a-34b01e82b321", "/api/v1/trash/user/not-a-uuid"} {
		req := httptest.NewRequest(http.MethodDelete, path, nil)
		rec := httptest.NewRecorder()
		server.trashAction(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("path %q status=%d, want 400", path, rec.Code)
		}
	}
}
