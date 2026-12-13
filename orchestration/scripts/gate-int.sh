#!/usr/bin/env bash
# gate-int.sh <projekt> <repo> <int-worktree>
# The one full gate of a wave: runs the project gate on the integration worktree's HEAD through the
# caching wrapper (a repeat on the same HEAD is instant). Green clears that worktree's entries in
# runs/<projekt>.unverified. Push only after "INT-GATE: green" for the current HEAD.
# Last line: INT-GATE: green <sha>   or   INT-GATE: red <sha> (exit 1)
set -uo pipefail
. "$(dirname "$0")/_common.sh" "$1"
. "$TOOLS/scripts/_chaos.sh"
REPO=$2; INT=$3
cd "$INT" || exit 2
# Keep Git changes and changes to the unverified ledger in the same critical section.
chaos_acquire_lock "$RUNS/.locks/integration" || exit 3
require_clean_tree
[ -d .task ] && { echo ".task/ exists in $INT: remove it (integration worktrees carry no task files)"; exit 2; }
ensure_exclude "$INT"
HEAD_SHA=$(git rev-parse --verify HEAD) || exit 2
install_gate "$INT" "$REPO" int
OUT=$(GATE_ACTOR=accept timeout "$TEST_TIMEOUT" bash .task/test.sh 2>&1); RC=$?
remove_gate
printf '%s\n' "$OUT" | tail -25
[ $RC = 124 ] && echo "TIMEOUT after ${TEST_TIMEOUT}s"
if [ "$RC" -eq 0 ] && gate_green "$OUT"; then
  [ "$(git rev-parse --verify HEAD)" = "$HEAD_SHA" ] || { echo "INT-GATE: red $HEAD_SHA (HEAD changed)"; exit 1; }
  require_clean_tree
  clear_unverified "$INT" || exit 1
  echo "INT-GATE: green $HEAD_SHA"
else
  echo "== unverified commits on $INT (one of them broke the gate)"
  [ -f "$UNVERIFIED" ] && grep -F "$INT " "$UNVERIFIED" | while read -r _ sha; do git log --oneline -1 "$sha"; done
  echo "INT-GATE: red $HEAD_SHA"; exit 1
fi
