#!/usr/bin/env bash
# filter.sh <projekt> <task> <repo> : cheap filter, no code reading.
# Last line is always: FILTER: pass   or   FILTER: fail: <reasons>
set -uo pipefail
. "$(dirname "$0")/_common.sh" "$1"
TASK=$2; REPO=$3; WT=$ROOT/_wt/$REPO-$TASK
# A cancelled or unfinished round has no WIP snapshot to filter.
stem=$(latest_round "$TASK")
receipt="$RUNS/$stem.filtered"
rm -f -- "$receipt" || exit 1
read -r phase code _ owner < "$RUNS/$stem.state" || { echo "FILTER: fail: unreadable-round-state"; exit 1; }
[ "$owner" = "$PROJECT" ] || { echo "FILTER: fail: wrong-project"; exit 1; }
case "$phase:$code" in
  done:0) ;;
  done:124) echo "FILTER: fail: round-timeout"; exit 1;;
  done:130) echo "FILTER: fail: round-cancelled"; exit 1;;
  done:*)
    if [[ ${4:-} != --verify-failed || ! $code =~ ^[1-9][0-9]*$ ]]; then
      echo "FILTER: fail: round-failed-$code"; exit 1
    fi
    echo "Manual verification of failed run (exit $code)"
    export GATE_FRESH=1;;
  *) echo "FILTER: fail: round-unfinished"; exit 1;;
esac
cd "$WT" || exit 2
BASE=$(cat .task/base) || { echo "FILTER: fail: missing-base"; exit 1; }
FAIL=()
head=$(git rev-parse --verify HEAD) || exit 1
echo "Review commit: $head"
status=$(git status --porcelain --untracked-files=all) && [ -z "$status" ] || { echo "FILTER: fail: dirty-worktree"; exit 1; }
git diff --quiet "$BASE" HEAD --; DIFF_RC=$?
[ "$DIFF_RC" -le 1 ] || { echo "FILTER: fail: git-diff-error"; exit 1; }
[ -f .task/spec.md ] && [ -f .task/spec.sha ] || { echo "FILTER: fail: missing-spec"; exit 1; }

# Globs from a "## <heading>" section of the spec: shared parser, same as speclint.sh.
. "$TOOLS/scripts/_spec.sh"
mapfile -t ALLOW < <(spec_globs .task/spec.md "Pliki dozwolone")
mapfile -t DENY < <(spec_globs .task/spec.md "Pliki zakazane")
match() { local f=$1; shift; local g; for g in "$@"; do [[ $f == $g ]] && return 0; done; return 1; }
# A public env file is listed by path in specs/<projekt>/common/public-env-files and holds only VITE_* keys,
# which Vite inlines into the browser bundle, so they are public by definition. Anything else stays secret.
is_public_env() {
  local list=$P/common/public-env-files
  [ -f "$list" ] && grep -qxF "$1" "$list" && [ -f "$1" ] || return 1
  ! grep -vE '^[[:space:]]*(#.*)?$' "$1" | grep -qvE '^VITE_[A-Z0-9_]+=[^[:space:]]*$'
}
is_secret() { is_public_env "$1" && return 1; [[ $1 == secrets/* || $1 == */secrets/* || $1 == *.sops.* || $1 == *.env || $1 == *.env.* ]]; }

if [ "$(sha256sum .task/spec.md | cut -d' ' -f1)" = "$(cat .task/spec.sha)" ]; then echo "== spec sha: OK"
else echo "== spec sha: CHANGED"; FAIL+=(spec-changed); fi
[ ${#ALLOW[@]} = 0 ] && { echo "== WARNING: no allowlist parsed from spec"; FAIL+=(no-allowlist); }

echo "== files"
paths=$(mktemp) || exit 1
trap 'rm -f "$paths"' EXIT
git diff --no-renames --name-only -z "$BASE" HEAD -- > "$paths" || { echo "FILTER: fail: git-diff-error"; exit 1; }
while IFS= read -r -d '' f; do
  mark=""
  match "$f" "${ALLOW[@]}" || { mark=" <- NOT ALLOWED"; FAIL+=("not-allowed:$f"); }
  match "$f" "${DENY[@]}" && { mark=" <- FORBIDDEN"; FAIL+=("forbidden:$f"); }
  is_secret "$f" && { mark=" <- SECRET PATH"; FAIL+=("secret:$f"); }
  printf '  %q%s\n' "$f" "$mark"
done < "$paths"

echo "== flags"
git diff "$BASE"..HEAD -U0 | grep '^[+-]' | grep -v '^+++\|^---' \
  | grep -nE 'skip|xfail|\.only\(|type: ?ignore|noqa|assert|[Tt]imeout|no_log: false|remove_volumes: true|--volumes|rm -rf' \
  | cut -c1-160 | head -40
if git diff "$BASE"..HEAD | grep -E '^\+.*(AGE-SECRET-KEY|BEGIN [A-Z ]*PRIVATE KEY)' >/dev/null; then
  echo "  SECRET MATERIAL ADDED"; FAIL+=(secret-material)
fi

echo "== stat"; git diff --stat "$BASE"..HEAD | tail -3
echo "== report"
if [ -f .task/report.md ] && [ -s .task/report.md ] && [ ! -L .task/report.md ] && grep -q '[^[:space:]]' .task/report.md; then head -20 .task/report.md; else echo "(missing)"; FAIL+=(no-report); fi

echo "== tests"
# .task/test.sh is the caching wrapper: when the worker's last full run was green on this exact tree,
# it answers "GATE: cached ..." at once instead of running the gate again.
OUT=$(GATE_ACTOR=accept timeout "$TEST_TIMEOUT" bash .task/test.sh 2>&1); RC=$?
printf '%s\n' "$OUT" | tail -25
[ $RC = 124 ] && FAIL+=(tests-timeout)
[ "$RC" -eq 0 ] && gate_green "$OUT" || FAIL+=(tests-red)

status=$(git status --porcelain --untracked-files=all) && [ -z "$status" ] || FAIL+=(dirty-worktree)
[ "$(git rev-parse --verify HEAD)" = "$head" ] || FAIL+=(head-changed)
[ "$(latest_round "$TASK")" = "$stem" ] || FAIL+=(round-changed)
if [ "${#FAIL[@]}" -ne 0 ]; then echo "FILTER: fail: ${FAIL[*]}"; exit 1; fi
printf '%s\n' "$head" > "$receipt" || exit 1
if [ "$code" = 0 ]; then echo "FILTER: pass"; else echo "FILTER: pass(verified-exit-$code)"; fi
