#!/bin/sh
# TunnelDeck client-connect hook.
# Appends one JSON line per connection to the shared hook spool. The agent
# consumes the file atomically via ReadHookEvents; never write to stdout with
# data the server would interpret as a push reply.
set -eu

SPOOL_DIR="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
# The shared volume root is created by the agent (root); the unprivileged
# OpenVPN user cannot create files inside it. Fall back to /tmp so the hook
# never fails the connection when the spool is not writable.
if ! mkdir -p "$SPOOL_DIR" 2>/dev/null || [ ! -w "$SPOOL_DIR" ]; then
  SPOOL_DIR=/tmp
fi

# OpenVPN exports these for client-connect scripts.
COMMON_NAME="${common_name:-}"
UNIX_TIME="${time_created:-$(date +%s)}"
BYTES_RECEIVED="${bytes_received:-0}"
BYTES_SENT="${bytes_sent:-0}"
REAL_ADDRESS="${ifconfig_pool_remote_ip:-}"

if printf '{"event":"connected","common_name":"%s","unix_time":%s,"bytes_received":%s,"bytes_sent":%s,"remote_ip":"%s","recorded_at":%s}\n' \
    "$COMMON_NAME" "$UNIX_TIME" "$BYTES_RECEIVED" "$BYTES_SENT" "$REAL_ADDRESS" "$(date +%s)" \
    >> "$SPOOL_DIR/events.jsonl" 2>/dev/null; then
  chmod 666 "$SPOOL_DIR/events.jsonl" 2>/dev/null || true
fi

exit 0