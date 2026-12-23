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

func TestCertificateStateInIndexUsesNewestCNEntry(t *testing.T) {
	dir := t.TempDir()
	index := strings.Join([]string{
		strings.Join([]string{"V", "270101000000Z", "", "01", "unknown", "/CN=rotated-client"}, string(rune(9))),
		strings.Join([]string{"R", "270101000000Z", "260101000000Z", "02", "unknown", "/CN=rotated-client"}, string(rune(9))),
		strings.Join([]string{"V", "280101000000Z", "", "03", "unknown", "/CN=rotated-client"}, string(rune(9))),
	}, string(rune(10)))
	if err := os.WriteFile(filepath.Join(dir, "index.txt"), []byte(index), 0o600); err != nil {
		t.Fatal(err)
	}
	state, found, err := certificateStateInIndex(dir, "rotated-client")
	if err != nil {
		t.Fatal(err)
	}
	if !found || state != "V" {
		t.Fatalf("state/found = %q/%v, want V/true", state, found)
	}
}

func TestRotateRejectsSameCommonName(t *testing.T) {
	dir := t.TempDir()
	adapter := Adapter{Binary: filepath.Join(dir, "unused-easyrsa"), PKIDir: dir}
	if _, err := adapter.Rotate(context.Background(), "same-cn", "same-cn", 30); err == nil {
		t.Fatal("Rotate should reject an unchanged common name")
	}
}
