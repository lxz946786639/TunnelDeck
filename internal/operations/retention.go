package operations

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"tunneldeck-openvpn/internal/pathsafe"
	"tunneldeck-openvpn/internal/store"
)

// RetentionWorker applies the retention policy configured in system settings:
// audit events, ended VPN sessions, expired backup records (with their
// archives) and processed notification history are deleted automatically once they age past the configured
// number of days. A value of 0 disables that category.
type RetentionWorker struct {
	Store      *store.Store
	Interval   time.Duration
	BackupPath string
}

func (w *RetentionWorker) Run(ctx context.Context) {
	if w.Interval <= 0 {
		w.Interval = time.Hour
	}
	ticker := time.NewTicker(w.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.RunOnce(ctx); err != nil {
				log.Printf("retention worker: %v", err)
			}
		}
	}
}

func (w *RetentionWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.Store == nil {
		return errors.New("retention worker is not configured")
	}
	settings := w.Store.SystemSettingsValue()
	cleanup := map[string]any{}

	if settings.AuditRetentionDays > 0 {
		deleted, err := w.Store.DeleteAuditEventsBefore(ctx, settings.AuditRetentionDays)
		if err != nil {
			return fmt.Errorf("audit retention cleanup failed: %w", err)
		}
		cleanup["audit_events"] = deleted
	}
	if settings.ConnectionRetentionDays > 0 {
		deleted, err := w.Store.DeleteExpiredVPNSessions(ctx, settings.ConnectionRetentionDays)
		if err != nil {
			return fmt.Errorf("connection retention cleanup failed: %w", err)
		}
		cleanup["vpn_sessions"] = deleted
	}
	if settings.BackupRetentionDays > 0 {
		deleted, err := w.cleanupBackups(ctx, settings.BackupRetentionDays)
		if err != nil {
			return fmt.Errorf("backup retention cleanup failed: %w", err)
		}
		cleanup["backup_records"] = deleted
	}
	if settings.NotificationRetentionDays > 0 {
		deleted, err := w.Store.DeleteExpiredNotifications(ctx, settings.NotificationRetentionDays)
		if err != nil {
			return fmt.Errorf("notification retention cleanup failed: %w", err)
		}
		cleanup["notifications"] = deleted
	}

	if len(cleanup) == 0 {
		return nil
	}
	_ = w.Store.InsertAudit(ctx, nil, "system.retention_cleanup", "system", nil, "retention-worker", "system", "succeeded", cleanup)
	return nil
}

// cleanupBackups deletes archive directories and record rows for expired
// backups. Only archives under the configured (and restricted) backup root are
// removed; a missing directory is not an error because the record row is the
// authoritative retention target.
func (w *RetentionWorker) cleanupBackups(ctx context.Context, days int) (int64, error) {
	records, err := w.Store.ListExpiredBackupRecords(ctx, days)
	if err != nil {
		return 0, err
	}
	root, err := w.backupRoot()
	if err != nil {
		return 0, err
	}
	var deleted int64
	for _, record := range records {
		dir := filepath.Join(root, record.ID.String())
		if filepath.Dir(dir) != root {
			continue
		}
		if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
			return deleted, err
		}
		if err := w.Store.DeleteBackupRecord(ctx, record.ID); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

// backupRoot resolves the configured backup directory and enforces containment
// when each generated archive path is removed, without hardcoding a host path.
func (w *RetentionWorker) backupRoot() (string, error) {
	root, err := pathsafe.ExistingDir(w.BackupPath)
	if err != nil {
		return "", fmt.Errorf("backup directory is unavailable: %w", err)
	}
	return root, nil
}
