package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// IssueInput is the frozen payload of a certificate_issue operation. It is
// validated at request time and never re-read from the HTTP request.
type IssueInput struct {
	CommonName  string               `json:"common_name"`
	Purpose     string               `json:"purpose"`
	Policy      domain.RoutingPolicy `json:"policy"`
	FixedIP     string               `json:"fixed_ip,omitempty"`
	ActorID     *uuid.UUID           `json:"actor_id,omitempty"`
	Device      IssueTarget          `json:"device"`
	RenewedFrom *string              `json:"renewed_from_cn,omitempty"`
	Rotation    *string              `json:"rotation_from_cn,omitempty"`
	// RequestID links the issuance to an approved device request so the
	// generated one-time password can be delivered to the applicant.
	RequestID *uuid.UUID `json:"request_id,omitempty"`
}

// IssueTarget selects device ownership at orchestration time.
type IssueTarget struct {
	New      bool       `json:"new"`
	ID       *uuid.UUID `json:"id,omitempty"`
	UserID   *uuid.UUID `json:"user_id,omitempty"`
	Name     string     `json:"name,omitempty"`
	Platform string     `json:"platform,omitempty"`
	Note     string     `json:"note,omitempty"`
}

const (
	StepValidate      = "validate"
	StepDevice        = "device"
	StepQuota         = "quota"
	StepPolicy        = "policy"
	StepIP            = "ip"
	StepIssue         = "issue"
	StepVerify        = "verify"
	StepCCDWrite      = "ccd_write"
	StepCCDRead       = "ccd_read"
	StepCRL           = "crl"
	StepEnable        = "enable"
	StepVpnCredential = "vpn_credential"
	StepAudit         = "audit"
)

var issueSteps = []string{
	StepValidate, StepDevice, StepQuota, StepPolicy, StepIP,
	StepIssue, StepVerify, StepCCDWrite, StepCCDRead, StepCRL,
	StepEnable, StepVpnCredential, StepAudit,
}

// ErrConfigNotReady marks an operation where the certificate was issued but
// the CCD write or read-back failed. Config download stays disabled and a
// compensation retry is required.
var ErrConfigNotReady = errors.New("config not ready after certificate issuance")

// CertificateIssuer orchestrates the full certificate issuance flow against
// the store and the agent RPC. It implements Executor.
type CertificateIssuer struct {
	Store *store.Store
	Agent agentclient.Client
	// Auth generates and verifies VPN password credentials. Issuance uses
	// it to produce the one-time password at the end of a successful run.
	Auth *auth.Service
}

var _ Executor = (*CertificateIssuer)(nil)

// Execute runs the orchestration for one certificate_issue operation.
func (c *CertificateIssuer) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in IssueInput
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("operation input is invalid: %w", err)
		}
	}
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	if err := validateIssueInput(in); err != nil {
		return nil, err
	}
	state := issueState{issuer: c, op: op, in: in}
	return state.run(ctx)
}

type issueState struct {
	issuer *CertificateIssuer
	op     domain.Operation
	in     IssueInput
	device domain.Device
	policy domain.PolicyRevision
	cert   domain.Certificate
	ip     string
	// vpnUsername/vpnPassword carry the freshly generated credential.
	// The plaintext lives only in memory and is written back to an approved
	// device request row for one-time delivery; it never enters the
	// operation result, logs or audits.
	vpnUsername string
	vpnPassword string
}

func validateIssueInput(in IssueInput) error {
	if !commonNameRe.MatchString(in.CommonName) {
		return errors.New("common_name is invalid")
	}
	switch domain.IssuePurpose(in.Purpose) {
	case domain.PurposeIssue, domain.PurposeRenew, domain.PurposeRotate, domain.PurposeReissue, domain.PurposeRecovery:
	default:
		return fmt.Errorf("unsupported purpose: %s", in.Purpose)
	}
	if in.Purpose == string(domain.PurposeRotate) && in.Rotation == nil {
		return errors.New("rotation requires rotation_from_cn")
	}
	if in.Purpose == string(domain.PurposeRecovery) && in.Device.New {
		return errors.New("recovery cannot create a new device")
	}
	return nil
}

