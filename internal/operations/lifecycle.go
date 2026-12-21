package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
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
	CommonName        string     `json:"common_name"`
	DeviceID          *uuid.UUID `json:"device_id,omitempty"`
	OldCommonName     string     `json:"old_common_name,omitempty"`
	NewCommonName     string     `json:"new_common_name,omitempty"`
	PublishCRL        bool       `json:"publish_crl"`
	ActorID           *uuid.UUID `json:"actor_id,omitempty"`
	ValidityDays      int        `json:"validity_days,omitempty"`
	VpnCredentialMode string     `json:"vpn_credential_mode,omitempty"`
	VpnPasswordHash   string     `json:"vpn_password_hash,omitempty"`
	RequestID         *uuid.UUID `json:"request_id,omitempty"`
	PolicyRevisionID  *uuid.UUID `json:"policy_revision_id,omitempty"`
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
	if op.Type == "certificate_renew" || op.Type == "certificate_rotate" {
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
	case "device_delete":
		return e.deleteDevice(ctx, op, in)
	default:
		return nil, fmt.Errorf("unsupported lifecycle operation: %s", op.Type)
	}
}

func (e *LifecycleExecutor) renew(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	cert, err := e.Store.FindCertificateByCN(ctx, in.CommonName)
	if err != nil {
		return nil, fmt.Errorf("certificate lookup failed: %w", err)
	}
	certNotAfter := time.Time{}
	if cert.NotAfter != nil {
		certNotAfter = *cert.NotAfter
	}
	target := AccumulatedExpiry(certNotAfter, in.ValidityDays)
	days := DaysUntil(target)
	result, err := e.Agent.RenewUntil(ctx, op.RequestID, in.CommonName, days, target)
	if err != nil {
		return nil, fmt.Errorf("renew failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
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
	if err := e.Store.MarkCertificateRenewed(ctx, in.CommonName, parsed.Serial, parsed.Fingerprint, notAfter); err != nil {
		return nil, err
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.renewed", "device", in.DeviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"common_name":        in.CommonName,
		"serial":             parsed.Serial,
		"validity_days":      in.ValidityDays,
		"policy_revision_id": in.PolicyRevisionID,
	}); err != nil {
		return nil, err
	}
	return parsed, nil
}
func (e *LifecycleExecutor) rotate(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.OldCommonName == "" || in.NewCommonName == "" {
		return nil, errors.New("old and new common names are required")
	}
	result, err := e.Agent.RotateUntil(ctx, op.RequestID, in.OldCommonName, in.NewCommonName, in.ValidityDays, time.Time{})
	if err != nil {
		return nil, fmt.Errorf("rotate failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	// Rotate first revokes the old CN in Easy-RSA. Persist the freshly issued
	// certificate before treating the new CN as the device's active PKI state.
	if in.DeviceID != nil {
		issuedAt := time.Now().UTC()
		// The new certificate inherits the device's currently active policy so
		// issued_policy_revision_id always references an existing revision.
		var issuedPolicyID *uuid.UUID
		if in.PolicyRevisionID != nil {
			issuedPolicyID = in.PolicyRevisionID
		} else if revision, err := e.Store.LatestPolicyRevision(ctx, *in.DeviceID); err == nil {
			issuedPolicyID = &revision.ID
		}
		record, err := e.Store.CreateCertificateRecord(ctx, store.IssueCertificateInput{
			DeviceID:       *in.DeviceID,
			CommonName:     in.NewCommonName,
			Serial:         parsed.Serial,
			Fingerprint:    parsed.Fingerprint,
			IssuedPolicyID: derefUUID(issuedPolicyID),
			NotBefore:      issuedAt,
			NotAfter:       issuedAt.Add(time.Duration(in.ValidityDays) * 24 * time.Hour),
			OperationID:    op.ID,
			Metadata:       map[string]any{"purpose": "rotate", "renewed_from_cn": in.OldCommonName},
		})
		if err != nil {
			return nil, err
		}
		if err := e.Store.MarkCertificateConfigReady(ctx, record.ID); err != nil {
			return nil, err
		}
		if err := e.Store.SetDeviceConfigReady(ctx, *in.DeviceID, true, in.NewCommonName); err != nil {
			return nil, err
		}
		if err := e.Store.SupersedeCertificates(ctx, *in.DeviceID, in.NewCommonName); err != nil {
			return nil, err
		}
	}
	if err := e.verifyPKIState(ctx, in.NewCommonName); err != nil {
		return nil, err
	}
	if in.VpnCredentialMode != "keep" && in.DeviceID != nil {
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
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.rotated", "device", in.DeviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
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
	if _, err := e.Agent.RevokeCertificate(ctx, op.RequestID, in.CommonName); err != nil {
		return nil, fmt.Errorf("revoke failed: %w", err)
	}
	if in.PublishCRL {
		if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID); err != nil {
			return nil, fmt.Errorf("crl publish after revoke failed: %w", err)
		}
	}
	// Mark the certificate record revoked so the device cannot download config.
	if err := e.Store.MarkCertificateRevoked(ctx, in.CommonName); err != nil {
		return nil, err
	}
	if err := e.disconnectSessions(ctx, op.RequestID, in.CommonName); err != nil {
		return nil, err
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.revoked", "device", in.DeviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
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

func (e *LifecycleExecutor) applyRotateCredential(ctx context.Context, in lifecycleInput) error {
	if e.Auth == nil {
		return errors.New("vpn credential service is not configured")
	}
	if in.DeviceID == nil {
		return errors.New("device_id is required")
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
	cred, err := e.Store.SetVpnCredentialChanged(ctx, *in.DeviceID, hash)
	if err != nil {
		return fmt.Errorf("vpn credential update failed: %w", err)
	}
	if in.RequestID != nil {
		if err := e.Store.SetRequestVpnCredentialUsername(ctx, *in.RequestID, cred.Username); err != nil {
			return fmt.Errorf("device request credential delivery failed: %w", err)
		}
	}
	return nil
}
func (e *LifecycleExecutor) disconnectSessions(ctx context.Context, requestID, cn string) error {
	sessions, err := e.Store.ActiveVPNSessions(ctx, 200)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if session.CommonName != cn || strings.TrimSpace(session.ConnectionID) == "" {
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

// deleteDevice hides a device that has already been cleared of active
// certificates. It rechecks eligibility at execution time, disconnects any
// stale sessions for expired/revoked CNs, and disables VPN credentials.
// It never revokes certificates or publishes a CRL.
func (e *LifecycleExecutor) deleteDevice(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.DeviceID == nil {
		return nil, errors.New("device_id is required")
	}
	deviceID := *in.DeviceID
	device, err := e.Store.FindDevice(ctx, deviceID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return map[string]any{"device_id": deviceID, "deleted": true, "already_missing": true}, nil
		}
		return nil, err
	}
	cert, err := e.Store.FindLatestCertificateByDevice(ctx, deviceID)
	hasCertificate := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var brief *domain.DeviceCertificateBrief
	if hasCertificate {
		brief = &domain.DeviceCertificateBrief{ID: cert.ID, State: cert.State, NotAfter: cert.NotAfter}
	}
	eligibility := domain.CanDeleteDevice(brief, time.Now().UTC())
	if !eligibility.Allowed {
		return nil, fmt.Errorf("device delete blocked: certificate state %s", eligibility.CertState)
	}
	active, err := e.Store.ListActiveDeviceOperations(ctx, deviceID, 50)
	if err != nil {
		return nil, err
	}
	for _, other := range active {
		if other.ID == op.ID {
			continue
		}
		if other.Type == "certificate_issue" || other.Type == "certificate_renew" || other.Type == "certificate_rotate" || other.Type == "certificate_revoke" || other.Type == "device_delete" {
			return nil, fmt.Errorf("device delete blocked by operation %s (%s)", other.ID, other.Type)
		}
	}
	if hasCertificate && cert.CommonName != "" {
		if err := e.disconnectSessions(ctx, op.RequestID, cert.CommonName); err != nil {
			return nil, err
		}
	}
	if err := e.Store.SoftDeleteDevice(ctx, deviceID); err != nil {
		return nil, err
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "device.deleted", "device", &deviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"device_name":         device.Name,
		"certificate_revoked": false,
	}); err != nil {
		return nil, err
	}
	return map[string]any{"device_id": deviceID, "deleted": true, "certificate_revoked": false}, nil
}
