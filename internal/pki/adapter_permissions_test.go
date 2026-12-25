package pki

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnsurePKIReappliesPermissionsAndLeavesTLSCryptAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file permissions are required")
	}

	pkiDir := t.TempDir()
	for _, name := range []string{
		"ca.crt",
		"private/ca.key",
		"private/client.key",
		"issued/server.crt",
		"private/server.key",
		"dh.pem",
		"crl.pem",
		"tls-crypt.key",
	} {
		path := filepath.Join(pkiDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	adapter := Adapter{Binary: filepath.Join(pkiDir, "unused-easyrsa"), PKIDir: pkiDir}
	if err := adapter.EnsurePKI(context.Background()); err != nil {
		t.Fatalf("EnsurePKI: %v", err)
	}

	for path, want := range map[string]os.FileMode{
		"ca.crt":             0o644,
		"private/ca.key":     0o600,
		"private/client.key": 0o600,
		"private/server.key": 0o640,
		"issued/server.crt":  0o644,
		"issued":             0o711,
		"private":            0o711,
		"tls-crypt.key":      0o600,
	} {
		info, err := os.Stat(filepath.Join(pkiDir, path))
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s permissions = %#o, want %#o", path, got, want)
		}
	}
	// The PKI root itself must stay traversable for the unprivileged OpenVPN
	// user (CRL hot reload stats crl.pem through it before every handshake).
	rootInfo, err := os.Stat(pkiDir)
	if err != nil {
		t.Fatalf("stat pki root: %v", err)
	}
	if got := rootInfo.Mode().Perm(); got != 0o711 {
		t.Errorf("pki root permissions = %#o, want %#o", got, 0o711)
	}
}

func TestEnsurePKIRejectsPartialNonEmptyDirectory(t *testing.T) {
	pkiDir := t.TempDir()
	marker := filepath.Join(pkiDir, "index.txt")
	if err := os.WriteFile(marker, []byte("existing PKI"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := (Adapter{Binary: filepath.Join(pkiDir, "unused-easyrsa"), PKIDir: pkiDir}).EnsurePKI(context.Background())
	if err == nil || !strings.Contains(err.Error(), "PKI is incomplete") {
		t.Fatalf("EnsurePKI error = %v, want incomplete-PKI error", err)
	}
	content, readErr := os.ReadFile(marker)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(content) != "existing PKI" {
		t.Fatalf("existing PKI data changed: %q", content)
	}
}