// run executes the orchestration steps in order. Each step records its
// outcome in operation_steps so the task center can show progress and the
// failure point.
func (st *issueState) run(ctx context.Context) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	if _, err := st.step(ctx, StepValidate, func() (any, error) {
		return map[string]any{"purpose": st.in.Purpose, "common_name": st.in.CommonName}, nil
	}); err != nil {
		return nil, err
	}

	device, err := st.step(ctx, StepDevice, func() (any, error) {
		return st.resolveDevice(ctx)
	})
	if err != nil {
		return nil, err
	}
	st.device = device.(domain.Device)

	if _, err := st.step(ctx, StepQuota, func() (any, error) {
		return st.checkQuota(ctx)
	}); err != nil {
		return nil, err
	}

	policy, err := st.step(ctx, StepPolicy, func() (any, error) {
		return st.freezePolicy(ctx)
	})
	if err != nil {
		return nil, err
	}
	st.policy = policy.(domain.PolicyRevision)

	ip, err := st.step(ctx, StepIP, func() (any, error) {
		return st.reserveIP(ctx)
	})
	if err != nil {
		return nil, err
	}
	st.ip, _ = ip.(string)

	if err := st.runIssueSteps(ctx); err != nil {
		return nil, err
	}

	// Re-read the certificate to report the real config_ready state after
	// the CCD write and read-back steps have completed.
	configReady := st.cert.ConfigReady
	if record, err := st.issuer.Store.FindCertificateByCN(ctx, st.in.CommonName); err == nil {
		configReady = record.ConfigReady
		st.cert = record
	}
	result := map[string]any{
		"device_id":    st.device.ID,
		"common_name":  st.cert.CommonName,
		"serial":       st.cert.Serial,
		"policy_id":    st.policy.ID,
		"config_ready": configReady,
		"fixed_ip":     st.ip,
	}
	if st.vpnUsername != "" {
		// Only the username is reported here. The plaintext password is
		// delivered exclusively through the approved device request row and
		// never enters the operation result, logs or audits.
		result["vpn_username"] = st.vpnUsername
		result["vpn_credential_generated"] = true
	}
	return result, nil
}

// runIssueSteps executes the PKI and CCD steps. A failure after the
// certificate is issued marks the operation as manual recovery required and
// keeps config download disabled.
func (st *issueState) runIssueSteps(ctx context.Context) error {
	issued := false
	succeeded := false
	defer func() {
		// Only roll back when the certificate was issued but the operation
		// did not complete successfully. On the happy path the enable step
		// has already marked the policy applied and the device config ready.
		if issued && !succeeded {
			_ = st.issuer.Store.MarkPolicyRevisionFailed(ctx, st.policy.ID)
			_ = st.issuer.Store.SetDeviceConfigReady(ctx, st.device.ID, false, "")
		}
	}()

	if _, err := st.step(ctx, StepIssue, func() (any, error) {
		result, err := st.issueCertificate(ctx)
		if err == nil {
			issued = true
		}
		return result, err
	}); err != nil {
		return err
	}

	if _, err := st.step(ctx, StepVerify, func() (any, error) {
		return st.verifyCertificate(ctx)
	}); err != nil {
		return err
	}

	if _, err := st.step(ctx, StepCCDWrite, func() (any, error) {
		return st.writeCCD(ctx)
	}); err != nil {
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.config_not_ready", "device", &st.device.ID, st.op.RequestID, "orchestrator", "failed", map[string]any{
			"common_name": st.in.CommonName,
			"stage":       "ccd_write",
		})
		return fmt.Errorf("%w: ccd write failed", ErrConfigNotReady)
	}

	if _, err := st.step(ctx, StepCCDRead, func() (any, error) {
		return st.readBackCCD(ctx)
	}); err != nil {
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.config_not_ready", "device", &st.device.ID, st.op.RequestID, "orchestrator", "failed", map[string]any{
			"common_name": st.in.CommonName,
			"stage":       "ccd_readback",
		})
		return fmt.Errorf("%w: ccd read-back failed", ErrConfigNotReady)
	}

	if _, err := st.step(ctx, StepCRL, func() (any, error) {
		return st.publishCRL(ctx)
	}); err != nil {
		return err
	}

	if _, err := st.step(ctx, StepEnable, func() (any, error) {
		return st.enableDownload(ctx)
	}); err != nil {
		return err
	}

	if _, err := st.step(ctx, StepVpnCredential, func() (any, error) {
		return st.ensureVpnCredential(ctx)
	}); err != nil {
		return err
	}

	if _, err := st.step(ctx, StepAudit, func() (any, error) {
		return st.writeAudit(ctx)
	}); err != nil {
		return err
	}
	succeeded = true
	return nil
}

