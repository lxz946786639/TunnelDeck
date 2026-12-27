package httpapi

import (
	"context"
	"database/sql"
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

// ---------------------------------------------------------------------------
// Pure-handler tests: method/path gating and fail-closed ownership checks run
// without a database (unreachable test DSN).
// ---------------------------------------------------------------------------

// TestMyCertificateAssetDeleteRouteGating verifies the delete route never
// succeeds without a database: with the dead test DSN it must fail closed.
func TestMyCertificateAssetDeleteRouteGating(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, func(w http.ResponseWriter, r *http.Request) {
		s.myCertificateAssetDelete(w, r, uuid.New())
	}, http.MethodPost, "/api/v1/me/certificates/"+uuid.NewString()+"/delete", "")
	if rec.Code == http.StatusAccepted || rec.Code == http.StatusOK {
		t.Fatalf("delete route must never succeed without a database, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestMyCertificateAssetRenameRejectsNonPOST verifies rename is POST-only.
func TestMyCertificateAssetRenameRejectsNonPOST(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateAssetRename, http.MethodGet, "/api/v1/me/certificates/"+uuid.NewString()+"/rename", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET on rename, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

// TestMyCertificateAssetRenameRejectsInvalidName verifies name validation runs
// before any database access.
func TestMyCertificateAssetRenameRejectsInvalidName(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateAssetRename, http.MethodPost, "/api/v1/me/certificates/"+uuid.NewString()+"/rename", "{\"name\":\"\"}")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty name, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_NAME_INVALID" {
		t.Fatalf("expected CERTIFICATE_NAME_INVALID, got %s", code)
	}
}

// TestMyCertificateRequestRevealRejectsNonPOST verifies reveal-password is
// write-only.
func TestMyCertificateRequestRevealRejectsNonPOST(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myCertificateRequestAction, http.MethodGet, "/api/v1/me/certificate-requests/"+uuid.NewString()+"/reveal-password", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET on reveal-password, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

// ---------------------------------------------------------------------------
// DB-gated tests: full revoked-certificate lifecycle against a live PostgreSQL.
// Set TUNNELDECK_TEST_DATABASE_URL to run; skipped otherwise.
// ---------------------------------------------------------------------------

// seedRevokedCertificate creates a user + certificate whose latest version is
// revoked, with a disabled VPN credential. MarkCertificateRevoked is the exact
// production path: it flips the version, disables the credential and disables
// the asset row.
func seedRevokedCertificate(t *testing.T, st *store.Store) (userID, certID uuid.UUID, cn string) {
	t.Helper()
	ctx := context.Background()
	userID = insertUser(t, st, "吊销用户", domain.RoleUser, domain.AccountActive)
	certID = insertCertificate(t, st, userID, "待吊销证书", "td-dev-revoked")
	cn = "td-dev-" + certID.String()[:8]
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready) "+
			"VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true)",
		uuid.New(), certID, cn, "SN-"+certID.String()[:8]); err != nil {
		t.Fatalf("seed certificate version: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_vpn_credentials(id, certificate_id, username, password_hash, mode, enabled, must_reset, initial_password_encrypted, initial_password_source, password_status) "+
			"VALUES ($1, $2, $3, 'x', 'password', true, false, '', 'auto', 'initial')",
		uuid.New(), certID, "vpn-"+certID.String()[:8]); err != nil {
		t.Fatalf("seed vpn credential: %v", err)
	}
	if err := st.MarkCertificateRevoked(ctx, cn); err != nil {
		t.Fatalf("mark revoked: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_versions WHERE certificate_id = $1", certID)
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_vpn_credentials WHERE certificate_id = $1", certID)
	})
	return userID, certID, cn
}

func userSession(userID uuid.UUID) auth.Session {
	return auth.Session{
		ID:        uuid.New(),
		User:      domain.User{ID: userID, Username: "revoked-user", Role: domain.RoleUser},
		Token:     "test-token",
		CSRFToken: "test-csrf",
	}
}

func callHandlerAsUser(t *testing.T, s *Server, handler http.HandlerFunc, userID uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withRequestContext(userSession(userID)))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// TestRevokedCertificateDeleteAllowedWithDB verifies a revoked certificate can
// be deleted by its owner: 202 + certificate_delete operation queued + asset
// disabled. A valid certificate still gets 409.
func TestRevokedCertificateDeleteAllowedWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID, certID, _ := seedRevokedCertificate(t, st)

	// Valid certificate (no revoked version) must be blocked.
	validUser := insertUser(t, st, "有效用户", domain.RoleUser, domain.AccountActive)
	validCert := insertCertificate(t, st, validUser, "有效证书", "td-dev-valid")
	rec := callHandlerAsUser(t, s, func(w http.ResponseWriter, r *http.Request) { s.myCertificateAssetDelete(w, r, validCert) }, validUser, http.MethodPost, "/api/v1/me/certificates/"+validCert.String()+"/delete", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("valid certificate delete status=%d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_DELETE_BLOCKED" {
		t.Fatalf("expected CERTIFICATE_DELETE_BLOCKED, got %s", code)
	}
	_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificates WHERE id = $1", validCert)

	// Revoked certificate must be deletable.
	rec = callHandlerAsUser(t, s, func(w http.ResponseWriter, r *http.Request) { s.myCertificateAssetDelete(w, r, certID) }, userID, http.MethodPost, "/api/v1/me/certificates/"+certID.String()+"/delete", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("revoked certificate delete status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		OperationID uuid.UUID `json:"operation_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	if resp.OperationID == uuid.Nil {
		t.Fatal("delete did not return an operation id")
	}
	var opType, opState string
	if err := st.DB.QueryRowContext(ctx, "SELECT type, state FROM operations WHERE id=$1", resp.OperationID).Scan(&opType, &opState); err != nil {
		t.Fatalf("read operation: %v", err)
	}
	if opType != "certificate_delete" || opState != "queued" {
		t.Fatalf("operation = %s/%s, want certificate_delete/queued", opType, opState)
	}
	var assetState string
	if err := st.DB.QueryRowContext(ctx, "SELECT state FROM certificates WHERE id=$1", certID).Scan(&assetState); err != nil {
		t.Fatalf("read certificate state: %v", err)
	}
	if assetState != string(domain.CertificateAssetDisabled) {
		t.Fatalf("certificate state=%q, want disabled after delete prepare", assetState)
	}
}

// TestRevokedCertificateCredentialOperationsBlockedWithDB verifies rename and
// password change both return 409 for a revoked certificate.
func TestRevokedCertificateCredentialOperationsBlockedWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	userID, certID, _ := seedRevokedCertificate(t, st)

	// Rename must be blocked.
	rec := callHandlerAsUser(t, s, s.myCertificateAssetRename, userID, http.MethodPost, "/api/v1/me/certificates/"+certID.String()+"/rename", "{\"name\":\"新名字\"}")
	if rec.Code != http.StatusConflict {
		t.Fatalf("rename status=%d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_REVOKED" {
		t.Fatalf("expected CERTIFICATE_REVOKED, got %s", code)
	}

	// Password change must be blocked.
	rec = callHandlerAsUser(t, s, func(w http.ResponseWriter, r *http.Request) {
		certificate, err := st.FindOwnedCertificateAsset(r.Context(), userID, certID)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
			return
		}
		s.userChangeVpnPassword(w, r, certificate, userID)
	}, userID, http.MethodPost, "/api/v1/me/certificates/"+certID.String()+"/vpn-credential/password",
		"{\"current_password\":\"x\",\"new_password\":\"abcdef\",\"confirm_password\":\"abcdef\"}")
	if rec.Code != http.StatusConflict {
		t.Fatalf("password change status=%d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_REVOKED" {
		t.Fatalf("expected CERTIFICATE_REVOKED, got %s", code)
	}
}

// TestRevokedCertificateReissueApprovalAllowedWithDB verifies a reissue request
// against a revoked certificate passes the approval gate (no longer 409
// TARGET_DISABLED) and the reviewed name is synchronized onto the asset.
func TestRevokedCertificateReissueApprovalAllowedWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID, certID, _ := seedRevokedCertificate(t, st)

	// Seed a network defaults revision so buildRequestPolicySnapshot works.
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO network_config_revisions(id, version, values, state) "+
			"VALUES ($1, 900001, '{\"mode\":\"split_tunnel\",\"dns_servers\":[\"114.114.114.114\"],\"allowed_routes\":[\"172.16.30.0/24\"],\"allowed_dns\":[]}'::jsonb, 'applied')",
		uuid.New()); err != nil {
		t.Fatalf("seed network defaults: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM network_config_revisions WHERE version = 900001")
	})

	// Submit a reissue request with a new name through the portal handler.
	reqBody := "{\"kind\":\"reissue\",\"certificate_id\":\"" + certID.String() + "\",\"certificate_name\":\"重签新名字\",\"platform\":\"Windows\",\"reason\":\"证书已吊销\",\"validity_days\":365,\"vpn_credential_mode\":\"auto\"}"
	rec := callHandlerAsUser(t, s, s.myCertificateRequests, userID, http.MethodPost, "/api/v1/me/certificate-requests", reqBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reissue submit status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	var submitResp struct {
		Request store.CertificateRequest `json:"request"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &submitResp); err != nil {
		t.Fatalf("decode submit: %v", err)
	}
	requestID := submitResp.Request.ID
	if requestID == uuid.Nil {
		t.Fatal("submit did not return a request id")
	}
	if submitResp.Request.CertificateName != "重签新名字" {
		t.Fatalf("request name=%q, want 重签新名字", submitResp.Request.CertificateName)
	}

	// Approve as admin: must not be blocked by TARGET_DISABLED. The approval
	// persists session.User.ID as reviewed_by (FK), so use a real user.
	adminRec := callHandlerAsUser(t, s, s.certificateRequestAction, userID, http.MethodPost, "/api/v1/certificate-requests/"+requestID.String()+"/approve", "{}")
	if adminRec.Code != http.StatusOK {
		t.Fatalf("approve status=%d, want 200 (body=%s)", adminRec.Code, adminRec.Body.String())
	}

	// The reviewed name must be synchronized onto the certificate asset.
	var name string
	if err := st.DB.QueryRowContext(ctx, "SELECT name FROM certificates WHERE id=$1", certID).Scan(&name); err != nil {
		t.Fatalf("read certificate name: %v", err)
	}
	if name != "重签新名字" {
		t.Fatalf("certificate name=%q, want 重签新名字 after approval", name)
	}
}

// TestRevokedCertificateRevealBlockedWithDB verifies the one-time password of
// a revoked certificate's request cannot be revealed.
func TestRevokedCertificateRevealBlockedWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID, certID, _ := seedRevokedCertificate(t, st)

	// Seed an approved request with a ready credential delivery.
	requestID := uuid.New()
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_requests(id, user_id, certificate_id, kind, certificate_name, platform, reason, state, "+
			"validity_days, fixed_ip, policy, vpn_credential_mode, vpn_username, credential_delivery_ready, credential_delivery_encrypted) "+
			"VALUES ($1, $2, $3, 'reissue', '已吊销证书', 'Windows', '', 'approved', "+
			"365, '', '{}'::jsonb, 'auto', 'vpn-user', true, 'cipher')",
		requestID, userID, certID); err != nil {
		t.Fatalf("seed request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_requests WHERE id = $1", requestID)
	})

	rec := callHandlerAsUser(t, s, s.myCertificateRequestAction, userID, http.MethodPost, "/api/v1/me/certificate-requests/"+requestID.String()+"/reveal-password", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("reveal status=%d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "PASSWORD_NOT_AVAILABLE" {
		t.Fatalf("expected PASSWORD_NOT_AVAILABLE, got %s", code)
	}
	// The delivery ciphertext must survive: the reveal was rejected before consumption.
	var ready bool
	if err := st.DB.QueryRowContext(ctx, "SELECT credential_delivery_ready FROM certificate_requests WHERE id=$1", requestID).Scan(&ready); err != nil {
		t.Fatalf("read delivery ready: %v", err)
	}
	if !ready {
		t.Fatal("rejected reveal must not consume the credential delivery")
	}
}

// TestReissueRequestedRoutesForcedEmpty verifies that a reissue request
// submitted with requested_route_cidrs has them forcibly cleared by the
// backend, so the approval-time coverage gate never triggers.
func TestReissueRequestedRoutesForcedEmptyWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID, certID, _ := seedRevokedCertificate(t, st)

	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO network_config_revisions(id, version, values, state) "+
			"VALUES ($1, 900002, '{\"mode\":\"split_tunnel\",\"dns_servers\":[\"114.114.114.114\"],\"allowed_routes\":[\"172.16.30.0/24\"],\"allowed_dns\":[]}'::jsonb, 'applied')",
		uuid.New()); err != nil {
		t.Fatalf("seed network defaults: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM network_config_revisions WHERE version = 900002")
	})

	// Submit a reissue request with malicious requested_route_cidrs.
	reqBody := "{\"kind\":\"reissue\",\"certificate_id\":\"" + certID.String() + "\",\"certificate_name\":\"重签测试\",\"platform\":\"Windows\",\"reason\":\"test\",\"validity_days\":365,\"vpn_credential_mode\":\"auto\",\"requested_route_cidrs\":[\"10.0.0.0/8\",\"192.168.0.0/16\"]}"
	rec := callHandlerAsUser(t, s, s.myCertificateRequests, userID, http.MethodPost, "/api/v1/me/certificate-requests", reqBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reissue submit status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	var submitResp struct {
		Request store.CertificateRequest `json:"request"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &submitResp); err != nil {
		t.Fatalf("decode submit: %v", err)
	}
	if len(submitResp.Request.RequestedRouteCIDRs) != 0 {
		t.Fatalf("requested_route_cidrs=%v, want empty (backend must force-clear for reissue)", submitResp.Request.RequestedRouteCIDRs)
	}
}

// compile-time guard: keep imports used even if a test above is adjusted.
var (
	_ = sql.ErrNoRows
	_ = time.Second
)
