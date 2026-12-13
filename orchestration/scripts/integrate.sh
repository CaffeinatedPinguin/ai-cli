#!/usr/bin/env bash
# COMMIT_MSG="type(scope): what changed and why" integrate.sh <projekt> <task> <repo> <int-worktree> [model]
# Squash-merges task/<task> into the integration worktree as ONE commit with a descriptive message
# (the task's wip commits never reach the integration branch or the PR). Conflicts go to a worker;
# conflicts in secret files stop the script: the orchestrator resolves those alone. Integrate a task
# once, after its last round.
# Gate: by default the commit is made WITHOUT the gate and listed in runs/<projekt>.unverified; run
# gate-int.sh once after the wave (and before any push). GATE=now runs the full gate here and commits
# only on ALL-OK (use it for a lone risky task, e.g. a contract change).
set -uo pipefail
. "$(dirname "$0")/_common.sh" "$1"
. "$TOOLS/scripts/_chaos.sh"
TASK=$2; REPO=$3; INT=$4; MODEL=${5:-$MODEL_DEFAULT}
[ -n "${COMMIT_MSG:-}" ] || { echo "set COMMIT_MSG to a conventional, descriptive commit message (no 'merge task/...')"; exit 2; }
case "$COMMIT_MSG" in wip*|*"merge task/"*) echo "COMMIT_MSG must describe the change, not the process"; exit 2;; esac
cd "$INT" || exit 2
# Keep Git changes and changes to the unverified ledger in the same critical section.
chaos_acquire_lock "$RUNS/.locks/integration" || exit 3
[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "integration worktree not clean"; exit 2; }
ensure_exclude "$INT"
W=$ROOT/ai/agents/opencode/worker.md
EXTRA=$ROOT/ai-cli/agents/opencode/worker-extra.md
[ -f "$W" ] || { echo "missing shared worker profile $W" >&2; exit 3; }
[ -f "$EXTRA" ] || { echo "missing ai-cli worker addition $EXTRA" >&2; exit 3; }

git merge --squash "task/$TASK" >/dev/null 2>&1; MERGE_RC=$?
CONF=$(git diff --name-only --diff-filter=U)
if [ "$MERGE_RC" -ne 0 ] && [ -z "$CONF" ]; then echo "MERGE FAILED: task/$TASK"; exit 1; fi
if [ -n "$CONF" ]; then
  echo "== conflicts"; printf '%s\n' "$CONF" | sed 's/^/  /'
  if printf '%s\n' "$CONF" | grep -qE '(^|/)secrets/|\.sops\.|\.env$|\.env\.'; then
    echo "SECRET CONFLICT: resolve it yourself"; exit 5
  fi
  mkdir -p .task .opencode/agents
  { cat "$W" && printf '\n\n' && cat "$EXTRA"; } > .opencode/agents/worker.md || exit 3
  install_gate "$INT" "$REPO" "merge-$TASK"
  cp "$(latest_spec "$TASK")" ".task/spec-$TASK.md"
  {
    echo "# merge task/$TASK"
    echo "## Cel"
    echo "Rozwiąż markery konfliktów w plikach poniżej tak, by zachować intencję obu stron."
    echo "Intencja wchodzącej strony: .task/spec-$TASK.md. Druga strona: wcześniej scalone zadania (git log)."
    echo "## Pliki dozwolone (globy)"
    printf '%s\n' "$CONF" | sed 's/^/- /'
    echo "## Kryteria akceptacji"
    echo "- [ ] brak markerów konfliktów; \`timeout $TEST_TIMEOUT bash .task/test.sh fast\` kończy się ALL-OK (pełna bramka idzie po fali)"
  } > .task/spec.md
  state_begin "merge-$TASK"
  env -C "$INT" PWD="$INT" timeout 3600 opencode run --standalone --agent worker -m "$MODEL#$VARIANT" --format json \
    --title "merge-$TASK" "Przeczytaj .task/spec.md i wykonaj zadanie. Zapisz .task/report.md." \
    < /dev/null > "$RUNS/merge-$TASK.jsonl" 2> "$RUNS/merge-$TASK.stderr"
  state_end $?
  [ -f .task/report.md ] && head -15 .task/report.md
  rm -rf .task .opencode
  # shellcheck disable=SC2086
  if grep -lE '^(<<<<<<<|>>>>>>>)' $CONF 2>/dev/null; then echo "MARKERS LEFT"; exit 6; fi
fi

if [ "${GATE:-defer}" = now ]; then
  install_gate "$INT" "$REPO" int
  OUT=$(GATE_ACTOR=accept timeout "$TEST_TIMEOUT" bash .task/test.sh 2>&1); RC=$?; printf '%s\n' "$OUT" | tail -15
  rm -rf .task
  [ "$RC" -eq 0 ] && gate_green "$OUT" || { echo "GATE RED: merge left uncommitted for review"; exit 1; }
  git add -A && git commit -qm "$COMMIT_MSG" || exit 1
  git log --oneline -1
  clear_unverified "$INT" || exit 1
else
  git add -A && git commit -qm "$COMMIT_MSG" || exit 1
  git log --oneline -1
  echo "$INT $(git rev-parse HEAD)" >> "$UNVERIFIED" || exit 1
  echo "GATE DEFERRED: $(grep -c "^$INT " "$UNVERIFIED") unverified commit(s) on $INT; run gate-int.sh after the wave, before any push"
fi
