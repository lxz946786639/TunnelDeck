package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tunneldeck-openvpn/internal/agentprotocol"
)

var _ = strings.Contains

func TestReadHostProbeMissing(t *testing.T) {
	orig := controlDir
	controlDir = t.TempDir()
	t.Cleanup(func() { controlDir = orig })
	s := Server{}
	payload, err := s.Handle(t.Context(), agentprotocol.Request{Operation: "ReadHostProbe"})
	if err != nil {
		t.Fatalf("expected nil error for missing report, got %v", err)
	}
	report, ok := payload.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload, got %T", payload)
	}
	if exists, _ := report["exists"].(bool); exists {
		t.Fatal("expected exists=false")
	}
}

func TestReadHostProbeValid(t *testing.T) {
	orig := controlDir
	dir := t.TempDir()
	controlDir = dir
	t.Cleanup(func() { controlDir = orig })
	body := `{"routes":["172.16.30.0/24"],"dns":["192.168.65.7"],"collected_at":"2026-12-19T00:00:00Z","host_routes_sha256":"abc"}`
	if err := os.WriteFile(filepath.Join(dir, "netprobe.response"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Server{}
	payload, err := s.Handle(t.Context(), agentprotocol.Request{Operation: "ReadHostProbe"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	report, ok := payload.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload, got %T", payload)
	}
	if exists, _ := report["exists"].(bool); !exists {
		t.Fatal("expected exists=true")
	}
	routes, _ := report["routes"].([]any)
	if len(routes) != 1 || routes[0] != "172.16.30.0/24" {
		t.Fatalf("unexpected routes: %v", report["routes"])
	}
}

func TestReadHostProbeCorrupted(t *testing.T) {
	orig := controlDir
	dir := t.TempDir()
	controlDir = dir
	t.Cleanup(func() { controlDir = orig })
	if err := os.WriteFile(filepath.Join(dir, "netprobe.response"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Server{}
	_, err := s.Handle(t.Context(), agentprotocol.Request{Operation: "ReadHostProbe"})
	if err == nil {
		t.Fatal("expected error for corrupted report")
	}
	if !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReadHostProbeAllowedInProtocol(t *testing.T) {
	// The protocol gate must accept ReadHostProbe; an unknown operation is
	// rejected at the transport level, so exercise it through a real request
	// against the allowlist by checking the switch-list indirectly: the
	// Handle dispatch above must not report "not implemented".
	s := Server{}
	orig := controlDir
	controlDir = t.TempDir()
	t.Cleanup(func() { controlDir = orig })
	payload, err := s.Handle(t.Context(), agentprotocol.Request{Operation: "ReadHostProbe"})
	if err != nil {
		t.Fatalf("ReadHostProbe must be a dispatched operation: %v", err)
	}
	if _, ok := payload.(map[string]any); !ok {
		t.Fatalf("expected map payload, got %T", payload)
	}
}
