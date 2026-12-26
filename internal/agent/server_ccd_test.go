package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"tunneldeck-openvpn/internal/config"
)

func TestWriteCCDUsesSubnetNetmaskForFixedIP(t *testing.T) {
	dir := t.TempDir()
	// Hermetic control dir: no active server.conf, so the env netmask wins.
	control := t.TempDir()
	oldControl := controlDir
	controlDir = control
	t.Cleanup(func() { controlDir = oldControl })
	s := Server{Config: config.Config{CCDPath: dir, VPNTopology: "subnet", VPNNetmask: "255.255.255.0"}}
	result, err := s.writeCCD(context.Background(), ccdPayload{CommonName: "td-dev-1", Addresses: []string{"10.8.0.42"}})
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := result.(map[string]any)["content_sha256"].(string)
	if !ok || digest == "" {
		t.Fatal("missing content digest")
	}
	body, err := os.ReadFile(filepath.Join(dir, "td-dev-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); got != "ifconfig-push 10.8.0.42 255.255.255.0\n" {
		t.Fatalf("CCD = %q", got)
	}
}

func TestWriteCCDRejectsFixedIPForUnsupportedTopology(t *testing.T) {
	control := t.TempDir()
	oldControl := controlDir
	controlDir = control
	t.Cleanup(func() { controlDir = oldControl })
	s := Server{Config: config.Config{CCDPath: t.TempDir(), VPNTopology: "net30", VPNNetmask: "255.255.255.0"}}
	if _, err := s.writeCCD(context.Background(), ccdPayload{CommonName: "td-dev-1", Addresses: []string{"10.8.0.42"}}); err == nil {
		t.Fatal("expected fixed IP to be rejected for net30 topology")
	}
}

func TestWriteCCDPrefersActiveConfigNetmask(t *testing.T) {
	// 控制台改过虚拟网段后，active 配置是掩码的权威来源，
	// 部署期的 TUNNELDECK_VPN_NETMASK 环境变量只作兜底。
	control := t.TempDir()
	oldControl := controlDir
	controlDir = control
	t.Cleanup(func() { controlDir = oldControl })
	body := "port 1194\nserver 10.9.0.0 255.255.255.128\n"
	if err := os.WriteFile(filepath.Join(control, "server.conf.active"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := Server{Config: config.Config{CCDPath: dir, VPNTopology: "subnet", VPNNetmask: "255.255.255.0"}}
	if _, err := s.writeCCD(context.Background(), ccdPayload{CommonName: "td-dev-1", Addresses: []string{"10.9.0.42"}}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "td-dev-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(content); got != "ifconfig-push 10.9.0.42 255.255.255.128\n" {
		t.Fatalf("CCD = %q", got)
	}
}
