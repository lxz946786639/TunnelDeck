package store

import (
	"strings"
	"testing"
	"time"
)

func TestTrafficWindowUsesBeijingCalendarPeriods(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 22, 1, 31, 0, 0, time.UTC) // Tuesday, 09:31 Beijing
	tests := []struct {
		window string
		from   time.Time
	}{
		{"day", time.Date(2026, time.December, 22, 0, 0, 0, 0, location)},
		{"week", time.Date(2026, time.December, 21, 0, 0, 0, 0, location)},
		{"month", time.Date(2026, time.December, 1, 0, 0, 0, 0, location)},
	}
	for _, test := range tests {
		from, to, err := trafficWindowAt(test.window, now)
		if err != nil {
			t.Fatalf("trafficWindowAt(%q): %v", test.window, err)
		}
		if !from.Equal(test.from) || !to.Equal(now) {
			t.Errorf("trafficWindowAt(%q) = [%s, %s), want [%s, %s)", test.window, from, to, test.from, now)
		}
	}
	weekStart, _, err := trafficWindowAt("week", time.Date(2026, time.December, 20, 23, 30, 0, 0, time.UTC)) // Monday Beijing
	if err != nil || !weekStart.Equal(time.Date(2026, time.December, 21, 0, 0, 0, 0, location)) {
		t.Fatalf("week starting after UTC midnight = %s, %v", weekStart, err)
	}
}

func TestTrafficBucketsAlignToBeijingCalendar(t *testing.T) {
	location := trafficLocation
	now := time.Date(2026, time.December, 22, 1, 31, 0, 0, time.UTC)
	from, _, _ := trafficWindowAt("day", now)
	if got, want := trafficBucketFloor(from.Add(90*time.Minute), "day"), from.Add(time.Hour); !got.Equal(want) {
		t.Fatalf("hour floor = %s, want %s", got, want)
	}
	monthStart := time.Date(2026, time.December, 1, 0, 0, 0, 0, location)
	if got := trafficBucketFloor(monthStart.Add(36*time.Hour), "month"); !got.Equal(monthStart.Add(24 * time.Hour)) {
		t.Fatalf("monthly daily floor = %s, want %s", got, monthStart.Add(24*time.Hour))
	}
	if bucket, step := trafficBucket("month"); bucket != "day" || step != 24*time.Hour {
		t.Fatalf("monthly bucket = (%q, %s), want daily buckets", bucket, step)
	}
	weekStart := time.Date(2026, time.December, 21, 0, 0, 0, 0, location)
	if got := trafficBucketFloor(weekStart.Add(12*time.Hour), "week"); !got.Equal(weekStart) {
		t.Fatalf("weekly day floor = %s, want %s", got, weekStart)
	}
}

func TestTrafficBucketSQLUsesPriorWindowBaseline(t *testing.T) {
	for _, required := range []string{"window_sessions AS (", "prior_samples AS (", "ORDER BY ts.sampled_at DESC", "ts.sampled_at < b.from_at", "increments AS ("} {
		if !strings.Contains(trafficBucketSQL, required) {
			t.Errorf("traffic query is missing %q", required)
		}
	}
}
