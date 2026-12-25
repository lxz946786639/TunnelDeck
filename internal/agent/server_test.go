package agent

import (
	"encoding/json"
	"net"
	"testing"

	"tunneldeck-openvpn/internal/config"
)

func TestMaskLogLineRedactsSecrets(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		forbidden []string
		required  []string
	}{
		{
			name:      "password key value",
			input:     `2026-12-18 18:47:30 MANAGEMENT: CMD 'password secret=S3cr3tValue!'`,
			forbidden: []string{"S3cr3tValue!"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "bearer token",
			input:     `authorization: Bearer abcdefghijklmnop`,
			forbidden: []string{"abcdefghijklmnop"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "private key block",
			input:     "-----BEGIN OPENVPN PRIVATE KEY-----\nMIIBVgIBADANBgkqhki\n-----END OPENVPN PRIVATE KEY-----",
			forbidden: []string{"MIIBVgIBADANBgkqhki"},
			required:  []string{},
		},
		{
			name:      "CN and username",
			input:     `CN=td-dev-abcd1234 username=alice`,
			forbidden: []string{"td-dev-abcd1234", "alice"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "hook common_name json",
			input:     `{"event":"connected","common_name":"td-dev-zz99","remote_ip":"[REDACTED_IP]"}`,
			forbidden: []string{"td-dev-zz99"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "ip with port",
			input:     `MANAGEMENT: Client connected from [AF_INET]192.168.0.3:44616`,
			forbidden: []string{"192.168.0.3", "44616"},
			required:  []string{"[REDACTED_ADDRESS]"},
		},
		{
			name:      "bare ipv4",
			input:     `peer 10.8.0.6 connected`,
			forbidden: []string{"10.8.0.6"},
			required:  []string{"[REDACTED_IP]"},
		},
		{
			name:      "mac address",
			input:     `client aa:bb:cc:dd:ee:ff requested`,
			forbidden: []string{"aa:bb:cc:dd:ee:ff"},
			required:  []string{"[REDACTED_MAC]"},
		},
		{
			name:      "benign line untouched",
			input:     `2026-12-18 18:47:15 us=734420 MANAGEMENT: Client disconnected`,
			forbidden: []string{"[REDACTED"},
			required:  []string{"MANAGEMENT: Client disconnected"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			masked := maskLogLine(tc.input)
			for _, bad := range tc.forbidden {
				if contains(masked, bad) {
					t.Fatalf("masked line still contains %q: %s", bad, masked)
				}
			}
			for _, want := range tc.required {
				if !contains(masked, want) {
					t.Fatalf("masked line missing %q: %s", want, masked)
				}
			}
		})
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

func TestRunDiagnosticOpenVPNStatusReturnsEnvelope(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	// Simulate a minimal OpenVPN management interface.
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Wait for the client to send a command (e.g. "status 3\n").
		buf := make([]byte, 1024)
		_, _ = conn.Read(buf)
		// OpenVPN management protocol: lines end with CRLF. The client parser
		// strips \r and splits on commas/tabs. Use comma-separated format.
		_, _ = conn.Write([]byte("TITLE,OpenVPN 2.7.10\r\nEND\r\n"))
	}()

	addr := listener.Addr().String()
	s := Server{Config: config.Config{OpenVPNManagement: addr}}

	result, err := s.runDiagnostic(t.Context(), "openvpn_status")
	if err != nil {
		t.Fatalf("runDiagnostic(openvpn_status) error: %v", err)
	}

	// The result must be the standard diagnostic envelope.
	envelope, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("result is not a map: %T", result)
	}
	if envelope["check"] != "openvpn_status" {
		t.Fatalf("check = %v, want openvpn_status", envelope["check"])
	}
	if envelope["status"] != "ok" {
		t.Fatalf("status = %v, want ok", envelope["status"])
	}
	details, ok := envelope["details"].(map[string]any)
	if !ok {
		t.Fatalf("details is not a map: %T", envelope["details"])
	}
	if details["online"] != true {
		t.Fatalf("details.online = %v, want true", details["online"])
	}
	if details["version"] == "" || details["version"] == nil {
		t.Fatal("details.version is empty")
	}
	if _, ok := envelope["checked_at"]; !ok {
		t.Fatal("checked_at missing from envelope")
	}
}

func TestRunDiagnosticOpenVPNStatusFailureReturnsFailedEnvelope(t *testing.T) {
	// Use an address that will fail to connect.
	s := Server{Config: config.Config{OpenVPNManagement: "127.0.0.1:1"}}

	result, err := s.runDiagnostic(t.Context(), "openvpn_status")
	if err != nil {
		t.Fatalf("runDiagnostic(openvpn_status) error: %v", err)
	}

	envelope, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("result is not a map: %T", result)
	}
	if envelope["check"] != "openvpn_status" {
		t.Fatalf("check = %v, want openvpn_status", envelope["check"])
	}
	if envelope["status"] != "failed" {
		t.Fatalf("status = %v, want failed", envelope["status"])
	}
	details, ok := envelope["details"].(map[string]any)
	if !ok {
		t.Fatalf("details is not a map: %T", envelope["details"])
	}
	if details["error"] == nil || details["error"] == "" {
		t.Fatal("details.error is empty")
	}
	if _, ok := envelope["checked_at"]; !ok {
		t.Fatal("checked_at missing from envelope")
	}
}

func TestDiagnosticResultShape(t *testing.T) {
	result := diagnosticResult("test_check", "ok", map[string]any{"foo": "bar"})
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["check"] != "test_check" {
		t.Fatalf("check = %v", decoded["check"])
	}
	if decoded["status"] != "ok" {
		t.Fatalf("status = %v", decoded["status"])
	}
	details, ok := decoded["details"].(map[string]any)
	if !ok {
		t.Fatalf("details is not a map")
	}
	if details["foo"] != "bar" {
		t.Fatalf("details.foo = %v", details["foo"])
	}
	if _, ok := decoded["checked_at"]; !ok {
		t.Fatal("checked_at missing")
	}
}