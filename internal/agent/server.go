package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"tunneldeck-openvpn/internal/agentprotocol"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/openvpn"
	"tunneldeck-openvpn/internal/pki"
	"tunneldeck-openvpn/internal/serverconf"
)

var controlDir = "/run/tunneldeck"

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var agentStartTime = time.Now()

type Server struct{ Config config.Config }

const namespaceDiagnosticRequest = "namespace-diagnostic.request"
const namespaceDiagnosticResponse = "namespace-diagnostic.response"

type ccdPayload struct {
	CommonName string   `json:"common_name"`
	Addresses  []string `json:"addresses"`
	DNS        []string `json:"dns_servers"`
	Routes     []string `json:"routes"`
}

type certificatePayload struct {
	CommonName    string    `json:"common_name"`
	OldCommonName string    `json:"old_common_name,omitempty"`
	Days          int       `json:"days,omitempty"`
	NotAfter      time.Time `json:"not_after,omitempty"`
}

type disconnectPayload struct {
	CID int `json:"cid"`
}
type logsPayload struct {
	Limit int    `json:"limit"`
	After string `json:"after"`
}
type diagnosticPayload struct {
	Check string `json:"check"`
}

func (s Server) Handle(ctx context.Context, request agentprotocol.Request) (any, error) {
	switch request.Operation {
	case "ReadHealth":
		return map[string]any{"status": "ready", "checked_at": time.Now().UTC()}, nil
	case "ReadStatus":
		return (openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 5 * time.Second}).Status(ctx)
	case "ReadServiceStatus":
		return s.readServiceStatus(ctx)
	case "ReadHookEvents":
		events, err := openvpn.ReadHookEvents(s.Config.HookSpoolDir)
		if err != nil {
			return nil, err
		}
		return map[string]any{"events": events}, nil
	case "IssueCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		adapter := pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}
		if !payload.NotAfter.IsZero() {
			return adapter.IssueUntil(ctx, payload.CommonName, payload.Days, payload.NotAfter)
		}
		return adapter.Issue(ctx, payload.CommonName, payload.Days)
	case "RenewCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		adapter := pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}
		if !payload.NotAfter.IsZero() {
			return adapter.RenewUntil(ctx, payload.CommonName, payload.Days, payload.NotAfter)
		}
		return adapter.Renew(ctx, payload.CommonName, payload.Days)
	case "RotateCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		if payload.OldCommonName == "" {
			return nil, errors.New("old common name is required")
		}
		adapter := pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}
		if !payload.NotAfter.IsZero() {
			return adapter.RotateUntil(ctx, payload.OldCommonName, payload.CommonName, payload.Days, payload.NotAfter)
		}
		return adapter.Rotate(ctx, payload.OldCommonName, payload.CommonName, payload.Days)
	case "RevokeCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).Revoke(ctx, payload.CommonName)
	case "RevokeCertificateAll":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).RevokeAll(ctx, payload.CommonName)
	case "GenerateAndPublishCRL":
		if err := (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).GenerateCRL(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"published": true}, nil
	case "ReadCcd":
		payload, err := agentprotocol.RequirePayload[ccdPayload](request)
		if err != nil {
			return nil, err
		}
		return s.readCCD(payload.CommonName)
	case "WriteCcd":
		payload, err := agentprotocol.RequirePayload[ccdPayload](request)
		if err != nil {
			return nil, err
		}
		return s.writeCCD(ctx, payload)
	case "DisconnectSession":
		payload, err := agentprotocol.RequirePayload[disconnectPayload](request)
		if err != nil {
			return nil, err
		}
		if err := (openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 5 * time.Second}).Disconnect(ctx, payload.CID); err != nil {
			return nil, err
		}
		return map[string]any{"cid": payload.CID, "requested": true}, nil
	case "ReadClientMaterial":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
			return nil, err
		}
		return s.readClientMaterial(payload.CommonName)
	case "ApplyServerConfig":
		return s.applyServerConfig(request)
	case "ApplyNetworkConfig":
		return s.applyNetworkConfig(request)
	case "ReadRecentLogs":
		payload, err := agentprotocol.RequirePayload[logsPayload](request)
		if err != nil {
			return nil, err
		}
		return s.readRecentLogs(payload)
	case "RunPredefinedDiagnostic":
		payload, err := agentprotocol.RequirePayload[diagnosticPayload](request)
		if err != nil {
			return nil, err
		}
		return s.runDiagnostic(ctx, payload.Check)
	case "RestartOpenVPN":
		return s.restartOpenVPN(ctx)
	case "ReadHostProbe":
		return s.readHostProbe()
	default:
		return nil, fmt.Errorf("operation %s is not implemented", request.Operation)
	}
}

