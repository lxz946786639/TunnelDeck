package pki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEasyRSAExpiryArguments(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "easyrsa.cmd")
	pkiDir := filepath.Join(dir, "pki")
	argsPath := filepath.Join(dir, "args")
	// Fake openssl recording its arguments so the adapter can read validity
	// without a real Easy-RSA installation on every host platform.
	openssl := filepath.Join(dir, "openssl.cmd")
	certsPath := filepath.Join(dir, "certs")
	script := "@ECHO OFF\r\nSETLOCAL\r\n> \"" + argsPath + "\" ECHO.\r\nFOR %%A IN (%*) DO >> \"" + argsPath + "\" ECHO %%A\r\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	opensslScript := "@ECHO OFF\r\nECHO notBefore=Dec 24 14:00:00 2026 GMT\r\nECHO notAfter=Dec 25 14:00:00 2026 GMT\r\n"
	if err := os.WriteFile(openssl, []byte(opensslScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(pkiDir, "issued"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkiDir, "issued", "td-temp-issue.crt"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkiDir, "issued", "td-temp-renew.crt"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = certsPath
	adapter := Adapter{Binary: binary, PKIDir: pkiDir}
	if _, err := adapter.Issue(context.Background(), "td-dev-issue", 90); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(args)
	if !strings.Contains(got, "--days") || !strings.Contains(got, "build-client-full") || !strings.Contains(got, "nopass") {
		t.Fatalf("unexpected issue args: %s", got)
	}

	target := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	if _, err := adapter.IssueUntil(context.Background(), "td-temp-issue", 1, target); err != nil {
		t.Fatal(err)
	}
	args, err = os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got = string(args)
	if !strings.Contains(got, "--enddate") || !strings.Contains(got, "261225140000Z") {
		t.Fatalf("exact expiry must pass --enddate, got: %s", got)
	}
	if strings.Contains(got, "--days") {
		t.Fatalf("exact expiry must not pass --days, got: %s", got)
	}

	if _, err := adapter.RenewUntil(context.Background(), "td-temp-renew", 1, target); err != nil {
		t.Fatal(err)
	}
	args, err = os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got = string(args)
	if !strings.Contains(got, "--enddate") || !strings.Contains(got, "renew") {
		t.Fatalf("renew exact expiry must pass --enddate, got: %s", got)
	}
	if strings.Contains(got, "nopass") {
		t.Fatalf("renew must not pass nopass: %s", got)
	}
}

func TestParseOpenSSLCertDate(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"2026-12-24T14:50:41Z", "2026-12-24T14:50:41Z"},
		{"2026-12-24 14:50:41Z", "2026-12-24T14:50:41Z"},
		{"2026-12-24 14:50:41+00:00", "2026-12-24T14:50:41Z"},
		{"Dec 24 14:50:41 2026 GMT", "2026-12-24T14:50:41Z"},
	}
	for _, tc := range cases {
		got, err := parseOpenSSLCertDate(tc.raw)
		if err != nil {
			t.Fatalf("parseOpenSSLCertDate(%q) failed: %v", tc.raw, err)
		}
		if got.UTC().Format(time.RFC3339) != tc.want {
			t.Fatalf("parseOpenSSLCertDate(%q) = %s, want %s", tc.raw, got.Format(time.RFC3339), tc.want)
		}
	}
	if _, err := parseOpenSSLCertDate("not-a-date"); err == nil {
		t.Fatal("invalid date must fail")
	}
}

