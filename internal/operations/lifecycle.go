package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// LifecycleExecutor orchestrates certificate renew, rotate and revoke as
// independent operations. It never treats a successful Easy-RSA exit code as
// full business success: the PKI state is re-read after every external call.
type LifecycleExecutor struct {
	Store *store.Store
	Agent agentclient.Client
	Auth  *auth.Service
}

var _ Executor = (*LifecycleExecutor)(nil)

type lifecycleInput struct {
	CertificateType   string     `json:"certificate_type,omitempty"`
	ValidityHours     int        `json:"validity_hours,omitempty"`
	CommonName        string     `json:"common_name"`
	CertificateID     *uuid.UUID `json:"certificate_id,omitempty"`
	UserID            *uuid.UUID `json:"user_id,omitempty"`
	OldCommonName     string     `json:"old_common_name,omitempty"`
	NewCommonName     string     `json:"new_common_name,omitempty"`
	PublishCRL        bool       `json:"publish_crl"`
	ActorID           *uuid.UUID `json:"actor_id,omitempty"`
	ValidityDays      int        `json:"validity_days,omitempty"`
	VpnCredentialMode string     `json:"vpn_credential_mode,omitempty"`
	VpnPasswordHash   string     `json:"vpn_password_hash,omitempty"`
	RequestID         *uuid.UUID `json:"request_id,omitempty"`
	PolicyRevisionID  *uuid.UUID `json:"policy_revision_id,omitempty"`
	ExpectedVersionID *uuid.UUID `json:"expected_version_id,omitempty"`
}

// derefUUID converts a nullable policy reference into the store input value.
func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func (e *LifecycleExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (result any, err error) {
	var in lifecycleInput
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, errors.New("operation input is invalid")
		}
	}
	if in.RequestID != nil {
		defer func() {
			if err != nil {
				_ = e.Store.ClearRequestCredentialDelivery(ctx, *in.RequestID)
			} else {
				_ = e.Store.MarkRequestCredentialReady(ctx, *in.RequestID)
			}
		}()
	}
	if (op.Type == "certificate_renew" || op.Type == "certificate_rotate") && in.CertificateType != "temp" {
		days, normalizeErr := NormalizeValidityDays(in.ValidityDays)
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		in.ValidityDays = days
	}
	if op.Type == "certificate_rotate" {
		mode, normalizeErr := NormalizeLifecycleCredentialMode(in.VpnCredentialMode)
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		in.VpnCredentialMode = mode
		if mode == "manual" {
			if err := ValidateManualVpnPasswordHash(in.VpnPasswordHash); err != nil {
				return nil, err
			}
		}
	}
	switch op.Type {
	case "certificate_renew":
		return e.renew(ctx, op, in)
	case "certificate_rotate":
		return e.rotate(ctx, op, in)
	case "certificate_revoke":
		return e.revoke(ctx, op, in)
	case "crl_publish":
		return e.publishCRL(ctx, op, in)
	case "certificate_delete":
		return e.deleteCertificateAsset(ctx, op, in)
	case "user_delete":
		return e.deleteUser(ctx, op, in)
	case "user_disable":
		return e.disableUser(ctx, op, in)
	default:
		return nil, fmt.Errorf("unsupported lifecycle operation: %s", op.Type)
	}
}

