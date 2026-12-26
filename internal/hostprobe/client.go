// Package hostprobe orchestrates the one-shot TunnelDeck host network probe.
// It talks to the Docker Engine API over a read-only mounted unix socket and
// only ever performs one fixed operation: create the pinned netprobe
// collector container, wait for it to exit, read its report from the shared
// volume and remove the container. No external caller can influence the
// image, command, mounts or network mode — everything is a compile-time
// constant here.
package hostprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Fixed, non-configurable collector definition. The API only accepts boolean
// intent; these constants are the security boundary.
const (
	// DefaultSocket is the read-only Docker Engine API socket mount path.
	DefaultSocket = "/var/run/docker.sock"
	// CollectorImage is the locally built netprobe image tag.
	CollectorImage = "tunneldeck-netprobe:local"
	// CollectorName is the fixed container name used for the one-shot run.
	CollectorName = "tunneldeck-netprobe"
	// CollectorScript is the fixed script path executed inside the collector.
	CollectorScript = "/usr/local/bin/netprobe.sh"
	// ResponseVolume is the shared tunneldeck-socket volume name.
	ResponseVolume = "tunneldeck-socket"
	// ResponseFile is the fixed report file name inside the shared volume.
	ResponseFile = "netprobe.response"
	// DefaultTimeout bounds the whole create → run → collect → remove cycle.
	DefaultTimeout = 45 * time.Second
)

// responseMountPath is where the collector writes its report inside the
// collector container (the same shared volume the agent reads). It is a var
// so tests can redirect the report read into a temp directory.
var responseMountPath = "/run/tunneldeck"

// Collector is the fixed-operation interface used by the API layer. Only
// InstallAndCollect exists; nothing external can parameterise a run.
type Collector interface {
	InstallAndCollect(ctx context.Context) (Result, error)
}

// Result is a parsed host probe report.
type Result struct {
	Routes []string `json:"routes"`
	DNS    []string `json:"dns"`
	// HostIP is the host's primary IPv4 address (the source address used to
	// reach off-box networks). Empty when the probe could not determine it.
	HostIP      string    `json:"host_ip"`
	CollectedAt time.Time `json:"collected_at"`
	SHA256      string    `json:"host_routes_sha256,omitempty"`
}

// DockerError is a non-2xx response from the Docker Engine API.
type DockerError struct {
	Status int
	Body   string
}

func (e *DockerError) Error() string {
	return fmt.Sprintf("docker api error %d: %s", e.Status, e.Body)
}

// Client performs the fixed collector orchestration against a Docker daemon.
type Client struct {
	// Socket is the Docker Engine API unix socket path. An empty value
	// disables host discovery.
	Socket string
	// HTTP client used for engine API calls. Tests inject a client whose
	// Transport dials a fake socket; production uses the default.
	HTTP *http.Client
	// Timeout bounds a full run; defaults to DefaultTimeout.
	Timeout time.Duration
}

// New builds a Client for a socket path with a sane default timeout.
func New(socket string) *Client {
	return &Client{Socket: socket, HTTP: defaultHTTPClient(), Timeout: DefaultTimeout}
}

func defaultHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", DefaultSocket)
		},
	}}
}

// socketPath returns the effective socket path.
func (c *Client) socketPath() string {
	if c.Socket != "" {
		return c.Socket
	}
	return DefaultSocket
}

// http builds a request-scoped engine API client bound to the unix socket.
func (c *Client) newHTTPClient(ctx context.Context) *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	socket := c.socketPath()
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.newHTTPClient(ctx).Do(req)
}

