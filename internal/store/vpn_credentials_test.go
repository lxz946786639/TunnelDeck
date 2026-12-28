package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

// TestVpnCredentialNotFoundGuards covers the sentinel errors returned when a
// credential row is missing. The store is built with an unparsable DSN so the
// lookup fails at the database layer; the guard must not swallow that error
// into ErrVpnCredentialNotFound.
func TestVpnCredentialLookupFailsWithoutDatabase(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable in this environment: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	id := uuid.New()
	if _, err := s.FindVpnCredentialByCertificateAsset(context.Background(), id); err == nil {
		t.Fatal("expected database error without a database")
	} else if errors.Is(err, ErrVpnCredentialNotFound) {
		t.Fatal("database failure must not be reported as not-found")
	}
	if _, err := s.FindVpnCredentialByUsername(context.Background(), "vpn-x"); err == nil {
		t.Fatal("expected database error without a database")
	}
}

func TestBuildVpnUsernameForCertificateType(t *testing.T) {
	if got := buildVpnUsernameForCertificate("temp", "test1-temp-Ab12Cd", "test1"); got != "test1-temp-Ab12Cd" {
		t.Fatalf("temporary certificate VPN username = %q, want test1-temp-Ab12Cd", got)
	}
	if got := buildVpnUsernameForCertificate("normal", "OMEN", "linxiuzi"); got != "linxiuzi" {
		t.Fatalf("user certificate VPN username = %q, want linxiuzi", got)
	}
	if got := buildVpnUsernameForCertificate("normal", " OMEN ", " linxiuzi "); got != "linxiuzi" {
		t.Fatalf("user certificate VPN username = %q, want trimmed linxiuzi", got)
	}
	if got := buildVpnUsernameForCertificate("normal", "OMEN", "  "); got != "OMEN" {
		t.Fatalf("blank login must fall back to the certificate name, got %q", got)
	}
	if got := buildVpnUsernameForCertificate("normal", "PC01", ""); got != "PC01" {
		t.Fatalf("standalone certificate VPN username = %q, want PC01", got)
	}
}

// TestVpnUsernameForCertificateAssetRule covers the derivation against a real
// database: user-applied certificates use the bare owner login, a second
// certificate of the same user falls back to "<login>-<uuid prefix>",
// standalone certificates keep the certificate name and temp certificates
// keep their name as-is.
func TestVpnUsernameForCertificateAssetRule(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}

	userID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '用户名规则测试', 'x', 'user', 'long', 'active')
		ON CONFLICT (id) DO NOTHING`, userID, "username-rule-user"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	standaloneID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, NULL, '独立证书', 'other', $2, 'active', true)`,
		standaloneID, "td-dev-"+standaloneID.String()[:8]); err != nil {
		t.Fatalf("seed standalone certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(),
			"DELETE FROM certificate_vpn_credentials WHERE certificate_id IN (SELECT id FROM certificates WHERE user_id = $1 OR id = $2)",
			userID, standaloneID)
		_, _ = st.DB.ExecContext(context.Background(),
			"DELETE FROM certificates WHERE user_id = $1 OR id = $2", userID, standaloneID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id = $1", userID)
	})

	seedCert := func(name, certType string) uuid.UUID {
		id := uuid.New()
		if _, err := st.DB.ExecContext(ctx, `
			INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready, certificate_type)
			VALUES ($1, $2, $3, 'other', $4, 'active', true, $5)`,
			id, userID, name, "td-dev-"+id.String()[:8], certType); err != nil {
			t.Fatalf("seed certificate %q: %v", name, err)
		}
		return id
	}

	firstID := seedCert("第一张", "normal")
	got, err := st.VpnUsernameForCertificateAsset(ctx, firstID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "username-rule-user" {
		t.Fatalf("first user certificate username = %q, want username-rule-user", got)
	}
	// A credential row holding the bare login makes the second certificate of
	// the same user fall back to "<login>-<uuid prefix>".
	if _, err := st.UpsertVpnCredential(ctx, firstID, got, "", "password"); err != nil {
		t.Fatalf("seed first credential: %v", err)
	}
	secondID := seedCert("第二张", "normal")
	got, err = st.VpnUsernameForCertificateAsset(ctx, secondID)
	if err != nil {
		t.Fatal(err)
	}
	wantSuffix := "username-rule-user-" + secondID.String()[:8]
	if got != wantSuffix {
		t.Fatalf("second user certificate username = %q, want %q", got, wantSuffix)
	}
	// The first certificate keeps the bare login (it owns the base name).
	got, err = st.VpnUsernameForCertificateAsset(ctx, firstID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "username-rule-user" {
		t.Fatalf("first user certificate username = %q, want username-rule-user", got)
	}

	got, err = st.VpnUsernameForCertificateAsset(ctx, standaloneID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "独立证书" {
		t.Fatalf("standalone certificate username = %q, want 独立证书", got)
	}

	tempID := seedCert("username-rule-user-temp-Ab12Cd", "temp")
	got, err = st.VpnUsernameForCertificateAsset(ctx, tempID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "username-rule-user-temp-Ab12Cd" {
		t.Fatalf("temp certificate username = %q, want the certificate name as-is", got)
	}
}
