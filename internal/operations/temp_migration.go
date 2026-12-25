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

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// TempCertificateMigrator rebuilds a legacy temporary certificate under the
// unified <username>-temp-<6 alphanumeric> identity. It is a system-only
// operation queued at API startup and never exposed through a mutation API.
type TempCertificateMigrator struct {
	Store *store.Store
	Agent agentclient.Client
	Auth  *auth.Service
}

var _ Executor = (*TempCertificateMigrator)(nil)

func (e *TempCertificateMigrator) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in store.TempCertificateMigrationInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("temp certificate migration input is invalid: %w", err)
	}
	if in.CertificateID == uuid.Nil || in.UserID == uuid.Nil || in.RequestID == uuid.Nil {
		return nil, errors.New("temp certificate migration input is incomplete")
	}
	if in.OldCommonName == "" || in.NewCommonName == "" || in.OldCommonName == in.NewCommonName {
		return nil, errors.New("temp certificate migration names are invalid")
	}
	if !domain.IsTempCertificateCommonName(in.NewCommonName) {
		return nil, errors.New("temp certificate migration target name is invalid")
	}
	settings := e.Store.SystemSettingsValue()
	if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
		return nil, errors.New("temporary certificate issuance is not configured")
	}
	hours := settings.TempCertValidityHours
	if hours < 1 || hours > 720 {
		return nil, errors.New("temporary certificate validity hours must be 1-720")
	}

	asset, err := e.Store.FindCertificateAsset(ctx, in.CertificateID)
	if err != nil {
		return nil, fmt.Errorf("temp certificate migration asset lookup failed: %w", err)
	}
	if asset.CertificateType != "temp" || asset.UserID == nil || *asset.UserID != in.UserID {
		return nil, errors.New("temp certificate migration target is invalid")
	}
	if asset.State != domain.CertificateAssetActive && asset.State != domain.CertificateAssetExpiring {
		return nil, errors.New("temp certificate migration target is not active")
	}

	latest, err := e.Store.FindLatestCertificateByCertificateAsset(ctx, in.CertificateID)
	if err != nil {
		return nil, fmt.Errorf("temp certificate migration version lookup failed: %w", err)
	}
	alreadyCompleted := asset.CurrentCN == in.NewCommonName && latest.CommonName == in.NewCommonName &&
		latest.State == domain.CertificateValid && latest.OperationID != nil && *latest.OperationID == op.ID

	if !alreadyCompleted {
		if domain.IsTempCertificateCommonName(in.OldCommonName) {
			return nil, errors.New("temp certificate migration source already uses the new naming rule")
		}
		user, err := e.Store.FindUser(ctx, in.UserID)
		if err != nil {
			return nil, fmt.Errorf("temp certificate migration owner lookup failed: %w", err)
		}
		if user.State != domain.AccountActive && user.State != domain.AccountFirstLogin && user.State != domain.AccountExpiring {
			return nil, errors.New("temp certificate migration owner is not active")
		}
		if user.ValidUntil != nil && !user.ValidUntil.After(time.Now().UTC()) {
			return nil, errors.New("temp certificate migration owner is expired")
		}
		active, err := e.Store.ListActiveCertificateAssetOperations(ctx, in.CertificateID, 50)
		if err != nil {
			return nil, err
		}
		for _, other := range active {
			if other.ID != op.ID {
				return nil, fmt.Errorf("temp certificate migration blocked by operation %s (%s)", other.ID, other.Type)
			}
		}
		if asset.CurrentCN != in.OldCommonName {
			return nil, errors.New("temp certificate migration source identity changed")
		}
		if latest.CommonName != in.OldCommonName || !legacyTempVersionEligible(latest.State) {
			return nil, errors.New("temp certificate migration source version is not eligible")
		}

		policy, err := e.migrationPolicy(ctx, asset.ID, settings)
		if err != nil {
			return nil, fmt.Errorf("temp certificate migration policy failed: %w", err)
		}
		target := time.Now().UTC().Add(time.Duration(hours) * time.Hour)
		parsed, err := e.issueMigratedCertificate(ctx, op, in, target)
		if err != nil {
			return nil, err
		}
		if err := e.writeMigrationCCD(ctx, op, in, policy); err != nil {
			return nil, err
		}
		if e.Auth == nil {
			return nil, errors.New("vpn credential service is not configured")
		}
		password, err := auth.GenerateVpnPassword()
		if err != nil {
			return nil, fmt.Errorf("vpn credential generation failed: %w", err)
		}
		hash, err := e.Auth.HashPassword(password)
		if err != nil {
			return nil, fmt.Errorf("vpn password hash failed: %w", err)
		}
		encrypted, err := e.Auth.EncryptVpnSecret(password)
		if err != nil {
			return nil, fmt.Errorf("initial password encryption failed: %w", err)
		}
		notBefore := parsed.NotBefore
		if notBefore.IsZero() {
			notBefore = time.Now().UTC()
		}
		notAfter := parsed.NotAfter
		if notAfter.IsZero() {
			notAfter = target
		}
		if err := e.Store.CompleteTempCertificateMigration(ctx, store.TempCertificateMigrationCompletion{
			CertificateID:     in.CertificateID,
			UserID:            in.UserID,
			OldCommonName:     in.OldCommonName,
			NewCommonName:     in.NewCommonName,
			NewVersionID:      uuid.New(),
			OperationID:       op.ID,
			Serial:            parsed.Serial,
			Fingerprint:       parsed.Fingerprint,
			NotBefore:         notBefore,
			NotAfter:          notAfter,
			PolicyID:          policy.ID,
			Policy:            domain.RoutingPolicy{Mode: policy.Mode, RouteCIDRs: policy.RouteCIDRs, DNSServers: policy.DNSServers, BypassDHCP: policy.BypassDHCP, Inherited: policy.Inherited, Source: string(policy.Source), Schema: policy.SchemaVersion},
			RequestID:         in.RequestID,
			PasswordHash:      hash,
			PasswordEncrypted: encrypted,
			PasswordSource:    "auto",
			Metadata: map[string]any{
				"purpose":           "temp_migration",
				"certificate_type":  "temp",
				"validity_hours":    hours,
				"migrated_from_cn":  in.OldCommonName,
				"migration_request": in.RequestID.String(),
			},
		}); err != nil {
			return nil, fmt.Errorf("temp certificate migration commit failed: %w", err)
		}
	}

	if err := e.revokeAndDisconnectLegacy(ctx, op, in.OldCommonName); err != nil {
		return nil, err
	}
	if _, err := e.Agent.GenerateAndPublishCRL(ctx, op.RequestID+"-crl"); err != nil {
		return nil, fmt.Errorf("temp certificate migration CRL publish failed: %w", err)
	}
	_ = e.Store.InsertAudit(ctx, nil, "certificate.temp_migration_completed", "certificate", &in.CertificateID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"old_common_name": in.OldCommonName,
		"new_common_name": in.NewCommonName,
		"request_id":      in.RequestID,
		"validity_hours":  hours,
	})
	return map[string]any{
		"certificate_id":  in.CertificateID,
		"old_common_name": in.OldCommonName,
		"new_common_name": in.NewCommonName,
		"request_id":      in.RequestID,
		"validity_hours":  hours,
		"migrated":        true,
	}, nil
}

