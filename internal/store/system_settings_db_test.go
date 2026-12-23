package store

import (
	"os"
	"testing"
)

func TestSystemSettingsAccountWarningDaysSaveWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed system settings test")
	}
	st, ctx := openAccountLifecycleTestStore(t)
	original, err := st.GetSystemSettings(ctx)
	if err != nil {
		t.Fatalf("get original settings: %v", err)
	}
	t.Cleanup(func() { _, _ = st.SaveSystemSettings(ctx, original, original.UpdatedBy) })
	updated := original
	updated.AccountExpiryWarnDays = 5
	saved, err := st.SaveSystemSettings(ctx, updated, original.UpdatedBy)
	if err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if saved.AccountExpiryWarnDays != 5 {
		t.Fatalf("saved account warning days=%d, want 5", saved.AccountExpiryWarnDays)
	}
	loaded, err := st.GetSystemSettings(ctx)
	if err != nil || loaded.AccountExpiryWarnDays != 5 {
		t.Fatalf("loaded warning days=%d err=%v", loaded.AccountExpiryWarnDays, err)
	}
}
