# Shared settings for orchestration scripts. Source it: . "$(dirname "$0")/_common.sh" <project>
# Resolve tools from this file and require an explicit location for project data.
TOOLS=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
AI=$(dirname "$TOOLS")
ORCH=${ORCH_DATA:?set ORCH_DATA to the orchestration data directory}
PROJECT=$1; P=$ORCH/specs/$1; RUNS=$ORCH/runs
[ -d "$P" ] || { echo "no project $P"; exit 2; }
ROOT=$(dirname "$AI"); BASE_REF=main; TEST_TIMEOUT=900; MAX_PARALLEL=8; ROUND_TIMEOUT=3600
# specs/<projekt>/common/project.env may set ROOT, BASE_REF, TEST_TIMEOUT, MAX_PARALLEL and ROUND_TIMEOUT only.
[ -f "$P/common/project.env" ] && . "$P/common/project.env"
[[ $TEST_TIMEOUT =~ ^[1-9][0-9]*$ ]] || { echo "invalid TEST_TIMEOUT"; exit 2; }
# One-off base for a stacked task: BASE_REF_OVERRIDE=<ref> chaos round launch ...
BASE_REF=${BASE_REF_OVERRIDE:-$BASE_REF}
# TOOLS and AI follow the scripts, never ROOT or project.env.
TOOLS=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
AI=$(dirname "$TOOLS")
MODEL_DEFAULT=opencode-go/deepseek-v4.1-flash
# Optional model variant for the conflict worker.
VARIANT=${VARIANT_OVERRIDE:-high}
mkdir -p "$RUNS"

# ensure_exclude <worktree>: orchestration files must never be committed
ensure_exclude() {
  local ex; ex="$(git -C "$1" rev-parse --path-format=absolute --git-common-dir)/info/exclude"
  mkdir -p "$(dirname "$ex")"
  grep -qxF '.task/' "$ex" 2>/dev/null || echo '.task/' >> "$ex"
  grep -qxF '.opencode/' "$ex" 2>/dev/null || echo '.opencode/' >> "$ex"
}

# test_script <repo>: path of the orchestrator-owned gate for this repo
test_script() {
  if [ -f "$P/common/test-$1.sh" ]; then echo "$P/common/test-$1.sh"; else echo "$P/common/test.sh"; fi
}

# latest_spec <task>: newest specs/<projekt>/<task>.v<N>.md
latest_spec() { ls "$P/$1".v*.md 2>/dev/null | sort -V | tail -1; }

# gate_green <output>: the gate passed only when its last line is ALL-OK
gate_green() { printf '%s\n' "$1" | tail -1 | tr -d '\r' | grep -qx 'ALL-OK'; }

# install_gate <worktree> <repo> <name>: .task/gate.sh = project gate, .task/test.sh = caching wrapper
# (gate-run.sh), .task/gate.env = where the wrapper keeps results. Copied fresh on every call, so a
# changed gate reaches the next round.
install_gate() {
  local d=$1/.task
  mkdir "$d" || exit 2
  cp "$(test_script "$2")" "$d/gate.sh" || exit 2
  cp "$TOOLS/scripts/gate-run.sh" "$d/test.sh" || exit 2
  printf 'GATE_CACHE=%q\nGATE_LOG=%q\nGATE_DEPS_PATHS=%q\nGATE_PROJECT=%q\nGATE_NAME=%q\n' \
    "$RUNS/gate-cache" "$RUNS/gates.jsonl" "$P/gates"$'\n'"$P/common" "$PROJECT" "$3" > "$d/gate.env" || exit 2
}

# Conflict worker state: runs/<name>.state holds
# "running <pid> <start_epoch> <project>" while a worker or explorer runs, then "done <rc> <seconds> <project>".
state_write() {
  local file=$1
  shift
  printf '%s\n' "$*" > "$file.$$.tmp" && mv -f "$file.$$.tmp" "$file"
}
state_begin() {
  STATE_FILE=$RUNS/$1.state
  STATE_START=$(date +%s) || return 1
  state_write "$STATE_FILE" "running $$ $STATE_START $PROJECT"
}
state_end() { state_write "$STATE_FILE" "done $1 $(( $(date +%s) - STATE_START )) $PROJECT"; }

# Integration commits made without the gate wait in runs/<project>.unverified ("<int-worktree> <sha>")
# until gate-int.sh turns the gate green on that worktree.
UNVERIFIED=$RUNS/$PROJECT.unverified
clear_unverified() {  # clear_unverified <int-worktree>: a green gate on HEAD covers every earlier commit
  [ -f "$UNVERIFIED" ] || return 0
  grep -vF "$1 " "$UNVERIFIED" > "$UNVERIFIED.tmp"; mv "$UNVERIFIED.tmp" "$UNVERIFIED"
}

require_clean_tree() {
  local status
  status=$(git status --porcelain --untracked-files=all) || exit 2
  [ -z "$status" ] || { echo "integration worktree not clean"; exit 2; }
}

remove_gate() {
  rm -f -- .task/gate.sh .task/test.sh .task/gate.env || exit 2
  rmdir .task || { echo "unexpected .task contents; inspect manually"; exit 2; }
}

# Ignore similarly named tasks such as foo.retry when looking up foo.
latest_round() {
  local TASK=$1 latest=0 file suffix
  for file in "$RUNS/$TASK".r*.state "$RUNS/$TASK".r*.round.json; do
    suffix=${file#"$RUNS/$TASK.r"}
    [[ $suffix =~ ^([1-9][0-9]*)\.(state|round\.json)$ ]] || continue
    if (( BASH_REMATCH[1] > latest )); then latest=${BASH_REMATCH[1]}; fi
  done
  printf '%s.r%d\n' "$TASK" "$latest"
}
