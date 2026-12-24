package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

func notificationTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed notification test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return s, ctx
}

func seedNotificationUser(t *testing.T, db *sql.DB, role string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, $3, 'x', $4, 'long', 'active')`,
		id, "notif-"+id.String()[:8], "通知测试", role); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM users WHERE id = $1`, id) })
	return id
}

func findNotification(items []Notification, key string) *Notification {
	for i := range items {
		if items[i].Key == key {
			return &items[i]
		}
	}
	return nil
}
func TestNotificationHistoryLifecycleWithDB(t *testing.T) {
	s, ctx := notificationTestStore(t)
	userID := seedNotificationUser(t, s.DB, "user")
	admin1 := seedNotificationUser(t, s.DB, "admin")
	admin2 := seedNotificationUser(t, s.DB, "admin")
	requestID := uuid.New()
	verificationID := uuid.New()
	operationID := uuid.New()

	if _, err := s.DB.Exec(`
		INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state)
		VALUES ($1, $2, 'new_certificate', '通知测试证书', 'Windows', 'test', 'pending')`, requestID, userID); err != nil {
		t.Fatalf("seed certificate request: %v", err)
	}
	if _, err := s.DB.Exec(`
		INSERT INTO user_verification_requests(id, user_id, real_name, state)
		VALUES ($1, $2, '通知认证', 'pending')`, verificationID, userID); err != nil {
		t.Fatalf("seed verification request: %v", err)
	}
	alertID, _, err := s.UpsertAlert(ctx, "certificate.expiring", "warning", "notif-test-"+uuid.NewString(),
		"system", nil, "通知测试告警", "测试摘要", nil, map[string]any{"test": true})
	if err != nil {
		t.Fatalf("seed alert: %v", err)
	}
	if _, err := s.DB.Exec(`
		INSERT INTO operations(id, idempotency_key, type, target_type, state, request_id)
		VALUES ($1, $2, 'server_restart', 'system', 'failed', 'req-test')`, operationID, "notif-"+operationID.String()); err != nil {
		t.Fatalf("seed operation: %v", err)
	}
	alertKey := "alert:" + alertID.String()
	requestKey := "certificate_request:" + requestID.String()
	verificationKey := "user_verification:" + verificationID.String()
	operationKey := "operation:" + operationID.String()
	t.Cleanup(func() {
		for _, key := range []string{alertKey, requestKey, verificationKey, operationKey} {
			_, _ = s.DB.Exec(`DELETE FROM notifications WHERE notification_key = $1`, key)
		}
		_, _ = s.DB.Exec(`DELETE FROM operations WHERE id = $1`, operationID)
		_, _ = s.DB.Exec(`DELETE FROM alerts WHERE id = $1`, alertID)
		_, _ = s.DB.Exec(`DELETE FROM certificate_requests WHERE id = $1`, requestID)
		_, _ = s.DB.Exec(`DELETE FROM user_verification_requests WHERE id = $1`, verificationID)
	})

	page, err := s.ListNotifications(ctx, admin1, NotificationFilter{Limit: 100})
	if err != nil {
		t.Fatalf("list notifications: %v", err)
	}
	unread := page.UnreadCount
	for _, key := range []string{requestKey, verificationKey, alertKey, operationKey} {
		item := findNotification(page.Items, key)
		if item == nil {
			t.Fatalf("expected notification %s in %d items", key, len(page.Items))
		}
		if item.Status != NotificationStatusActive || item.ReadAt != nil {
			t.Fatalf("expected active unread notification %s: %+v", key, *item)
		}
	}
	if page.Counts.CertificateRequest < 1 || page.Counts.UserVerification < 1 || page.Counts.Alert < 1 || page.Counts.Operation < 1 {
		t.Fatalf("type counts did not aggregate all sources: %+v", page.Counts)
	}

	if err := s.MarkNotificationRead(ctx, admin1, findNotification(page.Items, requestKey).ID); err != nil {
		t.Fatalf("mark notification read: %v", err)
	}
	afterRead, err := s.ListNotifications(ctx, admin1, NotificationFilter{Limit: 100})
	if err != nil {
		t.Fatalf("list after read: %v", err)
	}
	if afterRead.UnreadCount != unread-1 {
		t.Fatalf("unread count = %d, want %d", afterRead.UnreadCount, unread-1)
	}
	if item := findNotification(afterRead.Items, requestKey); item == nil || item.ReadAt == nil {
		t.Fatalf("read notification must remain visible with read_at: %+v", item)
	}
	otherAdmin, err := s.ListNotifications(ctx, admin2, NotificationFilter{Limit: 100})
	if err != nil {
		t.Fatalf("list for second admin: %v", err)
	}
	if item := findNotification(otherAdmin.Items, requestKey); item == nil || item.ReadAt != nil {
		t.Fatalf("read state must be isolated per admin: %+v", item)
	}
}
func TestNotificationResolvedDeleteAndRetentionWithDB(t *testing.T) {
	s, ctx := notificationTestStore(t)
	userID := seedNotificationUser(t, s.DB, "user")
	admin1 := seedNotificationUser(t, s.DB, "admin")
	admin2 := seedNotificationUser(t, s.DB, "admin")
	requestID := uuid.New()
	verificationID := uuid.New()
	operationID := uuid.New()
	requestKey := "certificate_request:" + requestID.String()
	verificationKey := "user_verification:" + verificationID.String()
	operationKey := "operation:" + operationID.String()
	t.Cleanup(func() {
		for _, key := range []string{requestKey, verificationKey, operationKey} {
			_, _ = s.DB.Exec(`DELETE FROM notifications WHERE notification_key = $1`, key)
		}
		_, _ = s.DB.Exec(`DELETE FROM operations WHERE id = $1`, operationID)
		_, _ = s.DB.Exec(`DELETE FROM certificate_requests WHERE id = $1`, requestID)
		_, _ = s.DB.Exec(`DELETE FROM user_verification_requests WHERE id = $1`, verificationID)
	})
	if _, err := s.DB.Exec(`
		INSERT INTO certificate_requests(id, user_id, kind, certificate_name, platform, reason, state)
		VALUES ($1, $2, 'new_certificate', '历史证书', 'Linux', 'test', 'pending')`, requestID, userID); err != nil {
		t.Fatalf("seed certificate request: %v", err)
	}
	if _, err := s.DB.Exec(`
		INSERT INTO user_verification_requests(id, user_id, real_name, state)
		VALUES ($1, $2, '历史认证', 'pending')`, verificationID, userID); err != nil {
		t.Fatalf("seed verification: %v", err)
	}
	if _, err := s.DB.Exec(`
		INSERT INTO operations(id, idempotency_key, type, target_type, state, request_id)
		VALUES ($1, $2, 'server_restart', 'system', 'failed', 'req-test')`, operationID, "notif-hist-"+operationID.String()); err != nil {
		t.Fatalf("seed operation: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE operations SET state = 'succeeded', updated_at = now() WHERE id = $1`, operationID); err != nil {
		t.Fatalf("resolve operation: %v", err)
	}
	page, err := s.ListNotifications(ctx, admin1, NotificationFilter{Type: NotificationTypeOperation, Status: NotificationStatusResolved, Limit: 100})
	if err != nil {
		t.Fatalf("list resolved operation: %v", err)
	}
	opItem := findNotification(page.Items, operationKey)
	if opItem == nil || opItem.ResolvedAt == nil || opItem.State != "succeeded" {
		t.Fatalf("resolved operation history missing: %+v", opItem)
	}
	if err := s.MarkNotificationRead(ctx, admin1, opItem.ID); err != nil {
		t.Fatalf("mark operation read: %v", err)
	}
	if err := s.DeleteNotification(ctx, admin1, opItem.ID); err != nil {
		t.Fatalf("delete resolved operation: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE operations SET state = 'failed', updated_at = now() WHERE id = $1`, operationID); err != nil {
		t.Fatalf("reactivate operation: %v", err)
	}
	activePage, err := s.ListNotifications(ctx, admin1, NotificationFilter{Type: NotificationTypeOperation, Status: NotificationStatusActive, Limit: 100})
	if err != nil {
		t.Fatalf("list reactivated operation: %v", err)
	}
	reactivated := findNotification(activePage.Items, operationKey)
	if reactivated == nil || reactivated.ReadAt != nil {
		t.Fatalf("reactivated notification must return unread and undeleted: %+v", reactivated)
	}
	allActive, err := s.ListNotifications(ctx, admin1, NotificationFilter{Status: NotificationStatusActive, Limit: 100})
	if err != nil {
		t.Fatalf("list active notifications: %v", err)
	}
	verItem := findNotification(allActive.Items, verificationKey)
	if verItem == nil {
		t.Fatal("pending verification notification missing")
	}
	if err := s.DeleteNotification(ctx, admin1, verItem.ID); !errors.Is(err, ErrNotificationActive) {
		t.Fatalf("deleting active notification error = %v, want ErrNotificationActive", err)
	}

	if _, err := s.DB.Exec(`UPDATE certificate_requests SET state = 'approved', reviewed_at = now() WHERE id = $1`, requestID); err != nil {
		t.Fatalf("approve certificate request: %v", err)
	}
	resolved, err := s.ListNotifications(ctx, admin1, NotificationFilter{Type: NotificationTypeCertificateRequest, Status: NotificationStatusResolved, Limit: 100})
	if err != nil {
		t.Fatalf("list resolved request: %v", err)
	}
	requestItem := findNotification(resolved.Items, requestKey)
	if requestItem == nil || requestItem.ResolvedAt == nil || requestItem.State != "approved" {
		t.Fatalf("processed request must remain as history: %+v", requestItem)
	}
	if err := s.DeleteNotification(ctx, admin1, requestItem.ID); err != nil {
		t.Fatalf("delete resolved request: %v", err)
	}
	admin1After, _ := s.ListNotifications(ctx, admin1, NotificationFilter{Limit: 100})
	if findNotification(admin1After.Items, requestKey) != nil {
		t.Fatal("deleted notification must be hidden for the current admin")
	}
	admin2After, _ := s.ListNotifications(ctx, admin2, NotificationFilter{Limit: 100})
	if findNotification(admin2After.Items, requestKey) == nil {
		t.Fatal("one admin deleting must not hide another admin's notification")
	}

	if _, err := s.DB.Exec(`UPDATE operations SET state = 'succeeded', updated_at = now() WHERE id = $1`, operationID); err != nil {
		t.Fatalf("resolve operation for bulk delete: %v", err)
	}
	deleted, err := s.DeleteResolvedNotifications(ctx, admin1)
	if err != nil || deleted < 1 {
		t.Fatalf("delete resolved notifications = %d, %v", deleted, err)
	}
	admin1AfterBulk, _ := s.ListNotifications(ctx, admin1, NotificationFilter{Limit: 100})
	if findNotification(admin1AfterBulk.Items, verificationKey) == nil {
		t.Fatal("bulk history deletion must keep active notifications")
	}
	if _, err := s.DB.Exec(`UPDATE notifications SET resolved_at = now() - interval '40 days' WHERE notification_key = $1`, requestKey); err != nil {
		t.Fatalf("age notification: %v", err)
	}
	if deleted, err := s.DeleteExpiredNotifications(ctx, 0); err != nil || deleted != 0 {
		t.Fatalf("retention disabled result = %d, %v", deleted, err)
	}
	if deleted, err := s.DeleteExpiredNotifications(ctx, 30); err != nil || deleted < 1 {
		t.Fatalf("expired notification cleanup = %d, %v", deleted, err)
	}
	var remaining int
	_ = s.DB.QueryRow(`SELECT count(*) FROM notifications WHERE notification_key = $1`, requestKey).Scan(&remaining)
	if remaining != 0 {
		t.Fatal("expired resolved notification was not removed")
	}
	_ = s.DB.QueryRow(`SELECT count(*) FROM notifications WHERE notification_key = $1`, verificationKey).Scan(&remaining)
	if remaining != 1 {
		t.Fatal("active notification must not be removed by retention")
	}
	if err := s.MarkAllNotificationsRead(ctx, admin1); err != nil {
		t.Fatalf("mark all read: %v", err)
	}
	final, err := s.ListNotifications(ctx, admin1, NotificationFilter{Limit: 100})
	if err != nil || final.UnreadCount != 0 {
		t.Fatalf("unread count after mark all = %d, %v", final.UnreadCount, err)
	}
}
