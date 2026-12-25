package operations

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/store"
)

// TestCertificateAlertSingleSourceAndAutoResolveWithDB verifies that the
// certificate expiry alert has exactly one source (ExpiryWorker) with the
// stable cert-expiring:<CN> fingerprint, and that the Alerter closes alerts
// whose certificate is no longer expiring (renewed) while keeping the ones
// that are still expiring.
//
// It requires a live PostgreSQL; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestCertificateAlertSingleSourceAndAutoResolveWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed alerter test")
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

	// The alerter requires an active address pool to evaluate; seed one and
	// keep it so repeated test runs against a fresh database still work.
	poolID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO address_pools(id, name, cidr, server_address, state)
		VALUES ($1, $2, $3, $4, 'active') ON CONFLICT (id) DO NOTHING`, poolID, "alerter-pool-"+uuid.NewString()[:6], "10."+strconv.Itoa(1+int(uuid.New().ID()%250))+"."+strconv.Itoa(1+int(uuid.New().ID()%250))+".0/24", "10.99.0.1"); err != nil {
		t.Fatalf("seed pool: %v", err)
	}

	seed := "alerter-cert-" + uuid.NewString()[:8]
	cn := "td-" + seed
	cnOther := "td-" + seed + "-2"
	userID := uuid.New()
	certificateID := uuid.New()
	certID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '告警测试', 'x', 'user', 'long', 'active')`, userID, "seed-"+seed); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, $3, 'other', $4, 'active', true)`, certificateID, userID, seed, cn); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, state, not_after)
		VALUES ($1, $2, $3, $4, 'valid', now() + interval '10 days')`, certID, certificateID, cn, "SN-"+seed); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(ctx, `DELETE FROM alerts WHERE fingerprint LIKE 'cert-expiring:td-`+seed+`%'`); err != nil {
			t.Logf("cleanup alerts: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM certificate_versions WHERE certificate_id = $1`, certificateID); err != nil {
			t.Logf("cleanup certificates: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certificateID); err != nil {
			t.Logf("cleanup certificate: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Logf("cleanup user: %v", err)
		}
		_ = db.Close()
	})

	// 1. ExpiryWorker raises exactly one alert per certificate with the
	// human-readable fields filled in.
	worker := &ExpiryWorker{Store: st}
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("expiry worker: %v", err)
	}
	fp := CertExpiringFingerprintPrefix + cn
	var count int
	var state, title, summary string
	var actionLabel, actionTo string
	err = db.QueryRowContext(ctx, `
		SELECT count, state, title, summary,
			COALESCE(action->>'label',''), COALESCE(action->>'to','')
		FROM alerts WHERE fingerprint = $1`, fp).
		Scan(&count, &state, &title, &summary, &actionLabel, &actionTo)
	if err != nil {
		t.Fatalf("select alert: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1 (deduplicated single source)", count)
	}
	if state != "open" {
		t.Errorf("state = %q, want open", state)
	}
	if title == "" || title == "certificate.expiring" {
		t.Errorf("title = %q, want a human-readable title", title)
	}
	if summary == "" || !strings.Contains(summary, cn) {
		t.Errorf("summary = %q, want it to mention the certificate name %q", summary, cn)
	}
	if actionLabel != "前往设备与证书" || actionTo != "/admin/certificates?cert=1" {
		t.Errorf("action = %q -> %q, want 前往设备与证书 -> /admin/certificates?cert=1", actionLabel, actionTo)
	}

	// 2. A second run with identical content keeps the hit count stable.
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("expiry worker second run: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count FROM alerts WHERE fingerprint = $1`, fp).Scan(&count); err != nil {
		t.Fatalf("select count after second run: %v", err)
	}
	if count != 1 {
		t.Errorf("count after repeat run = %d, want 1 (unchanged content must not inflate the counter)", count)
	}

	// 3. The Alerter closes the alert when the certificate is no longer
	// expiring (renewed) and keeps a certificate that is still expiring.
	if _, err := db.ExecContext(ctx, `UPDATE certificate_versions SET not_after = now() + interval '90 days' WHERE id = $1`, certID); err != nil {
		t.Fatalf("renew certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, state, not_after)
		VALUES (gen_random_uuid(), $1, $2, $3, 'valid', now() + interval '5 days')`, certificateID, cnOther, "SN-"+cnOther); err != nil {
		t.Fatalf("seed second certificate: %v", err)
	}
	// Raise the still-expiring alert first, then verify the alerter keeps it
	// open while closing the renewed one.
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("expiry worker third run: %v", err)
	}
	fpOther := CertExpiringFingerprintPrefix + cnOther
	if err := db.QueryRowContext(ctx, `SELECT state FROM alerts WHERE fingerprint = $1`, fpOther).Scan(&state); err != nil {
		t.Fatalf("select still-expiring alert: %v", err)
	}
	if state != "open" {
		t.Fatalf("still-expiring alert state = %q, want open", state)
	}
	alerter := &Alerter{Store: st}
	if err := alerter.evaluate(ctx); err != nil {
		t.Fatalf("alerter evaluate: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT state FROM alerts WHERE fingerprint = $1`, fp).Scan(&state); err != nil {
		t.Fatalf("select renewed alert: %v", err)
	}
	if state != "resolved" {
		t.Errorf("renewed alert state = %q, want resolved", state)
	}
	var note string
	if err := db.QueryRowContext(ctx, `SELECT resolution_note FROM alerts WHERE fingerprint = $1`, fp).Scan(&note); err != nil {
		t.Fatalf("select resolution note: %v", err)
	}
	if note != "条件已消失，系统自动解决" {
		t.Errorf("resolution_note = %q", note)
	}
}