func (st *issueState) resolveDevice(ctx context.Context) (domain.Device, error) {
	target := st.in.Device
	if target.ID != nil {
		device, err := st.issuer.Store.FindDevice(ctx, *target.ID)
		if err != nil {
			return domain.Device{}, fmt.Errorf("device not found: %w", err)
		}
		if target.UserID != nil && (device.UserID == nil || *device.UserID != *target.UserID) {
			return domain.Device{}, errors.New("device does not belong to the selected user")
		}
		if target.New {
			return domain.Device{}, errors.New("existing device cannot be marked as new")
		}
		return device, nil
	}
	if !target.New {
		return domain.Device{}, errors.New("device target is incomplete")
	}
	name := strings.TrimSpace(target.Name)
	if len(name) < 2 || len(name) > 64 {
		return domain.Device{}, errors.New("device name must be 2-64 characters")
	}
	platform := target.Platform
	if platform == "" {
		platform = "other"
	}
	device := domain.Device{
		ID:       uuid.New(),
		UserID:   target.UserID,
		Name:     name,
		Platform: platform,
		State:    domain.DevicePending,
		Note:     target.Note,
	}
	if err := st.issuer.Store.CreateDevice(ctx, device); err != nil {
		return domain.Device{}, fmt.Errorf("device creation failed: %w", err)
	}
	return device, nil
}

func (st *issueState) checkQuota(ctx context.Context) (any, error) {
	if st.device.UserID == nil {
		return map[string]any{"standalone": true}, nil
	}
	count, err := st.issuer.Store.CountOwnedDevices(ctx, *st.device.UserID)
	if err != nil {
		return nil, err
	}
	if count > 3 {
		return nil, fmt.Errorf("device quota exceeded: %d/3", count)
	}
	return map[string]any{"owned": count, "limit": 3}, nil
}

func (st *issueState) freezePolicy(ctx context.Context) (domain.PolicyRevision, error) {
	policy := st.in.Policy
	if policy.Mode == "" {
		policy.Mode = domain.PolicyFullTunnel
	}
	source := domain.PolicySourceAdminCustom
	if policy.Source == "server_default" || policy.Inherited {
		source = domain.PolicySourceServerDefault
	}
	// Normalize validates CIDR syntax, duplicates, overlaps and VPN conflicts.
	// Use the same allowlists as the HTTP layer (adjustRoutingPolicy /
	// previewRoutingPolicy) so issuance and policy adjustment enforce identical
	// semantics: empty allowlist = unrestricted, configured list = strict.
	defaults, _ := st.issuer.Store.LatestNetworkDefaults(ctx)
	normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})
	if err != nil {
		return domain.PolicyRevision{}, err
	}
	// Reuse an existing revision when the same policy is submitted again.
	// The UNIQUE(device_id, canonical_digest) index makes this safe.
	if existing, err := st.issuer.Store.FindPolicyRevisionByDigest(ctx, st.device.ID, normalized.CanonicalID); err == nil {
		return existing, nil
	}
	revision, err := st.issuer.Store.CreatePolicyRevision(ctx, store.IssuePolicyRevisionInput{
		DeviceID:    st.device.ID,
		Mode:        normalized.Mode,
		RouteCIDRs:  normalized.RouteCIDRs,
		DNSServers:  normalized.DNSServers,
		BypassDHCP:  normalized.BypassDHCP,
		Inherited:   normalized.Inherited,
		Source:      source,
		CanonicalID: normalized.CanonicalID,
		CreatedBy:   st.in.ActorID,
	})
	if err != nil {
		return domain.PolicyRevision{}, fmt.Errorf("policy revision failed: %w", err)
	}
	return revision, nil
}

