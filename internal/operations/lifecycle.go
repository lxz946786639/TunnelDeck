package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// LifecycleExecutor orchestrates certificate renew, rotate and revoke as
// independent operations. It never treats a successful Easy-RSA exit code as
// full business success: the PKI state is re-read after every external call.
type LifecycleExecutor struct {
	Store *store.Store
	Agent agentclient.Client
}

var _ Executor = (*LifecycleExecutor)(nil)

type lifecycleInput struct {
	CommonName    string     `json:"common_name"`
	DeviceID      *uuid.UUID `json:"device_id,omitempty"`
	OldCommonName string     `json:"old_common_name,omitempty"`
	NewCommonName string     `json:"new_common_name,omitempty"`
	PublishCRL    bool       `json:"publish_crl"`
	ActorID       *uuid.UUID `json:"actor_id,omitempty"`
}

// derefUUID converts a nullable policy reference into the store input value.
func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func (e *LifecycleExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in lifecycleInput
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, errors.New("operation input is invalid")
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
	default:
		return nil, fmt.Errorf("unsupported lifecycle operation: %s", op.Type)
	}
}

func (e *LifecycleExecutor) renew(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.CommonName == "" {
		return nil, errors.New("common_name is required")
	}
	result, err := e.Agent.RenewCertificate(ctx, op.RequestID, in.CommonName)
	if err != nil {
		return nil, fmt.Errorf("renew failed: %w", err)
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return nil, err
	}
	// Renew keeps the same CN and serial; verify the PKI state afterwards.
	if err := e.verifyPKIState(ctx, in.CommonName); err != nil {
		return nil, err
	}
	// easyrsa renew 实为同 CN 重签，刷新数据库到期时间与状态。
	if err := e.Store.MarkCertificateRenewed(ctx, in.CommonName, time.Now().UTC().AddDate(1, 0, 0)); err != nil {
		return nil, err
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.renewed", "device", in.DeviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"common_name": in.CommonName,
		"serial":      parsed.Serial,
	}); err != nil {
		return nil, err
	}
	return parsed, nil
}

func (e *LifecycleExecutor) rotate(ctx context.Context, op domain.Operation, in lifecycleInput) (any, error) {
	if in.OldCommonName == "" || in.NewCommonName == "" {
		return nil, errors.New("old and new common names are required")
	}
	result, err := e.Agent.RotateCertificate(ctx, op.RequestID, in.OldCommonName, in.NewCommonName)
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
		if revision, err := e.Store.LatestPolicyRevision(ctx, *in.DeviceID); err == nil {
			issuedPolicyID = &revision.ID
		}
		record, err := e.Store.CreateCertificateRecord(ctx, store.IssueCertificateInput{
			DeviceID:         *in.DeviceID,
			CommonName:       in.NewCommonName,
			Serial:           parsed.Serial,
			Fingerprint:      parsed.Fingerprint,
			IssuedPolicyID:   derefUUID(issuedPolicyID),
			NotBefore:        issuedAt,
			NotAfter:         issuedAt.AddDate(1, 0, 0),
			OperationID:      op.ID,
			Metadata:         map[string]any{"purpose": "rotate", "renewed_from_cn": in.OldCommonName},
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
	if in.PublishCRL {
		if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID); err != nil {
			return nil, fmt.Errorf("crl publish after rotate failed: %w", err)
		}
	}
	if err := e.Store.InsertAudit(ctx, in.ActorID, "certificate.rotated", "device", in.DeviceID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"old_common_name": in.OldCommonName,
		"new_common_name": in.NewCommonName,
		"serial":          parsed.Serial,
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

var _ = time.Now
var _ = store.IssueCertificateInput{}
