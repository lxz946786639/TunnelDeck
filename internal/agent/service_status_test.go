package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadOpenVPNProcessInfoFromPIDFile(t *testing.T) {
	dir := t.TempDir()
	old := controlDir
	controlDir = dir
	t.Cleanup(func() { controlDir = old })

	pidPath := filepath.Join(dir, "openvpn.pid")
	if err := os.WriteFile(pidPath, []byte("4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Backdate the mtime so uptime is a positive duration.
	past := time.Now().Add(-90*time.Minute).UTC()
	if err := os.Chtimes(pidPath, past, past); err != nil {
		t.Fatal(err)
	}
	info, ok := (&Server{}).readOpenVPNProcessInfo()
	if !ok {
		t.Fatal("expected process info from pid file")
	}
	if info.PID != 4242 {
		t.Fatalf("pid = %d, want 4242", info.PID)
	}
	if !strings.HasPrefix(info.Uptime, "01:") {
		t.Fatalf("uptime = %q, want 01:30:00", info.Uptime)
	}
}

func TestReadOpenVPNProcessInfoMissingFile(t *testing.T) {
	dir := t.TempDir()
	old := controlDir
	controlDir = dir
	t.Cleanup(func() { controlDir = old })

	if _, ok := (&Server{}).readOpenVPNProcessInfo(); ok {
		t.Fatal("expected unavailable when pid file is missing")
	}
}

func TestFormatUptimeSeconds(t *testing.T) {
	cases := []struct {
		seconds int64
		want    string
	}{
		{0, "00:00:00"},
		{59, "00:00:59"},
		{3600, "01:00:00"},
		{9000, "02:30:00"},
		{86400 + 3725, "1天 01:02:05"},
	}
	for _, testCase := range cases {
		if got := formatUptimeSeconds(testCase.seconds); got != testCase.want {
			t.Fatalf("formatUptimeSeconds(%d) = %q, want %q", testCase.seconds, got, testCase.want)
		}
	}
}
