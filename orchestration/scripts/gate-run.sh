#!/usr/bin/env bash
# gate-run.sh: installed as <worktree>/.task/test.sh by install_gate (_common.sh). Do not edit the copy.
# Usage: timeout <TEST_TIMEOUT> bash .task/test.sh [fast]
# Runs the project gate .task/gate.sh with GATE_MODE=full|fast. A green run is remembered under a key
# made of the working tree content (tracked + untracked, ignored files excluded), the gate files and the
# mode, so the same code is never gated twice: filter.sh, integrate.sh, gate-int.sh and
# commit-if-green.sh reuse the worker's last green run on an identical tree. Red runs are not cached.
# GATE_FRESH=1 forces a run. Every run appends one line to gates.jsonl.
set -uo pipefail
T=$(cd "$(dirname "$0")" && pwd); W=$(dirname "$T")
# shellcheck disable=SC1091
[ -f "$T/gate.env" ] && . "$T/gate.env"
MODE=full; [ "${1:-}" = fast ] && MODE=fast
[ -f "$T/gate.sh" ] || { echo "GATE-FAIL: missing .task/gate.sh"; exit 1; }

gate_key() {
  local idx tree
  idx=$(mktemp) || return 1; rm -f "$idx"
  # Start from the real index so unchanged files are not hashed again; never touch the real index.
  cp "$(git -C "$W" rev-parse --path-format=absolute --git-path index)" "$idx" 2>/dev/null \
    || GIT_INDEX_FILE=$idx git -C "$W" read-tree HEAD
  tree=$(GIT_INDEX_FILE=$idx git -C "$W" add -A >/dev/null 2>&1 && GIT_INDEX_FILE=$idx git -C "$W" write-tree)
  rm -f "$idx"
  [ -n "$tree" ] || return 1
  {
    echo "gate-v4 $MODE ${GATE_PROJECT:-} ${GATE_CONTEXT:-} ${GATES:-}"
    cat "$T/test.sh" || return 1
    cat "$T/gate.sh" "$T/spec.md" 2>/dev/null
    # Files the gate sources from the project (dispatchers, shared cores). Logs and notes do not count.
    if [ -n "${GATE_DEPS_PATHS:-}" ]; then
      mapfile -t gate_deps <<< "$GATE_DEPS_PATHS"
    else
      read -r -a gate_deps <<< "${GATE_DEPS:-}"
    fi
    for d in "${gate_deps[@]}"; do
      [ -e "$d" ] && find "$d" -type f \( -name '*.sh' -o -name '*.cjs' -o -name '*.mjs' -o -name '*.js' -o -name '*.env' \) -print0
    done | sort -z | xargs -0 -r sha256sum
  } | sha256sum | cut -c1-32 | sed "s/^/$tree-/"
}

log_run() {  # log_run <rc> <seconds> <cached>
  [ -n "${GATE_LOG:-}" ] || return 0
  printf '{"ts":"%s","project":"%s","name":"%s","mode":"%s","key":"%s","rc":%s,"duration_s":%s,"cached":%s}\n' \
    "$(date -Iseconds)" "${GATE_PROJECT:-}" "${GATE_NAME:-}" "$MODE" "${KEY:-}" "$1" "$2" "$3" >> "$GATE_LOG"
}

KEY=$(gate_key) || KEY=""
OK=${GATE_CACHE:-}/$KEY.ok
if [ -n "$KEY" ] && [ -n "${GATE_CACHE:-}" ] && [ -z "${GATE_FRESH:-}" ] && [ -f "$OK" ]; then
  echo "GATE: cached $MODE run $KEY from $(date -r "$OK" -Iseconds) (same tree and gate; GATE_FRESH=1 reruns)"
  cat "$OK"
  log_run 0 0 true
  exit 0
fi

# The worker may run the full gate at most twice per round. Acceptance gates (filter.sh, gate-int.sh,
# integrate.sh, commit-if-green.sh) set GATE_ACTOR=accept and are not limited. chaos round launch resets the counter.
if [ "$MODE" = full ] && [ "${GATE_ACTOR:-worker}" = worker ]; then
  CNT="$T/full.count"
  n=$(cat "$CNT" 2>/dev/null || echo 0); n=${n:-0}; n=$((n + 1))
  if [ "$n" -gt 2 ]; then
    echo "GATE: full limit 2 reached in this round; use .task/test.sh fast and finish the report"
    exit 4
  fi
  printf '%s\n' "$n" > "$CNT"
fi

OUT=$(mktemp) || exit 1; start=$(date +%s)
GATE_MODE=$MODE bash "$T/gate.sh" 2>&1 | tee "$OUT"; RC=${PIPESTATUS[0]}
dur=$(( $(date +%s) - start ))
if [ "$RC" -eq 0 ] && [ -n "$KEY" ]; then
  after=$(gate_key) || after=""
  if [ -z "$after" ]; then echo "GATE-FAIL: cannot verify inputs"; RC=1
  elif [ "${KEY%%-*}" != "${after%%-*}" ]; then echo "GATE-FAIL: worktree changed during test"; RC=1
  elif [ "$after" != "$KEY" ]; then echo "GATE-FAIL: gate, spec or dependencies changed during test"; RC=1
  fi
fi
if [ "$RC" -eq 0 ] && tail -1 "$OUT" | tr -d '\r' | grep -qx 'ALL-OK'; then
  if [ -n "$KEY" ] && [ -n "${GATE_CACHE:-}" ]; then
    if mkdir -p "$GATE_CACHE" && tmp=$(mktemp "$OK.XXXXXX"); then
      tail -25 "$OUT" > "$tmp" && mv -f "$tmp" "$OK" || rm -f "$tmp"
    fi
  fi
else
  [ "$RC" = 0 ] && RC=1
fi
rm -f "$OUT"
log_run "$RC" "$dur" false
exit "$RC"
