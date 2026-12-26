#!/bin/sh
# TunnelDeck OpenVPN supervisor. It owns the OpenVPN process and reacts only to
# a fixed restart request created by the low-privilege agent. No caller-supplied
# command, path, PID or container identifier is accepted.
set -eu

VPN_SUBNET="${TUNNELDECK_VPN_SUBNET:-10.9.8.0/24}"
HOOK_SPOOL="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
CONTROL_DIR="${TUNNELDECK_CONTROL_DIR:-/run/tunneldeck}"
RESTART_REQUEST="$CONTROL_DIR/restart.request"
RESTART_ACK="$CONTROL_DIR/restart.ack"
REQUEST_POLL="${TUNNELDECK_RESTART_POLL:-1}"

mkdir -p "$HOOK_SPOOL" 2>/dev/null || true
chmod 1777 "$HOOK_SPOOL" 2>/dev/null || true
# OpenVPN drops privileges to nobody: the shared spool directory must stay
# writable by that user even when the agent created it as root.
chown -R 65534:65534 "$HOOK_SPOOL" 2>/dev/null || true
find "$HOOK_SPOOL" -type f -exec chmod 666 {} + 2>/dev/null || true
mkdir -p "$CONTROL_DIR" 2>/dev/null || true
# 0711: root/agent can manage the control directory, while the dropped-privilege
# OpenVPN hook user can traverse it to read its own 0600 secret file.
# Listing remains denied to other users.
chmod 711 "$CONTROL_DIR" 2>/dev/null || true

# The deployment template is read-only. The agent renders approved structured
# changes into this shared active file, and this supervisor is the only process
# that asks OpenVPN to consume it. Copy the template once on a fresh volume so
# a restart always has a concrete, inspectable configuration.
ACTIVE_CONFIG="$CONTROL_DIR/server.conf.active"
if [ ! -s "$ACTIVE_CONFIG" ]; then
    temporary="$ACTIVE_CONFIG.tmp"
    cp /etc/openvpn/server.conf "$temporary"
    chmod 0644 "$temporary"
    chown 999:999 "$temporary" 2>/dev/null || true
    mv -f "$temporary" "$ACTIVE_CONFIG"
fi

# OpenVPN ?????? root ??????0600????? nobody ?????
# ? agent?uid 999????????????????? other ???
# ?????????log-append ??????????????
OPENVPN_LOG_DIR="/var/log/openvpn"
mkdir -p "$OPENVPN_LOG_DIR" 2>/dev/null || true
for log in "$OPENVPN_LOG_DIR/openvpn.log" "$OPENVPN_LOG_DIR/openvpn-status.log"; do
    [ -f "$log" ] || touch "$log" 2>/dev/null || true
    chmod 666 "$log" 2>/dev/null || true
done

# tls-crypt ??????????????agent?? root????? PKI ?
# ?????????? .ovpn??????? other ???0644??
TLSCRUIT_KEY="/etc/openvpn/pki/tls-crypt.key"
if [ ! -f "$TLSCRUIT_KEY" ]; then
    mkdir -p /etc/openvpn/pki
    echo "entrypoint: generating tls-crypt key $TLSCRUIT_KEY"
    openvpn --genkey --secret "$TLSCRUIT_KEY"
fi
chmod 0644 "$TLSCRUIT_KEY" 2>/dev/null || true

# PKI ?????Easy-RSA 3.x ??????? 0600?owner=agent uid 999??
# ? OpenVPN ? user nobody ???????????????? OpenVPN ??
# ????? PKI ????? nobody ????????? 0644?????
# root ? nobody ?????nobody ???????? TLS ????
PKI_DIR="/etc/openvpn/pki"
for f in \
    "$PKI_DIR/ca.crt" \
    "$PKI_DIR/crl.pem" \
    "$PKI_DIR/issued/server.crt" \
    "$PKI_DIR/dh.pem"; do
    [ -f "$f" ] && chmod 0644 "$f" 2>/dev/null || true
done
if [ -f "$PKI_DIR/private/server.key" ]; then
    # OpenVPN's `group nogroup` is the effective group after privilege drop;
    # assign the shared key to that group explicitly instead of relying on
    # supplementary groups surviving OpenVPN's set-user/group transition.
    chown 999:65534 "$PKI_DIR/private/server.key"
    chmod 0640 "$PKI_DIR/private/server.key"
else
    echo "entrypoint: required server private key is missing" >&2
    exit 1
fi
# 0711 traversal policy for the PKI tree: the dropped-privilege OpenVPN user
# (nobody) must be able to traverse $PKI_DIR to stat/read the public files it
# needs at runtime - notably crl.pem, which OpenVPN re-stats before every TLS
# handshake to hot-reload revocations. Traversal is allowed, listing is not;
# only the owner (root / agent uid 999) can list or write.
chmod 0711 "$PKI_DIR" "$PKI_DIR/issued" "$PKI_DIR/private" 2>/dev/null || true

