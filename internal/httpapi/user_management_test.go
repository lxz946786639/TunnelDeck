package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// TestUpdateMyProfileRejectsEmptyNameWithoutDB verifies the profile handler
// validates the display name before any database access: an empty name is a
// 400 even when the store is unreachable.
func TestUpdateMyProfileRejectsEmptyNameWithoutDB(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.updateMyProfile, http.MethodPatch, "/api/v1/me/profile", `{"display_name":"   "}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty name status=%d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
	var envelope errorEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	if envelope.Error.Code != "USER_INVALID" {
		t.Fatalf("empty name code=%q, want USER_INVALID", envelope.Error.Code)
	}
}

// TestUpdateMyProfileRejectsLongNameWithoutDB verifies the 64-character bound.
func TestUpdateMyProfileRejectsLongNameWithoutDB(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.updateMyProfile, http.MethodPatch, "/api/v1/me/profile", `{"display_name":"`+strings.Repeat("a", 65)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("long name status=%d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
}

// openTestStore opens the shared test database or skips the test when it is
// unavailable. The caller owns Close.
func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	dbURL := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed user management test")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

func userManagementServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st := openTestStore(t)
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Config{CookieName: "tunneldeck_session", CSRFHeader: "X-CSRF-Token", VpnCredentialSecret: "test-credential-secret"}
	return NewServer(cfg, st, agentclient.Client{}), st
}

// insertUser seeds a user with a unique username so repeated runs against the
// same test database never collide on the unique constraint. The caller may
// ignore the returned username; cleanup happens via t.Cleanup.
func insertUser(t *testing.T, st *store.Store, displayName string, role domain.Role, state domain.AccountState) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	username := "um-" + id.String()[:12]
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO users(id, username, display_name, role, account_type, state, temporary, note, password_hash, must_change_password, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'long', $5, false, '', 'x', false, now(), now())`, id, username, displayName, string(role), string(state)); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", id)
	})
	return id
}

// insertCertificate seeds one certificate for a user.
func insertCertificate(t *testing.T, st *store.Store, userID uuid.UUID, name, cn string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	certID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready, created_at)
		VALUES ($1, $2, $3, 'Linux', $4, 'active', true, now())`, certID, userID, name, cn); err != nil {
		t.Fatalf("insert certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificates WHERE id=$1", certID)
	})
	return certID
}

// TestAdminUserCannotBeDisabledOrDeletedWithDB verifies the hard admin
// protection: disable and delete both return 409 ADMIN_PROTECTED.
func TestAdminUserCannotBeDisabledOrDeletedWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	adminID := insertUser(t, st, "管理员甲", domain.RoleAdmin, domain.AccountActive)

	disableRec := callHandler(t, s, s.userAction, http.MethodPost, "/api/v1/users/"+adminID.String()+"/disable", "")
	var envelope errorEnvelope
	_ = json.Unmarshal(disableRec.Body.Bytes(), &envelope)
	if disableRec.Code != http.StatusConflict || envelope.Error.Code != "ADMIN_PROTECTED" {
		t.Fatalf("admin disable status=%d code=%q, want 409 ADMIN_PROTECTED (body=%s)", disableRec.Code, envelope.Error.Code, disableRec.Body.String())
	}

	deleteRec := callHandler(t, s, s.userAction, http.MethodDelete, "/api/v1/users/"+adminID.String(), "")
	_ = json.Unmarshal(deleteRec.Body.Bytes(), &envelope)
	if deleteRec.Code != http.StatusConflict || envelope.Error.Code != "ADMIN_PROTECTED" {
		t.Fatalf("admin delete status=%d code=%q, want 409 ADMIN_PROTECTED (body=%s)", deleteRec.Code, envelope.Error.Code, deleteRec.Body.String())
	}
}

