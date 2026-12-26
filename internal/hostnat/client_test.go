package hostnat

import (
	"context"
	"encoding/json"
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
	create   map[string]any
	// report, when non-empty, is written to the shared volume on container
	// create, simulating the collector writing its report.
	report string
	// onApplyRequest, when non-nil, receives the request file contents at
	// create time so tests can assert what the applier would have read.
	onApplyRequest func(string)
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
		f.create = payload
		hostConfig, _ := payload["HostConfig"].(map[string]any)
		if hostConfig["NetworkMode"] != "host" || hostConfig["Privileged"] != true {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unexpected host config"}`))
			return
		}
		if payload["Image"] != CollectorImage {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unexpected image"}`))
			return
		}
		if f.report != "" {
			_ = os.WriteFile(filepath.Join(responseMountPath, ResponseFile), []byte(f.report), 0o644)
		}
		if f.onApplyRequest != nil {
			if body, err := os.ReadFile(filepath.Join(responseMountPath, RequestFile)); err == nil {
				f.onApplyRequest(string(body))
			}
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

func newTestClient(t *testing.T, fake *fakeDocker) *Client {
	t.Helper()
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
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

func TestProbeHappyPath(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0, report: `{"chain":"TunnelDeck","exists":true,"forward_enabled":true,"collected_at":"2026-12-19T00:00:00Z"}`}
	client := newTestClient(t, fake)
	result, err := client.Probe(context.Background())
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !result.Exists || !result.ForwardEnabled || result.Chain != "TunnelDeck" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.CollectedAt.IsZero() {
		t.Fatal("expected collected_at to parse")
	}
	// The probe must pass mode "probe" as the container command.
	if fake.create["Cmd"].([]any)[0] != "probe" {
		t.Fatalf("expected probe cmd, got %v", fake.create["Cmd"])
	}
	// The cycle must end with container removal.
	if got := fake.lastCall(); !strings.HasPrefix(got, "DELETE /containers/"+CollectorName) {
		t.Fatalf("expected final DELETE, got %q", got)
	}
}

func (f *fakeDocker) lastCall() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

func TestProbeCreateFails(t *testing.T) {
	fake := &fakeDocker{createOK: false}
	client := newTestClient(t, fake)
	_, err := client.Probe(context.Background())
	if err == nil {
		t.Fatal("expected error when create fails")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected docker 404 in error, got %v", err)
	}
}

func TestProbeNonZeroExit(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 1, report: `{"chain":"TunnelDeck","exists":false,"forward_enabled":false,"collected_at":"2026-12-19T00:00:00Z"}`}
	client := newTestClient(t, fake)
	_, err := client.Probe(context.Background())
	if err == nil {
		t.Fatal("expected error for non-zero exit")
	}
	if !strings.Contains(err.Error(), "code 1") {
		t.Fatalf("expected exit code in error, got %v", err)
	}
	if got := fake.lastCall(); !strings.HasPrefix(got, "DELETE") {
		t.Fatalf("expected cleanup DELETE, got %q", got)
	}
}

func TestProbeMissingReport(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake)
	_, err := client.Probe(context.Background())
	if err == nil {
		t.Fatal("expected error when report is missing")
	}
	if !strings.Contains(err.Error(), "read collector report") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestProbeTimeout(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake)
	client.Timeout = time.Nanosecond
	_, err := client.Probe(context.Background())
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestApplyHappyPathWritesRequestFile(t *testing.T) {
	fake := &fakeDocker{
		createOK: true, startOK: true, waitCode: 0,
		report: `{"chain":"TunnelDeck","exists":true,"forward_enabled":true,"collected_at":"2026-12-19T00:00:00Z"}`,
	}
	var requestContents string
	fake.onApplyRequest = func(contents string) { requestContents = contents }
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	client := newTestClientWithFake(t, fake, dir)
	result, err := client.Apply(context.Background(), ApplyRequest{
		Enable:       true,
		Chain:        "TunnelDeck",
		Source:       "10.8.0.0/24",
		Destinations: []string{"172.16.30.0/24"},
		Forward:      true,
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !result.Exists || !result.ForwardEnabled {
		t.Fatalf("unexpected result: %+v", result)
	}
	if fake.create["Cmd"].([]any)[0] != "apply" {
		t.Fatalf("expected apply cmd, got %v", fake.create["Cmd"])
	}
	// The applier must have received the validated key=value request.
	for _, want := range []string{"chain=TunnelDeck", "enable=true", "source=10.8.0.0/24", "forward=true", "dest=172.16.30.0/24"} {
		if !strings.Contains(requestContents, want) {
			t.Fatalf("request file missing %q; got %q", want, requestContents)
		}
	}
	// The request file must have been consumed (removed) after the run.
	if _, err := os.Stat(filepath.Join(dir, RequestFile)); !os.IsNotExist(err) {
		t.Fatalf("expected request file to be removed, stat err=%v", err)
	}
}

// newTestClientWithFake is newTestClient with an explicit mount dir.
func newTestClientWithFake(t *testing.T, fake *fakeDocker, dir string) *Client {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("tcp", srv.Listener.Addr().String())
	}
	return &Client{Socket: "/does/not/exist.sock", Timeout: 5 * time.Second, HTTP: &http.Client{Transport: base}}
}

func TestApplyRejectsInvalidChain(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake)
	_, err := client.Apply(context.Background(), ApplyRequest{Enable: true, Chain: "bad;chain", Source: "10.8.0.0/24"})
	if err == nil {
		t.Fatal("expected chain validation error")
	}
	if !strings.Contains(err.Error(), "chain name") {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("expected no docker calls for invalid request, got %v", fake.calls)
	}
}

func TestValidateChainName(t *testing.T) {
	valid := []string{"TunnelDeck", "tunneldeck_nat", "A1-_x", strings.Repeat("a", 28), " TunnelDeck "}
	for _, name := range valid {
		if err := ValidateChainName(name); err != nil {
			t.Errorf("expected %q to be valid: %v", name, err)
		}
	}
	invalid := []string{"", "bad;chain", "has space", "中文链名", strings.Repeat("a", 29),
		"PREROUTING", "postrouting", "OUTPUT", "DOCKER", "docker-user", "DOCKER-USER", "Docker-Ha-Output"}
	for _, name := range invalid {
		if err := ValidateChainName(name); err == nil {
			t.Errorf("expected %q to be invalid", name)
		}
	}
}

func TestApplyRejectsInvalidCIDR(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake)
	_, err := client.Apply(context.Background(), ApplyRequest{Enable: true, Chain: "TunnelDeck", Source: "not-a-cidr"})
	if err == nil {
		t.Fatal("expected source CIDR validation error")
	}
	_, err = client.Apply(context.Background(), ApplyRequest{Enable: true, Chain: "TunnelDeck", Source: "10.8.0.0/24", Destinations: []string{"bad"}})
	if err == nil {
		t.Fatal("expected destination CIDR validation error")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("expected no docker calls for invalid request, got %v", fake.calls)
	}
}