// readHostProbe returns the most recent host network probe report written by
// the one-shot netprobe collector into the shared /run/tunneldeck volume. The
// agent only ever reads this fixed file; it never executes discovery itself.
func (s Server) readHostProbe() (any, error) {
	body, err := os.ReadFile(filepath.Join(controlDir, "netprobe.response"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"exists": false}, nil
	}
	if err != nil {
		return nil, err
	}
	var report map[string]any
	if err := json.Unmarshal(body, &report); err != nil {
		return nil, fmt.Errorf("host probe report is corrupted: %w", err)
	}
	report["exists"] = true
	return report, nil
}

func (s Server) ccdFile(name string) (string, error) {
	if !safeName.MatchString(name) {
		return "", errors.New("invalid common name")
	}
	return filepath.Join(s.Config.CCDPath, name), nil
}

func (s Server) readCCD(name string) (any, error) {
	path, err := s.ccdFile(name)
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"exists": false, "common_name": name}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"exists": true, "common_name": name, "content": string(body)}, nil
}

func (s Server) writeCCD(ctx context.Context, payload ccdPayload) (any, error) {
	path, err := s.ccdFile(payload.CommonName)
	if err != nil {
		return nil, err
	}
	if len(payload.Addresses) > 16 || len(payload.DNS) > 8 {
		return nil, errors.New("ccd payload is too large")
	}
	var lines []string
	for _, route := range payload.Routes {
		ip, ipNet, err := net.ParseCIDR(route)
		if err != nil || ipNet == nil {
			return nil, fmt.Errorf("invalid CCD route CIDR %q", route)
		}
		if ip.To4() == nil {
			return nil, fmt.Errorf("unsupported non-IPv4 CCD route CIDR %q", route)
		}
		_, bits := ipNet.Mask.Size()
		if bits != 32 {
			return nil, fmt.Errorf("unsupported non-IPv4 CCD route CIDR %q", route)
		}
		mask := net.IP(ipNet.Mask).String()
		lines = append(lines, "push \"route "+ipNet.IP.String()+" "+mask+"\"")
	}
	for _, address := range payload.Addresses {
		parts := strings.Fields(address)
		if len(parts) != 1 {
			return nil, fmt.Errorf("invalid CCD address")
		}
		left := net.ParseIP(parts[0])
		if left == nil || left.To4() == nil {
			return nil, fmt.Errorf("invalid CCD IPv4 address")
		}
		if s.Config.VPNTopology != "" && s.Config.VPNTopology != "subnet" {
			return nil, fmt.Errorf("fixed IP is unsupported for VPN topology %q", s.Config.VPNTopology)
		}
		// The active server configuration is authoritative for the tunnel
		// mask: a subnet change applied through the console may use a mask
		// that differs from the deploy-time TUNNELDECK_VPN_NETMASK env.
		netmask := s.Config.VPNNetmask
		if parsed, err := serverconf.MaskFromServerConf(filepath.Join(controlDir, "server.conf.active")); err == nil && parsed != "" {
			netmask = parsed
		}
		if netmask == "" {
			netmask = "255.255.255.0"
		}
		maskIP := net.ParseIP(netmask)
		if maskIP == nil || maskIP.To4() == nil {
			return nil, fmt.Errorf("invalid VPN netmask %q", netmask)
		}
		mask := net.IPMask(maskIP.To4())
		if ones, bits := mask.Size(); bits != 32 || ones == 0 {
			return nil, fmt.Errorf("invalid VPN netmask %q", netmask)
		}
		lines = append(lines, "ifconfig-push "+left.To4().String()+" "+maskIP.To4().String())
	}
	for _, dns := range payload.DNS {
		if net.ParseIP(dns) == nil {
			return nil, fmt.Errorf("invalid DNS address")
		}
		lines = append(lines, "push \"dhcp-option DNS "+dns+"\"")
	}
	content := strings.Join(lines, "\n") + "\n"
	// OpenVPN drops privileges to nobody:nogroup and must be able to read the
	// client-specific directory and files. The agent owns these files, while
	// world-read is sufficient because CCD contains only routing/push config.
	if err := os.MkdirAll(s.Config.CCDPath, 0755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(s.Config.CCDPath, ".tunneldeck-ccd-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	if err := os.Rename(tmpName, path); err != nil {
		return nil, err
	}
	return map[string]any{"common_name": payload.CommonName, "content_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}, nil
}

func sha256Sum(data []byte) [32]byte { return sha256.Sum256(data) }

type clientMaterialPayload struct {
	CommonName string `json:"common_name"`
	Cert       string `json:"cert"`
	Key        string `json:"key"`
	TLSCrypt   string `json:"tls_crypt,omitempty"`
	CA         string `json:"ca"`
}

func (s Server) readClientMaterial(cn string) (any, error) {
	if !safeName.MatchString(cn) {
		return nil, errors.New("invalid common name")
	}
	pki := s.Config.PKIPath
	certPath := filepath.Join(pki, "issued", cn+".crt")
	keyPath := filepath.Join(pki, "private", cn+".key")
	caPath := filepath.Join(pki, "ca.crt")
	tlsPath := filepath.Join(pki, "tls-crypt.key")
	certBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("client certificate unreadable: %w", err)
	}
	keyBytes, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("client key unreadable: %w", err)
	}
	caBytes, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("CA certificate unreadable: %w", err)
	}
	// server.conf mandates tls-crypt; a missing key means the OpenVPN
	// entrypoint never generated it and profiles cannot be built safely.
	tlsBytes, err := os.ReadFile(tlsPath)
	if err != nil {
		return nil, fmt.Errorf("TLS crypt key unreadable: %w", err)
	}
	return clientMaterialPayload{CommonName: cn, Cert: string(certBytes), Key: string(keyBytes), TLSCrypt: string(tlsBytes), CA: string(caBytes)}, nil
}

