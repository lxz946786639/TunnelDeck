package openvpn

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// HookEvent is one client-connect/client-disconnect record produced by the
// OpenVPN hook scripts in the shared spool directory.
type HookEvent struct {
	Event         string `json:"event"`
	CommonName    string `json:"common_name"`
	UnixTime      int64  `json:"unix_time"`
	BytesReceived int64  `json:"bytes_received"`
	BytesSent     int64  `json:"bytes_sent"`
	RemoteIP      string `json:"remote_ip,omitempty"`
	Duration      int64  `json:"duration,omitempty"`
	Reason        string `json:"reason,omitempty"`
	RecordedAt    int64  `json:"recorded_at"`
}

// ReadHookEvents atomically consumes the hook spool: the events file is
// renamed to a private temporary name before reading, so events appended by
// OpenVPN while we read are not lost and are picked up by the next call.
// Returns events in file order.
func ReadHookEvents(spoolDir string) ([]HookEvent, error) {
	eventsPath := filepath.Join(spoolDir, "events.jsonl")
	tmpPath := filepath.Join(spoolDir, "events.jsonl.consuming")

	if err := os.Rename(eventsPath, tmpPath); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer os.Remove(tmpPath)

	file, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var events []HookEvent
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event HookEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Event == "" || event.CommonName == "" {
			continue
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

// HookEventAt converts the hook record time to a UTC timestamp, falling back
// to the recorded-at field when the connection time is missing.
func (e HookEvent) EventAt() time.Time {
	secs := e.UnixTime
	if secs == 0 {
		secs = e.RecordedAt
	}
	if secs == 0 {
		return time.Now().UTC()
	}
	return time.Unix(secs, 0).UTC()
}

// SortHookEventsByTime orders events for deterministic processing.
func SortHookEventsByTime(events []HookEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].EventAt().Before(events[j].EventAt())
	})
}
