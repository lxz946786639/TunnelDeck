package operations

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

// ExpiryWorker applies account validity windows and certificate expiry state.
// It first repairs database expiry/expiring states and raises the corresponding
// alerts. Certificate versions past not_after keep their state, but their live
// sessions are disconnected: OpenVPN only validates certificates during the
// TLS handshake, so an established tunnel would otherwise outlive the
// certificate and keep showing as online. For accounts past valid_until it
// disables the account, revokes every owned certificate through the restricted
// agent RPC, refreshes the CRL once, and disconnects matching live sessions.
// CertificateVersion warning thresholds are read from system settings
// (cert_expiry_warn_days) on every run.
type ExpiryWorker struct {
	Store    *store.Store
	Agent    agentclient.Client
	Interval time.Duration
}

func (w *ExpiryWorker) Run(ctx context.Context) {
	if w.Interval <= 0 {
		w.Interval = time.Minute
	}
	ticker := time.NewTicker(w.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.RunOnce(ctx); err != nil {
				log.Printf("expiry worker: %v", err)
			}
		}
	}
}

func (w *ExpiryWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.Store == nil {
		return errors.New("expiry worker is not configured")
	}
	if _, err := w.Store.MarkCertificateExpired(ctx); err != nil {
		return err
	}
	// Expired certificates must not keep live tunnels: kill their sessions so
	// the portal stops showing expired devices as online. Failures here are
	// logged and retried on the next tick (the collector reconciles vanished
	// sessions anyway) and must not block alerts or account expiry below.
	if err := w.disconnectExpiredCertificateSessions(ctx); err != nil {
		log.Printf("expiry worker: disconnect expired certificate sessions: %v", err)
	}
	warnDays := w.Store.SystemSettingsValue().CertExpiryWarnDays
	if len(warnDays) == 0 {
		warnDays = store.DefaultSystemSettings().CertExpiryWarnDays
	}
	maxDays := 0
	for _, days := range warnDays {
		if days > maxDays {
			maxDays = days
		}
	}
	if _, err := w.Store.MarkCertificateExpiring(ctx, maxDays); err != nil {
		return err
	}
	certs, err := w.Store.ListExpiringCertificatesDetailed(ctx, maxDays)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, cert := range certs {
		daysLeft := int(cert.NotAfter.Sub(now).Hours()/24 + 0.999999)
		if daysLeft < 1 {
			daysLeft = 1
		}
		eligible := false
		for _, threshold := range warnDays {
			if threshold >= daysLeft {
				eligible = true
				break
			}
		}
		if !eligible {
			continue
		}
		if _, _, err := w.Store.UpsertAlert(ctx, "certificate.expiring", "warning", CertExpiringFingerprintPrefix+cert.CommonName, "certificate", nil,
			"证书即将到期",
			fmt.Sprintf("证书「%s」将在约 %d 天内到期，请尽快续期或重新签发。", cert.CommonName, daysLeft),
			map[string]any{"label": "前往设备与证书", "to": "/admin/certificates?cert=1"},
			map[string]any{"common_name": cert.CommonName, "days": daysLeft},
		); err != nil {
			return err
		}
	}
	if err := w.reconcileAccountExpiryAlerts(ctx); err != nil {
		return err
	}
	accounts, err := w.Store.ExpiringAccounts(ctx)
	if err != nil {
		return err
	}
	for _, userID := range accounts {
		if err := w.expireAccount(ctx, userID); err != nil {
			return fmt.Errorf("expire account %s: %w", userID, err)
		}
	}
	return nil
}

// disconnectExpiredCertificateSessions kills live sessions whose certificate's
// newest version has expired. Per-session failures (agent or management
// interface unreachable, or a CID the status no longer knows) are logged and
// retried on the next run; only the initial query failure is returned.
func (w *ExpiryWorker) disconnectExpiredCertificateSessions(ctx context.Context) error {
	sessions, err := w.Store.ActiveSessionsOfExpiredCertificates(ctx)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		var cid int
		if _, err := fmt.Sscanf(session.ConnectionID, "%d", &cid); err != nil || cid <= 0 {
			continue
		}
		if _, err := w.Agent.DisconnectSession(ctx, "expiry-session-"+uuid.NewString(), cid); err != nil {
			log.Printf("expiry worker: disconnect expired certificate session cn=%s cid=%s: %v", session.CommonName, session.ConnectionID, err)
			continue
		}
		if err := w.Store.EndVPNSession(ctx, session.ServerEpoch, session.ConnectionID, "certificate_expired"); err != nil {
			log.Printf("expiry worker: end expired certificate session cn=%s cid=%s: %v", session.CommonName, session.ConnectionID, err)
		}
	}
	return nil
}

