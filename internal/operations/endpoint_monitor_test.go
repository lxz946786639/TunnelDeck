package operations

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/endpointcheck"
	"tunneldeck-openvpn/internal/store"
)

func newEndpointMonitorTestStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed endpoint monitor test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	st := &store.Store{DB: db}
	ctx := context.Background()
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM endpoint_checks"); err != nil {
		t.Fatalf("clean checks: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM endpoint_checks")
		_ = db.Close()
	})
	return st
}

func setMonitorSettings(t *testing.T, st *store.Store, enabled bool, intervalSeconds, windowDays int) {
	t.Helper()
	if err := st.SaveEndpointMonitorSettings(context.Background(), enabled, intervalSeconds, windowDays, nil); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

func TestEndpointMonitorRunOnceDisabledWritesNothing(t *testing.T) {
	st := newEndpointMonitorTestStore(t)
	setMonitorSettings(t, st, false, 60, 7)
	calls := 0
	monitor := &EndpointMonitor{
		Store: st,
		ResolveEndpoint: func(ctx context.Context) (string, int, error) {
			calls++
			return "198.51.100.9", 1195, nil
		},
		Check: func(ctx context.Context, host string, port int) endpointcheck.Result {
			t.Fatal("Check must not run while monitoring is disabled")
			return endpointcheck.Result{}
		},
	}
	settings, err := monitor.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if settings.Enabled {
		t.Fatal("settings should stay disabled")
	}
	if calls != 0 {
		t.Fatalf("resolver called %d times while disabled", calls)
	}
	var count int
	if err := st.DB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM endpoint_checks").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("checks recorded while disabled: %d", count)
	}
}

func TestEndpointMonitorRunOnceEnabledRecordsAndPurges(t *testing.T) {
	st := newEndpointMonitorTestStore(t)
	setMonitorSettings(t, st, true, 60, 7)
	// One stale row that must be purged by the window cleanup.
	if _, err := st.DB.ExecContext(context.Background(), `
		INSERT INTO endpoint_checks(ok, latency_ms, error, checked_at)
		VALUES (FALSE, NULL, 'stale', now() - interval '30 days')`); err != nil {
		t.Fatal(err)
	}
	monitor := &EndpointMonitor{
		Store: st,
		ResolveEndpoint: func(ctx context.Context) (string, int, error) {
			return "198.51.100.9", 1195, nil
		},
		Check: func(ctx context.Context, host string, port int) endpointcheck.Result {
			if host != "198.51.100.9" || port != 1195 {
				t.Fatalf("probe target = %s:%d", host, port)
			}
			return endpointcheck.Result{OK: true, LatencyMS: 12, CheckedAt: time.Now().UTC()}
		},
	}
	if _, err := monitor.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	var (
		count   int
		okCount int
		latency sql.NullInt64
	)
	ctx := context.Background()
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*), COUNT(*) FILTER (WHERE ok) FROM endpoint_checks").Scan(&count, &okCount); err != nil {
		t.Fatal(err)
	}
	if count != 1 || okCount != 1 {
		t.Fatalf("checks = %d (ok %d), want 1 fresh ok row; purge left stale data?", count, okCount)
	}
	if err := st.DB.QueryRowContext(ctx, "SELECT latency_ms FROM endpoint_checks ORDER BY id DESC LIMIT 1").Scan(&latency); err != nil {
		t.Fatal(err)
	}
	if !latency.Valid || latency.Int64 != 12 {
		t.Fatalf("latency = %v, want 12", latency)
	}
}

func TestEndpointMonitorRunOnceFailureRecordsError(t *testing.T) {
	st := newEndpointMonitorTestStore(t)
	setMonitorSettings(t, st, true, 60, 7)
	monitor := &EndpointMonitor{
		Store: st,
		ResolveEndpoint: func(ctx context.Context) (string, int, error) {
			return "198.51.100.9", 1195, nil
		},
		Check: func(ctx context.Context, host string, port int) endpointcheck.Result {
			return endpointcheck.Result{OK: false, Error: "无法建立 TCP 连接：refused"}
		},
	}
	if _, err := monitor.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	var (
		ok      bool
		errText sql.NullString
	)
	if err := st.DB.QueryRowContext(context.Background(),
		"SELECT ok, error FROM endpoint_checks ORDER BY id DESC LIMIT 1").Scan(&ok, &errText); err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("failed probe recorded as ok")
	}
	if !errText.Valid || errText.String == "" {
		t.Fatal("failure reason not recorded")
	}
}

func TestEndpointMonitorRunOnceNoEndpointIdles(t *testing.T) {
	st := newEndpointMonitorTestStore(t)
	setMonitorSettings(t, st, true, 60, 7)
	monitor := &EndpointMonitor{
		Store: st,
		ResolveEndpoint: func(ctx context.Context) (string, int, error) {
			return "", 0, nil // no effective endpoint yet
		},
		Check: func(ctx context.Context, host string, port int) endpointcheck.Result {
			t.Fatal("Check must not run without an endpoint")
			return endpointcheck.Result{}
		},
	}
	if _, err := monitor.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	var count int
	if err := st.DB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM endpoint_checks").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("checks recorded without endpoint: %d", count)
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

// TestEndpointMonitorRunRecreatesTickerAfterIntervalChange is the regression
// test for a silent-stall bug in Run(): when the monitoring interval changed
// between the outer settings snapshot and RunOnce's reload, the tick loop
// stopped its ticker and broke — but an unlabeled break inside a select case
// only exits the select, so the loop fell back into waiting on the stopped
// ticker and the monitor never probed again (observed on 227: interval
// changed 60s -> 600s in the console, probes stopped permanently).
func TestEndpointMonitorRunRecreatesTickerAfterIntervalChange(t *testing.T) {
	st := newEndpointMonitorTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var (
		mu       sync.Mutex
		interval = 1
		probes   int
	)
	monitor := &EndpointMonitor{
		Store: st,
		SettingsFunc: func(ctx context.Context) (store.EndpointMonitorSettings, error) {
			mu.Lock()
			defer mu.Unlock()
			return store.EndpointMonitorSettings{Enabled: true, IntervalSeconds: interval, WindowDays: 7}, nil
		},
		ResolveEndpoint: func(ctx context.Context) (string, int, error) {
			return "198.51.100.9", 1195, nil
		},
		Check: func(ctx context.Context, host string, port int) endpointcheck.Result {
			mu.Lock()
			defer mu.Unlock()
			probes++
			return endpointcheck.Result{OK: true, LatencyMS: 1, CheckedAt: time.Now().UTC()}
		},
	}
	go monitor.Run(ctx)

	probeCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return probes
	}
	// First tick at the 1s interval proves the worker is ticking.
	waitForCondition(t, 5*time.Second, func() bool { return probeCount() >= 1 })
	// Change the interval mid-run. The tick loop must recreate its ticker at
	// the new interval and keep probing instead of stranding itself on the
	// stopped ticker.
	mu.Lock()
	interval = 2
	mu.Unlock()
	// With the bug the worker stops here; with the fix it probes again at the
	// new (2s) interval. Generous slack for scheduling jitter.
	waitForCondition(t, 10*time.Second, func() bool { return probeCount() >= 3 })
}
