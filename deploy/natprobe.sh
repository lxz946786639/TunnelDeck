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
# input. Recognised keys: chain, enable, source, forward, old_source (optional,
# a stale previous VPN subnet whose host route gets removed), dest (repeatable).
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
OLD_SOURCE=""
FORWARD=""
DESTS=""
if [ -r "$REQ_FILE" ]; then
  while IFS='=' read -r key value; do
    [ -z "$key" ] && continue
    case "$key" in
      chain)   CHAIN="$value" ;;
      enable)  ENABLE="$value" ;;
      source)  SOURCE="$value" ;;
      old_source) OLD_SOURCE="$value" ;;
      forward) FORWARD="$value" ;;
      dest)    DESTS="$DESTS $value" ;;
    esac
  done < "$REQ_FILE"
fi

# remove_old_source drops the host route of a previous VPN subnet after a
# subnet migration, so the old prefix never blackholes traffic that now
# belongs to the real network owning it. It also removes the old subnet's
# POSTROUTING jump rule so stale rules do not accumulate across migrations
# (remove_jump only handles the current source). No-op when unset or
# identical to the current source.
remove_old_source() {
  [ -n "$OLD_SOURCE" ] || return 0
  [ "$OLD_SOURCE" != "$SOURCE" ] || return 0
  while $IPT -t nat -D POSTROUTING -s "$OLD_SOURCE" -j "$CHAIN" 2>/dev/null; do
    :
  done
  remove_host_route "$OLD_SOURCE"
}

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

# --- host route helpers -------------------------------------------------------
# The OpenVPN server runs in a bridge-network container: its tun0 (the VPN
# subnet, e.g. 10.9.8.0/24) lives INSIDE the container's network namespace.
# The host has no tun0 and, by default, no route to the VPN subnet. When a
# client packet (src=10.8.0.x) is forwarded out of the container's eth0 onto
# the host bridge, the host cannot route the return path back to 10.8.0.x and
# strict rp_filter drops it, so the client never gets a reply.
#
# Fix: install a host route for the VPN subnet pointing at the openvpn
# container's bridge IP, so the host knows where to send packets destined for
# VPN clients. The route is only installed while NAT is enabled (the split
# tunnel relies on this host-side forwarding path).

# container_ip_of prints the IPv4 address of the named container. The openvpn
# container is attached to exactly one bridge network, so its first network
# entry is the right one; empty output when the container is unavailable.
container_ip_of() {
  docker inspect "$1" --format '{{range $k, $v := .NetworkSettings.Networks}}{{$v.IPAddress}}{{end}}' 2>/dev/null || true
}

# host_route_present returns 0 when a main-table route to $1 exists.
host_route_present() {
  ip route show 2>/dev/null | grep -qE "^$1( |$)"
}

# ensure_host_route installs (or refreshes) the main-table route for the VPN
# subnet. Preferred form is "via <container-ip>" (explicit next hop); when the
# container IP cannot be resolved we fall back to a plain on-link route via the
# bridge device, which the kernel resolves through ARP on the bridge.
ensure_host_route() {
  _subnet="$1"
  _container="$2"
  _network="$3"
  _ip=""
  if command -v docker >/dev/null 2>&1; then
    _ip="$(container_ip_of "$_container")"
  fi
  if [ -n "$_ip" ]; then
    if host_route_present "$_subnet"; then
      _cur="$(ip route show 2>/dev/null | grep -E "^$_subnet( |$)" | head -1)"
      case "$_cur" in
        *"via $_ip"*) : ;;
        *) ip route replace "$_subnet" via "$_ip" 2>/dev/null && echo "natprobe: refreshed host route $_subnet via $_ip" ;;
      esac
    else
      ip route add "$_subnet" via "$_ip" 2>/dev/null && echo "natprobe: added host route $_subnet via $_ip" || echo "natprobe: WARNING failed to add host route $_subnet via $_ip" >&2
    fi
  else
    # Fallback: on-link route via the bridge device. The kernel ARP-resolves
    # the container IP on the bridge; works while the container IP stays in the
    # bridge subnet (the normal case for a fixed compose network).
    _bridge="$(docker_bridge_of "$_network" 2>/dev/null || true)"
    [ -z "$_bridge" ] && _bridge="$(ip -o link show type bridge 2>/dev/null | awk '{print $2}' | tr -d ':' | grep -E '^br-' | head -1)"
    [ -z "$_bridge" ] && { echo "natprobe: cannot resolve bridge device for $_network" >&2; return 0; }
    if host_route_present "$_subnet"; then
      _cur="$(ip route show 2>/dev/null | grep -E "^$_subnet( |$)" | head -1)"
      case "$_cur" in
        *"dev $_bridge"*) : ;;
        *) ip route replace "$_subnet" dev "$_bridge" 2>/dev/null && echo "natprobe: refreshed host route $_subnet dev $_bridge" ;;
      esac
    else
      ip route add "$_subnet" dev "$_bridge" 2>/dev/null && echo "natprobe: added host route $_subnet dev $_bridge" || echo "natprobe: WARNING failed to add host route $_subnet dev $_bridge" >&2
    fi
  fi
}

# docker_bridge_of prints the bridge device name backing a docker network.
docker_bridge_of() {
  docker network inspect "$1" --format '{{.Id}}' 2>/dev/null | head -c 12 | sed 's/^/br-/' || true
}

# remove_host_route deletes the main-table route for the VPN subnet (best effort).
remove_host_route() {
  _subnet="$1"
  host_route_present "$_subnet" && ip route del "$_subnet" 2>/dev/null && echo "natprobe: removed host route $_subnet" || true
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
  # Host-side route to the VPN subnet so the host can forward return traffic
  # back to VPN clients (see host route helpers above). Tunable for tests.
  VPN_ROUTE_CONTAINER="${TUNNELDECK_VPN_ROUTE_CONTAINER:-tunneldeck-openvpn}"
  VPN_ROUTE_NETWORK="${TUNNELDECK_VPN_ROUTE_NETWORK:-tunneldeck_default}"
  ensure_host_route "$SOURCE" "$VPN_ROUTE_CONTAINER" "$VPN_ROUTE_NETWORK"
  remove_old_source
else
  # Disable: remove the jump and tear the chain down entirely.
  remove_jump
  if chain_exists; then
    $IPT -t nat -F "$CHAIN"
    $IPT -t nat -X "$CHAIN"
  fi
  # Remove the host route too; the VPN subnet is unreachable without NAT.
  remove_host_route "$SOURCE"
  remove_old_source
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
