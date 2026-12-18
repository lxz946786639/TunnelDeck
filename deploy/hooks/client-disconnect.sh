#!/bin/sh
# TunnelDeck client-disconnect hook.
# Appends one JSON line per disconnection to the shared hook spool.
set -eu

SPOOL_DIR="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
mkdir -p "$SPOOL_DIR"

COMMON_NAME="${common_name:-}"
UNIX_TIME="${time_created:-}"
DISCONNECT_TIME="${time_duration:-}"
REASON="${reason:-}"
BYTES_RECEIVED="${bytes_received:-0}"
BYTES_SENT="${bytes_sent:-0}"

printf '{"event":"disconnected","common_name":"%s","unix_time":%s,"duration":%s,"reason":"%s","bytes_received":%s,"bytes_sent":%s,"recorded_at":%s}\n' \
    "$COMMON_NAME" "$UNIX_TIME" "$DISCONNECT_TIME" "$REASON" "$BYTES_RECEIVED" "$BYTES_SENT" "$(date +%s)" \
    >> "$SPOOL_DIR/events.jsonl"

exit 0