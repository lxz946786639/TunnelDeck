package operations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// TestAgentExecutorSessionDisconnectRejectsMissingStore guards the
// session_disconnect path: the UI sends session_id and the executor resolves
// the OpenVPN CID from the persisted session row, so a nil store must fail
// before any agent RPC is attempted.
func TestAgentExecutorSessionDisconnectRejectsMissingStore(t *testing.T) {
	e := AgentExecutor{}
	_, err := e.Execute(context.Background(), domain.Operation{Type: "session_disconnect"}, json.RawMessage(`{"session_id":"`+uuid.NewString()+`"}`))
	if err == nil || !strings.Contains(err.Error(), "store") {
		t.Fatalf("expected store-required error, got %v", err)
	}
}

// TestAgentExecutorSessionDisconnectRejectsInvalidInput verifies that the
// executor no longer reads the legacy "cid" payload field: a missing or
// invalid session_id fails with a clear error instead of "cid is required".
func TestAgentExecutorSessionDisconnectRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"missing", `{}`, "session_id is required"},
		{"empty", `{"session_id":""}`, "session_id is required"},
		{"invalid", `{"session_id":"not-a-uuid"}`, "session_id is invalid"},
		{"legacy-cid", `{"cid":5}`, "session_id is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := AgentExecutor{Store: &store.Store{}}
			_, err := e.Execute(context.Background(), domain.Operation{Type: "session_disconnect"}, json.RawMessage(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("input %s: expected %q, got %v", tc.input, tc.want, err)
			}
		})
	}
}