func TestRenewClearsEasyRSAConflict(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls.txt")
	binary := filepath.Join(dir, "easyrsa.cmd")
	pkiDir := filepath.Join(dir, "pki")
	script := "@ECHO OFF\r\nSETLOCAL\r\n>> \"" + logPath + "\" ECHO %*\r\nIF \"%1\"==\"revoke-renewed\" EXIT /B 0\r\nIF \"%1\"==\"gen-crl\" EXIT /B 0\r\nIF \"%1\"==\"--enddate=261224200000Z\" IF \"%2\"==\"renew\" ECHO Cannot renew this certificate, a conflicting file exists: renewed/issued/td-temp-renew.crt& EXIT /B 1\r\nEXIT /B 0\r\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	openssl := filepath.Join(dir, "openssl.cmd")
	opensslScript := "@ECHO OFF\r\nECHO notBefore=Dec 24 14:00:00 2026 GMT\r\nECHO notAfter=Dec 24 20:00:00 2026 GMT\r\n"
	if err := os.WriteFile(openssl, []byte(opensslScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(pkiDir, "issued"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pkiDir, "renewed", "issued"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkiDir, "issued", "td-temp-renew.crt"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkiDir, "renewed", "issued", "td-temp-renew.crt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	adapter := Adapter{Binary: binary, PKIDir: pkiDir}
	target := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	if _, err := adapter.RenewUntil(context.Background(), "td-temp-renew", 1, target); err != nil {
		t.Fatalf("repeat renew must clear conflict and succeed: %v", err)
	}
	calls, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(calls)
	if !strings.Contains(got, "revoke-renewed td-temp-renew") || !strings.Contains(got, "gen-crl") {
		t.Fatalf("expected revoke-renewed and gen-crl, got: %s", got)
	}
	if !strings.Contains(got, "--enddate=261224200000Z renew td-temp-renew") {
		t.Fatalf("expected exact enddate on renew, got: %s", got)
	}
	if strings.Count(got, "revoke-renewed td-temp-renew") != 1 || strings.Count(got, "gen-crl") != 1 {
		t.Fatalf("expected revoke-renewed and gen-crl once before renew, got: %s", got)
	}
	// A pre-existing archive must also be cleared before renewal on retry.
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkiDir, "renewed", "issued", "td-temp-renew.crt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.RenewUntil(context.Background(), "td-temp-renew", 1, target); err != nil {
		t.Fatalf("repeat renew must clear conflict and succeed: %v", err)
	}
	calls, err = os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got = string(calls)
	if strings.Count(got, "revoke-renewed td-temp-renew") != 1 || strings.Count(got, "gen-crl") != 1 || strings.Count(got, "renew td-temp-renew") != 1 {
		t.Fatalf("expected proactive conflict cleanup before renew, got: %s", got)
	}
}

func TestRevokeAllRevokesCurrentAndArchivedCertificates(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls.txt")
	binary := filepath.Join(dir, "easyrsa.cmd")
	script := "@ECHO OFF\r\nSETLOCAL\r\n>> \"" + logPath + "\" ECHO %*\r\nEXIT /B 0\r\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	openssl := filepath.Join(dir, "openssl.cmd")
	opensslScript := "@ECHO OFF\r\nECHO serial=ABC123\r\nECHO SHA256 Fingerprint=AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99\r\n"
	if err := os.WriteFile(openssl, []byte(opensslScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	pkiDir := filepath.Join(dir, "pki")
	for _, rel := range []string{"issued", "renewed/issued", "expired/issued"} {
		if err := os.MkdirAll(filepath.Join(pkiDir, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkiDir, filepath.FromSlash(rel), "test-cn.crt"), []byte("test"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	adapter := Adapter{Binary: binary, PKIDir: pkiDir}
	if _, err := adapter.RevokeAll(context.Background(), "test-cn"); err != nil {
		t.Fatalf("RevokeAll failed: %v", err)
	}
	calls, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(calls)
	for _, want := range []string{"revoke test-cn", "revoke-renewed test-cn", "revoke-expired test-cn"} {
		if !strings.Contains(got, want) {
			t.Fatalf("RevokeAll missing %q in calls: %s", want, got)
		}
	}
	// Once Easy-RSA moves the archives away, a retry is a no-op.
	for _, rel := range []string{"issued", "renewed/issued", "expired/issued"} {
		_ = os.Remove(filepath.Join(pkiDir, filepath.FromSlash(rel), "test-cn.crt"))
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.RevokeAll(context.Background(), "test-cn"); err != nil {
		t.Fatalf("idempotent RevokeAll failed: %v", err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("RevokeAll should not invoke Easy-RSA when no cert file remains, stat err=%v", err)
	}
}
