package agentclient

import (
	"context"
	"time"

	"tunneldeck-openvpn/internal/agentprotocol"
)

// Client is the low privilege API side of the versioned Agent RPC. It exposes
// only structured calls; callers never provide a shell command or filesystem path.
type Client struct {
	Network string
	Address string
	Timeout time.Duration
}

func (c Client) call(ctx context.Context, requestID, operation string, payload any) (any, error) {
	return (agentprotocol.Client{Network: c.Network, Address: c.Address, Timeout: c.Timeout}).Call(ctx, requestID, operation, payload)
}

func (c Client) ReadHealth(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "ReadHealth", map[string]any{})
}

func (c Client) ReadStatus(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "ReadStatus", map[string]any{})
}

func (c Client) ReadHookEvents(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "ReadHookEvents", map[string]any{})
}

// ReadServiceStatus returns the OpenVPN service status snapshot (online,
// version, sessions, pid, uptime, device and virtual address) collected by the
// agent from the management interface and the shared control volume.
func (c Client) ReadServiceStatus(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "ReadServiceStatus", map[string]any{})
}

func certificatePayload(commonName, oldCommonName string, days int, notAfter time.Time) map[string]any {
	payload := map[string]any{"common_name": commonName, "days": days}
	if oldCommonName != "" {
		payload["old_common_name"] = oldCommonName
	}
	if !notAfter.IsZero() {
		payload["not_after"] = notAfter.UTC().Format(time.RFC3339)
	}
	return payload
}

func (c Client) IssueCertificate(ctx context.Context, requestID, commonName string, days int) (any, error) {
	return c.IssueUntil(ctx, requestID, commonName, days, time.Time{})
}

func (c Client) IssueUntil(ctx context.Context, requestID, commonName string, days int, notAfter time.Time) (any, error) {
	return c.call(ctx, requestID, "IssueCertificate", certificatePayload(commonName, "", days, notAfter))
}

func (c Client) RenewCertificate(ctx context.Context, requestID, commonName string, days int) (any, error) {
	return c.RenewUntil(ctx, requestID, commonName, days, time.Time{})
}

func (c Client) RenewUntil(ctx context.Context, requestID, commonName string, days int, notAfter time.Time) (any, error) {
	return c.call(ctx, requestID, "RenewCertificate", certificatePayload(commonName, "", days, notAfter))
}

func (c Client) RotateCertificate(ctx context.Context, requestID, oldCommonName, newCommonName string, days int) (any, error) {
	return c.RotateUntil(ctx, requestID, oldCommonName, newCommonName, days, time.Time{})
}

func (c Client) RotateUntil(ctx context.Context, requestID, oldCommonName, newCommonName string, days int, notAfter time.Time) (any, error) {
	return c.call(ctx, requestID, "RotateCertificate", certificatePayload(newCommonName, oldCommonName, days, notAfter))
}

func (c Client) RevokeCertificate(ctx context.Context, requestID, commonName string) (any, error) {
	return c.call(ctx, requestID, "RevokeCertificate", map[string]string{"common_name": commonName})
}

// RevokeCertificateAll revokes the current certificate and any Easy-RSA
// renewed/expired archive for the common name. Used only for migration.
func (c Client) RevokeCertificateAll(ctx context.Context, requestID, commonName string) (any, error) {
	return c.call(ctx, requestID, "RevokeCertificateAll", map[string]string{"common_name": commonName})
}

func (c Client) GenerateAndPublishCRL(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "GenerateAndPublishCRL", map[string]any{})
}

func (c Client) WriteCCD(ctx context.Context, requestID string, payload map[string]any) (any, error) {
	return c.call(ctx, requestID, "WriteCcd", payload)
}

func (c Client) ReadCCD(ctx context.Context, requestID string, commonName string) (any, error) {
	return c.call(ctx, requestID, "ReadCcd", map[string]string{"common_name": commonName})
}

func (c Client) DisconnectSession(ctx context.Context, requestID string, cid int) (any, error) {
	return c.call(ctx, requestID, "DisconnectSession", map[string]int{"cid": cid})
}

// ReadClientMaterial returns the client certificate, key, CA and TLS crypt
// material from the agent PKI directory for profile generation.
func (c Client) ReadClientMaterial(ctx context.Context, requestID, commonName string) (any, error) {
	return c.call(ctx, requestID, "ReadClientMaterial", map[string]string{"common_name": commonName})
}

// ApplyNetworkConfig validates and reports the structured network config.
func (c Client) ApplyNetworkConfig(ctx context.Context, requestID string, payload map[string]any) (any, error) {
	return c.call(ctx, requestID, "ApplyNetworkConfig", payload)
}

// PreviewServerConfig validates a structured server config without publishing
// an active file. The API uses this for the draft/precheck step.
func (c Client) PreviewServerConfig(ctx context.Context, requestID string, payload map[string]any) (any, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["preview"] = true
	return c.call(ctx, requestID, "ApplyServerConfig", payload)
}

// ApplyServerConfig applies a structured server config revision.
func (c Client) ApplyServerConfig(ctx context.Context, requestID string, payload map[string]any) (any, error) {
	return c.call(ctx, requestID, "ApplyServerConfig", payload)
}

// ReadRecentLogs returns bounded, masked entries from the agent's allowlisted
// OpenVPN log files.
func (c Client) ReadRecentLogs(ctx context.Context, requestID string, payload map[string]any) (any, error) {
	return c.call(ctx, requestID, "ReadRecentLogs", payload)
}

// RunPredefinedDiagnostic executes one fixed read-only diagnostic check.
func (c Client) RunPredefinedDiagnostic(ctx context.Context, requestID, check string) (any, error) {
	return c.call(ctx, requestID, "RunPredefinedDiagnostic", map[string]string{"check": check})
}

// ReadHostProbe returns the latest host route/DNS discovery report from the
// shared collector volume (read-only; never triggers a collection itself).
func (c Client) ReadHostProbe(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "ReadHostProbe", map[string]any{})
}

// RestartOpenVPN asks the agent to restart its managed OpenVPN process.
func (c Client) RestartOpenVPN(ctx context.Context, requestID string) (any, error) {
	return c.call(ctx, requestID, "RestartOpenVPN", map[string]any{})
}