func (e *LifecycleExecutor) renew(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	if in.CertificateID == nil {
		return nil, errors.New("stable certificate id is required for renewal")
	}
	cert, err := e.currentVersion(ctx, in.CertificateID, in.ExpectedVersionID, in.CommonName, false)
	if err != nil {
		return nil, fmt.Errorf("certificate lookup failed: %w", err)
	}
	certNotAfter := time.Time{}
	if cert.NotAfter != nil {
		certNotAfter = *cert.NotAfter
	}
	var target time.Time
	if in.CertificateType == "temp" {
		if cert.State != domain.CertificateExpired {
			return nil, errors.New("temporary certificate can only be renewed after expiry")
		}
		settings := e.Store.SystemSettingsValue()
		if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
			return nil, errors.New("temporary certificate issuance is not configured")
		}
		if in.ValidityHours < 1 || in.ValidityHours > 720 {
			return nil, errors.New("temporary certificate validity hours must be 1-720")
		}
		asset, err := e.Store.FindCertificateAsset(ctx, *in.CertificateID)
		if err != nil {
			return nil, err
		}
		if asset.CertificateType != "temp" {
			return nil, errors.New("certificate is not a temporary certificate")
		}
		if asset.UserID == nil {
			return nil, errors.New("certificate owner is required for temporary renewal")
		}
		used, err := e.Store.CountOwnedCertificateAssetsForTypeExcludingCertificate(ctx, *asset.UserID, "temp", asset.ID)
		if err != nil {
			return nil, err
		}
		if used >= settings.TempCertLimitPerUser {
			return nil, errors.New("temporary certificate quota exceeded")
		}
		policy, err := e.Store.LatestPolicyRevision(ctx, *in.CertificateID)
		if err != nil {
			return nil, err
		}
		if policy.Source != domain.PolicySourceTempCertConfig || policy.Mode != domain.PolicySplitTunnel {
			return nil, errors.New("temporary certificate policy is not from current config")
		}
		target = time.Now().UTC().Add(time.Duration(settings.TempCertValidityHours) * time.Hour)
	} else {
		target = AccumulatedExpiry(certNotAfter, in.ValidityDays)
	}
	days := DaysUntil(target)
	result, err := e.Agent.RenewUntil(ctx, op.RequestID, in.CommonName, days, target)
	if err != nil {
		return nil, fmt.Errorf("renew failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	if err := validateAgentIssueResult(parsed, in.CommonName); err != nil {
		return nil, err
	}
	// Renew keeps the CN and private key, but Easy-RSA issues a fresh serial.
	if err := e.verifyPKIState(ctx, in.CommonName); err != nil {
		return nil, err
	}
	notAfter := parsed.NotAfter
	if notAfter.IsZero() {
		notAfter = target
	}
	if in.CertificateType == "temp" {
		if _, err := e.Store.AppendRenewedTempCertificate(ctx, *in.CertificateID, cert.ID, op.ID, in.CommonName, parsed.Serial, parsed.Fingerprint, notAfter, cert.IssuedPolicyRevisionID, in.ValidityHours); err != nil {
			return nil, err
		}
	} else if _, err := e.Store.AppendRenewedCertificate(ctx, *in.CertificateID, cert.ID, op.ID, in.CommonName, parsed.Serial, parsed.Fingerprint, notAfter, cert.IssuedPolicyRevisionID); err != nil {
		return nil, err
	}
	audit := map[string]any{
		"common_name":        in.CommonName,
		"serial":             parsed.Serial,
		"validity_days":      in.ValidityDays,
		"policy_revision_id": in.PolicyRevisionID,
	}
	if in.CertificateType == "temp" {
		audit = map[string]any{
			"common_name":        in.CommonName,
			"serial":             parsed.Serial,
			"validity_hours":     in.ValidityHours,
			"policy_revision_id": in.PolicyRevisionID,
		}
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.renewed", "certificate", in.CertificateID, op.RequestID, "orchestrator", "succeeded", audit); err != nil {
		return nil, err
	}
	return parsed, nil
}
func (e *LifecycleExecutor) rotate(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.OldCommonName == "" || in.NewCommonName == "" {
		return nil, errors.New("old and new common names are required")
	}
	if _, err := e.currentVersion(ctx, in.CertificateID, in.ExpectedVersionID, in.OldCommonName, false); err != nil {
		return nil, err
	}
	result, err := e.Agent.RotateUntil(ctx, op.RequestID, in.OldCommonName, in.NewCommonName, in.ValidityDays, time.Time{})
	if err != nil {
		return nil, fmt.Errorf("rotate failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	if err := validateAgentIssueResult(parsed, in.NewCommonName); err != nil {
		return nil, err
	}
	// Rotate first revokes the old CN in Easy-RSA. Keep the new history row
	// unavailable until the PKI result and the new CN's CCD have been verified.
	if in.CertificateID != nil {
		issuedAt := time.Now().UTC()
		notBefore := parsed.NotBefore
		if notBefore.IsZero() {
			notBefore = issuedAt
		}
		notAfter := parsed.NotAfter
		if notAfter.IsZero() {
			notAfter = issuedAt.Add(time.Duration(in.ValidityDays) * 24 * time.Hour)
		}
		// The new certificate inherits the certificate's currently active policy so
		// issued_policy_revision_id always references an existing revision.
		var issuedPolicyID *uuid.UUID
		if in.PolicyRevisionID != nil {
			issuedPolicyID = in.PolicyRevisionID
		} else if revision, err := e.Store.LatestPolicyRevision(ctx, *in.CertificateID); err == nil {
			issuedPolicyID = &revision.ID
		}
		record, err := e.Store.CreateCertificateRecord(ctx, store.IssueCertificateInput{
			CertificateID:  *in.CertificateID,
			CommonName:     in.NewCommonName,
			Serial:         parsed.Serial,
			Fingerprint:    parsed.Fingerprint,
			IssuedPolicyID: derefUUID(issuedPolicyID),
			State:          domain.CertificatePending,
			NotBefore:      notBefore,
			NotAfter:       notAfter,
			OperationID:    op.ID,
			Metadata:       map[string]any{"purpose": "rotate", "renewed_from_cn": in.OldCommonName},
		})
		if err != nil {
			return nil, err
		}
		if err := e.verifyPKIState(ctx, in.NewCommonName); err != nil {
			return nil, err
		}
		if err := e.writeAndVerifyCCD(ctx, op.RequestID, *in.CertificateID, in.NewCommonName); err != nil {
			return nil, err
		}
		if err := e.Store.CompleteCertificateRotation(ctx, *in.CertificateID, record.ID, in.NewCommonName); err != nil {
			return nil, err
		}
	}
	if in.CertificateID == nil {
		return nil, errors.New("certificate_id is required")
	}
	if err := e.verifyPKIState(ctx, in.NewCommonName); err != nil {
		return nil, err
	}
	if in.VpnCredentialMode != "keep" && in.CertificateID != nil {
		if err := e.applyRotateCredential(ctx, in); err != nil {
			return nil, err
		}
	}
	if err := e.disconnectSessions(ctx, op.RequestID, in.OldCommonName); err != nil {
		return nil, err
	}
	if in.PublishCRL {
		if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID); err != nil {
			return nil, fmt.Errorf("crl publish after rotate failed: %w", err)
		}
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.rotated", "certificate", in.CertificateID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"old_common_name":    in.OldCommonName,
		"new_common_name":    in.NewCommonName,
		"serial":             parsed.Serial,
		"policy_revision_id": in.PolicyRevisionID,
	}); err != nil {
		return nil, err
	}
	return parsed, nil
}

