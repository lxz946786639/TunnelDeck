#!/bin/sh
# TunnelDeck OpenVPN supervisor. It owns the OpenVPN process and reacts only to
# a fixed restart request created by the low-privilege agent. No caller-supplied
# command, path, PID or container identifier is accepted.
set -eu

VPN_SUBNET="${TUNNELDECK_VPN_SUBNET:-10.8.0.0/24}"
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

# OpenVPN 日志：进程以 root 启动时创建（0600），降权后 nobody 追加写入；
# 但 agent（uid 999）只读挂载同一卷读取日志，必须保证 other 可读。
# 预创建并放宽权限，log-append 追加已有文件不会重置权限位。
OPENVPN_LOG_DIR="/var/log/openvpn"
mkdir -p "$OPENVPN_LOG_DIR" 2>/dev/null || true
for log in "$OPENVPN_LOG_DIR/openvpn.log" "$OPENVPN_LOG_DIR/openvpn-status.log"; do
    [ -f "$log" ] || touch "$log" 2>/dev/null || true
    chmod 666 "$log" 2>/dev/null || true
done

# tls-crypt 静态密钥：首次启动自动生成。agent（非 root）挂载同一 PKI 卷
# 读取该文件嵌入客户端 .ovpn，因此必须保证 other 可读（0644）。
TLSCRUIT_KEY="/etc/openvpn/pki/tls-crypt.key"
if [ ! -f "$TLSCRUIT_KEY" ]; then
    mkdir -p /etc/openvpn/pki
    echo "entrypoint: generating tls-crypt key $TLSCRUIT_KEY"
    openvpn --genkey --secret "$TLSCRUIT_KEY"
fi
chmod 0644 "$TLSCRUIT_KEY" 2>/dev/null || true

# OpenVPN may execute scripts with a restricted environment after dropping
# privileges. Publish the already-injected shared secret through the private
# control volume so the auth hook can read it without putting it in server.conf.
VPN_AUTH_SECRET_FILE="$CONTROL_DIR/vpn-auth-shared-secret"
if [ -n "${TUNNELDECK_VPN_AUTH_SHARED_SECRET:-}" ]; then
    printf '%s' "$TUNNELDECK_VPN_AUTH_SHARED_SECRET" > "$VPN_AUTH_SECRET_FILE"
    chown 65534:65534 "$VPN_AUTH_SECRET_FILE" 2>/dev/null || true
    chmod 0600 "$VPN_AUTH_SECRET_FILE"
fi

if command -v iptables >/dev/null 2>&1; then
    if ! iptables -t nat -S POSTROUTING 2>/dev/null | grep -q -- "--comment tunneldeck"; then
        iptables -t nat -A POSTROUTING -s "$VPN_SUBNET" -j MASQUERADE -m comment --comment tunneldeck \
            && echo "entrypoint: added MASQUERADE for $VPN_SUBNET" \
            || echo "entrypoint: WARNING failed to add MASQUERADE for $VPN_SUBNET" >&2
    fi
fi

while :; do
    rm -f "$RESTART_ACK" 2>/dev/null || true
    # The small helper owns acknowledgement and consumes the fixed request file.
    # The entrypoint itself never interprets a command or path from that file.
    /usr/local/bin/tunneldeck-openvpn-restart &
    helper_pid=$!

    set +e
    openvpn --config /etc/openvpn/server.conf "$@" &
    openvpn_pid=$!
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
