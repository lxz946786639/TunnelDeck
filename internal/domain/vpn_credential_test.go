package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestVpnCredentialStateOfProjection(t *testing.T) {
	certificateID := uuid.New()
	locked := time.Now().UTC().Add(10 * time.Minute)
	last := time.Now().UTC().Add(-time.Hour)
	cred := CertificateVpnCredential{
		ID:             uuid.New(),
		CertificateID:       certificateID,
		Username:       "vpn-abc",
		PasswordHash:   "secret-hash-must-not-leak",
		Mode:           "password",
		Enabled:        true,
		MustReset:      true,
		FailedAttempts: 2,
		LockedUntil:    &locked,
		LastSuccessAt:  &last,
		CreatedAt:      time.Now().UTC().Add(-24 * time.Hour),
		UpdatedAt:      time.Now().UTC(),
	}
	state := cred.StateOf()
	if !state.Exists {
		t.Fatal("expected exists=true")
	}
	if state.CertificateID != certificateID {
		t.Fatalf("expected certificate %s, got %s", certificateID, state.CertificateID)
	}
	if state.Username != "vpn-abc" {
		t.Fatalf("expected username vpn-abc, got %s", state.Username)
	}
	if !state.Locked {
		t.Fatal("expected locked=true for future lock")
	}
	if !state.MustReset || !state.Enabled {
		t.Fatalf("expected must_reset+enabled, got %+v", state)
	}
	// The state projection must never expose the hash.
	if state.Username == cred.PasswordHash {
		t.Fatal("hash leaked into state")
	}
}

func TestVpnCredentialStateOfNotLockedInPast(t *testing.T) {
	past := time.Now().UTC().Add(-time.Minute)
	cred := CertificateVpnCredential{LockedUntil: &past}
	if cred.StateOf().Locked {
		t.Fatal("expected past lock to be not locked")
	}
}
