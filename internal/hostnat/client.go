// Package hostnat orchestrates the one-shot TunnelDeck host NAT probe and
// applier. It talks to the Docker Engine API over a read-only mounted unix
// socket and only ever performs two fixed operations, both running the pinned
// natprobe script inside the netprobe image:
//
//	Probe - read the nat table's TunnelDeck chain state and the host
//	        ip_forward sysctl and report them (read-only).
//	Apply - bring the host iptables nat table in line with a pre-validated
//	        request (chain jump + per-destination MASQUERADE), then report.
//
// No external caller can influence the image, command, mounts or network mode
// - everything is a compile-time constant here. The only caller-supplied data
// is the Apply request, whose chain name and CIDRs are validated here before
// they ever reach the container.
package hostnat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Fixed, non-configurable collector definition. The API only accepts a
// boolean intent plus validated chain/CIDR parameters; these constants are
// the security boundary.
const (
	// DefaultSocket is the read-only Docker Engine API socket mount path.
	DefaultSocket = "/var/run/docker.sock"
	// CollectorImage is the locally built netprobe image tag (shared with the
	// route-discovery collector; the natprobe script lives alongside it).
	CollectorImage = "tunneldeck-netprobe:local"
	// CollectorName is the fixed container name used for the one-shot run.
	CollectorName = "tunneldeck-natprobe"
	// CollectorScript is the fixed script path executed inside the collector.
	CollectorScript = "/usr/local/bin/natprobe.sh"
	// ResponseVolume is the shared tunneldeck-socket volume name.
	ResponseVolume = "tunneldeck-socket"
	// ResponseFile is the fixed report file name inside the shared volume.
	ResponseFile = "natprobe.response"
	// RequestFile is the fixed request file name inside the shared volume.
	RequestFile = "natprobe.request"
	// DefaultTimeout bounds the whole create -> run -> collect -> remove cycle.
	DefaultTimeout = 45 * time.Second
)

// responseMountPath is where the collector reads its request and writes its
// report inside the collector container (the same shared volume the API
// reads/writes). It is a var so tests can redirect it into a temp directory.
var responseMountPath = "/run/tunneldeck"

// Collector is the fixed-operation interface used by the API layer. Only
// Probe and Apply exist; nothing external can parameterise a run beyond the
// validated ApplyRequest.
type Collector interface {
	Probe(ctx context.Context) (Result, error)
	Apply(ctx context.Context, req ApplyRequest) (Result, error)
}

// Result is a parsed nat probe/apply report.
type Result struct {
	Chain          string    `json:"chain"`
	Exists         bool      `json:"exists"`
	ForwardEnabled bool      `json:"forward_enabled"`
	CollectedAt    time.Time `json:"collected_at"`
}

