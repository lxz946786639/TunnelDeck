package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	NotificationTypeCertificateRequest = "certificate_request"
	NotificationTypeUserVerification   = "user_verification"
	NotificationTypeAlert              = "alert"
	NotificationTypeOperation          = "operation"
)

const (
	NotificationStatusActive   = "active"
	NotificationStatusResolved = "resolved"
)

var (
	ErrNotificationNotFound = errors.New("notification not found")
	ErrNotificationActive   = errors.New("notification is still active")
)

type Notification struct {
	ID         uuid.UUID  `json:"id"`
	Key        string     `json:"key"`
	Type       string     `json:"type"`
	Title      string     `json:"title"`
	Summary    string     `json:"summary"`
	Severity   string     `json:"severity"`
	State      string     `json:"state"`
	Status     string     `json:"status"`
	TargetID   *uuid.UUID `json:"target_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ActivityAt time.Time  `json:"activity_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	ReadAt     *time.Time `json:"read_at,omitempty"`
}

type NotificationFilter struct {
	Type     string
	Status   string
	Limit    int
	Offset   int
	Priority bool
}

type NotificationCounts struct {
	All                int `json:"all"`
	CertificateRequest int `json:"certificate_request"`
	UserVerification   int `json:"user_verification"`
	Alert              int `json:"alert"`
	Operation          int `json:"operation"`
}

type NotificationPage struct {
	Items       []Notification     `json:"items"`
	UnreadCount int                `json:"unread_count"`
	Total       int                `json:"total"`
	Counts      NotificationCounts `json:"counts"`
}

