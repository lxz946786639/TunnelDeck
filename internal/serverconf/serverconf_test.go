package serverconf

import (
	"os"
	"path/filepath"
	"strings"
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
		"topology subnet\n" +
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
		"topology":     "subnet",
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

func TestParseRejectsUnsupportedTopology(t *testing.T) {
	for _, topology := range []string{"net30", "p2p"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "server.conf")
		if err := os.WriteFile(path, []byte("topology "+topology+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(path); err == nil {
			t.Errorf("Parse accepted unsupported topology %q", topology)
		}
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

func TestParseWithNetworkExtractsDevAndServer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "" +
		"port 1194\n" +
		"proto tcp\n" +
		"dev tun0\n" +
		"server 10.8.0.0 255.255.255.0\n" +
		"push \"dhcp-option DNS 1.1.1.1\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := ParseWithNetwork(path)
	if err != nil {
		t.Fatalf("ParseWithNetwork: %v", err)
	}
	if values["dev"] != "tun0" {
		t.Errorf("dev = %v, want tun0", values["dev"])
	}
	if values["server"] != "10.8.0.0/255.255.255.0" {
		t.Errorf("server = %v, want 10.8.0.0/255.255.255.0", values["server"])
	}
	// Plain Parse must not carry the network fields.
	values, err = Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, ok := values["dev"]; ok {
		t.Error("Parse should not expose dev")
	}
	if _, ok := values["server"]; ok {
		t.Error("Parse should not expose server")
	}
}

func TestParseRawReturnsVerbatimLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "# comment\nport 1194\n\nproto tcp\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := ParseRaw(path)
	if err != nil {
		t.Fatalf("ParseRaw: %v", err)
	}
	want := []string{"# comment", "port 1194", "", "proto tcp"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestParseRawMissingFile(t *testing.T) {
	if _, err := ParseRaw(filepath.Join(t.TempDir(), "nope.conf")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestRenderFileReplacesManagedDirectivesAndPreservesUnknowns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "# keep this comment\nproto tcp\nport 1194\nunknown foo\npersist-key\nduplicate-cn\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered, err := RenderFile(path, map[string]any{
		"protocol":     "udp",
		"port":         1194,
		"persist_key":  false,
		"duplicate_cn": false,
		"keepalive":    "10 60",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, want := range []string{"# keep this comment", "proto udp", "port 1194", "unknown foo", "keepalive 10 60"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered config missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "duplicate-cn") || strings.Contains(text, "persist-key") {
		t.Fatalf("disabled boolean directives were not removed: %s", text)
	}
}

func TestNormalizeValuesRejectsUnsupportedDeploymentSettings(t *testing.T) {
	cases := []map[string]any{
		{"protocol": "sctp"},
		{"topology": "invalid"},
		{"topology": "net30"},
		{"topology": "p2p"},
		{"port": 1195},
		{"duplicate_cn": true},
		{"keepalive": "0 60"},
	}
	for _, values := range cases {
		if _, err := NormalizeValues(values); err == nil {
			t.Errorf("NormalizeValues(%v) unexpectedly succeeded", values)
		}
	}
}
