package store

import (
	"context"
	"os"
	"testing"
)

func openMigratedStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, "DELETE FROM endpoint_checks"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, "DELETE FROM endpoint_monitor_settings"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, "INSERT INTO endpoint_monitor_settings(id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM endpoint_checks")
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM endpoint_monitor_settings")
	})
	return st
}

func TestEndpointMonitorSettingsSeededDefaults(t *testing.T) {
	st := openMigratedStore(t)
	settings, err := st.GetEndpointMonitorSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if settings.Enabled {
		t.Fatal("seeded monitor should be disabled")
	}
	if settings.IntervalSeconds != DefaultEndpointMonitorIntervalSeconds {
		t.Fatalf("seeded interval = %d, want %d", settings.IntervalSeconds, DefaultEndpointMonitorIntervalSeconds)
	}
	if settings.WindowDays != DefaultEndpointMonitorWindowDays {
		t.Fatalf("seeded window = %d, want %d", settings.WindowDays, DefaultEndpointMonitorWindowDays)
	}
}

func TestEndpointMonitorSettingsRoundTrip(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	// updated_by references users(id); the FK path with a real admin is
	// covered by the API audit on real deployments, so the store-level
	// round trip uses NULL here to stay independent of user fixtures.
	if err := st.SaveEndpointMonitorSettings(ctx, true, 120, 14, nil); err != nil {
		t.Fatal(err)
	}
	settings, err := st.GetEndpointMonitorSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Enabled || settings.IntervalSeconds != 120 || settings.WindowDays != 14 {
		t.Fatalf("round trip = %+v", settings)
	}
	// Upsert keeps the singleton: still exactly one row.
	var count int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM endpoint_monitor_settings").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("monitor settings rows = %d, want 1", count)
	}
}

func TestEndpointCheckInsertAndStats(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	// 3 ok + 1 fail = 75%.
	latency := 42
	failure := "对端在连接建立后重置或关闭了连接（端口转发/隧道的后端可能不可达）"
	for i := 0; i < 3; i++ {
		if err := st.InsertEndpointCheck(ctx, true, &latency, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.InsertEndpointCheck(ctx, false, nil, &failure); err != nil {
		t.Fatal(err)
	}
	stats, err := st.GetEndpointMonitorStats(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalChecks != 4 || stats.OKChecks != 3 {
		t.Fatalf("totals = %+v", stats)
	}
	if stats.AvailabilityPercent == nil || *stats.AvailabilityPercent != 75 {
		t.Fatalf("availability = %v, want 75", stats.AvailabilityPercent)
	}
	if stats.LastCheck == nil || stats.LastCheck.OK {
		t.Fatalf("last check should be the newest (failed) row: %+v", stats.LastCheck)
	}
	if len(stats.Recent) != 4 {
		t.Fatalf("recent rows = %d, want 4", len(stats.Recent))
	}
	// Recent is newest first: the failure was inserted last.
	if stats.Recent[0].OK {
		t.Fatal("recent[0] should be the newest failed check")
	}
	if stats.Recent[0].Error == "" {
		t.Fatal("failed recent row lost its error text")
	}
}

func TestEndpointCheckStatsRecentLimit(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	latency := 7
	for i := 0; i < 70; i++ {
		if err := st.InsertEndpointCheck(ctx, true, &latency, nil); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := st.GetEndpointMonitorStats(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalChecks != 70 {
		t.Fatalf("totals = %+v", stats)
	}
	if len(stats.Recent) != 60 {
		t.Fatalf("recent rows = %d, want capped 60", len(stats.Recent))
	}
}

func TestEndpointCheckStatsEmptyWindow(t *testing.T) {
	st := openMigratedStore(t)
	stats, err := st.GetEndpointMonitorStats(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalChecks != 0 || stats.AvailabilityPercent != nil || stats.LastCheck != nil {
		t.Fatalf("empty window = %+v", stats)
	}
	if len(stats.Recent) != 0 {
		t.Fatalf("recent rows = %d, want 0", len(stats.Recent))
	}
}

func TestEndpointCheckPurgeOutsideWindow(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	latency := 5
	// One old row outside a 1-day window plus one fresh row.
	if _, err := st.DB.ExecContext(ctx, `
		INSERT INTO endpoint_checks(ok, latency_ms, error, checked_at)
		VALUES (FALSE, NULL, 'old', now() - interval '3 days')`); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEndpointCheck(ctx, true, &latency, nil); err != nil {
		t.Fatal(err)
	}
	deleted, err := st.PurgeEndpointChecksOutsideWindow(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("purged rows = %d, want 1", deleted)
	}
	stats, err := st.GetEndpointMonitorStats(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalChecks != 1 {
		t.Fatalf("stats after purge = %+v", stats)
	}
}
