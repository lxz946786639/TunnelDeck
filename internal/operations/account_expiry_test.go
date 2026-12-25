package operations

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

func TestAccountExpiryAlertLifecycleWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed account expiry alert test")
	}
	st, err := store.Open(t.Context(), dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	migrationsDir := os.Getenv("TUNNELDECK_TEST_MIGRATIONS_DIR")
	if migrationsDir == "" {
		migrationsDir = "../../migrations"
	}
	if err := st.Migrate(t.Context(), migrationsDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Now().UTC()
	u := domain.User{
		ID: uuid.New(), Username: "expiry-" + uuid.NewString()[:8], DisplayName: "到期提醒测试", Source: "manual",
		Role: domain.RoleUser, AccountType: "temp", State: domain.AccountActive, Temporary: true,
		ValidUntil: func() *time.Time { v := now.Add(48 * time.Hour); return &v }(), CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(t.Context(), u, "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(t.Context(), "DELETE FROM alerts WHERE fingerprint=$1", store.AccountExpiringFingerprintPrefix+u.ID.String())
		_, _ = st.DB.ExecContext(t.Context(), "DELETE FROM users WHERE id=$1", u.ID)
	})
	worker := &ExpiryWorker{Store: st}
	if err := worker.reconcileAccountExpiryAlerts(t.Context()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if err := worker.reconcileAccountExpiryAlerts(t.Context()); err != nil {
		t.Fatalf("reconcile second: %v", err)
	}
	fp := store.AccountExpiringFingerprintPrefix + u.ID.String()
	var count int
	var state, title, summary, actionLabel, actionTo string
	if err := st.DB.QueryRowContext(t.Context(), `
		SELECT count, state, title, summary, COALESCE(action->>'label',''), COALESCE(action->>'to','')
		FROM alerts WHERE fingerprint=$1`, fp).Scan(&count, &state, &title, &summary, &actionLabel, &actionTo); err != nil {
		t.Fatalf("select account alert: %v", err)
	}
	if count != 1 || state != "open" || title != "临时账号即将到期" || summary == "" || actionLabel != "查看账号" || actionTo != "/admin/users?user="+u.ID.String() {
		t.Fatalf("unexpected alert count=%d state=%q title=%q summary=%q action=%q -> %q", count, state, title, summary, actionLabel, actionTo)
	}
	if _, err := st.RenewTemporaryAccount(t.Context(), u.ID, 5, now); err != nil {
		t.Fatalf("renew user: %v", err)
	}
	if err := worker.reconcileAccountExpiryAlerts(t.Context()); err != nil {
		t.Fatalf("reconcile after renew: %v", err)
	}
	if err := st.DB.QueryRowContext(t.Context(), `SELECT count, state, resolution_note FROM alerts WHERE fingerprint=$1`, fp).Scan(&count, &state, &summary); err != nil {
		t.Fatalf("select resolved account alert: %v", err)
	}
	if count != 1 || state != "resolved" || summary != "条件已消失，系统自动解决" {
		t.Fatalf("after renew alert count=%d state=%q note=%q", count, state, summary)
	}
}
