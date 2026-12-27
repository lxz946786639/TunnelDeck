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
		// 部署模板默认开启客户端互访。
		"client_to_client": true,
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
	// Plain Parse carries the managed virtual address but not dev (which is
	// display-only network information).
	values, err = Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, ok := values["dev"]; ok {
		t.Error("Parse should not expose dev")
	}
	if values["server"] != "10.8.0.0/255.255.255.0" {
		t.Errorf("Parse server = %v, want 10.8.0.0/255.255.255.0", values["server"])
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
		{"client_to_client": "yes"},
		{"server": "10.9.0.5/24"},
		{"server": "10.9.0.0/255.0.255.0"},
		{"server": "10.9.0.0/32"},
		{"server": "10.9.0.0/8"},
		{"server": "not-a-subnet"},
		{"server": 42},
	}
	for _, values := range cases {
		if _, err := NormalizeValues(values); err == nil {
			t.Errorf("NormalizeValues(%v) unexpectedly succeeded", values)
		}
	}
}

func TestClientToClientFlagRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// 指令存在时解析为 true；缺席时键保持缺失（页面按默认开启展示）。
	path := filepath.Join(dir, "server.conf")
	if err := os.WriteFile(path, []byte("proto tcp\nport 1194\nclient-to-client\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if values["client_to_client"] != true {
		t.Errorf("client_to_client = %v, want true", values["client_to_client"])
	}
	if err := os.WriteFile(path, []byte("proto tcp\nport 1194\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err = Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, ok := values["client_to_client"]; ok {
		t.Errorf("absent client-to-client should stay absent, got %v", values["client_to_client"])
	}

	// 渲染：true 写入指令，false 移除指令（与 persist-key 同一模式）。
	rendered, err := RenderFile(path, map[string]any{"client_to_client": true})
	if err != nil {
		t.Fatalf("RenderFile(true): %v", err)
	}
	if !strings.Contains(string(rendered), "\nclient-to-client\n") {
		t.Errorf("rendered config missing client-to-client: %s", rendered)
	}
	if err := os.WriteFile(path, []byte("proto tcp\nport 1194\nclient-to-client\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered, err = RenderFile(path, map[string]any{"client_to_client": false})
	if err != nil {
		t.Fatalf("RenderFile(false): %v", err)
	}
	if strings.Contains(string(rendered), "client-to-client") {
		t.Errorf("disabled client-to-client was not removed: %s", rendered)
	}
}

func TestNormalizeServerAcceptsMaskAndCidr(t *testing.T) {
	cases := []struct {
		in           string
		network      string
		mask         string
		prefix       int
	}{
		{"10.9.0.0/255.255.255.0", "10.9.0.0", "255.255.255.0", 24},
		{" 10.9.0.0/24 ", "10.9.0.0", "255.255.255.0", 24},
		{"10.9.0.0/255.255.0.0", "10.9.0.0", "255.255.0.0", 16},
		{"172.16.5.8/255.255.255.248", "172.16.5.8", "255.255.255.248", 29},
		{"10.9.0.0/255.255.255.192", "10.9.0.0", "255.255.255.192", 26},
	}
	for _, tc := range cases {
		network, mask, prefix, err := NormalizeServer(tc.in)
		if err != nil {
			t.Errorf("NormalizeServer(%q): %v", tc.in, err)
			continue
		}
		if network != tc.network || mask != tc.mask || prefix != tc.prefix {
			t.Errorf("NormalizeServer(%q) = %q/%q/%d, want %q/%q/%d", tc.in, network, mask, prefix, tc.network, tc.mask, tc.prefix)
		}
	}
}

func TestSubnetCIDRPairs(t *testing.T) {
	cidr, server, err := SubnetCIDR("10.9.0.0/255.255.255.0")
	if err != nil {
		t.Fatal(err)
	}
	if cidr != "10.9.0.0/24" || server != "10.9.0.1" {
		t.Fatalf("got %q / %q, want 10.9.0.0/24 / 10.9.0.1", cidr, server)
	}
	cidr, server, err = SubnetCIDR("172.16.5.8/29")
	if err != nil {
		t.Fatal(err)
	}
	if cidr != "172.16.5.8/29" || server != "172.16.5.9" {
		t.Fatalf("got %q / %q, want 172.16.5.8/29 / 172.16.5.9", cidr, server)
	}
}

func TestNormalizeValuesServerCanonicalForm(t *testing.T) {
	normalized, err := NormalizeValues(map[string]any{"server": "10.9.0.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if normalized["server"] != "10.9.0.0/255.255.255.0" {
		t.Fatalf("server = %v, want 10.9.0.0/255.255.255.0", normalized["server"])
	}
}

func TestRenderFileReplacesServerDirective(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "# keep\nport 1194\nserver 10.8.0.0 255.255.255.0\nkeepalive 10 60\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered, err := RenderFile(path, map[string]any{"server": "10.9.0.0/255.255.255.0"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	if !strings.Contains(text, "server 10.9.0.0 255.255.255.0") {
		t.Errorf("rendered config missing new server directive: %s", text)
	}
	if strings.Contains(text, "10.8.0.0") {
		t.Errorf("old server directive survived: %s", text)
	}
}

func TestRenderFileAppendsServerWhenAbsent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")
	body := "# keep\nport 1194\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered, err := RenderFile(path, map[string]any{"server": "10.9.0.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rendered), "server 10.9.0.0 255.255.255.0") {
		t.Fatalf("server directive not appended: %s", rendered)
	}
}

func TestMaskFromServerConf(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf.active")
	body := "# comment\nport 1194\nserver 10.9.0.0 255.255.255.128\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mask, err := MaskFromServerConf(path)
	if err != nil {
		t.Fatal(err)
	}
	if mask != "255.255.255.128" {
		t.Fatalf("mask = %q, want 255.255.255.128", mask)
	}
	// Invalid masks and missing directives are errors, not silent defaults.
	bad := filepath.Join(dir, "bad.conf")
	if err := os.WriteFile(bad, []byte("server 10.9.0.0 255.0.255.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MaskFromServerConf(bad); err == nil {
		t.Fatal("expected error for non-contiguous mask")
	}
	empty := filepath.Join(dir, "empty.conf")
	if err := os.WriteFile(empty, []byte("port 1194\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MaskFromServerConf(empty); err == nil {
		t.Fatal("expected error when server directive is absent")
	}
}
