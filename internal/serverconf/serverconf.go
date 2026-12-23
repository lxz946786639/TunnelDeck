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
