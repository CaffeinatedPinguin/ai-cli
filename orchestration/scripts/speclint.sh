#!/usr/bin/env bash
# speclint.sh <spec-file> : catch a broken spec before a worker round is spent.
# Last line is always: SPECLINT: pass   or   SPECLINT: fail: <reasons>
set -uo pipefail
if [ $# -lt 1 ] || [ -z "${1:-}" ] || [ ! -f "$1" ]; then
  echo "usage: speclint.sh <spec-file>" >&2
  exit 2
fi
SPEC=$1
. "$(dirname "$0")/_spec.sh"

ALLOW=(); DENY=(); REASONS=()
mapfile -t ALLOW < <(spec_globs "$SPEC" "Pliki dozwolone")
mapfile -t DENY < <(spec_globs "$SPEC" "Pliki zakazane")

if [ ${#ALLOW[@]} = 0 ]; then
  echo "no allowlist: no globs parsed from '## Pliki dozwolone'"
  REASONS+=(no-allowlist)
fi
if ! grep -q '^## Pliki zakazane' "$SPEC"; then
  echo "no forbidden section: '## Pliki zakazane' missing"
  REASONS+=(no-forbidden)
fi

# The allow glob, taken literally, matched by the deny glob: the allowed path is forbidden.
for a in ${ALLOW[@]+"${ALLOW[@]}"}; do
  for d in ${DENY[@]+"${DENY[@]}"}; do
    if [[ $a == $d ]]; then
      echo "overlap: $a ~ $d"
      REASONS+=("overlap:$a~$d")
    fi
  done
done

if [ ${#REASONS[@]} = 0 ]; then
  echo "SPECLINT: pass"
  exit 0
fi
echo "SPECLINT: fail: ${REASONS[*]}"
exit 1
