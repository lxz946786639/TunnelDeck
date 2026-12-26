// Package endpointcheck performs server-side TCP reachability probes against
// the client endpoint (the address embedded as "remote" in .ovpn profiles).
//
// A plain "connect succeeded" answer is not enough: NAT gateways and frp-style
// tunnels accept the TCP handshake first and only then discover that the
// forwarded backend is unreachable, resetting the connection a moment later.
// Check therefore holds the connection open for a short window after dialing:
// an OpenVPN TCP server stays silent until the client speaks first, so a read
// deadline expiring is the healthy outcome, while EOF/RST inside the window
// means the far end dropped the connection and must be reported as a failure.
package endpointcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

// Default probe timings. The hold window is deliberately short: healthy
// OpenVPN TCP servers send nothing until the client connects, so the common
// success path still costs only one hold window per probe.
const (
	DefaultDialTimeout = 5 * time.Second
	DefaultHoldWindow  = 1500 * time.Millisecond
)

// Result is the outcome of one probe. Error carries a human-readable reason
// (Chinese, surfaced directly in the admin console) when OK is false.
type Result struct {
	OK        bool
	LatencyMS int
	Error     string
	CheckedAt time.Time
}

// Check dials host:port over TCP and verifies the connection stays alive for
// holdWindow. dialTimeout bounds the dial phase; a holdWindow of zero disables
// the liveness hold.
func Check(ctx context.Context, host string, port int, dialTimeout, holdWindow time.Duration) Result {
	result := Result{CheckedAt: time.Now().UTC()}
	address := net.JoinHostPort(host, strconv.Itoa(port))

	dialer := net.Dialer{Timeout: dialTimeout}
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", address)
	result.LatencyMS = int(time.Since(start).Milliseconds())
	if err != nil {
		if ctx.Err() != nil {
			result.Error = "探测被取消"
		} else {
			result.Error = fmt.Sprintf("无法建立 TCP 连接：%v", err)
		}
		return result
	}
	defer conn.Close()

	if holdWindow > 0 {
		// An OpenVPN TCP server sends nothing until the client speaks first,
		// so a read timeout is the expected healthy signal. An EOF or RST
		// inside the window is the signature of a port forward / tunnel whose
		// backend is unreachable.
		_ = conn.SetReadDeadline(time.Now().Add(holdWindow))
		buf := make([]byte, 1)
		if _, readErr := conn.Read(buf); readErr != nil {
			var netErr net.Error
			if !(errors.As(readErr, &netErr) && netErr.Timeout()) {
				result.OK = false
				result.Error = "对端在连接建立后重置或关闭了连接（端口转发/隧道的后端可能不可达）"
				return result
			}
		}
	}
	result.OK = true
	return result
}
