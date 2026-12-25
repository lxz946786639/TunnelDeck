package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// ServerConfigApplyExecutor applies a server config revision by rendering the
// structured values through the agent, restarting OpenVPN through the fixed
// supervisor channel, and only then marking the revision applied.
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
	if revision.State != "draft" {
		return nil, fmt.Errorf("server config revision is not applyable: %s", revision.State)
	}
	values := normalizeValues(revision.Values)
	payload := map[string]any{"values": values}
	if _, err := e.Agent.ApplyServerConfig(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("server config apply failed: %w", err)
	}
	if _, err := e.Agent.RestartOpenVPN(ctx, op.RequestID+"-restart"); err != nil {
		return nil, fmt.Errorf("server config restart failed: %w", err)
	}
	if err := e.Store.MarkServerConfigApplied(ctx, revisionID); err != nil {
		return nil, fmt.Errorf("mark server config applied failed: %w", err)
	}
	return map[string]any{"revision_id": revisionID, "version": revision.Version, "applied": true}, nil
}

// ServerConfigRollbackExecutor rolls back the current revision by applying its
// predecessor, restarting OpenVPN, and updating both revision states together.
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
	current, err := e.Store.LatestServerConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("no applied server config revision to roll back: %w", err)
	}
	if current.PreviousID == nil {
		return nil, errors.New("no previous server config revision to roll back")
	}
	previous, err := e.Store.FindServerConfigRevision(ctx, *current.PreviousID)
	if err != nil {
		return nil, fmt.Errorf("previous server config revision not found: %w", err)
	}
	values := normalizeValues(previous.Values)
	payload := map[string]any{"values": values, "rollback": true}
	if _, err := e.Agent.ApplyServerConfig(ctx, op.RequestID, payload); err != nil {
		return nil, fmt.Errorf("server config rollback failed: %w", err)
	}
	if _, err := e.Agent.RestartOpenVPN(ctx, op.RequestID+"-restart"); err != nil {
		return nil, fmt.Errorf("server config rollback restart failed: %w", err)
	}
	if err := e.Store.MarkServerConfigRollback(ctx, current.ID, previous.ID); err != nil {
		return nil, fmt.Errorf("mark server config rollback failed: %w", err)
	}
	return map[string]any{"rolled_back": true, "revision_id": previous.ID, "version": previous.Version}, nil
}

// NetworkApplyExecutor pushes the global network defaults to selected certificates
// by writing their CCD through the agent and marking the defaults as the
// network config revision in force.
type NetworkApplyExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*NetworkApplyExecutor)(nil)

// Execute applies the global network defaults to the given certificates.
func (e *NetworkApplyExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		CertificateIDs []string `json:"certificate_ids"`
		ActorID        *string  `json:"actor_id,omitempty"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid network apply input: %w", err)
	}
	defaults, err := e.Store.LatestNetworkDefaults(ctx)
	if err != nil {
		return nil, fmt.Errorf("network defaults not found: %w", err)
	}
	// server_routes is the single authoritative source of the default push
	// routes (network management route_cidrs is retired); DNS defaults stay in
	// the network defaults revision.
	routeCIDRs, err := e.Store.ServerRouteCIDRs(ctx)
	if err != nil {
		return nil, fmt.Errorf("server routes read failed: %w", err)
	}
	// Validate the structured config through the agent before touching any
	// certificate. This is the precheck step: it must pass or nothing is applied.
	if _, err := e.Agent.ApplyNetworkConfig(ctx, op.RequestID, map[string]any{
		"route_cidrs": routeCIDRs,
		"dns_servers": defaults.DNSServers,
	}); err != nil {
		return nil, fmt.Errorf("network defaults precheck failed: %w", err)
	}

	type certificateResult struct {
		CertificateID uuid.UUID `json:"certificate_id"`
		CommonName    string    `json:"common_name,omitempty"`
		Result        string    `json:"result"`
		Error         string    `json:"error,omitempty"`
	}
	results := make([]certificateResult, 0, len(in.CertificateIDs))
	failed := 0
	for _, rawID := range in.CertificateIDs {
		certificateID, err := uuid.Parse(rawID)
		if err != nil {
			results = append(results, certificateResult{CertificateID: certificateID, Result: "failed", Error: "invalid certificate id"})
			failed++
			continue
		}
		certificate, err := e.Store.FindCertificateAsset(ctx, certificateID)
		if err != nil {
			results = append(results, certificateResult{CertificateID: certificateID, Result: "failed", Error: "certificate not found"})
			failed++
			continue
		}
		if certificate.CurrentCN == "" {
			results = append(results, certificateResult{CertificateID: certificateID, Result: "failed", Error: "certificate has no certificate issued"})
			failed++
			continue
		}
		payload := map[string]any{
			"common_name": certificate.CurrentCN,
			"addresses":   []string{},
			"dns_servers": defaults.DNSServers,
			"routes":      routeCIDRs,
		}
		if _, err := e.Agent.WriteCCD(ctx, op.RequestID, payload); err != nil {
			results = append(results, certificateResult{CertificateID: certificateID, CommonName: certificate.CurrentCN, Result: "failed", Error: err.Error()})
			failed++
			continue
		}
		results = append(results, certificateResult{CertificateID: certificateID, CommonName: certificate.CurrentCN, Result: "succeeded"})
	}
	if failed == len(in.CertificateIDs) && len(in.CertificateIDs) > 0 {
		return nil, fmt.Errorf("network apply failed for all %d certificates", failed)
	}
	state := "succeeded"
	if failed > 0 {
		state = "partially_failed"
	}
	return map[string]any{"state": state, "applied": len(in.CertificateIDs) - failed, "failed": failed, "certificates": results}, nil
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
