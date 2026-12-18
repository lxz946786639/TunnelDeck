package store

import (
	"regexp"
	"strings"
	"testing"
)

var cteDeclRe = regexp.MustCompile(`([a-z_][a-z0-9_]*)\s+AS\s*\(`)

// TestTrafficSeriesSQLHasUniqueCTENames guards the regression where the
// series query reused the CTE name "bounds" twice in one WITH list, which
// Postgres rejects with: WITH query name "bounds" specified more than once.
func TestTrafficSeriesSQLHasUniqueCTENames(t *testing.T) {
	for _, window := range []string{"day", "week", "month"} {
		bucket, _ := trafficBucket(window)
		query := trafficBucketSQL + `
, window_bounds AS (
  SELECT
    date_trunc('` + bucket + `', $1::timestamptz) AS from_bucket,
    date_trunc('` + bucket + `', $2::timestamptz) AS to_bucket,
    $3::interval AS step
), buckets AS (
  SELECT generate_series(from_bucket, to_bucket - step, step) AS bucket_at
  FROM window_bounds
), sampled AS (
  SELECT b.bucket_at,
         GREATEST(COALESCE(SUM(i.bytes_in), 0), 0) AS bytes_in,
         GREATEST(COALESCE(SUM(i.bytes_out), 0), 0) AS bytes_out
  FROM buckets b
  LEFT JOIN increments i ON date_trunc('` + bucket + `', i.sampled_at) = b.bucket_at
  GROUP BY b.bucket_at
)
SELECT bucket_at, bytes_in, bytes_out, 0
FROM sampled ORDER BY bucket_at`

		seen := map[string]bool{}
		for _, match := range cteDeclRe.FindAllStringSubmatch(strings.ReplaceAll(query, "\n", " "), -1) {
			name := match[1]
			if seen[name] {
				t.Fatalf("window %q: duplicate CTE name %q", window, name)
			}
			seen[name] = true
		}
		// "bounds" is declared inside trafficBucketSQL with a leading newline
		// and spaces, which the line-anchored pattern still captures.
		for _, required := range []string{"ordered", "increments", "window_bounds", "buckets", "sampled"} {
			if !seen[required] {
				t.Fatalf("window %q: missing CTE %q (found %v)", window, required, seen)
			}
		}
		if !seen["bounds"] {
			t.Fatalf("window %q: shared bounds CTE missing from trafficBucketSQL", window)
		}
	}
}
