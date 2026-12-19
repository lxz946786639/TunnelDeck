package auth

import (
	"strings"
	"testing"
)

func TestGenerateVpnPasswordShape(t *testing.T) {
	password, err := GenerateVpnPassword()
	if err != nil {
		t.Fatalf("generate failed: %v", err)
	}
	if !strings.HasPrefix(password, "Tun-") {
		t.Fatalf("expected Tun- prefix, got %q", password)
	}
	if len(password) != len("Tun-")+12 {
		t.Fatalf("expected 16 chars total, got %d: %q", len(password), password)
	}
	// Unambiguous alphabet only.
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for _, r := range password[4:] {
		if !strings.ContainsRune(alphabet, r) {
			t.Fatalf("character %q outside alphabet", r)
		}
	}
}

func TestGenerateVpnPasswordUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		password, err := GenerateVpnPassword()
		if err != nil {
			t.Fatalf("generate failed: %v", err)
		}
		if seen[password] {
			t.Fatalf("duplicate password generated: %q", password)
		}
		seen[password] = true
	}
}

func TestHashVerifyRoundTrip(t *testing.T) {
	svc := &Service{}
	password, err := GenerateVpnPassword()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := svc.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.VerifyPassword(hash, password) {
		t.Fatal("expected verification to succeed")
	}
	if svc.VerifyPassword(hash, password+"x") {
		t.Fatal("expected wrong password to fail")
	}
}
