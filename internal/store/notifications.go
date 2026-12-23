package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Notification types surfaced by the admin notification center.
const (
	NotificationTypeCertificateRequest = "certificate_request"
	NotificationTypeUserVerification   = "user_verification"
	NotificationTypeAlert              = "alert"
	NotificationTypeOperation          = "operation"
)

// The operation states below mirror the TaskCenter "attention" tab and
// exclude successful and cancelled terminal states.
// Notification is one derived inbox entry. Notifications are computed live
// from certificate_requests, alerts and operations; only the read marker is
// persisted (notification_reads), keyed by Key.
type Notification struct {
	Key       string     `json:"key"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Summary   string     `json:"summary"`
	Severity  string     `json:"severity"`
	State     string     `json:"state"`
	TargetID  *uuid.UUID `json:"target_id,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
}

const notificationDerivedCTE = `
WITH derived AS (
	SELECT 'certificate_request' AS kind, r.id::text AS id,
		'签发申请 · ' || COALESCE(NULLIF(u.display_name, ''), NULLIF(u.username, ''), '用户') AS title,
		CASE r.kind
			WHEN 'reissue' THEN '证书重签申请（' || COALESCE(NULLIF(r.certificate_name, ''), '未命名证书') || '）等待审批'
			ELSE '新证书申请（' || COALESCE(NULLIF(r.certificate_name, ''), '未命名证书') || '）等待审批'
		END AS summary,
		'brand' AS severity,
		r.state,
		r.id AS target_id,
		r.created_at AS created_at
	FROM certificate_requests r
	JOIN users u ON u.id = r.user_id
	WHERE r.state = 'pending'
	  AND u.deleted_at IS NULL
	  AND u.deleted_state IS NULL
	  AND (r.certificate_id IS NULL OR EXISTS (SELECT 1 FROM certificates d WHERE d.id = r.certificate_id AND d.deleted_at IS NULL))
	UNION ALL
	SELECT 'user_verification', r.id::text,
		'实名认证申请 · ' || COALESCE(NULLIF(u.display_name, ''), NULLIF(u.username, ''), '用户'),
		'申请真实姓名：' || r.real_name || '，等待审批',
		'brand', r.state, r.id, r.created_at
	FROM user_verification_requests r
	JOIN users u ON u.id = r.user_id
	WHERE r.state = 'pending'
	  AND u.deleted_at IS NULL
	  AND u.deleted_state IS NULL
	UNION ALL
	SELECT 'alert', a.id::text,
		CASE
			WHEN a.title <> '' THEN CASE a.level
				WHEN 'critical' THEN '严重 · '
				WHEN 'warning' THEN '警告 · '
				ELSE '提示 · '
			END || a.title
			ELSE CASE a.level
				WHEN 'critical' THEN '严重告警'
				WHEN 'warning' THEN '警告'
				ELSE '提示'
			END || ' · ' || a.code
		END,
		CASE
			WHEN a.summary <> '' THEN a.summary || ' · 累计 ' || a.count::text || ' 次'
			ELSE '目标：' || COALESCE(a.target_type, '系统') || ' · 累计 ' || a.count::text || ' 次'
		END,
		a.level,
		a.state,
		a.target_id,
		a.last_seen_at
	FROM alerts a
	WHERE a.state IN ('open', 'reopened')
	UNION ALL
	SELECT 'operation', o.id::text,
		'任务需关注 · ' || COALESCE(NULLIF(o.type, ''), '后台任务'),
		COALESCE(
			NULLIF(o.error_message, ''),
			NULLIF(o.error_code, ''),
			'任务状态：' || o.state || '，请前往任务中心查看')
			|| '（目标：' || COALESCE(NULLIF(o.target_type, ''), '系统') || '）',
		CASE WHEN o.state IN ('failed', 'manual_recovery_required') THEN 'critical' ELSE 'warning' END,
		o.state,
		o.target_id,
		o.updated_at
	FROM operations o
	WHERE o.state IN ('failed', 'partially_failed', 'manual_recovery_required', 'rolled_back', 'rollback_running')
)
`

// ListNotifications derives the inbox for userID, newest first. Items whose
// derived key matches a notification_reads row are returned with ReadAt set;
// unread_count is the number of derived notifications without a read marker.
func (s *Store) ListNotifications(ctx context.Context, userID uuid.UUID, limit int) ([]Notification, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := notificationDerivedCTE + `
SELECT d.kind, d.id, d.title, d.summary, d.severity, d.state, d.target_id, d.created_at, nr.read_at
FROM derived d
LEFT JOIN notification_reads nr ON nr.user_id = $1 AND nr.notification_key = d.kind || ':' || d.id
ORDER BY d.created_at DESC, d.id DESC
LIMIT ` + itoa(limit)
	rows, err := s.DB.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Notification, 0, limit)
	for rows.Next() {
		var n Notification
		var kind, id string
		var targetID []byte
		var readAt *time.Time
		if err := rows.Scan(&kind, &id, &n.Title, &n.Summary, &n.Severity, &n.State, &targetID, &n.CreatedAt, &readAt); err != nil {
			return nil, 0, err
		}
		if _, err := uuid.Parse(id); err != nil {
			continue
		}
		n.Key = kind + ":" + id
		n.Type = kind
		if len(targetID) > 0 {
			target, err := uuid.ParseBytes(targetID)
			if err == nil {
				n.TargetID = &target
			}
		}
		n.ReadAt = readAt
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	unread, err := s.countUnreadNotifications(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	return items, unread, nil
}

func (s *Store) countUnreadNotifications(ctx context.Context, userID uuid.UUID) (int, error) {
	query := notificationDerivedCTE + `
SELECT count(*) FROM derived d
LEFT JOIN notification_reads nr ON nr.user_id = $1 AND nr.notification_key = d.kind || ':' || d.id
WHERE nr.notification_key IS NULL`
	var count int
	if err := s.DB.QueryRowContext(ctx, query, userID).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// MarkNotificationRead records a read marker for a single derived key.
func (s *Store) MarkNotificationRead(ctx context.Context, userID uuid.UUID, key string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_reads(user_id, notification_key)
		VALUES ($1, $2)
		ON CONFLICT (user_id, notification_key) DO UPDATE SET read_at = now()`,
		userID, key)
	return err
}

// MarkAllNotificationsRead records read markers for every currently derived
// notification key, so the inbox badge drops to zero even for entries the
// caller never listed.
func (s *Store) MarkAllNotificationsRead(ctx context.Context, userID uuid.UUID) error {
	query := notificationDerivedCTE + `
INSERT INTO notification_reads(user_id, notification_key)
SELECT $1, d.kind || ':' || d.id FROM derived d
ON CONFLICT (user_id, notification_key) DO UPDATE SET read_at = now()`
	_, err := s.DB.ExecContext(ctx, query, userID)
	return err
}
