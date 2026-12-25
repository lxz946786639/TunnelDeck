package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

func rawInput(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	return encoded
}

func TestDescribeOperationTemplates(t *testing.T) {
	cases := []struct {
		name       string
		opType     string
		targetType string
		targetName string
		input      any
		rawInput   json.RawMessage
		want       []string
	}{
		{
			name:       "certificate rotate mentions name, CN transition and CRL",
			opType:     "certificate_rotate",
			targetType: "certificate",
			targetName: "T-VPN1",
			input: map[string]any{
				"old_common_name": "test1",
				"new_common_name": "test1-r20261225152945",
				"publish_crl":     true,
			},
			want: []string{"轮换证书", "T-VPN1", "test1 → test1-r20261225152945", "吊销旧证书并发布 CRL"},
		},
		{
			name:       "certificate issue uses frozen asset name and days",
			opType:     "certificate_issue",
			targetType: "certificate",
			input: map[string]any{
				"common_name":    "td-dev-abc",
				"validity_days":  30,
				"certificate":    map[string]any{"name": "LXZ-01"},
			},
			want: []string{"签发证书", "LXZ-01", "td-dev-abc", "30 天"},
		},
		{
			name:       "temp certificate issue reports hours",
			opType:     "certificate_issue",
			targetType: "certificate",
			input: map[string]any{
				"certificate_type": "temp",
				"validity_hours":   24,
				"common_name":      "td-temp-xyz",
				"certificate":      map[string]any{"name": "test1-temp"},
			},
			want: []string{"签发临时证书", "test1-temp", "24 小时"},
		},
		{
			name:       "user disable uses resolved username",
			opType:     "user_disable",
			targetType: "user",
			targetName: "test1",
			input:      map[string]any{"user_id": uuid.New().String()},
			want:       []string{"停用账号", "test1"},
		},
		{
			name:       "backup create without backup_id describes archive",
			opType:     "backup_create",
			targetType: "system",
			input:      map[string]any{"actor_id": uuid.New().String()},
			want:       []string{"创建系统备份"},
		},
		{
			name:       "backup create with backup_id describes restore",
			opType:     "backup_create",
			targetType: "backup",
			targetName: "backups/full.tar.gz",
			input:      map[string]any{"backup_id": uuid.New().String(), "confirm": true},
			want:       []string{"从备份恢复系统数据", "backups/full.tar.gz"},
		},
		{
			name:       "network apply counts certificates",
			opType:     "network_apply",
			targetType: "system",
			input: map[string]any{
				"certificate_ids": []string{uuid.New().String(), uuid.New().String()},
			},
			want: []string{"应用网络配置", "2 张证书"},
		},
		{
			name:       "unknown type falls back to generic sentence",
			opType:     "some_future_type",
			targetType: "certificate",
			targetName: "LXZ-VPN",
			input:      map[string]any{},
			want:       []string{"执行some_future_type", "证书", "LXZ-VPN"},
		},
		{
			name:       "invalid input JSON degrades to generic fallback",
			opType:     "some_future_type",
			targetType: "system",
			rawInput:   json.RawMessage("{not-json"),
			want:       []string{"执行some_future_type"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.rawInput
			if input == nil && tc.input != nil {
				input = rawInput(t, tc.input)
			}
			got := describeOperation(tc.opType, tc.targetType, tc.targetName, "tester", input)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("describeOperation(%q) = %q, missing %q", tc.opType, got, want)
				}
			}
		})
	}
}

// TestOperationReadPathFillsDescription verifies the read paths resolve the
// actor username, the target display name and the Chinese summary from the
// persisted input payload. It requires a live PostgreSQL; set
// TUNNELDECK_TEST_DATABASE_URL to run it.
func TestOperationReadPathFillsDescription(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed operation description test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// Registered first so it runs last: t.Cleanup callbacks execute LIFO,
	// and the row cleanup below must not run against a closed pool.
	t.Cleanup(func() { db.Close() })
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.New()
	username := "optest-" + userID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '任务描述测试', 'x', 'admin', 'long', 'active')
		ON CONFLICT (id) DO NOTHING`, userID, username); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	certificateID := uuid.New()
	certName := "测试证书-" + certificateID.String()[:8]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, $3, 'other', $4, 'active', true)`, certificateID, userID, certName, "td-dev-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM operations WHERE target_id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certificateID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	op := domain.Operation{
		ID: uuid.New(), Type: "certificate_rotate", TargetType: "certificate",
		// Terminal state on purpose: against a live database the running
		// worker must not pick the test operation up and execute it.
		TargetID: &certificateID, State: "succeeded", RequestID: "opdesc-test",
	}
	input := map[string]any{
		"old_common_name": "td-dev-" + certificateID.String()[:8],
		"new_common_name": "td-dev-" + certificateID.String()[:8] + "-r1",
		"publish_crl":     true,
	}
	if err := s.CreateOperationWithInput(ctx, op, "opdesc-test:"+op.ID.String(), &userID, input); err != nil {
		t.Fatalf("create operation: %v", err)
	}

	got, err := s.GetOperation(ctx, op.ID)
	if err != nil {
		t.Fatalf("get operation: %v", err)
	}
	if got.Actor != username {
		t.Fatalf("actor = %q, want %q", got.Actor, username)
	}
	if got.TargetName != certName {
		t.Fatalf("target name = %q, want %q", got.TargetName, certName)
	}
	for _, want := range []string{"轮换证书", certName, "吊销旧证书并发布 CRL"} {
		if !strings.Contains(got.Summary, want) {
			t.Fatalf("summary = %q, missing %q", got.Summary, want)
		}
	}

	listed, err := s.ListOperations(ctx, 50)
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	var found *domain.Operation
	for i := range listed {
		if listed[i].ID == op.ID {
			found = &listed[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("operation %s missing from list", op.ID)
	}
	if found.Actor != username || found.TargetName != certName || found.Summary == "" {
		t.Fatalf("listed operation not enriched: actor=%q target=%q summary=%q", found.Actor, found.TargetName, found.Summary)
	}

	byKey, err := s.FindOperationByIdempotencyKey(ctx, "opdesc-test:"+op.ID.String())
	if err != nil {
		t.Fatalf("find by idempotency key: %v", err)
	}
	if byKey.Summary == "" || byKey.Actor != username {
		t.Fatalf("idempotency lookup not enriched: actor=%q summary=%q", byKey.Actor, byKey.Summary)
	}
}
