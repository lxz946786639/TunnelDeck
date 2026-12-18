package operations

import (
	"context"
	"encoding/json"
	"fmt"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// PolicyApplyExecutor applies a frozen routing policy revision to a device by
// writing the CCD through the agent and marking the revision applied.
type PolicyApplyExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

func (e *PolicyApplyExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in PolicyApplyInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid policy apply input: %w", err)
	}
	revision, err := e.Store.FindPolicyRevisionByID(ctx, in.PolicyRevisionID)
	if err != nil {
		return nil, fmt.Errorf("policy revision not found: %w", err)
	}
	device, err := e.Store.FindDevice(ctx, in.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("device not found: %w", err)
	}
	if device.CurrentCN == "" {
		return nil, fmt.Errorf("device has no certificate issued")
	}
	// CCD push entries: routes become "route CIDR" push directives and DNS
	// becomes "push dns-server" entries. The agent writes these into the CCD
	// file for the device.
	payload := map[string]any{
		"common_name": device.CurrentCN,
		"addresses":   []string{},
		"dns_servers": revision.DNSServers,
		"routes":      revision.RouteCIDRs,
	}
	if _, err := e.Agent.WriteCCD(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("ccd write failed: %w", err)
	}
	if err := e.Store.SetDeviceActivePolicy(ctx, in.DeviceID, in.PolicyRevisionID); err != nil {
		return nil, fmt.Errorf("set device policy failed: %w", err)
	}
	if err := e.Store.MarkPolicyRevisionApplied(ctx, in.PolicyRevisionID); err != nil {
		return nil, fmt.Errorf("mark revision applied failed: %w", err)
	}
	return map[string]any{
		"device_id":          in.DeviceID,
		"policy_revision_id": in.PolicyRevisionID,
		"mode":               revision.Mode,
		"applied":            true,
	}, nil
}
