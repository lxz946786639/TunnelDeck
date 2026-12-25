package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

type AgentExecutor struct {
	Agent agentclient.Client
	Store *store.Store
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
		return e.disconnectSession(ctx, op, payload)
	default:
		return nil, errors.New("unsupported operation type")
	}
}

// disconnectSession terminates one OpenVPN session by its database row. The
// UI sends session_id; the connection_id column holds the OpenVPN management
// CID, so it is parsed from the persisted session record instead of trusting
// the request payload.
func (e *AgentExecutor) disconnectSession(ctx context.Context, op domain.Operation, payload map[string]any) (any, error) {
	if e.Store == nil {
		return nil, errors.New("session disconnect requires a store")
	}
	var sessionID uuid.UUID
	rawSessionID, _ := payload["session_id"].(string)
	if strings.TrimSpace(rawSessionID) == "" {
		return nil, errors.New("session_id is required")
	}
	parsedSessionID, err := uuid.Parse(rawSessionID)
	if err != nil {
		return nil, errors.New("session_id is invalid")
	}
	sessionID = parsedSessionID
	session, err := e.Store.FindVPNSessionByID(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session not found: %w", err)
	}
	cid, err := strconv.Atoi(strings.TrimSpace(session.ConnectionID))
	if err != nil || cid <= 0 {
		return nil, fmt.Errorf("session connection id %q is not a valid CID", session.ConnectionID)
	}
	// The agent disconnect is authoritative; the local row is only closed
	// after the agent accepted the request, so a failed disconnect keeps the
	// session visible for retry.
	result, err := e.Agent.DisconnectSession(ctx, op.RequestID, cid)
	if err != nil {
		return nil, err
	}
	if err := e.Store.EndVPNSession(ctx, session.ServerEpoch, session.ConnectionID, "admin_disconnect"); err != nil {
		return nil, err
	}
	return map[string]any{"session_id": sessionID, "cid": cid, "agent": result}, nil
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