func legacyTempVersionEligible(state domain.CertificateState) bool {
	return state == domain.CertificateValid || state == domain.CertificateExpiring || state == domain.CertificateExpired
}

func (e *TempCertificateMigrator) migrationPolicy(ctx context.Context, certificateID uuid.UUID, settings store.SystemSettings) (domain.PolicyRevision, error) {
	if revision, err := e.Store.LatestPolicyRevision(ctx, certificateID); err == nil {
		return revision, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.PolicyRevision{}, err
	}
	policy := domain.RoutingPolicy{
		Mode:       domain.PolicySplitTunnel,
		RouteCIDRs: settings.TempCertAllowedRoutes,
		Source:     string(domain.PolicySourceTempCertConfig),
		Schema:     1,
	}
	pool, err := e.Store.FindDefaultPool(ctx)
	if err != nil {
		return domain.PolicyRevision{}, err
	}
	vpnPrefix, _ := netip.ParsePrefix(strings.TrimSpace(pool.CIDR))
	normalized, err := policy.Normalize(nil, nil, vpnPrefix.Masked())
	if err != nil {
		return domain.PolicyRevision{}, err
	}
	if existing, err := e.Store.FindPolicyRevisionByDigest(ctx, certificateID, normalized.CanonicalID); err == nil {
		return existing, nil
	}
	return e.Store.CreatePolicyRevision(ctx, store.IssuePolicyRevisionInput{
		CertificateID: certificateID,
		Mode:          normalized.Mode,
		RouteCIDRs:    normalized.RouteCIDRs,
		DNSServers:    normalized.DNSServers,
		BypassDHCP:    normalized.BypassDHCP,
		Inherited:     normalized.Inherited,
		Source:        domain.PolicySourceTempCertConfig,
		CanonicalID:   normalized.CanonicalID,
	})
}

