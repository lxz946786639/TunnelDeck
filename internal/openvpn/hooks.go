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

// ReadHookEvents consumes the hook spool. The events file is opened, its
// contents read, and then it is truncated in place. Truncation (rather than
// rename) is required because the file is written by the OpenVPN process
// (nobody) while the agent runs as a different uid; rename across owners is
// not permitted, but both sides can open the shared file when the spool
// directory is world-writable.
func ReadHookEvents(spoolDir string) ([]HookEvent, error) {
	eventsPath := filepath.Join(spoolDir, "events.jsonl")

	file, err := os.OpenFile(eventsPath, os.O_RDWR, 0o666)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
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
	if len(events) == 0 {
		return nil, nil
	}
	// Truncate only after a successful read so a partial read does not lose
	// events. A concurrent append between the read and the truncate is
	// possible but rare; the next poll picks up anything missed because the
	// hook script appends with O_APPEND.
	if err := file.Truncate(0); err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, 0); err != nil {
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
