#!/bin/sh
# TunnelDeck openvpn container entrypoint.
# Ensures the tunnel-specific MASQUERADE rule for the VPN subnet exists in the
# container network namespace, then starts OpenVPN. The rule is scoped to
# 10.8.0.0/24 and commented "tunneldeck" so it never touches other chains.
set -eu

VPN_SUBNET="${TUNNELDECK_VPN_SUBNET:-10.8.0.0/24}"

# 钩子 spool 目录：以 root 预创建并放开权限，openvpn 以 nobody 运行需要可写
HOOK_SPOOL="${TUNNELDECK_HOOK_SPOOL:-/run/tunneldeck/hooks}"
mkdir -p "$HOOK_SPOOL" 2>/dev/null || true
chmod 1777 "$HOOK_SPOOL" 2>/dev/null || true

if command -v iptables >/dev/null 2>&1; then
    if ! iptables -t nat -S POSTROUTING 2>/dev/null | grep -q -- "--comment tunneldeck"; then
        iptables -t nat -A POSTROUTING -s "${VPN_SUBNET}" -j MASQUERADE -m comment --comment tunneldeck \
            && echo "entrypoint: added MASQUERADE for ${VPN_SUBNET}" \
            || echo "entrypoint: WARNING failed to add MASQUERADE for ${VPN_SUBNET}" >&2
    fi
fi

exec openvpn --config /etc/openvpn/server.conf "$@"
