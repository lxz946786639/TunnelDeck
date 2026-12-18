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

// TrafficRank is a per-device or per-user traffic aggregate.
type TrafficRank struct {
	DeviceID   uuid.UUID `json:"device_id,omitempty"`
	DeviceName string    `json:"device_name,omitempty"`
	CommonName string    `json:"common_name"`
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
	Sessions   int       `json:"sessions"`
}

// TrafficQuery describes a caller-supplied, bounded reporting window.
type TrafficQuery struct {
	From time.Time
	To   time.Time
}

const trafficBucketSQL = `
WITH bounds AS (
  SELECT $1::timestamptz AS from_at, $2::timestamptz AS to_at
), ordered AS (
  SELECT ts.session_id, ts.sampled_at, ts.bytes_in, ts.bytes_out,
         lag(ts.bytes_in)  OVER (PARTITION BY ts.session_id ORDER BY ts.sampled_at) AS previous_in,
         lag(ts.bytes_out) OVER (PARTITION BY ts.session_id ORDER BY ts.sampled_at) AS previous_out
  FROM traffic_samples ts
  JOIN bounds b ON ts.sampled_at >= b.from_at AND ts.sampled_at < b.to_at
), increments AS (
  SELECT o.session_id, o.sampled_at,
         GREATEST(o.bytes_in - COALESCE(o.previous_in, 0), 0) AS bytes_in,
         GREATEST(o.bytes_out - COALESCE(o.previous_out, 0), 0) AS bytes_out
  FROM ordered o
)
`

func trafficWindow(window string) (from, to time.Time, err error) {
	to = time.Now().UTC()
	switch window {
	case "day":
		from = to.Add(-24 * time.Hour)
	case "week":
		from = to.AddDate(0, 0, -7)
	case "month":
		from = to.AddDate(0, -1, 0)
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

// TrafficSummaryStats returns incremental traffic totals based on sampled
// counters. The first sample for a session establishes its baseline and is not
// counted, preventing repeated cumulative OpenVPN counters from being summed.
func (s *Store) TrafficSummaryStats(ctx context.Context, window string) (TrafficSummary, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return TrafficSummary{}, err
	}
	var summary TrafficSummary
	err = s.DB.QueryRowContext(ctx, trafficBucketSQL+`
SELECT COALESCE(SUM(i.bytes_in), 0), COALESCE(SUM(i.bytes_out), 0),
       (SELECT COUNT(DISTINCT session_id) FROM increments)
FROM increments i`, from, to).Scan(&summary.BytesIn, &summary.BytesOut, &summary.Sessions)
	summary.Window = window
	return summary, err
}

// TrafficSeries returns evenly sized daily, weekly or monthly buckets. Empty
// buckets are returned as zero so dashboards do not mistake gaps for totals.
func (s *Store) TrafficSeries(ctx context.Context, window string) ([]TrafficPoint, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return nil, err
	}
	bucket, step := trafficBucket(window)
	// The bucket CTE chain continues the shared increments CTE; the second
	// window CTE is named window_bounds because Postgres rejects duplicate
	// CTE names ("bounds") within one WITH list.
	rows, err := s.DB.QueryContext(ctx, trafficBucketSQL+`
, window_bounds AS (
  SELECT
    date_trunc('`+bucket+`', $1::timestamptz) AS from_bucket,
    date_trunc('`+bucket+`', $2::timestamptz) AS to_bucket,
    $3::interval AS step
), buckets AS (
  SELECT generate_series(from_bucket, to_bucket - step, step) AS bucket_at
  FROM window_bounds
), sampled AS (
  SELECT b.bucket_at,
         GREATEST(COALESCE(SUM(i.bytes_in), 0), 0) AS bytes_in,
         GREATEST(COALESCE(SUM(i.bytes_out), 0), 0) AS bytes_out
  FROM buckets b
  LEFT JOIN increments i ON date_trunc('`+bucket+`', i.sampled_at) = b.bucket_at
  GROUP BY b.bucket_at
)
SELECT bucket_at, bytes_in, bytes_out, 0
FROM sampled ORDER BY bucket_at`, from, to, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result, err := scanTrafficRows(rows)
	if err != nil {
		return nil, err
	}
	byTime := make(map[int64]TrafficPoint, len(result))
	for _, item := range result {
		byTime[item.At.UTC().Unix()] = item
	}
	filled := make([]TrafficPoint, 0, trafficSeriesBucketCount(window))
	for at := from.UTC(); at.Before(to.UTC()); at = at.Add(step) {
		value := byTime[at.Unix()]
		value.At = at
		filled = append(filled, value)
	}
	return filled, nil
}

func trafficBucket(window string) (bucket string, step time.Duration) {
	switch window {
	case "day":
		return "hour", time.Hour
	case "week":
		return "day", 24 * time.Hour
	default:
		return "week", 7 * 24 * time.Hour
	}
}

func trafficSeriesBucketCount(window string) int {
	switch window {
	case "day":
		return 24
	case "week":
		return 7
	default:
		return 5
	}
}

func bucketDuration(unit string) time.Duration {
	switch unit {
	case "hour":
		return time.Hour
	case "day":
		return 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}

// TrafficRanks returns the highest-traffic devices in the selected window.
func (s *Store) TrafficRanks(ctx context.Context, window string, limit int) ([]TrafficRank, error) {
	from, to, err := trafficWindow(window)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.DB.QueryContext(ctx, trafficBucketSQL+`
SELECT i.session_id, COALESCE(SUM(i.bytes_in), 0), COALESCE(SUM(i.bytes_out), 0), COUNT(*)
FROM increments i
GROUP BY i.session_id
ORDER BY COALESCE(SUM(i.bytes_in + i.bytes_out), 0) DESC, i.session_id
LIMIT $3`, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0, limit)
	totals := make(map[uuid.UUID]TrafficRank)
	for rows.Next() {
		var id uuid.UUID
		var item TrafficRank
		if err := rows.Scan(&id, &item.BytesIn, &item.BytesOut, &item.Sessions); err != nil {
			return nil, err
		}
		ids = append(ids, id)
		totals[id] = item
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := make([]TrafficRank, 0, len(ids))
	for _, id := range ids {
		item := totals[id]
		var deviceID uuid.UUID
		var deviceName string
		err := s.DB.QueryRowContext(ctx, `
SELECT COALESCE(s.device_id, '00000000-0000-0000-0000-000000000000'::uuid),
       COALESCE(d.name, s.common_name)
FROM vpn_sessions s LEFT JOIN devices d ON d.id = s.device_id
WHERE s.id = $1`, id).Scan(&deviceID, &deviceName)
		if err != nil {
			return nil, err
		}
		item.DeviceID = deviceID
		item.DeviceName = deviceName
		var commonName string
		_ = s.DB.QueryRowContext(ctx, `SELECT common_name FROM vpn_sessions WHERE id = $1`, id).Scan(&commonName)
		item.CommonName = commonName
		result = append(result, item)
	}
	return result, nil
}

// UserTrafficSummary applies the same incremental-counter rule to devices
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
  JOIN devices d ON d.id = s.device_id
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
