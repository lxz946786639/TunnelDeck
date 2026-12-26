package endpointcheck

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// startListener starts a local TCP listener whose accepted connections are
// handled by the given function in a goroutine.
func startListener(t *testing.T, handle func(conn net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go handle(conn)
		}
	}()
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	return strconv.Itoa(port)
}

func probePort(t *testing.T, portText string, holdWindow time.Duration) Result {
	t.Helper()
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	return Check(context.Background(), "127.0.0.1", port, 2*time.Second, holdWindow)
}

func TestCheckSilentServerIsHealthy(t *testing.T) {
	// An OpenVPN TCP server sends nothing until the client speaks first:
	// the read deadline expiring inside the hold window is the healthy case.
	portText := startListener(t, func(conn net.Conn) {
		defer conn.Close()
		time.Sleep(600 * time.Millisecond) // outlive a short hold window
	})
	result := probePort(t, portText, 150*time.Millisecond)
	if !result.OK {
		t.Fatalf("silent server: expected OK, got error %q", result.Error)
	}
	if result.LatencyMS < 0 {
		t.Fatalf("silent server: negative latency %d", result.LatencyMS)
	}
	if result.CheckedAt.IsZero() {
		t.Fatal("silent server: CheckedAt not set")
	}
}

func TestCheckRefusedConnectionFails(t *testing.T) {
	// Grab a port, close the listener immediately: nothing listens anymore.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	portText := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	result := probePort(t, strconv.Itoa(portText), 100*time.Millisecond)
	if result.OK {
		t.Fatal("closed port: expected failure")
	}
	if !strings.Contains(result.Error, "无法建立 TCP 连接") {
		t.Fatalf("closed port: unexpected error text %q", result.Error)
	}
}

func TestCheckImmediateResetFails(t *testing.T) {
	// Accept and instantly RST the connection (SO_LINGER 0): the signature of
	// a port forward whose backend is unreachable.
	portText := startListener(t, func(conn net.Conn) {
		tcpConn := conn.(*net.TCPConn)
		_ = tcpConn.SetLinger(0)
		_ = tcpConn.Close()
	})
	result := probePort(t, portText, 200*time.Millisecond)
	if result.OK {
		t.Fatal("RST server: expected failure")
	}
	if !strings.Contains(result.Error, "重置或关闭") {
		t.Fatalf("RST server: unexpected error text %q", result.Error)
	}
}

func TestCheckSpeakingServerIsHealthy(t *testing.T) {
	// A server that immediately sends data is reachable; the first byte ends
	// the hold window early.
	portText := startListener(t, func(conn net.Conn) {
		defer conn.Close()
		_, _ = conn.Write([]byte("x"))
	})
	result := probePort(t, portText, 200*time.Millisecond)
	if !result.OK {
		t.Fatalf("speaking server: expected OK, got error %q", result.Error)
	}
}

func TestCheckZeroHoldWindowSkipsLiveness(t *testing.T) {
	// holdWindow = 0 disables the liveness hold: even an instant RST after
	// dial success is not observed.
	portText := startListener(t, func(conn net.Conn) {
		defer conn.Close() // plain FIN, no RST
	})
	result := probePort(t, portText, 0)
	if !result.OK {
		t.Fatalf("zero hold: expected OK, got error %q", result.Error)
	}
}

func TestCheckCanceledContextFails(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := Check(ctx, "127.0.0.1", port, time.Second, 100*time.Millisecond)
	if result.OK {
		t.Fatal("canceled context: expected failure")
	}
	if !strings.Contains(result.Error, "取消") {
		t.Fatalf("canceled context: unexpected error text %q", result.Error)
	}
}