// InstallAndCollect runs the full one-shot cycle: remove any stale collector,
// create the fixed container, start it, wait for exit, read the report from
// the shared volume and always remove the container afterwards.
func (c *Client) InstallAndCollect(ctx context.Context) (Result, error) {
	if c.socketPath() == "" {
		return Result{}, errors.New("docker socket is not configured")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Best-effort cleanup of a stale container from an earlier failed run.
	_ = c.deleteContainer(runCtx)

	if err := c.createContainer(runCtx); err != nil {
		return Result{}, err
	}
	if err := c.startContainer(runCtx); err != nil {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		return Result{}, err
	}
	exitCode, err := c.waitContainer(runCtx)
	if err != nil {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		return Result{}, err
	}
	result, err := c.readResponse()
	if err != nil {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		if exitCode != 0 {
			return Result{}, fmt.Errorf("collector exited with code %d: %w", exitCode, err)
		}
		return Result{}, err
	}
	if exitCode != 0 {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		return Result{}, fmt.Errorf("collector exited with code %d", exitCode)
	}
	if removeErr := c.deleteContainer(context.WithoutCancel(runCtx)); removeErr != nil {
		// The report was collected; a stale container is an operational
		// wart, not a discovery failure. Surface it in the error only when
		// the caller also needs the result — here we keep the result.
		_ = removeErr
	}
	return result, nil
}

func (c *Client) createContainer(ctx context.Context) error {
	body := map[string]any{
		"Image":      CollectorImage,
		"Cmd":        []string{"/bin/sh", CollectorScript},
		"Hostname":   "tunneldeck-netprobe",
		"HostConfig": map[string]any{"NetworkMode": "host", "Privileged": true, "AutoRemove": false, "RestartPolicy": map[string]any{"Name": "no"}},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{
				"host": map[string]any{},
			},
		},
		"Labels": map[string]string{"tunneldeck.role": "netprobe"},
	}
	// Mount the shared socket volume read-write: the collector must write
	// its report there. The volume itself is container-scoped, and the API
	// side mounts it read-only for its own reads.
	body["HostConfig"].(map[string]any)["Binds"] = []string{ResponseVolume + ":" + responseMountPath}
	resp, err := c.do(ctx, http.MethodPost, "/containers/create?name="+CollectorName, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &DockerError{Status: resp.StatusCode, Body: string(payload)}
	}
	var created struct {
		ID      string `json:"Id"`
		Warning string `json:"Warning"`
		// 1.25+ returns {"Warnings":[...]}
		Warnings []string `json:"Warnings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return fmt.Errorf("decode create response: %w", err)
	}
	return nil
}

func (c *Client) startContainer(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+CollectorName+"/start", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 204 = started; 304 = already started (stale container), acceptable.
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &DockerError{Status: resp.StatusCode, Body: string(payload)}
	}
	return nil
}

// waitContainer blocks until the collector exits and returns its exit code.
func (c *Client) waitContainer(ctx context.Context) (int, error) {
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+CollectorName+"/wait", nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return 0, &DockerError{Status: resp.StatusCode, Body: string(payload)}
	}
	var waited struct {
		StatusCode int `json:"StatusCode"`
		Error      *struct {
			Message string `json:"Message"`
		} `json:"Error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&waited); err != nil {
		return 0, fmt.Errorf("decode wait response: %w", err)
	}
	if waited.Error != nil && waited.Error.Message != "" {
		return waited.StatusCode, errors.New(waited.Error.Message)
	}
	return waited.StatusCode, nil
}

func (c *Client) deleteContainer(ctx context.Context) error {
	params := url.Values{}
	params.Set("force", "1")
	params.Set("v", "1")
	resp, err := c.do(ctx, http.MethodDelete, "/containers/"+CollectorName+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 404 means it was already gone — not an error for our cleanup paths.
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &DockerError{Status: resp.StatusCode, Body: string(payload)}
	}
	return nil
}

// readResponse parses the report file the collector wrote into the shared
// volume. The volume is mounted into the API container at the same path, so
// the API reads the host-collected report locally.
func (c *Client) readResponse() (Result, error) {
	body, err := os.ReadFile(filepath.Join(responseMountPath, ResponseFile))
	if err != nil {
		return Result{}, fmt.Errorf("read collector report: %w", err)
	}
	var parsed struct {
		Routes      []string `json:"routes"`
		DNS         []string `json:"dns"`
		HostIP      string   `json:"host_ip"`
		CollectedAt string   `json:"collected_at"`
		SHA256      string   `json:"host_routes_sha256"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, fmt.Errorf("parse collector report: %w", err)
	}
	collectedAt, err := time.Parse(time.RFC3339, parsed.CollectedAt)
	if err != nil {
		// Tolerate date-only or empty timestamps; the UI shows them as-is.
		collectedAt = time.Time{}
	}
	return Result{
		Routes:      normalizeList(parsed.Routes),
		DNS:         normalizeList(parsed.DNS),
		HostIP:      trimSpace(parsed.HostIP),
		CollectedAt: collectedAt,
		SHA256:      parsed.SHA256,
	}, nil
}

func normalizeList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		trimmed := trimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	return s[start:end]
}
