package operations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

func TestLifecycleExecuteValidatesConfigBeforeExternalCalls(t *testing.T) {
	cases := []struct {
		op    string
		input string
	}{
		{"certificate_renew", `{"common_name":"td-dev-a","validity_days":3651}`},
		{"certificate_rotate", `{"old_common_name":"td-dev-a","new_common_name":"td-dev-b","vpn_credential_mode":"bogus"}`},
		{"certificate_rotate", `{"old_common_name":"td-dev-a","new_common_name":"td-dev-b","vpn_credential_mode":"manual","vpn_password_hash":"plain"}`},
	}
	for _, tc := range cases {
		e := &LifecycleExecutor{}
		_, err := e.Execute(context.Background(), domain.Operation{ID: uuid.New(), Type: tc.op}, json.RawMessage(tc.input))
		if err == nil {
			t.Fatalf("expected %s input %s to fail", tc.op, tc.input)
		}
	}
}

func TestLifecycleExecuteRejectsUnknownOperation(t *testing.T) {
	e := &LifecycleExecutor{}
	_, err := e.Execute(context.Background(), domain.Operation{Type: "certificate_unknown"}, nil)
	if err == nil || err.Error() != "unsupported lifecycle operation: certificate_unknown" {
		t.Fatalf("expected unsupported lifecycle operation error, got %v", err)
	}
}
func TestLifecycleCredentialHashSerializationHasNoPlaintext(t *testing.T) {
	const secret = "ManualSecret123"
	input := lifecycleInput{
		CommonName:        "td-dev-old",
		OldCommonName:     "td-dev-old",
		NewCommonName:     "td-dev-new",
		VpnCredentialMode: "manual",
		VpnPasswordHash:   "$argon2id$v=19$test",
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatalf("lifecycle input leaked manual password: %s", encoded)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["vpn_password"]; ok {
		t.Fatalf("lifecycle input contains plaintext password field: %s", encoded)
	}
}

func TestLifecycleDeleteDeviceRequiresDeviceID(t *testing.T) {
	e := &LifecycleExecutor{}
	_, err := e.Execute(context.Background(), domain.Operation{ID: uuid.New(), Type: "device_delete"}, json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "device_id is required") {
		t.Fatalf("expected device_id validation error, got %v", err)
	}
}

func TestLifecycleDeleteUserRequiresUserID(t *testing.T) {
	e := &LifecycleExecutor{}
	_, err := e.Execute(context.Background(), domain.Operation{ID: uuid.New(), Type: "user_delete"}, json.RawMessage("{}"))
	if err == nil || !strings.Contains(err.Error(), "user_id is required") {
		t.Fatalf("expected user_id validation error, got %v", err)
	}
}
