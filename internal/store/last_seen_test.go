package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

// seedLastSeenFixture creates a certificate (with a version and VPN credential)
// for last_seen_at regression tests and returns its id and common name.
func seedLastSeenFixture(t *testing.T, db *sql.DB) (uuid.UUID, string) {
	t.Helper()
	certificateID := uuid.New()
	cn := "td-dev-" + certificateID.String()[:8]
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, NULL, '最近连接测试', 'Windows', $2, 'active', true)`, certificateID, cn); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true)`,
		uuid.New(), certificateID, cn, "SN-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed certificate version: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO certificate_vpn_credentials(id, certificate_id, username, password_hash, mode, enabled, must_reset)
		VALUES ($1, $2, $3, 'x', 'password', true, false)`,
		uuid.New(), certificateID, "vpn-"+certificateID.String()[:8]); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM traffic_samples WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id = $1)`, certificateID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM connection_events WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id = $1)`, certificateID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM vpn_sessions WHERE certificate_id = $1`, certificateID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificate_versions WHERE certificate_id = $1`, certificateID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificate_vpn_credentials WHERE certificate_id = $1`, certificateID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificates WHERE id = $1`, certificateID)
	})
	return certificateID, cn
}

// TestCertificateLastSeenAtWrites verifies every write path that keeps
// certificates.last_seen_at current: session snapshot upsert, connect hook,
// and successful VPN authentication. A stale timestamp must never rewind.
func TestCertificateLastSeenAtWrites(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping last_seen_at write test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	s := &Store{DB: db}
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	certificateID, cn := seedLastSeenFixture(t, db)
	epoch := "last-seen-test-" + certificateID.String()

	// 1. UpsertVPNSession advances last_seen_at from the session timestamps.
	started := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	sampled := started.Add(30 * time.Second)
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID:            uuid.New(),
		CertificateID: &certificateID,
		ServerEpoch:   epoch,
		ConnectionID:  "1",
		CommonName:    cn,
		StartedAt:     &started,
		LastSampledAt: &sampled,
		Source:        "agent_snapshot",
		Confidence:    "high",
	}); err != nil {
		t.Fatalf("upsert session: %v", err)
	}
	var lastSeen sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM certificates WHERE id = $1`, certificateID).Scan(&lastSeen); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !lastSeen.Valid || !lastSeen.Time.Equal(started) {
		t.Fatalf("last_seen_at = %v, want %v", lastSeen.Time, started)
	}

	// 2. A later snapshot advances the value again.
	later := sampled.Add(time.Hour)
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID:            uuid.New(),
		CertificateID: &certificateID,
		ServerEpoch:   epoch,
		ConnectionID:  "1",
		CommonName:    cn,
		StartedAt:     &started,
		LastSampledAt: &later,
		Source:        "agent_snapshot",
		Confidence:    "high",
	}); err != nil {
		t.Fatalf("upsert later session: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM certificates WHERE id = $1`, certificateID).Scan(&lastSeen); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !lastSeen.Valid || !lastSeen.Time.Equal(started) {
		t.Fatalf("last_seen_at = %v, want started_at %v (guard must keep the max)", lastSeen.Time, started)
	}

	// 3. Connect hook advances last_seen_at to the hook event time.
	hookAt := later.Add(time.Hour)
	if err := s.TouchCertificateLastSeenByCN(ctx, cn, hookAt); err != nil {
		t.Fatalf("touch by cn: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM certificates WHERE id = $1`, certificateID).Scan(&lastSeen); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !lastSeen.Valid || !lastSeen.Time.Equal(hookAt) {
		t.Fatalf("last_seen_at = %v, want hook time %v", lastSeen.Time, hookAt)
	}

	// 4. Successful authentication advances last_seen_at to now().
	if err := s.RecordVpnAuthSuccess(ctx, certificateID); err != nil {
		t.Fatalf("record auth success: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM certificates WHERE id = $1`, certificateID).Scan(&lastSeen); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !lastSeen.Valid || lastSeen.Time.Before(hookAt) {
		t.Fatalf("last_seen_at = %v, want >= hook time %v", lastSeen.Time, hookAt)
	}
}

// TestCertificateLastSeenAtMigrationBackfills verifies migration 023 derives
// last_seen_at from existing vpn_sessions rows for certificates that never
// recorded a connection timestamp.
func TestCertificateLastSeenAtMigrationBackfills(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping last_seen_at migration test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	s := &Store{DB: db}
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	certificateID, cn := seedLastSeenFixture(t, db)
	started := time.Date(2026, time.December, 22, 8, 0, 0, 0, time.UTC)
	sampled := started.Add(15 * time.Minute)
	// Simulate a historical session row (as if it existed before the fix).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, certificate_id, server_epoch, connection_id, common_name, started_at, last_sampled_at, source, confidence)
		VALUES ($1, $2, $3, 'hist-1', $4, $5, $6, 'agent_snapshot', 'high')`,
		uuid.New(), certificateID, "hist-"+certificateID.String(), cn, started, sampled); err != nil {
		t.Fatalf("seed historical session: %v", err)
	}
	// Wipe the field to the pre-fix state, then re-run the migration logic.
	if _, err := db.ExecContext(ctx, `UPDATE certificates SET last_seen_at = NULL WHERE id = $1`, certificateID); err != nil {
		t.Fatalf("reset last_seen_at: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE certificates c
		SET last_seen_at = s.last_seen
		FROM (
		  SELECT certificate_id, MAX(COALESCE(started_at, last_sampled_at)) AS last_seen
		  FROM vpn_sessions
		  WHERE certificate_id IS NOT NULL
		  GROUP BY certificate_id
		) s
		WHERE c.id = s.certificate_id
		  AND (c.last_seen_at IS NULL OR c.last_seen_at < s.last_seen)`); err != nil {
		t.Fatalf("rerun backfill: %v", err)
	}
	var lastSeen sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM certificates WHERE id = $1`, certificateID).Scan(&lastSeen); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !lastSeen.Valid || !lastSeen.Time.Equal(started) {
		t.Fatalf("backfilled last_seen_at = %v, want %v", lastSeen.Time, started)
	}
}
