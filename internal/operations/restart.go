package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// ServiceRestartExecutor performs the fixed controlled OpenVPN restart. The
// agent accepts no command, path or container identifier; it restarts its own
// managed process and then the API reconciles management status.
type ServiceRestartExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*ServiceRestartExecutor)(nil)

func (e *ServiceRestartExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		ActorID *uuid.UUID `json:"actor_id,omitempty"`
		Reason  string     `json:"reason,omitempty"`
	}
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("invalid restart input: %w", err)
		}
	}
	result, err := e.Agent.RestartOpenVPN(ctx, op.RequestID)
	if err != nil {
		return nil, fmt.Errorf("controlled restart failed: %w", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for {
		status, statusErr := e.Agent.ReadStatus(ctx, op.RequestID+"-reconcile")
		if statusErr == nil {
			sessions := 0
			if snapshot, ok := status.(map[string]any); ok {
				if items, ok := snapshot["sessions"].([]any); ok {
					sessions = len(items)
				}
			}
			_ = e.Store.InsertAudit(ctx, in.ActorID, "server.restart_completed", "system", nil, op.RequestID, "orchestrator", "succeeded", map[string]any{"result": result, "sessions": sessions})
			return map[string]any{"restarted": true, "result": result, "reconciled": true, "sessions": sessions}, nil
		}
		lastErr = statusErr
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("restart completed but reconciliation failed: %w", lastErr)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
