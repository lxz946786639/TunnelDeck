package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Alert mirrors one row of the alerts table. Title/Summary/Action carry the
// human-readable description and business entry point generated when the alert
// is created; Detail keeps the raw rule context.
type Alert struct {
	ID             uuid.UUID  `json:"id"`
	RuleID         *uuid.UUID `json:"rule_id,omitempty"`
	Code           string     `json:"code"`
	Level          string     `json:"level"`
	Fingerprint    string     `json:"fingerprint"`
	State          string     `json:"state"`
	TargetType     string     `json:"target_type,omitempty"`
	TargetID       *uuid.UUID `json:"target_id,omitempty"`
	Title          string     `json:"title"`
	Summary        string     `json:"summary"`
	Action         any        `json:"action,omitempty"`
	Detail         any        `json:"detail,omitempty"`
	FirstSeenAt    time.Time  `json:"first_seen_at"`
	LastSeenAt     time.Time  `json:"last_seen_at"`
	Count          int        `json:"count"`
	AcknowledgedBy *uuid.UUID `json:"acknowledged_by,omitempty"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	ResolvedBy     *uuid.UUID `json:"resolved_by,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	ResolutionNote string     `json:"resolution_note"`
}

// UpsertAlert creates or merges an alert with the same fingerprint while it
// is still open. It returns the alert ID and whether it was newly created.
//
// The count only grows when the alert content (detail/title/summary/action)
// actually changed, so a repeating rule that keeps firing with the same
// outcome refreshes last_seen_at without inflating the hit counter.
func (s *Store) UpsertAlert(ctx context.Context, code, level, fingerprint, targetType string, targetID *uuid.UUID, title, summary string, action any, detail any) (uuid.UUID, bool, error) {
	body, _ := json.Marshal(detail)
	var raw json.RawMessage
	if len(body) > 0 {
		raw = json.RawMessage(body)
	}
	var actionRaw json.RawMessage
	if action != nil {
		if body, err := json.Marshal(action); err == nil {
			actionRaw = json.RawMessage(body)
		}
	}
	var id uuid.UUID
	var created bool
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO alerts(id, code, level, fingerprint, state, target_type, target_id, title, summary, action, detail, first_seen_at, last_seen_at, count)
		VALUES ($1, $2, $3, $4, 'open', $5, $6, $7, $8, $9, $10, now(), now(), 1)
		ON CONFLICT (fingerprint) WHERE state IN ('open', 'acknowledged', 'processing', 'reopened')
		DO UPDATE SET
			last_seen_at = now(),
			count = CASE WHEN alerts.detail IS DISTINCT FROM EXCLUDED.detail
				OR alerts.title IS DISTINCT FROM EXCLUDED.title
				OR alerts.summary IS DISTINCT FROM EXCLUDED.summary
				OR alerts.action IS DISTINCT FROM EXCLUDED.action
				THEN alerts.count + 1 ELSE alerts.count END,
			detail = EXCLUDED.detail,
			title = EXCLUDED.title,
			summary = EXCLUDED.summary,
			action = EXCLUDED.action
		RETURNING id, (xmax = 0)`,
		uuid.New(), code, level, fingerprint, targetType, targetID, title, summary, actionRaw, raw).Scan(&id, &created)
	if err != nil {
		return uuid.Nil, false, err
	}
	return id, created, nil
}

// ResolveAlerts marks every open-state alert with one of the given
// fingerprints as resolved. It is used by the alert generators to close
// alerts whose condition disappeared; a nil actor is recorded as the system.
func (s *Store) ResolveAlerts(ctx context.Context, fingerprints []string, note string) (int64, error) {
	if len(fingerprints) == 0 {
		return 0, nil
	}
	result, err := s.DB.ExecContext(ctx, `
		UPDATE alerts SET state = 'resolved', resolved_at = now(), resolution_note = $1
		WHERE fingerprint = ANY($2) AND state IN ('open', 'acknowledged', 'processing', 'reopened')`,
		note, fingerprints)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// AcknowledgeAlert marks an alert as acknowledged.
func (s *Store) AcknowledgeAlert(ctx context.Context, id uuid.UUID, actorID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE alerts SET state = 'acknowledged', acknowledged_by = $2, acknowledged_at = now()
		WHERE id = $1 AND state IN ('open', 'reopened')`, id, actorID)
	return err
}

