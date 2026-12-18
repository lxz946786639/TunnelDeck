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
	VPNAddress  string `json:"vpn_address,omitempty"`
	StartedAt   string `json:"started_at,omitempty"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
}
type Snapshot struct {
	Epoch      string    `json:"epoch"`
	Sessions   []Session `json:"sessions"`
	CapturedAt time.Time `json:"captured_at"`
}

func (c Client) Status(ctx context.Context) (Snapshot, error) {
	lines, err := c.command(ctx, "status 2")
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
	fields := strings.Split(line, ",")
	if len(fields) == 0 {
		return
	}
	switch fields[0] {
	case "TITLE":
		if len(fields) > 1 {
			result.Epoch = fields[1]
		}
	case "CLIENT_LIST":
		if len(fields) < 9 {
			return
		}
		cid, err := strconv.Atoi(fields[8])
		if err != nil {
			return
		}
		inBytes, _ := strconv.ParseInt(fields[5], 10, 64)
		outBytes, _ := strconv.ParseInt(fields[6], 10, 64)
		result.Sessions = append(result.Sessions, Session{CommonName: fields[1], RealAddress: fields[2], VPNAddress: fields[3], StartedAt: fields[7], CID: cid, BytesIn: inBytes, BytesOut: outBytes})
	}
}
func (c Client) Disconnect(ctx context.Context, cid int) error {
	if cid < 0 {
		return errors.New("invalid CID")
	}
	_, err := c.command(ctx, fmt.Sprintf("client-kill %d", cid))
	return err
}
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
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 1024), 256*1024)
	// Drain the management interface banner until its first END marker so the
	// command is only sent once the interface is ready.
	for scanner.Scan() {
		if scanner.Text() == "END" {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "%s\\n", command); err != nil {
		return nil, err
	}
	lines := make([]string, 0, 32)
	for scanner.Scan() {
		line := scanner.Text()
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
