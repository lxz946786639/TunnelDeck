package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"tunneldeck-openvpn/internal/agentprotocol"
	"tunneldeck-openvpn/internal/config"
)

func TestApplyServerConfigPreviewDoesNotWriteActiveConfig(t *testing.T) {
	control := t.TempDir()
	oldControlDir := controlDir
	controlDir = control
	t.Cleanup(func() { controlDir = oldControlDir })

	templatePath := filepath.Join(t.TempDir(), "server.conf")
	if err := os.WriteFile(templatePath, []byte("port 1194\nproto tcp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(serverConfigPayload{
		Values:  map[string]any{"port": 1194, "protocol": "udp"},
		Preview: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := (Server{Config: config.Config{ServerConfPath: templatePath}}).applyServerConfig(agentprotocol.Request{Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["status"] != "validated" {
		t.Fatalf("preview result = %#v", result)
	}
	if _, err := os.Stat(filepath.Join(control, "server.conf.active")); !os.IsNotExist(err) {
		t.Fatalf("preview wrote active config, stat error = %v", err)
	}
}

func TestApplyServerConfigWritesActiveConfig(t *testing.T) {
	control := t.TempDir()
	oldControlDir := controlDir
	controlDir = control
	t.Cleanup(func() { controlDir = oldControlDir })

	templatePath := filepath.Join(t.TempDir(), "server.conf")
	if err := os.WriteFile(templatePath, []byte("port 1194\nproto tcp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(serverConfigPayload{Values: map[string]any{"port": 1194, "protocol": "udp"}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := (Server{Config: config.Config{ServerConfPath: templatePath}}).applyServerConfig(agentprotocol.Request{Payload: payload}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(control, "server.conf.active"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "port 1194\nproto udp\n" {
		t.Fatalf("active config = %q", body)
	}
}
