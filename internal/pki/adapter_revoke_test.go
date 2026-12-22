package pki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevokeIsIdempotentWhenIndexAlreadyRevoked(t *testing.T) {
	dir := t.TempDir()
	index := strings.Join([]string{"R", "260101000000Z", "260101000000Z", "01", "unknown", "/CN=already-revoked"}, string(rune(9)))
	if err := os.WriteFile(filepath.Join(dir, "index.txt"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := (Adapter{Binary: filepath.Join(dir, "missing-easyrsa"), PKIDir: dir}).Revoke(context.Background(), "already-revoked")
	if err != nil {
		t.Fatalf("already-revoked certificate should be idempotent: %v", err)
	}
	if result.CommonName != "already-revoked" {
		t.Fatalf("common name=%q", result.CommonName)
	}
}

func TestCertificateIndexDoesNotTreatOlderRevocationAsCurrent(t *testing.T) {
	dir := t.TempDir()
	index := strings.Join([]string{
		strings.Join([]string{"R", "260101000000Z", "260101000000Z", "01", "unknown", "/CN=renewed-client"}, string(rune(9))),
		strings.Join([]string{"V", "270101000000Z", "", "02", "unknown", "/CN=renewed-client"}, string(rune(9))),
	}, string(rune(10)))
	if err := os.WriteFile(filepath.Join(dir, "index.txt"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	revoked, err := certificateRevokedInIndex(dir, "renewed-client")
	if err != nil {
		t.Fatal(err)
	}
	if revoked {
		t.Fatal("a valid renewed certificate must still be revoked")
	}
}
