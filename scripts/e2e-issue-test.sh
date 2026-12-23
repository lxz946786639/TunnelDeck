#!/usr/bin/env bash
# Staging E2E: admin login -> issue certificate -> wait -> download profile.
# Credentials and the one-time CAPTCHA must be provided by the operator; this
# script deliberately contains no account secret or production-specific route.
set -euo pipefail
set +x

: "${TUNNELDECK_E2E_BASE_URL:?set TUNNELDECK_E2E_BASE_URL (for example http://127.0.0.1:18084)}"
: "${TUNNELDECK_E2E_USERNAME:?set TUNNELDECK_E2E_USERNAME}"
: "${TUNNELDECK_E2E_PASSWORD:?set TUNNELDECK_E2E_PASSWORD}"
: "${TUNNELDECK_E2E_CAPTCHA_ID:?fetch a fresh /api/v1/auth/captcha and set its captcha_id}"
: "${TUNNELDECK_E2E_CAPTCHA_TEXT:?enter the answer for the supplied captcha_id}"

for tool in curl jq; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 2; }
done

BASE="${TUNNELDECK_E2E_BASE_URL%/}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT
JAR="$TMP_DIR/cookies.txt"
PROFILE="$TMP_DIR/profile.ovpn"

echo "== admin login =="
jq -cn '{username:env.TUNNELDECK_E2E_USERNAME,password:env.TUNNELDECK_E2E_PASSWORD,captcha_id:env.TUNNELDECK_E2E_CAPTCHA_ID,captcha_text:env.TUNNELDECK_E2E_CAPTCHA_TEXT}' > "$TMP_DIR/login-request.json"
LOGIN_CODE=$(curl -sS -o "$TMP_DIR/login.json" -w '%{http_code}' \
  -c "$JAR" -H 'Content-Type: application/json' \
  --data-binary "@$TMP_DIR/login-request.json" \
  "$BASE/api/v1/auth/login")
if [ "$LOGIN_CODE" != 200 ]; then
  echo "login failed (HTTP $LOGIN_CODE); refresh the CAPTCHA and check the supplied test account" >&2
  exit 1
fi
CSRF=$(jq -er '.csrf_token' "$TMP_DIR/login.json")
COOKIE=$(awk '$6 == "tunneldeck_session" {print $7}' "$JAR")
if [ -z "$COOKIE" ]; then echo "login response did not set the session cookie" >&2; exit 1; fi

echo "== enqueue certificate issuance =="
RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"
ISSUE_CODE=$(curl -sS -o "$TMP_DIR/issue.json" -w '%{http_code}' \
  -b "$JAR" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
  -H "Idempotency-Key: staging-e2e-$RUN_ID" \
  -d "$(jq -cn --arg name "staging-e2e-$RUN_ID" \
    '{name:$name,platform:"other",device_description:"automated staging E2E",validity_days:30,vpn_credential_mode:"auto",policy:{mode:"full_tunnel",inherited:true}}')" \
  "$BASE/api/v1/certificates/issue")
if [ "$ISSUE_CODE" != 202 ]; then
  jq -c '.error // .' "$TMP_DIR/issue.json" >&2 || true
  echo "certificate issuance was not accepted (HTTP $ISSUE_CODE)" >&2
  exit 1
fi
OP_ID=$(jq -er '.operation_id' "$TMP_DIR/issue.json")
CERT_ID=$(jq -er '.certificate_id' "$TMP_DIR/issue.json")

echo "== wait for issuance =="
STATE=""
for _ in $(seq 1 90); do
  CODE=$(curl -sS -o "$TMP_DIR/operation.json" -w '%{http_code}' -b "$JAR" \
    "$BASE/api/v1/operations/$OP_ID")
  if [ "$CODE" != 200 ]; then echo "operation poll failed (HTTP $CODE)" >&2; exit 1; fi
  STATE=$(jq -r '.operation.state // .state // empty' "$TMP_DIR/operation.json")
  case "$STATE" in
    succeeded|failed|partially_failed|manual_recovery_required|rolled_back) break ;;
  esac
  sleep 2
done
if [ "$STATE" != succeeded ]; then
  echo "certificate issuance finished in state: ${STATE:-unknown}" >&2
  jq -c '.operation.error_message // .error_message // empty' "$TMP_DIR/operation.json" >&2 || true
  exit 1
fi

echo "== download generated profile =="
PROFILE_CODE=$(curl -sS -X POST -b "$JAR" -H "X-CSRF-Token: $CSRF" \
  -o "$PROFILE" -w '%{http_code}' "$BASE/api/v1/certificates/$CERT_ID/profile-download")
if [ "$PROFILE_CODE" != 200 ] || [ ! -s "$PROFILE" ]; then
  echo "profile download failed (HTTP $PROFILE_CODE)" >&2
  exit 1
fi
CERT_BLOCKS=$(grep -c 'BEGIN CERTIFICATE' "$PROFILE" || true)
if [ "$CERT_BLOCKS" -lt 1 ]; then echo "downloaded profile contains no certificate" >&2; exit 1; fi
echo "E2E RESULT: PASSED (operation=$OP_ID, profile_bytes=$(wc -c < "$PROFILE" | tr -d ' '), certificate_blocks=$CERT_BLOCKS)"
