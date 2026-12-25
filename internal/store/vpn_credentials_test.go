package store

import (
	"context"
	"database/sql"
	"errors"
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

// TestBuildVpnUsername covers the readable username rule: user certificates become
// "<login>-<certificateName>", standalone certificates stay "<certificateName>", and blank
// parts are trimmed.
func TestBuildVpnUsername(t *testing.T) {
	cases := []struct {
		name      string
		userLogin string
		want      string
	}{
		{name: "OMEN", userLogin: "linxiuzi", want: "linxiuzi-OMEN"},
		{name: "PC01", userLogin: "", want: "PC01"},
		{name: " OMEN ", userLogin: " linxiuzi ", want: "linxiuzi-OMEN"},
		{name: "PC01", userLogin: "  ", want: "PC01"},
	}
	for _, tc := range cases {
		if got := buildVpnUsername(tc.name, tc.userLogin); got != tc.want {
			t.Fatalf("buildVpnUsername(%q, %q) = %q, want %q", tc.name, tc.userLogin, got, tc.want)
		}
	}
}

func TestBuildVpnUsernameForCertificateType(t *testing.T) {
	if got := buildVpnUsernameForCertificate("temp", "test1-temp-Ab12Cd", "test1"); got != "test1-temp-Ab12Cd" {
		t.Fatalf("temporary certificate VPN username = %q, want test1-temp-Ab12Cd", got)
	}
	if got := buildVpnUsernameForCertificate("normal", "OMEN", "linxiuzi"); got != "linxiuzi-OMEN" {
		t.Fatalf("normal certificate VPN username = %q, want linxiuzi-OMEN", got)
	}
	if got := buildVpnUsernameForCertificate("normal", "PC01", ""); got != "PC01" {
		t.Fatalf("standalone certificate VPN username = %q, want PC01", got)
	}
}