func (st *issueState) reserveIP(ctx context.Context) (any, error) {
	if st.in.FixedIP == "" {
		if existing, ok, err := st.issuer.Store.FindActiveIPAllocation(ctx, st.device.ID); err != nil {
			return nil, err
		} else if ok {
			return map[string]any{"address": existing, "kind": "existing"}, nil
		}
		return map[string]any{"address": nil, "kind": "dynamic"}, nil
	}
	address, err := st.issuer.Store.ReserveIPAllocation(ctx, st.device.ID, st.in.FixedIP)
	if err != nil {
		return nil, fmt.Errorf("fixed ip reservation failed: %w", err)
	}
	return map[string]any{"address": address, "kind": "fixed"}, nil
}

type agentIssueResult struct {
	CommonName  string `json:"common_name"`
	Serial      string `json:"serial"`
	Fingerprint string `json:"fingerprint"`
	Output      string `json:"output_digest"`
}

func (st *issueState) issueCertificate(ctx context.Context) (any, error) {
	var result any
	var err error
	switch domain.IssuePurpose(st.in.Purpose) {
	case domain.PurposeRotate:
		oldCN := ""
		if st.in.Rotation != nil {
			oldCN = *st.in.Rotation
		}
		result, err = st.issuer.Agent.RotateCertificate(ctx, st.op.RequestID, oldCN, st.in.CommonName)
	case domain.PurposeRenew, domain.PurposeReissue, domain.PurposeRecovery:
		result, err = st.issuer.Agent.RenewCertificate(ctx, st.op.RequestID, st.in.CommonName)
	default:
		result, err = st.issuer.Agent.IssueCertificate(ctx, st.op.RequestID, st.in.CommonName)
	}
	if err != nil {
		return nil, fmt.Errorf("certificate issuance failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	record, err := st.issuer.Store.CreateCertificateRecord(ctx, store.IssueCertificateInput{
		DeviceID:       st.device.ID,
		CommonName:     parsed.CommonName,
		Serial:         parsed.Serial,
		Fingerprint:    parsed.Fingerprint,
		IssuedPolicyID: st.policy.ID,
		OperationID:    st.op.ID,
		NotBefore:      time.Now().UTC(),
		NotAfter:       time.Now().UTC().AddDate(1, 0, 0),
		RenewedFromID:  nil,
		Metadata:       map[string]any{"purpose": st.in.Purpose, "fixed_ip": st.ip, "renewed_from_cn": st.in.RenewedFrom},
	})
	if err != nil {
		return nil, fmt.Errorf("certificate record persistence failed: %w", err)
	}
	st.cert = record
	return parsed, nil
}

func parseIssueResult(result any) (agentIssueResult, error) {
	body, err := json.Marshal(result)
	if err != nil {
		return agentIssueResult{}, err
	}
	var parsed agentIssueResult
	if err := json.Unmarshal(body, &parsed); err != nil {
		return agentIssueResult{}, err
	}
	if parsed.Serial == "" {
		return agentIssueResult{}, errors.New("certificate serial is missing")
	}
	return parsed, nil
}

