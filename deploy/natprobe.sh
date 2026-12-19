#!/bin/sh
# TunnelDeck host NAT probe / applier (one-shot, created on demand by the API
# through the Docker Engine API; never started by `docker compose up`).
#
# Two fixed modes, selected by the single positional argument $1:
#
#   probe  Read-only. Reports whether the TunnelDeck nat chain exists and the
#          host ip_forward sysctl value. Writes /run/tunneldeck/natprobe.response.
#
#   apply  Idempotently manages the host iptables nat table to match the
#          pre-validated request in /run/tunneldeck/natprobe.request, then
#          writes the resulting state to /run/tunneldeck/natprobe.response.
#
# The request file is a simple line-oriented key=value document written by the
# API after validating every field; this script never interprets arbitrary
# input. Recognised keys: chain, enable, source, forward, dest (repeatable).
#
# Runs in the host network namespace with privileged caps so iptables changes
# affect the host. Only the fixed chain jump + per-destination MASQUERADE rules
# are ever touched; the chain name itself is the TunnelDeck marker.
set -eu

MODE="${1:-probe}"
OUT_DIR="/run/tunneldeck"
REQ_FILE="$OUT_DIR/natprobe.request"
OUT_FILE="$OUT_DIR/natprobe.response"
TMP_FILE="$OUT_FILE.tmp"
FORWARD_PROC="/proc/sys/net/ipv4/ip_forward"

# --- pick an iptables backend that can talk to this host kernel --------------
# The host's running NAT rules live in the table its own iptables binary writes
# to. On CentOS 7 that is the LEGACY (v1.4) table (/proc/net/ip_tables_names
# exists); alpine's default `iptables` is the nf_tables backend, which writes
# to a DIFFERENT, invisible-to-the-host table. So: when the host exposes legacy
# tables, we must use iptables-legacy; otherwise fall back to plain iptables.
if [ -r /proc/net/ip_tables_names ] && command -v iptables-legacy >/dev/null 2>&1; then
  IPT="iptables-legacy"
elif command -v iptables-legacy >/dev/null 2>&1; then
  IPT="iptables-legacy"
elif command -v iptables >/dev/null 2>&1; then
  IPT="iptables"
else
  echo "natprobe: no iptables binary available" >&2
  exit 1
fi

# --- load request (only present for apply, optional chain hint for probe) ----
CHAIN="TunnelDeck"
ENABLE=""
SOURCE=""
FORWARD=""
DESTS=""
if [ -r "$REQ_FILE" ]; then
  while IFS='=' read -r key value; do
    [ -z "$key" ] && continue
    case "$key" in
      chain)   CHAIN="$value" ;;
      enable)  ENABLE="$value" ;;
      source)  SOURCE="$value" ;;
      forward) FORWARD="$value" ;;
      dest)    DESTS="$DESTS $value" ;;
    esac
  done < "$REQ_FILE"
fi

# --- helpers -----------------------------------------------------------------
chain_exists() {
  $IPT -t nat -n -L "$CHAIN" >/dev/null 2>&1
}

forward_value() {
  if [ -r "$FORWARD_PROC" ]; then
    cat "$FORWARD_PROC" 2>/dev/null | tr -d '[:space:]'
  else
    echo ""
  fi
}

remove_jump() {
  # Delete every POSTROUTING jump to our chain; loop until none remain so the
  # operation is idempotent even if duplicates exist.
  [ -z "$SOURCE" ] && return 0
  while $IPT -t nat -D POSTROUTING -s "$SOURCE" -j "$CHAIN" 2>/dev/null; do
    :
  done
}

add_jump() {
  $IPT -t nat -A POSTROUTING -s "$SOURCE" -j "$CHAIN"
}

# --- probe mode --------------------------------------------------------------
if [ "$MODE" = "probe" ]; then
  EXISTS=false
  if chain_exists; then
    EXISTS=true
  fi
  FWD="false"
  if [ "$(forward_value)" = "1" ]; then
    FWD="true"
  fi
  COLLECTED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  mkdir -p "$OUT_DIR"
  printf '{"chain":"%s","exists":%s,"forward_enabled":%s,"collected_at":"%s"}\n' \
    "$CHAIN" "$EXISTS" "$FWD" "$COLLECTED_AT" > "$TMP_FILE"
  chmod 0666 "$TMP_FILE"
  mv "$TMP_FILE" "$OUT_FILE"
  echo "natprobe: chain=$CHAIN exists=$EXISTS forward=$FWD"
  exit 0
fi

# --- apply mode --------------------------------------------------------------
if [ "$MODE" != "apply" ]; then
  echo "natprobe: unknown mode '$MODE'" >&2
  exit 2
fi
if [ -z "$ENABLE" ] || [ -z "$SOURCE" ]; then
  echo "natprobe: apply request missing enable/source" >&2
  exit 2
fi

if [ "$ENABLE" = "true" ]; then
  # Create the chain if missing, then rebuild its contents from scratch so the
  # result always matches the request (idempotent).
  if ! chain_exists; then
    $IPT -t nat -N "$CHAIN"
  fi
  $IPT -t nat -F "$CHAIN"
  if [ -z "$(echo "$DESTS" | tr -d '[:space:]')" ]; then
    # No destinations: catch-all MASQUERADE for full-tunnel setups.
    $IPT -t nat -A "$CHAIN" -j MASQUERADE
  else
    for dest in $DESTS; do
      $IPT -t nat -A "$CHAIN" -d "$dest" -j MASQUERADE
    done
  fi
  # Re-point the jump at the freshly built chain.
  remove_jump
  add_jump
else
  # Disable: remove the jump and tear the chain down entirely.
  remove_jump
  if chain_exists; then
    $IPT -t nat -F "$CHAIN"
    $IPT -t nat -X "$CHAIN"
  fi
fi

# Kernel forwarding: only ever enable it, never disable (disabling could break
# unrelated host networking). forward=false is a no-op here.
if [ "$FORWARD" = "true" ]; then
  if [ -w "$FORWARD_PROC" ]; then
    echo 1 > "$FORWARD_PROC" 2>/dev/null || true
  fi
fi

# --- report resulting state --------------------------------------------------
EXISTS=false
if chain_exists; then
  EXISTS=true
fi
FWD="false"
if [ "$(forward_value)" = "1" ]; then
  FWD="true"
fi
COLLECTED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
mkdir -p "$OUT_DIR"
printf '{"chain":"%s","exists":%s,"forward_enabled":%s,"collected_at":"%s"}\n' \
  "$CHAIN" "$EXISTS" "$FWD" "$COLLECTED_AT" > "$TMP_FILE"
chmod 0666 "$TMP_FILE"
mv "$TMP_FILE" "$OUT_FILE"
echo "natprobe: apply enable=$ENABLE chain=$CHAIN exists=$EXISTS forward=$FWD"
