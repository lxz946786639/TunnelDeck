#!/bin/sh
# TunnelDeck client-disconnect hook.
# Appends one JSON line per disconnection to the shared hook spool.
set -eu

SPOOL_DIR="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
# Never fall back to a private /tmp spool that the agent cannot consume. A
# failed event write must be visible instead of looking like a successful hook.
if ! mkdir -p "$SPOOL_DIR" 2>/dev/null || [ ! -d "$SPOOL_DIR" ] || [ ! -w "$SPOOL_DIR" ]; then
  echo "client-disconnect: hook spool is unavailable" >&2
  exit 1
fi

json_escape() {
  # Keep the hook JSON valid on Alpine/BusyBox sed as well as GNU sed.
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

as_integer() {
  case "$1" in
    ''|*[!0-9]*) printf '0' ;;
    *) printf '%s' "$1" ;;
  esac
}

COMMON_NAME="${common_name:-}"
UNIX_TIME="$(as_integer "${time_created:-$(date +%s)}")"
DISCONNECT_TIME="$(as_integer "${time_duration:-0}")"
REASON="${reason:-}"
BYTES_RECEIVED="$(as_integer "${bytes_received:-0}")"
BYTES_SENT="$(as_integer "${bytes_sent:-0}")"
COMMON_NAME_JSON="$(json_escape "$COMMON_NAME")"
REASON_JSON="$(json_escape "$REASON")"

if printf '{"event":"disconnected","common_name":"%s","unix_time":%s,"duration":%s,"reason":"%s","bytes_received":%s,"bytes_sent":%s,"recorded_at":%s}\n' \
    "$COMMON_NAME_JSON" "$UNIX_TIME" "$DISCONNECT_TIME" "$REASON_JSON" "$BYTES_RECEIVED" "$BYTES_SENT" "$(date +%s)" \
    >> "$SPOOL_DIR/events.jsonl" 2>/dev/null; then
  chmod 666 "$SPOOL_DIR/events.jsonl" 2>/dev/null || true
else
  echo "client-disconnect: failed to record hook event" >&2
  exit 1
fi

exit 0
