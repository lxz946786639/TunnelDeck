#!/bin/sh
# TunnelDeck client-disconnect hook.
# Appends one JSON line per disconnection to the shared hook spool.
set -eu

SPOOL_DIR="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
# The shared volume root is created by the agent (root); the unprivileged
# OpenVPN user cannot create files inside it. Fall back to /tmp so the hook
# never fails the connection when the spool is not writable.
if ! mkdir -p "$SPOOL_DIR" 2>/dev/null || [ ! -w "$SPOOL_DIR" ]; then
  SPOOL_DIR=/tmp
fi

COMMON_NAME="${common_name:-}"
UNIX_TIME="${time_created:-$(date +%s)}"
DISCONNECT_TIME="${time_duration:-0}"
REASON="${reason:-}"
BYTES_RECEIVED="${bytes_received:-0}"
BYTES_SENT="${bytes_sent:-0}"

if printf '{"event":"disconnected","common_name":"%s","unix_time":%s,"duration":%s,"reason":"%s","bytes_received":%s,"bytes_sent":%s,"recorded_at":%s}\n' \
    "$COMMON_NAME" "$UNIX_TIME" "$DISCONNECT_TIME" "$REASON" "$BYTES_RECEIVED" "$BYTES_SENT" "$(date +%s)" \
    >> "$SPOOL_DIR/events.jsonl" 2>/dev/null; then
  chmod 666 "$SPOOL_DIR/events.jsonl" 2>/dev/null || true
fi

exit 0