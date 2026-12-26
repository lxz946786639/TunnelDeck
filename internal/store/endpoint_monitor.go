package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

// Endpoint monitor defaults; they match migration 036's seeded row and the
// console form options.
const (
	DefaultEndpointMonitorIntervalSeconds = 60
	DefaultEndpointMonitorWindowDays      = 7
	endpointCheckRecentLimit              = 60
)

// EndpointMonitorSettings is the singleton monitor configuration row
// (客户端接入 → 可用性监控).
type EndpointMonitorSettings struct {
	Enabled         bool      `json:"enabled"`
	IntervalSeconds int       `json:"interval_seconds"`
	WindowDays      int       `json:"window_days"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// EndpointCheck is one recorded monitor probe result. Manual connectivity
// tests are ephemeral and never stored, so every row here comes from the
// background monitor.
type EndpointCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	OK        bool      `json:"ok"`
	LatencyMS *int      `json:"latency_ms"`
	Error     string    `json:"error,omitempty"`
}

// EndpointMonitorStats aggregates the check history inside the window.
// AvailabilityPercent is nil when no checks exist yet.
type EndpointMonitorStats struct {
	TotalChecks         int             `json:"total_checks"`
	OKChecks            int             `json:"ok_checks"`
	AvailabilityPercent *float64        `json:"availability_percent"`
	LastCheck           *EndpointCheck  `json:"last_check"`
	Recent              []EndpointCheck `json:"recent"`
}

// GetEndpointMonitorSettings returns the singleton row. Migration 036 seeds
// it; a missing row (defensive) yields the defaults without error.
func (s *Store) GetEndpointMonitorSettings(ctx context.Context) (EndpointMonitorSettings, error) {
	var settings EndpointMonitorSettings
	err := s.DB.QueryRowContext(ctx, `
		SELECT enabled, interval_seconds, window_days, updated_at
		FROM endpoint_monitor_settings WHERE id = TRUE`).
		Scan(&settings.Enabled, &settings.IntervalSeconds, &settings.WindowDays, &settings.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return EndpointMonitorSettings{
			IntervalSeconds: DefaultEndpointMonitorIntervalSeconds,
			WindowDays:      DefaultEndpointMonitorWindowDays,
		}, nil
	}
	if err != nil {
		return EndpointMonitorSettings{}, err
	}
	return settings, nil
}

// SaveEndpointMonitorSettings upserts the singleton row and refreshes
// updated_at/updated_by.
func (s *Store) SaveEndpointMonitorSettings(ctx context.Context, enabled bool, intervalSeconds, windowDays int, updatedBy *uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO endpoint_monitor_settings(id, enabled, interval_seconds, window_days, updated_by, updated_at)
		VALUES (TRUE, $1, $2, $3, $4, now())
		ON CONFLICT (id) DO UPDATE
		SET enabled = EXCLUDED.enabled,
		    interval_seconds = EXCLUDED.interval_seconds,
		    window_days = EXCLUDED.window_days,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = now()`, enabled, intervalSeconds, windowDays, updatedBy)
	return err
}

// InsertEndpointCheck records one monitor probe. latencyMS is nil for failed
// dials; errMsg carries the human-readable failure reason.
func (s *Store) InsertEndpointCheck(ctx context.Context, ok bool, latencyMS *int, errMsg *string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO endpoint_checks(ok, latency_ms, error) VALUES ($1, $2, $3)`,
		ok, latencyMS, errMsg)
	return err
}

// GetEndpointMonitorStats aggregates checks inside the last windowDays days:
// totals, availability percent (2 decimals, nil without data), the newest
// check and the most recent endpointCheckRecentLimit entries (newest first).
func (s *Store) GetEndpointMonitorStats(ctx context.Context, windowDays int) (EndpointMonitorStats, error) {
	stats := EndpointMonitorStats{Recent: []EndpointCheck{}}
	if windowDays < 1 {
		windowDays = DefaultEndpointMonitorWindowDays
	}
	if err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE ok)
		FROM endpoint_checks
		WHERE checked_at >= now() - make_interval(days => $1)`, windowDays).
		Scan(&stats.TotalChecks, &stats.OKChecks); err != nil {
		return EndpointMonitorStats{}, err
	}
	if stats.TotalChecks > 0 {
		percent := math.Round(float64(stats.OKChecks)/float64(stats.TotalChecks)*10000) / 100
		stats.AvailabilityPercent = &percent
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT checked_at, ok, latency_ms, error
		FROM endpoint_checks
		WHERE checked_at >= now() - make_interval(days => $1)
		ORDER BY checked_at DESC, id DESC
		LIMIT $2`, windowDays, endpointCheckRecentLimit)
	if err != nil {
		return EndpointMonitorStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			check   EndpointCheck
			latency sql.NullInt64
			errText sql.NullString
		)
		if err := rows.Scan(&check.CheckedAt, &check.OK, &latency, &errText); err != nil {
			return EndpointMonitorStats{}, err
		}
		if latency.Valid {
			value := int(latency.Int64)
			check.LatencyMS = &value
		}
		check.Error = errText.String
		stats.Recent = append(stats.Recent, check)
	}
	if err := rows.Err(); err != nil {
		return EndpointMonitorStats{}, err
	}
	if len(stats.Recent) > 0 {
		last := stats.Recent[0]
		stats.LastCheck = &last
	}
	return stats, nil
}

// PurgeEndpointChecksOutsideWindow deletes checks older than the statistics
// window so the history table stays bounded.
func (s *Store) PurgeEndpointChecksOutsideWindow(ctx context.Context, windowDays int) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		DELETE FROM endpoint_checks
		WHERE checked_at < now() - make_interval(days => $1)`, windowDays)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
