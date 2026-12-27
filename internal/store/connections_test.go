package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

// seedCertFixture creates a certificate asset with one version and returns the
// asset id, version id, and common name. It mirrors seedLastSeenFixture but
// keeps the version id so upsert conflict tests can assert on it.
func seedCertFixture(t *testing.T, db *sql.DB, label string) (assetID, versionID uuid.UUID, cn string) {
	t.Helper()
	assetID = uuid.New()
	versionID = uuid.New()
	cn = "td-" + label + "-" + assetID.String()[:8]
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, NULL, $3, 'Windows', $2, 'active', true)`, assetID, cn, label); err != nil {
		t.Fatalf("seed certificate %s: %v", label, err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '365 days', now(), true)`,
		versionID, assetID, cn, "SN-"+assetID.String()[:8]); err != nil {
		t.Fatalf("seed certificate version %s: %v", label, err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM traffic_samples WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id = $1)`, assetID)
		_, _ = db.ExecContext(ctx, `DELETE FROM connection_events WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id = $1)`, assetID)
		_, _ = db.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE certificate_id = $1`, assetID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_versions WHERE certificate_id = $1`, assetID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_vpn_credentials WHERE certificate_id = $1`, assetID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, assetID)
	})
	return assetID, versionID, cn
}

func openStoreForTest(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping session certificate link test")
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
	return s, db
}

// TestUpsertVPNSessionFollowsCurrentCertificate verifies that when OpenVPN
// reuses a connection id after a restart, the upsert onto an existing
// (server_epoch, connection_id) row follows the freshly resolved certificate
// instead of keeping the stale occupant's link. A snapshot without a resolved
// certificate must not erase an existing link.
func TestUpsertVPNSessionFollowsCurrentCertificate(t *testing.T) {
	s, db := openStoreForTest(t)
	ctx := context.Background()
	assetA, versionA, cnA := seedCertFixture(t, db, "reuse-a")
	assetB, versionB, cnB := seedCertFixture(t, db, "reuse-b")
	epoch := "cid-reuse-test-" + uuid.NewString()[:8]
	started := time.Date(2026, time.December, 25, 1, 33, 0, 0, time.UTC)

	// First occupant of the key: certificate A.
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID:                   uuid.New(),
		CertificateID:        &assetA,
		CertificateVersionID: &versionA,
		ServerEpoch:          epoch,
		ConnectionID:         "0",
		CommonName:           cnA,
		StartedAt:            &started,
		LastSampledAt:        &started,
		Source:               "agent_snapshot",
		Confidence:           "high",
	}); err != nil {
		t.Fatalf("upsert first session: %v", err)
	}

	// Restart reuses connection id 0 for a different user's certificate B:
	// the upsert must re-point the row to B (owner, version, CN).
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID:                   uuid.New(),
		CertificateID:        &assetB,
		CertificateVersionID: &versionB,
		ServerEpoch:          epoch,
		ConnectionID:         "0",
		CommonName:           cnB,
		StartedAt:            &started,
		LastSampledAt:        &started,
		Source:               "agent_snapshot",
		Confidence:           "high",
	}); err != nil {
		t.Fatalf("upsert reused session: %v", err)
	}
	var gotAsset, gotVersion sql.NullString
	var gotCN string
	row := db.QueryRowContext(ctx, `
		SELECT certificate_id::text, certificate_version_id::text, common_name
		FROM vpn_sessions WHERE server_epoch = $1 AND connection_id = '0'`, epoch)
	if err := row.Scan(&gotAsset, &gotVersion, &gotCN); err != nil {
		t.Fatalf("read session: %v", err)
	}
	if gotAsset.String != assetB.String() || gotVersion.String != versionB.String() || gotCN != cnB {
		t.Fatalf("session now points at asset=%s version=%s cn=%s, want asset=%s version=%s cn=%s",
			gotAsset.String, gotVersion.String, gotCN, assetB, versionB, cnB)
	}

	// A snapshot without a resolved certificate keeps the existing link.
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID:            uuid.New(),
		ServerEpoch:   epoch,
		ConnectionID:  "0",
		CommonName:    cnB,
		LastSampledAt: &started,
		Source:        "agent_snapshot",
		Confidence:    "low",
	}); err != nil {
		t.Fatalf("upsert unresolved session: %v", err)
	}
	row = db.QueryRowContext(ctx, `
		SELECT certificate_id::text FROM vpn_sessions WHERE server_epoch = $1 AND connection_id = '0'`, epoch)
	if err := row.Scan(&gotAsset); err != nil {
		t.Fatalf("read session after unresolved upsert: %v", err)
	}
	if gotAsset.String != assetB.String() {
		t.Fatalf("unresolved upsert cleared certificate link: got %s, want %s", gotAsset.String, assetB)
	}
}

