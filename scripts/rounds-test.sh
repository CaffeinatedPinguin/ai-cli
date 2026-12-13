#!/usr/bin/env bash
# Offline end-to-end fixture. No real OpenCode, user hooks or project data.
set -euo pipefail
S=$(cd "$(dirname "$0")/../orchestration/scripts" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
export HOME="$tmp" GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid
export ORCH_DATA="$tmp/data" CHAOS_TOOLS="${S%/scripts}" OPENCODE_BIN="$tmp/fake"
export COMMIT_MSG="test: merge"
unset GATE GATE_ACTOR GATE_FRESH BASE_REF_OVERRIDE CHAOS_STATE LOGREC_ALLOW_DUP
P=$ORCH_DATA/specs/demo
mkdir -p "$P/common" ai/agents/opencode ai-cli/agents/opencode
printf 'ROOT="%s"\nTEST_TIMEOUT=123\nMAX_PARALLEL=1\n' "$tmp" > "$P/common/project.env"
printf '%s\n' --- 'mode: primary' --- 'timeout 900 bash .task/test.sh' > ai/agents/opencode/worker.md
touch ai-cli/agents/opencode/worker-extra.md
printf 'echo ALL-OK\n' > "$P/common/test.sh"
printf '## Pliki dozwolone\n- new/**\n## Pliki zakazane\n- old/**\n' > "$P/t.v1.md"
cat > fake <<'EOF'
#!/usr/bin/env bash
set -eu
if [[ $* == *merge-t* ]]; then
  echo resolved > "old/a b"
  echo report > .task/report.md
  exit "${FAKE_EXIT:-0}"
fi
grep -q 'timeout 123 bash' .opencode/agents/worker.md
if [[ $* == *t-r2* ]]; then
  [[ $* == *"--session ses_fixture"* ]]
  [ ! -e .task/report.md ]
else
  mkdir new
  git mv "old/a b" new/moved
  echo ok > .task/report.md
fi
echo '{"sessionID":"ses_fixture","type":"step_finish","part":{"tokens":{"input":10},"cost":0.2}}'
EOF
chmod +x fake
git init -q -b main app
cd app
mkdir old
echo base > 'old/a b'
git add .
git commit -qm base
reject() {
  local expected=$1; shift
  if "$@" > "$tmp/out" 2>&1 || ! grep -Fq "$expected" "$tmp/out"; then cat "$tmp/out"; echo "expected refusal: $expected"; exit 1; fi
}
touch stray
reject 'not clean' bash "$S/gate-int.sh" demo app "$PWD"
rm stray
bash "$S/gate-int.sh" demo app "$PWD"
if [ -n "${CHAOS_BIN:-}" ]; then
  cli() { "$CHAOS_BIN" round "$1" --project demo "${@:2}"; }
  reject 'no versioned spec' cli launch --repo app --task missing --round 1
  cli launch --repo app --task t --round 1
  reject 'WAVE FULL' cli launch --repo app --task other --round 1
  cli wait-any --timeout 20s | grep '"state":"completed"'
  reject 'forbidden:old/a b' bash "$S/filter.sh" demo t app
  echo review > "$ORCH_DATA/runs/t.review.md"
  reject 'acceptance requires' bash "$S/logrec.sh" t 1 fail:bad accepted 0
  bash "$S/logrec.sh" t 1 'fail:"bad"' changes 0 | grep '"tokens_in":10'
  cli launch --repo app --task t --round 2
  cli wait-any --timeout 20s | grep '"state":"completed"'
  cli doctor | grep -Fx '[]'
  reject 'no-report' bash "$S/filter.sh" demo t app
  echo 'done 1 1 demo' > "$ORCH_DATA/runs/t.r2.state"
  reject 'round-failed-1' bash "$S/filter.sh" demo t app
  # No session in the authoritative result must not start a fresh conversation.
  id=$(cat "$ORCH_DATA/runs/t.r2.chaos-id")
  sed -i 's/"session":"ses_fixture"/"session":""/' "$ORCH_DATA/runs/.chaos-state/$id/result.json"
  reject 'no confirmed session' cli launch --repo app --task t --round 3
  [ ! -e "$ORCH_DATA/runs/t.r3.state" ]
  git worktree remove "$tmp/_wt/app-t"
  git branch -D task/t
  # Only one of ten independent launchers may reserve the single slot.
  pids=()
  for i in {1..10}; do
    cp "$P/t.v1.md" "$P/race$i.v1.md"
    cli launch --repo app --task "race$i" --round 1 > "$tmp/start$i" 2>&1 &
    pids+=("$!")
  done
  successes=0
  for i in "${!pids[@]}"; do
    if wait "${pids[i]}"; then successes=$((successes+1))
    else grep -q 'WAVE FULL' "$tmp/start$((i+1))" || { cat "$tmp/start$((i+1))"; exit 1; }; fi
  done
  [ "$successes" -eq 1 ]
  bash "$S/logrec.sh" t 2 fail:worker rejected 0
  cli wait-any --timeout 20s | grep '"state":"completed"'
fi
git switch -qc task/t
echo task > 'old/a b'
git commit -qam task
git switch -q main
echo main > 'old/a b'
git commit -qam main
before=$(git rev-parse HEAD)
mkdir .opencode
echo keep > .opencode/custom
reject 'existing .opencode' bash "$S/integrate.sh" demo t app "$PWD"
grep -q keep .opencode/custom
mv .opencode "$tmp/saved"
export FAKE_EXIT=124
reject 'conflict worker failed (124)' bash "$S/integrate.sh" demo t app "$PWD"
[ "$(git rev-parse HEAD)" = "$before" ]
git restore --source=HEAD --staged --worktree -- 'old/a b'
mv .task "$tmp/failed-task"
mv .opencode "$tmp/failed-profile"
export FAKE_EXIT=0
bash "$S/integrate.sh" demo t app "$PWD"
grep -q resolved 'old/a b'
bash "$S/gate-int.sh" demo app "$PWD"
echo "round fixture passed"
