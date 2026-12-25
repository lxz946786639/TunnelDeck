package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// IssueInput is the frozen payload of a certificate_issue operation. It is
// validated at request time and never re-read from the HTTP request.
type IssueInput struct {
	CertificateType      string               `json:"certificate_type,omitempty"`
	ValidityHours        int                  `json:"validity_hours,omitempty"`
	ValidityDays         int                  `json:"validity_days,omitempty"`
	VpnCredentialMode    string               `json:"vpn_credential_mode,omitempty"`
	VpnPasswordHash      string               `json:"vpn_password_hash,omitempty"`
	VpnPasswordEncrypted string               `json:"vpn_password_encrypted,omitempty"`
	VpnPasswordSource    string               `json:"vpn_password_source,omitempty"`
	CommonName           string               `json:"common_name"`
	Purpose              string               `json:"purpose"`
	Policy               domain.RoutingPolicy `json:"policy"`
	FixedIP              string               `json:"fixed_ip,omitempty"`
	ActorID              *uuid.UUID           `json:"actor_id,omitempty"`
	CertificateAsset     IssueTarget          `json:"certificate"`
	RenewedFrom          *string              `json:"renewed_from_cn,omitempty"`
	Rotation             *string              `json:"rotation_from_cn,omitempty"`
	// RequestID links the issuance to an approved certificate request so the
	// generated one-time password can be delivered to the applicant.
	RequestID *uuid.UUID `json:"request_id,omitempty"`
	// PolicyRevisionID freezes an existing routing policy revision instead of
	// creating another policy snapshot for the same certificate.
	PolicyRevisionID      *uuid.UUID `json:"policy_revision_id,omitempty"`
	RequestedRouteCIDRs   []string   `json:"requested_route_cidrs,omitempty"`
	CoverageExceptionNote string     `json:"coverage_exception_note,omitempty"`
}

// IssueTarget selects certificate ownership at orchestration time.
type IssueTarget struct {
	New               bool       `json:"new"`
	ID                *uuid.UUID `json:"id,omitempty"`
	UserID            *uuid.UUID `json:"user_id,omitempty"`
	Name              string     `json:"name,omitempty"`
	Platform          string     `json:"platform,omitempty"`
	Note              string     `json:"note,omitempty"`
	DeviceDescription string     `json:"device_description,omitempty"`
}

const (
	StepValidate         = "validate"
	StepCertificateAsset = "certificate"
	StepQuota            = "quota"
	StepPolicy           = "policy"
	StepIP               = "ip"
	StepIssue            = "issue"
	StepVerify           = "verify"
	StepCCDWrite         = "ccd_write"
	StepCCDRead          = "ccd_read"
	StepCRL              = "crl"
	StepEnable           = "enable"
	StepVpnCredential    = "vpn_credential"
	StepAudit            = "audit"
)

var issueSteps = []string{
	StepValidate, StepCertificateAsset, StepQuota, StepPolicy, StepIP,
	StepIssue, StepVerify, StepCCDWrite, StepCCDRead, StepCRL,
	StepEnable, StepVpnCredential, StepAudit,
}

// ErrConfigNotReady marks an operation where the certificate was issued but
// the CCD write or read-back failed. The issued certificate is revoked as part
// of the compensating rollback and config download stays disabled.
var ErrConfigNotReady = errors.New("config not ready after certificate issuance")

// ErrIssuanceRolledBack marks an operation whose partially issued certificate
// and configuration were revoked after a later step failed.
var ErrIssuanceRolledBack = errors.New("certificate issuance rolled back after partial success")

