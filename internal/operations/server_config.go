package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// ServerConfigApplyExecutor applies a server config revision by writing the
// structured values through the agent's ApplyServerConfig RPC and marking the
// revision applied. The agent validates and reports; no raw file content or
// shell command is sent.
type ServerConfigApplyExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*ServerConfigApplyExecutor)(nil)

// Execute applies the server config revision referenced by revision_id.
func (e *ServerConfigApplyExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		RevisionID string  `json:"revision_id"`
		ActorID    *string `json:"actor_id,omitempty"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid server config apply input: %w", err)
	}
	revisionID, err := uuid.Parse(in.RevisionID)
	if err != nil {
		return nil, errors.New("revision_id is invalid")
	}
	revision, err := e.Store.FindServerConfigRevision(ctx, revisionID)
	if err != nil {
		return nil, fmt.Errorf("server config revision not found: %w", err)
	}
	if revision.State == "applied" {
		return map[string]any{"revision_id": revisionID, "applied": true, "replayed": true}, nil
	}
	values := normalizeValues(revision.Values)
	payload := map[string]any{"values": values}
	if _, err := e.Agent.ApplyServerConfig(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("server config apply failed: %w", err)
	}
	if err := e.Store.MarkServerConfigApplied(ctx, revisionID); err != nil {
		return nil, fmt.Errorf("mark server config applied failed: %w", err)
	}
	return map[string]any{"revision_id": revisionID, "version": revision.Version, "applied": true}, nil
}

// ServerConfigRollbackExecutor rolls back the server config by re-applying the
// previous revision through the same agent RPC.
type ServerConfigRollbackExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*ServerConfigRollbackExecutor)(nil)

// Execute rolls the server config back to the previous revision.
func (e *ServerConfigRollbackExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		ActorID *string `json:"actor_id,omitempty"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid server config rollback input: %w", err)
	}
	previous, err := e.Store.LatestServerConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("no applied server config revision to roll back: %w", err)
	}
	values := normalizeValues(previous.Values)
	payload := map[string]any{"values": values, "rollback": true}
	if _, err := e.Agent.ApplyServerConfig(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("server config rollback failed: %w", err)
	}
	if previous.PreviousID != nil {
		if err := e.Store.MarkServerConfigRolledBack(ctx, *previous.PreviousID); err != nil {
			return nil, fmt.Errorf("mark server config rolled back failed: %w", err)
		}
	}
	return map[string]any{"rolled_back": true, "revision_id": previous.ID, "version": previous.Version}, nil
}

// NetworkApplyExecutor pushes the global network defaults to selected devices
// by writing their CCD through the agent and marking the defaults as the
// network config revision in force.
type NetworkApplyExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*NetworkApplyExecutor)(nil)

// Execute applies the global network defaults to the given devices.
func (e *NetworkApplyExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		DeviceIDs []string `json:"device_ids"`
		ActorID   *string  `json:"actor_id,omitempty"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid network apply input: %w", err)
	}
	defaults, err := e.Store.LatestNetworkDefaults(ctx)
	if err != nil {
		return nil, fmt.Errorf("network defaults not found: %w", err)
	}
	// Validate the structured config through the agent before touching any
	// device. This is the precheck step: it must pass or nothing is applied.
	if _, err := e.Agent.ApplyNetworkConfig(ctx, op.RequestID, map[string]any{
		"route_cidrs": defaults.RouteCIDRs,
		"dns_servers": defaults.DNSServers,
	}); err != nil {
		return nil, fmt.Errorf("network defaults precheck failed: %w", err)
	}

	type deviceResult struct {
		DeviceID   uuid.UUID `json:"device_id"`
		CommonName string    `json:"common_name,omitempty"`
		Result     string    `json:"result"`
		Error      string    `json:"error,omitempty"`
	}
	results := make([]deviceResult, 0, len(in.DeviceIDs))
	failed := 0
	for _, rawID := range in.DeviceIDs {
		deviceID, err := uuid.Parse(rawID)
		if err != nil {
			results = append(results, deviceResult{DeviceID: deviceID, Result: "failed", Error: "invalid device id"})
			failed++
			continue
		}
		device, err := e.Store.FindDevice(ctx, deviceID)
		if err != nil {
			results = append(results, deviceResult{DeviceID: deviceID, Result: "failed", Error: "device not found"})
			failed++
			continue
		}
		if device.CurrentCN == "" {
			results = append(results, deviceResult{DeviceID: deviceID, Result: "failed", Error: "device has no certificate issued"})
			failed++
			continue
		}
		payload := map[string]any{
			"common_name": device.CurrentCN,
			"addresses":   []string{},
			"dns_servers": defaults.DNSServers,
			"routes":      defaults.RouteCIDRs,
		}
		if _, err := e.Agent.WriteCCD(ctx, op.RequestID, payload); err != nil {
			results = append(results, deviceResult{DeviceID: deviceID, CommonName: device.CurrentCN, Result: "failed", Error: err.Error()})
			failed++
			continue
		}
		results = append(results, deviceResult{DeviceID: deviceID, CommonName: device.CurrentCN, Result: "succeeded"})
	}
	if failed == len(in.DeviceIDs) && len(in.DeviceIDs) > 0 {
		return nil, fmt.Errorf("network apply failed for all %d devices", failed)
	}
	state := "succeeded"
	if failed > 0 {
		state = "partially_failed"
	}
	return map[string]any{"state": state, "applied": len(in.DeviceIDs) - failed, "failed": failed, "devices": results}, nil
}

// normalizeValues converts arbitrary decoded JSON values into the map the
// agent expects. Non-map values are wrapped so the agent can still validate.
func normalizeValues(values any) map[string]any {
	if m, ok := values.(map[string]any); ok {
		return m
	}
	return map[string]any{"raw": values}
}

var _ = strings.TrimSpace
var _ = net.ParseIP
