package operations

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"tunneldeck-openvpn/internal/store"
)

func TestTrafficBreachedRules(t *testing.T) {
	cases := []struct {
		name       string
		rate       store.CertificateTrafficRate
		multiplier float64
		floorBps   float64
		capBps     float64
		want       bool
	}{
		{"cap breach without baseline", store.CertificateTrafficRate{CurrentBps: 6e6, ActiveMinutes: 5}, 3, 10e6, 5e6, true},
		{"no baseline and no cap never fires", store.CertificateTrafficRate{CurrentBps: 1e9, ActiveMinutes: 10}, 3, 10e6, 0, false},
		{"baseline breach above floor", store.CertificateTrafficRate{CurrentBps: 2e6, BaselineBps: 100, ActiveMinutes: 60}, 3, 1e6, 0, true},
		{"baseline breach below floor suppressed", store.CertificateTrafficRate{CurrentBps: 2e6, BaselineBps: 100, ActiveMinutes: 60}, 3, 10e6, 0, false},
		{"below multiplier never fires", store.CertificateTrafficRate{CurrentBps: 250, BaselineBps: 100, ActiveMinutes: 60}, 3, 0, 0, false},
		{"insufficient history skips baseline rule", store.CertificateTrafficRate{CurrentBps: 2e6, BaselineBps: 100, ActiveMinutes: 59}, 3, 0, 0, false},
		{"zero baseline rate never fires", store.CertificateTrafficRate{CurrentBps: 1e6, BaselineBps: 0, ActiveMinutes: 100}, 3, 0, 0, false},
		{"cap exactly at threshold fires", store.CertificateTrafficRate{CurrentBps: 5e6, ActiveMinutes: 1}, 3, 10e6, 5e6, true},
	}
	for _, tc := range cases {
		if got := trafficBreached(tc.rate, tc.multiplier, tc.floorBps, tc.capBps); got != tc.want {
			t.Errorf("%s: trafficBreached = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFormatTrafficRate(t *testing.T) {
	cases := []struct {
		bps  float64
		want string
	}{
		{133.33, "0.1 Kbps"},
		{5000, "5.0 Kbps"},
		{50_000, "0.05 Mbps"},
		{1.33e7, "13.3 Mbps"},
		{2.5e8, "250 Mbps"},
	}
	for _, tc := range cases {
		if got := formatTrafficRate(tc.bps); got != tc.want {
			t.Errorf("formatTrafficRate(%v) = %q, want %q", tc.bps, got, tc.want)
		}
	}
}

// trafficTestDB opens the shared test database and applies migrations.
func trafficTestDB(t *testing.T) (*sql.DB, *store.Store) {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed traffic alert test")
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
	t.Cleanup(func() { _ = db.Close() })
	return db, st
}

func setTrafficSettings(t *testing.T, st *store.Store, enabled bool, multiplier, floorMbps, capMbps float64) {
	t.Helper()
	ctx := context.Background()
	current, err := st.GetSystemSettings(ctx)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	current.TrafficAlertEnabled = enabled
	current.TrafficAlertBaselineMultiplier = multiplier
	current.TrafficAlertMinRateMbps = floorMbps
	current.TrafficAlertMaxRateMbps = capMbps
	if _, err := st.SaveSystemSettings(ctx, current, nil); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// seedTrafficCertificate creates one user + certificate asset + session and
// returns the identifiers needed for sample seeding and cleanup.
func seedTrafficCertificate(t *testing.T, db *sql.DB, label string) (userID, certificateID, sessionID uuid.UUID, name string) {
	t.Helper()
	ctx := context.Background()
	userID, certificateID, sessionID = uuid.New(), uuid.New(), uuid.New()
	name = "traffic-alert-" + label + "-" + uuid.NewString()[:6]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '流量告警测试', 'x', 'user', 'long', 'active')`,
		userID, "traffic-alert-"+label+"-"+uuid.NewString()[:8]); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state)
		VALUES ($1, $2, $3, 'other', $4, 'active')`,
		certificateID, userID, name, "td-"+name); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, certificate_id, server_epoch, connection_id, common_name, source, confidence)
		VALUES ($1, $2, $3, $4, $5, 'agent_snapshot', 'high')`,
		sessionID, certificateID, "traffic-alert-"+name, "conn-"+sessionID.String(), "td-"+name); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(ctx, `DELETE FROM traffic_samples WHERE session_id = $1`, sessionID); err != nil {
			t.Logf("cleanup samples: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM alerts WHERE target_type = 'certificate' AND target_id = $1`, certificateID); err != nil {
			t.Logf("cleanup alerts: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE id = $1`, sessionID); err != nil {
			t.Logf("cleanup session: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certificateID); err != nil {
			t.Logf("cleanup certificate: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Logf("cleanup user: %v", err)
		}
	})
	return userID, certificateID, sessionID, name
}

// seedBaselineSamples writes `minutes` cumulative samples ending at `end`,
// each spaced one minute apart and increasing by bytesPerMin. The oldest
// sample carries zero so the first computed increment stays zero.
func seedBaselineSamples(t *testing.T, db *sql.DB, sessionID uuid.UUID, end time.Time, minutes int, bytesPerMin int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO traffic_samples(id, session_id, sampled_at, bytes_in, bytes_out, epoch)
		SELECT gen_random_uuid(), $1,
		       $2::timestamptz - (n || ' minutes')::interval,
		       (($3::bigint - n) * $4::bigint),
		       0,
		       'traffic-alert'
		FROM generate_series(0, $3::bigint - 1) AS n`,
		sessionID, end.UTC(), int64(minutes), bytesPerMin); err != nil {
		t.Fatalf("seed baseline samples: %v", err)
	}
}

// seedCurrentSamples writes `count` cumulative samples spaced one minute
// apart inside the recent window, each adding stepBytes on top of the
// starting cumulative value.
func seedCurrentSamples(t *testing.T, db *sql.DB, sessionID uuid.UUID, startBytes int64, count int, stepBytes int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for i := 0; i < count; i++ {
		at := now.Add(-time.Duration(count-1-i) * time.Minute)
		value := startBytes + int64(i+1)*stepBytes
		if _, err := db.ExecContext(ctx, `
			INSERT INTO traffic_samples(id, session_id, sampled_at, bytes_in, bytes_out, epoch)
			VALUES ($1, $2, $3, $4, 0, 'traffic-alert')`,
			uuid.New(), sessionID, at, value); err != nil {
			t.Fatalf("seed current sample: %v", err)
		}
	}
}

func countTrafficAlerts(t *testing.T, db *sql.DB, certificateID uuid.UUID) int {
	t.Helper()
	ctx := context.Background()
	var count int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM alerts
		WHERE fingerprint = $1`, TrafficAnomalyFingerprintPrefix+certificateID.String()).Scan(&count); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	return count
}