// TestSessionCertificateRelinkMigration verifies migration 032 re-resolves
// stale certificate links on historical session rows via their common_name.
func TestSessionCertificateRelinkMigration(t *testing.T) {
	s, db := openStoreForTest(t)
	ctx := context.Background()
	assetA, _, cnA := seedCertFixture(t, db, "relink-a")
	assetB, versionB, cnB := seedCertFixture(t, db, "relink-b")

	// Corrupt a session row the way the old upsert did: certificate link A,
	// but the common name belongs to certificate B.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name, started_at, last_sampled_at, source, confidence)
		VALUES ($1, $2, NULL, $3, 'relink-1', $4, now(), now(), 'agent_snapshot', 'high')`,
		uuid.New(), assetA, "relink-test-"+uuid.NewString()[:8], cnB); err != nil {
		t.Fatalf("seed corrupted session: %v", err)
	}
	// Re-run migration 032 after marking it unapplied.
	if _, err := db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 32`); err != nil {
		t.Fatalf("reset migration marker: %v", err)
	}
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	var gotAsset, gotVersion sql.NullString
	row := db.QueryRowContext(ctx, `
		SELECT certificate_id::text, certificate_version_id::text
		FROM vpn_sessions WHERE common_name = $1 AND connection_id = 'relink-1'`, cnB)
	if err := row.Scan(&gotAsset, &gotVersion); err != nil {
		t.Fatalf("read repaired session: %v", err)
	}
	if gotAsset.String != assetB.String() || gotVersion.String != versionB.String() {
		t.Fatalf("migration left asset=%s version=%s, want asset=%s version=%s",
			gotAsset.String, gotVersion.String, assetB, versionB)
	}
	// Sessions whose link already matches must be untouched (assetA row with
	// matching CN would be a no-op; here we only assert cnA row stayed intact).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name, started_at, last_sampled_at, source, confidence)
		VALUES ($1, $2, NULL, $3, 'relink-2', $4, now(), now(), 'agent_snapshot', 'high')`,
		uuid.New(), assetA, "relink-test-"+uuid.NewString()[:8], cnA); err != nil {
		t.Fatalf("seed matching session: %v", err)
	}
	// Re-run migration 032 once more: an already-consistent row must survive.
	if _, err := db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 32`); err != nil {
		t.Fatalf("reset migration marker: %v", err)
	}
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("re-migrate after consistent row: %v", err)
	}
	var asset sql.NullString
	row = db.QueryRowContext(ctx, `
		SELECT certificate_id::text FROM vpn_sessions WHERE connection_id = 'relink-2' AND common_name = $1`, cnA)
	if err := row.Scan(&asset); err != nil {
		t.Fatalf("read matching session: %v", err)
	}
	if asset.String != assetA.String() {
		t.Fatalf("matching session was modified: got %s, want %s", asset.String, assetA)
	}
}

// TestActiveSessionsOfExpiredCertificates verifies the expiry worker's match
// rule: a live session is targeted only when its certificate CN's newest
// version is expired. A renewed certificate (older expired version plus a
// newer valid version for the same CN) must never match, and ended sessions
// are ignored.
func TestActiveSessionsOfExpiredCertificates(t *testing.T) {
	s, db := openStoreForTest(t)
	ctx := context.Background()

	// Case 1: newest version expired + live session -> matched, then dropped
	// once the session record is ended.
	assetA, versionA, cnA := seedCertFixture(t, db, "expired-a")
	if _, err := db.ExecContext(ctx, `
		UPDATE certificate_versions SET state='expired', not_after=now() - interval '1 hour' WHERE id=$1`, versionA); err != nil {
		t.Fatalf("expire version: %v", err)
	}
	started := time.Now().UTC().Add(-30 * time.Minute)
	epochA := "expired-a-" + uuid.NewString()[:8]
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID: uuid.New(), CertificateID: &assetA, CertificateVersionID: &versionA,
		ServerEpoch: epochA, ConnectionID: "41", CommonName: cnA,
		StartedAt: &started, LastSampledAt: &started, Source: "agent_snapshot", Confidence: "high",
	}); err != nil {
		t.Fatalf("upsert session A: %v", err)
	}
	matched, err := s.ActiveSessionsOfExpiredCertificates(ctx)
	if err != nil {
		t.Fatalf("query expired sessions: %v", err)
	}
	if len(matched) != 1 || matched[0].ServerEpoch != epochA || matched[0].ConnectionID != "41" || matched[0].CommonName != cnA {
		t.Fatalf("expected exactly session A, got %+v", matched)
	}
	if err := s.EndVPNSession(ctx, epochA, "41", "certificate_expired"); err != nil {
		t.Fatalf("end session: %v", err)
	}
	matched, err = s.ActiveSessionsOfExpiredCertificates(ctx)
	if err != nil {
		t.Fatalf("query after end: %v", err)
	}
	for _, m := range matched {
		if m.ServerEpoch == epochA {
			t.Fatalf("ended session still matched: %+v", matched)
		}
	}

	// Case 2: renewed certificate (older superseded version, newest valid) +
	// live session -> never matched. The renewal flow marks the replaced
	// version 'superseded' (the partial unique index on live CNs excludes
	// superseded rows, so two versions may share one CN).
	assetB, versionB, cnB := seedCertFixture(t, db, "renewed-b")
	oldVersionID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready)
		VALUES ($1, $2, $3, $4, '', 'superseded', now() - interval '2 hours', now() - interval '1 hour', false)`,
		oldVersionID, assetB, cnB, "SN-OLD-"+assetB.String()[:8]); err != nil {
		t.Fatalf("seed old version: %v", err)
	}
	epochB := "renewed-b-" + uuid.NewString()[:8]
	if err := s.UpsertVPNSession(ctx, VPNSession{
		ID: uuid.New(), CertificateID: &assetB, CertificateVersionID: &versionB,
		ServerEpoch: epochB, ConnectionID: "42", CommonName: cnB,
		StartedAt: &started, LastSampledAt: &started, Source: "agent_snapshot", Confidence: "high",
	}); err != nil {
		t.Fatalf("upsert session B: %v", err)
	}
	matched, err = s.ActiveSessionsOfExpiredCertificates(ctx)
	if err != nil {
		t.Fatalf("query renewed: %v", err)
	}
	for _, m := range matched {
		if m.ServerEpoch == epochB {
			t.Fatalf("renewed certificate session must not match: %+v", matched)
		}
	}
}
