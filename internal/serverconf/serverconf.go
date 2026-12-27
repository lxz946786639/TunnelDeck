// Package serverconf parses a small, structured subset of an OpenVPN
// server.conf file into the field set used by the service configuration
// page. It intentionally ignores every directive it does not model so the
// initial revision reflects the deployed server without importing raw
// configuration text.
package serverconf

import (
	"bufio"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var keepalivePattern = regexp.MustCompile(`^[1-9][0-9]* [1-9][0-9]*$`)

var supportedKeys = map[string]bool{
	"protocol": true, "port": true, "cipher": true, "topology": true, "server": true,
	"keepalive": true, "persist_key": true, "max_clients": true,
	"log": true, "status": true, "duplicate_cn": true, "client_to_client": true,
}

// NormalizeValues validates the structured configuration accepted by the UI
// and converts JSON number variants into the canonical types used by Render.
// This validation is intentionally duplicated at the agent boundary: the API
// is not a trust boundary for a local Unix-socket caller.
func NormalizeValues(values map[string]any) (map[string]any, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("server config values are required")
	}
	normalized := make(map[string]any, len(values))
	for key, value := range values {
		if !supportedKeys[key] {
			return nil, fmt.Errorf("unsupported server config field %q", key)
		}
		switch key {
		case "protocol":
			text, ok := value.(string)
			if !ok || normalizeProto(text) == "" {
				return nil, fmt.Errorf("invalid protocol")
			}
			normalized[key] = normalizeProto(text)
		case "topology":
			text, ok := value.(string)
			if !ok || normalizeTopology(text) != "subnet" {
				return nil, fmt.Errorf("topology must be subnet")
			}
			normalized[key] = "subnet"
		case "server":
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("server must be a string like 10.9.0.0/255.255.255.0")
			}
			network, mask, _, err := NormalizeServer(text)
			if err != nil {
				return nil, err
			}
			normalized[key] = network + "/" + mask
		case "cipher":
			text, ok := value.(string)
			if !ok || (text != "AES-256-GCM" && text != "AES-128-GCM") {
				return nil, fmt.Errorf("unsupported cipher")
			}
			normalized[key] = text
		case "keepalive":
			text, ok := value.(string)
			if !ok || !keepalivePattern.MatchString(strings.TrimSpace(text)) {
				return nil, fmt.Errorf("keepalive must contain two positive seconds")
			}
			normalized[key] = strings.TrimSpace(text)
		case "log":
			text, ok := value.(string)
			if !ok || (text != "level0" && text != "level3" && text != "level5") {
				return nil, fmt.Errorf("invalid log level")
			}
			normalized[key] = text
		case "status":
			text, ok := value.(string)
			if !ok || (text != "1" && text != "3") {
				return nil, fmt.Errorf("invalid status version")
			}
			normalized[key] = text
		case "persist_key":
			flag, ok := value.(bool)
			if !ok {
				return nil, fmt.Errorf("persist_key must be boolean")
			}
			normalized[key] = flag
		case "client_to_client":
			flag, ok := value.(bool)
			if !ok {
				return nil, fmt.Errorf("client_to_client must be boolean")
			}
			normalized[key] = flag
		case "duplicate_cn":
			flag, ok := value.(bool)
			if !ok || flag {
				return nil, fmt.Errorf("duplicate CN is not supported")
			}
			normalized[key] = false
		case "port", "max_clients":
			number, ok := integerValue(value)
			if !ok || number < 1 || number > 65535 {
				return nil, fmt.Errorf("invalid %s", key)
			}
			if key == "port" && number != 1194 {
				return nil, fmt.Errorf("port %d is not supported by this deployment; use 1194", number)
			}
			normalized[key] = number
		}
	}
	return normalized, nil
}

func integerValue(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case int8:
		return int(number), true
	case int16:
		return int(number), true
	case int32:
		return int(number), true
	case int64:
		return int(number), int64(int(number)) == number
	case uint:
		return int(number), uint(int(number)) == number
	case uint8:
		return int(number), true
	case uint16:
		return int(number), true
	case uint32:
		return int(number), uint32(int(number)) == number
	case float64:
		return int(number), number == float64(int(number))
	default:
		return 0, false
	}
}

