package operations

import (
	"context"
	"encoding/json"
	"errors"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/domain"
)

type AgentExecutor struct {
	Agent agentclient.Client
}

func (e AgentExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var payload map[string]any
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &payload); err != nil {
			return nil, errors.New("operation input is invalid")
		}
	}
	if payload == nil {
		payload = map[string]any{}
	}
	switch op.Type {
	case "agent_health":
		return e.Agent.ReadHealth(ctx, op.RequestID)
	case "agent_status":
		return e.Agent.ReadStatus(ctx, op.RequestID)
	case "certificate_issue":
		return e.Agent.IssueCertificate(ctx, op.RequestID, stringValue(payload, "common_name"), intValue(payload, "validity_days"))
	case "certificate_renew":
		return e.Agent.RenewCertificate(ctx, op.RequestID, stringValue(payload, "common_name"), intValue(payload, "validity_days"))
	case "certificate_rotate":
		return e.Agent.RotateCertificate(ctx, op.RequestID, stringValue(payload, "old_common_name"), stringValue(payload, "common_name"), intValue(payload, "validity_days"))
	case "certificate_revoke":
		return e.Agent.RevokeCertificate(ctx, op.RequestID, stringValue(payload, "common_name"))
	case "crl_publish":
		return e.Agent.GenerateAndPublishCRL(ctx, op.RequestID)
	case "ccd_write":
		return e.Agent.WriteCCD(ctx, op.RequestID, payload)
	case "ccd_read":
		return e.Agent.ReadCCD(ctx, op.RequestID, stringValue(payload, "common_name"))
	case "session_disconnect":
		cid, ok := payload["cid"].(float64)
		if !ok || cid < 0 || cid != float64(int(cid)) {
			return nil, errors.New("cid is required")
		}
		return e.Agent.DisconnectSession(ctx, op.RequestID, int(cid))
	default:
		return nil, errors.New("unsupported operation type")
	}
}

func intValue(payload map[string]any, key string) int {
	switch value := payload[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	default:
		return 0
	}
}

func stringValue(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return value
}
