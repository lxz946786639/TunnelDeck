package openvpn

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHookEventsConsumesSpoolAtomically(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	content := `{"event":"connected","common_name":"dev-a","unix_time":100,"bytes_received":10,"bytes_sent":20,"remote_ip":"10.8.0.2","recorded_at":100}
{"event":"disconnected","common_name":"dev-a","unix_time":100,"duration":60,"reason":"client-initiated shutdown","bytes_received":30,"bytes_sent":40,"recorded_at":160}
`
	if err := os.WriteFile(spool, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	events, err := ReadHookEvents(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d: %#v", len(events), events)
	}
	if events[0].Event != "connected" || events[0].CommonName != "dev-a" || events[0].BytesReceived != 10 {
		t.Fatalf("unexpected first event: %#v", events[0])
	}
	if events[1].Event != "disconnected" || events[1].Reason != "client-initiated shutdown" || events[1].Duration != 60 {
		t.Fatalf("unexpected second event: %#v", events[1])
	}

	// The spool file is truncated in place after consumption.
	info, err := os.Stat(spool)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("expected spool file truncated to 0, got size %d", info.Size())
	}

	// A second call with no new events returns nothing.
	events, err = ReadHookEvents(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("expected no events after consumption, got %#v", events)
	}
}

func TestReadHookEventsSkipsMalformedLines(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	content := `not json
{"event":"connected","common_name":"dev-b","unix_time":200,"recorded_at":200}
{"event":"","common_name":"dev-c","unix_time":201,"recorded_at":201}
{"event":"connected","common_name":"","unix_time":202,"recorded_at":202}
`
	if err := os.WriteFile(spool, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := ReadHookEvents(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].CommonName != "dev-b" {
		t.Fatalf("expected only the valid event, got %#v", events)
	}
}

func TestReadHookEventsMissingSpool(t *testing.T) {
	dir := t.TempDir()
	events, err := ReadHookEvents(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("expected no events for missing spool, got %#v", events)
	}
}

func TestHookEventAt(t *testing.T) {
	e := HookEvent{UnixTime: 1797595308, RecordedAt: 1797595400}
	if e.EventAt().Unix() != 1797595308 {
		t.Fatalf("unexpected event time: %v", e.EventAt())
	}
	e = HookEvent{RecordedAt: 1797595400}
	if e.EventAt().Unix() != 1797595400 {
		t.Fatalf("expected fallback to recorded_at: %v", e.EventAt())
	}
}
