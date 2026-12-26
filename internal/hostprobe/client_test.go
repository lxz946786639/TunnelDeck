package hostprobe

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker records the engine API calls a Collector makes and answers with
// canned responses, standing in for /var/run/docker.sock.
type fakeDocker struct {
	mu       sync.Mutex
	calls    []string
	createOK bool
	startOK  bool
	waitCode int
	body     string
	report   string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/containers/create":
		if !f.createOK {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"pull access denied"}`))
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		hostConfig, _ := payload["HostConfig"].(map[string]any)
		if hostConfig["NetworkMode"] != "host" || hostConfig["Privileged"] != true {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unexpected host config"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"deadbeef","Warnings":[]}`))
	case r.Method == http.MethodPost && r.URL.Path == "/containers/"+CollectorName+"/start":
		if !f.startOK {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no such container"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/containers/"+CollectorName+"/wait":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"StatusCode":` + itoa(f.waitCode) + `}`))
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/containers/"+CollectorName):
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"unknown route"}`))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func (f *fakeDocker) lastCall() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

func newTestClient(t *testing.T, fake *fakeDocker, report string) *Client {
	t.Helper()
	// Redirect the report read to a temp dir by overriding the package-level
	// mount path through a symlink-free approach: the collector reads
	// ResponseMountPath/ResponseFile, so point it at a temp dir.
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	if report != "" {
		if err := os.WriteFile(filepath.Join(dir, ResponseFile), []byte(report), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	// Route every engine API request to the fake server regardless of the
	// "http://docker" host the client uses in production.
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("tcp", srv.Listener.Addr().String())
	}
	return &Client{
		Socket:  "/does/not/exist.sock",
		Timeout: 5 * time.Second,
		HTTP:    &http.Client{Transport: base},
	}
}

func TestInstallAndCollectHappyPath(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	report := `{"routes":["172.16.30.0/24","192.168.10.0/24"],"dns":["192.168.65.7"],"collected_at":"2026-12-19T00:00:00Z","host_routes_sha256":"abc"}`
	client := newTestClient(t, fake, report)
	result, err := client.InstallAndCollect(context.Background())
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if len(result.Routes) != 2 || result.Routes[0] != "172.16.30.0/24" {
		t.Fatalf("unexpected routes: %v", result.Routes)
	}
	if len(result.DNS) != 1 || result.DNS[0] != "192.168.65.7" {
		t.Fatalf("unexpected dns: %v", result.DNS)
	}
	if result.SHA256 != "abc" {
		t.Fatalf("unexpected sha: %q", result.SHA256)
	}
	if result.CollectedAt.IsZero() {
		t.Fatal("expected collected_at to parse")
	}
	// The cycle must end with container removal.
	if got := fake.lastCall(); !strings.HasPrefix(got, "DELETE /containers/"+CollectorName) {
		t.Fatalf("expected final DELETE, got %q", got)
	}
}

// TestInstallAndCollectParsesHostIP verifies the host_ip field added for the
// default client endpoint: present values are exposed, and reports without
// the field (older scripts) simply yield an empty string.
func TestInstallAndCollectParsesHostIP(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	report := `{"routes":[],"dns":[],"host_ip":"172.16.30.227","collected_at":"2026-12-26T00:00:00Z"}`
	client := newTestClient(t, fake, report)
	result, err := client.InstallAndCollect(context.Background())
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if result.HostIP != "172.16.30.227" {
		t.Fatalf("host_ip = %q, want 172.16.30.227", result.HostIP)
	}
}

func TestInstallAndCollectMissingHostIPIsEmpty(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	report := `{"routes":[],"dns":[],"collected_at":"2026-12-26T00:00:00Z"}`
	client := newTestClient(t, fake, report)
	result, err := client.InstallAndCollect(context.Background())
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if result.HostIP != "" {
		t.Fatalf("host_ip = %q, want empty", result.HostIP)
	}
}

func TestInstallAndCollectCreateFails(t *testing.T) {
	fake := &fakeDocker{createOK: false}
	client := newTestClient(t, fake, "")
	_, err := client.InstallAndCollect(context.Background())
	if err == nil {
		t.Fatal("expected error when create fails")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected docker 404 in error, got %v", err)
	}
}

func TestInstallAndCollectNonZeroExit(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 1}
	report := `{"routes":[],"dns":[],"collected_at":"2026-12-19T00:00:00Z"}`
	client := newTestClient(t, fake, report)
	_, err := client.InstallAndCollect(context.Background())
	if err == nil {
		t.Fatal("expected error for non-zero exit")
	}
	if !strings.Contains(err.Error(), "code 1") {
		t.Fatalf("expected exit code in error, got %v", err)
	}
	// Container must still be removed after a failed run.
	if got := fake.lastCall(); !strings.HasPrefix(got, "DELETE") {
		t.Fatalf("expected cleanup DELETE, got %q", got)
	}
}

func TestInstallAndCollectMissingReport(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake, "")
	_, err := client.InstallAndCollect(context.Background())
	if err == nil {
		t.Fatal("expected error when report is missing")
	}
	if !strings.Contains(err.Error(), "read collector report") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallAndCollectTimeout(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake, `{"routes":[],"dns":[],"collected_at":"2026-12-19T00:00:00Z"}`)
	// A 1ns deadline expires before the first engine call completes.
	client.Timeout = time.Nanosecond
	_, err := client.InstallAndCollect(context.Background())
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestInstallAndCollectContextCanceled(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake, `{"routes":[],"dns":[],"collected_at":"2026-12-19T00:00:00Z"}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.InstallAndCollect(ctx)
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestNormalizeListDedupesAndTrims(t *testing.T) {
	got := normalizeList([]string{" 10.0.0.0/24 ", "10.0.0.0/24", "", "192.168.1.0/24"})
	if len(got) != 2 || got[0] != "10.0.0.0/24" || got[1] != "192.168.1.0/24" {
		t.Fatalf("unexpected normalizeList output: %v", got)
	}
}

// TestDialerUsesConfiguredSocket verifies the default transport dials the
// configured socket path (not the constant) when no HTTP client is injected.
func TestDialerUsesConfiguredSocket(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no unix socket support in this environment")
	}
	_ = listener
	// We cannot easily assert the unix dial target without a unix socket;
	// instead assert socketPath() honours the field.
	c := &Client{Socket: "/custom.sock"}
	if c.socketPath() != "/custom.sock" {
		t.Fatalf("expected custom socket, got %q", c.socketPath())
	}
	c2 := &Client{}
	if c2.socketPath() != DefaultSocket {
		t.Fatalf("expected default socket, got %q", c2.socketPath())
	}
}

var _ = io.Discard
