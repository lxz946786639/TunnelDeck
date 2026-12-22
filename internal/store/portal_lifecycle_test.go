package store

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// TestPortalCertificateLifecycleWithDB verifies the portal certificate state
// machine end to end against a live PostgreSQL:
//
//  1. A device with a valid certificate derives portal status "valid".
//  2. MarkCertificateRevoked flips the latest certificate row to revoked,
//     disables the VPN credential, clears config_ready and disables the
//     device row, so the portal derives "revoked" (never "issuing").
//  3. SetDeviceConfigReady(true, cn) reactivates the device after a new
//     certificate is issued, and the portal derives "valid" again.
//  4. SoftDeleteDevice hides the device from the portal list and ownership
//     check.
//
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
//
// A second test covers the submission lifecycle: CreateDeviceWithRequest links
// a real pending device to its request, approval synchronizes the edited
// profile in the same transaction, rejection preserves the device as rejected,
// and soft deletion hides the linked request until the device is restored.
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
	deviceID := uuid.New()
	cn := "td-dev-" + deviceID.String()[:8]
	serial := "SN-" + deviceID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO devices(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, '门户测试设备', 'Windows', $3, 'active', true)`, deviceID, userID, cn); err != nil {
		t.Fatalf("seed device: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, device_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true)`,
		uuid.New(), deviceID, cn, serial); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO device_vpn_credentials(id, device_id, username, password_hash, mode, enabled, must_reset)
		VALUES ($1, $2, $3, '$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA', 'password', true, false)`,
		uuid.New(), deviceID, "vpn-"+deviceID.String()[:8]); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE device_id = $1`, deviceID)
		_, _ = db.ExecContext(ctx, `DELETE FROM device_vpn_credentials WHERE device_id = $1`, deviceID)
		_, _ = db.ExecContext(ctx, `DELETE FROM devices WHERE id = $1`, deviceID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	// 1. Valid certificate derives "valid" and is never "issuing".
	device, err := s.FindOwnedDevice(ctx, userID, deviceID)
	if err != nil {
		t.Fatalf("find owned device: %v", err)
	}
	statuses, err := s.ListDeviceCertStatuses(ctx, []domain.Device{device})
	if err != nil {
		t.Fatalf("list cert statuses: %v", err)
	}
	if got := statuses[deviceID].CertStatus; got != CertStatusValid {
		t.Fatalf("expected valid, got %q", got)
	}
	if statuses[deviceID].Issuing {
		t.Fatal("a device with a valid certificate must never report issuing")
	}

	// 2. Revoking the certificate disables the whole chain.
	if err := s.MarkCertificateRevoked(ctx, cn); err != nil {
		t.Fatalf("mark revoked: %v", err)
	}
	var certState string
	if err := db.QueryRowContext(ctx, `SELECT state FROM certificates WHERE device_id = $1 ORDER BY issued_at DESC LIMIT 1`, deviceID).Scan(&certState); err != nil {
		t.Fatalf("read cert state: %v", err)
	}
	if certState != string(domain.CertificateRevoked) {
		t.Fatalf("expected revoked certificate, got %q", certState)
	}
	var deviceState string
	var configReady bool
	var currentCN sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT state, config_ready, current_cn FROM devices WHERE id = $1`, deviceID).Scan(&deviceState, &configReady, &currentCN); err != nil {
		t.Fatalf("read device: %v", err)
	}
	if deviceState != string(domain.DeviceDisabled) {
		t.Fatalf("expected disabled device, got %q", deviceState)
	}
	if configReady {
		t.Fatal("revoked device must not stay config-ready")
	}
	if currentCN.Valid {
		t.Fatalf("revoked device must clear current_cn, got %q", currentCN.String)
	}
	var credEnabled bool
	if err := db.QueryRowContext(ctx, `SELECT enabled FROM device_vpn_credentials WHERE device_id = $1`, deviceID).Scan(&credEnabled); err != nil {
		t.Fatalf("read credential: %v", err)
	}
	if credEnabled {
		t.Fatal("revoked device must disable the VPN credential")
	}
	device, err = s.FindOwnedDevice(ctx, userID, deviceID)
	if err != nil {
		t.Fatalf("find owned device after revoke: %v", err)
	}
	statuses, err = s.ListDeviceCertStatuses(ctx, []domain.Device{device})
	if err != nil {
		t.Fatalf("list cert statuses after revoke: %v", err)
	}
	if got := statuses[deviceID].CertStatus; got != CertStatusRevoked {
		t.Fatalf("expected revoked portal status, got %q", got)
	}

	// 3. A newly issued certificate reactivates the device.
	newCN := "td-new-" + deviceID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, device_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now() + interval '1 second', true)`,
		uuid.New(), deviceID, newCN, "SN2-"+deviceID.String()[:8]); err != nil {
		t.Fatalf("seed new certificate: %v", err)
	}
	if err := s.SetDeviceConfigReady(ctx, deviceID, true, newCN); err != nil {
		t.Fatalf("set config ready: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT state FROM devices WHERE id = $1`, deviceID).Scan(&deviceState); err != nil {
		t.Fatalf("read device state: %v", err)
	}
	if deviceState != string(domain.DeviceActive) {
		t.Fatalf("expected active device after reissue, got %q", deviceState)
	}
	device, err = s.FindOwnedDevice(ctx, userID, deviceID)
	if err != nil {
		t.Fatalf("find owned device after reissue: %v", err)
	}
	if device.CurrentCN != newCN {
		t.Fatalf("expected current CN %q, got %q", newCN, device.CurrentCN)
	}
	statuses, err = s.ListDeviceCertStatuses(ctx, []domain.Device{device})
	if err != nil {
		t.Fatalf("list cert statuses after reissue: %v", err)
	}
	if got := statuses[deviceID].CertStatus; got != CertStatusValid {
		t.Fatalf("expected valid portal status after reissue, got %q", got)
	}

	// 4. Soft delete hides the device from the portal.
	if err := s.SoftDeleteDevice(ctx, deviceID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := s.FindOwnedDevice(ctx, userID, deviceID); err == nil {
		t.Fatal("deleted device must not be visible through the ownership check")
	}
	devices, err := s.ListDevices(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list devices: %v", err)
	}
	for _, d := range devices {
		if d.ID == deviceID {
			t.Fatal("deleted device must not appear in the portal device list")
		}
	}
}

// TestDeviceRequestTimelineWithDB verifies the portal processing-record
// queries: batch issuance-task lookup by idempotency key, the audit trail for
// one request, and the issuance tasks linked through the operation input.
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestDeviceRequestTimelineWithDB(t *testing.T) {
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
		_, _ = db.ExecContext(ctx, `DELETE FROM device_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	requestID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, kind, device_name, platform, reason, state, validity_days)
		VALUES ($1, $2, 'new_device', '时间线设备', 'Windows', '处理记录测试', 'approved', 365)`,
		requestID, userID); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	// Audits: submit + approved, oldest first.
	if err := s.InsertAudit(ctx, &userID, "device_request.submit", "device_request", &requestID, "req-a", "portal", "accepted", nil); err != nil {
		t.Fatalf("insert submit audit: %v", err)
	}
	if err := s.InsertAudit(ctx, nil, "device_request.approved", "device_request", &requestID, "req-b", "api", "succeeded", nil); err != nil {
		t.Fatalf("insert approved audit: %v", err)
	}
	audits, err := s.ListDeviceRequestAuditEvents(ctx, requestID)
	if err != nil {
		t.Fatalf("list request audits: %v", err)
	}
	if len(audits) != 2 {
		t.Fatalf("expected 2 audits, got %d", len(audits))
	}
	if audits[0].Action != "device_request.submit" || audits[1].Action != "device_request.approved" {
		t.Fatalf("audits must be ordered oldest first, got %q then %q", audits[0].Action, audits[1].Action)
	}

	// Issuance task linked through input->request_id (operations.request_id is
	// the HTTP request id and must not be used for this lookup).
	opID := uuid.New()
	ipso := domain.Operation{
		ID: opID, Type: "certificate_issue", TargetType: "device", TargetID: &userID,
		State: "succeeded", RequestID: "req-http", CurrentStep: 3,
	}
	if err := s.CreateOperationWithInput(ctx, ipso, "device-request-issue:"+requestID.String(), &userID, map[string]any{"request_id": requestID.String()}); err != nil {
		t.Fatalf("create issue operation: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operation_steps(id, operation_id, step_index, name, state)
		VALUES ($1, $2, 0, '生成证书', 'succeeded')`,
		uuid.New(), opID); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	ops, err := s.ListDeviceRequestOperations(ctx, requestID)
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
	keys := []string{"device-request-issue:" + requestID.String(), "missing-key"}
	states, err := s.FindOperationsByIdempotencyKeys(ctx, keys)
	if err != nil {
		t.Fatalf("batch lookup: %v", err)
	}
	if states["device-request-issue:"+requestID.String()] != "succeeded" {
		t.Fatalf("expected succeeded state, got %q", states["device-request-issue:"+requestID.String()])
	}
	if _, ok := states["missing-key"]; ok {
		t.Fatal("missing key must not appear in the result")
	}
	empty, err := s.FindOperationsByIdempotencyKeys(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty key set must return an empty map, got %+v (%v)", empty, err)
	}
}
func TestDeviceRequestSubmissionApprovalRejectionAndDeleteWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed device request lifecycle test")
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
		_, _ = db.ExecContext(ctx, `DELETE FROM device_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM devices WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM notification_reads WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, adminID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	deviceID := uuid.New()
	requestID := uuid.New()
	device := domain.Device{
		ID: deviceID, UserID: &userID, Name: "申请前设备", Platform: "Windows",
		State: domain.DevicePending, Note: "设备申请待审批", ConfigReady: false,
	}
	request := DeviceRequest{
		ID: requestID, UserID: userID, Kind: "new_device", DeviceName: "申请前设备",
		Platform: "Windows", Reason: "测试提交即建设备", ValidityDays: 365,
	}
	if err := s.CreateDeviceWithRequest(ctx, device, request); err != nil {
		t.Fatalf("create device with request: %v", err)
	}

	var storedDeviceState string
	if err := db.QueryRowContext(ctx, `SELECT state FROM devices WHERE id = $1`, deviceID).Scan(&storedDeviceState); err != nil {
		t.Fatalf("read submitted device: %v", err)
	}
	if storedDeviceState != string(domain.DevicePending) {
		t.Fatalf("expected pending device, got %q", storedDeviceState)
	}
	var linkedDeviceID *uuid.UUID
	if err := db.QueryRowContext(ctx, `SELECT device_id FROM device_requests WHERE id = $1`, requestID).Scan(&linkedDeviceID); err != nil {
		t.Fatalf("read request device link: %v", err)
	}
	if linkedDeviceID == nil || *linkedDeviceID != deviceID {
		t.Fatalf("request must link the real device, got %v", linkedDeviceID)
	}
	devices, err := s.ListDevices(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list portal devices: %v", err)
	}
	if len(devices) != 1 || devices[0].ID != deviceID {
		t.Fatalf("submitted device must appear as real portal data: %+v", devices)
	}

	edited := request
	edited.DeviceID = &deviceID
	edited.DeviceName = "审批后设备"
	edited.Platform = "macOS"
	if err := s.UpdateDeviceRequestReview(ctx, edited, "approved", adminID); err != nil {
		t.Fatalf("approve request: %v", err)
	}
	var approvedName string
	var approvedPlatform string
	if err := db.QueryRowContext(ctx, `SELECT name, platform FROM devices WHERE id = $1`, deviceID).Scan(&approvedName, &approvedPlatform); err != nil {
		t.Fatalf("read approved device: %v", err)
	}
	if approvedName != "审批后设备" || approvedPlatform != "macOS" {
		t.Fatalf("approval must update the real device profile atomically, got %q/%q", approvedName, approvedPlatform)
	}

	if err := s.UpdateDeviceRequestReview(ctx, edited, "rejected", adminID); err == nil {
		t.Fatal("non-pending review must conflict")
	}
	rejected := edited
	rejected.ID = uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, device_id, kind, device_name, platform, reason, state, validity_days)
		VALUES ($1, $2, $3, 'new_device', '申请前设备', 'Windows', '拒绝测试', 'pending', 365)`,
		rejected.ID, userID, deviceID); err != nil {
		t.Fatalf("seed pending request for rejection: %v", err)
	}
	rejected.DeviceID = &deviceID
	if err := s.UpdateDeviceRequestReview(ctx, rejected, "rejected", adminID); err != nil {
		t.Fatalf("reject request: %v", err)
	}
	var rejectedState string
	if err := db.QueryRowContext(ctx, `SELECT state FROM devices WHERE id = $1`, deviceID).Scan(&rejectedState); err != nil {
		t.Fatalf("read rejected device: %v", err)
	}
	if rejectedState != string(domain.DeviceRejected) {
		t.Fatalf("expected rejected device, got %q", rejectedState)
	}
	portalDevice, err := s.FindOwnedDevice(ctx, userID, deviceID)
	if err != nil {
		t.Fatalf("find rejected owned device: %v", err)
	}
	statuses, err := s.ListDeviceCertStatuses(ctx, []domain.Device{portalDevice})
	if err != nil {
		t.Fatalf("derive rejected portal status: %v", err)
	}
	if got := statuses[deviceID].CertStatus; got != CertStatusRejected {
		t.Fatalf("expected rejected portal status, got %q", got)
	}
	pendingDeleteID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, device_id, kind, device_name, platform, reason, state, validity_days)
		VALUES ($1, $2, $3, 'new_device', '申请前设备', 'Windows', '删除时仍有待审批申请', 'pending', 365)`,
		pendingDeleteID, userID, deviceID); err != nil {
		t.Fatalf("seed pending request before delete: %v", err)
	}
	if err := s.SoftDeleteDevice(ctx, deviceID); err != nil {
		t.Fatalf("soft delete rejected device: %v", err)
	}
	var pendingRequests int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM device_requests WHERE id = $1 AND device_id IS NOT NULL`, pendingDeleteID).Scan(&pendingRequests); err != nil {
		t.Fatalf("count linked request after delete: %v", err)
	}
	if pendingRequests != 1 {
		t.Fatal("soft deletion must preserve the request association for restore")
	}
	visibleRequests, err := s.ListDeviceRequests(ctx, nil, 100)
	if err != nil {
		t.Fatalf("list requests: %v", err)
	}
	for _, item := range visibleRequests {
		if item.ID == pendingDeleteID {
			t.Fatal("request for a deleted device must be hidden from normal lists")
		}
	}
	if err := s.RestoreTrash(ctx, "device", deviceID); err != nil {
		t.Fatalf("restore device: %v", err)
	}
	visibleRequests, err = s.ListDeviceRequests(ctx, nil, 100)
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
		t.Fatal("restoring device must restore its pending request visibility")
	}
	if err := s.SoftDeleteDevice(ctx, deviceID); err != nil {
		t.Fatalf("delete device after request restore: %v", err)
	}
	if _, err := s.FindOwnedDevice(ctx, userID, deviceID); err == nil {
		t.Fatal("deleted device must not remain visible to its owner")
	}

	// A fresh pending request exercises the admin notification derivation.
	notificationDeviceID := uuid.New()
	notificationRequestID := uuid.New()
	notificationUser := userID
	notificationDevice := domain.Device{
		ID: notificationDeviceID, UserID: &notificationUser, Name: "通知测试设备", Platform: "Linux",
		State: domain.DevicePending, Note: "设备申请待审批", ConfigReady: false,
	}
	notificationRequest := DeviceRequest{
		ID: notificationRequestID, UserID: notificationUser, Kind: "new_device", DeviceName: "通知测试设备",
		Platform: "Linux", Reason: "通知测试", ValidityDays: 365,
	}
	if err := s.CreateDeviceWithRequest(ctx, notificationDevice, notificationRequest); err != nil {
		t.Fatalf("create notification request: %v", err)
	}
	items, unread, err := s.ListNotifications(ctx, adminID, 100)
	if err != nil {
		t.Fatalf("list admin notifications: %v", err)
	}
	if unread == 0 {
		t.Fatal("new pending request must create an unread admin notification")
	}
	found := false
	for _, item := range items {
		if item.Type == "device_request" && item.TargetID != nil && *item.TargetID == notificationDeviceID {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("admin notification must point to the newly created device")
	}
}

// TestDeviceListDerivesFailedIssuanceStatusWithDB verifies the admin device
// list derivation end to end against a live PostgreSQL: a device whose latest
// certificate_issue task failed (and which has no certificate row) derives
// portal status "failed", while a never-submitted device stays "unissued".
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestDeviceListDerivesFailedIssuanceStatusWithDB(t *testing.T) {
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
		INSERT INTO devices(id, user_id, name, platform, state, config_ready)
		VALUES ($1, $2, '签发失败设备', 'Windows', 'pending', false),
		       ($3, $4, '未提交设备', 'Windows', 'pending', false)`,
		failedID, userID, neverID, userID); err != nil {
		t.Fatalf("seed devices: %v", err)
	}
	opID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, request_id, input, result)
		VALUES ($1, $2, 'certificate_issue', 'device', $3, 'failed', 'req-fail-issue', $4, '{}'::jsonb)`,
		opID, "fail-issue-"+opID.String(), failedID,
		`{"device":{"id":"`+failedID.String()+`","new":false},"common_name":"td-dev-test01","purpose":"issue"}`); err != nil {
		t.Fatalf("seed failed operation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE target_id = ANY($1)`, []uuid.UUID{failedID, neverID})
		_, _ = db.ExecContext(ctx, `DELETE FROM devices WHERE id = ANY($1)`, []uuid.UUID{failedID, neverID})
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	devices, err := s.ListDevices(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list devices: %v", err)
	}
	var failedDevice, neverDevice domain.Device
	for _, d := range devices {
		if d.ID == failedID {
			failedDevice = d
		}
		if d.ID == neverID {
			neverDevice = d
		}
	}
	if failedDevice.ID.String() == "" || neverDevice.ID.String() == "" {
		t.Fatal("seeded devices must appear in the list")
	}
	statuses, err := s.ListDeviceCertStatuses(ctx, []domain.Device{failedDevice, neverDevice})
	if err != nil {
		t.Fatalf("list cert statuses: %v", err)
	}
	if got := statuses[failedID].CertStatus; got != CertStatusFailed {
		t.Fatalf("failed-issue device: expected failed, got %q", got)
	}
	if got := statuses[neverID].CertStatus; got != CertStatusPending {
		t.Fatalf("never-submitted pending device: expected pending, got %q", got)
	}

	// A live retry task wins over the stale terminal failure.
	retryID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, request_id, input, result)
		VALUES ($1, $2, 'certificate_issue', 'device', $3, 'running', 'req-retry-issue', $4, '{}'::jsonb)`,
		retryID, "retry-issue-"+retryID.String(), failedID,
		`{"device":{"id":"`+failedID.String()+`","new":false},"common_name":"td-dev-test02","purpose":"issue"}`); err != nil {
		t.Fatalf("seed retry operation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE id = $1`, retryID)
	})
	devices, err = s.ListDevices(ctx, &userID, 100)
	if err != nil {
		t.Fatalf("list devices with retry: %v", err)
	}
	for _, d := range devices {
		if d.ID == failedID {
			failedDevice = d
		}
	}
	statuses, err = s.ListDeviceCertStatuses(ctx, []domain.Device{failedDevice})
	if err != nil {
		t.Fatalf("list cert statuses with retry: %v", err)
	}
	if got := statuses[failedID].CertStatus; got != CertStatusIssuing {
		t.Fatalf("device with live retry: expected issuing, got %q", got)
	}
	if !statuses[failedID].Issuing {
		t.Fatal("device with live retry must report issuing")
	}
}
