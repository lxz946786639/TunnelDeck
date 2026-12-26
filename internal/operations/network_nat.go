package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostnat"
	"tunneldeck-openvpn/internal/store"
)

// HostNATCollector is the subset of hostnat.Collector the executor needs. The
// interface exists so tests can stub the docker orchestration.
type HostNATCollector interface {
	Apply(ctx context.Context, req hostnat.ApplyRequest) (hostnat.Result, error)
}

// NetworkNatApplyExecutor brings the host iptables nat table in line with the
// global network defaults: when NAT is enabled it installs the TunnelDeck
// chain jump + per-destination MASQUERADE through the one-shot natprobe
// collector; when disabled it removes them. It then caches the resulting state
// in network_nat_status and audits the run.
type NetworkNatApplyExecutor struct {
	Store   *store.Store
	HostNAT HostNATCollector
}

var _ Executor = (*NetworkNatApplyExecutor)(nil)

// Execute applies (or removes) the host NAT configuration.
func (e *NetworkNatApplyExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		ActorID   *string `json:"actor_id,omitempty"`
		OldSource string  `json:"old_source,omitempty"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid network nat apply input: %w", err)
	}
	var actorID *uuid.UUID
	if in.ActorID != nil && *in.ActorID != "" {
		if parsed, err := uuid.Parse(*in.ActorID); err == nil {
			actorID = &parsed
		}
	}
	defaults, err := e.Store.LatestNetworkDefaults(ctx)
	if err != nil {
		return nil, fmt.Errorf("network defaults not found: %w", err)
	}
	// NAT destinations follow the authoritative server route table.
	destinations, err := e.Store.ServerRouteCIDRs(ctx)
	if err != nil {
		return nil, fmt.Errorf("server routes read failed: %w", err)
	}
	pool, err := e.Store.FindDefaultPool(ctx)
	if err != nil {
		return nil, fmt.Errorf("address pool not found: %w", err)
	}
	chain := defaults.NATChain
	if chain == "" {
		chain = store.DefaultNATChain
	}
	req := hostnat.ApplyRequest{
		Enable:       defaults.NATEnabled,
		Chain:        chain,
		Source:       pool.CIDR,
		Destinations: destinations,
		Forward:      defaults.ForwardEnabled,
		OldSource:    strings.TrimSpace(in.OldSource),
	}
	if e.HostNAT == nil {
		return nil, fmt.Errorf("host NAT collector is not configured")
	}
	result, err := e.HostNAT.Apply(ctx, req)
	if err != nil {
		_ = e.Store.InsertAudit(ctx, actorID, "network.nat_apply", "system", nil, op.RequestID, "orchestrator", "failed", map[string]any{"error": err.Error()})
		return nil, fmt.Errorf("host NAT apply failed: %w", err)
	}
	probedAt := result.CollectedAt
	if probedAt.IsZero() {
		probedAt = time.Now().UTC()
	}
	status := store.NATStatus{
		Chain:          result.Chain,
		Exists:         result.Exists,
		ForwardEnabled: result.ForwardEnabled,
		ProbedAt:       &probedAt,
	}
	if err := e.Store.SaveNATStatus(ctx, status); err != nil {
		return nil, fmt.Errorf("cache NAT status: %w", err)
	}
	_ = e.Store.InsertAudit(ctx, actorID, "network.nat_apply", "system", nil, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"enable":          req.Enable,
		"chain":           req.Chain,
		"source":          req.Source,
		"destinations":    req.Destinations,
		"forward":         req.Forward,
		"exists":          result.Exists,
		"forward_enabled": result.ForwardEnabled,
	})
	if req.OldSource != "" {
		_ = e.Store.InsertAudit(ctx, actorID, "network.nat_old_source_cleanup", "system", nil, op.RequestID, "orchestrator", "succeeded", map[string]any{"old_source": req.OldSource})
	}
	return map[string]any{
		"state":           "succeeded",
		"enable":          req.Enable,
		"chain":           result.Chain,
		"exists":          result.Exists,
		"forward_enabled": result.ForwardEnabled,
		"collected_at":    result.CollectedAt,
	}, nil
}
