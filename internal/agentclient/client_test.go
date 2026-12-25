package agentclient

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/agentprotocol"
)

func TestCertificateCallsPassDays(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	requests := make(chan agentprotocol.Request, 3)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var request agentprotocol.Request
				if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
					return
				}
				requests <- request
				_ = json.NewEncoder(conn).Encode(agentprotocol.Response{Version: agentprotocol.Version, RequestID: request.RequestID, OK: true, Payload: map[string]any{}})
			}(conn)
		}
	}()
	client := Client{Network: "tcp", Address: listener.Addr().String(), Timeout: 2 * time.Second}
	calls := []struct {
		name string
		run  func() error
		want float64
	}{
		{"issue", func() error {
			_, err := client.IssueCertificate(context.Background(), "req-1", "td-dev-a", 30)
			return err
		}, 30},
		{"renew", func() error {
			_, err := client.RenewCertificate(context.Background(), "req-1", "td-dev-a", 60)
			return err
		}, 60},
		{"rotate", func() error {
			_, err := client.RotateCertificate(context.Background(), "req-1", "td-dev-a", "td-dev-b", 90)
			return err
		}, 90},
	}
	for _, call := range calls {
		if err := call.run(); err != nil {
			t.Fatalf("%s call failed: %v", call.name, err)
		}
		request := <-requests
		var payload map[string]any
		if err := json.Unmarshal(request.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if got, ok := payload["days"].(float64); !ok || got != call.want {
			t.Fatalf("%s payload has wrong days: %s", call.name, request.Payload)
		}
	}
}
