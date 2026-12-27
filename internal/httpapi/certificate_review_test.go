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

// TestCertificateRequestActionRejectRequiresReviewNote verifies the rejection
// gate: review_note must be non-empty before any database access.
func TestCertificateRequestActionRejectRequiresReviewNote(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	for _, body := range []string{`{}`, `{"review_note":""}`, `{"review_note":"   "}`} {
		rec := callHandler(t, s, s.certificateRequestAction, http.MethodPost, "/api/v1/certificate-requests/"+id.String()+"/reject", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for empty review note (body=%s), got %d: %s", body, rec.Code, rec.Body.String())
		}
		if code := decodeError(t, rec).Code; code != "CERTIFICATE_REQUEST_REVIEW_NOTE_REQUIRED" {
			t.Fatalf("expected CERTIFICATE_REQUEST_REVIEW_NOTE_REQUIRED, got %s", code)
		}
	}
}

// TestCertificateRequestActionRejectInvalidJSON verifies malformed review
// bodies are rejected as invalid JSON before the database lookup.
func TestCertificateRequestActionRejectInvalidJSON(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.certificateRequestAction, http.MethodPost, "/api/v1/certificate-requests/"+id.String()+"/reject", `{"review_note":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid JSON, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_JSON" {
		t.Fatalf("expected INVALID_JSON, got %s", code)
	}
}

// TestCertificateRequestActionApproveWithoutNoteReachesStore verifies the
// approve path does not require review_note and proceeds to the store lookup
// (404 with the dead test DSN proves validation passed).
func TestCertificateRequestActionApproveWithoutNoteReachesStore(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	rec := callHandler(t, s, s.certificateRequestAction, http.MethodPost, "/api/v1/certificate-requests/"+id.String()+"/approve", `{}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from unreachable store after validation, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_REQUEST_NOT_FOUND" {
		t.Fatalf("expected CERTIFICATE_REQUEST_NOT_FOUND, got %s", code)
	}
}

// ---------------------------------------------------------------------------
// DB-gated tests.
// ---------------------------------------------------------------------------

// TestCertificateRequestRejectPersistsReviewNoteWithDB verifies a rejection
// persists review_note on the request row and records it in the audit diff.
func TestCertificateRequestRejectPersistsReviewNoteWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "审批用户", domain.RoleUser, domain.AccountActive)
	requestID := uuid.New()
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state, validity_days) "+
			"VALUES ($1, $2, 'new_certificate', '待拒绝证书', 'Windows', '测试', 'pending', 365)",
		requestID, userID); err != nil {
		t.Fatalf("seed request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_requests WHERE id = $1", requestID)
	})

	// The review action persists session.User.ID as reviewed_by (FK), so the
	// actor must be a real user.
	rec := callHandlerAsUser(t, s, s.certificateRequestAction, userID, http.MethodPost, "/api/v1/certificate-requests/"+requestID.String()+"/reject", "{\"review_note\":\"  信息不完整，请补充  \"}")
	if rec.Code != http.StatusOK {
		t.Fatalf("reject status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var note string
	if err := st.DB.QueryRowContext(ctx, "SELECT review_note FROM certificate_requests WHERE id=$1", requestID).Scan(&note); err != nil {
		t.Fatalf("read review note: %v", err)
	}
	if note != "信息不完整，请补充" {
		t.Fatalf("review_note=%q, want 信息不完整，请补充 (trimmed)", note)
	}
	var count int
	if err := st.DB.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM audit_events WHERE target_type='certificate_request' AND target_id=$1 AND action='certificate_request.rejected'",
		requestID).Scan(&count); err != nil {
		t.Fatalf("count audits: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 rejection audit, got %d", count)
	}
}

// TestCertificateRequestApprovePersistsReviewNoteWithDB verifies an approval
// carries review_note into the approval transaction and audit diff.
func TestCertificateRequestApprovePersistsReviewNoteWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "审批用户甲", domain.RoleUser, domain.AccountActive)
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO network_config_revisions(id, version, values, state) "+
			"VALUES ($1, 900010, '{\"mode\":\"split_tunnel\",\"dns_servers\":[\"114.114.114.114\"],\"allowed_routes\":[\"172.16.30.0/24\"],\"allowed_dns\":[]}'::jsonb, 'applied')",
		uuid.New()); err != nil {
		t.Fatalf("seed network defaults: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM network_config_revisions WHERE version = 900010")
	})
	requestID := uuid.New()
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state, validity_days, vpn_credential_mode) "+
			"VALUES ($1, $2, 'new_certificate', '待批准证书', 'Windows', '测试', 'pending', 365, 'auto')",
		requestID, userID); err != nil {
		t.Fatalf("seed request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_requests WHERE id = $1", requestID)
	})

	// The review action persists session.User.ID as reviewed_by (FK), so the
	// actor must be a real user.
	rec := callHandlerAsUser(t, s, s.certificateRequestAction, userID, http.MethodPost, "/api/v1/certificate-requests/"+requestID.String()+"/approve", "{\"review_note\":\"  同意签发  \"}")
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var note string
	if err := st.DB.QueryRowContext(ctx, "SELECT review_note FROM certificate_requests WHERE id=$1", requestID).Scan(&note); err != nil {
		t.Fatalf("read review note: %v", err)
	}
	if note != "同意签发" {
		t.Fatalf("review_note=%q, want 同意签发 (trimmed)", note)
	}
	var diffJSON string
	if err := st.DB.QueryRowContext(ctx,
		"SELECT COALESCE(diff::text,'') FROM audit_events WHERE target_type='certificate_request' AND target_id=$1 AND action='certificate_request.approved'",
		requestID).Scan(&diffJSON); err != nil {
		t.Fatalf("read audit diff: %v", err)
	}
	if !strings.Contains(diffJSON, "同意签发") {
		t.Fatalf("approved audit diff must contain the review note: %s", diffJSON)
	}
}