func TestRunStaleReportRemovedBeforeCreate(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	stale := filepath.Join(dir, ResponseFile)
	if err := os.WriteFile(stale, []byte(`{"chain":"STALE","exists":true,"forward_enabled":true,"collected_at":"2020-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("tcp", srv.Listener.Addr().String())
	}
	client := &Client{Socket: "/does/not/exist.sock", Timeout: 5 * time.Second, HTTP: &http.Client{Transport: base}}
	// No report written this run: the stale file must have been removed, so
	// the read fails instead of returning stale data.
	_, err := client.Probe(context.Background())
	if err == nil {
		t.Fatal("expected missing-report error instead of stale result")
	}
	if !strings.Contains(err.Error(), "read collector report") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestApplyWritesOldSourceLine(t *testing.T) {
	fake := &fakeDocker{
		createOK: true, startOK: true, waitCode: 0,
		report: `{"chain":"TunnelDeck","exists":true,"forward_enabled":true,"collected_at":"2026-12-19T00:00:00Z"}`,
	}
	var requestContents string
	fake.onApplyRequest = func(contents string) { requestContents = contents }
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	client := newTestClientWithFake(t, fake, dir)
	_, err := client.Apply(context.Background(), ApplyRequest{
		Enable:    true,
		Chain:     "TunnelDeck",
		Source:    "10.9.0.0/24",
		OldSource: "10.8.0.0/24",
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !strings.Contains(requestContents, "old_source=10.8.0.0/24") {
		t.Fatalf("request file missing old_source line; got %q", requestContents)
	}
}

func TestApplyOmitsEmptyOldSource(t *testing.T) {
	fake := &fakeDocker{
		createOK: true, startOK: true, waitCode: 0,
		report: `{"chain":"TunnelDeck","exists":true,"forward_enabled":true,"collected_at":"2026-12-19T00:00:00Z"}`,
	}
	var requestContents string
	fake.onApplyRequest = func(contents string) { requestContents = contents }
	dir := t.TempDir()
	origMount := responseMountPath
	responseMountPath = dir
	t.Cleanup(func() { responseMountPath = origMount })
	client := newTestClientWithFake(t, fake, dir)
	_, err := client.Apply(context.Background(), ApplyRequest{
		Enable: true,
		Chain:  "TunnelDeck",
		Source: "10.8.0.0/24",
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if strings.Contains(requestContents, "old_source") {
		t.Fatalf("request file should not carry old_source; got %q", requestContents)
	}
}

func TestApplyRejectsInvalidOldSource(t *testing.T) {
	fake := &fakeDocker{createOK: true, startOK: true, waitCode: 0}
	client := newTestClient(t, fake)
	_, err := client.Apply(context.Background(), ApplyRequest{
		Enable:    true,
		Chain:     "TunnelDeck",
		Source:    "10.9.0.0/24",
		OldSource: "not-a-cidr",
	})
	if err == nil {
		t.Fatal("expected old source validation error")
	}
	if !strings.Contains(err.Error(), "old source") {
		t.Fatalf("unexpected error: %v", err)
	}
}