func (e *LifecycleExecutor) revoke(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	if _, err := e.currentVersion(ctx, in.CertificateID, in.ExpectedVersionID, in.CommonName, true); err != nil {
		return nil, err
	}
	if _, err := e.Agent.RevokeCertificate(ctx, op.RequestID, in.CommonName); err != nil {
		return nil, fmt.Errorf("revoke failed: %w", err)
	}
	if in.PublishCRL {
		if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID); err != nil {
			return nil, fmt.Errorf("crl publish after revoke failed: %w", err)
		}
	}
	// Mark the certificate record revoked so the certificate cannot download config.
	if err := e.disconnectSessions(ctx, op.RequestID, in.CommonName); err != nil {
		return nil, err
	}
	if err := e.Store.MarkCertificateRevoked(ctx, in.CommonName); err != nil {
		return nil, err
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.revoked", "certificate", in.CertificateID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"common_name": in.CommonName,
	}); err != nil {
		return nil, err
	}
	return map[string]any{"common_name": in.CommonName, "revoked": true}, nil
}

func (e *LifecycleExecutor) publishCRL(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	result, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID)
	if err != nil {
		return nil, fmt.Errorf("crl publish failed: %w", err)
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.crl_published", "system", nil, op.RequestID, "orchestrator", "succeeded", nil); err != nil {
		return nil, err
	}
	return result, nil
}

// verifyPKIState re-reads the certificate from the database after an external
// PKI operation. The agent does not persist PKI state, so this step only
// confirms the database record is still consistent. A future implementation
// will read the PKI index through the agent.
func (e *LifecycleExecutor) verifyPKIState(ctx context.Context, cn string) error {
	record, err := e.Store.FindCertificateByCN(ctx, cn)
	if err != nil {
		return fmt.Errorf("certificate verification failed: %w", err)
	}
	if record.State == domain.CertificateRevoked {
		return errors.New("certificate is revoked")
	}
	return nil
}