# OpenVPN may execute scripts with a restricted environment after dropping
# privileges. Publish the already-injected shared secret through the private
# control volume so the auth hook can read it without putting it in server.conf.
VPN_AUTH_SECRET_FILE="$CONTROL_DIR/vpn-auth-shared-secret"
if [ -n "${TUNNELDECK_VPN_AUTH_SHARED_SECRET:-}" ]; then
    printf '%s' "$TUNNELDECK_VPN_AUTH_SHARED_SECRET" > "$VPN_AUTH_SECRET_FILE"
    chown 65534:65534 "$VPN_AUTH_SECRET_FILE" 2>/dev/null || true
    chmod 0600 "$VPN_AUTH_SECRET_FILE"
fi

# --- container-side MASQUERADE ------------------------------------------------
# VPN clients exit through eth0; without SNAT to the bridge IP, LAN hosts have
# no route back to the tunnel subnet. The rule tracks the `server` subnet of
# the ACTIVE configuration, so a subnet change applied through the console is
# picked up on the next controlled restart without touching compose env.
mask_to_prefix() {
    case "$1" in
        255.255.0.0) echo 16 ;;
        255.255.252.0) echo 22 ;;
        255.255.254.0) echo 23 ;;
        255.255.255.0) echo 24 ;;
        255.255.255.128) echo 25 ;;
        255.255.255.192) echo 26 ;;
        255.255.255.224) echo 27 ;;
        255.255.255.240) echo 28 ;;
        255.255.255.248) echo 29 ;;
        255.255.255.252) echo 30 ;;
        *) echo "" ;;
    esac
}

active_vpn_cidr() {
    _net=$(awk '$1 == "server" && NF >= 3 { print $2; exit }' "$ACTIVE_CONFIG" 2>/dev/null)
    _mask=$(awk '$1 == "server" && NF >= 3 { print $3; exit }' "$ACTIVE_CONFIG" 2>/dev/null)
    if [ -n "$_net" ] && [ -n "$_mask" ]; then
        _prefix=$(mask_to_prefix "$_mask")
        if [ -n "$_prefix" ]; then
            printf '%s/%s\n' "$_net" "$_prefix"
            return 0
        fi
    fi
    printf '%s\n' "$VPN_SUBNET"
}

sync_container_nat() {
    command -v iptables >/dev/null 2>&1 || return 0
    _cidr=$(active_vpn_cidr)
    # Remove any previously installed tunneldeck rule: the subnet may have
    # changed since the last restart. Rule specs come from our own iptables
    # -S output; the comment token is fixed and contains no spaces.
    while :; do
        _line=$(iptables -t nat -S POSTROUTING 2>/dev/null | grep -F -- '--comment tunneldeck' | head -n 1)
        [ -n "$_line" ] || break
        _spec=${_line#'-A POSTROUTING '}
        # shellcheck disable=SC2086
        iptables -t nat -D POSTROUTING $_spec >/dev/null 2>&1 || break
    done
    if iptables -t nat -A POSTROUTING -s "$_cidr" -j MASQUERADE -m comment --comment tunneldeck; then
        echo "entrypoint: MASQUERADE for $_cidr"
    else
        echo "entrypoint: WARNING failed to add MASQUERADE for $_cidr" >&2
    fi
}

while :; do
    rm -f "$RESTART_ACK" 2>/dev/null || true
    sync_container_nat
    set +e
    openvpn --config "$ACTIVE_CONFIG" "$@" &
    openvpn_pid=$!
    # Publish the OpenVPN PID on the shared control volume so the low-privilege
    # agent can report the server process id (and derive uptime from this file
    # mtime, which is refreshed on every controlled restart). The agent only
    # ever reads this fixed file; no command, path or PID is accepted from it.
    printf '%s\n' "$openvpn_pid" > "$CONTROL_DIR/openvpn.pid" 2>/dev/null || true
    # The helper validates the fixed PID file, sends SIGTERM to the managed
    # OpenVPN child, and then exits. The shell observes that exit and starts
    # OpenVPN again from the active configuration.
    /usr/local/bin/tunneldeck-openvpn-restart &
    helper_pid=$!
    wait "$openvpn_pid"
    openvpn_status=$?
    set -e

    # The helper exits only after it has acknowledged a request. Any other
    # OpenVPN exit is surfaced and Docker's restart policy handles the container.
    if [ -f "$RESTART_ACK" ]; then
        echo "entrypoint: OpenVPN exited for controlled restart (status=$openvpn_status)"
        rm -f "$RESTART_REQUEST" "$RESTART_ACK" 2>/dev/null || true
        wait "$helper_pid" 2>/dev/null || true
        continue
    fi

    kill "$helper_pid" 2>/dev/null || true
    wait "$helper_pid" 2>/dev/null || true
    exit "$openvpn_status"
done

