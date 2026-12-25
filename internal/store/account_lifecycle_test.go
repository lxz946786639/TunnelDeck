package store

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

func openAccountLifecycleTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed account lifecycle test")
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
	return st, ctx
}

func seedLifecycleUser(t *testing.T, st *Store, ctx context.Context, accountType string, state domain.AccountState, validUntil time.Time) domain.User {
	t.Helper()
	u := domain.User{
		ID: uuid.New(), Username: "life-" + uuid.NewString()[:8], DisplayName: "续期测试", Source: "manual",
		Role: domain.RoleUser, AccountType: accountType, State: state, Temporary: accountType == "temp",
		ValidUntil: &validUntil, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := st.CreateUser(ctx, u, "x"); err != nil {
		t.Fatalf("seed lifecycle user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM alerts WHERE fingerprint=$1", AccountExpiringFingerprintPrefix+u.ID.String())
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", u.ID)
	})
	return u
}

func TestRenewTemporaryAccountAndConcurrencyWithDB(t *testing.T) {
	st, ctx := openAccountLifecycleTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	oldExpiry := now.Add(48 * time.Hour)
	u := seedLifecycleUser(t, st, ctx, "temp", domain.AccountActive, oldExpiry)
	if _, _, err := st.UpsertAlert(ctx, "account.expiring", "warning", AccountExpiringFingerprintPrefix+u.ID.String(), "user", &u.ID, "临时账号即将到期", "测试", map[string]any{"to": "/admin/users?user=" + u.ID.String()}, map[string]any{"user_id": u.ID}); err != nil {
		t.Fatalf("seed expiry alert: %v", err)
	}
	renewed, err := st.RenewTemporaryAccount(ctx, u.ID, 3, now)
	if err != nil {
		t.Fatalf("renew temporary account: %v", err)
	}
	if renewed.ValidUntil == nil || !renewed.ValidUntil.Equal(oldExpiry.Add(72*time.Hour)) {
		t.Fatalf("renewed valid_until=%v, want %v", renewed.ValidUntil, oldExpiry.Add(72*time.Hour))
	}
	var alertState string
	if err := st.DB.QueryRowContext(ctx, `SELECT state FROM alerts WHERE fingerprint=$1`, AccountExpiringFingerprintPrefix+u.ID.String()).Scan(&alertState); err != nil || alertState != "resolved" {
		t.Fatalf("renew should resolve alert, state=%q err=%v", alertState, err)
	}

	// Two concurrent renewals must serialize and both add their days.
	start := renewed.ValidUntil
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.RenewTemporaryAccount(ctx, u.ID, 2, now)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent renew: %v", err)
		}
	}
	final, err := st.FindUser(ctx, u.ID)
	if err != nil {
		t.Fatalf("find renewed user: %v", err)
	}
	if final.ValidUntil == nil || !final.ValidUntil.Equal(start.Add(96*time.Hour)) {
		t.Fatalf("concurrent valid_until=%v, want %v", final.ValidUntil, start.Add(96*time.Hour))
	}

	longUser := seedLifecycleUser(t, st, ctx, "long", domain.AccountActive, oldExpiry.Add(24*time.Hour))
	if _, err := st.RenewTemporaryAccount(ctx, longUser.ID, 2, now); !errors.Is(err, ErrTemporaryAccountRenewalNotAllowed) {
		t.Fatalf("long account renew err=%v", err)
	}
	disabled := seedLifecycleUser(t, st, ctx, "temp", domain.AccountDisabled, oldExpiry)
	if _, err := st.RenewTemporaryAccount(ctx, disabled.ID, 2, now); !errors.Is(err, ErrTemporaryAccountRenewalNotAllowed) {
		t.Fatalf("disabled account renew err=%v", err)
	}
	expiredTime := now.Add(-time.Minute)
	expired := seedLifecycleUser(t, st, ctx, "temp", domain.AccountActive, expiredTime)
	if _, err := st.RenewTemporaryAccount(ctx, expired.ID, 2, now); !errors.Is(err, ErrTemporaryAccountRenewalNotAllowed) {
		t.Fatalf("expired account renew err=%v", err)
	}
}
