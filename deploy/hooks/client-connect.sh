#!/bin/sh
# TunnelDeck client-connect hook.
# Appends one JSON line per connection to the shared hook spool. The agent
# consumes the file atomically via ReadHookEvents; never write to stdout with
# data the server would interpret as a push reply.
set -eu

SPOOL_DIR="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
# Event delivery is part of the connection contract. Do not fall back to a
# private /tmp spool that the agent cannot consume: reject the connection so a
# broken shared volume is visible and repairable.
if ! mkdir -p "$SPOOL_DIR" 2>/dev/null || [ ! -d "$SPOOL_DIR" ] || [ ! -w "$SPOOL_DIR" ]; then
  echo "client-connect: hook spool is unavailable" >&2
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

# OpenVPN exports these for client-connect scripts.
COMMON_NAME="${common_name:-}"
UNIX_TIME="$(as_integer "${time_created:-$(date +%s)}")"
BYTES_RECEIVED="$(as_integer "${bytes_received:-0}")"
BYTES_SENT="$(as_integer "${bytes_sent:-0}")"
REAL_ADDRESS="${ifconfig_pool_remote_ip:-}"
COMMON_NAME_JSON="$(json_escape "$COMMON_NAME")"
REAL_ADDRESS_JSON="$(json_escape "$REAL_ADDRESS")"

if printf '{"event":"connected","common_name":"%s","unix_time":%s,"bytes_received":%s,"bytes_sent":%s,"remote_ip":"%s","recorded_at":%s}\n' \
    "$COMMON_NAME_JSON" "$UNIX_TIME" "$BYTES_RECEIVED" "$BYTES_SENT" "$REAL_ADDRESS_JSON" "$(date +%s)" \
    >> "$SPOOL_DIR/events.jsonl" 2>/dev/null; then
  chmod 666 "$SPOOL_DIR/events.jsonl" 2>/dev/null || true
else
  echo "client-connect: failed to record hook event" >&2
  exit 1
fi

exit 0