// TestTrafficAlerterBaselineBreachWithDB verifies the full lifecycle: two
// consecutive breach rounds are required before the alert appears, the alert
// carries the certificate deep link, and traffic returning to normal closes
// it automatically after two normal rounds.
func TestTrafficAlerterBaselineBreachWithDB(t *testing.T) {
	db, st := trafficTestDB(t)
	ctx := context.Background()
	setTrafficSettings(t, st, true, 3, 10, 0)
	_, certificateID, sessionID, name := seedTrafficCertificate(t, db, "breach")

	baselineEnd := time.Now().Add(-10 * time.Minute).UTC()
	seedBaselineSamples(t, db, sessionID, baselineEnd, 65, 1000)
	// 5 samples × 100 MB inside the 5-minute window ≈ 13.3 Mbps, far above
	// both the 3× baseline (≈133 bps) and the 10 Mbps floor.
	seedCurrentSamples(t, db, sessionID, 65000, 5, 100_000_000)

	rates, err := st.CertificateTrafficRates(ctx, trafficAlertCurrentWindow, trafficAlertBaselineWindow)
	if err != nil {
		t.Fatalf("certificate traffic rates: %v", err)
	}
	var found *store.CertificateTrafficRate
	for i := range rates {
		if rates[i].CertificateID == certificateID {
			found = &rates[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("certificate %s missing from traffic rates: %+v", certificateID, rates)
	}
	if found.ActiveMinutes < trafficAlertMinActiveMinutes {
		t.Fatalf("active minutes = %d, want >= %d", found.ActiveMinutes, trafficAlertMinActiveMinutes)
	}
	if found.BaselineBps < 100 || found.BaselineBps > 200 {
		t.Fatalf("baseline bps = %v, want ≈133", found.BaselineBps)
	}
	if found.CurrentBps < 1e7 {
		t.Fatalf("current bps = %v, want >= 1e7", found.CurrentBps)
	}
	if found.CertificateName != name {
		t.Fatalf("certificate name = %q, want %q", found.CertificateName, name)
	}

	worker := &TrafficAlerter{Store: st}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("first evaluation: %v", err)
	}
	if count := countTrafficAlerts(t, db, certificateID); count != 0 {
		t.Fatalf("alert raised before debounce completed (count=%d)", count)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("second evaluation: %v", err)
	}
	var state, summary, actionTo string
	if err := db.QueryRowContext(ctx, `
		SELECT state, summary, COALESCE(action->>'to','') FROM alerts
		WHERE fingerprint = $1`, TrafficAnomalyFingerprintPrefix+certificateID.String()).
		Scan(&state, &summary, &actionTo); err != nil {
		t.Fatalf("select alert: %v", err)
	}
	if state != "open" {
		t.Fatalf("alert state = %q, want open", state)
	}
	if !strings.Contains(summary, name) {
		t.Fatalf("summary %q must mention the certificate name", summary)
	}
	if want := "/admin/connections?cert=" + certificateID.String(); actionTo != want {
		t.Fatalf("action deep link = %q, want %q", actionTo, want)
	}

	// Remove the recent samples: the certificate stays in the baseline set
	// with a zero current rate, which must resolve the alert after two
	// normal rounds.
	if _, err := db.ExecContext(ctx, `
		DELETE FROM traffic_samples WHERE session_id = $1 AND sampled_at >= $2`,
		sessionID, time.Now().Add(-trafficAlertCurrentWindow).UTC()); err != nil {
		t.Fatalf("drop current samples: %v", err)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("third evaluation: %v", err)
	}
	var resolved string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(state,'') FROM alerts WHERE fingerprint = $1`,
		TrafficAnomalyFingerprintPrefix+certificateID.String()).Scan(&resolved); err != nil {
		t.Fatalf("select alert after normal round: %v", err)
	}
	if resolved != "open" {
		t.Fatalf("alert resolved before debounce completed (state=%q)", resolved)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("fourth evaluation: %v", err)
	}
	var note string
	if err := db.QueryRowContext(ctx, `
		SELECT state || '|' || COALESCE(resolution_note,'') FROM alerts WHERE fingerprint = $1`,
		TrafficAnomalyFingerprintPrefix+certificateID.String()).Scan(&note); err != nil {
		t.Fatalf("select alert after normal rounds: %v", err)
	}
	if !strings.HasPrefix(note, "resolved|") || !strings.Contains(note, "流量已恢复正常") {
		t.Fatalf("alert not auto-resolved: %q", note)
	}
}

// TestTrafficAlerterFloorSuppressesBreach verifies that a rate above the
// baseline multiplier but below the absolute floor raises no alert.
func TestTrafficAlerterFloorSuppressesBreach(t *testing.T) {
	db, st := trafficTestDB(t)
	ctx := context.Background()
	setTrafficSettings(t, st, true, 3, 10, 0)
	_, certificateID, sessionID, _ := seedTrafficCertificate(t, db, "floor")

	baselineEnd := time.Now().Add(-10 * time.Minute).UTC()
	seedBaselineSamples(t, db, sessionID, baselineEnd, 65, 1000)
	// 2 MB across the window ≈ 53 kbps: above 3× the ~133 bps baseline but
	// far below the 10 Mbps floor.
	seedCurrentSamples(t, db, sessionID, 65000, 5, 400_000)

	worker := &TrafficAlerter{Store: st}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("first evaluation: %v", err)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("second evaluation: %v", err)
	}
	if count := countTrafficAlerts(t, db, certificateID); count != 0 {
		t.Fatalf("floor did not suppress the breach (count=%d)", count)
	}
}

// TestTrafficAlerterCapOnlyWithoutBaseline verifies the absolute cap path
// for certificates without enough baseline history.
func TestTrafficAlerterCapOnlyWithoutBaseline(t *testing.T) {
	db, st := trafficTestDB(t)
	ctx := context.Background()
	setTrafficSettings(t, st, true, 3, 2, 5)
	_, certificateID, sessionID, name := seedTrafficCertificate(t, db, "cap")

	baselineEnd := time.Now().Add(-10 * time.Minute).UTC()
	seedBaselineSamples(t, db, sessionID, baselineEnd, 5, 1000)
	// 5 samples × 50 MB ≈ 6.7 Mbps: without a usable baseline the multiplier
	// rule cannot fire, so the 5 Mbps absolute cap is the only trigger.
	seedCurrentSamples(t, db, sessionID, 5000, 5, 50_000_000)

	worker := &TrafficAlerter{Store: st}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("first evaluation: %v", err)
	}
	if count := countTrafficAlerts(t, db, certificateID); count != 0 {
		t.Fatalf("cap alert raised before debounce completed (count=%d)", count)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("second evaluation: %v", err)
	}
	var summary string
	if err := db.QueryRowContext(ctx, `
		SELECT summary FROM alerts WHERE fingerprint = $1`,
		TrafficAnomalyFingerprintPrefix+certificateID.String()).Scan(&summary); err != nil {
		t.Fatalf("select alert: %v", err)
	}
	if !strings.Contains(summary, "绝对上限") || !strings.Contains(summary, name) {
		t.Fatalf("cap alert summary = %q", summary)
	}
}

// TestTrafficAlerterDisabledSkipsEvaluation verifies the feature is inert
// until an admin enables it, even when breach data exists.
func TestTrafficAlerterDisabledSkipsEvaluation(t *testing.T) {
	db, st := trafficTestDB(t)
	ctx := context.Background()
	setTrafficSettings(t, st, false, 3, 10, 0)
	_, certificateID, sessionID, _ := seedTrafficCertificate(t, db, "disabled")

	baselineEnd := time.Now().Add(-10 * time.Minute).UTC()
	seedBaselineSamples(t, db, sessionID, baselineEnd, 65, 1000)
	seedCurrentSamples(t, db, sessionID, 65000, 5, 100_000_000)

	worker := &TrafficAlerter{Store: st}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("evaluation while disabled: %v", err)
	}
	if err := worker.EvaluateOnce(ctx); err != nil {
		t.Fatalf("evaluation while disabled: %v", err)
	}
	if count := countTrafficAlerts(t, db, certificateID); count != 0 {
		t.Fatalf("disabled setting still raised alerts (count=%d)", count)
	}
}
