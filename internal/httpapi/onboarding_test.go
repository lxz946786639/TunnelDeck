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

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// callHandlerWithStoredUser invokes a handler with a session whose User is
// loaded from the database, so handlers like /me serialize real stored fields.
func callHandlerWithStoredUser(t *testing.T, s *Server, handler http.HandlerFunc, st *store.Store, userID uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	u, err := st.FindUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	sess := auth.Session{ID: uuid.New(), User: u, Token: "test-token", CSRFToken: "test-csrf"}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withRequestContext(sess))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// TestOnboardingProgressAndCompletionWithDB covers the full guide lifecycle:
// unmarked user reports no download and /me omits the completion field; POST
// marks completion idempotently (first timestamp wins); a recorded successful
// download flips the progress flag.
func TestOnboardingProgressAndCompletionWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "引导用户", domain.RoleUser, domain.AccountActive)

	// Unmarked: GET reports false, /me omits onboarding_completed_at.
	rec := callHandlerWithStoredUser(t, s, s.myOnboarding, st, userID, http.MethodGet, "/api/v1/me/onboarding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var progress struct {
		ClientPackageDownloaded bool `json:"client_package_downloaded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &progress); err != nil {
		t.Fatalf("decode progress: %v", err)
	}
	if progress.ClientPackageDownloaded {
		t.Fatal("fresh user should not have a client package download")
	}

	meRec := callHandlerWithStoredUser(t, s, s.me, st, userID, http.MethodGet, "/api/v1/me", "")
	var meBody map[string]json.RawMessage
	if err := json.Unmarshal(meRec.Body.Bytes(), &meBody); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if _, ok := meBody["user"]; !ok {
		t.Fatalf("/me missing user object: %s", meRec.Body.String())
	}
	var meUser map[string]any
	_ = json.Unmarshal(meBody["user"], &meUser)
	if _, ok := meUser["onboarding_completed_at"]; ok {
		t.Fatalf("/me should omit onboarding_completed_at before completion: %s", meRec.Body.String())
	}

	// POST marks completion; the field then appears on /me.
	rec = callHandlerWithStoredUser(t, s, s.myOnboarding, st, userID, http.MethodPost, "/api/v1/me/onboarding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	first, err := st.FindUser(ctx, userID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if first.OnboardingCompletedAt == nil {
		t.Fatal("onboarding_completed_at should be set after POST")
	}

	meRec = callHandlerWithStoredUser(t, s, s.me, st, userID, http.MethodGet, "/api/v1/me", "")
	_ = json.Unmarshal(meRec.Body.Bytes(), &meBody)
	_ = json.Unmarshal(meBody["user"], &meUser)
	if _, ok := meUser["onboarding_completed_at"]; !ok {
		t.Fatalf("/me should carry onboarding_completed_at after completion: %s", meRec.Body.String())
	}

	// Second POST is idempotent: the first completion timestamp wins.
	time.Sleep(50 * time.Millisecond)
	rec = callHandlerWithStoredUser(t, s, s.myOnboarding, st, userID, http.MethodPost, "/api/v1/me/onboarding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("second POST status=%d, want 200", rec.Code)
	}
	second, err := st.FindUser(ctx, userID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !second.OnboardingCompletedAt.Equal(*first.OnboardingCompletedAt) {
		t.Fatalf("completion time changed on repeat POST: %v vs %v", first.OnboardingCompletedAt, second.OnboardingCompletedAt)
	}

	// A recorded successful download flips the progress flag. Anonymous rows
	// (NULL user_id) never count.
	packageID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO client_packages(id, platform, name, version, kind, state, created_by)
		VALUES ($1, 'windows', 'onboarding-test', '0.0.1', 'package', 'published', $2)`, packageID, userID); err != nil {
		t.Fatalf("insert client package: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_package_events WHERE package_id=$1", packageID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id=$1", packageID)
	})
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO client_package_events(id, package_id, user_id, event_type, result)
		VALUES ($1, $2, $3, 'download', 'succeeded')`, uuid.New(), packageID, userID); err != nil {
		t.Fatalf("insert package event: %v", err)
	}
	rec = callHandlerWithStoredUser(t, s, s.myOnboarding, st, userID, http.MethodGet, "/api/v1/me/onboarding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET after download status=%d, want 200", rec.Code)
	}
	progress = struct {
		ClientPackageDownloaded bool `json:"client_package_downloaded"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &progress); err != nil {
		t.Fatalf("decode progress: %v", err)
	}
	if !progress.ClientPackageDownloaded {
		t.Fatal("client_package_downloaded should be true after a succeeded download event")
	}
}
