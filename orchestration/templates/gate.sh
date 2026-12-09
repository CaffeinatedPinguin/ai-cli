#!/usr/bin/env bash
# Copy to specs/<project>/common/test-<repo>.sh and insert the project's checks.
# The gate wrapper sets GATE_MODE=fast for worker iterations and full for acceptance.
set -euo pipefail
cd "$(dirname "$0")/.."
case "${GATE_MODE:-full}" in
  fast)
    echo "GATE-FAIL: configure the project's fast checks"
    exit 1
    ;;
  full)
    echo "GATE-FAIL: configure the project's full checks"
    exit 1
    ;;
  *) echo "GATE-FAIL: unsupported gate mode" >&2; exit 2 ;;
esac
# Keep ALL-OK as the last line after every configured check passes.
echo ALL-OK