var (
	errPolicyRevisionUnhealthy     = errors.New("policy revision is unhealthy")
	errPolicyRouteCoverageRequired = errors.New("policy route coverage required")
)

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
func (c *CertificateIssuer) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (result any, err error) {
	var in IssueInput
	if len(input) > 0 && string(input) != "null" {
		if unmarshalErr := json.Unmarshal(input, &in); unmarshalErr != nil {
			return nil, fmt.Errorf("operation input is invalid: %w", unmarshalErr)
		}
	}
	state := issueState{issuer: c, op: op, in: in}
	defer func() {
		if err == nil {
			if in.RequestID != nil {
				_ = c.Store.MarkRequestCredentialReady(ctx, *in.RequestID)
			}
			return
		}
		// A canceled worker context means the lease was lost or the process is
		// shutting down; another worker may still own/retry this operation, so
		// do not turn the certificate into a terminal failure here.
		if ctx.Err() != nil {
			return
		}
		assetID := state.certificate.ID
		if assetID == uuid.Nil && in.CertificateAsset.ID != nil {
			assetID = *in.CertificateAsset.ID
		}
		if assetID != uuid.Nil {
			_ = c.Store.SetCertificateAssetState(context.WithoutCancel(ctx), assetID, domain.CertificateAssetFailed)
		}
		if in.RequestID != nil {
			_ = c.Store.MarkCertificateRequestIssuanceFailed(context.WithoutCancel(ctx), *in.RequestID)
		}
	}()
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	in, err = NormalizeIssueInput(in)
	if err != nil {
		return nil, err
	}
	state.in = in
	if err := validateIssueInput(in); err != nil {
		return nil, err
	}
	if err := state.prepareVpnCredential(); err != nil {
		return nil, err
	}
	return state.run(ctx)
}

type issueState struct {
	issuer      *CertificateIssuer
	op          domain.Operation
	in          IssueInput
	certificate domain.CertificateAsset
	policy      domain.PolicyRevision
	cert        domain.CertificateVersion
	ip          string
	// The password plaintext is prepared before any PKI mutation, then
	// discarded after hashing. It never enters the operation input, result,
	// logs or audits.
	vpnUsername          string
	vpnPasswordHash      string
	vpnPasswordEncrypted string
	vpnPasswordSource    string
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
	if in.Purpose == string(domain.PurposeRecovery) && in.CertificateAsset.New {
		return errors.New("recovery cannot create a new certificate")
	}
	if in.CertificateType != "" && in.CertificateType != "normal" && in.CertificateType != "temp" {
		return errors.New("unsupported certificate type")
	}
	if in.CertificateType == "temp" {
		if !domain.IsTempCertificateCommonName(in.CommonName) {
			return errors.New("temporary certificate common name must be username-temp-6 alphanumeric characters")
		}
		if in.VpnCredentialMode != "auto" {
			return errors.New("temporary certificate requires an auto-generated password")
		}
		if in.PolicyRevisionID != nil {
			return errors.New("temporary certificate cannot override a policy revision")
		}
		if in.Policy.Mode != domain.PolicySplitTunnel {
			return errors.New("temporary certificate requires split tunnel policy")
		}
		if in.FixedIP != "" {
			return errors.New("temporary certificate cannot set a fixed IP")
		}
		if in.ValidityHours < 1 || in.ValidityHours > 720 {
			return errors.New("temporary certificate validity hours must be 1-720")
		}
	}
	return nil
}

// NormalizeIssueInput applies request-time defaults to an issuance payload.
func NormalizeIssueInput(in IssueInput) (IssueInput, error) {
	if in.CertificateType == "" {
		in.CertificateType = "normal"
	}
	if in.CertificateType != "normal" && in.CertificateType != "temp" {
		return in, errors.New("unsupported certificate type")
	}
	if in.CertificateType == "temp" {
		if in.ValidityHours < 1 || in.ValidityHours > 720 {
			return in, errors.New("临时证书有效期必须在 1–720 小时之间")
		}
		in.VpnCredentialMode = "auto"
		return in, nil
	}
	days, err := NormalizeValidityDays(in.ValidityDays)
	if err != nil {
		return in, err
	}
	in.ValidityDays = days
	mode, err := NormalizeIssueCredentialMode(in.VpnCredentialMode)
	if err != nil {
		return in, err
	}
	in.VpnCredentialMode = mode
	if mode == "manual" {
		if err := ValidateManualVpnPasswordHash(in.VpnPasswordHash); err != nil {
			return in, err
		}
	}
	return in, nil
}