// ApplyRequest is the fixed, validated set of parameters the API hands to the
// applier. Enable controls whether the chain is populated (true) or removed
// (false). Chain must match chainPattern; Source must be a valid IPv4 CIDR;
// Destinations, when Enable is true, must all be valid IPv4 CIDRs (an empty
// list makes the collector install a catch-all MASQUERADE for full-tunnel
// setups).
type ApplyRequest struct {
	Enable       bool     `json:"enable"`
	Chain        string   `json:"chain"`
	Source       string   `json:"source"`
	Destinations []string `json:"destinations"`
	Forward      bool     `json:"forward"`
	// OldSource is an optional previous VPN subnet CIDR. When set and
	// different from Source, the applier also removes the stale host route
	// for it (subnet migration through the service config page).
	OldSource string `json:"old_source,omitempty"`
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
	// Socket is the Docker Engine API unix socket path. An empty value falls
	// back to DefaultSocket.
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

func (c *Client) socketPath() string {
	if c.Socket != "" {
		return c.Socket
	}
	return DefaultSocket
}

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

// Probe runs the read-only state check: does the TunnelDeck nat chain exist
// and is host forwarding enabled.
func (c *Client) Probe(ctx context.Context) (Result, error) {
	return c.run(ctx, "probe", nil)
}

// chainPattern constrains the NAT chain name to shell/iptables-safe tokens.
// iptables itself rejects custom chain names longer than 28 characters, so
// the limit matches the kernel tool instead of being more permissive.
var chainPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,28}$`)

// reservedChainNames lists iptables builtin chains and Docker-managed chains.
// The applier flushes (-F) and deletes (-X) the configured chain, so claiming
// one of these names would wipe unrelated host firewall rules.
var reservedChainNames = map[string]bool{
	"PREROUTING": true, "INPUT": true, "FORWARD": true, "OUTPUT": true, "POSTROUTING": true,
	"DOCKER":                    true,
	"DOCKER-USER":               true,
	"DOCKER-ISOLATION-STAGE-1":  true,
	"DOCKER-ISOLATION-STAGE-2":  true,
	"DOCKER-BRIDGE":             true,
	"DOCKER-INTERNAL":           true,
	"DOCKER-FORWARD":            true,
	"DOCKER-HA-PREROUTING":      true,
	"DOCKER-HA-INPUT":           true,
	"DOCKER-HA-OUTPUT":          true,
}

// ValidateChainName checks a TunnelDeck-managed NAT chain name: iptables-safe
// characters, length limit, and no collision with builtin or Docker-managed
// chains. Shared by the defaults-save handler and the apply pipeline so the
// rules can never drift apart.
func ValidateChainName(name string) error {
	chain := strings.TrimSpace(name)
	if !chainPattern.MatchString(chain) {
		return fmt.Errorf("invalid NAT chain name %q: only letters, digits, underscores and hyphens are allowed, 1-28 characters", name)
	}
	if reservedChainNames[strings.ToUpper(chain)] {
		return fmt.Errorf("invalid NAT chain name %q: builtin iptables or Docker-managed chain names are reserved", name)
	}
	return nil
}

// Apply writes the validated request into the shared volume as a fixed
// key=value document, runs the applier and reads its report.
func (c *Client) Apply(ctx context.Context, req ApplyRequest) (Result, error) {
	if err := validateApplyRequest(req); err != nil {
		return Result{}, err
	}
	var buf bytes.Buffer
	buf.WriteString("chain=" + req.Chain + "\n")
	buf.WriteString("enable=" + boolText(req.Enable) + "\n")
	buf.WriteString("source=" + req.Source + "\n")
	buf.WriteString("forward=" + boolText(req.Forward) + "\n")
	if old := strings.TrimSpace(req.OldSource); old != "" {
		buf.WriteString("old_source=" + old + "\n")
	}
	for _, dest := range req.Destinations {
		buf.WriteString("dest=" + dest + "\n")
	}
	return c.run(ctx, "apply", buf.Bytes())
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func validateApplyRequest(req ApplyRequest) error {
	if err := ValidateChainName(req.Chain); err != nil {
		return err
	}
	if _, err := netip.ParsePrefix(req.Source); err != nil {
		return fmt.Errorf("invalid source CIDR %q: %w", req.Source, err)
	}
	if old := strings.TrimSpace(req.OldSource); old != "" {
		if _, err := netip.ParsePrefix(old); err != nil {
			return fmt.Errorf("invalid old source CIDR %q: %w", old, err)
		}
	}
	if req.Enable {
		for _, dest := range req.Destinations {
			if _, err := netip.ParsePrefix(dest); err != nil {
				return fmt.Errorf("invalid destination CIDR %q: %w", dest, err)
			}
		}
	}
	return nil
}

// run executes the full one-shot cycle: remove any stale container and a
// stale report, (for apply) write the request, create the fixed container,
// start it, wait for exit, read the report and always remove the container.
func (c *Client) run(ctx context.Context, mode string, requestPayload []byte) (Result, error) {
	if c.socketPath() == "" {
		return Result{}, errors.New("docker socket is not configured")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Best-effort cleanup of a stale container and a stale report from an
	// earlier failed run so we never read an old result.
	_ = c.deleteContainer(runCtx)
	_ = os.Remove(filepath.Join(responseMountPath, ResponseFile))

	if mode == "apply" {
		if err := os.WriteFile(filepath.Join(responseMountPath, RequestFile), requestPayload, 0o666); err != nil {
			return Result{}, fmt.Errorf("write collector request: %w", err)
		}
	}

	if err := c.createContainer(runCtx, mode); err != nil {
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
	result, readErr := c.readResponse()
	if readErr != nil {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		if exitCode != 0 {
			return Result{}, fmt.Errorf("collector exited with code %d: %w", exitCode, readErr)
		}
		return Result{}, readErr
	}
	if exitCode != 0 {
		_ = c.deleteContainer(context.WithoutCancel(runCtx))
		return Result{}, fmt.Errorf("collector exited with code %d", exitCode)
	}
	_ = c.deleteContainer(context.WithoutCancel(runCtx))
	if mode == "apply" {
		_ = os.Remove(filepath.Join(responseMountPath, RequestFile))
	}
	return result, nil
}

func (c *Client) createContainer(ctx context.Context, mode string) error {
	body := map[string]any{
		"Image":      CollectorImage,
		"Entrypoint": []string{"/bin/sh", CollectorScript},
		"Cmd":        []string{mode},
		"Hostname":   CollectorName,
		"HostConfig": map[string]any{"NetworkMode": "host", "Privileged": true, "AutoRemove": false, "RestartPolicy": map[string]any{"Name": "no"}},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{
				"host": map[string]any{},
			},
		},
		"Labels": map[string]string{"tunneldeck.role": "natprobe"},
	}
	// Mount the shared socket volume read-write: the collector reads its
	// request and writes its report there. The volume is container-scoped and
	// the API side mounts it at the same path. The read-only docker socket lets
	// the applier resolve the openvpn container's bridge IP via `docker inspect`
	// so it can install the host route to the VPN subnet (see natprobe.sh).
	body["HostConfig"].(map[string]any)["Binds"] = []string{
		ResponseVolume + ":" + responseMountPath,
		"/var/run/docker.sock:/var/run/docker.sock:ro",
	}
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
	// 404 means it was already gone - not an error for our cleanup paths.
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
		Chain          string `json:"chain"`
		Exists         bool   `json:"exists"`
		ForwardEnabled bool   `json:"forward_enabled"`
		CollectedAt    string `json:"collected_at"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, fmt.Errorf("parse collector report: %w", err)
	}
	collectedAt, err := time.Parse(time.RFC3339, parsed.CollectedAt)
	if err != nil {
		collectedAt = time.Time{}
	}
	return Result{
		Chain:          parsed.Chain,
		Exists:         parsed.Exists,
		ForwardEnabled: parsed.ForwardEnabled,
		CollectedAt:    collectedAt,
	}, nil
}