func (st *issueState) verifyCertificate(ctx context.Context) (any, error) {
	// The certificate record is persisted by the caller (HTTP layer or a
	// future hook) after the Easy-RSA run. If no record exists yet, the
	// orchestration cannot verify the serial against the database and must
	// fail closed so the operation is retried or escalated.
	record, err := st.issuer.Store.FindCertificateByCN(ctx, st.in.CommonName)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("certificate record is missing after issuance")
		}
		return nil, err
	}
	if st.cert.Serial != "" && record.Serial != "" && record.Serial != st.cert.Serial {
		return nil, errors.New("certificate serial mismatch after verification")
	}
	st.cert = record
	return map[string]any{
		"certificate_id": record.ID,
		"serial":         record.Serial,
		"state":          record.State,
	}, nil
}

func (st *issueState) writeCCD(ctx context.Context) (any, error) {
	payload := map[string]any{
		"common_name": st.in.CommonName,
		"addresses":   []string{},
		"dns_servers": st.in.Policy.DNSServers,
	}
	if st.ip != "" {
		payload["addresses"] = []string{st.ip + " 255.255.255.255"}
	}
	result, err := st.issuer.Agent.WriteCCD(ctx, st.op.RequestID, payload)
	if err != nil {
		return nil, fmt.Errorf("ccd write failed: %w", err)
	}
	return result, nil
}