// RenderFile applies supported values to a server.conf while preserving
// directives that TunnelDeck does not model. The result is suitable for an
// atomic write to the OpenVPN supervisor's active configuration path.
func RenderFile(path string, values map[string]any) ([]byte, error) {
	normalized, err := NormalizeValues(values)
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read server.conf: %w", err)
	}
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	seen := make(map[string]bool)
	for i, line := range lines {
		key, _, ok := directiveParts(line)
		if !ok || !supportedDirective(key) {
			continue
		}
		if replacement, exists := renderDirective(key, normalized); exists {
			lines[i] = replacement
			seen[configValueKey(key)] = true
		}
	}
	for _, key := range []string{"protocol", "port", "cipher", "topology", "server", "keepalive", "persist_key", "max_clients", "log", "status", "duplicate_cn", "client_to_client"} {
		if seen[key] {
			continue
		}
		if replacement, exists := renderDirective(key, normalized); exists {
			lines = append(lines, replacement)
		}
	}
	return []byte(strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"), nil
}

func directiveParts(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	key, value := splitDirective(trimmed)
	return key, value, true
}

func supportedDirective(key string) bool {
	switch key {
	case "proto", "port", "cipher", "topology", "server", "keepalive", "persist-key", "max-clients", "verb", "status-version", "duplicate-cn", "client-to-client":
		return true
	default:
		return false
	}
}

func configValueKey(key string) string {
	if valueKey, ok := map[string]string{
		"proto": "protocol", "max-clients": "max_clients", "persist-key": "persist_key",
		"verb": "log", "status-version": "status", "duplicate-cn": "duplicate_cn", "client-to-client": "client_to_client",
	}[key]; ok {
		return valueKey
	}
	return key
}

func renderDirective(key string, values map[string]any) (string, bool) {
	if valueKey, ok := map[string]string{
		"protocol": "proto", "max_clients": "max-clients", "persist_key": "persist-key",
		"log": "verb", "status": "status-version", "duplicate_cn": "duplicate-cn", "client_to_client": "client-to-client",
	}[key]; ok {
		key = valueKey
	}
	valueKey := map[string]string{
		"proto": "protocol", "max-clients": "max_clients", "persist-key": "persist_key",
		"verb": "log", "status-version": "status", "duplicate-cn": "duplicate_cn", "client-to-client": "client_to_client",
	}[key]
	if valueKey == "" {
		valueKey = key
	}
	value, ok := values[valueKey]
	if !ok {
		return "", false
	}
	switch key {
	case "proto":
		return "proto " + value.(string), true
	case "port":
		return "port " + strconv.Itoa(value.(int)), true
	case "server":
		text, ok := value.(string)
		if !ok {
			return "", false
		}
		network, mask, _, err := NormalizeServer(text)
		if err != nil {
			return "", false
		}
		return "server " + network + " " + mask, true
	case "cipher", "topology", "keepalive":
		return key + " " + value.(string), true
	case "persist-key":
		if value.(bool) {
			return "persist-key", true
		}
		return "", true
	case "max-clients":
		return "max-clients " + strconv.Itoa(value.(int)), true
	case "verb":
		levels := map[string]string{"level0": "0", "level3": "3", "level5": "5"}
		return "verb " + levels[value.(string)], true
	case "status-version":
		return "status-version " + value.(string), true
	case "duplicate-cn":
		if value.(bool) {
			return "duplicate-cn", true
		}
		return "", true
	case "client-to-client":
		if value.(bool) {
			return "client-to-client", true
		}
		return "", true
	default:
		return "", false
	}
}

// Parse reads path and returns the supported service parameters. Keys that
// are absent from the file are omitted from the result (except the boolean
// flags, which default to false). Returned values use the same types the
// configuration page expects: strings for protocol/cipher/topology/keepalive/
// log/status-version, integers for port/max_clients, and booleans for the flags.
func Parse(path string) (map[string]any, error) {
	return parseFile(path, false)
}