// ListNotifications returns the current admin's undeleted notification history.
func (s *Store) ListNotifications(ctx context.Context, userID uuid.UUID, filter NotificationFilter) (NotificationPage, error) {
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	where := []string{"ns.deleted_at IS NULL"}
	args := []any{userID}
	statusWhere := []string{"ns.deleted_at IS NULL"}
	statusArgs := []any{userID}
	switch filter.Status {
	case NotificationStatusActive:
		where = append(where, "n.resolved_at IS NULL")
		statusWhere = append(statusWhere, "n.resolved_at IS NULL")
	case NotificationStatusResolved:
		where = append(where, "n.resolved_at IS NOT NULL")
		statusWhere = append(statusWhere, "n.resolved_at IS NOT NULL")
	}
	if filter.Type != "" && filter.Type != "all" {
		args = append(args, filter.Type)
		where = append(where, "n.type = $"+itoa(len(args)))
	}

	order := "n.activity_at DESC, n.id DESC"
	if filter.Priority {
		order = "CASE WHEN n.resolved_at IS NULL THEN 0 ELSE 1 END, CASE WHEN ns.read_at IS NULL THEN 0 ELSE 1 END, n.activity_at DESC, n.id DESC"
	}
	args = append(args, filter.Limit, filter.Offset)
	limitArg := itoa(len(args) - 1)
	offsetArg := itoa(len(args))
	query := `
SELECT n.id, n.notification_key, n.type, n.title, n.summary, n.severity, n.state,
       n.target_id, n.created_at, n.activity_at, n.resolved_at, ns.read_at
FROM notifications n
LEFT JOIN notification_user_states ns ON ns.user_id = $1 AND ns.notification_id = n.id
WHERE ` + strings.Join(where, " AND ") + `
ORDER BY ` + order + `
LIMIT $` + limitArg + ` OFFSET $` + offsetArg

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return NotificationPage{}, err
	}
	defer rows.Close()

	items := make([]Notification, 0, filter.Limit)
	for rows.Next() {
		var n Notification
		var targetID []byte
		if err := rows.Scan(
			&n.ID, &n.Key, &n.Type, &n.Title, &n.Summary, &n.Severity, &n.State,
			&targetID, &n.CreatedAt, &n.ActivityAt, &n.ResolvedAt, &n.ReadAt,
		); err != nil {
			return NotificationPage{}, err
		}
		if len(targetID) > 0 {
			if target, parseErr := uuid.ParseBytes(targetID); parseErr == nil {
				n.TargetID = &target
			}
		}
		if n.ResolvedAt == nil {
			n.Status = NotificationStatusActive
		} else {
			n.Status = NotificationStatusResolved
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return NotificationPage{}, err
	}
	totalArgs := []any{userID}
	if filter.Type != "" && filter.Type != "all" {
		totalArgs = append(totalArgs, filter.Type)
	}
	countWhere := "WHERE " + strings.Join(where, " AND ")
	var page NotificationPage
	page.Items = items
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM notifications n
LEFT JOIN notification_user_states ns ON ns.user_id = $1 AND ns.notification_id = n.id `+countWhere, totalArgs...).Scan(&page.Total); err != nil {
		return NotificationPage{}, err
	}

	countsWhere := "WHERE " + strings.Join(statusWhere, " AND ")
	countsQuery := `
SELECT count(*),
       count(*) FILTER (WHERE n.type = 'certificate_request'),
       count(*) FILTER (WHERE n.type = 'user_verification'),
       count(*) FILTER (WHERE n.type = 'alert'),
       count(*) FILTER (WHERE n.type = 'operation')
FROM notifications n
LEFT JOIN notification_user_states ns ON ns.user_id = $1 AND ns.notification_id = n.id ` + countsWhere
	if err := s.DB.QueryRowContext(ctx, countsQuery, statusArgs...).Scan(
		&page.Counts.All, &page.Counts.CertificateRequest, &page.Counts.UserVerification,
		&page.Counts.Alert, &page.Counts.Operation,
	); err != nil {
		return NotificationPage{}, err
	}

	if err := s.DB.QueryRowContext(ctx, `
SELECT count(*)
FROM notifications n
LEFT JOIN notification_user_states ns ON ns.user_id = $1 AND ns.notification_id = n.id
WHERE ns.deleted_at IS NULL AND ns.read_at IS NULL`, userID).Scan(&page.UnreadCount); err != nil {
		return NotificationPage{}, err
	}
	return page, nil
}
func (s *Store) MarkNotificationRead(ctx context.Context, userID, id uuid.UUID) error {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_user_states(user_id, notification_id, read_at)
		SELECT $1, n.id, now()
		FROM notifications n
		WHERE n.id = $2
		ON CONFLICT (user_id, notification_id) DO UPDATE
		SET read_at = COALESCE(notification_user_states.read_at, EXCLUDED.read_at)
		WHERE notification_user_states.deleted_at IS NULL`, userID, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotificationNotFound
	}
	return nil
}
func (s *Store) MarkAllNotificationsRead(ctx context.Context, userID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_user_states(user_id, notification_id, read_at)
		SELECT $1, n.id, now()
		FROM notifications n
		WHERE NOT EXISTS (
			SELECT 1 FROM notification_user_states st
			WHERE st.user_id = $1 AND st.notification_id = n.id AND st.deleted_at IS NOT NULL
		)
		ON CONFLICT (user_id, notification_id) DO UPDATE
		SET read_at = COALESCE(notification_user_states.read_at, EXCLUDED.read_at)`, userID)
	return err
}
func (s *Store) DeleteNotification(ctx context.Context, userID, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var resolved sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT resolved_at FROM notifications WHERE id = $1 FOR UPDATE`, id).Scan(&resolved)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotificationNotFound
	}
	if err != nil {
		return err
	}
	if !resolved.Valid {
		return ErrNotificationActive
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO notification_user_states(user_id, notification_id, deleted_at)
		VALUES ($1, $2, now())
		ON CONFLICT (user_id, notification_id) DO UPDATE
		SET deleted_at = COALESCE(notification_user_states.deleted_at, EXCLUDED.deleted_at)`,
		userID, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) DeleteResolvedNotifications(ctx context.Context, userID uuid.UUID) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO notification_user_states(user_id, notification_id, deleted_at)
		SELECT $1, n.id, now()
		FROM notifications n
		WHERE n.resolved_at IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM notification_user_states st
			WHERE st.user_id = $1 AND st.notification_id = n.id AND st.deleted_at IS NOT NULL
		  )
		ON CONFLICT (user_id, notification_id) DO UPDATE
		SET deleted_at = COALESCE(notification_user_states.deleted_at, EXCLUDED.deleted_at)`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) DeleteExpiredNotifications(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	res, err := s.DB.ExecContext(ctx, `
		DELETE FROM notifications
		WHERE resolved_at IS NOT NULL
		  AND resolved_at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
