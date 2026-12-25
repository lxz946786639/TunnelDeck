package store

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

func TestAuditActionLabel(t *testing.T) {
	cases := map[string]string{
		"certificate.rotated":          "证书轮换完成",
		"certificate.rotate_requested": "轮换任务已提交",
		"certificate_request.submit":   "提交申请",
		"user.disable":                 "停用账号",
		"system.retention_cleanup":     "过期数据清理",
		"device_request.submit":        "提交申请",
		"some.unknown_action":          "some.unknown_action",
		"":                             "",
	}
	for action, want := range cases {
		if got := auditActionLabel(action); got != want {
			t.Fatalf("auditActionLabel(%q) = %q, want %q", action, got, want)
		}
	}
}

func TestAuditDisplayColumnsShape(t *testing.T) {
	for _, want := range []string{
		"AS target_name",
		"AS operation_id",
		"WHEN 'certificate'",
		"WHEN 'client_package'",
		"certificate_requests",
		"operations o",
	} {
		if !strings.Contains(auditBaseColumns, want) {
			t.Fatalf("auditBaseColumns missing %q", want)
		}
	}
}

// TestAuditReadPathFillsDescription verifies the audit read paths resolve the
// Chinese action label, the target display name and the linked operation id.
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestAuditReadPathFillsDescription(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed audit description test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// Registered first so it runs last: t.Cleanup callbacks execute LIFO.
	t.Cleanup(func() { db.Close() })
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.New()
	username := "audesc-" + userID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '审计描述测试', 'x', 'admin', 'long', 'active')
		ON CONFLICT (id) DO NOTHING`, userID, username); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	certificateID := uuid.New()
	certName := "审计证书-" + certificateID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, $3, 'other', $4, 'active', true)`, certificateID, userID, certName, "td-dev-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	requestID := "audesc-test-" + certificateID.String()[:8]
	opID := uuid.New()
	// Terminal state on purpose: the running worker must not execute this.
	op := domain.Operation{
		ID: opID, Type: "certificate_rotate", TargetType: "certificate",
		TargetID: &certificateID, State: "succeeded", RequestID: requestID,
	}
	if err := s.CreateOperationWithInput(ctx, op, "audesc-test:"+opID.String(), &userID, map[string]any{"common_name": "td-dev-x"}); err != nil {
		t.Fatalf("create operation: %v", err)
	}
	if err := s.InsertAudit(ctx, &userID, "certificate.rotated", "certificate", &certificateID, requestID, "orchestrator", "succeeded", map[string]any{"common_name": "td-dev-x"}); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM audit_events WHERE request_id = $1`, requestID)
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE id = $1`, opID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	events, err := s.ListAuditEvents(ctx, 100)
	if err != nil {
		t.Fatalf("list audit events: %v", err)
	}
	var found *AuditEvent
	for i := range events {
		if events[i].RequestID == requestID && events[i].Action == "certificate.rotated" {
			found = &events[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("seeded audit event missing from list")
	}
	if found.ActionLabel != "证书轮换完成" {
		t.Fatalf("action label = %q, want 证书轮换完成", found.ActionLabel)
	}
	if found.TargetName != certName {
		t.Fatalf("target name = %q, want %q", found.TargetName, certName)
	}
	if found.OperationID == nil || *found.OperationID != opID {
		t.Fatalf("operation id = %v, want %v", found.OperationID, opID)
	}

	timeline, err := s.ListCertificateTimelineAuditEvents(ctx, certificateID)
	if err != nil {
		t.Fatalf("list timeline audit events: %v", err)
	}
	var inTimeline bool
	for _, ev := range timeline {
		if ev.RequestID == requestID {
			inTimeline = true
			if ev.ActionLabel != "证书轮换完成" || ev.TargetName != certName || ev.OperationID == nil {
				t.Fatalf("timeline event not enriched: label=%q target=%q op=%v", ev.ActionLabel, ev.TargetName, ev.OperationID)
			}
		}
	}
	if !inTimeline {
		t.Fatalf("seeded audit event missing from certificate timeline")
	}
}
