// Package serverconf parses a small, structured subset of an OpenVPN
// server.conf file into the field set used by the service configuration
// page. It intentionally ignores every directive it does not model so the
// initial revision reflects the deployed server without importing raw
// configuration text.
package serverconf

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var keepalivePattern = regexp.MustCompile(`^[1-9][0-9]* [1-9][0-9]*$`)

var supportedKeys = map[string]bool{
	"protocol": true, "port": true, "cipher": true, "topology": true,
	"keepalive": true, "persist_key": true, "max_clients": true,
	"log": true, "status": true, "duplicate_cn": true,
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
	for _, key := range []string{"protocol", "port", "cipher", "topology", "keepalive", "persist_key", "max_clients", "log", "status", "duplicate_cn"} {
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
	case "proto", "port", "cipher", "topology", "keepalive", "persist-key", "max-clients", "verb", "status-version", "duplicate-cn":
		return true
	default:
		return false
	}
}

func configValueKey(key string) string {
	if valueKey, ok := map[string]string{
		"proto": "protocol", "max-clients": "max_clients", "persist-key": "persist_key",
		"verb": "log", "status-version": "status", "duplicate-cn": "duplicate_cn",
	}[key]; ok {
		return valueKey
	}
	return key
}

func renderDirective(key string, values map[string]any) (string, bool) {
	if valueKey, ok := map[string]string{
		"protocol": "proto", "max_clients": "max-clients", "persist_key": "persist-key",
		"log": "verb", "status": "status-version", "duplicate_cn": "duplicate-cn",
	}[key]; ok {
		key = valueKey
	}
	valueKey := map[string]string{
		"proto": "protocol", "max-clients": "max_clients", "persist-key": "persist_key",
		"verb": "log", "status-version": "status", "duplicate-cn": "duplicate_cn",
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
		case "dev":
			if includeNetwork && value != "" {
				values["dev"] = value
			}
		case "server":
			if includeNetwork {
				network, mask, ok := splitServerPair(value)
				if ok {
					values["server"] = network + "/" + mask
				}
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