// TestCertificateTimelineEndpointWithDB verifies the admin timeline endpoint
// aggregates certificate creation, requests (with review notes), versions and
// audits for one certificate.
func TestCertificateTimelineEndpointWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "时间线用户", domain.RoleUser, domain.AccountActive)
	certID := insertCertificate(t, st, userID, "时间线证书", "td-dev-timeline")
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready, metadata) "+
			"VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true, '{\"purpose\":\"issue\"}'::jsonb)",
		uuid.New(), certID, "td-dev-timeline", "SN-TIMELINE"); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_versions WHERE certificate_id = $1", certID)
	})
	requestID := uuid.New()
	if _, err := st.DB.ExecContext(ctx,
		"INSERT INTO certificate_requests(id, user_id, certificate_id, kind, certificate_name, platform, reason, state, validity_days, review_note) "+
			"VALUES ($1, $2, $3, 'reissue', '时间线证书', 'Linux', '恢复', 'rejected', 365, '资料不全')",
		requestID, userID, certID); err != nil {
		t.Fatalf("seed request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM certificate_requests WHERE id = $1", requestID)
	})
	if err := st.InsertAudit(ctx, &userID, "certificate_request.rejected", "certificate_request", &requestID, "req-tl", "api", "succeeded", map[string]any{"review_note": "资料不全"}); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(ctx, "DELETE FROM audit_events WHERE target_id = $1", requestID)
	})

	rec := callHandler(t, s, s.certificateAssetAction, http.MethodGet, "/api/v1/certificates/"+certID.String()+"/timeline", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("timeline status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		Certificate struct {
			ID    uuid.UUID `json:"id"`
			Name  string    `json:"name"`
			State string    `json:"state"`
		} `json:"certificate"`
		Requests []struct {
			ID         uuid.UUID `json:"id"`
			State      string    `json:"state"`
			ReviewNote string    `json:"review_note"`
		} `json:"requests"`
		Audits []struct {
			Action string `json:"action"`
		} `json:"audits"`
		Versions []struct {
			ID      uuid.UUID `json:"id"`
			Purpose any       `json:"purpose"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode timeline: %v (%s)", err, rec.Body.String())
	}
	if resp.Certificate.ID != certID || resp.Certificate.Name != "时间线证书" {
		t.Fatalf("certificate=%+v, want the seeded certificate", resp.Certificate)
	}
	if len(resp.Requests) != 1 || resp.Requests[0].ID != requestID || resp.Requests[0].ReviewNote != "资料不全" {
		t.Fatalf("requests=%+v, want the rejected request with review note", resp.Requests)
	}
	if len(resp.Versions) != 1 || resp.Versions[0].Purpose != "issue" {
		t.Fatalf("versions=%+v, want one version with purpose issue", resp.Versions)
	}
	found := false
	for _, audit := range resp.Audits {
		if audit.Action == "certificate_request.rejected" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audits=%+v, want the rejection audit", resp.Audits)
	}
}

// TestCertificateTimelineEndpointRejectsNonGET verifies method gating runs
// before any database access.
func TestCertificateTimelineEndpointRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.certificateAssetAction, http.MethodPost, "/api/v1/certificates/"+uuid.NewString()+"/timeline", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST on timeline, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected METHOD_NOT_ALLOWED, got %s", code)
	}
}

// TestMyCertificateAssetTimelineOwnershipFailsClosed verifies the portal
// timeline never leaks data when the store is unreachable: the ownership
// lookup fails and the handler must answer with the generic not-found error.
func TestMyCertificateAssetTimelineOwnershipFailsClosed(t *testing.T) {
	s := newTestServer(t)
	session := auth.Session{ID: uuid.New(), User: domain.User{ID: uuid.New(), Username: "linxiuzi", Role: domain.RoleUser}, Token: "t", CSRFToken: "c"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/certificates/"+uuid.NewString()+"/timeline", nil)
	req = req.WithContext(withUserContext(session))
	rec := httptest.NewRecorder()
	s.myCertificateAssetTimeline(rec, req, uuid.New())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from unreachable DB, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "CERTIFICATE_NOT_FOUND" {
		t.Fatalf("expected CERTIFICATE_NOT_FOUND, got %s", code)
	}
}
