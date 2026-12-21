package operations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/domain"
)

// PolicyApplyExecutor applies a frozen routing policy revision to a device by
// writing the CCD through the agent and marking the revision applied.
type policyApplyStore interface {
	FindPolicyRevisionByID(context.Context, uuid.UUID) (domain.PolicyRevision, error)
	FindDevice(context.Context, uuid.UUID) (domain.Device, error)
	SetDeviceActivePolicy(context.Context, uuid.UUID, uuid.UUID) error
	MarkPolicyRevisionApplied(context.Context, uuid.UUID) error
}
type PolicyApplyExecutor struct {
	Store policyApplyStore
	Agent agentclient.Client
	// WriteCCD is used by tests to observe CCD writes without starting the
	// agent. Production leaves it nil and uses the configured client.
	WriteCCD func(ctx context.Context, requestID string, payload map[string]any) (any, error)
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
	if err := e.Store.SetDeviceActivePolicy(ctx, in.DeviceID, in.PolicyRevisionID); err != nil {
		return nil, fmt.Errorf("set device policy failed: %w", err)
	}
	// An unissued device has no CCD file yet. Freeze the immutable policy
	// revision as the device target and let certificate issuance write the CCD
	// and mark the revision applied. This keeps the apply task successful
	// without pretending that the policy is already active on the VPN server.
	if device.CurrentCN == "" {
		return map[string]any{
			"device_id":               in.DeviceID,
			"policy_revision_id":      in.PolicyRevisionID,
			"mode":                    revision.Mode,
			"applied":                 false,
			"deferred_until_issuance": true,
		}, nil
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
	writeCCD := e.WriteCCD
	if writeCCD == nil {
		writeCCD = e.Agent.WriteCCD
	}
	if _, err := writeCCD(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("ccd write failed: %w", err)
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