// ParseRaw returns the full server.conf text split into lines (line 1 first).
// The server configuration detail dialog renders it verbatim; no parsing is
// applied and no value is interpreted.
func ParseRaw(path string) ([]string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read server.conf: %w", err)
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// ParseWithNetwork reads path and additionally extracts the tunnel network:
// "dev" (device name) and "server" ("network/mask" pair). The service status
// endpoint uses it to render the device name and virtual address; the network
// fields are absent when the directives are missing.
func ParseWithNetwork(path string) (map[string]any, error) {
	return parseFile(path, true)
}

func parseFile(path string, includeNetwork bool) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open server.conf: %w", err)
	}
	defer f.Close()

	values := map[string]any{
		"persist_key":  false,
		"duplicate_cn": false,
	}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value := splitDirective(line)
		switch key {
		case "proto":
			if v := normalizeProto(value); v != "" {
				values["protocol"] = v
			}
		case "port":
			if n, err := strconv.Atoi(value); err == nil {
				values["port"] = n
			}
		case "cipher":
			if value != "" {
				values["cipher"] = value
			}
		case "topology":
			if v := normalizeTopology(value); v != "" {
				values["topology"] = v
			} else {
				return nil, fmt.Errorf("unsupported topology %q; only subnet is allowed", value)
			}
		case "keepalive":
			if value != "" {
				values["keepalive"] = value
			}
		case "persist-key":
			values["persist_key"] = true
		case "max-clients":
			if n, err := strconv.Atoi(value); err == nil {
				values["max_clients"] = n
			}
		case "verb":
			if v := normalizeVerb(value); v != "" {
				values["log"] = v
			}
		case "status-version":
			// The configuration page models OpenVPN status-version (1 or 3).
			// The status log path/interval directive is not part of the page field set.
			if value == "1" || value == "3" {
				values["status"] = value
			}
		case "duplicate-cn":
			values["duplicate_cn"] = true
		case "client-to-client":
			// 缺席时保持键缺失（不初始化为 false）：页面按"默认开启"
			// 展示该开关，只有显式关闭的版本才会携带 false。
			values["client_to_client"] = true
		case "dev":
			if includeNetwork && value != "" {
				values["dev"] = value
			}
		case "server":
			// The virtual address is a managed field of the service config
			// page, so Parse reports it too (not only ParseWithNetwork).
			network, mask, ok := splitServerPair(value)
			if ok {
				values["server"] = network + "/" + mask
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read server.conf: %w", err)
	}
	return values, nil
}

// splitDirective splits "key value" (or bare "key") into trimmed parts.
func splitDirective(line string) (string, string) {
	parts := strings.SplitN(line, " ", 2)
	key := strings.TrimSpace(parts[0])
	value := ""
	if len(parts) > 1 {
		value = strings.TrimSpace(parts[1])
	}
	return key, value
}

// splitServerPair splits the value of the "server" directive ("network mask")
// into its two parts. Both must be non-empty and contain no spaces.
func splitServerPair(value string) (network, mask string, ok bool) {
	parts := strings.Fields(value)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func normalizeProto(v string) string {
	switch strings.ToLower(v) {
	case "udp", "tcp":
		return strings.ToLower(v)
	default:
		return ""
	}
}

func normalizeTopology(v string) string {
	switch strings.ToLower(v) {
	case "subnet":
		return "subnet"
	default:
		return ""
	}
}

// normalizeVerb maps an OpenVPN verbosity number onto the page's log levels.
// 0 -> level0, 1-4 -> level3, 5+ -> level5. Unknown values are ignored.
func normalizeVerb(v string) string {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return ""
	}
	switch {
	case n <= 0:
		return "level0"
	case n >= 5:
		return "level5"
	default:
		return "level3"
	}
}

