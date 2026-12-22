package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ClientEndpoint is the deployment-wide server address embedded in generated
// .ovpn profiles (the "remote" line). It is a single-row table maintained by
// administrators through the client endpoint API; every profile download reads
// the current row, so a change takes effect for all subsequent downloads.
type ClientEndpoint struct {
	RemoteHost string    `json:"remote_host"`
	RemotePort int       `json:"remote_port"`
	UpdatedAt  time.Time `json:"updated_at"`
}

var ErrClientEndpointUnconfigured = errors.New("client endpoint is not configured")

// GetClientEndpoint returns the explicitly configured deployment endpoint.
// New installations start unconfigured and must choose their own address.
func (s *Store) GetClientEndpoint(ctx context.Context) (ClientEndpoint, error) {
	var endpoint ClientEndpoint
	err := s.DB.QueryRowContext(ctx, `
		SELECT remote_host, remote_port, updated_at FROM client_endpoints WHERE id = TRUE`).
		Scan(&endpoint.RemoteHost, &endpoint.RemotePort, &endpoint.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ClientEndpoint{}, ErrClientEndpointUnconfigured
	}
	if err != nil {
		return ClientEndpoint{}, err
	}
	return endpoint, nil
}

// UpsertClientEndpoint writes the client endpoint row and refreshes updated_at.
func (s *Store) UpsertClientEndpoint(ctx context.Context, host string, port int) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO client_endpoints(id, remote_host, remote_port, updated_at)
		VALUES (TRUE, $1, $2, now())
		ON CONFLICT (id) DO UPDATE
		SET remote_host = EXCLUDED.remote_host,
		    remote_port = EXCLUDED.remote_port,
		    updated_at = now()`, host, port)
	return err
}