// prepareVpnCredential produces the password hash and safe ciphertext before
// the certificate is issued. This makes a missing encryption key or an
// undecryptable manual password fail early, leaving the certificate unchanged.
func (st *issueState) prepareVpnCredential() error {
	if st.issuer.Auth == nil {
		return errors.New("vpn credential service is not configured")
	}
	var password, source, encrypted string
	if st.in.VpnCredentialMode == "manual" {
		source = "manual"
		encrypted = st.in.VpnPasswordEncrypted
		if encrypted == "" {
			return errors.New("encrypted initial password is required for manual issuance")
		}
		var err error
		password, err = st.issuer.Auth.DecryptVpnSecret(encrypted)
		if err != nil {
			return fmt.Errorf("initial password decrypt failed: %w", err)
		}
		if err := ValidateManualVpnPassword(password, st.issuer.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			return err
		}
	} else {
		source = "auto"
		var err error
		password, err = auth.GenerateVpnPassword()
		if err != nil {
			return fmt.Errorf("vpn credential generation failed: %w", err)
		}
		encrypted, err = st.issuer.Auth.EncryptVpnSecret(password)
		if err != nil {
			return fmt.Errorf("initial password encryption failed: %w", err)
		}
	}
	hash, err := st.issuer.Auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("vpn password hash failed: %w", err)
	}
	st.vpnPasswordHash = hash
	st.vpnPasswordEncrypted = encrypted
	st.vpnPasswordSource = source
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

	certificate, err := st.step(ctx, StepCertificateAsset, func() (any, error) {
		return st.resolveCertificateAsset(ctx)
	})
	if err != nil {
		return nil, err
	}
	st.certificate = certificate.(domain.CertificateAsset)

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
	if allocation, ok := ip.(map[string]any); ok {
		if address, ok := allocation["address"].(string); ok {
			st.ip = address
		}
	}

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
		"certificate_id": st.certificate.ID,
		"common_name":    st.cert.CommonName,
		"serial":         st.cert.Serial,
		"policy_id":      st.policy.ID,
		"config_ready":   configReady,
		"fixed_ip":       st.ip,
	}
	if st.vpnUsername != "" {
		// Only the username is reported here. The plaintext password is
		// delivered exclusively through the approved certificate request row and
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
		// has already marked the policy applied and the certificate config ready.
		if issued && !succeeded {
			st.rollback(ctx)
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
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.config_not_ready", "certificate", &st.certificate.ID, st.op.RequestID, "orchestrator", "failed", map[string]any{
			"common_name": st.in.CommonName,
			"stage":       "ccd_write",
		})
		return fmt.Errorf("%w: ccd write failed", ErrConfigNotReady)
	}

	if _, err := st.step(ctx, StepCCDRead, func() (any, error) {
		return st.readBackCCD(ctx)
	}); err != nil {
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.config_not_ready", "certificate", &st.certificate.ID, st.op.RequestID, "orchestrator", "failed", map[string]any{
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
		return st.storeVpnCredential(ctx)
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

func (st *issueState) resolveCertificateAsset(ctx context.Context) (domain.CertificateAsset, error) {
	target := st.in.CertificateAsset
	if target.ID != nil {
		certificate, err := st.issuer.Store.FindCertificateAsset(ctx, *target.ID)
		if err != nil {
			return domain.CertificateAsset{}, fmt.Errorf("certificate not found: %w", err)
		}
		if target.UserID != nil && (certificate.UserID == nil || *certificate.UserID != *target.UserID) {
			return domain.CertificateAsset{}, errors.New("certificate does not belong to the selected user")
		}
		if target.New {
			return domain.CertificateAsset{}, errors.New("existing certificate cannot be marked as new")
		}
		return certificate, nil
	}
	if !target.New {
		return domain.CertificateAsset{}, errors.New("certificate target is incomplete")
	}
	name := strings.TrimSpace(target.Name)
	if len(name) < 2 || len(name) > 64 {
		return domain.CertificateAsset{}, errors.New("certificate name must be 2-64 characters")
	}
	platform := target.Platform
	if platform == "" {
		platform = "other"
	}
	certificate := domain.CertificateAsset{
		ID:                uuid.New(),
		UserID:            target.UserID,
		Name:              name,
		Platform:          platform,
		State:             domain.CertificateAssetPending,
		DeviceDescription: target.DeviceDescription,
		Note:              target.Note,
	}
	created, err := st.issuer.Store.CreateCertificateAssetForOperation(ctx, certificate, st.op.ID, st.in.RequestID)
	if err != nil {
		return domain.CertificateAsset{}, fmt.Errorf("certificate creation failed: %w", err)
	}
	return created, nil
}

func (st *issueState) checkQuota(ctx context.Context) (any, error) {
	if st.certificate.UserID == nil {
		return map[string]any{"standalone": true}, nil
	}
	count, err := st.issuer.Store.CountOwnedCertificateAssetsForType(ctx, *st.certificate.UserID, st.in.CertificateType)
	if err != nil {
		return nil, err
	}
	settings := st.issuer.Store.SystemSettingsValue()
	limit := settings.CertificateAssetLimitPerUser
	if st.in.CertificateType == "temp" {
		limit = settings.TempCertLimitPerUser
	}
	if st.in.CertificateAsset.New && count > limit {
		return nil, fmt.Errorf("certificate quota exceeded: %d/%d", count, limit)
	}
	return map[string]any{"owned": count, "limit": limit}, nil
}

func (st *issueState) freezePolicy(ctx context.Context) (domain.PolicyRevision, error) {
	var revision domain.PolicyRevision
	if st.in.CertificateType == "temp" {
		settings := st.issuer.Store.SystemSettingsValue()
		if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
			return domain.PolicyRevision{}, errors.New("temporary certificate issuance is not configured")
		}
		policy := domain.RoutingPolicy{
			Mode:       domain.PolicySplitTunnel,
			RouteCIDRs: settings.TempCertAllowedRoutes,
			Source:     string(domain.PolicySourceTempCertConfig),
		}
		pool, err := st.issuer.Store.FindDefaultPool(ctx)
		if err != nil {
			return domain.PolicyRevision{}, err
		}
		vpnPrefix, _ := netip.ParsePrefix(strings.TrimSpace(pool.CIDR))
		// Temporary certificate routes are configured from the network-approved
		// routing ranges. Validate them against the current approval list again at
		// issuance time so stale configuration cannot bypass a later range change.
		defaults, err := st.issuer.Store.LatestNetworkDefaults(ctx)
		if err != nil {
			return domain.PolicyRevision{}, err
		}
		normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), nil, vpnPrefix.Masked())
		if err != nil {
			return domain.PolicyRevision{}, err
		}
		if existing, err := st.issuer.Store.FindPolicyRevisionByDigest(ctx, st.certificate.ID, normalized.CanonicalID); err == nil {
			return existing, nil
		}
		return st.issuer.Store.CreatePolicyRevision(ctx, store.IssuePolicyRevisionInput{
			CertificateID: st.certificate.ID,
			Mode:          normalized.Mode,
			RouteCIDRs:    normalized.RouteCIDRs,
			DNSServers:    normalized.DNSServers,
			BypassDHCP:    normalized.BypassDHCP,
			Inherited:     normalized.Inherited,
			Source:        domain.PolicySourceTempCertConfig,
			CanonicalID:   normalized.CanonicalID,
			CreatedBy:     st.in.ActorID,
		})
	}
	if st.in.PolicyRevisionID != nil {
		found, err := st.issuer.Store.FindPolicyRevisionByID(ctx, *st.in.PolicyRevisionID)
		if err != nil {
			return domain.PolicyRevision{}, fmt.Errorf("policy revision lookup failed: %w", err)
		}
		if found.CertificateID != st.certificate.ID {
			return domain.PolicyRevision{}, errors.New("policy revision does not belong to the certificate")
		}
		switch found.Result {
		case "pending", "applied", "":
		default:
			return domain.PolicyRevision{}, fmt.Errorf("policy revision is %s: %w", found.Result, errPolicyRevisionUnhealthy)
		}
		// A frozen revision is authoritative. Any policy payload in the request
		// is ignored so the UI cannot bypass the certificate's active policy.
		revision = found
	} else {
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
		pool, _ := st.issuer.Store.FindDefaultPool(ctx)
		vpnPrefix, _ := netip.ParsePrefix(strings.TrimSpace(pool.CIDR))
		normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), vpnPrefix.Masked())
		if err != nil {
			return domain.PolicyRevision{}, err
		}
		// Reuse an existing revision when the same policy is submitted again.
		// The UNIQUE(certificate_id, canonical_digest) index makes this safe.
		if existing, err := st.issuer.Store.FindPolicyRevisionByDigest(ctx, st.certificate.ID, normalized.CanonicalID); err == nil {
			revision = existing
		} else {
			created, err := st.issuer.Store.CreatePolicyRevision(ctx, store.IssuePolicyRevisionInput{
				CertificateID: st.certificate.ID,
				Mode:          normalized.Mode,
				RouteCIDRs:    normalized.RouteCIDRs,
				DNSServers:    normalized.DNSServers,
				BypassDHCP:    normalized.BypassDHCP,
				Inherited:     normalized.Inherited,
				Source:        source,
				CanonicalID:   normalized.CanonicalID,
				CreatedBy:     st.in.ActorID,
			})
			if err != nil {
				return domain.PolicyRevision{}, fmt.Errorf("policy revision failed: %w", err)
			}
			revision = created
		}
	}
	if len(st.in.RequestedRouteCIDRs) > 0 {
		coverage := domain.CompareRequestedRoutes(st.in.RequestedRouteCIDRs, domain.RoutingPolicy{
			Mode:       revision.Mode,
			RouteCIDRs: revision.RouteCIDRs,
			DNSServers: revision.DNSServers,
		})
		if coverage.Status == domain.RouteCoverageInvalid || domain.RouteCoverageRequiresReview(coverage.Status) {
			if strings.TrimSpace(st.in.CoverageExceptionNote) == "" {
				return domain.PolicyRevision{}, fmt.Errorf("%w: %s", errPolicyRouteCoverageRequired, coverage.Status)
			}
		}
	}
	return revision, nil
}
func (st *issueState) reserveIP(ctx context.Context) (any, error) {
	if st.in.FixedIP == "" {
		if existing, ok, err := st.issuer.Store.FindActiveIPAllocation(ctx, st.certificate.ID); err != nil {
			return nil, err
		} else if ok {
			return map[string]any{"address": existing, "kind": "existing"}, nil
		}
		return map[string]any{"address": nil, "kind": "dynamic"}, nil
	}
	address, err := st.issuer.Store.ReserveIPAllocation(ctx, st.certificate.ID, st.in.FixedIP)
	if err != nil {
		return nil, fmt.Errorf("fixed ip reservation failed: %w", err)
	}
	return map[string]any{"address": address, "kind": "fixed"}, nil
}

