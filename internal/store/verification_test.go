package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// Requires TUNNELDECK_TEST_DATABASE_URL pointing to the shared test database.
func TestVerificationLifecycleWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed verification test")
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	migrationsDir := os.Getenv("TUNNELDECK_TEST_MIGRATIONS_DIR")
	if migrationsDir == "" {
		migrationsDir = "../../migrations"
	}
	if err := st.Migrate(ctx, migrationsDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Now().UTC()
	reviewer := domain.User{ID: uuid.New(), Username: "vr-admin-" + uuid.NewString()[:8], DisplayName: "审批管理员", Role: domain.RoleAdmin, AccountType: "long", State: domain.AccountActive, CreatedAt: now, UpdatedAt: now}
	registered := domain.User{ID: uuid.New(), Username: "vr-reg-" + uuid.NewString()[:8], DisplayName: "注册用户", Source: "registration", Verified: false, Role: domain.RoleUser, AccountType: "temp", State: domain.AccountActive, Temporary: true, ValidUntil: func() *time.Time { v := now.Add(48 * time.Hour); return &v }(), CreatedAt: now, UpdatedAt: now}
	manual := domain.User{ID: uuid.New(), Username: "vr-man-" + uuid.NewString()[:8], DisplayName: "手建用户", Source: "manual", Verified: false, Role: domain.RoleUser, AccountType: "temp", State: domain.AccountActive, Temporary: true, CreatedAt: now, UpdatedAt: now}
	ids := []uuid.UUID{reviewer.ID, registered.ID, manual.ID}
	for _, u := range []domain.User{reviewer, registered, manual} {
		if err := st.CreateUser(ctx, u, "x"); err != nil {
			t.Fatalf("seed user %s: %v", u.Username, err)
		}
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM alerts WHERE fingerprint = $1", AccountExpiringFingerprintPrefix+registered.ID.String())
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM user_verification_requests WHERE user_id = ANY($1)", ids)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id = ANY($1)", ids)
	})

	if _, err := st.CreateVerificationRequest(ctx, manual.ID, "手动用户"); !errors.Is(err, ErrVerificationNotEligible) {
		t.Fatalf("manual user apply err=%v, want ErrVerificationNotEligible", err)
	}
	first, err := st.CreateVerificationRequest(ctx, registered.ID, "张三")
	if err != nil {
		t.Fatalf("create first application: %v", err)
	}
	if _, err := st.CreateVerificationRequest(ctx, registered.ID, "张三"); !errors.Is(err, ErrVerificationPending) {
		t.Fatalf("duplicate pending err=%v, want ErrVerificationPending", err)
	}
	if _, err := st.ReviewVerificationRequest(ctx, first.ID, reviewer.ID, false, "   "); !errors.Is(err, ErrVerificationReviewNoteRequired) {
		t.Fatalf("reject without note err=%v, want ErrVerificationReviewNoteRequired", err)
	}
	rejectedUser, err := st.ReviewVerificationRequest(ctx, first.ID, reviewer.ID, false, " 身份信息不清晰 ")
	if err != nil {
		t.Fatalf("reject application: %v", err)
	}
	if rejectedUser.Verified || rejectedUser.AccountType != "temp" || rejectedUser.RealName != "" || rejectedUser.ValidUntil == nil {
		t.Fatalf("rejected user changed unexpectedly: %+v", rejectedUser)
	}
	if _, err := st.ReviewVerificationRequest(ctx, first.ID, reviewer.ID, true, "补充说明"); !errors.Is(err, ErrVerificationNotPending) {
		t.Fatalf("review processed request err=%v, want ErrVerificationNotPending", err)
	}
	second, err := st.CreateVerificationRequest(ctx, registered.ID, "李四")
	if err != nil {
		t.Fatalf("reapply after rejection: %v", err)
	}
	fingerprint := AccountExpiringFingerprintPrefix + registered.ID.String()
	if _, _, err := st.UpsertAlert(ctx, "account.expiring", "warning", fingerprint, "user", &registered.ID, "临时账号即将到期", "测试提醒", map[string]any{"to": "/admin/users?user=" + registered.ID.String()}, map[string]any{"user_id": registered.ID}); err != nil {
		t.Fatalf("seed account expiry alert: %v", err)
	}
	approved, err := st.ReviewVerificationRequest(ctx, second.ID, reviewer.ID, true, " 身份信息核对一致 ")
	if err != nil {
		t.Fatalf("approve application: %v", err)
	}
	if !approved.Verified || approved.AccountType != "long" || approved.Temporary || approved.ValidUntil != nil || approved.RealName != "李四" {
		t.Fatalf("approved user mismatch: %+v", approved)
	}
	var alertState, alertNote string
	if err := st.DB.QueryRowContext(ctx, `SELECT state, resolution_note FROM alerts WHERE fingerprint = $1`, fingerprint).Scan(&alertState, &alertNote); err != nil {
		t.Fatalf("select resolved account alert: %v", err)
	}
	if alertState != "resolved" || alertNote != "条件已消失，系统自动解决" {
		t.Fatalf("account alert after approval state=%q note=%q", alertState, alertNote)
	}
	if _, err := st.CreateVerificationRequest(ctx, registered.ID, "王五"); !errors.Is(err, ErrVerificationNotEligible) {
		t.Fatalf("verified user reapply err=%v, want ErrVerificationNotEligible", err)
	}
	latest, err := st.LatestVerificationRequest(ctx, registered.ID)
	if err != nil || latest == nil || latest.State != "approved" || latest.RealName != "李四" || latest.ReviewNote != "身份信息核对一致" || latest.DisplayName != registered.DisplayName || latest.Source != "registration" || latest.Role != domain.RoleUser || latest.AccountType != "long" || latest.AccountState != domain.AccountActive || latest.ValidUntil != nil {
		t.Fatalf("latest request=%+v err=%v", latest, err)
	}
	var rejectedNote string
	if err := st.DB.QueryRowContext(ctx, `SELECT review_note FROM user_verification_requests WHERE id=$1`, first.ID).Scan(&rejectedNote); err != nil || rejectedNote != "身份信息不清晰" {
		t.Fatalf("rejected review note=%q err=%v", rejectedNote, err)
	}
	list, err := st.ListVerificationRequests(ctx, VerificationFilter{State: "approved", Limit: 100})
	if err != nil {
		t.Fatalf("list approved: %v", err)
	}
	found := false
	for _, item := range list {
		if item.ID == second.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("approved request missing from list")
	}
	filtered, err := st.ListVerificationRequests(ctx, VerificationFilter{
		State: "approved", Username: strings.ToUpper(registered.Username[:7]), RealName: "李", Limit: 100,
	})
	if err != nil {
		t.Fatalf("filtered verification list: %v", err)
	}
	found = false
	for _, item := range filtered {
		if item.ID == second.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("combined verification filters did not find approved request: %+v", filtered)
	}
	literal, err := st.ListVerificationRequests(ctx, VerificationFilter{RealName: "%", Limit: 100})
	if err != nil {
		t.Fatalf("literal wildcard verification filter: %v", err)
	}
	if len(literal) != 0 {
		t.Fatalf("literal %% filter should not match: %+v", literal)
	}
}
