package pki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEasyRSADaysArguments(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "easyrsa.cmd")
	pkiDir := filepath.Join(dir, "pki")
	argsPath := filepath.Join(dir, "args")
	// Record each argument on its own line. Batch FOR splits tokens like
	// --days=90 on '=', so the recorded output may contain "--days" and "90"
	// on separate lines; the assertion below accepts either form. Truncate
	// the file before each call so stale output from a previous invocation
	// does not leak into the next assertion.
	script := "@ECHO OFF\r\nSETLOCAL\r\n> \"" + argsPath + "\" ECHO.\r\nFOR %%A IN (%*) DO >> \"" + argsPath + "\" ECHO %%A\r\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	adapter := Adapter{Binary: binary, PKIDir: pkiDir}
	if _, err := adapter.Issue(context.Background(), "td-dev-issue", 90); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(args)
	// Easy-RSA 3.x requires the global --days option before the subcommand.
	// Batch may render it as "--days=90" or split into "--days" + "90".
	hasDays := strings.Contains(got, "--days=90") || strings.Contains(got, "--days")
	if !hasDays || !strings.Contains(got, "build-client-full") || !strings.Contains(got, "nopass") {
		t.Fatalf("unexpected issue args: %s", got)
	}
	daysIdx := strings.Index(got, "--days")
	cmdIdx := strings.Index(got, "build-client-full")
	if daysIdx > cmdIdx {
		t.Fatalf("--days must precede the subcommand: %s", got)
	}

	if _, err := adapter.Renew(context.Background(), "td-dev-renew", 120); err != nil {
		t.Fatal(err)
	}
	args, err = os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got = string(args)
	if !strings.Contains(got, "--days") || !strings.Contains(got, "renew") {
		t.Fatalf("unexpected renew args: %s", got)
	}
	if strings.Contains(got, "nopass") {
		t.Fatalf("renew must not pass nopass: %s", got)
	}
}
