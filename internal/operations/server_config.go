package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
	"tunneldeck-openvpn/internal/serverconf"
)

// ServerConfigApplyExecutor applies a server config revision by rendering the
// structured values through the agent, restarting OpenVPN through the fixed
// supervisor channel, and only then marking the revision applied.
type ServerConfigApplyExecutor struct {
	Store *store.Store
	Agent agentclient.Client
	// NAT re-applies the host NAT rules against the new subnet when a
	// revision changes the virtual address. Optional: when nil, a subnet
	// change is still migrated in the database but host NAT is left for a
	// manual re-apply (surfaced as a warning in the operation result).
	NAT *NetworkNatApplyExecutor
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
	var actorID *uuid.UUID
	if in.ActorID != nil && *in.ActorID != "" {
		if parsed, err := uuid.Parse(*in.ActorID); err == nil {
			actorID = &parsed
		}
	}
	subnetResult, err := propagateSubnetChange(ctx, e.Store, e.Agent, e.NAT, op, values, actorID)
	if err != nil {
		return nil, fmt.Errorf("virtual subnet migration failed: %w", err)
	}
	if err := e.Store.MarkServerConfigApplied(ctx, revisionID); err != nil {
		return nil, fmt.Errorf("mark server config applied failed: %w", err)
	}
	result := map[string]any{"revision_id": revisionID, "version": revision.Version, "applied": true}
	if subnetResult != nil {
		result["subnet"] = subnetResult
	}
	return result, nil
}

// ServerConfigRollbackExecutor rolls back the current revision by applying its
// predecessor, restarting OpenVPN, and updating both revision states together.
type ServerConfigRollbackExecutor struct {
	Store *store.Store
	Agent agentclient.Client
	NAT   *NetworkNatApplyExecutor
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
	var actorID *uuid.UUID
	if in.ActorID != nil && *in.ActorID != "" {
		if parsed, err := uuid.Parse(*in.ActorID); err == nil {
			actorID = &parsed
		}
	}
	subnetResult, err := propagateSubnetChange(ctx, e.Store, e.Agent, e.NAT, op, values, actorID)
	if err != nil {
		return nil, fmt.Errorf("virtual subnet migration failed: %w", err)
	}
	if err := e.Store.MarkServerConfigRollback(ctx, current.ID, previous.ID); err != nil {
		return nil, fmt.Errorf("mark server config rollback failed: %w", err)
	}
	result := map[string]any{"rolled_back": true, "revision_id": previous.ID, "version": previous.Version}
	if subnetResult != nil {
		result["subnet"] = subnetResult
	}
	return result, nil
}

// subnetChangeSummary describes what a virtual-subnet migration did, for the
// operation result and audit trail.
type subnetChangeSummary struct {
	OldCIDR             string   `json:"old_cidr"`
	NewCIDR             string   `json:"new_cidr"`
	ReleasedAllocations int      `json:"released_allocations"`
	CCDRewritten        []string `json:"ccd_rewritten,omitempty"`
	NATReapplied        bool     `json:"nat_reapplied"`
	Warnings            []string `json:"warnings,omitempty"`
}

