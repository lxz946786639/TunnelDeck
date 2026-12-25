package store

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// TestPortalCertificateLifecycleWithDB verifies the portal certificate state
// machine end to end against a live PostgreSQL:
//
//  1. A certificate with a valid certificate derives portal status "valid".
//  2. MarkCertificateRevoked flips the latest certificate row to revoked,
//     disables the VPN credential, clears config_ready and disables the
//     certificate row, so the portal derives "revoked" (never "issuing").
//  3. SetCertificateAssetConfigReady(true, cn) reactivates the certificate after a new
//     certificate is issued, and the portal derives "valid" again.
//  4. SoftDeleteCertificateAsset hides the certificate from the portal list and ownership
//     check.
//
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
//
// A second test covers the submission lifecycle: CreateCertificateAssetWithRequest links
// a real pending certificate to its request, approval synchronizes the edited
// profile in the same transaction, rejection preserves the certificate as rejected,
// and soft deletion hides the linked request until the certificate is restored.
func TestPortalCertificateLifecycleWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed portal lifecycle test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Clean slate for this user's rows.
	userID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'user', 'long', 'active')
		ON CONFLICT (id) DO NOTHING`, userID, "portal-test-"+userID.String()[:8], "门户测试", "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	certificateID := uuid.New()
	cn := "td-dev-" + certificateID.String()[:8]
	serial := "SN-" + certificateID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, '门户测试设备', 'Windows', $3, 'active', true)`, certificateID, userID, cn); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true)`,
		uuid.New(), certificateID, cn, serial); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_vpn_credentials(id, certificate_id, username, password_hash, mode, enabled, must_reset)
		VALUES ($1, $2, $3, '$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA', 'password', true, false)`,
		uuid.New(), certificateID, "vpn-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_versions WHERE certificate_id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_vpn_credentials WHERE certificate_id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	// 1. Valid certificate derives "valid" and is never "issuing".
	certificate, err := s.FindOwnedCertificateAsset(ctx, userID, certificateID)
	if err != nil {
		t.Fatalf("find owned certificate: %v", err)
	}
	statuses, err := s.ListCertificateAssetCertStatuses(ctx, []domain.CertificateAsset{certificate})
	if err != nil {
		t.Fatalf("list cert statuses: %v", err)
	}
	if got := statuses[certificateID].CertStatus; got != CertStatusValid {
		t.Fatalf("expected valid, got %q", got)
	}
	if statuses[certificateID].Issuing {
		t.Fatal("a certificate with a valid certificate must never report issuing")
	}

	// 2. Revoking the certificate disables the whole chain.
	if err := s.MarkCertificateRevoked(ctx, cn); err != nil {
		t.Fatalf("mark revoked: %v", err)
	}
	var certState string
	if err := db.QueryRowContext(ctx, `SELECT state FROM certificate_versions WHERE certificate_id = $1 ORDER BY issued_at DESC LIMIT 1`, certificateID).Scan(&certState); err != nil {
		t.Fatalf("read cert state: %v", err)
	}
	if certState != string(domain.CertificateRevoked) {
		t.Fatalf("expected revoked certificate, got %q", certState)
	}
	var certificateState string
	var configReady bool
	var currentCN sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT state, config_ready, current_cn FROM certificates WHERE id = $1`, certificateID).Scan(&certificateState, &configReady, &currentCN); err != nil {
		t.Fatalf("read certificate: %v", err)
	}
	if certificateState != string(domain.CertificateAssetDisabled) {
		t.Fatalf("expected disabled certificate, got %q", certificateState)
	}
	if configReady {
		t.Fatal("revoked certificate must not stay config-ready")
	}
	if currentCN.Valid {
		t.Fatalf("revoked certificate must clear current_cn, got %q", currentCN.String)
	}
	var credEnabled bool
	if err := db.QueryRowContext(ctx, `SELECT enabled FROM certificate_vpn_credentials WHERE certificate_id = $1`, certificateID).Scan(&credEnabled); err != nil {
		t.Fatalf("read credential: %v", err)
	}
	if credEnabled {
		t.Fatal("revoked certificate must disable the VPN credential")
	}
	certificate, err = s.FindOwnedCertificateAsset(ctx, userID, certificateID)
	if err != nil {
		t.Fatalf("find owned certificate after revoke: %v", err)
	}
	statuses, err = s.ListCertificateAssetCertStatuses(ctx, []domain.CertificateAsset{certificate})
	if err != nil {
		t.Fatalf("list cert statuses after revoke: %v", err)
	}
	if got := statuses[certificateID].CertStatus; got != CertStatusRevoked {
		t.Fatalf("expected revoked portal status, got %q", got)
	}

	// 3. A newly issued certificate reactivates the certificate.
	newCN := "td-new-" + certificateID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now() + interval '1 second', true)`,
		uuid.New(), certificateID, newCN, "SN2-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed new certificate: %v", err)
	}
	if err := s.SetCertificateAssetConfigReady(ctx, certificateID, true, newCN); err != nil {
		t.Fatalf("set config ready: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT state FROM certificates WHERE id = $1`, certificateID).Scan(&certificateState); err != nil {
		t.Fatalf("read certificate state: %v", err)
	}
	if certificateState != string(domain.CertificateAssetActive) {
		t.Fatalf("expected active certificate after reissue, got %q", certificateState)
	}
	certificate, err = s.FindOwnedCertificateAsset(ctx, userID, certificateID)
	if err != nil {
		t.Fatalf("find owned certificate after reissue: %v", err)
	}
	if certificate.CurrentCN != newCN {
		t.Fatalf("expected current CN %q, got %q", newCN, certificate.CurrentCN)
	}
	statuses, err = s.ListCertificateAssetCertStatuses(ctx, []domain.CertificateAsset{certificate})
	if err != nil {
		t.Fatalf("list cert statuses after reissue: %v", err)
	}
	if got := statuses[certificateID].CertStatus; got != CertStatusValid {
		t.Fatalf("expected valid portal status after reissue, got %q", got)
	}

	// 4. Soft delete hides the certificate from the portal.
	if err := s.SoftDeleteCertificateAsset(ctx, certificateID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := s.FindOwnedCertificateAsset(ctx, userID, certificateID); err == nil {
		t.Fatal("deleted certificate must not be visible through the ownership check")
	}
	certificates, err := s.ListCertificateAssets(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list certificates: %v", err)
	}
	for _, d := range certificates {
		if d.ID == certificateID {
			t.Fatal("deleted certificate must not appear in the portal certificate list")
		}
	}
}

// TestCertificateRequestTimelineWithDB verifies the portal processing-record
// queries: batch issuance-task lookup by idempotency key, the audit trail for
// one request, and the issuance tasks linked through the operation input.
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestCertificateRequestTimelineWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed request timeline test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'user', 'long', 'active')`,
		userID, "timeline-"+userID.String()[:8], "时间线测试", "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE input->>'request_id' = $1::text`, userID.String())
		_, _ = db.ExecContext(ctx, `DELETE FROM audit_events WHERE target_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	requestID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state, validity_days)
		VALUES ($1, $2, 'new_certificate', '时间线设备', 'Windows', '处理记录测试', 'approved', 365)`,
		requestID, userID); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	// Audits: submit + approved, oldest first.
	if err := s.InsertAudit(ctx, &userID, "certificate_request.submit", "certificate_request", &requestID, "req-a", "portal", "accepted", nil); err != nil {
		t.Fatalf("insert submit audit: %v", err)
	}
	if err := s.InsertAudit(ctx, nil, "certificate_request.approved", "certificate_request", &requestID, "req-b", "api", "succeeded", nil); err != nil {
		t.Fatalf("insert approved audit: %v", err)
	}
	audits, err := s.ListCertificateRequestAuditEvents(ctx, requestID)
	if err != nil {
		t.Fatalf("list request audits: %v", err)
	}
	if len(audits) != 2 {
		t.Fatalf("expected 2 audits, got %d", len(audits))
	}
	if audits[0].Action != "certificate_request.submit" || audits[1].Action != "certificate_request.approved" {
		t.Fatalf("audits must be ordered oldest first, got %q then %q", audits[0].Action, audits[1].Action)
	}

	// Issuance task linked through input->request_id (operations.request_id is
	// the HTTP request id and must not be used for this lookup).
	opID := uuid.New()
	ipso := domain.Operation{
		ID: opID, Type: "certificate_issue", TargetType: "certificate", TargetID: &userID,
		State: "succeeded", RequestID: "req-http", CurrentStep: 3,
	}
	if err := s.CreateOperationWithInput(ctx, ipso, "certificate-request-issue:"+requestID.String(), &userID, map[string]any{"request_id": requestID.String()}); err != nil {
		t.Fatalf("create issue operation: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operation_steps(id, operation_id, step_index, name, state)
		VALUES ($1, $2, 0, '生成证书', 'succeeded')`,
		uuid.New(), opID); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	ops, err := s.ListCertificateRequestOperations(ctx, requestID)
	if err != nil {
		t.Fatalf("list request operations: %v", err)
	}
	if len(ops) != 1 || ops[0].ID != opID {
		t.Fatalf("expected the issuance task, got %+v", ops)
	}
	if len(ops[0].Steps) != 1 || ops[0].Steps[0].Name != "生成证书" {
		t.Fatalf("operations must carry their steps, got %+v", ops[0].Steps)
	}

	// Batch idempotency-key lookup returns only the requested keys.
	keys := []string{"certificate-request-issue:" + requestID.String(), "missing-key"}
	states, err := s.FindOperationsByIdempotencyKeys(ctx, keys)
	if err != nil {
		t.Fatalf("batch lookup: %v", err)
	}
	if states["certificate-request-issue:"+requestID.String()] != "succeeded" {
		t.Fatalf("expected succeeded state, got %q", states["certificate-request-issue:"+requestID.String()])
	}
	if _, ok := states["missing-key"]; ok {
		t.Fatal("missing key must not appear in the result")
	}
	empty, err := s.FindOperationsByIdempotencyKeys(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty key set must return an empty map, got %+v (%v)", empty, err)
	}
}
func TestCertificateRequestSubmissionApprovalRejectionAndDeleteWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed certificate request lifecycle test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.New()
	adminID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'user', 'long', 'active')`,
		userID, "request-test-"+userID.String()[:8], "申请测试", "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'admin', 'long', 'active')`,
		adminID, "request-admin-"+adminID.String()[:8], "申请测试管理员", "x"); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM notifications WHERE type = 'certificate_request' AND source_id IN (SELECT id FROM certificate_requests WHERE user_id = $1)`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM notification_user_states WHERE user_id = $1`, adminID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, adminID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	requestID := uuid.New()
	request := CertificateRequest{
		ID: requestID, UserID: userID, Kind: "new_certificate", CertificateName: "申请前证书",
		Platform: "Windows", Reason: "测试申请不创建证书", ValidityDays: 365,
	}
	if err := s.CreateCertificateRequest(ctx, request); err != nil {
		t.Fatalf("create certificate request: %v", err)
	}
	var assetCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM certificates WHERE user_id = $1", userID).Scan(&assetCount); err != nil {
		t.Fatalf("count assets before approval: %v", err)
	}
	if assetCount != 0 {
		t.Fatalf("pending request must not create a certificate, got %d", assetCount)
	}
	var linkedID sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT certificate_id::text FROM certificate_requests WHERE id = $1", requestID).Scan(&linkedID); err != nil {
		t.Fatalf("read unlinked request: %v", err)
	}
	if linkedID.Valid {
		t.Fatalf("pending new certificate request must remain unlinked, got %s", linkedID.String)
	}
	listed, err := s.ListCertificateAssets(ctx, &userID, 100)
	if err != nil || len(listed) != 0 {
		t.Fatalf("pending request must not appear as a certificate: %+v (%v)", listed, err)
	}

	approved := request
	approved.CertificateName = "审批后证书"
	approved.Platform = "macOS"
	if err := s.UpdateCertificateRequestReview(ctx, approved, "approved", adminID); err != nil {
		t.Fatalf("approve request: %v", err)
	}
	issuedID := uuid.New()
	operationID := uuid.New()
	asset := domain.CertificateAsset{ID: issuedID, UserID: &userID, Name: approved.CertificateName, Platform: approved.Platform, State: domain.CertificateAssetPending}
	created, err := s.CreateCertificateAssetForOperation(ctx, asset, operationID, &requestID)
	if err != nil {
		t.Fatalf("create approved certificate: %v", err)
	}
	if created.ID != issuedID {
		t.Fatalf("created certificate id = %s, want %s", created.ID, issuedID)
	}
	retried, err := s.CreateCertificateAssetForOperation(ctx, domain.CertificateAsset{ID: uuid.New(), UserID: &userID, Name: "retry duplicate", Platform: "Linux", State: domain.CertificateAssetPending}, operationID, &requestID)
	if err != nil || retried.ID != issuedID {
		t.Fatalf("operation retry must return original certificate: %+v (%v)", retried, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT certificate_id::text FROM certificate_requests WHERE id = $1", requestID).Scan(&linkedID); err != nil || !linkedID.Valid || linkedID.String != issuedID.String() {
		t.Fatalf("approved request link = %v (%v), want %s", linkedID, err, issuedID)
	}
	if err := s.UpdateCertificateRequestReview(ctx, approved, "rejected", adminID); err == nil {
		t.Fatal("non-pending review must conflict")
	}

	rejected := CertificateRequest{ID: uuid.New(), UserID: userID, Kind: "new_certificate", CertificateName: "拒绝后无资产", Platform: "Windows", ValidityDays: 365}
	if err := s.CreateCertificateRequest(ctx, rejected); err != nil {
		t.Fatalf("create request for rejection: %v", err)
	}
	if err := s.UpdateCertificateRequestReview(ctx, rejected, "rejected", adminID); err != nil {
		t.Fatalf("reject request: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM certificates WHERE name = $1", rejected.CertificateName).Scan(&assetCount); err != nil || assetCount != 0 {
		t.Fatalf("rejected request must leave no certificate, count=%d err=%v", assetCount, err)
	}

	pendingDeleteID := uuid.New()
	deleteRequest := CertificateRequest{ID: pendingDeleteID, UserID: userID, CertificateID: &issuedID, Kind: "reissue", CertificateName: approved.CertificateName, Platform: approved.Platform, ValidityDays: 365}
	if err := s.CreateCertificateRequest(ctx, deleteRequest); err != nil {
		t.Fatalf("create linked reissue request: %v", err)
	}
	if err := s.SoftDeleteCertificateAsset(ctx, issuedID); err != nil {
		t.Fatalf("soft delete certificate: %v", err)
	}
	visibleRequests, err := s.ListCertificateRequests(ctx, nil, 100)
	if err != nil {
		t.Fatalf("list requests: %v", err)
	}
	for _, item := range visibleRequests {
		if item.ID == pendingDeleteID {
			t.Fatal("request for a deleted certificate must be hidden")
		}
	}
	if err := s.RestoreTrash(ctx, "certificate", issuedID); err != nil {
		t.Fatalf("restore certificate: %v", err)
	}
	visibleRequests, err = s.ListCertificateRequests(ctx, nil, 100)
	if err != nil {
		t.Fatalf("list restored requests: %v", err)
	}
	foundRequest := false
	for _, item := range visibleRequests {
		if item.ID == pendingDeleteID {
			foundRequest = true
		}
	}
	if !foundRequest {
		t.Fatal("restoring certificate must restore its linked request visibility")
	}

	notificationRequest := CertificateRequest{ID: uuid.New(), UserID: userID, Kind: "new_certificate", CertificateName: "通知测试证书", Platform: "Linux", Reason: "通知测试", ValidityDays: 365}
	if err := s.CreateCertificateRequest(ctx, notificationRequest); err != nil {
		t.Fatalf("create notification request: %v", err)
	}
	page, err := s.ListNotifications(ctx, adminID, NotificationFilter{Limit: 100})
	if err != nil {
		t.Fatalf("list admin notifications: %v", err)
	}
	items, unread := page.Items, page.UnreadCount
	if unread == 0 {
		t.Fatal("new pending request must create an unread admin notification")
	}
	found := false
	for _, item := range items {
		if item.Type == "certificate_request" && item.TargetID != nil && *item.TargetID == notificationRequest.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("admin notification must point to the new certificate request")
	}

}

// TestCertificateAssetListDerivesFailedIssuanceStatusWithDB verifies the admin certificate
// list derivation end to end against a live PostgreSQL: a certificate whose latest
// certificate_issue task failed (and which has no certificate row) derives
// portal status "failed", while a never-submitted certificate stays "unissued".
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestCertificateAssetListDerivesFailedIssuanceStatusWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed failed-issuance test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'user', 'long', 'active')`,
		userID, "failissue-"+userID.String()[:8], "签发失败测试", "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	failedID := uuid.New()
	neverID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, state, config_ready)
		VALUES ($1, $2, '签发失败设备', 'Windows', 'pending', false),
		       ($3, $4, '未提交设备', 'Windows', 'pending', false)`,
		failedID, userID, neverID, userID); err != nil {
		t.Fatalf("seed certificates: %v", err)
	}
	opID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, request_id, input, result)
		VALUES ($1, $2, 'certificate_issue', 'certificate', $3, 'failed', 'req-fail-issue', $4, '{}'::jsonb)`,
		opID, "fail-issue-"+opID.String(), failedID,
		`{"certificate":{"id":"`+failedID.String()+`","new":false},"common_name":"td-dev-test01","purpose":"issue"}`); err != nil {
		t.Fatalf("seed failed operation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE target_id = ANY($1)`, []uuid.UUID{failedID, neverID})
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = ANY($1)`, []uuid.UUID{failedID, neverID})
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	certificates, err := s.ListCertificateAssets(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list certificates: %v", err)
	}
	var failedCertificateAsset, neverCertificateAsset domain.CertificateAsset
	for _, d := range certificates {
		if d.ID == failedID {
			failedCertificateAsset = d
		}
		if d.ID == neverID {
			neverCertificateAsset = d
		}
	}
	if failedCertificateAsset.ID.String() == "" || neverCertificateAsset.ID.String() == "" {
		t.Fatal("seeded certificates must appear in the list")
	}
	statuses, err := s.ListCertificateAssetCertStatuses(ctx, []domain.CertificateAsset{failedCertificateAsset, neverCertificateAsset})
	if err != nil {
		t.Fatalf("list cert statuses: %v", err)
	}
	if got := statuses[failedID].CertStatus; got != CertStatusFailed {
		t.Fatalf("failed-issue certificate: expected failed, got %q", got)
	}
	if got := statuses[neverID].CertStatus; got != CertStatusPending {
		t.Fatalf("never-submitted pending certificate: expected pending, got %q", got)
	}

	// A live retry task wins over the stale terminal failure.
	retryID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, request_id, input, result)
		VALUES ($1, $2, 'certificate_issue', 'certificate', $3, 'running', 'req-retry-issue', $4, '{}'::jsonb)`,
		retryID, "retry-issue-"+retryID.String(), failedID,
		`{"certificate":{"id":"`+failedID.String()+`","new":false},"common_name":"td-dev-test02","purpose":"issue"}`); err != nil {
		t.Fatalf("seed retry operation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE id = $1`, retryID)
	})
	certificates, err = s.ListCertificateAssets(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list certificates with retry: %v", err)
	}
	for _, d := range certificates {
		if d.ID == failedID {
			failedCertificateAsset = d
		}
	}
	statuses, err = s.ListCertificateAssetCertStatuses(ctx, []domain.CertificateAsset{failedCertificateAsset})
	if err != nil {
		t.Fatalf("list cert statuses with retry: %v", err)
	}
	if got := statuses[failedID].CertStatus; got != CertStatusIssuing {
		t.Fatalf("certificate with live retry: expected issuing, got %q", got)
	}
	if !statuses[failedID].Issuing {
		t.Fatal("certificate with live retry must report issuing")
	}
}
