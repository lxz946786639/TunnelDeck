#!/bin/sh
# TunnelDeck OpenVPN auth-user-pass-verify script.
#
# Verifies the second factor (username/password) against the TunnelDeck API.
# The client certificate remains mandatory and is verified by OpenVPN itself;
# this script only checks the credential bound to that certificate's CN.
#
# Input file format (via-file): line 1 username, line 2 password.
# The password is never logged or echoed. Exit 0 = allow, nonzero = reject.
set -eu

API_URL="${TUNNELDECK_VPN_AUTH_URL:-http://tunneldeck-api:18084/api/v1/openvpn/auth}"
SHARED_SECRET="${TUNNELDECK_VPN_AUTH_SHARED_SECRET:-}"
SHARED_SECRET_FILE="${TUNNELDECK_VPN_AUTH_SHARED_SECRET_FILE:-/run/tunneldeck/vpn-auth-shared-secret}"

# OpenVPN's script executor does not reliably preserve container environment
# variables after switching to the configured nobody:nogroup user. The entrypoint
# writes the injected secret into a root-owned 0600 file inside the private
# control volume, which this script reads as its fallback.
if [ -z "$SHARED_SECRET" ] && [ -r "$SHARED_SECRET_FILE" ]; then
    SHARED_SECRET="$(cat "$SHARED_SECRET_FILE")"
fi

if [ -z "$SHARED_SECRET" ]; then
    echo "auth-user-pass-verify: shared secret not configured" >&2
    exit 1
fi

AUTH_FILE="${1:-}"
if [ -z "$AUTH_FILE" ] || [ ! -f "$AUTH_FILE" ]; then
    echo "auth-user-pass-verify: missing input file" >&2
    exit 1
fi

USERNAME="$(sed -n '1p' "$AUTH_FILE" | tr -d '\r')"
PASSWORD="$(sed -n '2p' "$AUTH_FILE" | tr -d '\r')"

if [ -z "$USERNAME" ] || [ -z "$PASSWORD" ]; then
    echo "auth-user-pass-verify: empty username or password" >&2
    exit 1
fi

CN="${common_name:-}"
if [ -z "$CN" ]; then
    echo "auth-user-pass-verify: certificate CN unavailable" >&2
    exit 1
fi

# Escape JSON special characters so arbitrary passwords cannot break the
# request payload. The generated passwords are alphanumeric, but admins may
# set values through other paths.
json_escape() {
    printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}
USERNAME_JSON="$(json_escape "$USERNAME")"
PASSWORD_JSON="$(json_escape "$PASSWORD")"
CN_JSON="$(json_escape "$CN")"

# Call the restricted internal endpoint. The password travels only over this
# request; nothing is written to stdout or log files.
RESPONSE="$(curl -sS -m 10 -X POST "$API_URL" \
    -H "Content-Type: application/json" \
    -H "X-TunnelDeck-VPN-Auth: $SHARED_SECRET" \
    -d "{\"username\":\"$USERNAME_JSON\",\"password\":\"$PASSWORD_JSON\",\"common_name\":\"$CN_JSON\"}" 2>/dev/null)" || {
    echo "auth-user-pass-verify: API unreachable" >&2
    exit 1
}

ALLOWED="$(printf '%s' "$RESPONSE" | sed -n 's/.*"allowed":\s*\(true\|false\).*/\1/p')"
if [ "$ALLOWED" = "true" ]; then
    exit 0
fi

REASON="$(printf '%s' "$RESPONSE" | sed -n 's/.*"reason":"\([^"]*\)".*/\1/p')"
echo "auth-user-pass-verify: rejected (${REASON:-unknown})" >&2
exit 1