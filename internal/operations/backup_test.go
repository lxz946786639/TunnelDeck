package operations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tunneldeck-openvpn/internal/domain"
)

func TestValidateTypeCoversP0P1(t *testing.T) {
	for _, kind := range []string{
		"agent_health", "agent_status", "certificate_issue", "certificate_renew",
		"certificate_rotate", "certificate_revoke", "crl_publish", "ccd_write",
		"ccd_read", "session_disconnect", "certificate_policy_apply",
		"server_config_apply", "server_config_rollback", "network_apply",
		"server_restart", "backup_create", "certificate_delete",
		"user_delete", "user_disable",
	} {
		if err := ValidateType(kind); err != nil {
			t.Fatalf("expected %s to be valid, got %v", kind, err)
		}
	}
	if err := ValidateType("rm_rf"); err == nil {
		t.Fatal("expected unknown operation type to be rejected")
	}
	if err := ValidateType(""); err == nil {
		t.Fatal("expected empty operation type to be rejected")
	}
}

func TestBackupArchiveEncryptDecryptRoundtrip(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "backup.tar.gz")
	secret := filepath.Join(dir, "backup.tar.gz.enc")
	body := []byte("fake backup payload 0123456789")
	if err := os.WriteFile(plain, body, 0600); err != nil {
		t.Fatal(err)
	}
	digest, err := hashFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := encryptBackupArchive(plain, secret, digest); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	encrypted, err := os.ReadFile(secret)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encrypted), string(body)) {
		t.Fatal("encrypted archive leaks plaintext payload")
	}
	if !strings.HasPrefix(string(encrypted), backupEncryptedMarker) {
		t.Fatal("encrypted archive is missing its marker")
	}
	actual, err := encryptedBackupDigest(secret)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	if !strings.EqualFold(actual, digest) {
		t.Fatalf("digest mismatch: %s vs %s", actual, digest)
	}
	out := filepath.Join(dir, "restored.tar.gz")
	if err := decryptBackupFile(secret, out, digest); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	restored, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(body) {
		t.Fatal("roundtrip payload mismatch")
	}
}

func TestBackupDecryptRejectsCorruptedArchive(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "backup.tar.gz")
	secret := filepath.Join(dir, "backup.tar.gz.enc")
	if err := os.WriteFile(plain, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	digest, err := hashFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := encryptBackupArchive(plain, secret, digest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(secret)
	if err != nil {
		t.Fatal(err)
	}
	// Flip a byte inside the sealed payload region (after marker+salt+nonce).
	offset := len(backupEncryptedMarker) + 4 + 16 + 4 + 12 + 4
	if offset >= len(body) {
		t.Fatal("test envelope layout changed")
	}
	corrupted := append([]byte(nil), body...)
	corrupted[offset] ^= 0x01
	bad := filepath.Join(dir, "corrupted.enc")
	if err := os.WriteFile(bad, corrupted, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.tar.gz")
	if err := decryptBackupFile(bad, out, digest); err == nil {
		t.Fatal("expected corrupted archive to fail authentication")
	}
	if err := decryptBackupFile(secret, out, strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected digest mismatch to fail")
	}
}

func TestLifecycleExecutorRejectsInvalidInput(t *testing.T) {
	executor := &LifecycleExecutor{}
	cases := []struct {
		opType string
		input  string
	}{
		{"certificate_renew", `{"common_name":""}`},
		{"certificate_rotate", `{"old_common_name":"","new_common_name":""}`},
		{"certificate_revoke", `{"common_name":""}`},
		{"certificate_renew", `not-json`},
	}
	for _, tc := range cases {
		op := domain.Operation{Type: tc.opType}
		if _, err := executor.Execute(t.Context(), op, json.RawMessage(tc.input)); err == nil {
			t.Fatalf("expected %s with %s to fail", tc.opType, tc.input)
		}
	}
}

func TestSafeArchivePathRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"../etc/passwd", "/etc/passwd", "..", ".", "a/../../b"} {
		if _, err := safeArchivePath(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
	for _, good := range []string{"pki/ca.crt", "ccd/td-dev-1", "database.sql.gz"} {
		if _, err := safeArchivePath(good); err != nil {
			t.Fatalf("expected %q to be accepted: %v", good, err)
		}
	}
}