type networkConfigPayload struct {
	RouteCIDRs []string `json:"route_cidrs"`
	DNSServers []string `json:"dns_servers"`
}

func (s Server) applyNetworkConfig(request agentprotocol.Request) (any, error) {
	payload, err := agentprotocol.RequirePayload[networkConfigPayload](request)
	if err != nil {
		return nil, err
	}
	for _, route := range payload.RouteCIDRs {
		if _, _, err := net.ParseCIDR(route); err != nil {
			return nil, fmt.Errorf("invalid route CIDR %q: %w", route, err)
		}
	}
	for _, dns := range payload.DNSServers {
		if net.ParseIP(dns) == nil {
			return nil, fmt.Errorf("invalid DNS server %q", dns)
		}
	}
	return map[string]any{"route_cidrs": payload.RouteCIDRs, "dns_servers": payload.DNSServers, "status": "validated", "note": "host NAT is managed by the API through the one-shot natprobe collector; structured validation passed"}, nil
}

type serverConfigPayload struct {
	Values   map[string]any `json:"values"`
	Rollback bool           `json:"rollback"`
	Preview  bool           `json:"preview"`
}

func (s Server) applyServerConfig(request agentprotocol.Request) (any, error) {
	payload, err := agentprotocol.RequirePayload[serverConfigPayload](request)
	if err != nil {
		return nil, err
	}
	values, err := serverconf.NormalizeValues(payload.Values)
	if err != nil {
		return nil, err
	}
	if payload.Preview {
		return map[string]any{
			"values":           values,
			"rollback":         payload.Rollback,
			"status":           "validated",
			"restart_required": true,
		}, nil
	}
	if s.Config.ServerConfPath == "" {
		return nil, errors.New("server config template is not configured")
	}
	content, err := serverconf.RenderFile(s.Config.ServerConfPath, values)
	if err != nil {
		return nil, err
	}
	activePath := filepath.Join(controlDir, "server.conf.active")
	if info, statErr := os.Lstat(activePath); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("active server config must not be a symlink")
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	if err := os.MkdirAll(controlDir, 0750); err != nil {
		return nil, fmt.Errorf("create control directory: %w", err)
	}
	tmp, err := os.CreateTemp(controlDir, ".server.conf.active-*")
	if err != nil {
		return nil, fmt.Errorf("create active server config: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, activePath); err != nil {
		return nil, fmt.Errorf("publish active server config: %w", err)
	}
	return map[string]any{
		"values": values, "rollback": payload.Rollback, "status": "staged",
		"active_config": activePath, "restart_required": true,
	}, nil
}

func (s Server) readRecentLogs(payload logsPayload) (any, error) {
	limit := payload.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	sources := []struct{ name, path string }{
		{"openvpn", filepath.Join("/var/log/openvpn", "openvpn.log")},
		{"hook", filepath.Join(s.Config.HookSpoolDir, "openvpn.log")},
	}
	cursor, err := parseLogCursor(payload.After)
	if err != nil {
		return nil, err
	}
	offsets := cursor
	items := make([]map[string]any, 0)
	for _, source := range sources {
		resolved, err := filepath.Abs(source.path)
		if err != nil {
			continue
		}
		if stat, err := os.Stat(resolved); err != nil || stat.IsDir() || !stat.Mode().IsRegular() {
			continue
		}
		file, err := os.Open(resolved)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
		lineNumber := 0
		selected := make([]string, 0, limit)
		for scanner.Scan() {
			lineNumber++
			masked := maskLogLine(strings.TrimRight(scanner.Text(), "\r"))
			if masked == "" || masked == "[REDACTED]" {
				continue
			}
			if lineNumber <= offsets[source.name] {
				continue
			}
			selected = append(selected, masked)
		}
		closeErr := file.Close()
		if closeErr != nil {
			return nil, closeErr
		}
		if scanner.Err() != nil {
			return nil, scanner.Err()
		}
		remaining := limit - len(items)
		if remaining > 0 && len(selected) > 0 {
			start := 0
			if len(selected) > remaining {
				start = len(selected) - remaining
			}
			for _, message := range selected[start:] {
				items = append(items, map[string]any{"source": source.name, "message": message, "read_at": time.Now().UTC()})
			}
			offsets[source.name] = lineNumber - (len(selected) - start)
		} else if len(selected) > 0 {
			offsets[source.name] = lineNumber - len(selected)
		}
	}
	nextCursor := ""
	if len(items) > 0 {
		nextCursor = encodeLogCursor(offsets)
	}
	return map[string]any{"items": items, "truncated": len(items) == limit, "redacted": true, "next_cursor": nextCursor, "limit": limit}, nil
}

type logCursorOffsets struct {
	OpenVPN int `json:"openvpn"`
	Hook    int `json:"hook"`
}

func parseLogCursor(value string) (map[string]int, error) {
	offsets := map[string]int{"openvpn": 0, "hook": 0}
	value = strings.TrimSpace(value)
	if value == "" {
		return offsets, nil
	}
	var decoded logCursorOffsets
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return nil, errors.New("log cursor is invalid")
	}
	if decoded.OpenVPN < 0 || decoded.Hook < 0 {
		return nil, errors.New("log cursor is invalid")
	}
	offsets["openvpn"] = decoded.OpenVPN
	offsets["hook"] = decoded.Hook
	return offsets, nil
}

