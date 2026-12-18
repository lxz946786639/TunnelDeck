#!/bin/bash
# TunnelDeck 227 production E2E verification: login -> device -> issue -> poll -> profile download.
set -u
BASE=http://127.0.0.1:18084
JAR=/tmp/td-e2e-cookies.txt
rm -f "$JAR"

echo "== 1. login as admin =="
LOGIN=$(curl -s -c "$JAR" -H 'Content-Type: application/json' -d '{"username":"admin","password":"Td2026!Prod#227x"}' "$BASE/api/v1/auth/login")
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

echo "== 3. issue certificate (inherit defaults, full tunnel) =="
ISSUE=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -H "Idempotency-Key: e2e-issue-$(date +%s)" -d "{\"device_id\":\"$DEV_ID\",\"policy\":{\"mode\":\"full_tunnel\",\"inherited\":true}}" "$BASE/api/v1/certificates/issue")
echo "$ISSUE" | head -c 400; echo
OP_ID=$(echo "$ISSUE" | sed -n 's/.*"operation_id":"\([^"]*\)".*/\1/p' | head -1)
if [ -z "$OP_ID" ]; then echo "NO_OPERATION - abort"; exit 1; fi
echo "operation_id=$OP_ID"

echo "== 4. poll operation =="
for i in $(seq 1 30); do
  sleep 2
  OP=$(curl -s -H "Cookie: tunneldeck_session=$COOKIE" "$BASE/api/v1/operations/$OP_ID")
  STATE=$(echo "$OP" | sed -n 's/.*"state":"\([^"]*\)".*/\1/p' | head -1)
  echo "poll $i: state=$STATE"
  case "$STATE" in
    succeeded|failed|partially_failed|manual_recovery_required) break ;;
  esac
done
echo "$OP" | head -c 2000; echo

echo "== 5. device detail (config ready?) =="
curl -s -H "Cookie: tunneldeck_session=$COOKIE" "$BASE/api/v1/devices/$DEV_ID" | head -c 700; echo

echo "== 6. profile download =="
curl -s -X POST -H "Cookie: tunneldeck_session=$COOKIE" -H "X-CSRF-Token: $CSRF" -o /tmp/td-e2e-profile.ovpn -w 'http_code=%{http_code} size=%{size_download}\n' "$BASE/api/v1/devices/$DEV_ID/profile-download"
head -12 /tmp/td-e2e-profile.ovpn 2>/dev/null
echo "cert blocks: $(grep -c 'BEGIN CERTIFICATE' /tmp/td-e2e-profile.ovpn 2>/dev/null)"
echo "== done =="