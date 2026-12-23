package openvpn

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	Address string
	Timeout time.Duration
	// FallbackAddresses are extra management addresses tried in order when
	// Address cannot be resolved or dialed. Under network_mode: host the agent
	// container has no Docker embedded DNS, so a container-name address may
	// fail to resolve; the host-network openvpn container is then reachable
	// through its bridge IP directly.
	FallbackAddresses []string
}
type Session struct {
	CID         int    `json:"cid"`
	CommonName  string `json:"common_name"`
	RealAddress string `json:"real_address,omitempty"`
	SourceIP    string `json:"source_ip,omitempty"`
	SourcePort  int    `json:"source_port,omitempty"`
	VPNAddress  string `json:"vpn_address,omitempty"`
	StartedAt   string `json:"started_at,omitempty"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
}

// parseRealAddress splits OpenVPN's CLIENT_LIST real-address field into the
// source IP and port. Older formats are "IP:port"; OpenVPN 2.7 TCP servers
// report "tcp4-server:IP:port" (and "udp4-server:IP:port" for UDP), so the
// address is the last colon-separated group and the port follows it.
func parseRealAddress(field string) (ip string, port int) {
	if field == "" {
		return "", 0
	}
	parts := strings.Split(field, ":")
	if len(parts) >= 3 {
		ip = parts[len(parts)-2]
		portStr := parts[len(parts)-1]
		if p, err := strconv.Atoi(portStr); err == nil {
			return ip, p
		}
		return ip, 0
	}
	if len(parts) == 2 {
		ip = parts[0]
		if p, err := strconv.Atoi(parts[1]); err == nil {
			return ip, p
		}
	}
	return field, 0
}

type Snapshot struct {
	Epoch      string    `json:"epoch"`
	Version    string    `json:"version"`
	Sessions   []Session `json:"sessions"`
	CapturedAt time.Time `json:"captured_at"`
	// 服务端进程信息。management 接口不直接暴露 PID/uptime/dev，
	// 这些字段由 agent 的 ReadServiceStatus 结合 server.conf 与 /proc 补充。
	PID            int    `json:"pid,omitempty"`
	Uptime         string `json:"uptime,omitempty"`
	Device         string `json:"device,omitempty"`
	VirtualAddress string `json:"virtual_address,omitempty"`
}

// clientListLayout maps CLIENT_LIST column names to field indexes. OpenVPN's
// status output changes column layout between versions (status 2 has 9
// columns, status 3 adds Client ID and Peer ID, and 2.7 inserts an empty
// Virtual IPv6 Address column), so we locate columns by the HEADER row
// instead of hardcoding indexes.
type clientListLayout struct {
	commonName, realAddress, virtualAddress int
	bytesReceived, bytesSent                int
	connectedSince                          int
	clientID                                int
}

func (c Client) Status(ctx context.Context) (Snapshot, error) {
	lines, err := c.command(ctx, "status 3")
	if err != nil {
		return Snapshot{}, err
	}
	result := Snapshot{CapturedAt: time.Now().UTC()}
	var layout *clientListLayout
	for _, line := range lines {
		if layout == nil {
			if l := parseClientListHeader(line); l != nil {
				layout = l
				continue
			}
		}
		parseStatusLine(&result, line, layout)
	}
	// The epoch identifies one OpenVPN server process lifetime. The
	// management interface does not expose a boot identifier, so the epoch
	// is the reported version string: it is stable across polls within one
	// process lifetime, and a restart that resets connection IDs also
	// changes the version (e.g. after an upgrade). Do NOT append the
	// capture time here: every poll would then produce a new epoch and the
	// (server_epoch, connection_id) upsert would insert a fresh session row
	// on every snapshot.
	result.Epoch = result.Version
	return result, nil
}

// parseClientListHeader extracts column indexes from the HEADER row that
// precedes CLIENT_LIST rows. Returns nil when the line is not a CLIENT_LIST
// header.
func parseClientListHeader(line string) *clientListLayout {
	sep := ","
	if strings.Contains(line, "\t") {
		sep = "\t"
	}
	fields := strings.Split(line, sep)
	if len(fields) < 3 || fields[0] != "HEADER" || fields[1] != "CLIENT_LIST" {
		return nil
	}
	idx := map[string]int{}
	// HEADER row: fields[0]="HEADER", fields[1]="CLIENT_LIST", field names
	// start at index 2. CLIENT_LIST data rows put the first value at index 1,
	// so header name at index i maps to data field index i-1.
	for i, name := range fields[2:] {
		idx[strings.TrimSpace(name)] = i + 1
	}
	get := func(name string) int {
		if v, ok := idx[name]; ok {
			return v
		}
		return -1
	}
	common := get("Common Name")
	real := get("Real Address")
	virtual := get("Virtual Address")
	recv := get("Bytes Received")
	sent := get("Bytes Sent")
	since := get("Connected Since")
	cid := get("Client ID")
	if common < 0 || real < 0 || virtual < 0 || recv < 0 || sent < 0 || since < 0 || cid < 0 {
		return nil
	}
	return &clientListLayout{
		commonName:     common,
		realAddress:    real,
		virtualAddress: virtual,
		bytesReceived:  recv,
		bytesSent:      sent,
		connectedSince: since,
		clientID:       cid,
	}
}

func parseStatusLine(result *Snapshot, line string, layout *clientListLayout) {
	// Management responses are tab-separated; accept comma-separated as a
	// fallback for compatibility.
	sep := ","
	if strings.Contains(line, "\t") {
		sep = "\t"
	}
	fields := strings.Split(line, sep)
	if len(fields) == 0 {
		return
	}
	switch fields[0] {
	case "TITLE":
		if len(fields) > 1 {
			result.Version = strings.TrimSpace(fields[1])
		}
	case "CLIENT_LIST":
		if layout == nil {
			return
		}
		if layout.clientID >= len(fields) || layout.commonName >= len(fields) {
			return
		}
		cid, err := strconv.Atoi(strings.TrimSpace(fields[layout.clientID]))
		if err != nil {
			return
		}
		inBytes, _ := strconv.ParseInt(strings.TrimSpace(fields[layout.bytesReceived]), 10, 64)
		outBytes, _ := strconv.ParseInt(strings.TrimSpace(fields[layout.bytesSent]), 10, 64)
		ip, port := parseRealAddress(fields[layout.realAddress])
		result.Sessions = append(result.Sessions, Session{CommonName: fields[layout.commonName], RealAddress: fields[layout.realAddress], SourceIP: ip, SourcePort: port, VPNAddress: fields[layout.virtualAddress], StartedAt: fields[layout.connectedSince], CID: cid, BytesIn: inBytes, BytesOut: outBytes})
	}
}
func (c Client) Disconnect(ctx context.Context, cid int) error {
	if cid < 0 {
		return errors.New("invalid CID")
	}
	// client-kill does not emit an END marker; reuse command()'s send path
	// but tolerate the connection closing before END arrives.
	conn, err := (&net.Dialer{Timeout: c.Timeout}).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(c.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(conn, "client-kill %d\n", cid); err != nil {
		return err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, "ERROR") {
			return errors.New(line)
		}
		// client-kill replies with "SUCCESS: ..." but never sends the END
		// marker, so both SUCCESS and END terminate the response.
		if line == "END" || strings.HasPrefix(line, "SUCCESS") {
			break
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return nil
}

// command sends one management command and returns the response lines between
// the echoed command and the terminating END marker. Banner lines, command
// echoes and asynchronous notifications (all prefixed with ">") are skipped
// regardless of when OpenVPN emits them, so the client works both when the
// server sends the INFO banner immediately after connect and when it stays
// silent until it receives a command.
func (c Client) command(ctx context.Context, command string) ([]string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(c.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "%s\n", command); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 1024), 256*1024)
	lines := make([]string, 0, 32)
	for scanner.Scan() {
		line := scanner.Text()
		// OpenVPN management lines end with CRLF; bufio.Scanner keeps the
		// trailing \r, which would corrupt the last field of every line.
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, ">") {
			continue
		}
		if line == "END" {
			break
		}
		if strings.HasPrefix(line, "ERROR") {
			return nil, errors.New(line)
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

// dial connects to the management port, trying Address first and then each
// fallback in order. The first address that resolves and accepts wins; when
// every candidate fails the last error is returned.
func (c Client) dial(ctx context.Context) (net.Conn, error) {
	candidates := append([]string{c.Address}, c.FallbackAddresses...)
	var lastErr error
	for _, address := range candidates {
		if address == "" {
			continue
		}
		conn, err := (&net.Dialer{Timeout: c.Timeout}).DialContext(ctx, "tcp", address)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no management address configured")
	}
	return nil, lastErr
}
