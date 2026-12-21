#!/bin/sh
# Regression guard for the host NAT/route applier (deploy/natprobe.sh).
#
# The script is executed by busybox sh inside a privileged, host-network
# collector. Two failure modes have bitten us before and must stay fixed:
#   1. CRLF line endings: a stray \r makes busybox sh try to run "" and exit
#      with code 127 ("not found"). The file must be LF-only.
#   2. The applier must install a host route to the VPN subnet so the host can
#      forward return traffic back to VPN clients (see natprobe.sh comments).
#
# Run:  sh deploy/natprobe_test.sh
set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$SCRIPT_DIR/natprobe.sh"

[ -f "$SCRIPT" ] || { echo "FAIL: $SCRIPT not found" >&2; exit 1; }

# 1. LF-only (no CR). busybox sh chokes on \r.
if grep -q $'\r' "$SCRIPT"; then
  echo "FAIL: $SCRIPT contains CR (CRLF); must be LF-only" >&2
  exit 1
fi
echo "OK: no CR characters"

# 2. Syntax check with the same shell family the collector uses.
if command -v sh >/dev/null 2>&1; then
  sh -n "$SCRIPT" || { echo "FAIL: syntax error in $SCRIPT" >&2; exit 1; }
  echo "OK: sh -n syntax check"
fi

# 3. The applier must define the host-route helpers (the root-cause fix).
for fn in ensure_host_route remove_host_route container_ip_of; do
  grep -q "^${fn}()" "$SCRIPT" || { echo "FAIL: missing function $fn" >&2; exit 1; }
done
echo "OK: host-route helpers present"

echo "PASS: natprobe.sh regression checks"
