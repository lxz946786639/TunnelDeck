package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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
	if _, err := s.FindVpnCredentialByDevice(context.Background(), id); err == nil {
		t.Fatal("expected database error without a database")
	} else if errors.Is(err, ErrVpnCredentialNotFound) {
		t.Fatal("database failure must not be reported as not-found")
	}
	if _, err := s.FindVpnCredentialByUsername(context.Background(), "vpn-x"); err == nil {
		t.Fatal("expected database error without a database")
	}
}

// TestGenerateVpnUsernameDeterministic verifies the username is a pure
// function of the device id and stays within the OpenVPN username length
// budget so it never collides with CN handling.
func TestGenerateVpnUsernameDeterministic(t *testing.T) {
	id := uuid.MustParse("2f1a9b3c-0000-4000-8000-000000000001")
	first := GenerateVpnUsername(id)
	second := GenerateVpnUsername(id)
	if first != second {
		t.Fatalf("expected deterministic username, got %q and %q", first, second)
	}
	if !strings.HasPrefix(first, "vpn-") {
		t.Fatalf("expected vpn- prefix, got %q", first)
	}
	if len(first) > 64 {
		t.Fatalf("username too long: %d", len(first))
	}
	other := GenerateVpnUsername(uuid.New())
	if other == first {
		t.Fatal("expected distinct usernames for distinct devices")
	}
}

// TestNewVpnUsernameUniqueness checks the random username generator produces
// distinct values.
func TestNewVpnUsernameUniqueness(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		name, err := NewVpnUsername()
		if err != nil {
			t.Fatalf("generate failed: %v", err)
		}
		if !strings.HasPrefix(name, "vpn-") {
			t.Fatalf("expected vpn- prefix, got %q", name)
		}
		if seen[name] {
			t.Fatalf("duplicate username: %q", name)
		}
		seen[name] = true
	}
}
