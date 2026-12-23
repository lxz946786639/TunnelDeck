package pki

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealEasyRSA325SerialFallback simulates Easy-RSA 3.2.5 behavior where
// build-client-full does NOT print the serial in stdout. The adapter must
// fall back to reading the issued certificate with openssl.
func TestRealEasyRSA325SerialFallback(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}
	pkiDir := t.TempDir()
	issuedDir := filepath.Join(pkiDir, "issued")
	privateDir := filepath.Join(pkiDir, "private")
	if err := os.MkdirAll(issuedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(privateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cn := "fallback-test-certificate"
	certPath := filepath.Join(issuedDir, cn+".crt")
	keyPath := filepath.Join(privateDir, cn+".key")

	cfgPath := filepath.Join(pkiDir, "openssl.cnf")
	cfg := "[req]\ndistinguished_name = dn\n[dn]\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
		"-config", cfgPath, "-keyout", keyPath, "-out", certPath, "-days", "1", "-subj", "/CN="+cn)
	cmd.Env = append(os.Environ(), "OPENSSL_CONF="+cfgPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl req failed: %v\n%s", err, out)
	}

	output := "CertificateVersion created at:\n* " + certPath + "\n" + cn + " created\n"

	serial, fingerprint, ok := parseSerialFingerprint(output, cn, pkiDir)
	if !ok {
		t.Fatalf("expected fallback to extract serial/fingerprint, got ok=false")
	}
	if serial == "" {
		t.Errorf("expected non-empty serial")
	}
	if fingerprint == "" {
		t.Errorf("expected non-empty fingerprint")
	}
	out, err := exec.Command("openssl", "x509", "-in", certPath, "-noout", "-serial").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "serial="))
	if serial != want {
		t.Errorf("serial mismatch: got %q want %q", serial, want)
	}
	t.Logf("fallback serial=%s fingerprint=%s", serial, fingerprint)
}

// TestParseSerialFingerprintFromOutput verifies output-based parsing still works.
func TestParseSerialFingerprintFromOutput(t *testing.T) {
	output := "The certificate serial is: 4A3B2C1D\nSHA256 Fingerprint=AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99\nCommon Name is: dev1\n"
	serial, fingerprint, ok := parseSerialFingerprint(output, "dev1", "")
	if !ok || serial != "4A3B2C1D" || fingerprint != "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99" {
		t.Fatalf("unexpected parse result: ok=%v serial=%q fingerprint=%q", ok, serial, fingerprint)
	}
}
