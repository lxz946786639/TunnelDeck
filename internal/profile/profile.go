package profile

import (
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
)

// Options holds the deployment-specific fields needed to build a client
// profile. All values are produced by the API layer (store + config), never
// from user input, and are validated here.
type Options struct {
	// CertificateName is the profile file name (sanitized before use).
	CertificateName string
	// CommonName is the certificate CN. It is only used for validation here;
	// the profile itself embeds the client key/cert, not the CN.
	CommonName string
	// RemoteHost and RemotePort describe the server endpoint.
	RemoteHost string
	RemotePort int
	// Protocol is "tcp" or "udp".
	Protocol string
	// CASuffix is the PEM content of the CA certificate.
	CASuffix string
	// TLSCryptSuffix is the PEM content of the tls-crypt key (empty when the
	// server does not use tls-crypt).
	TLSCryptSuffix string
	// ClientCertSuffix and ClientKeySuffix are the PEM contents of the
	// issued client certificate and key.
	ClientCertSuffix string
	ClientKeySuffix  string
	// Cipher is the data channel cipher negotiated at deployment.
	Cipher string
	// RouteCIDRs are pushed to the client for split tunnel policies.
	RouteCIDRs []string
	// FullTunnel enables the default IPv4 gateway through the tunnel. It is
	// resolved by the API from the certificate's active full_tunnel policy.
	FullTunnel bool
	// DNSServers are pushed to the client.
	DNSServers []string
	// Topology is the server topology (subnet is typical).
	Topology string
}

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	cidrRe   = regexp.MustCompile(`^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}/(3[0-2]|[12]?\d)$`)
	ipRe     = regexp.MustCompile(`^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$`)
	cipherRe = regexp.MustCompile(`^[A-Z0-9-]{3,32}$`)
)

// SanitizeFilename converts an arbitrary display name (certificate names may
// contain non-ASCII characters) into a value that satisfies the profile name
// rules: ASCII letters, digits, dot, underscore and hyphen, starting with a
// letter or digit, at most 128 characters. Disallowed characters become
// hyphens. When name yields no usable characters the sanitized fallback is
// used; when that is empty too, "profile" is returned.
func SanitizeFilename(name, fallback string) string {
	sanitize := func(raw string) string {
		var b strings.Builder
		b.Grow(len(raw))
		for _, r := range raw {
			switch {
			case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
				b.WriteRune(r)
			default:
				b.WriteByte('-')
			}
		}
		out := b.String()
		// The first character must be alphanumeric; strip leading hyphens,
		// dots and underscores.
		for len(out) > 0 && !isNameAlnum(out[0]) {
			out = out[1:]
		}
		if len(out) > 128 {
			out = out[:128]
		}
		return out
	}
	if v := sanitize(name); v != "" {
		return v
	}
	if v := sanitize(fallback); v != "" {
		return v
	}
	return "profile"
}

func isNameAlnum(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// NormalizeRemoteHost accepts a DNS name, IPv4 address, or IPv6 literal and
// returns the canonical text stored in the database. Brackets around an IPv6
// literal are accepted on input and omitted from storage; Build adds them back
// for the OpenVPN remote directive.
func NormalizeRemoteHost(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", errors.New("remote host is invalid")
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
	}
	if addr, err := netip.ParseAddr(value); err == nil {
		if addr.Zone() != "" {
			return "", errors.New("remote host zone identifier is not supported")
		}
		return addr.String(), nil
	}
	value = strings.TrimSuffix(strings.ToLower(value), ".")
	if len(value) == 0 || len(value) > 253 {
		return "", errors.New("remote host is invalid")
	}
	if strings.Trim(value, "0123456789.") == "" {
		return "", errors.New("remote host is invalid")
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("remote host is invalid")
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", errors.New("remote host is invalid")
			}
		}
	}
	return value, nil
}

