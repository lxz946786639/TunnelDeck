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
	script := "@ECHO OFF\r\nSETLOCAL ENABLEDELAYEDEXPANSION\r\nSET ARGS=\r\nFOR %%A IN (%*) DO SET \"ARGS=!ARGS! %%A\"\r\n> \"" + argsPath + "\" ECHO !ARGS!\r\n"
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
	if !strings.Contains(got, "--days 90") || !strings.Contains(got, "build-client-full") || !strings.Contains(got, "nopass") {
		t.Fatalf("unexpected issue args: %s", got)
	}

	if _, err := adapter.Renew(context.Background(), "td-dev-renew", 120); err != nil {
		t.Fatal(err)
	}
	args, err = os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got = string(args)
	if !strings.Contains(got, "--days 120") || !strings.Contains(got, "renew") {
		t.Fatalf("unexpected renew args: %s", got)
	}
	if strings.Contains(got, "nopass") {
		t.Fatalf("renew must not pass nopass: %s", got)
	}
}
