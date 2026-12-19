package serverconf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseRealServerConf(t *testing.T) {
	// Use the actual deployed server.conf to verify the field mapping matches
	// what the service configuration page expects.
	path := filepath.Join("..", "..", "deploy", "conf", "server.conf")
	values, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse(%s): %v", path, err)
	}
	want := map[string]any{
		"protocol":     "tcp",
		"port":         1194,
		"cipher":       "AES-256-GCM",
		"topology":     "subnet",
		"persist_key":  true,
		"log":          "level3",
		"status":       "3",
		"duplicate_cn": false,
	}
	for key, expected := range want {
		if got := values[key]; got != expected {
			t.Errorf("values[%q] = %v (%T), want %v (%T)", key, got, got, expected, expected)
		}
	}
	// max-clients is absent from the deployed file, so it must not be present.
	if _, ok := values["max_clients"]; ok {
		t.Errorf("max_clients should be absent when not configured, got %v", values["max_clients"])
	}
	// keepalive is part of the recommended default template.
	if got := values["keepalive"]; got != "10 60" {
		t.Errorf("keepalive = %v, want \"10 60\"", got)
	}
}

func TestParseMinimal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "" +
		"# comment line\n" +
		"\n" +
		"proto udp\n" +
		"port 11940\n" +
		"cipher AES-256-GCM\n" +
		"topology net30\n" +
		"keepalive 10 60\n" +
		"max-clients 64\n" +
		"verb 5\n" +
		"duplicate-cn\n" +
		"status /var/log/openvpn/openvpn-status.log 5\n" +
		"status-version 1\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := map[string]any{
		"protocol":     "udp",
		"port":         11940,
		"cipher":       "AES-256-GCM",
		"topology":     "net30",
		"keepalive":    "10 60",
		"max_clients":  64,
		"log":          "level5",
		"status":       "1",
		"persist_key":  false,
		"duplicate_cn": true,
	}
	for key, expected := range want {
		if got := values[key]; got != expected {
			t.Errorf("values[%q] = %v, want %v", key, got, expected)
		}
	}
}

func TestParseVerbMapping(t *testing.T) {
	cases := map[string]string{
		"verb 0": "level0",
		"verb 1": "level3",
		"verb 3": "level3",
		"verb 4": "level3",
		"verb 5": "level5",
		"verb 9": "level5",
	}
	for line, want := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "server.conf")
		if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		values, err := Parse(path)
		if err != nil {
			t.Fatalf("Parse(%q): %v", line, err)
		}
		if got := values["log"]; got != want {
			t.Errorf("%q -> log = %v, want %v", line, got, want)
		}
	}
}

func TestParseMissingFile(t *testing.T) {
	if _, err := Parse(filepath.Join(t.TempDir(), "nope.conf")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestParseIgnoresUnknownAndCommented(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "" +
		"# proto tcp\n" +
		"; port 1194\n" +
		"proto tcp\n" +
		"some-unknown-directive value\n" +
		"push \"route 10.0.0.0 255.255.255.0\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if values["protocol"] != "tcp" {
		t.Errorf("protocol = %v, want tcp", values["protocol"])
	}
	if _, ok := values["port"]; ok {
		t.Errorf("commented port should be ignored, got %v", values["port"])
	}
	if _, ok := values["push"]; ok {
		t.Errorf("unknown directive push should be ignored")
	}
}
