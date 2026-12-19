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
	"strconv"
	"strings"
)

// Parse reads path and returns the supported service parameters. Keys that
// are absent from the file are omitted from the result (except the boolean
// flags, which default to false). Returned values use the same types the
// configuration page expects: strings for protocol/cipher/topology/keepalive/
// log/status, integers for port/max_clients, and booleans for the flags.
func Parse(path string) (map[string]any, error) {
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
		case "status":
			if v := normalizeStatus(value); v != "" {
				values["status"] = v
			}
		case "duplicate-cn":
			values["duplicate_cn"] = true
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
	case "subnet", "net30", "p2p":
		return strings.ToLower(v)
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

// normalizeStatus extracts the first integer from a status directive such as
// "/var/log/openvpn/openvpn-status.log 30". The value is kept verbatim (as a
// string) so the initial revision reflects the deployed file; the page's
// 1/3 options are a separate concern.
func normalizeStatus(v string) string {
	fields := strings.Fields(v)
	for _, field := range fields {
		if _, err := strconv.Atoi(field); err == nil {
			return field
		}
	}
	return ""
}
