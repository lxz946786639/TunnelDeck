package agentprotocol

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

const Version = 1

type Request struct {
	Version   int             `json:"version"`
	RequestID string          `json:"request_id"`
	Operation string          `json:"operation"`
	Deadline  time.Time       `json:"deadline"`
	Payload   json.RawMessage `json:"payload"`
}

type Response struct {
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Payload   any    `json:"payload,omitempty"`
}

type Handler interface {
	Handle(context.Context, Request) (any, error)
}

type Client struct {
	Network string
	Address string
	Timeout time.Duration
}

func (c Client) Call(ctx context.Context, requestID, operation string, payload any) (any, error) {
	if !allowed(operation) {
		return nil, errors.New("agent operation is not allowed")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(c.Timeout)
	}
	request := Request{Version: Version, RequestID: requestID, Operation: operation, Deadline: deadline, Payload: body}
	conn, err := (&net.Dialer{}).DialContext(ctx, c.Network, c.Address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	var response Response
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&response); err != nil {
		return nil, err
	}
	if response.Version != Version || response.RequestID != requestID {
		return nil, errors.New("invalid agent response")
	}
	if !response.OK {
		return nil, errors.New(response.Error)
	}
	return response.Payload, nil
}

func Serve(ctx context.Context, network, address string, handler Handler) error {
	listener, err := net.Listen(network, address)
	if err != nil {
		return err
	}
	defer listener.Close()
	go func() { <-ctx.Done(); _ = listener.Close() }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		go serveConn(ctx, conn, handler)
	}
}

func serveConn(parent context.Context, conn net.Conn, handler Handler) {
	defer conn.Close()
	decoder := json.NewDecoder(bufio.NewReader(conn))
	encoder := json.NewEncoder(conn)
	var request Request
	if err := decoder.Decode(&request); err != nil {
		return
	}
	response := Response{Version: Version, RequestID: request.RequestID}
	if request.Version != Version || !allowed(request.Operation) {
		response.Error = "unsupported agent request"
		_ = encoder.Encode(response)
		return
	}
	ctx := parent
	if !request.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(parent, request.Deadline)
		defer cancel()
	}
	payload, err := handler.Handle(ctx, request)
	if err != nil {
		response.Error = err.Error()
	} else {
		response.OK, response.Payload = true, payload
	}
	_ = encoder.Encode(response)
}

func allowed(operation string) bool {
	switch operation {
	case "ReadHealth", "ReadStatus", "ReadHookEvents", "ReadClientMaterial", "IssueCertificate", "RenewCertificate", "RotateCertificate", "RevokeCertificate", "GenerateAndPublishCRL", "WriteCcd", "ReadCcd", "DisconnectSession", "ApplyServerConfig", "ApplyNetworkConfig", "ReadRecentLogs", "RunPredefinedDiagnostic":
		return true
	default:
		return false
	}
}

func RequirePayload[T any](request Request) (T, error) {
	var value T
	if len(request.Payload) == 0 {
		return value, fmt.Errorf("missing payload")
	}
	if err := json.Unmarshal(request.Payload, &value); err != nil {
		return value, fmt.Errorf("invalid payload: %w", err)
	}
	return value, nil
}