func (e *TempCertificateMigrator) issueMigratedCertificate(ctx context.Context, op domain.Operation, in store.TempCertificateMigrationInput, target time.Time) (agentIssueResult, error) {
	result, err := e.Agent.IssueUntil(ctx, op.RequestID+"-issue", in.NewCommonName, 1, target)
	if err != nil {
		// A previous attempt may have issued the new CN but failed before the
		// database switch. RenewUntil adopts that existing key/certificate with
		// the same exact target expiry, making retries safe.
		renewed, renewErr := e.Agent.RenewUntil(ctx, op.RequestID+"-adopt", in.NewCommonName, 1, target)
		if renewErr != nil {
			return agentIssueResult{}, fmt.Errorf("temp certificate migration issue failed: %w", err)
		}
		result = renewed
	}
	parsed, err := parseIssueResult(result)
	if err != nil {
		return agentIssueResult{}, err
	}
	if err := validateAgentIssueResult(parsed, in.NewCommonName); err != nil {
		return agentIssueResult{}, err
	}
	return parsed, nil
}

func (e *TempCertificateMigrator) writeMigrationCCD(ctx context.Context, op domain.Operation, in store.TempCertificateMigrationInput, policy domain.PolicyRevision) error {
	addresses := []string{}
	if address, ok, err := e.Store.FindActiveIPAllocation(ctx, in.CertificateID); err != nil {
		return err
	} else if ok {
		addresses = append(addresses, address)
	}
	routes := []string{}
	if policy.Mode == domain.PolicySplitTunnel {
		routes = append(routes, policy.RouteCIDRs...)
	}
	payload := map[string]any{
		"common_name": in.NewCommonName,
		"addresses":   addresses,
		"routes":      routes,
		"dns_servers": policy.DNSServers,
	}
	if _, err := e.Agent.WriteCCD(ctx, op.RequestID+"-ccd-write", payload); err != nil {
		return fmt.Errorf("temp certificate migration CCD write failed: %w", err)
	}
	result, err := e.Agent.ReadCCD(ctx, op.RequestID+"-ccd-read", in.NewCommonName)
	if err != nil {
		return fmt.Errorf("temp certificate migration CCD read failed: %w", err)
	}
	body, _ := json.Marshal(result)
	var readback struct {
		Exists  bool   `json:"exists"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(body, &readback); err != nil {
		return errors.New("temp certificate migration CCD readback is invalid")
	}
	if err := verifyCCDContent(readback.Exists, readback.Content, routes, policy.DNSServers, addresses); err != nil {
		return err
	}
	return nil
}

func (e *TempCertificateMigrator) revokeAndDisconnectLegacy(ctx context.Context, op domain.Operation, oldCN string) error {
	if _, err := e.Agent.RevokeCertificateAll(ctx, op.RequestID+"-revoke-old", oldCN); err != nil {
		return fmt.Errorf("temp certificate migration revoke old certificate failed: %w", err)
	}
	sessions, err := e.Store.ActiveVPNSessionsByCommonName(ctx, oldCN)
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
		if _, err := e.Agent.DisconnectSession(ctx, op.RequestID+"-disconnect-"+uuid.NewString(), cid); err != nil {
			return err
		}
	}
	return e.Store.EndSessionByCN(ctx, oldCN, "certificate_migration", time.Now().UTC())
}
