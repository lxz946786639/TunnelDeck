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
	s := Server{Config: config.Config{CCDPath: t.TempDir(), VPNTopology: "net30", VPNNetmask: "255.255.255.0"}}
	if _, err := s.writeCCD(context.Background(), ccdPayload{CommonName: "td-dev-1", Addresses: []string{"10.8.0.42"}}); err == nil {
		t.Fatal("expected fixed IP to be rejected for net30 topology")
	}
}