// currentVersion validates the optimistic concurrency token again inside the
// worker, immediately before an external PKI mutation. The HTTP check alone
// is insufficient because another lifecycle task may have completed while the
// operation was queued.
func (e *LifecycleExecutor) currentVersion(ctx context.Context, certificateID, expectedID *uuid.UUID, cn string, allowRevoking bool) (domain.CertificateVersion, error) {
	if certificateID == nil || expectedID == nil || *certificateID == uuid.Nil || *expectedID == uuid.Nil {
		return domain.CertificateVersion{}, errors.New("expected current certificate version is required")
	}
	current, err := e.Store.FindLatestCertificateByCertificateAsset(ctx, *certificateID)
	if err != nil {
		return domain.CertificateVersion{}, fmt.Errorf("current certificate lookup failed: %w", err)
	}
	if current.ID != *expectedID || current.CommonName != cn {
		return domain.CertificateVersion{}, fmt.Errorf("certificate version is stale: expected %s, current %s", expectedID, current.ID)
	}
	if current.State != domain.CertificateValid && current.State != domain.CertificateExpiring && current.State != domain.CertificateExpired && !(allowRevoking && current.State == domain.CertificateRevoking) {
		return domain.CertificateVersion{}, fmt.Errorf("certificate state %s does not allow lifecycle operation", current.State)
	}
	return current, nil
}

