package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// TrafficPoint is one bounded traffic aggregation bucket.
type TrafficPoint struct {
	At       time.Time `json:"at"`
	BytesIn  int64     `json:"bytes_in"`
	BytesOut int64     `json:"bytes_out"`
	Sessions int       `json:"sessions"`
}

type TrafficRankGroup string

const (
	TrafficRankByCertificate TrafficRankGroup = "certificate"
	TrafficRankByUser        TrafficRankGroup = "user"
)

// TrafficRank is an aggregate for one certificate or one account.
type TrafficRank struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Subtitle string `json:"subtitle,omitempty"`
	BytesIn  int64  `json:"bytes_in"`
	BytesOut int64  `json:"bytes_out"`
	Sessions int    `json:"sessions"`
}

var trafficLocation = func() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("UTC+08:00", 8*60*60)
	}
	return location
}()

const trafficBucketSQL = `
WITH bounds AS (
  SELECT $1::timestamptz AS from_at, $2::timestamptz AS to_at
), window_sessions AS (
  SELECT DISTINCT ts.session_id
  FROM traffic_samples ts
  JOIN bounds b ON ts.sampled_at >= b.from_at AND ts.sampled_at < b.to_at
), prior_samples AS (
  SELECT previous.session_id, previous.sampled_at, previous.bytes_in, previous.bytes_out
  FROM window_sessions active
  CROSS JOIN bounds b
  CROSS JOIN LATERAL (
    SELECT ts.session_id, ts.sampled_at, ts.bytes_in, ts.bytes_out
    FROM traffic_samples ts
    WHERE ts.session_id = active.session_id AND ts.sampled_at < b.from_at
    ORDER BY ts.sampled_at DESC
    LIMIT 1
  ) previous
), ordered AS (
  SELECT samples.session_id, samples.sampled_at, samples.bytes_in, samples.bytes_out,
         lag(samples.bytes_in) OVER (PARTITION BY samples.session_id ORDER BY samples.sampled_at) AS previous_in,
         lag(samples.bytes_out) OVER (PARTITION BY samples.session_id ORDER BY samples.sampled_at) AS previous_out
  FROM (
    SELECT ts.session_id, ts.sampled_at, ts.bytes_in, ts.bytes_out
    FROM traffic_samples ts
    JOIN bounds b ON ts.sampled_at >= b.from_at AND ts.sampled_at < b.to_at
    UNION ALL
    SELECT session_id, sampled_at, bytes_in, bytes_out FROM prior_samples
  ) samples
), increments AS (
  SELECT o.session_id, o.sampled_at,
         GREATEST(o.bytes_in - COALESCE(o.previous_in, 0), 0) AS bytes_in,
         GREATEST(o.bytes_out - COALESCE(o.previous_out, 0), 0) AS bytes_out
  FROM ordered o
  JOIN bounds b ON o.sampled_at >= b.from_at AND o.sampled_at < b.to_at
)
`

func trafficWindow(window string) (from, to time.Time, err error) {
	return trafficWindowAt(window, time.Now())
}

func trafficWindowAt(window string, now time.Time) (from, to time.Time, err error) {
	localNow := now.In(trafficLocation)
	to = localNow
	day := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, trafficLocation)
	switch window {
	case "day":
		from = day
	case "week":
		daysSinceMonday := (int(day.Weekday()) + 6) % 7
		from = day.AddDate(0, 0, -daysSinceMonday)
	case "month":
		from = time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, trafficLocation)
	default:
		return time.Time{}, time.Time{}, errors.New("invalid traffic window")
	}
	return from, to, nil
}

func scanTrafficRows(rows *sql.Rows) ([]TrafficPoint, error) {
	result := make([]TrafficPoint, 0, 64)
	for rows.Next() {
		var item TrafficPoint
		if err := rows.Scan(&item.At, &item.BytesIn, &item.BytesOut, &item.Sessions); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// TrafficSummaryStats returns deltas in the selected Beijing calendar window.
func (s *Store) TrafficSummaryStats(ctx context.Context, window string) (TrafficSummary, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return TrafficSummary{}, err
	}
	return s.trafficSummaryInWindow(ctx, window, from, to)
}

func (s *Store) trafficSummaryInWindow(ctx context.Context, window string, from, to time.Time) (TrafficSummary, error) {
	var summary TrafficSummary
	err := s.DB.QueryRowContext(ctx, trafficBucketSQL+`
SELECT COALESCE(SUM(i.bytes_in), 0), COALESCE(SUM(i.bytes_out), 0),
       COUNT(DISTINCT i.session_id)
FROM increments i`, from, to).Scan(&summary.BytesIn, &summary.BytesOut, &summary.Sessions)
	summary.Window = window
	return summary, err
}

// TrafficSeries returns zero-filled buckets aligned to the selected local calendar period.
func (s *Store) TrafficSeries(ctx context.Context, window string) ([]TrafficPoint, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return nil, err
	}
	return s.trafficSeriesInWindow(ctx, window, from, to)
}

