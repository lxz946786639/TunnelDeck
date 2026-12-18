#!/bin/bash
# TunnelDeck 227 production E2E verification: login -> device -> issue -> poll -> profile download.
# Fails loudly on any broken assertion so CI and manual runs never report false success.
set -eu
BASE=http://127.0.0.1:18084
JAR=/tmp/td-e2e-cookies.txt
PROFILE=/tmp/td-e2e-profile.ovpn
FAILURES=0
rm -f "$JAR" "$PROFILE"

fail() {
  echo "ASSERTION FAILED: $*"
  FAILURES=$((FAILURES + 1))
}

# Password resolution:
#   1. TUNNELDECK_E2E_PASSWORD (explicit override)
#   2. The current production admin password. The bootstrap password in .env
#      is only valid until the first admin password reset; on 227 the admin
#      password was rotated on 2026-12-18 via user.password_reset, so the
#      bootstrap value no longer works. Update this line (and .env) after any
#      future rotation.
E2E_PASSWORD="${TUNNELDECK_E2E_PASSWORD:-Td2026!Prod#227x}"

echo "== 1. login as admin =="
LOGIN=$(curl -s -c "$JAR" -H 'Content-Type: application/json' -d '{"username":"admin","password":"'"$E2E_PASSWORD"'"}' "$BASE/api/v1/auth/login")
echo "$LOGIN" | head -c 300; echo
CSRF=$(echo "$LOGIN" | sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
if [ -z "$CSRF" ]; then echo "NO_CSRF - abort"; exit 1; fi
COOKIE=$(awk '/tunneldeck_session/{print $NF}' "$JAR")
if [ -z "$COOKIE" ]; then echo "NO_COOKIE - abort"; exit 1; fi
echo "cookie len=${#COOKIE} csrf=${CSRF:0:12}..."

echo "== 2. create device =="
DEV=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{"name":"e2e-test-01","platform":"other","note":"e2e verification"}' "$BASE/api/v1/devices")
echo "$DEV" | head -c 400; echo
DEV_ID=$(echo "$DEV" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -1)
if [ -z "$DEV_ID" ]; then echo "NO_DEVICE_ID - abort"; exit 1; fi
echo "device_id=$DEV_ID"

echo "== 3. issue certificate (unique idempotency key per run) =="
ISSUE_KEY="e2e-issue-$(date +%s)-$$"
ISSUE=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -H "Idempotency-Key: $ISSUE_KEY" -d "{\"device_id\":\"$DEV_ID\",\"policy\":{\"mode\":\"full_tunnel\",\"inherited\":true}}" "$BASE/api/v1/certificates/issue")
echo "$ISSUE" | head -c 400; echo
OP_ID=$(echo "$ISSUE" | sed -n 's/.*"operation_id":"\([^"]*\)".*/\1/p' | head -1)
if [ -z "$OP_ID" ]; then echo "NO_OPERATION - abort"; exit 1; fi
echo "operation_id=$OP_ID idempotency_key=$ISSUE_KEY"
OP_TARGET=$(echo "$ISSUE" | sed -n 's/.*"operation":{"id":"[^"]*","type":"[^"]*","target_type":"[^"]*","target_id":"\([^"]*\)".*/\1/p' | head -1)
if [ -z "$OP_TARGET" ]; then
  OP_TARGET=$(echo "$ISSUE" | tr -d '\n' | sed -n 's/.*"target_id":"\([^"]*\)".*/\1/p')
fi
if [ "$OP_TARGET" != "$DEV_ID" ]; then
  echo "TARGET_MISMATCH operation target=$OP_TARGET device=$DEV_ID (stale idempotency replay?)"
  exit 1
fi
echo "operation target matches device"

echo "== 4. poll operation =="
OP=""
for i in $(seq 1 60); do
  sleep 2
  OP=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" "$BASE/api/v1/operations/$OP_ID")
  STATE=$(echo "$OP" | sed -n 's/.*"state":"\([^"]*\)".*/\1/p' | head -1)
  echo "poll $i: state=$STATE"
  case "$STATE" in
    succeeded|failed|partially_failed|manual_recovery_required) break ;;
  esac
done
echo "$OP" | head -c 2000; echo
if [ "${STATE:-}" != "succeeded" ]; then fail "operation did not succeed (state=${STATE:-unknown})"; fi

echo "== 5. device detail (config ready?) =="
DETAIL=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" "$BASE/api/v1/devices/$DEV_ID")
echo "$DETAIL" | head -c 700; echo
CONFIG_READY=$(echo "$DETAIL" | sed -n 's/.*"config_ready":\([a-z]*\).*/\1/p' | head -1)
CURRENT_CN=$(echo "$DETAIL" | sed -n 's/.*"current_cn":"\([^"]*\)".*/\1/p' | head -1)
if [ "$CONFIG_READY" != "true" ]; then fail "device config_ready != true"; fi
if [ -z "$CURRENT_CN" ]; then fail "device current_cn is empty"; fi

echo "== 6. profile download =="
HTTP_CODE=$(curl -s -X POST -H "Cookie: tunneldeck_session=$COOKIE" -H "X-CSRF-Token: $CSRF" -o "$PROFILE" -w '%{http_code}' "$BASE/api/v1/devices/$DEV_ID/profile-download")
SIZE=$(stat -c %s "$PROFILE" 2>/dev/null || echo 0)
CERT_BLOCKS=$(grep -c 'BEGIN CERTIFICATE' "$PROFILE" 2>/dev/null || true)
echo "http_code=$HTTP_CODE size=$SIZE cert_blocks=$CERT_BLOCKS"
if [ "$HTTP_CODE" != "200" ]; then fail "profile download HTTP $HTTP_CODE"; fi
if [ "$SIZE" = "0" ]; then fail "profile download is empty"; fi
if [ "$CERT_BLOCKS" -lt 1 ]; then fail "profile contains no certificate blocks"; fi

echo "== done =="
if [ "$FAILURES" -gt 0 ]; then
  echo "E2E RESULT: FAILED ($FAILURES assertion failure(s))"
  exit 1
fi
echo "E2E RESULT: PASSED"