// Build renders the client profile. The output is a complete .ovpn file that
// can be imported into TunnelDeck-issued configurations without extra edits.
func Build(opts Options) ([]byte, error) {
	if !nameRe.MatchString(opts.CertificateName) {
		return nil, errors.New("certificate name is invalid")
	}
	remoteHost, err := NormalizeRemoteHost(opts.RemoteHost)
	if err != nil {
		return nil, err
	}
	if opts.RemotePort < 1 || opts.RemotePort > 65535 {
		return nil, errors.New("remote port is invalid")
	}
	if opts.Protocol != "tcp" && opts.Protocol != "udp" {
		return nil, errors.New("protocol is invalid")
	}
	if err := validatePEM("CA certificate", opts.CASuffix, "CERTIFICATE"); err != nil {
		return nil, err
	}
	if err := validatePEM("client certificate", opts.ClientCertSuffix, "CERTIFICATE"); err != nil {
		return nil, err
	}
	if err := validatePEM("client key", opts.ClientKeySuffix, "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ED25519 PRIVATE KEY"); err != nil {
		return nil, err
	}
	if opts.TLSCryptSuffix != "" {
		if err := validatePEM("TLS crypt key", opts.TLSCryptSuffix, "OpenVPN Static key V1"); err != nil {
			return nil, err
		}
	}
	cipher := strings.ToUpper(strings.TrimSpace(opts.Cipher))
	if cipher == "" {
		return nil, errors.New("cipher is required")
	}
	if !cipherRe.MatchString(cipher) {
		return nil, errors.New("cipher is invalid")
	}
	if opts.Topology != "" && opts.Topology != "subnet" {
		return nil, errors.New("topology must be subnet")
	}
	if len(opts.RouteCIDRs) > 32 {
		return nil, errors.New("too many routes")
	}
	for _, route := range opts.RouteCIDRs {
		if !cidrRe.MatchString(route) {
			return nil, fmt.Errorf("route CIDR %q is invalid", route)
		}
	}
	if len(opts.DNSServers) > 8 {
		return nil, errors.New("too many DNS servers")
	}
	for _, dns := range opts.DNSServers {
		if !ipRe.MatchString(dns) {
			return nil, fmt.Errorf("DNS server %q is invalid", dns)
		}
	}

	var b strings.Builder
	b.WriteString("client\n")
	// The server enforces certificate + username/password for every client.
	// The profile never embeds credentials; the client prompts for them or
	// uses credentials saved by the user in the client UI.
	b.WriteString("auth-user-pass\n")
	b.WriteString("dev tun\n")
	formattedHost := remoteHost
	if addr, parseErr := netip.ParseAddr(remoteHost); parseErr == nil && addr.Is6() {
		formattedHost = "[" + remoteHost + "]"
	}
	fmt.Fprintf(&b, "remote %s %d\n", formattedHost, opts.RemotePort)
	b.WriteString("proto " + opts.Protocol + "\n")
	b.WriteString("resolv-retry infinite\n")
	b.WriteString("nobind\n")
	b.WriteString("persist-key\n")
	b.WriteString("persist-tun\n")
	fmt.Fprintf(&b, "cipher %s\n", cipher)
	if opts.Topology != "" {
		fmt.Fprintf(&b, "topology %s\n", opts.Topology)
	}
	// The deployment uses tls-crypt on the server side; the client embeds the
	// shared key in a <tls-crypt> block. tls-crypt needs no key-direction.
	b.WriteString("\n<ca>\n")
	b.WriteString(strings.TrimRight(opts.CASuffix, "\n"))
	b.WriteString("\n</ca>\n")
	if opts.TLSCryptSuffix != "" {
		b.WriteString("\n<tls-crypt>\n")
		b.WriteString(strings.TrimRight(opts.TLSCryptSuffix, "\n"))
		b.WriteString("\n</tls-crypt>\n")
	}
	b.WriteString("\n<cert>\n")
	b.WriteString(strings.TrimRight(opts.ClientCertSuffix, "\n"))
	b.WriteString("\n</cert>\n")
	b.WriteString("\n<key>\n")
	b.WriteString(strings.TrimRight(opts.ClientKeySuffix, "\n"))
	b.WriteString("\n</key>\n")
	if opts.FullTunnel {
		// def1 installs 0.0.0.0/1 and 128.0.0.0/1 instead of replacing the
		// host's existing default route, which is safer on office machines.
		b.WriteString("redirect-gateway def1\n")
	}
	for _, route := range opts.RouteCIDRs {
		fmt.Fprintf(&b, "route %s\n", openVPNRouteArg(route))
	}
	for _, dns := range opts.DNSServers {
		fmt.Fprintf(&b, "dhcp-option DNS %s\n", dns)
	}
	return []byte(b.String()), nil
}

func validatePEM(label, raw string, allowedTypes ...string) error {
	block, rest := pem.Decode([]byte(strings.TrimSpace(raw)))
	if block == nil || len(block.Bytes) == 0 || strings.TrimSpace(string(rest)) != "" {
		return fmt.Errorf("%s is invalid", label)
	}
	for _, allowed := range allowedTypes {
		if block.Type == allowed {
			return nil
		}
	}
	return fmt.Errorf("%s has unexpected PEM type %q", label, block.Type)
}

func openVPNRouteArg(route string) string {
	_, ipNet, err := net.ParseCIDR(route)
	if err != nil || ipNet == nil {
		return route
	}
	_, bits := ipNet.Mask.Size()
	if bits != 32 {
		return route
	}
	return ipNet.IP.String() + " " + net.IP(ipNet.Mask).String()
}