func (s *Store) trafficSeriesInWindow(ctx context.Context, window string, from, to time.Time) ([]TrafficPoint, error) {
	bucket, step := trafficBucket(window)
	firstBucket := trafficBucketFloor(from, window)
	lastBucket := trafficBucketFloor(to, window)
	if !to.After(lastBucket) {
		lastBucket = lastBucket.Add(-step)
	}
	rows, err := s.DB.QueryContext(ctx, trafficBucketSQL+`
, buckets AS (
  SELECT generate_series($3::timestamptz, $4::timestamptz, $5::bigint * interval '1 second') AS bucket_at
), sampled AS (
  SELECT b.bucket_at,
         GREATEST(COALESCE(SUM(i.bytes_in), 0), 0) AS bytes_in,
         GREATEST(COALESCE(SUM(i.bytes_out), 0), 0) AS bytes_out
  FROM buckets b
  LEFT JOIN increments i
    ON date_trunc('`+bucket+`', i.sampled_at AT TIME ZONE 'Asia/Shanghai')
       AT TIME ZONE 'Asia/Shanghai' = b.bucket_at
  GROUP BY b.bucket_at
)
SELECT bucket_at, bytes_in, bytes_out, 0
FROM sampled ORDER BY bucket_at`, from, to, firstBucket, lastBucket, int64(step/time.Second))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTrafficRows(rows)
}

func trafficBucket(window string) (bucket string, step time.Duration) {
	switch window {
	case "day":
		return "hour", time.Hour
	case "week":
		return "day", 24 * time.Hour
	default:
		return "day", 24 * time.Hour
	}
}

func trafficBucketFloor(at time.Time, window string) time.Time {
	local := at.In(trafficLocation)
	switch window {
	case "day":
		return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, trafficLocation)
	case "week":
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, trafficLocation)
	default:
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, trafficLocation)
	}
}

// TrafficRanks aggregates sessions by the selected identity before applying limit.
func (s *Store) TrafficRanks(ctx context.Context, window string, groupBy TrafficRankGroup, limit int) ([]TrafficRank, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return nil, err
	}
	return s.trafficRanksInWindow(ctx, from, to, groupBy, limit)
}

func (s *Store) trafficRanksInWindow(ctx context.Context, from, to time.Time, groupBy TrafficRankGroup, limit int) ([]TrafficRank, error) {
	if groupBy != TrafficRankByCertificate && groupBy != TrafficRankByUser {
		return nil, errors.New("invalid traffic rank group")
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	keyExpr := `COALESCE('certificate:' || COALESCE(s.certificate_id, legacy.certificate_id)::text, 'common_name:' || s.common_name)`
	certificateIDExpr := `COALESCE(s.certificate_id, legacy.certificate_id)`
	labelExpr := `COALESCE(NULLIF(d.name, ''), s.common_name)`
	subtitleExpr := `s.common_name`
	if groupBy == TrafficRankByUser {
		keyExpr = `CASE WHEN d.user_id IS NULL THEN 'unassigned' ELSE 'user:' || d.user_id::text END`
		labelExpr = `CASE WHEN d.user_id IS NULL THEN '独立证书' ELSE COALESCE(NULLIF(u.display_name, ''), u.username) END`
		subtitleExpr = `CASE WHEN d.user_id IS NULL THEN '' ELSE u.username END`
	}
	query := trafficBucketSQL + `
SELECT ` + keyExpr + ` AS rank_key,
       MAX(` + labelExpr + `) AS label,
       MAX(NULLIF(` + subtitleExpr + `, '')) AS subtitle,
       COALESCE(SUM(i.bytes_in), 0), COALESCE(SUM(i.bytes_out), 0),
       COUNT(DISTINCT i.session_id)
FROM increments i
JOIN vpn_sessions s ON s.id = i.session_id
LEFT JOIN LATERAL (
  SELECT c.id, c.certificate_id
  FROM certificate_versions c
  WHERE c.id = s.certificate_version_id
     OR (s.certificate_version_id IS NULL AND s.certificate_id IS NULL AND c.common_name = s.common_name)
  ORDER BY c.issued_at DESC, c.id DESC
  LIMIT 1
) legacy ON true
LEFT JOIN certificates d ON d.id = ` + certificateIDExpr + `
LEFT JOIN users u ON u.id = d.user_id
GROUP BY ` + keyExpr + `
ORDER BY SUM(i.bytes_in + i.bytes_out) DESC, rank_key
LIMIT $3`
	rows, err := s.DB.QueryContext(ctx, query, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]TrafficRank, 0, limit)
	for rows.Next() {
		var item TrafficRank
		var subtitle sql.NullString
		if err := rows.Scan(&item.Key, &item.Label, &subtitle, &item.BytesIn, &item.BytesOut, &item.Sessions); err != nil {
			return nil, err
		}
		if subtitle.Valid {
			item.Subtitle = subtitle.String
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// UserTrafficSummary applies the same incremental-counter rule to certificates
// owned by one portal user.
func (s *Store) UserTrafficSummary(ctx context.Context, userID uuid.UUID, window string) (TrafficSummary, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return TrafficSummary{}, err
	}
	var summary TrafficSummary
	err = s.DB.QueryRowContext(ctx, trafficBucketSQL+`, owned AS (
  SELECT DISTINCT ts.session_id
  FROM traffic_samples ts JOIN vpn_sessions s ON s.id = ts.session_id
  JOIN certificates d ON d.id = s.certificate_id
  WHERE d.user_id = $3 AND d.deleted_at IS NULL
)
SELECT COALESCE(SUM(i.bytes_in), 0), COALESCE(SUM(i.bytes_out), 0),
       (SELECT COUNT(*) FROM owned)
FROM increments i JOIN owned o ON o.session_id = i.session_id`, from, to, userID).
		Scan(&summary.BytesIn, &summary.BytesOut, &summary.Sessions)
	summary.Window = window
	return summary, err
}

// TrafficSummary is the compact result used by admin and portal dashboards.
type TrafficSummary struct {
	Window   string `json:"window"`
	BytesIn  int64  `json:"bytes_in"`
	BytesOut int64  `json:"bytes_out"`
	Sessions int    `json:"sessions"`
}