// NormalizeServer parses the virtual-address value accepted by the service
// configuration page. Both "network/mask" (10.9.0.0/255.255.255.0, the form
// the status endpoint renders) and CIDR notation (10.9.0.0/24) are accepted.
// It returns the network address, the dotted-quad mask and the prefix length.
// The mask must be contiguous and the prefix must stay within 16-30 so the
// address pool, the server (gateway) address and the host route remain
// meaningful.
func NormalizeServer(value string) (network, mask string, prefix int, err error) {
	text := strings.TrimSpace(value)
	parts := strings.SplitN(text, "/", 2)
	if len(parts) != 2 {
		return "", "", 0, fmt.Errorf("虚拟网段格式应为 网段/掩码，如 10.9.0.0/255.255.255.0 或 10.9.0.0/24")
	}
	networkText := strings.TrimSpace(parts[0])
	addr, parseErr := netip.ParseAddr(networkText)
	if parseErr != nil || !addr.Is4() {
		return "", "", 0, fmt.Errorf("无效的网络地址 %q", networkText)
	}
	second := strings.TrimSpace(parts[1])
	if onlyDigits(second) {
		bits, convErr := strconv.Atoi(second)
		if convErr != nil {
			return "", "", 0, fmt.Errorf("无效的前缀长度 %q", second)
		}
		prefix = bits
	} else {
		maskAddr, maskErr := netip.ParseAddr(second)
		if maskErr != nil || !maskAddr.Is4() {
			return "", "", 0, fmt.Errorf("无效的掩码 %q", second)
		}
		prefix, err = prefixFromMask(maskAddr)
		if err != nil {
			return "", "", 0, err
		}
	}
	if prefix < 16 || prefix > 30 {
		return "", "", 0, fmt.Errorf("掩码长度需在 /16 到 /30 之间，当前为 /%d", prefix)
	}
	networkPrefix, prefixErr := netip.ParsePrefix(fmt.Sprintf("%s/%d", addr.String(), prefix))
	if prefixErr != nil {
		return "", "", 0, prefixErr
	}
	if networkPrefix.Addr() != networkPrefix.Masked().Addr() {
		return "", "", 0, fmt.Errorf("网络地址 %s 在 /%d 下未对齐（主机位不为 0）", networkText, prefix)
	}
	maskString, maskErr := maskFromPrefix(prefix)
	if maskErr != nil {
		return "", "", 0, maskErr
	}
	return networkPrefix.Addr().String(), maskString, prefix, nil
}

// SubnetCIDR converts a server value into the address-pool pair: the pool
// CIDR and the server (gateway) address stored next to it, which is the first
// usable address of the subnet.
func SubnetCIDR(value string) (cidr, serverAddress string, err error) {
	network, _, prefix, err := NormalizeServer(value)
	if err != nil {
		return "", "", err
	}
	addr, addrErr := netip.ParseAddr(network)
	if addrErr != nil {
		return "", "", addrErr
	}
	return fmt.Sprintf("%s/%d", network, prefix), addr.Next().String(), nil
}

func onlyDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// prefixFromMask converts a dotted-quad mask address into a prefix length.
// Non-contiguous masks are rejected.
func prefixFromMask(mask netip.Addr) (int, error) {
	bits := 0
	seenZero := false
	for _, b := range mask.AsSlice() {
		switch {
		case seenZero && b != 0:
			return 0, fmt.Errorf("掩码 %s 不连续", mask)
		case b == 0xff:
			bits += 8
		case b == 0x00:
			seenZero = true
		default:
			for shift := 7; shift >= 0; shift-- {
				if b&(1<<uint(shift)) != 0 {
					if seenZero {
						return 0, fmt.Errorf("掩码 %s 不连续", mask)
					}
					bits++
				} else {
					seenZero = true
				}
			}
		}
	}
	return bits, nil
}

func maskFromPrefix(prefix int) (string, error) {
	if prefix < 0 || prefix > 32 {
		return "", fmt.Errorf("无效的前缀长度 /%d", prefix)
	}
	value := uint32(0xffffffff) << uint(32-prefix)
	return fmt.Sprintf("%d.%d.%d.%d", value>>24, value>>16&0xff, value>>8&0xff, value&0xff), nil
}

// MaskToPrefix converts a dotted-quad netmask into a prefix length and
// rejects non-contiguous masks. Shared with packages that rebuild CIDRs from
// OpenVPN push lines (e.g. CCD route lines).
func MaskToPrefix(mask string) (int, error) {
	addr, err := netip.ParseAddr(mask)
	if err != nil || !addr.Is4() {
		return 0, fmt.Errorf("invalid netmask %q", mask)
	}
	return prefixFromMask(addr)
}

// MaskFromServerConf reads a server.conf-style file and returns the mask of
// its `server <network> <mask>` directive in canonical dotted-quad form. It
// errors when the directive is absent or the mask is invalid, so callers can
// decide their own fallback.
func MaskFromServerConf(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 || fields[0] != "server" {
			continue
		}
		_, mask, _, err := NormalizeServer(fields[1] + "/" + fields[2])
		if err != nil {
			return "", err
		}
		return mask, nil
	}
	return "", fmt.Errorf("no server directive in %s", path)
}
