// Package hostguard runs the privileged host-route guardian for TunnelDeck.
//
// The agent container itself runs unprivileged (uid 999) with a normal bridge
// network so Docker embedded DNS works and the agent socket is owned by the
// agent user. Two duties still need host-level privileges:
//
//  1. repairing the host route for the OpenVPN subnet when the openvpn
//     container is recreated and Docker reassigns its bridge IP (see
//     internal/hostroute), and
//  2. keeping the shared control volume (/run/tunneldeck) writable by the
//     unprivileged agent user: this container runs as root and periodically
//     chowns the volume back, so a root-started process can never leave the
//     agent socket unreadable for the API.
//
// The container runs in the host network namespace with CAP_NET_ADMIN and a
// read-only Docker Engine API socket mount, mirroring the one-shot natprobe
// collector pattern (deploy/natprobe.sh).
package hostguard

import (
	"context"
	"os"
	"time"
)

// ControlDir is the shared control volume both the agent and this guardian
// write to.
const ControlDir = "/run/tunneldeck"

// Chowner fixes ownership of the shared control volume. Injected in tests.
type Chowner func(dir string, uid, gid int) error

// DefaultChown chowns a directory (not recursively) to uid:gid.
func DefaultChown(dir string, uid, gid int) error {
	return os.Chown(dir, uid, gid)
}

// Run loops forever (until ctx is cancelled), fixing control-volume ownership
// every interval and delegating route reconciliation to reconcile.
func Run(ctx context.Context, interval time.Duration, uid, gid int, chown Chowner, reconcile func(context.Context) error) error {
	if chown == nil {
		chown = os.Chown
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		// The volume may not be mounted yet at startup; failures here are
		// non-fatal and retried on the next tick.
		_ = chown(ControlDir, uid, gid)
		if reconcile != nil {
			_ = reconcile(ctx)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