func (st *issueState) readBackCCD(ctx context.Context) (any, error) {
	result, err := st.issuer.Agent.ReadCCD(ctx, st.op.RequestID, st.in.CommonName)
	if err != nil {
		return nil, fmt.Errorf("ccd read failed: %w", err)
	}
	body, _ := json.Marshal(result)
	var parsed struct {
		Exists     bool   `json:"exists"`
		Content    string `json:"content"`
		ContentSHA string `json:"content_sha256"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if !parsed.Exists {
		return nil, errors.New("ccd file is missing after write")
	}
	if st.in.Policy.Mode == domain.PolicyFullTunnel && parsed.Content == "" {
		return map[string]any{"exists": true, "verified": true, "note": "full tunnel without push directives"}, nil
	}
	if len(st.in.Policy.DNSServers) > 0 && !strings.Contains(parsed.Content, "dhcp-option DNS") {
		return nil, errors.New("ccd read-back does not contain DNS push directives")
	}
	if st.ip != "" && !strings.Contains(parsed.Content, "ifconfig-push") {
		return nil, errors.New("ccd read-back does not contain fixed IP")
	}
	return map[string]any{"exists": true, "verified": true}, nil
}

func (st *issueState) publishCRL(ctx context.Context) (any, error) {
	result, err := st.issuer.Agent.GenerateAndPublishCRL(ctx, st.op.RequestID)
	if err != nil {
		return nil, fmt.Errorf("crl publish failed: %w", err)
	}
	return result, nil
}

func (st *issueState) enableDownload(ctx context.Context) (any, error) {
	if st.cert.ID == uuid.Nil {
		record, err := st.issuer.Store.FindCertificateByCN(ctx, st.in.CommonName)
		if err != nil {
			return nil, err
		}
		st.cert = record
	}
	if err := st.issuer.Store.MarkCertificateConfigReady(ctx, st.cert.ID); err != nil {
		return nil, err
	}
	if err := st.issuer.Store.SetDeviceConfigReady(ctx, st.device.ID, true, st.in.CommonName); err != nil {
		return nil, err
	}
	if err := st.issuer.Store.SetDeviceActivePolicy(ctx, st.device.ID, st.policy.ID); err != nil {
		return nil, err
	}
	if err := st.issuer.Store.MarkPolicyRevisionApplied(ctx, st.policy.ID); err != nil {
		return nil, err
	}
	return map[string]any{"config_ready": true}, nil
}

// ensureVpnCredential generates the device VPN password after a successful
// issuance. The credential row keeps only the Argon2ID hash; the plaintext
// password is delivered exclusively through an approved device request row
// (one-time reveal) and never enters the operation result, logs or audits.
// When the issuance was not triggered by a device request, the plaintext is
// dropped and the administrator must use the reset endpoint instead.
func (st *issueState) ensureVpnCredential(ctx context.Context) (any, error) {
	if st.issuer.Auth == nil {
		return nil, errors.New("vpn credential service is not configured")
	}
	password, err := st.issuer.Auth.ResetVpnPassword(ctx, st.device.ID)
	if err != nil {
		return nil, fmt.Errorf("vpn credential generation failed: %w", err)
	}
	cred, err := st.issuer.Store.FindVpnCredentialByDevice(ctx, st.device.ID)
	if err != nil {
		return nil, fmt.Errorf("vpn credential lookup failed: %w", err)
	}
	st.vpnUsername = cred.Username
	st.vpnPassword = password
	if st.in.RequestID != nil {
		if err := st.issuer.Store.SetRequestVpnCredential(ctx, *st.in.RequestID, cred.Username, password); err != nil {
			return nil, fmt.Errorf("device request credential delivery failed: %w", err)
		}
	}
	return map[string]any{"credential_id": cred.ID, "username": cred.Username, "must_reset": cred.MustReset, "request_delivery": st.in.RequestID != nil}, nil
}

func (st *issueState) writeAudit(ctx context.Context) (any, error) {
	err := st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.issued", "device", &st.device.ID, st.op.RequestID, "orchestrator", "succeeded", map[string]any{
		"common_name": st.in.CommonName,
		"serial":      st.cert.Serial,
		"policy_id":   st.policy.ID,
		"fixed_ip":    st.ip,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"audited": true}, nil
}

// step runs one named step, records success or failure in operation_steps,
// and returns the step result.
func (st *issueState) step(ctx context.Context, name string, fn func() (any, error)) (any, error) {
	if err := ensureNamedStep(ctx, st.issuer.Store.DB, st.op.ID, name); err != nil {
		return nil, err
	}
	result, err := fn()
	if err != nil {
		_ = finishNamedStep(ctx, st.issuer.Store.DB, st.op.ID, name, "failed", safeError(err), nil)
		return nil, err
	}
	if err := finishNamedStep(ctx, st.issuer.Store.DB, st.op.ID, name, "succeeded", "", result); err != nil {
		return nil, err
	}
	return result, nil
}

func ensureNamedStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, name string) error {
	index := stepIndex(name)
	_, err := db.ExecContext(ctx, `
		INSERT INTO operation_steps(id, operation_id, step_index, name, state, started_at)
		VALUES ($1,$2,$3,$4,'running',now())
		ON CONFLICT (operation_id, step_index) DO UPDATE
		SET state = 'running', started_at = COALESCE(operation_steps.started_at, now())`,
		uuid.New(), operationID, index, name)
	return err
}

func finishNamedStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, name, state, detail string, result any) error {
	body, _ := json.Marshal(result)
	_, err := db.ExecContext(ctx, `
		UPDATE operation_steps SET state = $3, detail = $4, result = $5, finished_at = now()
		WHERE operation_id = $1 AND step_index = $2`,
		operationID, stepIndex(name), state, detail, body)
	return err
}

func stepIndex(name string) int {
	for i, candidate := range issueSteps {
		if candidate == name {
			return i
		}
	}
	return len(issueSteps)
}

// parsePrefixes converts string CIDRs/IPs to netip.Prefix, skipping invalid
// entries. Single IP addresses become /32 (IPv4) or /128 (IPv6) prefixes so
// they work as DNS allowlist entries.
func parsePrefixes(values []string) []netip.Prefix {
	result := make([]netip.Prefix, 0, len(values))
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if prefix, err := netip.ParsePrefix(raw); err == nil {
			result = append(result, prefix)
			continue
		}
		if addr, err := netip.ParseAddr(raw); err == nil {
			bits := 32
			if addr.Is6() {
				bits = 128
			}
			result = append(result, netip.PrefixFrom(addr, bits))
		}
	}
	return result
}