type agentIssueResult struct {
	CommonName  string    `json:"common_name"`
	Serial      string    `json:"serial"`
	Fingerprint string    `json:"fingerprint"`
	Output      string    `json:"output_digest"`
	NotBefore   time.Time `json:"not_before,omitempty"`
	NotAfter    time.Time `json:"not_after,omitempty"`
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
		result, err = st.issuer.Agent.RotateCertificate(ctx, st.op.RequestID, oldCN, st.in.CommonName, st.in.ValidityDays)
	case domain.PurposeRenew, domain.PurposeReissue, domain.PurposeRecovery:
		result, err = st.issuer.Agent.RenewCertificate(ctx, st.op.RequestID, st.in.CommonName, st.in.ValidityDays)
	default:
		if st.in.CertificateType == "temp" {
			target := time.Now().UTC().Add(time.Duration(st.in.ValidityHours) * time.Hour)
			result, err = st.issuer.Agent.IssueUntil(ctx, st.op.RequestID, st.in.CommonName, 1, target)
		} else {
			result, err = st.issuer.Agent.IssueCertificate(ctx, st.op.RequestID, st.in.CommonName, st.in.ValidityDays)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("certificate issuance failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	if err := validateAgentIssueResult(parsed, st.in.CommonName); err != nil {
		return nil, err
	}
	issuedAt := time.Now().UTC()
	notBefore := parsed.NotBefore
	if notBefore.IsZero() {
		notBefore = issuedAt
	}
	notAfter := parsed.NotAfter
	if st.in.CertificateType == "temp" {
		if notAfter.IsZero() {
			notAfter = issuedAt.Add(time.Duration(st.in.ValidityHours) * time.Hour)
		}
	} else if notAfter.IsZero() {
		notAfter = issuedAt.Add(time.Duration(st.in.ValidityDays) * 24 * time.Hour)
	}
	metadata := map[string]any{"purpose": st.in.Purpose, "fixed_ip": st.ip, "renewed_from_cn": st.in.RenewedFrom, "certificate_type": st.in.CertificateType}
	if st.in.CertificateType == "temp" {
		metadata["validity_hours"] = st.in.ValidityHours
	}
	record, err := st.issuer.Store.CreateCertificateRecord(ctx, store.IssueCertificateInput{CertificateID: st.certificate.ID,
		CommonName:     parsed.CommonName,
		Serial:         parsed.Serial,
		Fingerprint:    parsed.Fingerprint,
		IssuedPolicyID: st.policy.ID,
		OperationID:    st.op.ID,
		NotBefore:      notBefore,
		NotAfter:       notAfter,
		RenewedFromID:  nil,
		Metadata:       metadata,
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

func validateAgentIssueResult(result agentIssueResult, expectedCN string) error {
	if strings.TrimSpace(result.CommonName) == "" {
		return errors.New("certificate common name is missing")
	}
	if result.CommonName != expectedCN {
		return fmt.Errorf("certificate common name mismatch: expected %s, got %s", expectedCN, result.CommonName)
	}
	return nil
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
	routes := []string{}
	if st.policy.Mode == domain.PolicySplitTunnel {
		routes = append(routes, st.policy.RouteCIDRs...)
	}
	payload := map[string]any{
		"common_name": st.in.CommonName,
		"addresses":   []string{},
		"routes":      routes,
		"dns_servers": st.policy.DNSServers,
	}
	if st.ip != "" {
		payload["addresses"] = []string{st.ip}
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
	if st.policy.Mode == domain.PolicyFullTunnel && parsed.Content == "" {
		return map[string]any{"exists": true, "verified": true, "note": "full tunnel without push directives"}, nil
	}
	if st.policy.Mode == domain.PolicySplitTunnel {
		for _, route := range st.policy.RouteCIDRs {
			_, ipNet, err := net.ParseCIDR(route)
			if err != nil || ipNet == nil {
				return nil, fmt.Errorf("invalid policy route CIDR: %s", route)
			}
			_, bits := ipNet.Mask.Size()
			if bits != 32 {
				return nil, fmt.Errorf("unsupported non-IPv4 policy route CIDR: %s", route)
			}
			expected := "push \"route " + ipNet.IP.String() + " " + net.IP(ipNet.Mask).String() + "\""
			if !strings.Contains(parsed.Content, expected) {
				return nil, fmt.Errorf("ccd read-back does not contain route push directive: %s", expected)
			}
		}
	}
	if len(st.policy.DNSServers) > 0 && !strings.Contains(parsed.Content, "dhcp-option DNS") {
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
	if err := st.issuer.Store.SetCertificateAssetConfigReady(ctx, st.certificate.ID, true, st.in.CommonName); err != nil {
		return nil, err
	}
	if err := st.issuer.Store.SetCertificateAssetActivePolicy(ctx, st.certificate.ID, st.policy.ID); err != nil {
		return nil, err
	}
	if err := st.issuer.Store.MarkPolicyRevisionApplied(ctx, st.policy.ID); err != nil {
		return nil, err
	}
	return map[string]any{"config_ready": true}, nil
}

// storeVpnCredential persists the credential prepared before issuance. By the
// time this step runs, the certificate, CCD and CRL are already in place, so a
// database failure here triggers the same compensating revocation as any
// other failed issuance step.
func (st *issueState) storeVpnCredential(ctx context.Context) (any, error) {
	if st.vpnPasswordHash == "" || st.vpnPasswordEncrypted == "" {
		return nil, errors.New("prepared VPN credential is missing")
	}
	cred, err := st.issuer.Store.SetVpnCredentialInitial(ctx, st.certificate.ID, "", st.vpnPasswordHash, st.vpnPasswordEncrypted, st.vpnPasswordSource)
	if err != nil {
		return nil, fmt.Errorf("vpn credential update failed: %w", err)
	}
	st.vpnUsername = cred.Username
	if st.in.RequestID != nil {
		if err := st.issuer.Store.SetRequestVpnCredential(ctx, *st.in.RequestID, cred.Username, st.vpnPasswordEncrypted); err != nil {
			return nil, fmt.Errorf("certificate request credential delivery failed: %w", err)
		}
	}
	return map[string]any{"credential_id": cred.ID, "username": cred.Username, "password_status": cred.PasswordStatus, "request_delivery": st.in.RequestID != nil}, nil
}

// rollback revokes a partially issued certificate and removes the ready state
// that would otherwise make it usable. Rollback failures are deliberately
// non-fatal: the original failure is preserved and the operation is marked for
// manual recovery.
func (st *issueState) rollback(ctx context.Context) {
	rollbackCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := st.issuer.Agent.RevokeCertificate(rollbackCtx, st.op.RequestID, st.in.CommonName); err != nil {
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.rollback_revocation_failed", "certificate", &st.certificate.ID, st.op.RequestID, "orchestrator", "failed", map[string]any{"common_name": st.in.CommonName})
	}
	if _, err := st.issuer.Agent.GenerateAndPublishCRL(rollbackCtx, st.op.RequestID); err != nil {
		_ = st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.rollback_crl_failed", "certificate", &st.certificate.ID, st.op.RequestID, "orchestrator", "failed", nil)
	}
	_ = st.issuer.Store.MarkCertificateRevoked(ctx, st.in.CommonName)
	_ = st.issuer.Store.SetCertificateAssetConfigReady(rollbackCtx, st.certificate.ID, false, "")
	_ = st.issuer.Store.DisableVpnCredentialsForCertificateAsset(rollbackCtx, st.certificate.ID)
	_ = st.issuer.Store.MarkPolicyRevisionFailed(rollbackCtx, st.policy.ID)
	_ = st.issuer.Store.SetCertificateAssetState(rollbackCtx, st.certificate.ID, domain.CertificateAssetFailed)
}
func (st *issueState) writeAudit(ctx context.Context) (any, error) {
	err := st.issuer.Store.InsertAudit(ctx, st.in.ActorID, "certificate.issued", "certificate", &st.certificate.ID, st.op.RequestID, "orchestrator", "succeeded", map[string]any{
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
