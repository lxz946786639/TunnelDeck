#!/bin/sh
# TunnelDeck host network probe collector.
#
# Fixed, one-shot task: reads the host (network_mode: host) IPv4 routing
# table and resolver configuration, filters out the default route, VPN
# tunnel networks, link-local/APIPA and Docker-managed virtual bridges, then
# writes a JSON report into the shared /run/tunneldeck volume and exits.
#
# This script is executed by the pinned netprobe container created through
# the Docker Engine API. It accepts no arguments and reads no environment
# variables that influence behaviour. The only external input is the live
# server.conf.active on the shared volume, used to skip the current VPN
# subnet from discovery results.
set -eu

OUT_DIR="/run/tunneldeck"
OUT_FILE="$OUT_DIR/netprobe.response"
TMP_FILE="$OUT_FILE.tmp"
ROUTE_TMP="/tmp/netprobe.routes"
DNS_TMP="/tmp/netprobe.dns"

: > "$ROUTE_TMP"
: > "$DNS_TMP"

# --- current VPN subnet ------------------------------------------------------
# The host carries a route to the OpenVPN subnet (installed by natprobe when
# NAT is enabled); it must never surface as an importable "discovered" route.
# Resolve the live subnet from server.conf.active; fall back to the shipped
# template subnet when the active config is unavailable.
vpn_skip_subnets() {
  _conf="$OUT_DIR/server.conf.active"
  if [ -r "$_conf" ]; then
    _net=$(awk '$1 == "server" && NF >= 3 { print $2; exit }' "$_conf" 2>/dev/null)
    _mask=$(awk '$1 == "server" && NF >= 3 { print $3; exit }' "$_conf" 2>/dev/null)
    if [ -n "$_net" ] && [ -n "$_mask" ]; then
      case "$_mask" in
        255.255.0.0) _p=16 ;;
        255.255.252.0) _p=22 ;;
        255.255.254.0) _p=23 ;;
        255.255.255.0) _p=24 ;;
        255.255.255.128) _p=25 ;;
        255.255.255.192) _p=26 ;;
        255.255.255.224) _p=27 ;;
        255.255.255.240) _p=28 ;;
        255.255.255.248) _p=29 ;;
        255.255.255.252) _p=30 ;;
        *) _p="" ;;
      esac
      if [ -n "$_p" ]; then
        printf '%s\n' "$_net/$_p"
        return 0
      fi
    fi
  fi
  printf '%s\n' "10.9.8.0/24" "10.9.8.0/16"
}
VPN_SKIP_SUBNETS=$(vpn_skip_subnets)

# --- collect DNS servers from the resolver configuration -------------------
if [ -r /etc/resolv.conf ]; then
  awk '/^nameserver/ {print $2}' /etc/resolv.conf \
    | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' \
    | awk '!seen[$0]++' > "$DNS_TMP" || true
fi

# --- collect the host's primary IPv4 address --------------------------------
# `ip -4 route get 1.1.1.1` resolves the source address the host would use to
# reach off-box networks; this is the best heuristic for the address clients
# should use when the deployment is reachable directly. Empty when unavailable.
HOST_IP=$(ip -4 route get 1.1.1.1 2>/dev/null \
  | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i+1); exit}}')

# --- collect routes from the IPv4 main table --------------------------------
# Only kernel main-table routes are considered. `ip -4 route` lines look like:
#   default via 172.16.30.254 dev ens33
#   172.16.30.0/24 dev ens33 proto kernel scope link src 172.16.30.20
#   172.17.0.0/16 dev br-0f48c06df73a proto kernel scope link src 172.17.0.1
ip -4 route 2>/dev/null | while read -r line; do
  [ -z "$line" ] && continue

  # Extract the destination prefix (first field) and device (field after dev).
  dest=$(printf '%s\n' "$line" | awk '{print $1}')
  dev=$(printf '%s\n' "$line" | awk '{for (i=1; i<NF; i++) if ($i == "dev") {print $(i+1); exit}}')
  [ -z "$dest" ] && continue

  # Skip the default route.
  case "$dest" in
    default|0.0.0.0/0) continue ;;
  esac

  # Skip tunnel/VPN interfaces and VPN-style network ranges.
  case "$dev" in
    tun*|tap*|ppp*) continue ;;
  esac
  if printf '%s\n' "$VPN_SKIP_SUBNETS" | grep -qx -- "$dest"; then
    continue
  fi

  # Skip Docker-managed virtual bridges and their subnets.
  case "$dev" in
    docker0|br-*) continue ;;
  esac
  case "$dest" in
    172.17.0.0/16) continue ;;
    169.254.0.0/16) continue ;;
  esac

  # Skip link-local, multicast and broadcast reservations.
  case "$dest" in
    224.0.0.0/4|239.0.0.0/8|240.0.0.0/4|255.255.255.255/32) continue ;;
  esac

  # Keep only CIDR form.
  case "$dest" in
    */*) ;;
    *) continue ;;
  esac

  printf '%s\n' "$dest" >> "$ROUTE_TMP"
done

# --- assemble JSON report ----------------------------------------------------
ROUTES_JSON=""
ROUTE_COUNT=0
while read -r dest; do
  [ -z "$dest" ] && continue
  if [ "$ROUTE_COUNT" -gt 0 ]; then ROUTES_JSON="$ROUTES_JSON,"; fi
  ROUTES_JSON="$ROUTES_JSON\"$dest\""
  ROUTE_COUNT=$((ROUTE_COUNT + 1))
done < "$ROUTE_TMP"

DNS_JSON=""
DNS_COUNT=0
while read -r ns; do
  [ -z "$ns" ] && continue
  if [ "$DNS_COUNT" -gt 0 ]; then DNS_JSON="$DNS_JSON,"; fi
  DNS_JSON="$DNS_JSON\"$ns\""
  DNS_COUNT=$((DNS_COUNT + 1))
done < "$DNS_TMP"

COLLECTED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
SHA=$(sha256sum "$ROUTE_TMP" | awk '{print $1}')

mkdir -p "$OUT_DIR"
printf '{"routes":[%s],"dns":[%s],"host_ip":"%s","collected_at":"%s","host_routes_sha256":"%s"}\n' \
  "$ROUTES_JSON" "$DNS_JSON" "$HOST_IP" "$COLLECTED_AT" "$SHA" > "$TMP_FILE"
chmod 0666 "$TMP_FILE"
mv "$TMP_FILE" "$OUT_FILE"

printf 'netprobe: collected %s routes, %s dns servers, host_ip=%s\n' "$ROUTE_COUNT" "$DNS_COUNT" "$HOST_IP"
