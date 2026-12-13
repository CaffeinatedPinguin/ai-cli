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
require_clean_tree
for path in .task .opencode; do
  if [ -e "$path" ] || [ -L "$path" ]; then echo "inspect existing $path before integration"; exit 2; fi
done
ensure_exclude "$INT"
W=$ROOT/ai/agents/opencode/worker.md
EXTRA=$ROOT/ai-cli/agents/opencode/worker-extra.md
[ -f "$W" ] || { echo "missing shared worker profile $W" >&2; exit 3; }
[ -f "$EXTRA" ] || { echo "missing ai-cli worker addition $EXTRA" >&2; exit 3; }

target=$(git rev-parse --verify "refs/heads/task/$TASK^{commit}") || exit 1
stem=$(latest_round "$TASK")
if [ "$stem" != "$TASK.r0" ]; then
  read -r phase _ _ owner < "$RUNS/$stem.state" || exit 1
  [[ $phase == done && $owner == "$PROJECT" ]] || { echo "round not finalized for this project"; exit 1; }
  approved=$("${CHAOS_BIN:-chaos}" internal-approved "$PROJECT" "$REPO" "$stem") || exit 1
  [ "$target" = "$approved" ] || { echo "task branch differs from reviewed commit"; exit 1; }
fi
git merge --squash "$target" >/dev/null 2>&1; MERGE_RC=$?
paths=$(mktemp) || exit 1
trap 'rm -f "$paths"; chaos_release_lock' EXIT
git diff --name-only --diff-filter=U -z > "$paths" || exit 1
mapfile -d '' -t conflicts < "$paths"
if [ "$MERGE_RC" -ne 0 ] && [ "${#conflicts[@]}" -eq 0 ]; then echo "MERGE FAILED: task/$TASK"; exit 1; fi
if [ "${#conflicts[@]}" -gt 0 ]; then
  printf 'conflict: %q\n' "${conflicts[@]}"
  for file in "${conflicts[@]}"; do
    case "$file" in
      secrets/*|*/secrets/*|*.sops.*|*.env|*.env.*) echo "SECRET CONFLICT: resolve it yourself"; exit 5;;
    esac
    [ -f "$file" ] && [ ! -L "$file" ] && grep -q '^<<<<<<<' -- "$file" || { echo "manual resolution required"; exit 6; }
  done
  index_before=$(git ls-files --stage -z | sha256sum) || exit 1
  mkdir .opencode .opencode/agents || exit 3
  { cat "$W" && printf '\n\n' && cat "$EXTRA"; } | sed "s/timeout 900 bash/timeout $TEST_TIMEOUT bash/g" > .opencode/agents/worker.md || exit 3
  install_gate "$INT" "$REPO" "merge-$TASK"
  spec="$ROOT/_wt/$REPO-$TASK/.task/spec.md"
  [ -f "$RUNS/$stem.state" ] || spec=$(latest_spec "$TASK")
  cp "$spec" ".task/spec-$TASK.md" || exit 3
  {
    echo "# merge task/$TASK"
    echo "## Cel"
    echo "Rozwiąż markery konfliktów w plikach poniżej tak, by zachować intencję obu stron."
    echo "Intencja wchodzącej strony: .task/spec-$TASK.md. Druga strona: wcześniej scalone zadania (git log)."
    echo "## Pliki dozwolone (globy)"
    printf -- '- %s\n' "${conflicts[@]}"
    echo "## Kryteria akceptacji"
    echo "- [ ] brak markerów konfliktów; \`timeout $TEST_TIMEOUT bash .task/test.sh fast\` kończy się ALL-OK (pełna bramka idzie po fali)"
  } > .task/spec.md || exit 3
  state_begin "merge-$TASK" || exit 3
  env -C "$INT" PWD="$INT" timeout 3600 "${OPENCODE_BIN:-opencode}" run --standalone --agent worker -m "$MODEL#$VARIANT" --format json \
    --title "merge-$TASK" "Przeczytaj .task/spec.md i wykonaj zadanie. Zapisz .task/report.md." \
    < /dev/null > "$RUNS/merge-$TASK.jsonl" 2> "$RUNS/merge-$TASK.stderr"
  worker_rc=$?
  state_end "$worker_rc" || exit 3
  [ "$worker_rc" -eq 0 ] || { echo "conflict worker failed ($worker_rc); inspect worktree"; exit 6; }
  [ -f .task/report.md ] && [ ! -L .task/report.md ] && [ -s .task/report.md ] || { echo "missing conflict report"; exit 6; }
  head -15 .task/report.md
  index_after=$(git ls-files --stage -z | sha256sum) || exit 1
  [ "$index_before" = "$index_after" ] || { echo "worker changed index"; exit 6; }
  for file in "${conflicts[@]}"; do
    [ -f "$file" ] && [ ! -L "$file" ] || exit 6
    grep -E '^(<<<<<<<|=======|>>>>>>>)' -- "$file" >/dev/null
    [ "$?" -eq 1 ] || { echo "unresolved conflict or read error"; exit 6; }
  done
  rm -f -- .opencode/agents/worker.md .task/spec.md ".task/spec-$TASK.md" .task/report.md .task/full.count || exit 2
  rmdir .opencode/agents .opencode || exit 2
  remove_gate
  git --literal-pathspecs add -- "${conflicts[@]}" || exit 6
fi

check_merge() {
  git diff --quiet -- || { echo "unexpected unstaged changes"; exit 6; }
  local extra
  extra=$(git ls-files --others --exclude-standard) || exit 6
  [ -z "$extra" ] || { echo "unexpected untracked files"; exit 6; }
}
check_merge
tree=$(git write-tree) || exit 6
if [ "${GATE:-defer}" = now ]; then
  install_gate "$INT" "$REPO" int
  OUT=$(GATE_ACTOR=accept timeout "$TEST_TIMEOUT" bash .task/test.sh 2>&1); RC=$?; printf '%s\n' "$OUT" | tail -15
  remove_gate
  [ "$RC" -eq 0 ] && gate_green "$OUT" || { echo "GATE RED: merge left uncommitted for review"; exit 1; }
  check_merge
  [ "$(git write-tree)" = "$tree" ] || exit 6
  git commit -qm "$COMMIT_MSG" || exit 1
  git log --oneline -1
  clear_unverified "$INT" || exit 1
else
  check_merge
  [ "$(git write-tree)" = "$tree" ] || exit 6
  git commit -qm "$COMMIT_MSG" || exit 1
  git log --oneline -1
  echo "$INT $(git rev-parse HEAD)" >> "$UNVERIFIED" || exit 1
  echo "GATE DEFERRED: $(grep -c "^$INT " "$UNVERIFIED") unverified commit(s) on $INT; run gate-int.sh after the wave, before any push"
fi