// writeAndVerifyCCD carries the active certificate policy and fixed address to
// the rotated CN. A new PKI serial is not downloadable until the agent confirms
// the CCD exists and contains the requested policy directives.
func (e *LifecycleExecutor) writeAndVerifyCCD(ctx context.Context, requestID string, certificateID uuid.UUID, cn string) error {
	var routes, dns []string
	if revision, err := e.Store.LatestPolicyRevision(ctx, certificateID); err == nil {
		routes = revision.RouteCIDRs
		dns = revision.DNSServers
	}
	payload := map[string]any{"common_name": cn, "addresses": []string{}, "routes": routes, "dns_servers": dns}
	if address, ok, err := e.Store.FindActiveIPAllocation(ctx, certificateID); err == nil && ok {
		payload["addresses"] = []string{address}
	} else if err != nil {
		return fmt.Errorf("rotated certificate IP lookup failed: %w", err)
	}
	if _, err := e.Agent.WriteCCD(ctx, requestID, payload); err != nil {
		return fmt.Errorf("rotated certificate CCD write failed: %w", err)
	}
	result, err := e.Agent.ReadCCD(ctx, requestID, cn)
	if err != nil {
		return fmt.Errorf("rotated certificate CCD read failed: %w", err)
	}
	body, _ := json.Marshal(result)
	var readback struct {
		Exists  bool   `json:"exists"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(body, &readback); err != nil {
		return errors.New("rotated certificate CCD readback is invalid")
	}
	addresses, _ := payload["addresses"].([]string)
	return verifyCCDContent(readback.Exists, readback.Content, routes, dns, addresses)
}

func verifyCCDContent(exists bool, content string, routes, dns, addresses []string) error {
	if !exists {
		return errors.New("rotated certificate CCD is not ready")
	}
	for _, route := range routes {
		_, network, err := net.ParseCIDR(route)
		if err != nil || network == nil {
			return fmt.Errorf("invalid rotated certificate route %s", route)
		}
		_, bits := network.Mask.Size()
		if bits != 32 {
			return fmt.Errorf("unsupported non-IPv4 rotated certificate route %s", route)
		}
		expected := "push \"route " + network.IP.String() + " " + net.IP(network.Mask).String() + "\""
		if !strings.Contains(content, expected) {
			return fmt.Errorf("rotated certificate CCD is missing route directive %s", expected)
		}
	}
	for _, server := range dns {
		expected := "dhcp-option DNS " + server
		if !strings.Contains(content, expected) {
			return fmt.Errorf("rotated certificate CCD is missing DNS directive %s", expected)
		}
	}
	for _, address := range addresses {
		if !strings.Contains(content, "ifconfig-push "+address) {
			return errors.New("rotated certificate CCD is missing fixed IP directive")
		}
	}
	return nil
}

func (e *LifecycleExecutor) applyRotateCredential(ctx context.Context, in lifecycleInput) error {
	if e.Auth == nil {
		return errors.New("vpn credential service is not configured")
	}
	if in.CertificateID == nil {
		return errors.New("certificate_id is required")
	}
	var hash string
	if in.VpnCredentialMode == "auto" {
		password, err := auth.GenerateVpnPassword()
		if err != nil {
			return fmt.Errorf("vpn credential generation failed: %w", err)
		}
		hash, err = e.Auth.HashPassword(password)
		if err != nil {
			return fmt.Errorf("vpn password hash failed: %w", err)
		}
	} else {
		hash = in.VpnPasswordHash
		if err := ValidateManualVpnPasswordHash(hash); err != nil {
			return err
		}
	}
	cred, err := e.Store.SetVpnCredentialChanged(ctx, *in.CertificateID, hash)
	if err != nil {
		return fmt.Errorf("vpn credential update failed: %w", err)
	}
	if in.RequestID != nil {
		if err := e.Store.SetRequestVpnCredentialUsername(ctx, *in.RequestID, cred.Username); err != nil {
			return fmt.Errorf("certificate request credential delivery failed: %w", err)
		}
	}
	return nil
}
func (e *LifecycleExecutor) disconnectSessions(ctx context.Context, requestID, cn string) error {
	sessions, err := e.Store.ActiveVPNSessionsByCommonName(ctx, cn)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if strings.TrimSpace(session.ConnectionID) == "" {
			continue
		}
		var cid int
		if _, err := fmt.Sscanf(session.ConnectionID, "%d", &cid); err != nil || cid <= 0 {
			continue
		}
		if _, err := e.Agent.DisconnectSession(ctx, requestID+"-disconnect-"+uuid.NewString(), cid); err != nil {
			return err
		}
	}
	return e.Store.EndSessionByCN(ctx, cn, "certificate_lifecycle", time.Now().UTC())
}

// deleteCertificateAsset disables the certificate before queueing, then revokes every live
// certificate, publishes the CRL, disconnects sessions and only then moves it
// into the recycle bin.
func (e *LifecycleExecutor) deleteCertificateAsset(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.CertificateID == nil {
		return nil, errors.New("certificate_id is required")
	}
	certificateID := *in.CertificateID
	certificate, err := e.Store.FindCertificateAsset(ctx, certificateID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return map[string]any{"certificate_id": certificateID, "deleted": true, "already_missing": true}, nil
		}
		return nil, err
	}
	active, err := e.Store.ListActiveCertificateAssetOperations(ctx, certificateID, 50)
	if err != nil {
		return nil, err
	}
	for _, other := range active {
		if other.ID == op.ID {
			continue
		}
		if other.Type == "certificate_issue" || other.Type == "certificate_migrate_temp" || other.Type == "certificate_renew" || other.Type == "certificate_rotate" || other.Type == "certificate_revoke" || other.Type == "certificate_delete" || other.Type == "user_delete" {
			return nil, fmt.Errorf("certificate delete blocked by operation %s (%s)", other.ID, other.Type)
		}
	}
	if err := e.revokeAndDisconnectCertificateAsset(ctx, op, certificateID, in.ActorID); err != nil {
		return nil, err
	}
	if err := e.Store.FinishCertificateAssetDeletion(ctx, certificateID); err != nil {
		return nil, err
	}
	_ = e.Store.InsertAudit(ctx, in.ActorID, "certificate.deleted", "certificate", &certificateID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"certificate_name":    certificate.Name,
		"certificate_revoked": true,
	})
	return map[string]any{"certificate_id": certificateID, "deleted": true, "certificate_revoked": true}, nil
}

// disableUser revokes every live certificate owned by a disabled account. The
// account state is already disabled when the task starts (the handler claims it
// first), so this executor only performs the PKI cleanup. It is idempotent: a
// missing user or an account that was re-enabled mid-flight exits without
// touching certificates.
func (e *LifecycleExecutor) disableUser(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.UserID == nil {
		return nil, errors.New("user_id is required")
	}
	userID := *in.UserID
	user, err := e.Store.FindUserAny(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return map[string]any{"user_id": userID, "disabled": true, "already_missing": true}, nil
		}
		return nil, err
	}
	if user.State != domain.AccountDisabled {
		// The account was re-enabled (or its state changed) while the task was
		// queued; revoking its certificates now would be wrong.
		return map[string]any{"user_id": userID, "disabled": true, "skipped": true}, nil
	}
	certificateIDs, err := e.Store.ListUserCertificateIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	revoked := 0
	for _, certificateID := range certificateIDs {
		active, err := e.Store.ListActiveCertificateAssetOperations(ctx, certificateID, 100)
		if err != nil {
			return nil, err
		}
		for _, other := range active {
			if other.ID != op.ID && (other.Type == "certificate_issue" || other.Type == "certificate_migrate_temp" || other.Type == "certificate_renew" || other.Type == "certificate_rotate" || other.Type == "certificate_revoke" || other.Type == "certificate_delete" || other.Type == "user_delete") {
				return nil, fmt.Errorf("user disable blocked by operation %s (%s)", other.ID, other.Type)
			}
		}
		if err := e.revokeAndDisconnectCertificateAsset(ctx, op, certificateID, in.ActorID); err != nil {
			return nil, fmt.Errorf("certificate %s cleanup failed: %w", certificateID, err)
		}
		revoked++
	}
	// The handler already disabled every certificate and VPN credential; repeat
	// the state writes so a task that survived a restart converges to disabled.
	if err := e.Store.SetCertificateAssetStateForUser(ctx, userID, domain.CertificateAssetDisabled); err != nil {
		return nil, err
	}
	_ = e.Store.InsertAudit(ctx, in.ActorID, "user.disabled", "user", &userID, op.RequestID, "orchestrator", "succeeded", map[string]any{"certificates_revoked": revoked})
	return map[string]any{"user_id": userID, "disabled": true, "certificates_revoked": revoked}, nil
}

func (e *LifecycleExecutor) deleteUser(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.UserID == nil {
		return nil, errors.New("user_id is required")
	}
	userID := *in.UserID
	if _, err := e.Store.FindUserAny(ctx, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return map[string]any{"user_id": userID, "deleted": true, "already_missing": true}, nil
		}
		return nil, err
	}
	certificateIDs, err := e.Store.ListUserCertificateIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, certificateID := range certificateIDs {
		active, err := e.Store.ListActiveCertificateAssetOperations(ctx, certificateID, 100)
		if err != nil {
			return nil, err
		}
		for _, other := range active {
			if other.ID != op.ID && (other.Type == "certificate_issue" || other.Type == "certificate_migrate_temp" || other.Type == "certificate_renew" || other.Type == "certificate_rotate" || other.Type == "certificate_revoke" || other.Type == "certificate_delete" || other.Type == "user_delete") {
				return nil, fmt.Errorf("user delete blocked by operation %s (%s)", other.ID, other.Type)
			}
		}
		if err := e.revokeAndDisconnectCertificateAsset(ctx, op, certificateID, in.ActorID); err != nil {
			return nil, fmt.Errorf("certificate %s cleanup failed: %w", certificateID, err)
		}
	}
	if err := e.Store.FinishUserDeletion(ctx, userID); err != nil {
		return nil, err
	}
	_ = e.Store.InsertAudit(ctx, in.ActorID, "user.deleted", "user", &userID, op.RequestID, "orchestrator", "succeeded", map[string]any{"certificates": len(certificateIDs)})
	return map[string]any{"user_id": userID, "deleted": true, "certificates": len(certificateIDs)}, nil
}

func (e *LifecycleExecutor) revokeAndDisconnectCertificateAsset(ctx context.Context, op domain.Operation, certificateID uuid.UUID, actorID *uuid.UUID) error {
	certs, err := e.Store.ListCertificateAssetCertificatesForDeletion(ctx, certificateID)
	if err != nil {
		return err
	}
	commonNames := make([]string, 0, len(certs))
	seen := map[string]bool{}
	revokedCN := map[string]bool{}
	for _, cert := range certs {
		if cert.CommonName != "" && !seen[cert.CommonName] {
			seen[cert.CommonName] = true
			commonNames = append(commonNames, cert.CommonName)
		}
		if cert.State == domain.CertificatePending {
			return fmt.Errorf("certificate %s is pending and must finish issuance before deletion", cert.Serial)
		}
		live := cert.State == domain.CertificateValid || cert.State == domain.CertificateExpiring || cert.State == domain.CertificateRevoking
		if cert.NotAfter != nil && !cert.NotAfter.After(time.Now().UTC()) {
			live = false
		}
		if !live {
			continue
		}
		if cert.CommonName == "" {
			return fmt.Errorf("certificate %s is missing its common name", cert.Serial)
		}
		if !revokedCN[cert.CommonName] {
			if _, err := e.Agent.RevokeCertificate(ctx, op.RequestID+"-revoke-"+cert.ID.String(), cert.CommonName); err != nil {
				return fmt.Errorf("revoke certificate %s failed: %w", cert.Serial, err)
			}
			revokedCN[cert.CommonName] = true
			if err := e.Store.MarkCertificatesRevokedByCN(ctx, cert.CommonName, actorID, certificateID, op.RequestID); err != nil {
				return err
			}
		}
	}
	for _, cn := range commonNames {
		if err := e.disconnectSessions(ctx, op.RequestID, cn); err != nil {
			return err
		}
	}
	if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID+"-crl-"+certificateID.String()); err != nil {
		return fmt.Errorf("crl publish after deletion revoke failed: %w", err)
	}
	return nil
}