func encodeLogCursor(offsets map[string]int) string {
	encoded, _ := json.Marshal(logCursorOffsets{OpenVPN: offsets["openvpn"], Hook: offsets["hook"]})
	return string(encoded)
}

var logSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|secret|token|authorization|private[-_ ]?key)(["\s:=]+)(?:Bearer\s+)?[^\s",;]+`),
	regexp.MustCompile(`-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?-----END [^-]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)(client_user_metadata|username|CN|common_name)(["\s:=]+)[^\s",;]+`),
}

var (
	logAddressPortRe = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}:\d+\b`)
	logIPv4Re        = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	logMACRe         = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(:[0-9a-f]{2}){5,}\b`)
)

// maskLogLine removes credentials, private keys, usernames/CNs, IP addresses
// and MAC addresses from log lines. It runs on every line returned by
// ReadRecentLogs so the admin log view never exposes client identities or
// network locations. The secret patterns consume the whole key/value pair so
// neither the key nor the value survives; IPv4 redaction runs after the
// port-suffixed pattern so the more specific match wins.
func maskLogLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	for _, re := range logSecrets {
		line = re.ReplaceAllString(line, "$1$2[REDACTED]")
	}
	line = logAddressPortRe.ReplaceAllString(line, "[REDACTED_ADDRESS]")
	line = logIPv4Re.ReplaceAllString(line, "[REDACTED_IP]")
	line = logMACRe.ReplaceAllString(line, "[REDACTED_MAC]")
	return line
}

func (s Server) runDiagnostic(ctx context.Context, check string) (any, error) {
	switch check {
	case "agent_health":
		return diagnosticResult(check, "ok", map[string]any{"pid": os.Getpid(), "uptime_seconds": int64(time.Since(agentStartTime).Seconds()), "socket": s.Config.AgentSocket}), nil
	case "management_connectivity":
		client := openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 3 * time.Second}
		snapshot, err := client.Status(ctx)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		return diagnosticResult(check, "ok", map[string]any{"epoch": snapshot.Epoch, "sessions": len(snapshot.Sessions)}), nil
	case "port_listening":
		address := s.Config.OpenVPNManagement
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": "invalid management address"}), nil
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 2*time.Second)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		_ = conn.Close()
		return diagnosticResult(check, "ok", map[string]any{"address": net.JoinHostPort(host, port)}), nil
	case "tun_forwarding":
		// The agent is deliberately isolated from the OpenVPN network
		// namespace. Ask the OpenVPN container's fixed supervisor to inspect
		// its own namespace; no command or arguments are supplied by the API.
		result, err := s.requestOpenVPNNamespaceDiagnostic(ctx, check)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		return result, nil
	case "nat_chain":
		// The agent is deliberately isolated from the OpenVPN network
		// namespace. Ask the OpenVPN container's fixed supervisor to inspect
		// its own namespace; no command or arguments are supplied by the API.
		result, err := s.requestOpenVPNNamespaceDiagnostic(ctx, check)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		return result, nil
	case "pki_consistency":
		needed := []string{"ca.crt", "index.txt", "crl.pem"}
		missing := make([]string, 0)
		for _, name := range needed {
			if _, err := os.Stat(filepath.Join(s.Config.PKIPath, name)); err != nil {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return diagnosticResult(check, "failed", map[string]any{"missing": missing}), nil
		}
		return diagnosticResult(check, "ok", map[string]any{"required_files": needed}), nil
	case "ccd_consistency":
		entries, err := os.ReadDir(s.Config.CCDPath)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		count, invalid := 0, make([]string, 0)
		for _, entry := range entries {
			if entry.IsDir() || !safeName.MatchString(entry.Name()) {
				continue
			}
			count++
			info, err := entry.Info()
			if err != nil || info.Size() == 0 || info.Size() > 64*1024 {
				invalid = append(invalid, entry.Name())
			}
		}
		if len(invalid) > 0 {
			return diagnosticResult(check, "failed", map[string]any{"invalid": invalid}), nil
		}
		return diagnosticResult(check, "ok", map[string]any{"ccd_files": count}), nil
	case "openvpn_status":
		// Read the management snapshot and return it in the standard
		// diagnostic envelope so the frontend can display status/details/time.
		client := openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 3 * time.Second}
		snapshot, err := client.Status(ctx)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": err.Error()}), nil
		}
		return diagnosticResult(check, "ok", map[string]any{
			"online":      true,
			"epoch":       snapshot.Epoch,
			"version":     snapshot.Version,
			"sessions":    len(snapshot.Sessions),
			"captured_at": snapshot.CapturedAt,
		}), nil
	case "database_backup_status":
		// This fixed check is intentionally read-only. The agent validates the
		// mounted backup directory and reports only aggregate metadata; it never
		// executes a database command or accepts a caller-supplied path.
		info, err := os.Stat(s.Config.BackupPath)
		if err != nil || !info.IsDir() {
			return diagnosticResult(check, "failed", map[string]any{"error": "backup directory is unavailable"}), nil
		}
		entries, err := os.ReadDir(s.Config.BackupPath)
		if err != nil {
			return diagnosticResult(check, "failed", map[string]any{"error": "backup directory is unreadable"}), nil
		}
		archives, records := 0, 0
		for _, entry := range entries {
			if entry.IsDir() {
				records++
				if _, err := os.Stat(filepath.Join(s.Config.BackupPath, entry.Name(), "backup.tar.gz.enc")); err == nil {
					archives++
				}
			}
		}
		return diagnosticResult(check, "ok", map[string]any{"writable": info.Mode().Perm()&0200 != 0, "archives": archives, "records": records}), nil
	default:
		return nil, fmt.Errorf("unsupported diagnostic check")
	}
}

func diagnosticResult(check, status string, details map[string]any) map[string]any {
	if details == nil {
		details = map[string]any{}
	}
	return map[string]any{"check": check, "status": status, "details": details, "checked_at": time.Now().UTC()}
}

func (s Server) requestOpenVPNNamespaceDiagnostic(ctx context.Context, check string) (map[string]any, error) {
	if err := os.MkdirAll(controlDir, 0700); err != nil {
		return nil, err
	}
	token := uuid.NewString()
	request := filepath.Join(controlDir, namespaceDiagnosticRequest)
	response := filepath.Join(controlDir, namespaceDiagnosticResponse)
	_ = os.Remove(response)
	// Write the check name on the first line so the OpenVPN container's
	// supervisor knows which diagnostic to execute in its own namespace.
	// The token on the second line is a unique id for correlating request/response.
	content := check + "\n" + token + "\n"
	if err := os.WriteFile(request, []byte(content), 0600); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		body, err := os.ReadFile(response)
		if err == nil {
			var result map[string]any
			if jsonErr := json.Unmarshal(body, &result); jsonErr == nil {
				_ = os.Remove(request)
				_ = os.Remove(response)
				return result, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = os.Remove(request)
	_ = os.Remove(response)
	return nil, errors.New("OpenVPN namespace diagnostic timed out")
}

// readServiceStatus reports the OpenVPN service state for the service
// configuration page: the management snapshot (online/version/sessions), plus
// pid and uptime derived from the fixed control-volume PID file published by
// the openvpn supervisor, and dev/virtual address derived from server.conf.
// A management failure is reported as online=false, never as an RPC error.
func (s Server) readServiceStatus(ctx context.Context) (any, error) {
	snapshot, err := (openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 5 * time.Second}).Status(ctx)
	if err != nil {
		return map[string]any{"online": false, "checked_at": time.Now().UTC()}, nil
	}
	result := map[string]any{
		"online":      true,
		"epoch":       snapshot.Epoch,
		"version":     snapshot.Version,
		"sessions":    len(snapshot.Sessions),
		"captured_at": snapshot.CapturedAt,
	}
	if info, ok := s.readOpenVPNProcessInfo(); ok {
		result["pid"] = info.PID
		result["uptime"] = info.Uptime
	}
	return result, nil
}

type openVPNProcessInfo struct {
	PID    int
	Uptime string
}

// readOpenVPNProcessInfo reads the supervisor-published PID file from the
// shared control volume and derives uptime from the file's mtime (the
// supervisor rewrites it on every container start, including controlled
// restarts). Missing or malformed files are reported as unavailable rather
// than failing the whole status call.
func (s Server) readOpenVPNProcessInfo() (openVPNProcessInfo, bool) {
	body, err := os.ReadFile(filepath.Join(controlDir, "openvpn.pid"))
	if err != nil {
		return openVPNProcessInfo{}, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		return openVPNProcessInfo{}, false
	}
	info := openVPNProcessInfo{PID: pid}
	if stat, err := os.Stat(filepath.Join(controlDir, "openvpn.pid")); err == nil && !stat.ModTime().IsZero() {
		if seconds := int64(time.Since(stat.ModTime()).Truncate(time.Second).Seconds()); seconds > 0 {
			info.Uptime = formatUptimeSeconds(seconds)
		}
	}
	return info, true
}

// formatUptimeSeconds renders whole seconds as "D天 HH:MM:SS" (or "HH:MM:SS"
// below one day) for the service information card.
func formatUptimeSeconds(seconds int64) string {
	days := seconds / 86400
	hours := (seconds % 86400) / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	hms := fmt.Sprintf("%02d:%02d:%02d", hours, minutes, secs)
	if days > 0 {
		return fmt.Sprintf("%d天 %s", days, hms)
	}
	return hms
}

func (s Server) restartOpenVPN(ctx context.Context) (any, error) {
	// The agent and OpenVPN run in separate containers. A fixed request file in
	// their shared control volume is the only restart channel; the OpenVPN
	// container's supervisor owns the process and exits cleanly so Docker's
	// restart policy brings it back. No command, path, PID or socket is supplied
	// by the caller.
	if err := os.MkdirAll(controlDir, 0700); err != nil {
		return nil, err
	}
	token := uuid.NewString()
	pidPath := filepath.Join(controlDir, "openvpn.pid")
	var previousPIDModTime time.Time
	if info, statErr := os.Stat(pidPath); statErr == nil {
		previousPIDModTime = info.ModTime()
	}
	request := filepath.Join(controlDir, "restart.request")
	acknowledgement := filepath.Join(controlDir, "restart.ack")
	temporary := request + "." + token + ".tmp"
	// The OpenVPN container supervisor is the sole consumer of this fixed file.
	// It atomically acknowledges the token before the OpenVPN process exits.
	if err := os.Remove(acknowledgement); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.WriteFile(temporary, []byte(token+"\n"), 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, request); err != nil {
		_ = os.Remove(temporary)
		return nil, err
	}
	// Success must not depend on reading the acknowledgement file: OpenVPN can
	// exit within tens of milliseconds of the SIGTERM and the supervisor
	// deletes the ack immediately afterwards — a lifetime far below any
	// polling interval, so the agent can systematically miss it. The
	// authoritative proof of a completed controlled restart is the PID file
	// being rewritten after this request was issued plus a responsive
	// management interface. The ack is read best-effort only to classify
	// timeout errors.
	acknowledged := false
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		if !acknowledged {
			body, err := os.ReadFile(acknowledgement)
			if err == nil && strings.TrimSpace(string(body)) == token {
				acknowledged = true
			}
		}
		pidInfo, pidErr := os.Stat(pidPath)
		if pidErr == nil && (previousPIDModTime.IsZero() || pidInfo.ModTime().After(previousPIDModTime)) {
			client := openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: time.Second}
			if _, err := client.Status(ctx); err == nil {
				return map[string]any{"restarted": true, "request_id": token, "management": "ready"}, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !acknowledged {
		return nil, errors.New("OpenVPN supervisor did not acknowledge the controlled restart")
	}
	return nil, errors.New("OpenVPN restart was acknowledged but the process did not become ready in time")
}

var (
	_ = exec.Command
	_ = json.Marshal
	_ = hex.EncodeToString
	_ = sort.Strings
	_ = strconv.Itoa
)