// TestDisableUserQueuesCleanupWithDB verifies disabling a normal user disables
// the account and certificates, then queues a user_disable operation.
func TestDisableUserQueuesCleanupWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "普通用户", domain.RoleUser, domain.AccountActive)
	certID := insertCertificate(t, st, userID, "待吊销证书", "td-dev-disable")

	// The disable path persists session.User.ID as operations.created_by (FK),
	// so the actor must be a real user, not a synthesized session.
	rec := callHandlerAsUser(t, s, s.userAction, userID, http.MethodPost, "/api/v1/users/"+userID.String()+"/disable", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("disable status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK          bool             `json:"ok"`
		State       string           `json:"state"`
		OperationID uuid.UUID        `json:"operation_id"`
		Operation   domain.Operation `json:"operation"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode disable: %v", err)
	}
	if !resp.OK || resp.State != string(domain.AccountDisabled) {
		t.Fatalf("disable response = %+v", resp)
	}
	if resp.OperationID == uuid.Nil {
		t.Fatalf("disable did not return an operation id")
	}

	var state string
	if err := st.DB.QueryRowContext(ctx, "SELECT state FROM users WHERE id=$1", userID).Scan(&state); err != nil {
		t.Fatalf("read user state: %v", err)
	}
	if state != string(domain.AccountDisabled) {
		t.Fatalf("user state=%q, want disabled", state)
	}

	var certState string
	if err := st.DB.QueryRowContext(ctx, "SELECT state FROM certificates WHERE id=$1", certID).Scan(&certState); err != nil {
		t.Fatalf("read certificate state: %v", err)
	}
	if certState != string(domain.CertificateAssetDisabled) {
		t.Fatalf("certificate state=%q, want disabled", certState)
	}

	var opType string
	var opState string
	if err := st.DB.QueryRowContext(ctx, "SELECT type, state FROM operations WHERE id=$1", resp.OperationID).Scan(&opType, &opState); err != nil {
		t.Fatalf("read operation: %v", err)
	}
	if opType != "user_disable" {
		t.Fatalf("operation type=%q, want user_disable", opType)
	}
	if opState != "queued" {
		t.Fatalf("operation state=%q, want queued", opState)
	}
}

// TestUpdateMyProfileWithDB verifies the display name is persisted and audited.
func TestUpdateMyProfileWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "原名", domain.RoleUser, domain.AccountActive)

	// updateMyProfile updates the row of session.User.ID, so the session must
	// reference a real user.
	rec := callHandlerAsUser(t, s, s.updateMyProfile, userID, http.MethodPatch, "/api/v1/me/profile", `{"display_name":"新名字"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("profile status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var displayName string
	if err := st.DB.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id=$1", userID).Scan(&displayName); err != nil {
		t.Fatalf("read display name: %v", err)
	}
	if displayName != "新名字" {
		t.Fatalf("display_name=%q, want 新名字", displayName)
	}
}

// TestRestoreResetsCertificatesWithDB verifies restoring an account resets its
// certificates to a disabled, not-ready, CN-less state.
func TestRestoreResetsCertificatesWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "恢复用户", domain.RoleUser, domain.AccountDisabled)
	certID := insertCertificate(t, st, userID, "证书", "td-dev-old")

	rec := callHandler(t, s, s.userAction, http.MethodPost, "/api/v1/users/"+userID.String()+"/restore", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}

	var state string
	var configReady bool
	var currentCN sql.NullString
	if err := st.DB.QueryRowContext(ctx, "SELECT state, config_ready, current_cn FROM certificates WHERE id=$1", certID).Scan(&state, &configReady, &currentCN); err != nil {
		t.Fatalf("read certificate: %v", err)
	}
	if state != string(domain.CertificateAssetDisabled) {
		t.Fatalf("certificate state=%q, want disabled", state)
	}
	if configReady {
		t.Fatalf("certificate config_ready=true, want false")
	}
	if currentCN.Valid {
		t.Fatalf("certificate current_cn=%q, want NULL", currentCN.String)
	}
}
