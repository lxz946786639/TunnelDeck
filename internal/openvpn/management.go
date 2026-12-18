package openvpn

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	Address string
	Timeout time.Duration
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
	Sessions   []Session `json:"sessions"`
	CapturedAt time.Time `json:"captured_at"`
}

func (c Client) Status(ctx context.Context) (Snapshot, error) {
	// status 3 adds the Client ID column (status 2's 9-column layout has no
	// CID) and the Peer ID column, which the collector needs for session
	// disconnect and per-session accounting.
	lines, err := c.command(ctx, "status 3")
	if err != nil {
		return Snapshot{}, err
	}
	result := Snapshot{CapturedAt: time.Now().UTC()}
	for _, line := range lines {
		parseStatusLine(&result, line)
	}
	if result.Epoch == "" {
		return Snapshot{}, errors.New("management response missing epoch")
	}
	return result, nil
}

func parseStatusLine(result *Snapshot, line string) {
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
			result.Epoch = strings.TrimSpace(fields[1])
		}
	case "CLIENT_LIST":
		// status 3 CLIENT_LIST layout (tab-separated, 12 fields):
		// 0=CLIENT_LIST 1=CommonName 2=RealAddress 3=VirtualAddress
		// 4=BytesReceived 5=BytesSent 6=ConnectedSince 7=ConnectedSinceT
		// 8=Username 9=ClientID 10=PeerID 11=DataChannelCipher
		if len(fields) < 12 {
			return
		}
		cid, err := strconv.Atoi(strings.TrimSpace(fields[9]))
		if err != nil {
			return
		}
		inBytes, _ := strconv.ParseInt(strings.TrimSpace(fields[4]), 10, 64)
		outBytes, _ := strconv.ParseInt(strings.TrimSpace(fields[5]), 10, 64)
		ip, port := parseRealAddress(fields[2])
		result.Sessions = append(result.Sessions, Session{CommonName: fields[1], RealAddress: fields[2], SourceIP: ip, SourcePort: port, VPNAddress: fields[3], StartedAt: fields[6], CID: cid, BytesIn: inBytes, BytesOut: outBytes})
	}
}
func (c Client) Disconnect(ctx context.Context, cid int) error {
	if cid < 0 {
		return errors.New("invalid CID")
	}
	_, err := c.command(ctx, fmt.Sprintf("client-kill %d", cid))
	return err
}

// command sends one management command and returns the response lines between
// the echoed command and the terminating END marker. Banner lines, command
// echoes and asynchronous notifications (all prefixed with ">") are skipped
// regardless of when OpenVPN emits them, so the client works both when the
// server sends the INFO banner immediately after connect and when it stays
// silent until it receives a command.
func (c Client) command(ctx context.Context, command string) ([]string, error) {
	conn, err := (&net.Dialer{Timeout: c.Timeout}).DialContext(ctx, "tcp", c.Address)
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
