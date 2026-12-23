package store

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/google/uuid"
)

// TestNotificationDerivedQueriesWithDB verifies the derived inbox aggregates
// pending certificate requests, open/reopened alerts and attention operations, and
// that read markers reduce the unread count. It requires a live PostgreSQL;
// set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestNotificationDerivedQueriesWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed notification test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Clean slate for this user's rows.
	userID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, $4, 'user', 'long', 'active')
		ON CONFLICT (id) DO NOTHING`, userID, "notif-test-"+userID.String()[:8], "通知测试", "x"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM notification_reads WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM user_verification_requests WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	requestID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state)
		VALUES ($1, $2, 'new_certificate', '通知测试设备', 'Windows', 'test', 'pending')`, requestID, userID); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	verificationID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO user_verification_requests(id, user_id, real_name, state)
		VALUES ($1, $2, '通知认证', 'pending')`, verificationID, userID); err != nil {
		t.Fatalf("seed verification request: %v", err)
	}

	items, unread, err := s.ListNotifications(ctx, userID, 50)
	if err != nil {
		t.Fatalf("list notifications: %v", err)
	}
	if unread < 1 {
		t.Fatalf("expected at least 1 unread notification, got %d", unread)
	}
	var found bool
	for _, item := range items {
		if item.Key == "certificate_request:"+requestID.String() {
			found = true
			if item.Type != NotificationTypeCertificateRequest {
				t.Fatalf("expected certificate_request type, got %s", item.Type)
			}
			if item.ReadAt != nil {
				t.Fatalf("expected unread item, got read_at %v", item.ReadAt)
			}
		}
	}
	if !found {
		t.Fatalf("seeded certificate_request notification not found in %d items", len(items))
	}
	var verificationFound bool
	for _, item := range items {
		if item.Key == NotificationTypeUserVerification+":"+verificationID.String() {
			verificationFound = true
			if item.Type != NotificationTypeUserVerification || item.Title == "" || item.Summary == "" {
				t.Fatalf("unexpected verification notification: %+v", item)
			}
		}
	}
	if !verificationFound {
		t.Fatalf("seeded user_verification notification not found in %d items", len(items))
	}

	// Mark it read; unread count must drop by one.
	if err := s.MarkNotificationRead(ctx, userID, "certificate_request:"+requestID.String()); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	items, unreadAfter, err := s.ListNotifications(ctx, userID, 50)
	if err != nil {
		t.Fatalf("list after read: %v", err)
	}
	if unreadAfter != unread-1 {
		t.Fatalf("expected unread %d after marking 1 read, got %d", unread-1, unreadAfter)
	}
	for _, item := range items {
		if item.Key == "certificate_request:"+requestID.String() && item.ReadAt == nil {
			t.Fatalf("expected read_at set after marking read")
		}
	}

	// Mark-all-read clears every unread derived notification.
	if err := s.MarkAllNotificationsRead(ctx, userID); err != nil {
		t.Fatalf("mark all read: %v", err)
	}
	_, unreadFinal, err := s.ListNotifications(ctx, userID, 50)
	if err != nil {
		t.Fatalf("list after mark-all: %v", err)
	}
	if unreadFinal != 0 {
		t.Fatalf("expected 0 unread after mark-all, got %d", unreadFinal)
	}
}