func (w *ExpiryWorker) reconcileAccountExpiryAlerts(ctx context.Context) error {
	warnDays := w.Store.SystemSettingsValue().AccountExpiryWarnDays
	if warnDays < 1 {
		warnDays = store.DefaultSystemSettings().AccountExpiryWarnDays
	}
	accounts, err := w.Store.ListExpiringTemporaryAccounts(ctx, warnDays)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	due := make(map[string]struct{}, len(accounts))
	for _, account := range accounts {
		fingerprint := store.AccountExpiringFingerprintPrefix + account.ID.String()
		due[fingerprint] = struct{}{}
		daysLeft := int(account.ValidUntil.Sub(now).Hours()/24 + 0.999999)
		if daysLeft < 1 {
			daysLeft = 1
		}
		label := strings.TrimSpace(account.DisplayName)
		if label == "" {
			label = account.Username
		}
		expiresAt := account.ValidUntil.UTC().Format("2006-01-02 15:04 UTC")
		if _, _, err := w.Store.UpsertAlert(ctx, "account.expiring", "warning", fingerprint, "user", &account.ID,
			"临时账号即将到期",
			fmt.Sprintf("账号「%s」将在约 %d 天内到期（%s），请及时续期或完成实名认证。", label, daysLeft, expiresAt),
			map[string]any{"label": "查看账号", "to": "/admin/users?user=" + account.ID.String()},
			map[string]any{"user_id": account.ID, "username": account.Username, "days": daysLeft, "valid_until": account.ValidUntil.UTC()},
		); err != nil {
			return err
		}
	}
	open, err := w.Store.ListOpenAlertFingerprints(ctx, store.AccountExpiringFingerprintPrefix)
	if err != nil {
		return err
	}
	stale := make([]string, 0)
	for _, fingerprint := range open {
		if _, ok := due[fingerprint]; !ok {
			stale = append(stale, fingerprint)
		}
	}
	_, err = w.Store.ResolveAlerts(ctx, stale, "条件已消失，系统自动解决")
	return err
}

func (w *ExpiryWorker) expireAccount(ctx context.Context, userID uuid.UUID) error {
	// Claim the account before touching PKI. If a later remote step fails, the
	// next run retries this same pending account instead of skipping it.
	claimed, err := w.Store.MarkAccountExpirePending(ctx, userID)
	if err != nil || !claimed {
		return err
	}
	certs, err := w.Store.CertificateAssetActiveCertificates(ctx, userID)
	if err != nil {
		return err
	}
	if err := w.Store.SetUserState(ctx, userID, domain.AccountExpired); err != nil {
		return err
	}
	// Disable certificate access before remote PKI work so a partial failure cannot
	// leave an expired account with usable configuration downloads.
	if err := w.Store.SetCertificateAssetStateForUser(ctx, userID, domain.CertificateAssetDisabled); err != nil {
		return err
	}
	sessions, err := w.Store.ActiveSessionsForUser(ctx, userID)
	if err != nil {
		return err
	}
	crlPublished := false
	for _, cert := range certs {
		if _, err := w.Agent.RevokeCertificate(ctx, "expiry-"+uuid.NewString(), cert.CommonName); err != nil {
			return err
		}
		// Keep revoked semantics; do not overwrite the PKI revocation with
		// database "expired" state. MarkCertificateRevoked records revocation and
		// clears config_ready atomically.
		if err := w.Store.MarkCertificateRevoked(ctx, cert.CommonName); err != nil {
			return err
		}
		// Connection IDs in the current agent are OpenVPN management CIDs.
		for _, session := range sessions {
			if session.CommonName != cert.CommonName || strings.TrimSpace(session.ConnectionID) == "" {
				continue
			}
			var cid int
			if _, err := fmt.Sscanf(session.ConnectionID, "%d", &cid); err != nil || cid <= 0 {
				continue
			}
			if _, err := w.Agent.DisconnectSession(ctx, "expiry-disconnect-"+uuid.NewString(), cid); err != nil {
				return err
			}
		}
		crlPublished = true
	}
	if crlPublished {
		if _, err := w.Agent.GenerateAndPublishCRL(ctx, "expiry-crl-"+uuid.NewString()); err != nil {
			return err
		}
	}
	_ = w.Store.InsertAudit(ctx, &userID, "account.expired", "user", &userID, "expiry-worker", "system", "succeeded", map[string]any{"certificates_revoked": len(certs)})
	return nil
}
