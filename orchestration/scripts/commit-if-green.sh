#!/usr/bin/env bash
# commit-if-green.sh <projekt> <repo> <dir> "<message>"
# Orchestrator's own commits: only when the gate ends with ALL-OK and no orchestration files leak.
# The gate runs through the caching wrapper (gate-run.sh), so an unchanged tree is not gated twice.
# On an integration worktree GATE=defer commits without the gate and lists the commit in
# runs/<projekt>.unverified, like integrate.sh; gate-int.sh verifies the wave.
set -uo pipefail
. "$(dirname "$0")/_common.sh" "$1"
. "$TOOLS/scripts/_chaos.sh"
REPO=$2; D=$3; MSG=$4
cd "$D" || exit 2
# Keep Git changes and changes to the unverified ledger in the same critical section.
chaos_acquire_lock "$RUNS/.locks/integration" || exit 3
ensure_exclude "$D"
if git status --porcelain | grep -qE '(^|[ /])\.(task|opencode)/'; then
  echo "REFUSED: .task/ or .opencode/ would be committed"; exit 4
fi
if [ "${GATE:-now}" = defer ]; then
  git add -A && git commit -qm "$MSG" || exit 1
  git log --oneline -1
  echo "$D $(git rev-parse HEAD)" >> "$UNVERIFIED" || exit 1
  echo "GATE DEFERRED: run gate-int.sh before any push"; exit 0
fi
# A task worktree already has the wrapper and its spec; elsewhere install a temporary one.
TMP=""
[ -f .task/gate.env ] || { [ -d .task ] && { echo "REFUSED: .task/ without gate.env (old worktree): relaunch a round first"; exit 4; }; TMP=1; install_gate "$D" "$REPO" own; }
OUT=$(GATE_ACTOR=accept timeout "$TEST_TIMEOUT" bash .task/test.sh 2>&1); RC=$?; printf '%s\n' "$OUT" | tail -15
[ -n "$TMP" ] && rm -rf .task
[ "$RC" -eq 0 ] && gate_green "$OUT" || { echo "REFUSED: gate not green"; exit 1; }
git add -A && git commit -qm "$MSG" && git log --oneline -1