// ResolveAlert marks an alert as resolved.
func (s *Store) ResolveAlert(ctx context.Context, id uuid.UUID, actorID uuid.UUID, note string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE alerts SET state = 'resolved', resolved_by = $2, resolved_at = now(), resolution_note = $3
		WHERE id = $1 AND state IN ('open', 'acknowledged', 'processing', 'reopened')`, id, actorID, note)
	return err
}

// ListAlerts returns recent alerts, optionally filtered by state.
func (s *Store) ListAlerts(ctx context.Context, state string, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := `
		SELECT id, rule_id, code, level, fingerprint, state, COALESCE(target_type, ''), target_id,
			title, summary, action, detail, first_seen_at, last_seen_at, count, acknowledged_by, acknowledged_at,
			resolved_by, resolved_at, resolution_note
		FROM alerts`
	args := []any{}
	if state != "" {
		query += " WHERE state = $1"
		args = append(args, state)
	}
	query += " ORDER BY last_seen_at DESC LIMIT $" + itoa(len(args)+1)
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Alert, 0)
	for rows.Next() {
		var alert Alert
		var detail []byte
		var action []byte
		if err := rows.Scan(&alert.ID, &alert.RuleID, &alert.Code, &alert.Level,
			&alert.Fingerprint, &alert.State, &alert.TargetType, &alert.TargetID,
			&alert.Title, &alert.Summary, &action, &detail,
			&alert.FirstSeenAt, &alert.LastSeenAt, &alert.Count,
			&alert.AcknowledgedBy, &alert.AcknowledgedAt, &alert.ResolvedBy,
			&alert.ResolvedAt, &alert.ResolutionNote); err != nil {
			return nil, err
		}
		if len(action) > 0 {
			_ = json.Unmarshal(action, &alert.Action)
		}
		if len(detail) > 0 {
			_ = json.Unmarshal(detail, &alert.Detail)
		}
		result = append(result, alert)
	}
	return result, rows.Err()
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	digits := ""
	for i > 0 {
		digits = string(rune('0'+i%10)) + digits
		i /= 10
	}
	return digits
}

var _ = errors.Is
var _ = sql.ErrNoRows

// ListOpenAlertFingerprints returns the fingerprints of open-state alerts
// whose fingerprint starts with the given prefix. It is used by the alert
// generators to find alerts to auto-resolve when their condition disappears.
func (s *Store) ListOpenAlertFingerprints(ctx context.Context, prefix string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT fingerprint FROM alerts
		WHERE state IN ('open', 'acknowledged', 'processing', 'reopened') AND fingerprint LIKE $1`,
		prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var fp string
		if err := rows.Scan(&fp); err != nil {
			return nil, err
		}
		result = append(result, fp)
	}
	return result, rows.Err()
}

// GetAlert returns one alert even when it is outside the recent list window.
func (s *Store) GetAlert(ctx context.Context, id uuid.UUID) (*Alert, error) {
	var alert Alert
	var detail, action []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, rule_id, code, level, fingerprint, state, COALESCE(target_type, ''), target_id,
		       title, summary, action, detail, first_seen_at, last_seen_at, count,
		       acknowledged_by, acknowledged_at, resolved_by, resolved_at, resolution_note
		FROM alerts WHERE id = $1`, id).Scan(
		&alert.ID, &alert.RuleID, &alert.Code, &alert.Level, &alert.Fingerprint, &alert.State,
		&alert.TargetType, &alert.TargetID, &alert.Title, &alert.Summary, &action, &detail,
		&alert.FirstSeenAt, &alert.LastSeenAt, &alert.Count, &alert.AcknowledgedBy,
		&alert.AcknowledgedAt, &alert.ResolvedBy, &alert.ResolvedAt, &alert.ResolutionNote,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(action) > 0 {
		_ = json.Unmarshal(action, &alert.Action)
	}
	if len(detail) > 0 {
		_ = json.Unmarshal(detail, &alert.Detail)
	}
	return &alert, nil
}