// propagateSubnetChange keeps every consumer of the VPN subnet in sync with
// the `server` value of an applied (or rolled back) revision: the default
// address pool moves to the new CIDR, fixed allocations outside it are
// released, the affected certificates lose their ifconfig-push CCD lines,
// and the host NAT rules are re-applied with the new source while the stale
// route for the old subnet is removed. It is idempotent and a no-op when the
// revision does not carry a virtual address or nothing actually changed.
func propagateSubnetChange(ctx context.Context, st *store.Store, agent agentclient.Client, nat *NetworkNatApplyExecutor, op domain.Operation, values map[string]any, actorID *uuid.UUID) (*subnetChangeSummary, error) {
	rawValue, ok := values["server"].(string)
	if !ok || strings.TrimSpace(rawValue) == "" {
		return nil, nil
	}
	newCIDR, serverAddress, err := serverconf.SubnetCIDR(rawValue)
	if err != nil {
		return nil, fmt.Errorf("invalid virtual subnet %q: %w", rawValue, err)
	}
	pool, err := st.FindDefaultPool(ctx)
	if err != nil {
		return nil, fmt.Errorf("address pool lookup failed: %w", err)
	}
	oldCIDR := pool.CIDR
	released, err := st.MigrateDefaultPoolSubnet(ctx, newCIDR, serverAddress)
	if err != nil {
		return nil, fmt.Errorf("address pool migration failed: %w", err)
	}
	if oldCIDR == newCIDR && len(released) == 0 {
		return nil, nil
	}
	summary := &subnetChangeSummary{OldCIDR: oldCIDR, NewCIDR: newCIDR, ReleasedAllocations: len(released)}
	for _, certificateID := range released {
		certificate, err := st.FindCertificateAsset(ctx, certificateID)
		if err != nil || certificate.CurrentCN == "" {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("证书 %s 资产读取失败，CCD 未清理", certificateID))
			continue
		}
		if err := stripFixedIPFromCCD(ctx, agent, op.RequestID, certificate.CurrentCN); err != nil {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("证书 %s 的 CCD 清理失败：%v", certificate.CurrentCN, err))
			continue
		}
		summary.CCDRewritten = append(summary.CCDRewritten, certificate.CurrentCN)
	}
	if oldCIDR == newCIDR {
		return summary, nil
	}
	if nat == nil {
		summary.Warnings = append(summary.Warnings, "宿主机 NAT 未配置执行器，请手动重新应用 NAT")
		return summary, nil
	}
	defaults, err := st.LatestNetworkDefaults(ctx)
	if err != nil {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("网络默认值读取失败，宿主机 NAT 未重建：%v", err))
		return summary, nil
	}
	if defaults.NATEnabled {
		input, marshalErr := json.Marshal(map[string]any{"actor_id": actorID, "old_source": oldCIDR})
		if marshalErr != nil {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("宿主机 NAT 重建请求无效：%v", marshalErr))
			return summary, nil
		}
		if _, err := nat.Execute(ctx, op, input); err != nil {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("宿主机 NAT 重建失败：%v", err))
			return summary, nil
		}
		summary.NATReapplied = true
	}
	return summary, nil
}

// stripFixedIPFromCCD rewrites a certificate's CCD without its ifconfig-push
// line, preserving the pushed routes and DNS. A missing CCD file is not an
// error: the client simply gets a dynamic address on its next connection.
func stripFixedIPFromCCD(ctx context.Context, agent agentclient.Client, requestID, commonName string) error {
	report, err := agent.ReadCCD(ctx, requestID, commonName)
	if err != nil {
		return err
	}
	reportMap, _ := report.(map[string]any)
	if reportMap == nil {
		return nil
	}
	if exists, _ := reportMap["exists"].(bool); !exists {
		return nil
	}
	content, _ := reportMap["content"].(string)
	var routes, dns []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "ifconfig-push"):
			// Dropped on purpose: the fixed IP belongs to the old subnet.
		case strings.HasPrefix(line, `push "route `):
			if cidr, ok := ccdRouteLineToCIDR(line); ok {
				routes = append(routes, cidr)
			}
		case strings.HasPrefix(line, `push "dhcp-option DNS `):
			if addr, ok := ccdDNSLineToAddr(line); ok {
				dns = append(dns, addr)
			}
		}
	}
	_, err = agent.WriteCCD(ctx, requestID, map[string]any{
		"common_name": commonName,
		"addresses":   []string{},
		"dns_servers": dns,
		"routes":      routes,
	})
	return err
}

// ccdRouteLineToCIDR converts `push "route <network> <mask>"` into CIDR form.
func ccdRouteLineToCIDR(line string) (string, bool) {
	rest := strings.TrimSuffix(strings.TrimPrefix(line, `push "route `), `"`)
	fields := strings.Fields(rest)
	if len(fields) != 2 {
		return "", false
	}
	addr, err := netip.ParseAddr(fields[0])
	if err != nil || !addr.Is4() {
		return "", false
	}
	bits, err := serverconf.MaskToPrefix(fields[1])
	if err != nil {
		return "", false
	}
	prefix, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", addr.String(), bits))
	if err != nil {
		return "", false
	}
	return prefix.String(), true
}

// ccdDNSLineToAddr converts `push "dhcp-option DNS <addr>"` into the address.
func ccdDNSLineToAddr(line string) (string, bool) {
	rest := strings.TrimSuffix(strings.TrimPrefix(line, `push "dhcp-option DNS `), `"`)
	addr, err := netip.ParseAddr(strings.TrimSpace(rest))
	if err != nil {
		return "", false
	}
	return addr.String(), true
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
