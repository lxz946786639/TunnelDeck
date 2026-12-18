package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ovpn-admin/internal/agentprotocol"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/openvpn"
	"ovpn-admin/internal/pki"
)

var safeName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")

type Server struct{ Config config.Config }

type ccdPayload struct {
	CommonName string   `json:"common_name"`
	Addresses  []string `json:"addresses"`
	DNS        []string `json:"dns_servers"`
	Routes     []string `json:"routes"`
}

type certificatePayload struct {
	CommonName    string `json:"common_name"`
	OldCommonName string `json:"old_common_name,omitempty"`
}

type disconnectPayload struct {
	CID int `json:"cid"`
}

func (s Server) Handle(ctx context.Context, request agentprotocol.Request) (any, error) {
	switch request.Operation {
	case "ReadHealth":
		return map[string]any{"status": "ready", "checked_at": time.Now().UTC()}, nil
	case "ReadStatus":
		return (openvpn.Client{Address: s.Config.OpenVPNManagement, Timeout: 5 * time.Second}).Status(ctx)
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
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).Issue(ctx, payload.CommonName)
	case "RenewCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
				return nil, err
		}
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).Renew(ctx, payload.CommonName)
	case "RotateCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
				return nil, err
		}
		if payload.OldCommonName == "" {
				return nil, errors.New("old common name is required")
		}
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).Rotate(ctx, payload.OldCommonName, payload.CommonName)
	case "RevokeCertificate":
		payload, err := agentprotocol.RequirePayload[certificatePayload](request)
		if err != nil {
				return nil, err
		}
		return (pki.Adapter{Binary: s.Config.EasyRSABin, PKIDir: s.Config.PKIPath}).Revoke(ctx, payload.CommonName)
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
	case "ReadRecentLogs", "RunPredefinedDiagnostic":
		return map[string]any{"items": []any{}, "status": "not_configured"}, nil
	default:
		return nil, fmt.Errorf("operation %s is not implemented in this staging agent", request.Operation)
	}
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
		if _, ipNet, err := net.ParseCIDR(route); err == nil && ipNet != nil {
			lines = append(lines, "push \"route "+route+"\"")
		}
	}
	for _, address := range payload.Addresses {
		parts := strings.Fields(address)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid CCD address")
		}
		left, right := net.ParseIP(parts[0]), net.ParseIP(parts[1])
		if left == nil || right == nil || left.To4() == nil || right.To4() == nil {
			return nil, fmt.Errorf("invalid CCD IPv4 address")
		}
		lines = append(lines, "ifconfig-push "+parts[0]+" "+parts[1])
	}
	for _, dns := range payload.DNS {
		if net.ParseIP(dns) == nil {
			return nil, fmt.Errorf("invalid DNS address")
		}
		lines = append(lines, "push \"dhcp-option DNS "+dns+"\"")
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.MkdirAll(s.Config.CCDPath, 0750); err != nil {
			return nil, err
	}
	tmp, err := os.CreateTemp(s.Config.CCDPath, ".tunneldeck-ccd-*")
	if err != nil {
			return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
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
	return map[string]any{"common_name": payload.CommonName, "content_sha256": fmt.Sprintf("%x", sha256Sum([]byte(content)))}, nil
}

func sha256Sum(data []byte) [32]byte {
	var out [32]byte
	h := sha256.New()
	_, _ = h.Write(data)
	copy(out[:], h.Sum(nil))
	return out
}

// clientMaterialPayload is the RPC response for ReadClientMaterial.
type clientMaterialPayload struct {
	CommonName string `json:"common_name"`
	Cert       string `json:"cert"`
	Key        string `json:"key"`
	TLSCrypt   string `json:"tls_crypt,omitempty"`
	CA         string `json:"ca"`
}

// readClientMaterial reads the issued client certificate, its private key and
// the deployment CA/TLS crypt material from the PKI directory. The key file is
// only readable by the agent user; the API never receives raw private keys
// from user input and the response is consumed by profile generation in memory.
func (s Server) readClientMaterial(cn string) (any, error) {
	if !safeName.MatchString(cn) {
			return nil, errors.New("invalid common name")
	}
	pki := s.Config.PKIPath
	certPath := filepath.Join(pki, "issued", cn+".crt")
	keyPath := filepath.Join(pki, "private", cn+".key")
	caPath := filepath.Join(pki, "ca.crt")
	tlsPath := filepath.Join(pki, "ta.key")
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
	var tlsBytes []byte
	if stat, statErr := os.Stat(tlsPath); statErr == nil && !stat.IsDir() {
		if tlsBytes, err = os.ReadFile(tlsPath); err != nil {
			return nil, fmt.Errorf("TLS crypt key unreadable: %w", err)
		}
	}
	return clientMaterialPayload{
		CommonName: cn,
		Cert:       string(certBytes),
		Key:        string(keyBytes),
		TLSCrypt:   string(tlsBytes),
		CA:         string(caBytes),
	}, nil
}

// networkConfigPayload is the RPC input for ApplyNetworkConfig.
type networkConfigPayload struct {
	RouteCIDRs []string `json:"route_cidrs"`
	DNSServers []string `json:"dns_servers"`
}

// applyNetworkConfig validates the structured network config and returns the
// current NAT chain status. The API layer persists the resulting revision; no
// shell, path or raw firewall rule input is accepted.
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
	return map[string]any{
		"route_cidrs": payload.RouteCIDRs,
		"dns_servers": payload.DNSServers,
		"status":      "not_configured",
		"note":        "NAT chain management is configured by the deployment; structured validation passed",
	}, nil
}

// serverConfigPayload is the RPC input for ApplyServerConfig.
type serverConfigPayload struct {
	Values   map[string]any `json:"values"`
	Rollback bool           `json:"rollback"`
}

// applyServerConfig validates the structured server config values. The
// deployment owns the real server config; the agent validates structure and
// reports the state so the API can persist the revision outcome.
func (s Server) applyServerConfig(request agentprotocol.Request) (any, error) {
	payload, err := agentprotocol.RequirePayload[serverConfigPayload](request)
	if err != nil {
			return nil, err
	}
	if len(payload.Values) == 0 {
			return nil, errors.New("server config values are required")
	}
	// Structured validation only: no shell, path or raw config text is accepted.
	if _, ok := payload.Values["push"]; ok {
			return nil, errors.New("raw push directives are not accepted")
	}
	for key, value := range payload.Values {
		if _, isString := value.(string); isString && strings.Contains(value.(string), "\n") {
			return nil, fmt.Errorf("multi-line value for %q is not accepted", key)
		}
	}
	return map[string]any{
		"values":   payload.Values,
		"rollback": payload.Rollback,
		"status":   "not_configured",
		"note":     "server config application is managed by the deployment; structured validation passed",
	}, nil
}
