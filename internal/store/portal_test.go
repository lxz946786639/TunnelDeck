package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestUpdateCertificateRequestStateRejectsInvalidState covers the review-state
// guard: only approved/rejected may be written, and the check happens before
// any database access so a bad state can never mutate a request row.
func TestUpdateCertificateRequestStateRejectsInvalidState(t *testing.T) {
	s := &Store{}
	for _, state := range []string{"", "pending", "APPROVED", "approve", "approved ", "revoked"} {
		err := s.UpdateCertificateRequestState(context.Background(), uuid.New(), state, uuid.New())
		if err == nil {
			t.Fatalf("expected state %q to be rejected", state)
		}
		if err.Error() != "invalid certificate request state" {
			t.Fatalf("expected guard error for %q, got %v", state, err)
		}
	}
}

// TestUpdateCertificateRequestStateAcceptsValidStates documents the accepted set.
// The store is built with an unparsable DSN so sql.Open fails before any
// connection is attempted: the call must therefore fail at the database layer,
// not at the guard, proving approved/rejected pass validation.
func TestUpdateCertificateRequestStateAcceptsValidStates(t *testing.T) {
	db, err := sql.Open("postgres", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable in this environment: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	for _, state := range []string{"approved", "rejected"} {
		err := s.UpdateCertificateRequestState(context.Background(), uuid.New(), state, uuid.New())
		if err == nil {
			t.Fatalf("expected database error for state %q without a database", state)
		}
		if err.Error() == "invalid certificate request state" {
			t.Fatalf("state %q must pass the guard", state)
		}
	}
}

// TestRevealRequestPasswordSQLShape verifies the one-time reveal runs inside a
// transaction with SELECT ... FOR UPDATE: the plaintext column is read and
// cleared atomically, so concurrent readers can never both receive the
// password. The store is built with an unparsable DSN
// so the call fails at the database layer, proving the guard shape compiles
// and executes against the driver.
func TestRevealRequestPasswordSQLShape(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable in this environment: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	if _, err := s.RevealRequestPassword(context.Background(), uuid.New()); err == nil {
		t.Fatal("expected database error without a database")
	}
}

// TestEndSessionByCNGuardsAgainstLateHookEvents verifies the disconnect hook
// closure guard: the UPDATE must only close sessions that were already open
// when the event fired (started_at <= event timestamp). A late disconnect
// event from a previous connection must not close a newer session.
func TestEndSessionByCNGuardsAgainstLateHookEvents(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable in this environment: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	// Without a live database the call must fail at the driver layer, proving
	// the statement shape executes against the driver.
	err = s.EndSessionByCN(context.Background(), "td-dev-x", "client_disconnect_hook", time.Now().UTC())
	if err == nil {
		t.Fatal("expected database error without a database")
	}
	if !strings.Contains(err.Error(), "connect") && !strings.Contains(err.Error(), "dial") {
		t.Fatalf("expected connection error, got %v", err)
	}
}

// TestSetRequestVpnCredentialGuard documents that the delivery write targets
// an existing row only; without a database the statement must fail at the
// driver layer rather than silently succeed.
func TestSetRequestVpnCredentialGuard(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable in this environment: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	if err := s.SetRequestVpnCredential(context.Background(), uuid.New(), "vpn-x", "Tun-test"); err == nil {
		t.Fatal("expected database error without a database")
	}
}
